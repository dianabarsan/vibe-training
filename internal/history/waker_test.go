package history_test

import (
	"testing"

	"github.com/dianabarsan/vibe-training/internal/history"
)

// TestWakeNeverBlocks checks Wake returns with nobody listening: a saved row
// must never wait for the embedder.
func TestWakeNeverBlocks(t *testing.T) {
	waker := history.NewWaker()

	waker.Wake()
	waker.Wake()
	waker.Wake()
}
