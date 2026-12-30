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
	c := newTestClient(t, server.NewHandler(server.NewStore()))
	ctx := testContext(t)
	if err := c.Put(ctx, "k", "\xff", 0); err == nil {
		t.Fatal("Put of invalid UTF-8 succeeded")
	}
	_, _, err := c.Get(ctx, "k")
	wantErr(t, err, lokky.ErrNoKey)
}

func TestClientPutLostReplyIsMaybe(t *testing.T) {
	st := server.NewStore()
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
	wantErr(t, c.Put(ctx, "k", "v", 0), lokky.ErrMaybe)
	if value, version, _ := st.Get(ctx, "k"); value != "v" || version != 1 {
		t.Fatalf("store has %q at %d, want v at 1", value, version)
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
	if err := c.Put(testContext(t), "k", "v", 0); err == nil {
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
