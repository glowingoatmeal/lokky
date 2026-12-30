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
	testKV(t, lokky.NewStore(), 0)
	testKV(t, lokky.NewStore(lokky.WithEpoch(7)), 7)
}

// Uses a real network and the default HTTP client.
func TestClient(t *testing.T) {
	srv := httptest.NewTestServer(t, server.NewHandler(lokky.NewStore(lokky.WithEpoch(7))))
	srv.Start()
	c, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	testKV(t, c, 7)
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got error %v, want %v", got, want)
	}
}

func testKV(t *testing.T, kv lokky.KV, epoch uint64) {
	t.Helper()
	at := func(number uint64) lokky.Version { return lokky.Version{Epoch: epoch, Number: number} }
	ctx := t.Context()
	_, missing, err := kv.Get(ctx, "k")
	wantErr(t, err, lokky.ErrNoKey)
	wantErr(t, kv.Put(ctx, "k", "a", at(1)), lokky.ErrNoKey)
	if missing != at(0) {
		t.Fatalf("version of a missing key = %v, want %v", missing, at(0))
	}
	wantErr(t, kv.Put(ctx, "k", "a", lokky.Version{Epoch: epoch + 1}), lokky.ErrVersion)
	wantErr(t, kv.Put(ctx, "other", "a", at(0)), nil)
	wantErr(t, kv.Put(ctx, "k", "a", lokky.Version{}), nil)
	wantErr(t, kv.Put(ctx, "k", "b", lokky.Version{}), lokky.ErrVersion)
	wantErr(t, kv.Put(ctx, "k", "b", at(1)), nil)
	value, version, err := kv.Get(ctx, "k")
	if value != "b" || version != at(2) || err != nil {
		t.Fatalf("Get = %q, %v, %v; want b, %v, nil", value, version, err, at(2))
	}
	wantErr(t, kv.Put(ctx, "", "x", lokky.Version{}), lokky.ErrInvalidKey)
	_, _, err = kv.Get(ctx, "")
	wantErr(t, err, lokky.ErrInvalidKey)
	for _, key := range []string{".", "..", "a/b", "/", `"`, "a\nb", "a b", "a?b#c", "100%", "%2F", "ключ", "a/../b"} {
		if err := kv.Put(ctx, key, key, lokky.Version{}); err != nil {
			t.Errorf("Put(%q): %v", key, err)
		}
		if got, _, err := kv.Get(ctx, key); got != key || err != nil {
			t.Errorf("Get(%q) = %q, %v", key, got, err)
		}
	}
}

func TestVersionText(t *testing.T) {
	var version lokky.Version
	if err := version.UnmarshalText([]byte("7-12")); err != nil || version != (lokky.Version{Epoch: 7, Number: 12}) {
		t.Fatalf("UnmarshalText = %v, %v", version, err)
	}
	if version.String() != "7-12" {
		t.Fatalf("String = %q", version)
	}
	for _, text := range []string{"", "7", "-", "7-", "-1", "7-1-2", "a-1", "7--1", "7.1"} {
		if err := version.UnmarshalText([]byte(text)); err == nil {
			t.Errorf("UnmarshalText(%q) succeeded", text)
		}
	}
}
