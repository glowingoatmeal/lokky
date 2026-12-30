// Package lokky is a versioned key/value store and distributed lock over HTTP.
//
// This package holds the KV interface and errors.
// See client for the HTTP client and lock, and server for the HTTP server.
package lokky

import (
	"context"
	"errors"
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

	// ErrInvalidKey means the key is "", "." or "..".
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

// CheckKey returns ErrInvalidKey if a URL path cannot hold key.
func CheckKey(key string) error {
	if key == "" || key == "." || key == ".." {
		return ErrInvalidKey
	}
	return nil
}
