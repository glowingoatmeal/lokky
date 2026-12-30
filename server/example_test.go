package server_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/client"
	"github.com/glowingoatmeal/lokky/server"
)

// Add lokky to an existing HTTP service under a path prefix.
func ExampleNewHandler_mount() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(writer http.ResponseWriter, request *http.Request) {
		fmt.Fprint(writer, "ok")
	})
	mux.Handle("/lokky/", http.StripPrefix("/lokky", server.NewHandler(lokky.NewStore())))

	service := httptest.NewServer(mux)
	defer service.Close()

	lokkyClient, err := client.New(service.URL + "/lokky")
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	lock := lokkyClient.NewLock("nightly-report")
	lease, err := lock.Acquire(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("acquired")
	if err := lease.Release(ctx); err != nil {
		log.Fatal(err)
	}
	// Output: acquired
}

// Build your own API on top of a lokky store.
func Example_customAPI() {
	var store lokky.KV = lokky.NewStore()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /settings/{name}", func(writer http.ResponseWriter, request *http.Request) {
		value, _, err := store.Get(request.Context(), request.PathValue("name"))
		if errors.Is(err, lokky.ErrNoKey) {
			http.Error(writer, "setting not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(writer, "internal error", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(writer, value)
	})

	if err := store.Put(context.Background(), "theme", "dark", lokky.Version{}); err != nil {
		log.Fatal(err)
	}
	for _, path := range []string{"/settings/theme", "/settings/font"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		fmt.Println(response.Code, response.Body)
	}
	// Output:
	// 200 dark
	// 404 setting not found
}
