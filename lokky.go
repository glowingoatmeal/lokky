// Package lokky is a single-node lock service and versioned key/value store
// over HTTP.
//
// This package holds the KV interface, errors and in-memory store.
// See client for the HTTP client and lock, and server for the HTTP server.
package lokky

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Version identifies a write to a key. Later writes have higher versions: compare
// Epoch first, then Number. The text form is "7-12".
type Version struct {
	Epoch  uint64 // goes up when the server restarts, see [WithEpoch]
	Number uint64 // number of writes to the key, 0 if the key does not exist
}

// String returns the text form of v.
func (v Version) String() string {
	return fmt.Sprintf("%d-%d", v.Epoch, v.Number)
}

// MarshalText returns the text form of v.
func (v Version) MarshalText() ([]byte, error) {
	return []byte(v.String()), nil
}

// UnmarshalText parses the text form.
func (v *Version) UnmarshalText(text []byte) error {
	epoch, number, _ := strings.Cut(string(text), "-")
	parsedEpoch, err1 := strconv.ParseUint(epoch, 10, 64)
	parsedNumber, err2 := strconv.ParseUint(number, 10, 64)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("lokky: invalid version %q", text)
	}
	*v = Version{Epoch: parsedEpoch, Number: parsedNumber}
	return nil
}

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
	// Get returns the value and version of key. If the key does not exist, it
	// returns ErrNoKey and the version to create the key with.
	Get(ctx context.Context, key string) (string, Version, error)

	// Put writes value if version matches the current version of key.
	// It adds 1 to Version.Number. Use Version{} to create a key.
	Put(ctx context.Context, key, value string, version Version) error

	// PutTTL is Put with a time limit. After ttl, the store clears the value
	// and adds 1 to Version.Number. A ttl of 0 means no limit.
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
	epoch   uint64
	mu      sync.RWMutex
	entries map[string]entry
}

var _ KV = (*Store)(nil)

// StoreOption configures a [Store].
type StoreOption func(*Store)

// WithEpoch sets the epoch of all versions. Pass a higher number each time the
// program starts, so that versions never repeat. The default is 0.
func WithEpoch(epoch uint64) StoreOption {
	return func(s *Store) { s.epoch = epoch }
}

// NewStore returns an empty Store.
func NewStore(opts ...StoreOption) *Store {
	s := &Store{entries: make(map[string]entry)}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Get implements [KV].
func (s *Store) Get(ctx context.Context, key string) (string, Version, error) {
	if err := ctx.Err(); err != nil {
		return "", Version{}, err
	}
	if key == "" {
		return "", Version{}, ErrInvalidKey
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.load(key)
	if !ok {
		return "", e.version, ErrNoKey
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
	create := !ok && version == (Version{})
	if !ok && version.Number != 0 {
		return ErrNoKey
	}
	if !create && e.version != version {
		return ErrVersion
	}
	e = entry{value: value, version: e.version.next()}
	if ttl > 0 {
		e.expires = time.Now().Add(ttl)
	}
	s.entries[key] = e
	return nil
}

// load returns the entry for key. An expired entry has no value and the next
// version. A missing entry has Number 0.
// The caller must hold s.mu.
func (s *Store) load(key string) (entry, bool) {
	e, ok := s.entries[key]
	if !e.expires.IsZero() && time.Now().After(e.expires) {
		return entry{version: e.version.next()}, true
	}
	if !ok {
		e.version.Epoch = s.epoch
	}
	return e, ok
}

func (v Version) next() Version {
	v.Number++
	return v
}
