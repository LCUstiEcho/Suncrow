package server

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	singletonRetryInterval     = 5 * time.Second
	singletonHeartbeatInterval = 15 * time.Second
	singletonHeartbeatTimeout  = 5 * time.Second

	// controlPlaneLockName is the single advisory lock that makes one panel the
	// active background worker. Using one lock instead of one per role keeps
	// the pool cost at a single reserved connection.
	controlPlaneLockName = "control-plane"
)

type singletonRole struct {
	name string
	run  func(context.Context)
}

// singletonEntry is the last known state for one background role.
type singletonEntry struct {
	Leader  bool
	Since   time.Time
	Updated time.Time
}

type singletonRegistry struct {
	mu          sync.RWMutex
	leader      bool
	leaderSince time.Time
	entries     map[string]singletonEntry
}

func newSingletonRegistry() *singletonRegistry {
	return &singletonRegistry{entries: map[string]singletonEntry{}}
}

func (r *singletonRegistry) setLeader(leader bool, since time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.leader = leader
	r.leaderSince = since
	now := time.Now()
	for name, entry := range r.entries {
		entry.Leader = leader
		entry.Updated = now
		if leader {
			entry.Since = since
		} else {
			entry.Since = time.Time{}
		}
		r.entries[name] = entry
	}
}

func (r *singletonRegistry) register(names []string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for _, name := range names {
		if _, ok := r.entries[name]; !ok {
			r.entries[name] = singletonEntry{Updated: now}
		}
	}
}

func (r *singletonRegistry) setRole(name string, running bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[name]
	entry.Leader = running
	entry.Updated = time.Now()
	if running {
		entry.Since = time.Now()
	} else {
		entry.Since = time.Time{}
	}
	r.entries[name] = entry
}

func (r *singletonRegistry) isLeader() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.leader
}

func (r *singletonRegistry) snapshot() []map[string]any {
	if r == nil {
		return []map[string]any{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.entries))
	for name := range r.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, name := range names {
		entry := r.entries[name]
		row := map[string]any{
			"name":    name,
			"leader":  entry.Leader,
			"updated": entry.Updated.UTC().Format(time.RFC3339),
		}
		if !entry.Since.IsZero() {
			row["since"] = entry.Since.UTC().Format(time.RFC3339)
		}
		out = append(out, row)
	}
	return out
}

// advisoryKey derives a stable 64-bit key for PostgreSQL session advisory
// locks. The "suncrow:" prefix keeps unrelated tools from colliding by
// accident.
func advisoryKey(name string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("suncrow:" + name))
	return int64(h.Sum64())
}

func newInstanceID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "panel"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}

// controlPlaneHAEnabled reports whether multi-panel coordination is opt-in.
// A single panel keeps running every background role locally, which is the
// behaviour every existing deployment and test relies on.
func controlPlaneHAEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SUNCROW_CONTROL_PLANE_HA"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// addSingletonRole registers a background loop that must run on only one panel
// at a time. Roles are started by runSingletonGroup once startup has finished
// registering them.
func (s *Server) addSingletonRole(name string, run func(context.Context)) {
	if s == nil || run == nil {
		return
	}
	s.singletonRoles = append(s.singletonRoles, singletonRole{name: name, run: run})
}

