package history

import (
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/llmtools"
)

// Feature is the history feature: the searchable pieces of past talk, the
// worker that embeds them and the /api/history/status route.
type Feature struct {
	embedder *Embedder
}

// Start starts the embedder over env's database; it embeds the pending
// pieces at once and each time waker is woken. A nil model means the LLM is
// not connected: pieces stay pending. garmin is not used by this feature.
func Start(env llmtools.Env, model llmconnector.Model, _ garminconnector.Garmin, waker *Waker) *Feature {
	var client Model
	if model != nil {
		client = model
	}
	embedder := NewEmbedder(env.DB, client, env.Config.EmbeddingModel, env.Now)
	embedder.Start(waker)
	return &Feature{embedder: embedder}
}

// Shutdown cancels a running embeddings call and waits for the worker to end.
func (feature *Feature) Shutdown() {
	feature.embedder.Shutdown()
}
