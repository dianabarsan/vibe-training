package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/dianabarsan/vibe-training/internal/chats"
	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// lockedBuffer is a log sink that goroutines can write to at once.
type lockedBuffer struct {
	mutex sync.Mutex
	buf   bytes.Buffer
}

func (sink *lockedBuffer) Write(data []byte) (int, error) {
	sink.mutex.Lock()
	defer sink.mutex.Unlock()
	return sink.buf.Write(data)
}

func (sink *lockedBuffer) String() string {
	sink.mutex.Lock()
	defer sink.mutex.Unlock()
	return sink.buf.String()
}

// fakeLLM is an OpenAI-compatible provider whose chat call waits until the
// caller gives up, so a turn is still running when the app shuts down.
// Embedding calls answer one vector per input.
func fakeLLM(t *testing.T, chatCalled chan<- struct{}) *httptest.Server {
	t.Helper()
	var once sync.Once
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/chat/completions"):
			once.Do(func() { close(chatCalled) })
			// The server notices a client hanging up only after the body is read.
			_, _ = io.Copy(io.Discard, request.Body)
			<-request.Context().Done()
		case strings.HasSuffix(request.URL.Path, "/embeddings"):
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"data":[{"index":0,"embedding":[1,0]}]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(provider.Close)
	return provider
}

// fakeGarmin is a Garmin Connect API that hands out a token, then holds every
// data call open until the caller gives up, so a sync is still running when
// the app shuts down. It closes syncing on the first data call.
func fakeGarmin(t *testing.T, syncing chan<- struct{}) *httptest.Server {
	t.Helper()
	var once sync.Once
	api := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasPrefix(request.URL.Path, "/personalapitoken-service/") {
			encode := base64.RawURLEncoding.EncodeToString
			claims := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(time.Hour).Unix())
			_, _ = io.WriteString(writer, encode([]byte(`{"alg":"none"}`))+"."+encode([]byte(claims))+".sig")
			return
		}
		once.Do(func() { close(syncing) })
		<-request.Context().Done()
	}))
	t.Cleanup(api.Close)
	return api
}

// freePort returns a local port that was free a moment ago.
func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return strconv.Itoa(port)
}

// TestShutdownOrder runs the whole app, starts a chat whose turn is still
// waiting on the model while a Garmin sync is still waiting on Garmin, and
// stops the app. The features stop before the database closes: nothing logs
// "database is closed", the user's row is kept and the sync's row is left
// open, for the next start to close as interrupted.
func TestShutdownOrder(t *testing.T) {
	const password = "correct horse"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	chatCalled := make(chan struct{})
	syncing := make(chan struct{})
	cfg := config.Config{
		Port:           freePort(t),
		PasswordHash:   string(hash),
		GarminAPIKey:   "test-garmin-key",
		GarminBaseURL:  fakeGarmin(t, syncing).URL,
		SessionSecret:  bytes.Repeat([]byte("s"), 32),
		DatabasePath:   filepath.Join(t.TempDir(), "app.db"),
		LLMBaseURL:     fakeLLM(t, chatCalled).URL,
		LLMAPIKey:      "test-key",
		LLMModel:       "test-model",
		EmbeddingModel: "test-embedding",
		SearchCutoff:   0.35,
		Location:       time.UTC,
	}
	seedCatchup(t, cfg)
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- runWithStore(ctx, cfg, logger) }()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	base := "http://127.0.0.1:" + cfg.Port
	post := func(path, body string) *http.Response {
		t.Helper()
		var response *http.Response
		for range 100 {
			response, err = client.Post(base+path, "application/json", strings.NewReader(body))
			if err == nil {
				return response
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("POST %s: %v\nlogs:\n%s", path, err, logs)
		return nil
	}
	login := post("/api/login", `{"password":"`+password+`"}`)
	_ = login.Body.Close()
	if login.StatusCode != http.StatusNoContent && login.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d", login.StatusCode)
	}
	started := post("/api/chats", `{"text":"hi"}`)
	_ = started.Body.Close()
	if started.StatusCode >= 300 {
		t.Fatalf("start chat status = %d\nlogs:\n%s", started.StatusCode, logs)
	}
	for name, called := range map[string]chan struct{}{"the turn never called the model": chatCalled, "no sync called Garmin": syncing} {
		select {
		case <-called:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s\nlogs:\n%s", name, logs)
		}
	}

	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("runWithStore = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the app did not stop")
	}

	if strings.Contains(logs.String(), "database is closed") {
		t.Errorf("a feature used the database after it closed:\n%s", logs)
	}
	database, err := db.Open(t.Context(), cfg.DatabasePath, cfg.Location)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = database.Close() }()
	rows, err := chats.GetMessages(t.Context(), database, 1, 0)
	if err != nil || len(rows) != 1 || rows[0].Role != "user" || rows[0].Content != "hi" {
		t.Errorf("rows = %+v, %v; want only the user's row", rows, err)
	}
	var count int
	var ended bool
	query := `SELECT COUNT(*), (SELECT ended_at IS NOT NULL FROM sync_log ORDER BY id DESC LIMIT 1) FROM sync_log`
	err = database.SQL().QueryRowContext(t.Context(), query).Scan(&count, &ended)
	if err != nil || count != 2 || ended {
		t.Errorf("sync_log: count %d, newest ended %v, %v; want the seed and one open sync", count, ended, err)
	}
}

// seedCatchup stores a successful catch-up from yesterday, so the app's first
// sync calls Garmin (a fresh install syncs nothing).
func seedCatchup(t *testing.T, cfg config.Config) {
	t.Helper()
	database, err := db.Open(t.Context(), cfg.DatabasePath, cfg.Location)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = database.Close() }()
	at := db.FormatTime(time.Now().Add(-24 * time.Hour))
	var id int64
	err = database.SQL().QueryRowContext(
		t.Context(),
		`INSERT INTO sync_log (started_at, ended_at, trigger, outcome, catchup) VALUES (?, ?, 'server_start', 'done', TRUE) RETURNING id`,
		at,
		at,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed sync_log: %v", err)
	}
	for _, itemType := range []string{"sleep", "daily", "hrv", "vo2max", "activities"} {
		_, err := database.SQL().ExecContext(
			t.Context(),
			`INSERT INTO sync_log_detail (sync_id, item_type, success) VALUES (?, ?, TRUE)`,
			id,
			itemType,
		)
		if err != nil {
			t.Fatalf("seed sync_log_detail: %v", err)
		}
	}
}
