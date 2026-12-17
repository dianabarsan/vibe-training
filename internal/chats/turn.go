package chats

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminsync"
	"github.com/dianabarsan/vibe-training/internal/llmconnector"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

const (
	// roundCap is the most tool rounds in a turn before the model is told to
	// answer with what it has.
	roundCap = 8
	// errorTypeModel and errorTypeTool are the errors.type values of turns.
	errorTypeModel = "model"
	errorTypeTool  = "tool"
)

// runTurns runs chatID's turns until no message is pending, then marks the
// chat idle. turn events go out only when "running" changes, so a turn chained
// from a mid-turn message sends none.
func (service *Service) runTurns(chatID int64, state *chatState) {
	for {
		state.mutex.Lock()
		turn := state.turn
		state.pending = false
		state.mutex.Unlock()
		if err := service.runTurn(chatID, turn, state); err != nil {
			service.logUnlessStopped("chat turn", chatID, err)
		}
		state.mutex.Lock()
		if !state.pending || service.ctx.Err() != nil {
			state.setRunningLocked(false)
			state.mutex.Unlock()
			return
		}
		state.mutex.Unlock()
	}
}

// runTurn calls the model and runs its tools, round after round, until it
// answers, fails, a message arrives or the round cap ends it. A message sent
// mid-turn does not cancel the model call in flight: its reply is saved and its
// tools run, then the turn ends and the next one starts.
func (service *Service) runTurn(chatID int64, turn int, state *chatState) error {
	ctx := service.ctx
	for round := 1; ; round++ {
		assistant, calls, err := service.callModel(ctx, chatID, turn, round, state)
		if err != nil || len(calls) == 0 {
			return err
		}
		if err := service.runTools(ctx, assistant, calls, state); err != nil {
			return err
		}
		state.mutex.Lock()
		pending := state.pending
		state.mutex.Unlock()
		if pending || round > roundCap {
			return nil
		}
		if round == roundCap {
			if err := service.recordRoundCap(ctx, assistant); err != nil {
				return err
			}
		}
	}
}

// callModel makes one model call and saves its row. It returns the saved
// assistant row and its tool calls; none when the turn ends here.
func (service *Service) callModel(
	ctx context.Context,
	chatID int64,
	turn int,
	round int,
	state *chatState,
) (Message, []llmconnector.ToolCall, error) {
	status := service.sync.Status(ctx)
	messages, definitions, err := service.conversation(ctx, chatID, turn, round, status)
	if err != nil {
		return Message{}, nil, err
	}
	started := service.now()
	reply, callErr := service.model.Chat(ctx, messages, definitions)
	finished := service.now()
	if ctx.Err() != nil {
		return Message{}, nil, nil // shut down: nothing more is saved, no errors row
	}
	row := Message{
		ChatID:     chatID,
		Turn:       turn,
		Round:      round,
		Role:       roleAssistant,
		DurationMS: int(finished.Sub(started).Milliseconds()),
		CreatedAt:  finished,
	}
	applyStatus(&row, status)
	if callErr != nil {
		row.IsError = true
		_, err := service.save(
			ctx,
			state,
			row,
			modelError(callErr, finished),
			nil,
		)
		return Message{}, nil, err
	}
	if strings.TrimSpace(reply.Content) == "" && len(reply.ToolCalls) == 0 {
		row.IsError = true
		_, err := service.save(
			ctx,
			state,
			row,
			emptyReplyError(finished),
			nil,
		)
		return Message{}, nil, err
	}
	row.Content, row.ToolCalls, row.Model = reply.Content, encodeCalls(reply.ToolCalls), reply.Model
	row.TokensIn, row.TokensOut = reply.TokensIn, reply.TokensOut
	saved, err := service.save(
		ctx,
		state,
		row,
		nil,
		nil,
	)
	if err != nil {
		return Message{}, nil, err
	}
	return saved, reply.ToolCalls, nil
}

