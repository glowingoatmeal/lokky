package client

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/server"
)

func acquire(t *testing.T, lock *Lock) *Lease {
	t.Helper()
	lease, err := lock.Acquire(t.Context())
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	return lease
}

func TestLockBasics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, kv := t.Context(), lokky.NewStore()
		first, second := newLock(kv, "l"), newLock(kv, "l")

		lease := acquire(t, first)
		for _, lock := range []*Lock{first, second} { // not reentrant, and exclusive
			_, err := lock.TryAcquire(ctx)
			wantErr(t, err, ErrHeld)
		}
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_, err := second.Acquire(short)
		wantErr(t, err, context.DeadlineExceeded)

		wantErr(t, lease.Release(ctx), nil)
		wantErr(t, lease.Release(ctx), nil)
		wantErr(t, context.Cause(lease.Context()), context.Canceled)
		wantErr(t, acquire(t, second).Release(ctx), nil)
	})
}

// hookKV overrides Put and PutTTL.
type hookKV struct {
	lokky.KV
	put func(ctx context.Context, key, value string, version lokky.Version, ttl time.Duration) error
}

func (h *hookKV) Put(ctx context.Context, key, value string, version lokky.Version) error {
	return h.put(ctx, key, value, version, 0)
}

func (h *hookKV) PutTTL(ctx context.Context, key, value string, version lokky.Version, ttl time.Duration) error {
	return h.put(ctx, key, value, version, ttl)
}

// Put writes the value but returns an error.
func TestLockRecognisesOwnWrite(t *testing.T) {
	for _, answer := range []error{lokky.ErrMaybe, lokky.ErrVersion} {
		ctx, st := testContext(t), lokky.NewStore()
		kv := &hookKV{KV: st}
		kv.put = func(ctx context.Context, k, v string, ver lokky.Version, ttl time.Duration) error {
			if err := st.PutTTL(ctx, k, v, ver, ttl); err != nil {
				return err
			}
			kv.put = st.PutTTL
			return answer
		}
		lease, err := newLock(kv, "l").TryAcquire(ctx)
		if err != nil {
			t.Fatalf("after %v: TryAcquire: %v", answer, err)
		}
		wantErr(t, lease.Release(ctx), nil)
	}
}

// The test cancels ctx during Put. The write arrives before or after the cleanup.
func TestLockCancelledAcquireLeavesLockFree(t *testing.T) {
	for _, late := range []bool{false, true} {
		st := lokky.NewStore()
		ctx, cancel := context.WithCancel(testContext(t))
		var inFlight func()
		kv := &hookKV{KV: st}
		kv.put = func(_ context.Context, k, v string, ver lokky.Version, ttl time.Duration) error {
			kv.put = st.PutTTL
			inFlight = func() { _ = st.PutTTL(context.Background(), k, v, ver, ttl) }
			if !late {
				inFlight()
			}
			cancel()
			return ctx.Err()
		}
		_, err := newLock(kv, "l").Acquire(ctx)
		wantErr(t, err, context.Canceled)
		if late {
			inFlight()
		}
		lease, err := newLock(st, "l").TryAcquire(testContext(t))
		if err != nil {
			t.Fatalf("late=%v: TryAcquire: %v", late, err)
		}
		wantErr(t, lease.Release(testContext(t)), nil)
	}
}

func TestLeaseReleaseCanBeRetried(t *testing.T) {
	ctx, st := testContext(t), lokky.NewStore()
	kv := &hookKV{KV: st, put: st.PutTTL}
	lease := acquire(t, newLock(kv, "l"))
	kv.put = func(ctx context.Context, k, v string, ver lokky.Version, ttl time.Duration) error {
		kv.put = st.PutTTL
		_ = st.PutTTL(ctx, k, v, ver, ttl)
		return context.DeadlineExceeded
	}
	wantErr(t, lease.Release(ctx), context.DeadlineExceeded)
	wantErr(t, lease.Release(ctx), nil)
}

func TestLeaseRenews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kv := lokky.NewStore()
		lease := acquire(t, newLock(kv, "l"))
		time.Sleep(time.Hour)
		wantErr(t, lease.Context().Err(), nil)
		_, err := newLock(kv, "l").TryAcquire(t.Context())
		wantErr(t, err, ErrHeld)
		wantErr(t, lease.Release(t.Context()), nil)
	})
}

