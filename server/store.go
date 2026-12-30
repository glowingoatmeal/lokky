package server

import (
	"context"
	"sync"

	"github.com/glowingoatmeal/lokky"
)

type entry struct {
	value   string
	version lokky.Version
}

// Store is an in-memory [lokky.KV]. It is safe for concurrent use.
// A restart loses all data.
type Store struct {
	mu      sync.RWMutex
	entries map[string]entry
}

var _ lokky.KV = (*Store)(nil)

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{entries: make(map[string]entry)}
}

// Get implements [lokky.KV].
func (s *Store) Get(ctx context.Context, key string) (string, lokky.Version, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if err := lokky.CheckKey(key); err != nil {
		return "", 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[key]
	if !ok {
		return "", 0, lokky.ErrNoKey
	}
	return e.value, e.version, nil
}

// Put implements [lokky.KV]. It never returns [lokky.ErrMaybe].
func (s *Store) Put(ctx context.Context, key, value string, version lokky.Version) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := lokky.CheckKey(key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok && version != 0 {
		return lokky.ErrNoKey
	}
	if e.version != version {
		return lokky.ErrVersion
	}
	s.entries[key] = entry{value: value, version: version + 1}
	return nil
}
