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
	"time"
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

	// ErrInvalidTTL means the TTL is negative or too large.
	ErrInvalidTTL = errors.New("lokky: invalid TTL")
)

// KV is a versioned key/value store.
type KV interface {
	// Get returns the value and version of key, or ErrNoKey.
	Get(ctx context.Context, key string) (string, Version, error)

	// Put writes value if version matches the current version of key.
	// The new version is version+1. Use version 0 to create a key.
	Put(ctx context.Context, key, value string, version Version) error

	// PutTTL is Put with a time limit. After ttl, the store clears the value
	// and adds 1 to the version. A ttl of 0 means no limit.
	PutTTL(ctx context.Context, key, value string, version Version, ttl time.Duration) error
}

type entry struct {
	value   string
	version Version
	expires time.Time // zero if the entry does not expire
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
	e, ok := s.load(key)
	if !ok {
		return "", 0, ErrNoKey
	}
	return e.value, e.version, nil
}

// Put implements [KV]. It never returns [ErrMaybe].
func (s *Store) Put(ctx context.Context, key, value string, version Version) error {
	return s.PutTTL(ctx, key, value, version, 0)
}

// PutTTL implements [KV]. It never returns [ErrMaybe].
func (s *Store) PutTTL(ctx context.Context, key, value string, version Version, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if key == "" {
		return ErrInvalidKey
	}
	if ttl < 0 {
		return ErrInvalidTTL
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.load(key)
	if !ok && version != 0 {
		return ErrNoKey
	}
	if e.version != version {
		return ErrVersion
	}
	e = entry{value: value, version: version + 1}
	if ttl > 0 {
		e.expires = time.Now().Add(ttl)
	}
	s.entries[key] = e
	return nil
}

// load returns the entry for key. An expired entry has no value and version+1.
// The caller must hold s.mu.
func (s *Store) load(key string) (entry, bool) {
	e, ok := s.entries[key]
	if !e.expires.IsZero() && time.Now().After(e.expires) {
		return entry{version: e.version + 1}, true
	}
	return e, ok
}
