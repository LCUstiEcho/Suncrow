// Package assetsource provides shared runtime guards for operator-configured
// external asset sources (FOFA, Hunter, App Store and ICP). It keeps per-source
// request pacing, short-lived response caches and failure/latency counters in
// one place so connectors do not each invent their own policy.
package assetsource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMaxBytes        = int64(8 << 20)
	DefaultMaxCacheEntries = 512
	DefaultMaxCacheBytes   = int64(64 << 20)
)

// Options describes one external request.
type Options struct {
	Source      string
	RateKey     string
	CacheKey    string
	TTL         time.Duration
	MinInterval time.Duration
	MaxBytes    int64
	// Cacheable may reject a 2xx body that actually carries an API-level error.
	// A nil predicate caches every 2xx response.
	Cacheable func(status int, body []byte) bool
}

// Response is the bounded HTTP result returned to a connector.
type Response struct {
	StatusCode int
	Body       []byte
	CacheHit   bool
}

// Stats is a point-in-time runtime snapshot for one source.
type Stats struct {
	Source        string     `json:"source"`
	Requests      int64      `json:"requests"`
	CacheHits     int64      `json:"cache_hits"`
	RateWaits     int64      `json:"rate_waits"`
	Failures      int64      `json:"failures"`
	LastError     string     `json:"last_error,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	LastLatencyMS int64      `json:"last_latency_ms"`
	AvgLatencyMS  int64      `json:"avg_latency_ms"`
}

type cacheEntry struct {
	status  int
	body    []byte
	expires time.Time
}

type statsState struct {
	requests      int64
	cacheHits     int64
	rateWaits     int64
	failures      int64
	lastError     string
	lastErrorAt   time.Time
	lastSuccessAt time.Time
	lastLatencyMS int64
	totalLatency  int64
}

// Runtime is safe for concurrent use.
type Runtime struct {
	mu         sync.Mutex
	next       map[string]time.Time
	cache      map[string]cacheEntry
	stats      map[string]*statsState
	maxEntries int
	maxBytes   int64
	cacheBytes int64
	now        func() time.Time
}

func NewRuntime(maxCacheEntries int) *Runtime {
	return NewRuntimeWithLimits(maxCacheEntries, DefaultMaxCacheBytes)
}

// NewRuntimeWithLimits builds a runtime with explicit cache entry and byte
// limits. It is exported so callers and tests can tune large deployments.
func NewRuntimeWithLimits(maxCacheEntries int, maxCacheBytes int64) *Runtime {
	if maxCacheEntries <= 0 {
		maxCacheEntries = DefaultMaxCacheEntries
	}
	if maxCacheBytes <= 0 {
		maxCacheBytes = DefaultMaxCacheBytes
	}
	return &Runtime{
		next:       map[string]time.Time{},
		cache:      map[string]cacheEntry{},
		stats:      map[string]*statsState{},
		maxEntries: maxCacheEntries,
		maxBytes:   maxCacheBytes,
		now:        time.Now,
	}
}

// Default is the process-wide runtime used by production connectors.
var Default = NewRuntime(DefaultMaxCacheEntries)

// Hash builds a stable, non-reversible cache/rate key from its parts.
func Hash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:12])
}

func (r *Runtime) runtime() *Runtime {
	if r == nil {
		return Default
	}
	return r
}

// Fetch applies pacing and caching around one HTTP call. It reads and closes
// the response body. Non-2xx responses are returned without an error so the
// connector can surface the provider's own error message; transport and size
// failures are returned as errors.
func Fetch(
	ctx context.Context,
	rt *Runtime,
	opts Options,
	do func(context.Context) (*http.Response, error),
) (*Response, error) {
	rt = rt.runtime()
	if opts.Source == "" {
		opts.Source = "unknown"
	}
	if opts.RateKey == "" {
		opts.RateKey = opts.Source
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if do == nil {
		return nil, fmt.Errorf("assetsource: request function is required")
	}

	if opts.TTL > 0 && opts.CacheKey != "" {
		if entry, ok := rt.cacheGet(opts.CacheKey); ok {
			rt.recordCacheHit(opts.Source)
			return &Response{StatusCode: entry.status, Body: entry.body, CacheHit: true}, nil
		}
	}

	if err := rt.wait(ctx, opts.Source, opts.RateKey, opts.MinInterval); err != nil {
		return nil, err
	}

	start := rt.now()
	rt.recordRequest(opts.Source)
	resp, err := do(ctx)
	if err != nil {
		rt.recordFailure(opts.Source, err, rt.now().Sub(start))
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, opts.MaxBytes+1))
	if err != nil {
		rt.recordFailure(opts.Source, err, rt.now().Sub(start))
		return nil, err
	}
	if int64(len(body)) > opts.MaxBytes {
		err = fmt.Errorf("response exceeds %d bytes", opts.MaxBytes)
		rt.recordFailure(opts.Source, err, rt.now().Sub(start))
		return nil, err
	}
	latency := rt.now().Sub(start)
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		rt.recordSuccess(opts.Source, latency)
		if opts.TTL > 0 && opts.CacheKey != "" {
			cacheable := opts.Cacheable
			if cacheable == nil {
				cacheable = func(status int, _ []byte) bool {
					return status >= http.StatusOK && status < http.StatusMultipleChoices
				}
			}
			if cacheable(resp.StatusCode, body) {
				rt.cacheSet(opts.CacheKey, resp.StatusCode, body, opts.TTL)
			}
		}
	} else {
		rt.recordFailure(opts.Source, fmt.Errorf("HTTP %d", resp.StatusCode), latency)
	}
	return &Response{StatusCode: resp.StatusCode, Body: body}, nil
}

// RecordError records an API-level failure that arrived inside a 2xx response.
func (r *Runtime) RecordError(source string, err error) {
	if r == nil {
		r = Default
	}
	if err == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(source)
	state.failures++
	state.lastError = err.Error()
	state.lastErrorAt = r.now()
}

// Snapshot returns counters for one source.
func (r *Runtime) Snapshot(source string) Stats {
	if r == nil {
		r = Default
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked(source)
}

// SnapshotAll returns counters for every source that has been used.
func (r *Runtime) SnapshotAll() []Stats {
	if r == nil {
		r = Default
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.stats))
	for name := range r.stats {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]Stats, 0, len(names))
	for _, name := range names {
		out = append(out, r.snapshotLocked(name))
	}
	return out
}

// CacheEntries reports how many unexpired entries the cache holds.
func (r *Runtime) CacheEntries() int {
	if r == nil {
		r = Default
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.purgeExpiredLocked(now)
	return len(r.cache)
}

// Reset clears all runtime state. It is intended for tests and process resets.
func (r *Runtime) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next = map[string]time.Time{}
	r.cache = map[string]cacheEntry{}
	r.stats = map[string]*statsState{}
	r.cacheBytes = 0
}

func (r *Runtime) wait(ctx context.Context, source, key string, interval time.Duration) error {
	if interval <= 0 {
		return nil
	}
	waited := false
	for {
		r.mu.Lock()
		now := r.now()
		next := r.next[key]
		if next.IsZero() || !now.Before(next) {
			r.next[key] = now.Add(interval)
			if waited {
				r.stateLocked(source).rateWaits++
			}
			r.mu.Unlock()
			return nil
		}
		waited = true
		delay := next.Sub(now)
		r.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (r *Runtime) cacheGet(key string) (cacheEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	if !r.now().Before(entry.expires) {
		r.deleteCachedLocked(key)
		return cacheEntry{}, false
	}
	return entry, true
}

func (r *Runtime) cacheSet(key string, status int, body []byte, ttl time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	size := int64(len(body))
	if size > r.maxBytes {
		return
	}
	now := r.now()
	r.purgeExpiredLocked(now)
	r.deleteCachedLocked(key)
	for len(r.cache) >= r.maxEntries || r.cacheBytes+size > r.maxBytes {
		evicted := false
		for cached := range r.cache {
			r.deleteCachedLocked(cached)
			evicted = true
			break
		}
		if !evicted {
			return
		}
	}
	r.cache[key] = cacheEntry{
		status:  status,
		body:    append([]byte(nil), body...),
		expires: now.Add(ttl),
	}
	r.cacheBytes += size
}

func (r *Runtime) deleteCachedLocked(key string) {
	entry, ok := r.cache[key]
	if !ok {
		return
	}
	delete(r.cache, key)
	r.cacheBytes -= int64(len(entry.body))
	if r.cacheBytes < 0 {
		r.cacheBytes = 0
	}
}

func (r *Runtime) purgeExpiredLocked(now time.Time) {
	for cached, entry := range r.cache {
		if !now.Before(entry.expires) {
			r.deleteCachedLocked(cached)
		}
	}
}

func (r *Runtime) recordRequest(source string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stateLocked(source).requests++
}

func (r *Runtime) recordCacheHit(source string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stateLocked(source).cacheHits++
}

func (r *Runtime) recordSuccess(source string, latency time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(source)
	state.lastSuccessAt = r.now()
	state.lastLatencyMS = latency.Milliseconds()
	state.totalLatency += latency.Milliseconds()
}

func (r *Runtime) recordFailure(source string, err error, latency time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(source)
	state.failures++
	state.lastError = err.Error()
	state.lastErrorAt = r.now()
	state.lastLatencyMS = latency.Milliseconds()
	state.totalLatency += latency.Milliseconds()
}

func (r *Runtime) stateLocked(source string) *statsState {
	if source == "" {
		source = "unknown"
	}
	state := r.stats[source]
	if state == nil {
		state = &statsState{}
		r.stats[source] = state
	}
	return state
}

func (r *Runtime) snapshotLocked(source string) Stats {
	state := r.stats[source]
	if state == nil {
		return Stats{Source: source}
	}
	out := Stats{
		Source:        source,
		Requests:      state.requests,
		CacheHits:     state.cacheHits,
		RateWaits:     state.rateWaits,
		Failures:      state.failures,
		LastError:     state.lastError,
		LastLatencyMS: state.lastLatencyMS,
	}
	if !state.lastErrorAt.IsZero() {
		value := state.lastErrorAt
		out.LastErrorAt = &value
	}
	if !state.lastSuccessAt.IsZero() {
		value := state.lastSuccessAt
		out.LastSuccessAt = &value
	}
	if state.requests > 0 {
		out.AvgLatencyMS = state.totalLatency / state.requests
	}
	return out
}
