package lokky

import (
	"context"
	"sync"
)

type entry struct {
	value   string
	version Version
}

// Store is an in-memory [KV]. It is safe for concurrent use.
// A restart loses all data.
type Store struct {
	mu      sync.RWMutex
	entries map[string]entry
}

var _ KV = (*Store)(nil)

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{entries: make(map[string]entry)}
}

// Get implements [KV].
func (s *Store) Get(ctx context.Context, key string) (string, Version, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if key == "" {
		return "", 0, ErrInvalidKey
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[key]
	if !ok {
		return "", 0, ErrNoKey
	}
	return e.value, e.version, nil
}

// Put implements [KV]. It never returns [ErrMaybe].
func (s *Store) Put(ctx context.Context, key, value string, version Version) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if key == "" {
		return ErrInvalidKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok && version != 0 {
		return ErrNoKey
	}
	if e.version != version {
		return ErrVersion
	}
	s.entries[key] = entry{value: value, version: version + 1}
	return nil
}
