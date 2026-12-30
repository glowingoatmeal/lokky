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
	lease, err := lock.Acquire(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("only one of us is here")
	if err := lease.Release(ctx); err != nil {
		log.Fatal(err)
	}
	// Output: only one of us is here
}

// Use the lock version as a fencing token. Each new holder has a higher version,
// also after a server restart with a higher epoch.
func ExampleLease_fencing() {
	srv := httptest.NewServer(server.NewHandler(lokky.NewStore(lokky.WithEpoch(7))))
	defer srv.Close()

	lokkyClient, err := client.New(srv.URL)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	lock := lokkyClient.NewLock("nightly-report")
	for range 2 {
		lease, err := lock.Acquire(ctx)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(lease.Version)
		if err := lease.Release(ctx); err != nil {
			log.Fatal(err)
		}
	}
	// Output:
	// 7-1
	// 7-3
}
