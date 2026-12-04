// Command vibe-training runs the training app server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	// Embeds the zone database so TZ works in the distroless image.
	_ "time/tzdata"

	"github.com/dianabarsan/vibe-training/internal/auth"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/internal/store"
	"github.com/dianabarsan/vibe-training/web"
)

const hashPasswordCommand = "hash-password"

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run is separate from main so subcommands can be dispatched before the
// configuration is loaded.
func run(args []string) error {
	if len(args) > 0 && args[0] == hashPasswordCommand {
		return auth.WriteHash(os.Stdin, os.Stdout)
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	logger := newLogger(cfg)
	// Handlers log through the package-level slog functions.
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("DATABASE_PATH: %w", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}()

	// Deferred after the store, so the worker stops before the store closes.
	workerCtx, stopWorker := context.WithCancel(ctx)
	var workerDone sync.WaitGroup
	defer workerDone.Wait()
	defer stopWorker()
	worker := newWorker(cfg, st, logger)
	workerDone.Go(func() { worker.Run(workerCtx) })

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg, web.Dist, server.NewDataSource(worker, st)),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.Info("listening", "port", cfg.Port)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// newWorker builds the sync worker. Without a Garmin key it gets no Garmin
// client and reports "not connected".
func newWorker(cfg config.Config, st *store.Store, logger *slog.Logger) *garminsync.Worker {
	counter := &garminsync.RequestCounter{}
	var g garminsync.Garmin
	if cfg.GarminAPIKey != "" {
		g = garminsync.NewGarmin(cfg.GarminAPIKey, counter)
	}
	return garminsync.New(st, g, counter, cfg.Location, logger, time.Now)
}

func newLogger(cfg config.Config) *slog.Logger {
	if cfg.OnFly {
		return slog.New(slog.NewJSONHandler(os.Stderr, nil))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}
