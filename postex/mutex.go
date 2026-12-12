package postex

import "sync"

// KeyedMutex serializes work per connection in this process. P1 runs a single
// panel instance; P5 replaces it with pg_try_advisory_lock.
type KeyedMutex struct {
	mu    sync.Mutex
	locks map[int64]*keyedEntry
}

type keyedEntry struct {
	mu   sync.Mutex
	refs int
}

func NewKeyedMutex() *KeyedMutex {
	return &KeyedMutex{locks: map[int64]*keyedEntry{}}
}

// Lock returns the unlock function. Callers must always call it.
func (m *KeyedMutex) Lock(key int64) func() {
	m.mu.Lock()
	entry := m.locks[key]
	if entry == nil {
		entry = &keyedEntry{}
		m.locks[key] = entry
	}
	entry.refs++
	m.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		m.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(m.locks, key)
		}
		m.mu.Unlock()
	}
}
