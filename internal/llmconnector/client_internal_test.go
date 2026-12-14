package llmconnector

import (
	"testing"
	"time"
)

func TestCallTimeoutIs120Seconds(t *testing.T) {
	if callTimeout != 120*time.Second {
		t.Errorf("callTimeout = %v, want 120s", callTimeout)
	}
}
