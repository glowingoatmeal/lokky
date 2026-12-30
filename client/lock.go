package client

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/glowingoatmeal/lokky"
)

const (
	unlocked            = ""
	defaultPollInterval = 50 * time.Millisecond
	cleanupTimeout      = 2 * time.Second
)

// ErrNotHeld means the caller does not hold the lock.
var ErrNotHeld = errors.New("lokky: lock not held")

// Lock is a lock shared between processes. Locks with the same name
// on the same server exclude each other.
// It is safe for concurrent use and not reentrant.
//
// There is no lease. If the holder crashes, the lock stays held. If the server
// restarts, it loses the lock.
type Lock struct {
	kv   lokky.KV
	name string
	poll time.Duration

	mu      sync.Mutex
	version lokky.Version // 0 if not held
	unsure  bool          // last Release failed, result unknown
}

// LockOption configures a [Lock].
type LockOption func(*Lock)

// WithPollInterval sets how often Acquire checks a held lock. The default is
// 50ms.
func WithPollInterval(d time.Duration) LockOption {
	return func(l *Lock) {
		if d > 0 {
			l.poll = d
		}
	}
}

// NewLock returns a lock with the given name. The server stores it under the
// key name.
func (c *Client) NewLock(name string, opts ...LockOption) *Lock {
	return newLock(c, name, opts...)
}

func newLock(kv lokky.KV, name string, opts ...LockOption) *Lock {
	l := &Lock{kv: kv, name: name, poll: defaultPollInterval}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

// Acquire waits for the lock until ctx ends.
func (l *Lock) Acquire(ctx context.Context) error {
	for {
		ok, err := l.TryAcquire(ctx)
		if ok || err != nil {
			return err
		}
		if err := sleep(ctx, l.poll); err != nil {
			return err
		}
	}
}

// TryAcquire takes the lock if it is free. It returns false if someone holds it.
func (l *Lock) TryAcquire(ctx context.Context) (bool, error) {
	value, version, err := l.kv.Get(ctx, l.name)
	if err != nil && !errors.Is(err, lokky.ErrNoKey) {
		return false, err
	}
	if value != unlocked {
		return false, nil
	}

	// New token per attempt, goroutines can share this Lock.
	token := rand.Text()
	err = l.kv.Put(ctx, l.name, token, version)
	if errors.Is(err, lokky.ErrNoKey) {
		return false, nil // server restarted
	}
	won := err == nil
	if errors.Is(err, lokky.ErrMaybe) || errors.Is(err, lokky.ErrVersion) {
		// Check if the server applied our write. A proxy can resend the
		// request, so check on ErrVersion too.
		won, err = l.holds(ctx, token)
	}
	if err != nil {
		l.abandon(ctx, token, version)
		return false, err
	}
	if won {
		l.setHeld(version + 1)
	}
	return won, nil
}

// Release frees the lock. On errors other than ErrNotHeld, call it again.
func (l *Lock) Release(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.version == 0 {
		return ErrNotHeld
	}
	err := l.kv.Put(ctx, l.name, unlocked, l.version)
	switch {
	case err == nil, errors.Is(err, lokky.ErrMaybe):
		// Only the holder writes to a held lock, so ErrMaybe means it was our
		// write.
		err = nil
	case errors.Is(err, lokky.ErrVersion), errors.Is(err, lokky.ErrNoKey):
		err = ErrNotHeld
		if l.unsure {
			err = nil // the last Release worked
		}
	default:
		l.unsure = true
		return err
	}
	l.version, l.unsure = 0, false
	return err
}

func (l *Lock) setHeld(v lokky.Version) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.version, l.unsure = v, false
}

func (l *Lock) holds(ctx context.Context, token string) (bool, error) {
	value, _, err := l.kv.Get(ctx, l.name)
	if errors.Is(err, lokky.ErrNoKey) {
		return false, nil
	}
	return value == token, err
}

// abandon frees the lock after a failed Put with unknown result.
func (l *Lock) abandon(ctx context.Context, token string, version lokky.Version) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	// If this Put succeeds, our late write fails with ErrVersion.
	if l.kv.Put(ctx, l.name, unlocked, version) == nil {
		return
	}
	if won, err := l.holds(ctx, token); err == nil && won {
		_ = l.kv.Put(ctx, l.name, unlocked, version+1)
	}
}
