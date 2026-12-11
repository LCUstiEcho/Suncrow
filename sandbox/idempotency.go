package sandbox

import (
	"container/list"
	"context"
	"strings"
	"sync"
	"time"
)

const (
	// defaultExecCacheTTL keeps a completed exec result long enough to cover a
	// worker link reconnect and the panel's retry of the same tool call.
	defaultExecCacheTTL = 15 * time.Minute
	// defaultExecCacheMaxEntries bounds the number of remembered calls per
	// runner process.
	defaultExecCacheMaxEntries = 1024
	// defaultExecCacheMaxBytes bounds output retained by the cache. A single
	// exec can produce ~2 MiB of stdout+stderr, so this is the real guard
	// against unbounded memory growth.
	defaultExecCacheMaxBytes = 32 << 20
)

// execCacheEntry is one in-flight or completed exec. done is closed exactly
// once; waiters block on it and then read resp/err, which are written before
// the close (the close/receive pair publishes them).
type execCacheEntry struct {
	key         string
	done        chan struct{}
	resp        ExecResponse
	err         error
	completed   bool
	completedAt time.Time
	bytes       int64
}

// execResultCache deduplicates execs by task id and caller-supplied exec id,
// and remembers successful results for a bounded time. Failed execs are never
// cached: a runner failure means the command's completion is unknown, and the
// operator must be able to retry it.
type execResultCache struct {
	mu         sync.Mutex
	entries    map[string]*list.Element
	lru        *list.List
	ttl        time.Duration
	maxEntries int
	maxBytes   int64
	bytes      int64
}

func newExecResultCache(ttl time.Duration, maxEntries int, maxBytes int64) *execResultCache {
	if ttl <= 0 {
		ttl = defaultExecCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = defaultExecCacheMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = defaultExecCacheMaxBytes
	}
	return &execResultCache{
		entries:    make(map[string]*list.Element),
		lru:        list.New(),
		ttl:        ttl,
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
	}
}

func execCacheKey(taskID, execID string) string {
	if execID == "" {
		return ""
	}
	return taskID + "\x00" + execID
}

// begin returns the entry for key. When leader is false the caller must not
// execute the command; it should return entry.resp, or err if non-nil.
func (c *execResultCache) begin(ctx context.Context, key string) (entry *execCacheEntry, leader bool, err error) {
	if c == nil || key == "" {
		return nil, true, nil
	}
	c.mu.Lock()
	c.evictLocked(time.Now())
	if el, ok := c.entries[key]; ok {
		e := el.Value.(*execCacheEntry)
		if e.completed {
			resp := e.resp
			resp.Cached = true
			c.lru.MoveToFront(el)
			c.mu.Unlock()
			return &execCacheEntry{key: key, resp: resp, completed: true}, false, nil
		}
		done := e.done
		c.mu.Unlock()
		select {
		case <-done:
			if e.err != nil {
				return nil, false, e.err
			}
			resp := e.resp
			resp.Cached = true
			return &execCacheEntry{key: key, resp: resp, completed: true}, false, nil
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	e := &execCacheEntry{key: key, done: make(chan struct{})}
	c.entries[key] = c.lru.PushFront(e)
	c.mu.Unlock()
	return e, true, nil
}

// complete publishes the result. err != nil removes the entry so later calls
// execute again instead of replaying an unknown outcome.
func (c *execResultCache) complete(e *execCacheEntry, resp ExecResponse, err error) {
	if c == nil || e == nil {
		return
	}
	c.mu.Lock()
	e.err = err
	if err == nil {
		e.resp = resp
		e.completed = true
		e.completedAt = time.Now()
		e.bytes = int64(len(resp.Stdout)+len(resp.Stderr)) + 256
		c.bytes += e.bytes
	} else if el, ok := c.entries[e.key]; ok && el.Value == e {
		c.removeLocked(el)
	}
	c.evictLocked(time.Now())
	close(e.done)
	c.mu.Unlock()
}

func (c *execResultCache) removeLocked(el *list.Element) {
	e := el.Value.(*execCacheEntry)
	if c.entries[e.key] == el {
		delete(c.entries, e.key)
	}
	c.bytes -= e.bytes
	if c.bytes < 0 {
		c.bytes = 0
	}
	c.lru.Remove(el)
}

func (c *execResultCache) dropTask(taskID string) {
	if c == nil {
		return
	}
	prefix := taskID + "\x00"
	c.mu.Lock()
	defer c.mu.Unlock()
	for el := c.lru.Back(); el != nil; {
		prev := el.Prev()
		if strings.HasPrefix(el.Value.(*execCacheEntry).key, prefix) {
			c.removeLocked(el)
		}
		el = prev
	}
}

// evictLocked drops expired completed entries, then evicts least-recently-used
// completed entries until both limits hold. In-flight entries are never
// evicted.
func (c *execResultCache) evictLocked(now time.Time) {
	for el := c.lru.Back(); el != nil; {
		prev := el.Prev()
		e := el.Value.(*execCacheEntry)
		if e.completed && now.Sub(e.completedAt) >= c.ttl {
			c.removeLocked(el)
		}
		el = prev
	}
	for c.lru.Len() > c.maxEntries || c.bytes > c.maxBytes {
		var victim *list.Element
		for el := c.lru.Back(); el != nil; el = el.Prev() {
			if el.Value.(*execCacheEntry).completed {
				victim = el
				break
			}
		}
		if victim == nil {
			return
		}
		c.removeLocked(victim)
	}
}
