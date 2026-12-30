package lokky_test

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/client"
	"github.com/glowingoatmeal/lokky/server"
)

func TestStore(t *testing.T) {
	testKV(t, server.NewStore())
}

// Uses a real network and the default HTTP client.
func TestClient(t *testing.T) {
	srv := httptest.NewTestServer(t, server.NewHandler(server.NewStore()))
	srv.Start()
	c, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	testKV(t, c)
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got error %v, want %v", got, want)
	}
}

func testKV(t *testing.T, kv lokky.KV) {
	t.Helper()
	ctx := t.Context()
	_, _, err := kv.Get(ctx, "k")
	wantErr(t, err, lokky.ErrNoKey)
	wantErr(t, kv.Put(ctx, "k", "a", 1), lokky.ErrNoKey)
	wantErr(t, kv.Put(ctx, "k", "a", 0), nil)
	wantErr(t, kv.Put(ctx, "k", "b", 0), lokky.ErrVersion)
	wantErr(t, kv.Put(ctx, "k", "b", 1), nil)
	value, version, err := kv.Get(ctx, "k")
	if value != "b" || version != 2 || err != nil {
		t.Fatalf("Get = %q, %d, %v; want b, 2, nil", value, version, err)
	}
	wantErr(t, kv.Put(ctx, "", "x", 0), lokky.ErrInvalidKey)
	_, _, err = kv.Get(ctx, "")
	wantErr(t, err, lokky.ErrInvalidKey)
	for _, key := range []string{".", "..", "a/b", "/", `"`, "a\nb", "a b", "a?b#c", "100%", "%2F", "ключ", "a/../b"} {
		if err := kv.Put(ctx, key, key, 0); err != nil {
			t.Errorf("Put(%q): %v", key, err)
		}
		if got, _, err := kv.Get(ctx, key); got != key || err != nil {
			t.Errorf("Get(%q) = %q, %v", key, got, err)
		}
	}
}
