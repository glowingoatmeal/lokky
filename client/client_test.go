package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/server"
)

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got error %v, want %v", got, want)
	}
}

// newTestClient uses an in-memory network, synctest needs it.
func newTestClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewTestServer(t, h)
	c, err := New("http://example.com/", WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientRejectsInvalidUTF8(t *testing.T) {
	c := newTestClient(t, server.NewHandler(lokky.NewStore()))
	ctx := testContext(t)
	if err := c.Put(ctx, "k", "\xff", lokky.Version{}); err == nil {
		t.Fatal("Put of invalid UTF-8 succeeded")
	}
	_, _, err := c.Get(ctx, "k")
	wantErr(t, err, lokky.ErrNoKey)
}

func TestClientPutLostReplyIsMaybe(t *testing.T) {
	st := lokky.NewStore()
	h := server.NewHandler(st)
	var calls atomic.Int32
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			// Drop the reply.
			h.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		h.ServeHTTP(w, r)
	}))
	ctx := testContext(t)
	wantErr(t, c.Put(ctx, "k", "v", lokky.Version{}), lokky.ErrMaybe)
	if value, version, _ := st.Get(ctx, "k"); value != "v" || version.Number != 1 {
		t.Fatalf("store has %q at %v, want v at 1", value, version)
	}
}

func TestClientStopsWithContext(t *testing.T) {
	synctest.Test(t, testClientStopsWithContext)
}

func testClientStopsWithContext(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, _, err := c.Get(ctx, "k")
	wantErr(t, err, context.DeadlineExceeded)
	if n := calls.Load(); n < 30 || n > 70 {
		t.Errorf("%d attempts in a minute, want 30 to 70", n)
	}
}

func TestClientPutRejectsOtherServer(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>"))
	}))
	if err := c.Put(testContext(t), "k", "v", lokky.Version{}); err == nil {
		t.Fatal("Put to another server succeeded")
	}
}

func TestClientWrongBaseURL(t *testing.T) {
	c := newTestClient(t, http.NotFoundHandler())
	_, _, err := c.Get(testContext(t), "k")
	if err == nil || errors.Is(err, lokky.ErrNoKey) {
		t.Fatalf("got %v, want an error other than lokky.ErrNoKey", err)
	}
	for _, u := range []string{"", "localhost:7070", "ftp://x", "http://"} {
		if _, err := New(u); err == nil {
			t.Errorf("New(%q) succeeded", u)
		}
	}
}

func TestClientPutTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, ctx := newTestClient(t, server.NewHandler(lokky.NewStore())), t.Context()
		wantErr(t, c.PutTTL(ctx, "k", "a", lokky.Version{}, time.Second), nil)
		time.Sleep(time.Second / 2)
		if value, version, err := c.Get(ctx, "k"); value != "a" || version.Number != 1 || err != nil {
			t.Fatalf("before the TTL: %q, %v, %v", value, version, err)
		}
		time.Sleep(time.Second)
		if value, version, err := c.Get(ctx, "k"); value != "" || version.Number != 2 || err != nil {
			t.Fatalf("after the TTL: %q, %v, %v", value, version, err)
		}
		wantErr(t, c.Put(ctx, "k", "b", lokky.Version{Number: 1}), lokky.ErrVersion)
		wantErr(t, c.Put(ctx, "k", "b", lokky.Version{Number: 2}), nil)
		time.Sleep(time.Hour)
		if value, _, _ := c.Get(ctx, "k"); value != "b" {
			t.Fatal("Put without a TTL expired")
		}
		for _, ttl := range []time.Duration{-1, 50 * 24 * time.Hour} {
			wantErr(t, c.PutTTL(ctx, "k", "x", lokky.Version{Number: 3}, ttl), lokky.ErrInvalidTTL)
		}
		wantErr(t, c.PutTTL(ctx, "k", "x", lokky.Version{Number: 3}, 1), nil) // rounds up to 1ms
		time.Sleep(time.Second)
		if value, _, _ := c.Get(ctx, "k"); value != "" {
			t.Fatal("a TTL under 1ms did not expire")
		}
	})
}
