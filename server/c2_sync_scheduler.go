package server

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/postex"
)

const (
	defaultC2SyncInterval = 60 * time.Second
	minC2SyncInterval     = 10 * time.Second
	c2SyncTimeout         = 60 * time.Second
)

// c2SyncIntervalFromEnv keeps routine C2 inventory syncing independent of the
// UI. Operators can tune SUNCROW_C2_SYNC_INTERVAL (a Go duration such as 30s
// or 2m); "0"/"off"/"false" disables the background sync.
func c2SyncIntervalFromEnv() time.Duration {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("SUNCROW_C2_SYNC_INTERVAL")))
	if raw == "" {
		return defaultC2SyncInterval
	}
	if raw == "0" || raw == "off" || raw == "false" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return defaultC2SyncInterval
	}
	if d < minC2SyncInterval {
		return minC2SyncInterval
	}
	return d
}

// c2SyncScheduler periodically imports provider sessions/listeners through the
// same SyncC2Provider path as the admin API. It is a singleton role, so only
// one panel replica runs it.
type c2SyncScheduler struct {
	s    *Server
	tick time.Duration
}

func newC2SyncScheduler(s *Server) *c2SyncScheduler {
	return &c2SyncScheduler{s: s, tick: c2SyncIntervalFromEnv()}
}

func (c *c2SyncScheduler) Run(ctx context.Context) {
	if c == nil || c.tick <= 0 {
		return
	}
	ticker := time.NewTicker(c.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.step(ctx)
		}
	}
}

func (c *c2SyncScheduler) step(ctx context.Context) {
	if c == nil || c.s == nil {
		return
	}
	store := c.s.accessDB()
	if store == nil {
		return
	}
	cfg, err := store.AccessPlaneConfig()
	if err != nil {
		log.Printf("[c2-sync] load access config: %v", err)
		return
	}
	if !cfg.Enabled || !cfg.C2Enabled {
		return
	}
	providers, err := store.ListC2Providers(ctx, db.C2ProviderFilter{})
	if err != nil {
		log.Printf("[c2-sync] list providers: %v", err)
		return
	}
	active := make([]*db.C2Provider, 0, len(providers))
	for _, provider := range providers {
		if provider == nil || provider.Status == "disabled" || !provider.CredentialSet {
			continue
		}
		active = append(active, provider)
	}
	if len(active) == 0 {
		return
	}
	svc, disp, err := c.s.accessPlane()
	if err != nil {
		log.Printf("[c2-sync] access plane unavailable: %v", err)
		return
	}
	if svc.C2 == nil {
		return
	}
	if sock, ok := svc.C2.(*postex.SocketC2Adapter); ok && strings.TrimSpace(sock.SocketPath) == "" {
		return
	}
	for _, provider := range active {
		if ctx.Err() != nil {
			return
		}
		runCtx, cancel := context.WithTimeout(ctx, c2SyncTimeout)
		_, err := svc.SyncC2Provider(runCtx, provider.ID)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("[c2-sync] provider=%d %s: %v", provider.ID, provider.Name, err)
			}
			continue
		}
		if disp != nil {
			disp.Notify()
		}
	}
}
