package history

import (
	"testing"
	"testing/synctest"
)

// TestWakeNeverBlocks checks Wake returns with nobody listening, and that the
// wakes sent while the embedder is busy leave exactly one wake for it: a saved
// row never waits for the embedder, and the embedder runs one more round, not
// one per wake. Inside synctest, a Wake that blocked would fail the test as a
// deadlock instead of hanging it.
func TestWakeNeverBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		waker := NewWaker()

		waker.Wake()
		waker.Wake()
		waker.Wake()

		select {
		case <-waker.signal:
		default:
			t.Fatal("no wake is pending after three wakes")
		}
		select {
		case <-waker.signal:
			t.Error("more than one wake is pending after three wakes")
		default:
		}
	})
}