// The first holder cannot reach the server. The second takes over after the TTL.
func TestLeaseExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := lokky.NewStore()
		var offline atomic.Bool
		kv := &hookKV{KV: st}
		kv.put = func(ctx context.Context, k, v string, ver lokky.Version, ttl time.Duration) error {
			if offline.Load() {
				<-ctx.Done()
				return ctx.Err()
			}
			return st.PutTTL(ctx, k, v, ver, ttl)
		}
		first := acquire(t, newLock(kv, "l", WithTTL(10*time.Second)))
		offline.Store(true)

		start := time.Now()
		second := acquire(t, newLock(st, "l"))
		if took := time.Since(start); took < 10*time.Second || took > 11*time.Second {
			t.Errorf("second holder waited %v, want about 10s", took)
		}
		wantErr(t, context.Cause(first.Context()), ErrLost)

		// The first holder must not free the lock of the second.
		offline.Store(false)
		wantErr(t, first.Release(t.Context()), ErrLost)
		_, err := newLock(st, "l").TryAcquire(t.Context())
		wantErr(t, err, ErrHeld)
		wantErr(t, second.Release(t.Context()), nil)
	})
}

// The server restarts and loses the lock.
func TestLeaseLostOnRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var handler atomic.Pointer[http.Handler]
		handler.Store(new(server.NewHandler(lokky.NewStore(lokky.WithEpoch(1)))))
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			(*handler.Load()).ServeHTTP(w, r)
		}))
		for range 5 {
			wantErr(t, acquire(t, c.NewLock("l")).Release(t.Context()), nil)
		}
		lease := acquire(t, c.NewLock("l"))
		if want := (lokky.Version{Epoch: 1, Number: 11}); lease.Version != want {
			t.Errorf("first holder has version %v, want %v", lease.Version, want)
		}
		handler.Store(new(server.NewHandler(lokky.NewStore(lokky.WithEpoch(2)))))
		next := acquire(t, c.NewLock("l"))
		if want := (lokky.Version{Epoch: 2, Number: 1}); next.Version != want {
			t.Errorf("holder after the restart has version %v, want %v", next.Version, want)
		}
		<-lease.Context().Done()
		wantErr(t, context.Cause(lease.Context()), ErrLost)
		wantErr(t, lease.Release(t.Context()), ErrLost)
		wantErr(t, next.Release(t.Context()), nil)
	})
}

// The server restarts between Get and Put in Acquire.
func TestLockRestartDuringAcquire(t *testing.T) {
	ctx, kv := testContext(t), &hookKV{KV: lokky.NewStore(lokky.WithEpoch(1))}
	kv.put = func(ctx context.Context, k, v string, ver lokky.Version, ttl time.Duration) error {
		restarted := lokky.NewStore(lokky.WithEpoch(2))
		kv.KV, kv.put = restarted, restarted.PutTTL
		return restarted.PutTTL(ctx, k, v, ver, ttl)
	}
	lease, err := newLock(kv, "l").TryAcquire(ctx)
	wantErr(t, err, nil)
	if want := (lokky.Version{Epoch: 2, Number: 1}); lease.Version != want {
		t.Errorf("version %v, want %v", lease.Version, want)
	}
	wantErr(t, lease.Release(ctx), nil)
}

// flaky drops some requests and replies.
func flaky(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch rand.IntN(10) {
		case 0:
			panic(http.ErrAbortHandler)
		case 1:
			h.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			h.ServeHTTP(w, r)
		}
	})
}

// The TTL is short, so clients renew often and sometimes lose the lock.
func TestLockMutualExclusionOverFlakyHTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newTestClient(t, flaky(server.NewHandler(lokky.NewStore())))
		lock := c.NewLock("l", WithTTL(200*time.Millisecond), WithPollInterval(5*time.Millisecond))

		const workers, rounds = 8, 25
		var holders, done atomic.Int32
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for range rounds {
					lease, err := lock.Acquire(t.Context())
					if err != nil {
						t.Errorf("Acquire: %v", err)
						return
					}
					if lease.Context().Err() == nil {
						if n := holders.Add(1); n != 1 {
							t.Errorf("%d holders at once", n)
						}
						select {
						case <-time.After(500 * time.Millisecond):
							done.Add(1)
						case <-lease.Context().Done():
						}
						holders.Add(-1)
					}
					if err := lease.Release(t.Context()); err != nil && !errors.Is(err, ErrLost) {
						t.Errorf("Release: %v", err)
					}
				}
			})
		}
		wg.Wait()
		if done.Load() == 0 {
			t.Error("no worker kept the lock to the end")
		}
		t.Logf("%d of %d rounds kept the lock", done.Load(), workers*rounds)
	})
}
