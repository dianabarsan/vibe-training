// Package llmtools is the registry of the tools the model can call. Each
// feature registers a Builder in its init; at startup, once the database is
// open, Build turns every builder into tools, and chat runs the list it is
// given without knowing which feature each tool comes from.
package llmtools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/config"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
)

// Env is what every feature gets at startup: the database, the settings and
// the clock (time.Now in the app, a fixed time in tests).
type Env struct {
	DB     *db.DB
	Config config.Config
	Now    func() time.Time
}

// Tool is one tool: what the model sees, and the function that runs it on the
// call's raw JSON arguments. chatID is the chat the call belongs to. Run
// returns the result body, or an *Error the model can read; any other error
// is a failed read of stored data.
type Tool struct {
	Spec llmconnector.Tool
	Run  func(ctx context.Context, chatID int64, arguments string) (any, error)
}

// ToolSpec is one tool written the short way: its name, description and JSON
// parameter schema as text, and the function that runs it.
type ToolSpec struct {
	Name, Description, Parameters string
	Run                           func(ctx context.Context, chatID int64, arguments string) (any, error)
}

// FromSpecs turns specs into tools, in the same order.
func FromSpecs(specs ...ToolSpec) []Tool {
	tools := make([]Tool, 0, len(specs))
	for _, spec := range specs {
		tools = append(tools, Tool{
			Spec: llmconnector.Tool{
				Name:        spec.Name,
				Description: spec.Description,
				Parameters:  json.RawMessage(spec.Parameters),
			},
			Run: spec.Run,
		})
	}
	return tools
}

// Builder makes a feature's tools from what it needs at startup. model and
// garmin are nil when they aren't configured.
type Builder func(env Env, model llmconnector.Model, garmin garminconnector.Garmin) []Tool

// builders are the registered builders, in registration order. Register runs
// in init, before main, so no lock is needed.
var builders []Builder

// Register adds a feature's tool builder. Call it from the feature's init.
func Register(builder Builder) {
	builders = append(builders, builder)
}

// Build runs every registered builder and returns all their tools. A feature
// whose package isn't imported by the program registers nothing.
func Build(env Env, model llmconnector.Model, garmin garminconnector.Garmin) []Tool {
	var tools []Tool
	for _, builder := range builders {
		tools = append(tools, builder(env, model, garmin)...)
	}
	return tools
}

// Error codes a tool result can carry; they are stored on the errors row.
const (
	CodeBadRange     = "bad_range"
	CodeNotFound     = "not_found"
	CodeTruncated    = "truncated"
	CodeUnknownTool  = "unknown_tool"
	CodeBadArguments = "bad_arguments"
	CodeReadFailed   = "read_failed"
	CodeEmbedFailed  = "embed_failed"
)

// Error is a failed tool call: its code and a message the model can read.
type Error struct {
	Code, Message string
}

func (failure *Error) Error() string { return failure.Message }

// Failed builds an *Error.
func Failed(code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}
