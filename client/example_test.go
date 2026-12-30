package client_test

import (
	"context"
	"fmt"
	"log"
	"net/http/httptest"
	"time"

	"github.com/glowingoatmeal/lokky/client"
	"github.com/glowingoatmeal/lokky/server"
)

func ExampleLock() {
	srv := httptest.NewServer(server.NewHandler(server.NewStore()))
	defer srv.Close()

	c, err := client.New(srv.URL)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	l := client.NewLock(c, "nightly-report")
	if err := l.Acquire(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println("only one of us is here")
	if err := l.Release(ctx); err != nil {
		log.Fatal(err)
	}
	// Output: only one of us is here
}
