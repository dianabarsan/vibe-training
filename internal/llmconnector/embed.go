package llmconnector

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

const embeddingsPath = "/embeddings"

// Embeddings is the result of one Embed call.
type Embeddings struct {
	// Vectors holds one vector per input, in input order.
	Vectors [][]float32
	// Tokens is usage.prompt_tokens, 0 when the provider does not report it.
	Tokens   int
	Duration time.Duration
}

type wireEmbedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type wireEmbedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage struct {
		PromptTokens int `json:"prompt_tokens"`
	} `json:"usage"`
}

// Embed turns texts into vectors with model, on the same provider as Chat. It
// does not retry. A different number of vectors than inputs is an error.
func (client *Client) Embed(ctx context.Context, model string, texts []string) (Embeddings, error) {
	started := client.now()
	body, err := client.call(
		ctx,
		embeddingsPath,
		wireEmbedRequest{Model: model, Input: texts},
		maxEmbeddingsResponseBytes,
	)
	if err != nil {
		return Embeddings{}, err
	}
	var response wireEmbedResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return Embeddings{}, fmt.Errorf("decode embeddings response: %w", err)
	}
	if len(response.Data) != len(texts) {
		return Embeddings{}, fmt.Errorf("embeddings response has %d vectors for %d inputs", len(response.Data), len(texts))
	}
	vectors := make([][]float32, len(texts))
	for _, item := range response.Data {
		if item.Index < 0 || item.Index >= len(texts) || vectors[item.Index] != nil {
			return Embeddings{}, fmt.Errorf("embeddings response has an unexpected index %d", item.Index)
		}
		if len(item.Embedding) == 0 {
			return Embeddings{}, fmt.Errorf("embeddings response has an empty vector at index %d", item.Index)
		}
		vectors[item.Index] = item.Embedding
	}
	return Embeddings{
		Vectors:  vectors,
		Tokens:   response.Usage.PromptTokens,
		Duration: client.now().Sub(started),
	}, nil
}
