package server

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

type queryCacheEntry struct {
	expires time.Time
	value   any
}

// cachedJSONRead is kept in a small, explicit wrapper so cache keys always
// contain the global data version and the caller's permission subject.
func (s *Server) cachedJSONRead(
	ctx context.Context,
	principal *Principal,
	namespace string,
	query url.Values,
	ttl time.Duration,
	load func() (any, error),
) (any, error) {
	identity := "anonymous"
	if principal != nil && principal.User != nil {
		identity = fmt.Sprintf("%d:%s", principal.User.ID, principal.User.Role)
	}
	var version int64
	if s.m != nil && s.m.pg != nil {
		value, err := s.m.pg.CurrentDataVersion(ctx)
		if err != nil {
			return nil, err
		}
		version = value
	}
	key := fmt.Sprintf("%s|v%d|%s|%s", namespace, version, identity, query.Encode())
	now := time.Now()
	s.readCacheMu.Lock()
	if entry, ok := s.readCache[key]; ok && entry.expires.After(now) {
		s.readCacheMu.Unlock()
		return entry.value, nil
	}
	if len(s.readCache) > 1024 {
		for itemKey, entry := range s.readCache {
			if !entry.expires.After(now) {
				delete(s.readCache, itemKey)
			}
		}
	}
	s.readCacheMu.Unlock()
	value, err := load()
	if err != nil {
		return nil, err
	}
	s.readCacheMu.Lock()
	if s.readCache == nil {
		s.readCache = map[string]queryCacheEntry{}
	}
	s.readCache[key] = queryCacheEntry{expires: now.Add(ttl), value: value}
	s.readCacheMu.Unlock()
	return value, nil
}
