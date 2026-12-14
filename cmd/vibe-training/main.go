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
	"sync"
	"syscall"
	"time"
	// Embeds the zone database so TZ works in the distroless image.
	_ "time/tzdata"

	"github.com/dianabarsan/vibe-training/internal/auth"
	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/memory"
	"github.com/dianabarsan/vibe-training/internal/search"
	"github.com/dianabarsan/vibe-training/internal/server"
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

	// Deferred after the store, so the worker stops before the store closes.
	workerCtx, stopWorker := context.WithCancel(ctx)
	var workerDone sync.WaitGroup
	defer workerDone.Wait()
	defer stopWorker()
	worker := newWorker(cfg, database, logger)
	workerDone.Go(func() { worker.Run(workerCtx) })

	model := newModel(cfg)
	splitter := memory.NewSplitter(database, model, cfg.Location, time.Now)
	splitter.Start()
	// Deferred after the worker's, like chats.Shutdown below: a running split
	// ends before the worker and the database go.
	defer splitter.Shutdown()
	embedder := search.NewEmbedder(database, model, cfg.EmbeddingModel, time.Now)
	embedder.Start()
	// Deferred like the splitter's: a running embeddings call is cancelled
	// before the worker and the database go.
	defer embedder.Shutdown()

	chats := newChats(cfg, database, worker, embedder, model)
	// Deferred after the worker's, so it runs first: by then the HTTP server
	// has drained, so no message is being sent, and running turns end before
	// the worker and the database go.
	defer chats.Shutdown()

	memories := server.NewLiveMemory(splitter, database, embedder, time.Now)
	data := server.NewDataSource(worker, database)

	return serve(ctx, newHTTPServer(cfg, data, chats, memories, embedder), logger)
}

// llmModel is the one LLM client, serving chat, the about-me split and
// embeddings.
type llmModel interface {
	chat.Model
	memory.Model
	search.Model
}

// newModel returns the LLM client, or an untyped nil without an LLM key: a nil
// *llmconnector.Client inside the interface would pass the services' nil checks.
func newModel(cfg config.Config) llmModel {
	if cfg.LLMAPIKey == "" {
		return nil
	}
	return llmconnector.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, &http.Client{})
}

// newChats builds the chat service. Without a model it answers "not connected".
// Each saved row wakes embedder.
func newChats(
	cfg config.Config,
	database *db.DB,
	worker *garminsync.Worker,
	embedder *search.Embedder,
	model llmModel,
) *server.LiveChats {
	service := chat.NewService(
		database,
		model,
		chat.NewTools(
			database,
			cfg.Location,
			time.Now,
			embedder,
			cfg.SearchCutoff,
		),
		worker,
		embedder,
		cfg.Location,
		time.Now,
	)
	return server.NewLiveChats(service, database)
}

// newHTTPServer returns the app's HTTP server, with every timeout set. Chat
// streams clear their own write deadline. When shutdown starts the streams
// end, so they don't hold it up for the full wait.
func newHTTPServer(
	cfg config.Config,
	data server.DataSource,
	chats *server.LiveChats,
	memories server.MemoryService,
	searchStatus server.SearchStatusSource,
) *http.Server {
	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg, web.Dist, data, chats, memories, searchStatus),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	httpServer.RegisterOnShutdown(chats.EndStreams)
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

// newWorker builds the sync worker. Without a Garmin key it gets no Garmin
// client and reports "not connected".
func newWorker(cfg config.Config, database *db.DB, logger *slog.Logger) *garminsync.Worker {
	var garmin garminconnector.Garmin
	if cfg.GarminAPIKey != "" {
		garmin = garminconnector.NewGarmin(cfg.GarminAPIKey)
	}
	return garminsync.New(database, garmin, cfg.Location, logger, time.Now)
}

func newLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}
