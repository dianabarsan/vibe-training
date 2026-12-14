package llmconnector_test

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

func TestEmbedSendsModelAndInput(t *testing.T) {
	var gotPath, gotAuth, gotBody string
	client := newServer(t, func(writer http.ResponseWriter, request *http.Request) {
		gotPath = request.URL.Path
		gotAuth = request.Header.Get("Authorization")
		raw, _ := io.ReadAll(request.Body)
		gotBody = string(raw)
		_, _ = io.WriteString(writer, `{
  "data": [
    {"index": 0, "embedding": [0.5, 0.25]}
  ],
  "usage": {"prompt_tokens": 7}
}`)
	})

	result, err := client.Embed(t.Context(), "embed/model", []string{"hello"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if gotPath != "/embeddings" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer "+testKey {
		t.Errorf("auth = %q", gotAuth)
	}
	if want := `{"model":"embed/model","input":["hello"]}`; gotBody != want {
		t.Errorf("body = %s, want %s", gotBody, want)
	}
	if want := [][]float32{{0.5, 0.25}}; !reflect.DeepEqual(result.Vectors, want) {
		t.Errorf("vectors = %v, want %v", result.Vectors, want)
	}
	if result.Tokens != 7 {
		t.Errorf("tokens = %d, want 7", result.Tokens)
	}
}

func TestEmbedOrdersByIndex(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{
  "data": [
    {"index": 1, "embedding": [2]},
    {"index": 0, "embedding": [1]}
  ]
}`)
	})

	result, err := client.Embed(t.Context(), "m", []string{"a", "b"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if want := [][]float32{{1}, {2}}; !reflect.DeepEqual(result.Vectors, want) {
		t.Errorf("vectors = %v, want %v", result.Vectors, want)
	}
	if result.Tokens != 0 {
		t.Errorf("tokens = %d, want 0 when usage is absent", result.Tokens)
	}
}

func TestEmbedProviderError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"error status", http.StatusUnauthorized, `{"error": {"code": "bad_key", "message": "no access"}}`},
		{"error inside 200", http.StatusOK, `{"error": {"code": "bad_key", "message": "no access"}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newServer(t, func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(test.status)
				_, _ = io.WriteString(writer, test.body)
			})

			_, err := client.Embed(t.Context(), "m", []string{"a"})

			providerErr, ok := errors.AsType[*llmconnector.ProviderError](err)
			if !ok {
				t.Fatalf("err = %v, want *ProviderError", err)
			}
			if providerErr.Status != test.status || providerErr.Code != "bad_key" || providerErr.Message != "no access" {
				t.Errorf("provider error = %+v", providerErr)
			}
		})
	}
}

func TestEmbedWrongCount(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"fewer vectors than inputs", `{"data": [{"index": 0, "embedding": [1]}]}`},
		{"index out of range", `{"data": [{"index": 0, "embedding": [1]}, {"index": 5, "embedding": [2]}]}`},
		{"duplicate index", `{"data": [{"index": 0, "embedding": [1]}, {"index": 0, "embedding": [2]}]}`},
		{"empty embedding", `{"data": [{"index": 0, "embedding": [1]}, {"index": 1, "embedding": []}]}`},
		{"null embedding", `{"data": [{"index": 0, "embedding": [1]}, {"index": 1, "embedding": null}]}`},
		{"duplicate index after empty", `{"data": [{"index": 0, "embedding": []}, {"index": 0, "embedding": [2]}]}`},
		{"bad json", `not json`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newServer(t, func(writer http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(writer, test.body)
			})

			if _, err := client.Embed(t.Context(), "m", []string{"a", "b"}); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestEmbedDuration(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"data": [{"index": 0, "embedding": [1]}]}`)
	})
	clock := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	client.SetClock(func() time.Time {
		current := clock
		clock = clock.Add(3 * time.Second)
		return current
	})

	result, err := client.Embed(t.Context(), "m", []string{"a"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if result.Duration != 3*time.Second {
		t.Errorf("Duration = %v, want 3s", result.Duration)
	}
}

// TestEmbedReadsLargeResponse checks an embeddings answer over the 4 MiB chat
// cap is still read: 100 vectors of a large model are bigger than that.
func TestEmbedReadsLargeResponse(t *testing.T) {
	padding := strings.Repeat(" ", 5<<20)
	client := newServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"data": [{"index": 0, "embedding": [1]}]`+padding+`}`)
	})

	result, err := client.Embed(t.Context(), "m", []string{"a"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if want := [][]float32{{1}}; !reflect.DeepEqual(result.Vectors, want) {
		t.Errorf("vectors = %v, want %v", result.Vectors, want)
	}
}

// TestEmbedResponseTooLarge checks an answer over the 32 MiB embeddings cap
// fails.
func TestEmbedResponseTooLarge(t *testing.T) {
	client := newServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, strings.Repeat("x", 33<<20))
	})

	_, err := client.Embed(t.Context(), "m", []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "too large (over 33554432 bytes)") {
		t.Errorf("err = %v, want too large", err)
	}
}
