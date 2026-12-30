// Command lokky runs the lokky server.
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/server"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:7070", "address to listen on")
	epoch := flag.Uint64("epoch", 0, "version prefix, pass a higher number on each start")
	flag.Parse()
	if err := run(*addr, *epoch); err != nil {
		slog.Error("server failed", "err", err)
		os.Exit(1)
	}
}

func run(addr string, epoch uint64) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:         addr,
		Handler:      server.NewHandler(lokky.NewStore(lokky.WithEpoch(epoch))),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", addr, "epoch", epoch)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down", "cause", context.Cause(ctx))
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
