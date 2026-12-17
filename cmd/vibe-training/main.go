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
	"strings"
	"syscall"
	"time"
	// Embeds the zone database so TZ works in the distroless image.
	_ "time/tzdata"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/health"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
	"github.com/dianabarsan/vibe-training/internal/memories"
	// Registers search_past; search has no routes, so nothing else imports it.
	_ "github.com/dianabarsan/vibe-training/internal/search"
	"github.com/dianabarsan/vibe-training/internal/server"
	"github.com/dianabarsan/vibe-training/web"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run loads the configuration and serves until a shutdown signal; main turns
// its error into the exit status.
func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	logger := newLogger()
	// Handlers log through the package-level slog functions.
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runWithStore(ctx, cfg, logger)
}

// runWithStore opens the database and serves until ctx ends, closing the
// database last.
func runWithStore(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	database, err := db.Open(ctx, cfg.DatabasePath, cfg.Location)
	if err != nil {
		return fmt.Errorf("DATABASE_PATH: %w", err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}()

	features, shutdown := startFeatures(cfg, database)
	// Deferred after the database's, so the features stop before it closes.
	defer shutdown()
	return serve(ctx, newHTTPServer(cfg, features), logger)
}

// startFeatures starts every feature over database and returns them, with
// a shutdown that stops them in order: running turns, then the split, the
// embedder and the sync worker. By then the HTTP server has drained, so no
// message is being sent.
func startFeatures(cfg config.Config, database *db.DB) ([]server.Feature, func()) {
	env := llmtools.Env{DB: database, Config: cfg, Now: time.Now}
	model := newModel(cfg)
	garmin := newGarmin(cfg)

	// Chat and memories wake history after each saved row, so the new search
	// pieces get embedded.
	waker := history.NewWaker()

	activityFeature := activities.Start(env, model, garmin)
	healthFeature := health.Start(env, model, garmin)
	garminSync := garminsync.Start(env, model, garmin)
	historyFeature := history.Start(env, model, garmin, waker)
	memoryFeature := memories.Start(env, model, garmin, waker)
	tools := llmtools.Build(env, model, garmin)
	chatFeature := chats.Start(env, model, garmin, waker, garminSync, tools)

	features := []server.Feature{
		activityFeature,
		healthFeature,
		garminSync,
		chatFeature,
		memoryFeature,
		historyFeature,
	}
	shutdown := func() {
		chatFeature.Shutdown()
		memoryFeature.Shutdown()
		historyFeature.Shutdown()
		garminSync.Shutdown()
	}
	return features, shutdown
}

// llmModel is the one LLM client, serving chat, the about-me split and
// embeddings.
type llmModel interface {
	llmconnector.Model
	chats.Model
	memories.Model
	history.Model
}

// newModel returns the LLM client, or an untyped nil without an LLM key: a nil
// *llmconnector.Client inside the interface would pass the services' nil checks.
func newModel(cfg config.Config) llmModel {
	if cfg.LLMAPIKey == "" {
		return nil
	}
	return llmconnector.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, &http.Client{})
}

// newHTTPServer returns the app's HTTP server, with every timeout set. Chat
// streams clear their own write deadline. When shutdown starts the streams
// end, so they don't hold it up for the full wait.
func newHTTPServer(cfg config.Config, features []server.Feature) *http.Server {
	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg, web.Dist, features),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	httpServer.RegisterOnShutdown(func() { server.EndStreams(features) })
	return httpServer
}

// serve runs httpServer until ctx ends, then shuts it down gracefully.
func serve(ctx context.Context, httpServer *http.Server, logger *slog.Logger) error {
	listener, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.Info("listening", "port", strings.TrimPrefix(httpServer.Addr, ":"))

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// newGarmin returns the Garmin client, or an untyped nil without a Garmin key:
// the sync then reports "not connected".
func newGarmin(cfg config.Config) garminconnector.Garmin {
	if cfg.GarminAPIKey == "" {
		return nil
	}
	return garminconnector.NewGarmin(cfg.GarminAPIKey, cfg.GarminBaseURL)
}

func newLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}
