package chats_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/dianabarsan/vibe-training/internal/chats"
)

// describe names an event: "row 3" (its seq), "turn on" or "turn off".
func describe(event chats.Event) string {
	if event.Kind == chats.EventRow {
		return fmt.Sprintf("row %d", event.Row.Seq)
	}
	return map[bool]string{true: "turn on", false: "turn off"}[event.Running]
}

// collect reads count events.
func collect(t *testing.T, events <-chan chats.Event, count int) []string {
	t.Helper()
	var seen []string
	for range count {
		seen = append(seen, describe(nextEvent(t, events)))
	}
	return seen
}

func TestHubTwoListeners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		started := harness.start(t, "hi")
		first, unsubscribeFirst, err := harness.service.Subscribe(t.Context(), started.ID, 2)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribeFirst()
		second, unsubscribeSecond, err := harness.service.Subscribe(t.Context(), started.ID, 2)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribeSecond()

		harness.send(t, started.ID, "again")

		want := []string{"turn off", "row 3", "turn on", "row 4", "turn off"}
		for index, events := range []<-chan chats.Event{first, second} {
			if got := collect(t, events, len(want)); !slices.Equal(got, want) {
				t.Errorf("listener %d got %v, want %v", index, got, want)
			}
		}
	})
}

func TestHubAfterSeq(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		started := harness.start(t, "hi")
		harness.send(t, started.ID, "again")
		events, unsubscribe, err := harness.service.Subscribe(t.Context(), started.ID, 2)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribe()

		harness.send(t, started.ID, "third")

		want := []string{"row 3", "row 4", "turn off", "row 5", "turn on", "row 6", "turn off"}
		if got := collect(t, events, len(want)); !slices.Equal(got, want) {
			t.Errorf("events = %v, want %v", got, want)
		}
	})
}

func TestSubscribeDuringTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		release := make(chan struct{})
		harness.model.script = []step{{reply: answer("done"), before: func(context.Context) { <-release }}}
		started, err := harness.service.Start(t.Context(), "hi")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		events, unsubscribe, err := harness.service.Subscribe(t.Context(), started.ID, 0)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribe()

		close(release)

		want := []string{"row 1", "turn on", "row 2", "turn off"}
		if got := collect(t, events, len(want)); !slices.Equal(got, want) {
			t.Errorf("events = %v, want %v", got, want)
		}
	})
}

func TestHubSlowListenerDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		release := make(chan struct{})
		harness.model.script = []step{{reply: answer("done"), before: func(context.Context) { <-release }}}
		started, err := harness.service.Start(t.Context(), "hi")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		slow, unsubscribe, err := harness.service.Subscribe(t.Context(), started.ID, 0)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribe()

		const sent = 70
		for index := range sent {
			if err := harness.service.Send(t.Context(), started.ID, fmt.Sprint("message ", index)); err != nil {
				t.Fatalf("Send: %v", err)
			}
		}

		if got := len(drain(t, slow)); got != 1+1+64 {
			t.Errorf("slow listener got %d events before it was dropped, want its 66 buffered", got)
		}
		close(release)
		harness.waitIdle(t, started.ID)
		unsubscribe()
	})
}

func TestUnsubscribeClosesStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		started := harness.start(t, "hi")
		events, unsubscribe, err := harness.service.Subscribe(t.Context(), started.ID, 2)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}

		unsubscribe()
		unsubscribe()

		if got := drain(t, events); len(got) > 1 {
			t.Errorf("events after unsubscribe = %v", got)
		}
	})
}

func TestSubscribeAfterShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		harness.service.Shutdown()

		events, unsubscribe, err := harness.service.Subscribe(t.Context(), 1, 0)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer unsubscribe()

		if got := drain(t, events); len(got) != 0 {
			t.Errorf("events = %v, want a closed stream", got)
		}
	})
}

func TestSubscribeStoreFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t)
		closeStore(t, harness.database)

		if _, _, err := harness.service.Subscribe(t.Context(), 1, 0); err == nil {
			t.Error("Subscribe on a failing store = nil error, want an error and no stream")
		}
	})
}

func TestSubscribeReadsWithRequestContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, step{reply: answer("hi")})
		started := harness.start(t, "hello")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if _, _, err := harness.service.Subscribe(ctx, started.ID, 0); !errors.Is(err, context.Canceled) {
			t.Errorf("Subscribe with a cancelled context = %v, want context.Canceled", err)
		}
	})
}
