package chats

import (
	"context"
	"sync"

	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Feature is the chat feature: the turns the model answers with tools, the
// chat tables, the /api/chats routes and their live streams.
type Feature struct {
	service chatService

	// closing is closed by EndStreams, to end open streams.
	closing chan struct{}
	endOnce sync.Once
}

// Start returns the chat feature. A nil model means the LLM is not connected:
// the routes answer "not connected". waker is told after each saved row;
// syncState gives the data state for the prompt; tools are every tool the
// model may call. garmin is not used by this feature.
func Start(
	env llmtools.Env,
	model llmconnector.Model,
	_ garminconnector.Garmin,
	waker Waker,
	syncState SyncState,
	tools []llmtools.Tool,
) *Feature {
	var chatModel Model
	if model != nil {
		chatModel = model
	}
	service := NewService(env.DB, chatModel, tools, syncState, waker, env.Config.Location, env.Now)
	return newFeature(service)
}

func newFeature(service chatService) *Feature {
	return &Feature{service: service, closing: make(chan struct{})}
}

// chatService is what the routes use: the turns and the chat reads. *Service
// is the real one; route tests use a scripted fake.
type chatService interface {
	Connected() bool
	Start(ctx context.Context, text string) (Chat, error)
	Send(ctx context.Context, chatID int64, text string) error
	Running(chatID int64) bool
	// Subscribe fails when the chat or its backlog can't be read.
	Subscribe(ctx context.Context, chatID int64, afterSeq int) (<-chan Event, func(), error)
	GetChats(ctx context.Context) ([]Chat, error)
	GetChat(ctx context.Context, id int64) (Chat, error)
	GetMessages(ctx context.Context, chatID int64, afterSeq int) ([]Message, error)
	Shutdown()
}

// EndStreams makes every open and later stream end. The HTTP server waits for
// handlers on shutdown, and a stream otherwise lasts until the page leaves.
func (feature *Feature) EndStreams() {
	feature.endOnce.Do(func() { close(feature.closing) })
}

// Shutdown cancels running turns and waits for them to end.
func (feature *Feature) Shutdown() {
	feature.service.Shutdown()
}
