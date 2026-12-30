// Package lokky is a single-node lock service and versioned key/value store
// over HTTP.
//
// This package holds the KV interface, errors and in-memory store.
// See client for the HTTP client and lock, and server for the HTTP server.
package lokky

import (
	"context"
	"errors"
	"sync"
)

// Version is the number of writes made to a key. Version 0 means no key.
type Version uint64

var (
	// ErrNoKey means the key does not exist.
	ErrNoKey = errors.New("lokky: no such key")

	// ErrVersion means the version does not match. Put wrote nothing.
	ErrVersion = errors.New("lokky: version mismatch")

	// ErrMaybe means Put does not know if the server applied the write.
	// Call Get to check.
	ErrMaybe = errors.New("lokky: write result unknown")

	// ErrInvalidKey means the key is empty.
	ErrInvalidKey = errors.New("lokky: invalid key")
)

// KV is a versioned key/value store.
type KV interface {
	// Get returns the value and version of key, or ErrNoKey.
	Get(ctx context.Context, key string) (string, Version, error)

	// Put writes value if version matches the current version of key.
	// The new version is version+1. Use version 0 to create a key.
	Put(ctx context.Context, key, value string, version Version) error
}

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