// conversation builds the input of turn's model call in round: the prompt,
// the chat replayed up to turn and, past the round cap, the cap message.
func (service *Service) conversation(
	ctx context.Context,
	chatID int64,
	turn int,
	round int,
	status garminsync.Status,
) ([]llmconnector.Message, []llmconnector.Tool, error) {
	rows, err := GetMessages(ctx, service.database, chatID, 0)
	if err != nil {
		return nil, nil, err
	}
	replayed, err := replay(rows, turn)
	if err != nil {
		return nil, nil, err
	}
	definitions := service.tools.Definitions()
	types, err := getTypeList(ctx, service.database)
	if err != nil {
		return nil, nil, err
	}
	entries, err := memories.GetMemories(ctx, service.database)
	if err != nil {
		return nil, nil, err
	}
	prompt := systemPrompt(
		service.now(),
		service.location,
		status.LastSyncDone,
		types,
		entries,
	)
	messages := append([]llmconnector.Message{{Role: roleSystem, Content: prompt}}, replayed...)
	if round > roundCap {
		messages = append(messages, llmconnector.Message{Role: roleSystem, Content: roundCapMessage})
	}
	return messages, definitions, nil
}

// runTools runs assistant's tool calls in order and saves a row for each.
func (service *Service) runTools(
	ctx context.Context,
	assistant Message,
	calls []llmconnector.ToolCall,
	state *chatState,
) error {
	for _, call := range calls {
		status := service.sync.Status(ctx)
		started := service.now()
		result := service.tools.Run(ctx, assistant.ChatID, call.Name, call.Arguments)
		finished := service.now()
		if ctx.Err() != nil {
			return nil
		}
		row := Message{
			ChatID:     assistant.ChatID,
			Turn:       assistant.Turn,
			Round:      assistant.Round,
			Role:       roleTool,
			Content:    result.Content,
			ToolCallID: call.ID,
			ToolName:   call.Name,
			ToolArgs:   call.Arguments,
			DurationMS: int(finished.Sub(started).Milliseconds()),
			CreatedAt:  finished,
		}
		applyStatus(&row, status)
		var failure *errorlog.Error
		if result.ErrCode != "" {
			row.IsError = true
			failure = &errorlog.Error{
				At:       finished,
				Type:     errorTypeTool,
				ToolName: call.Name,
				Code:     result.ErrCode,
				Message:  result.ErrMessage,
			}
		}
		if _, err := service.save(
			ctx,
			state,
			row,
			failure,
			result.Memory,
		); err != nil {
			return err
		}
	}
	return nil
}

// recordRoundCap logs the round_cap error, linked to the last allowed
// round's assistant row, whether the model then answers or not.
func (service *Service) recordRoundCap(ctx context.Context, assistant Message) error {
	_, err := errorlog.Add(
		ctx,
		service.database.SQL(),
		errorlog.Error{
			At:      service.now(),
			Type:    errorTypeModel,
			LinkID:  assistant.ID,
			Code:    "round_cap",
			Message: fmt.Sprintf("the turn used all %d tool rounds", roundCap),
		},
	)
	return err
}

// emptyReplyError is the errors row of a reply with no text and no tool
// calls; like other failed assistant rows, it is left out of later calls.
func emptyReplyError(at time.Time) *errorlog.Error {
	return &errorlog.Error{
		At:      at,
		Type:    errorTypeModel,
		Code:    "empty_reply",
		Message: "The model sent an empty reply",
	}
}

// modelError is the errors row of a failed model call: code http_<status>
// with the provider's body, timeout, or no code.
func modelError(err error, at time.Time) *errorlog.Error {
	failure := &errorlog.Error{At: at, Type: errorTypeModel, Message: err.Error()}
	if providerErr, ok := errors.AsType[*llmconnector.ProviderError](err); ok {
		failure.Code = fmt.Sprintf("http_%d", providerErr.Status)
		failure.Detail = providerErr.Body
	} else if errors.Is(err, context.DeadlineExceeded) {
		failure.Code = "timeout"
	}
	return failure
}
