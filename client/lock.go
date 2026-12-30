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
	defaultTTL          = 30 * time.Second
	defaultPollInterval = 50 * time.Millisecond
	cleanupTimeout      = 2 * time.Second
)

var (
	// ErrHeld means another client holds the lock.
	ErrHeld = errors.New("lokky: another client holds the lock")

	// ErrLost means the client lost the lock before it released it.
	ErrLost = errors.New("lokky: lock lost")
)

// Lock is a lock shared between processes. Locks with the same name on the same
// server exclude each other. It is safe for concurrent use and not reentrant.
type Lock struct {
	kv   lokky.KV
	name string
	ttl  time.Duration
	poll time.Duration
}

// LockOption configures a [Lock].
type LockOption func(*Lock)

// WithTTL sets how long the server keeps the lock after the holder stops
// renewing it. The default is 30 seconds.
func WithTTL(d time.Duration) LockOption {
	return func(l *Lock) { l.ttl = d }
}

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
	l := &Lock{kv: kv, name: name, ttl: defaultTTL, poll: defaultPollInterval}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

// Acquire waits for the lock until ctx ends.
func (l *Lock) Acquire(ctx context.Context) (*Lease, error) {
	for {
		lease, err := l.TryAcquire(ctx)
		if !errors.Is(err, ErrHeld) {
			return lease, err
		}
		if err := sleep(ctx, l.poll); err != nil {
			return nil, err
		}
	}
}

// TryAcquire takes the lock if it is free. It returns ErrHeld if another client
// holds it.
func (l *Lock) TryAcquire(ctx context.Context) (*Lease, error) {
	value, version, err := l.kv.Get(ctx, l.name)
	if err != nil && !errors.Is(err, lokky.ErrNoKey) {
		return nil, err
	}
	if value != unlocked {
		return nil, ErrHeld
	}

	token := rand.Text()
	start := time.Now()
	base := version
	err = l.kv.PutTTL(ctx, l.name, token, base, l.ttl)
	if errors.Is(err, lokky.ErrNoKey) {
		return l.TryAcquire(ctx) // server restarted
	}
	if errors.Is(err, lokky.ErrMaybe) || errors.Is(err, lokky.ErrVersion) {
		// Check if the server applied our write. A proxy can resend the
		// request, so check on ErrVersion too.
		value, version, err = l.kv.Get(ctx, l.name)
		if errors.Is(err, lokky.ErrNoKey) {
			return l.TryAcquire(ctx) // server restarted
		}
		if err == nil && value != token {
			return nil, ErrHeld
		}
	} else {
		version.Number++
	}
	if err != nil {
		l.abandon(ctx, token, base)
		return nil, err
	}
	return l.newLease(ctx, token, version, start.Add(l.ttl)), nil
}

// abandon frees the lock after a failed Put with unknown result.
func (l *Lock) abandon(ctx context.Context, token string, version lokky.Version) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	// If this Put succeeds, our late write fails with ErrVersion.
	if l.kv.Put(ctx, l.name, unlocked, version) == nil {
		return
	}
	if value, current, err := l.kv.Get(ctx, l.name); err == nil && value == token {
		_ = l.kv.Put(ctx, l.name, unlocked, current)
	}
}

// Lease is a held lock. It renews itself until Release.
type Lease struct {
	// Version is the version of the lock when the client acquired it. Use it as
	// a fencing token if the server sets an epoch.
	Version lokky.Version

	lock  *Lock
	token string

	ctx       context.Context
	cancel    context.CancelCauseFunc
	stopRenew context.CancelFunc
	renewDone chan struct{}

	mu       sync.Mutex
	released bool
	unsure   bool // a Put in Release failed, result unknown
}

func (l *Lock) newLease(ctx context.Context, token string, version lokky.Version, deadline time.Time) *Lease {
	lease := &Lease{Version: version, lock: l, token: token, renewDone: make(chan struct{})}
	lease.ctx, lease.cancel = context.WithCancelCause(ctx)

	// Renew until Release, even if ctx ends first.
	renewCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	lease.stopRenew = stop
	go lease.renew(renewCtx, version, deadline)
	return lease
}

// Context returns a context for work under the lock. It ends when the client
// loses the lock, when it calls Release, or when the context given to Acquire
// ends. If the client lost the lock, [context.Cause] returns ErrLost.
func (l *Lease) Context() context.Context {
	return l.ctx
}

// Release frees the lock. It returns ErrLost if the client lost the lock before.
// If Release fails with another error, the lock frees itself after the TTL.
func (l *Lease) Release(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}
	l.stopRenew()
	<-l.renewDone
	l.cancel(nil)

	kv, name := l.lock.kv, l.lock.name
	for {
		value, version, err := kv.Get(ctx, name)
		if err != nil && !errors.Is(err, lokky.ErrNoKey) {
			return err
		}
		if value != l.token {
			l.released = true
			if l.unsure {
				return nil // an earlier Put worked
			}
			return ErrLost
		}
		err = kv.Put(ctx, name, unlocked, version)
		switch {
		case err == nil:
			l.released = true
			return nil
		case errors.Is(err, lokky.ErrVersion), errors.Is(err, lokky.ErrNoKey):
			// A late renewal changed the version, or the lease expired.
		case errors.Is(err, lokky.ErrMaybe):
			l.unsure = true
		default:
			l.unsure = true
			return err
		}
	}
}

// renew extends the lease until ctx ends or the client loses the lock. deadline
// is the earliest time the server can expire the lease.
func (l *Lease) renew(ctx context.Context, version lokky.Version, deadline time.Time) {
	defer close(l.renewDone)
	for {
		if sleep(ctx, min(l.lock.ttl/3, max(0, time.Until(deadline)))) != nil {
			return
		}
		start := time.Now()
		err := l.extend(ctx, &version, deadline)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			deadline = start.Add(l.lock.ttl)
		case errors.Is(err, ErrLost), !time.Now().Before(deadline):
			l.cancel(ErrLost)
			return
		}
	}
}

// extend writes the token again with a new TTL.
func (l *Lease) extend(ctx context.Context, version *lokky.Version, deadline time.Time) error {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	kv, name := l.lock.kv, l.lock.name
	for {
		err := kv.PutTTL(ctx, name, l.token, *version, l.lock.ttl)
		if err == nil {
			version.Number++
			return nil
		}
		if errors.Is(err, lokky.ErrNoKey) {
			return ErrLost // server restarted
		}
		if !errors.Is(err, lokky.ErrMaybe) && !errors.Is(err, lokky.ErrVersion) {
			return err
		}
		// An earlier write can be ours. Read the version and write again.
		value, current, err := kv.Get(ctx, name)
		if errors.Is(err, lokky.ErrNoKey) || (err == nil && value != l.token) {
			return ErrLost
		}
		if err != nil {
			return err
		}
		*version = current
	}
}
