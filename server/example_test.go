package server_test

import (
	"context"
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
	if err := lock.Acquire(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println("acquired")
	if err := lock.Release(ctx); err != nil {
		log.Fatal(err)
	}
	// Output: acquired
}