// runSingletonGroup makes this panel the active background worker while it
// holds a PostgreSQL advisory lock, and runs every registered role under that
// leadership. The lock lives on a dedicated connection, so a crashed panel or
// a dropped database connection releases it automatically and another replica
// can take over.
//
// A single replica always acquires the lock immediately, so single-node
// behaviour is unchanged. With several replicas, exactly one runs the
// schedulers; the others keep serving HTTP and retry every few seconds.
func (s *Server) runSingletonGroup(ctx context.Context) {
	if s == nil || s.m == nil || s.m.pg == nil || len(s.singletonRoles) == 0 {
		return
	}
	registry := s.singletons
	if registry == nil {
		// Tests and embedded uses without a registry keep the old behaviour:
		// run every role locally.
		for _, role := range s.singletonRoles {
			go role.run(ctx)
		}
		return
	}
	names := make([]string, 0, len(s.singletonRoles))
	for _, role := range s.singletonRoles {
		names = append(names, role.name)
	}
	registry.register(names)
	if !controlPlaneHAEnabled() {
		registry.setLeader(true, time.Now())
		var wg sync.WaitGroup
		for _, role := range s.singletonRoles {
			wg.Add(1)
			go func(role singletonRole) {
				defer wg.Done()
				role.run(ctx)
				registry.setRole(role.name, false)
			}(role)
		}
		<-ctx.Done()
		registry.setLeader(false, time.Time{})
		wg.Wait()
		return
	}
	key := advisoryKey(controlPlaneLockName)

	for ctx.Err() == nil {
		conn, err := s.m.pg.Conn(ctx)
		if err != nil {
			log.Printf("[ha] reserve leader connection: %v", err)
			if !sleepContext(ctx, singletonRetryInterval) {
				return
			}
			continue
		}
		var acquired bool
		if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired); err != nil {
			_ = conn.Close()
			log.Printf("[ha] acquire leader lock: %v", err)
			if !sleepContext(ctx, singletonRetryInterval) {
				return
			}
			continue
		}
		if !acquired {
			_ = conn.Close()
			registry.setLeader(false, time.Time{})
			if !sleepContext(ctx, singletonRetryInterval) {
				return
			}
			continue
		}

		since := time.Now()
		registry.setLeader(true, since)
		log.Printf("[ha] control-plane leadership acquired (%d roles)", len(s.singletonRoles))
		runCtx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for _, role := range s.singletonRoles {
			wg.Add(1)
			go func(role singletonRole) {
				defer wg.Done()
				role.run(runCtx)
				registry.setRole(role.name, false)
				log.Printf("[ha] %s: stopped", role.name)
			}(role)
		}

		lost := s.waitForLeadershipLoss(ctx, conn)
		cancel()
		wg.Wait()
		unlockContext, unlockCancel := context.WithTimeout(context.Background(), singletonHeartbeatTimeout)
		_, _ = conn.ExecContext(unlockContext, `SELECT pg_advisory_unlock($1)`, key)
		unlockCancel()
		_ = conn.Close()
		registry.setLeader(false, time.Time{})
		if !lost {
			return
		}
		log.Printf("[ha] control-plane leadership released; retrying")
		if !sleepContext(ctx, singletonRetryInterval) {
			return
		}
	}
}

// waitForLeadershipLoss blocks until the panel shuts down, the reserved
// connection stops answering, or the database revokes the lock. It returns
// false only when the parent context is done.
func (s *Server) waitForLeadershipLoss(ctx context.Context, conn *sql.Conn) bool {
	ticker := time.NewTicker(singletonHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			if err := pingConn(conn); err != nil {
				log.Printf("[ha] control-plane heartbeat failed: %v", err)
				return true
			}
		}
	}
}

func pingConn(conn *sql.Conn) error {
	ctx, cancel := context.WithTimeout(context.Background(), singletonHeartbeatTimeout)
	defer cancel()
	var one int
	return conn.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// GET /api/system/control-plane reports whether this panel currently owns the
// control-plane lock and which background roles are registered. With more than
// one replica, exactly one instance is the active background worker.
func (s *Server) getControlPlane(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	mode := "local"
	if controlPlaneHAEnabled() {
		mode = "ha"
	}
	var leaderSince string
	if s.singletons != nil {
		s.singletons.mu.RLock()
		if s.singletons.leader && !s.singletons.leaderSince.IsZero() {
			leaderSince = s.singletons.leaderSince.UTC().Format(time.RFC3339)
		}
		s.singletons.mu.RUnlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instance_id":  s.instanceID,
		"hostname":     host,
		"pid":          os.Getpid(),
		"started_at":   s.startedAt.UTC().Format(time.RFC3339),
		"now":          time.Now().UTC().Format(time.RFC3339),
		"mode":         mode,
		"leader":       s.singletons.isLeader(),
		"leader_since": leaderSince,
		"roles":        s.singletons.snapshot(),
	})
}
