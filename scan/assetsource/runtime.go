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
	Source   string
	RateKey  string
	CacheKey string
	TTL      time.Duration
	// StaleTTL keeps an expired response available for this additional period
	// when the upstream request fails with a transport error, 429 or 5xx.
	StaleTTL    time.Duration
	MinInterval time.Duration
	MaxBytes    int64
	// Cacheable may reject a 2xx body that actually carries an API-level error.
	// A nil predicate caches every 2xx response.
	Cacheable func(status int, body []byte) bool
	// FallbackOnStatus overrides which HTTP failures may use a stale response.
	// A nil predicate falls back for 408, 429 and 5xx responses.
	FallbackOnStatus func(status int) bool
}

// Response is the bounded HTTP result returned to a connector.
type Response struct {
	StatusCode int
	Body       []byte
	CacheHit   bool
	SharedHit  bool
	StaleHit   bool
}

// Stats is a point-in-time runtime snapshot for one source.
type Stats struct {
	Source        string     `json:"source"`
	Requests      int64      `json:"requests"`
	CacheHits     int64      `json:"cache_hits"`
	SharedHits    int64      `json:"shared_hits"`
	StaleHits     int64      `json:"stale_hits"`
	RateWaits     int64      `json:"rate_waits"`
	Failures      int64      `json:"failures"`
	LastError     string     `json:"last_error,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	LastLatencyMS int64      `json:"last_latency_ms"`
	AvgLatencyMS  int64      `json:"avg_latency_ms"`
}

type cacheEntry struct {
	status     int
	body       []byte
	expires    time.Time
	staleUntil time.Time
}

type flight struct {
	done    chan struct{}
	resp    *Response
	err     error
	waiters int
}

type statsState struct {
	requests      int64
	cacheHits     int64
	sharedHits    int64
	staleHits     int64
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
	flights    map[string]*flight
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
		flights:    map[string]*flight{},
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
		if entry, ok := rt.cacheGetFresh(opts.CacheKey); ok {
			rt.recordCacheHit(opts.Source)
			return &Response{StatusCode: entry.status, Body: entry.body, CacheHit: true}, nil
		}
	}

	var inflight *flight
	if opts.TTL > 0 && opts.CacheKey != "" {
		var leader bool
		inflight, leader = rt.beginFlight(opts.CacheKey)
		if !leader {
			return rt.waitFlight(ctx, opts.Source, inflight)
		}
		// Another request may have filled the cache between the first lookup
		// and flight registration.
		if entry, ok := rt.cacheGetFresh(opts.CacheKey); ok {
			resp := &Response{StatusCode: entry.status, Body: entry.body, CacheHit: true}
			rt.recordCacheHit(opts.Source)
			rt.finishFlight(opts.CacheKey, inflight, resp, nil)
			return resp, nil
		}
	}

	resp, err := rt.fetch(ctx, opts, do)
	if inflight != nil {
		rt.finishFlight(opts.CacheKey, inflight, resp, err)
	}
	return resp, err
}

func (r *Runtime) fetch(
	ctx context.Context,
	opts Options,
	do func(context.Context) (*http.Response, error),
) (*Response, error) {
	if err := r.wait(ctx, opts.Source, opts.RateKey, opts.MinInterval); err != nil {
		return nil, err
	}

	start := r.now()
	r.recordRequest(opts.Source)
	resp, err := do(ctx)
	if err != nil {
		r.recordFailure(opts.Source, err, r.now().Sub(start))
		if fallback := r.staleFallback(ctx, opts); fallback != nil {
			return fallback, nil
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, opts.MaxBytes+1))
	if err != nil {
		r.recordFailure(opts.Source, err, r.now().Sub(start))
		if fallback := r.staleFallback(ctx, opts); fallback != nil {
			return fallback, nil
		}
		return nil, err
	}
	if int64(len(body)) > opts.MaxBytes {
		err = fmt.Errorf("response exceeds %d bytes", opts.MaxBytes)
		r.recordFailure(opts.Source, err, r.now().Sub(start))
		if fallback := r.staleFallback(ctx, opts); fallback != nil {
			return fallback, nil
		}
		return nil, err
	}
	latency := r.now().Sub(start)
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		r.recordSuccess(opts.Source, latency)
		if opts.TTL > 0 && opts.CacheKey != "" {
			cacheable := opts.Cacheable
			if cacheable == nil {
				cacheable = func(status int, _ []byte) bool {
					return status >= http.StatusOK && status < http.StatusMultipleChoices
				}
			}
			if cacheable(resp.StatusCode, body) {
				r.cacheSetWithStale(opts.CacheKey, resp.StatusCode, body, opts.TTL, opts.StaleTTL)
			}
		}
	} else {
		err = fmt.Errorf("HTTP %d", resp.StatusCode)
		r.recordFailure(opts.Source, err, latency)
		if fallbackStatus(opts, resp.StatusCode) {
			if fallback := r.staleFallback(ctx, opts); fallback != nil {
				return fallback, nil
			}
		}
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

// CacheEntries reports how many fresh or stale-fallback entries are retained.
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
	r.flights = map[string]*flight{}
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
	return r.cacheGetFresh(key)
}

func (r *Runtime) cacheGetFresh(key string) (cacheEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	if !r.now().Before(entry.expires) {
		return cacheEntry{}, false
	}
	return entry, true
}

func (r *Runtime) cacheSet(key string, status int, body []byte, ttl time.Duration) {
	r.cacheSetWithStale(key, status, body, ttl, 0)
}

func (r *Runtime) cacheSetWithStale(key string, status int, body []byte, ttl, staleTTL time.Duration) {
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
	expires := now.Add(ttl)
	staleUntil := expires
	if staleTTL > 0 {
		staleUntil = expires.Add(staleTTL)
	}
	r.cache[key] = cacheEntry{
		status:     status,
		body:       append([]byte(nil), body...),
		expires:    expires,
		staleUntil: staleUntil,
	}
	r.cacheBytes += size
}

func (r *Runtime) cacheGetStale(key string) (cacheEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	staleUntil := entry.staleUntil
	if staleUntil.IsZero() {
		staleUntil = entry.expires
	}
	if !r.now().Before(staleUntil) {
		r.deleteCachedLocked(key)
		return cacheEntry{}, false
	}
	return entry, true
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
		retainUntil := entry.staleUntil
		if retainUntil.IsZero() {
			retainUntil = entry.expires
		}
		if !now.Before(retainUntil) {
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

func (r *Runtime) recordSharedHit(source string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stateLocked(source).sharedHits++
}

func (r *Runtime) recordStaleHit(source string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stateLocked(source).staleHits++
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
		SharedHits:    state.sharedHits,
		StaleHits:     state.staleHits,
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

func fallbackStatus(opts Options, status int) bool {
	if opts.FallbackOnStatus != nil {
		return opts.FallbackOnStatus(status)
	}
	return status == http.StatusRequestTimeout ||
		status == http.StatusTooManyRequests ||
		status >= http.StatusInternalServerError
}

func (r *Runtime) beginFlight(key string) (*flight, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.flights[key]; existing != nil {
		existing.waiters++
		return existing, false
	}
	created := &flight{done: make(chan struct{})}
	r.flights[key] = created
	return created, true
}

func (r *Runtime) waitFlight(ctx context.Context, source string, current *flight) (*Response, error) {
	select {
	case <-current.done:
		r.recordSharedHit(source)
		if current.resp != nil {
			response := *current.resp
			response.SharedHit = true
			return &response, current.err
		}
		return nil, current.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Runtime) finishFlight(key string, current *flight, resp *Response, err error) {
	r.mu.Lock()
	current.resp = resp
	current.err = err
	if r.flights[key] == current {
		delete(r.flights, key)
	}
	close(current.done)
	r.mu.Unlock()
}

func (r *Runtime) staleFallback(ctx context.Context, opts Options) *Response {
	if opts.TTL <= 0 || opts.StaleTTL <= 0 || opts.CacheKey == "" {
		return nil
	}
	if ctx.Err() != nil {
		return nil
	}
	entry, ok := r.cacheGetStale(opts.CacheKey)
	if !ok {
		return nil
	}
	r.recordStaleHit(opts.Source)
	return &Response{StatusCode: entry.status, Body: entry.body, StaleHit: true}
}
