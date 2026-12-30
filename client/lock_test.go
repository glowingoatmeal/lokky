package client

import (
	"context"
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

func TestLockBasics(t *testing.T) { synctest.Test(t, testLockBasics) }

func testLockBasics(t *testing.T) {
	ctx, kv := testContext(t), server.NewStore()
	a, b := NewLock(kv, "l"), NewLock(kv, "l", WithPollInterval(time.Millisecond))

	wantErr(t, a.Release(ctx), ErrNotHeld)
	wantErr(t, a.Acquire(ctx), nil)
	for _, l := range []*Lock{a, b} { // not reentrant, and exclusive
		if ok, err := l.TryAcquire(ctx); ok || err != nil {
			t.Fatalf("TryAcquire on a held lock = %v, %v", ok, err)
		}
	}
	wantErr(t, b.Release(ctx), ErrNotHeld)

	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	wantErr(t, b.Acquire(short), context.DeadlineExceeded)

	wantErr(t, a.Release(ctx), nil)
	wantErr(t, a.Release(ctx), ErrNotHeld)
	wantErr(t, b.Acquire(ctx), nil)
	wantErr(t, b.Release(ctx), nil)
}

// hookKV overrides Put.
type hookKV struct {
	lokky.KV
	put func(ctx context.Context, key, value string, version lokky.Version) error
}

func (h *hookKV) Put(ctx context.Context, key, value string, version lokky.Version) error {
	return h.put(ctx, key, value, version)
}

// Put writes the value but returns an error.
func TestLockRecognisesOwnWrite(t *testing.T) {
	for _, answer := range []error{lokky.ErrMaybe, lokky.ErrVersion} {
		ctx, st := testContext(t), server.NewStore()
		kv := &hookKV{KV: st}
		kv.put = func(ctx context.Context, k, v string, ver lokky.Version) error {
			if err := st.Put(ctx, k, v, ver); err != nil {
				return err
			}
			kv.put = st.Put
			return answer
		}
		l := NewLock(kv, "l")
		if ok, err := l.TryAcquire(ctx); !ok || err != nil {
			t.Fatalf("after %v: TryAcquire = %v, %v; want true, nil", answer, ok, err)
		}
		wantErr(t, l.Release(ctx), nil)
	}
}

// The test cancels ctx during Put. The write arrives before or after the cleanup.
func TestLockCancelledAcquireLeavesLockFree(t *testing.T) {
	for _, late := range []bool{false, true} {
		st := server.NewStore()
		ctx, cancel := context.WithCancel(testContext(t))
		var inFlight func()
		kv := &hookKV{KV: st}
		kv.put = func(_ context.Context, k, v string, ver lokky.Version) error {
			kv.put = st.Put
			inFlight = func() { _ = st.Put(context.Background(), k, v, ver) }
			if !late {
				inFlight()
			}
			cancel()
			return ctx.Err()
		}
		wantErr(t, NewLock(kv, "l").Acquire(ctx), context.Canceled)
		if late {
			inFlight()
		}
		if ok, err := NewLock(st, "l").TryAcquire(testContext(t)); !ok || err != nil {
			t.Fatalf("late=%v: TryAcquire = %v, %v; want true, nil", late, ok, err)
		}
	}
}

func TestLockReleaseCanBeRetried(t *testing.T) {
	ctx, st := testContext(t), server.NewStore()
	kv := &hookKV{KV: st, put: st.Put}
	l := NewLock(kv, "l")
	wantErr(t, l.Acquire(ctx), nil)
	kv.put = func(ctx context.Context, k, v string, ver lokky.Version) error {
		kv.put = st.Put
		_ = st.Put(ctx, k, v, ver)
		return context.DeadlineExceeded
	}
	wantErr(t, l.Release(ctx), context.DeadlineExceeded)
	wantErr(t, l.Release(ctx), nil)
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

// No synctest here. Release sleeps with the mutex held, which stops the fake clock.
func TestLockMutualExclusionOverFlakyHTTP(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t, flaky(server.NewHandler(server.NewStore())))
	shared := NewLock(c, "l", WithPollInterval(time.Millisecond))

	const workers, rounds = 8, 10
	var holders atomic.Int32
	var wg sync.WaitGroup
	for i := range workers {
		l := shared // half of the workers share one Lock
		if i%2 == 0 {
			l = NewLock(c, "l", WithPollInterval(time.Millisecond))
		}
		wg.Go(func() {
			for range rounds {
				if err := l.Acquire(ctx); err != nil {
					t.Errorf("Acquire: %v", err)
					return
				}
				if n := holders.Add(1); n != 1 {
					t.Errorf("%d holders at once", n)
				}
				time.Sleep(time.Millisecond)
				holders.Add(-1)
				if err := l.Release(ctx); err != nil {
					t.Errorf("Release: %v", err)
				}
			}
		})
	}
	wg.Wait()
}
