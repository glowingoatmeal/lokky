package client_test

import (
	"context"
	"fmt"
	"log"
	"net/http/httptest"
	"time"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/client"
	"github.com/glowingoatmeal/lokky/server"
)

func ExampleLock() {
	srv := httptest.NewServer(server.NewHandler(lokky.NewStore()))
	defer srv.Close()

	lokkyClient, err := client.New(srv.URL)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	lock := lokkyClient.NewLock("nightly-report")
	if err := lock.Acquire(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println("only one of us is here")
	if err := lock.Release(ctx); err != nil {
		log.Fatal(err)
	}
	// Output: only one of us is here
}
