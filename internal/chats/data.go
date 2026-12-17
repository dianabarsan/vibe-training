package chats

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/history"
	"github.com/dianabarsan/vibe-training/internal/memories"
)

// Chat is one conversation. Totals (tokens, errors, turns) are added up from
// its messages, not stored.
type Chat struct {
	ID            int64
	Title         string
	StartedAt     time.Time
	LastMessageAt time.Time
}

// Message is one provider message, saved as it happens. Role is "user",
// "assistant" or "tool". ErrorID and SyncID are 0 when there is none.
type Message struct {
	ID, ChatID int64
	// Seq numbers the messages of a chat from 1.
	Seq int
	// Turn is the user message the row belongs to; Round the model loop in it.
	Turn, Round int
	Role        string
	Content     string
	ToolCalls   string
	ToolCallID  string
	ToolName    string
	ToolArgs    string
	Model       string
	TokensIn    int
	TokensOut   int
	DurationMS  int
	IsError     bool
	ErrorID     int64
	// ErrorMessage is the one-line message of the errors row ErrorID points to;
	// empty when there is none. GetMessages fills it; it is never stored here.
	ErrorMessage string
	// SyncID is the last sync when the message was saved; DataFresh is true
	// when that sync was done.
	SyncID    int64
	DataFresh bool
	CreatedAt time.Time
}

const (
	messageColumns = `messages.id, messages.chat_id, messages.seq, messages.turn, messages.round, messages.role,
		messages.content, messages.tool_calls, messages.tool_call_id, messages.tool_name, messages.tool_args,
		messages.model, messages.tokens_in, messages.tokens_out, messages.duration_ms, messages.is_error,
		messages.error_id, messages.sync_id, messages.data_fresh, messages.created_at, COALESCE(errors.message, '')`
	chatColumns = `id, title, started_at, last_message_at`
)

// CreateChat starts a chat with first as its message 1 of turn 1, in one
// transaction. The chat starts and last changes at first.CreatedAt.
func CreateChat(ctx context.Context, database *db.DB, title string, first Message) (Chat, Message, error) {
	var chat Chat
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		stamp := db.FormatTime(first.CreatedAt)
		err := tx.QueryRowContext(
			ctx,
			`
			INSERT INTO chats (title, started_at, last_message_at) VALUES (?, ?, ?) RETURNING id`,
			title,
			stamp,
			stamp,
		).Scan(&chat.ID)
		if err != nil {
			return err
		}
		first.ChatID, first.Seq, first.Turn = chat.ID, 1, 1
		first.ID, err = insertMessage(ctx, tx, database.Location(), first)
		return err
	})
	if err != nil {
		return Chat{}, Message{}, fmt.Errorf("create chat: %w", err)
	}
	first.CreatedAt = first.CreatedAt.UTC()
	chat.Title, chat.StartedAt, chat.LastMessageAt = title, first.CreatedAt, first.CreatedAt
	return chat, first, nil
}

// AddMessage saves message at the end of its chat: Seq is the chat's last Seq
// plus one, and the chat's last_message_at becomes message.CreatedAt. The
// returned message has its ID and Seq.
func AddMessage(ctx context.Context, database *db.DB, message Message) (Message, error) {
	var saved Message
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		saved, err = appendMessage(ctx, tx, database.Location(), message)
		return err
	})
	if err != nil {
		return Message{}, fmt.Errorf("add message to chat %d: %w", message.ChatID, err)
	}
	message = saved
	message.CreatedAt = message.CreatedAt.UTC()
	return message, nil
}

// AddErrorMessage saves message like AddMessage together with failure, in one
// transaction, linked both ways: the message's ErrorID is the error's id and
// the error's LinkID is the message's id.
func AddErrorMessage(ctx context.Context, database *db.DB, message Message, failure errorlog.Error) (Message, error) {
	var saved Message
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		withError := message
		var err error
		if withError.ErrorID, err = errorlog.Add(ctx, tx, failure); err != nil {
			return err
		}
		if saved, err = appendMessage(ctx, tx, database.Location(), withError); err != nil {
			return err
		}

		// errorlog owns the errors table, but has no way yet to set the link
		// afterwards; see docs/future-issues.md.
		_, err = tx.ExecContext(ctx, `UPDATE errors SET link_id = ? WHERE id = ?`, saved.ID, saved.ErrorID)
		return err
	})
	if err != nil {
		return Message{}, fmt.Errorf("add error message to chat %d: %w", message.ChatID, err)
	}
	message = saved
	message.CreatedAt = message.CreatedAt.UTC()
	message.ErrorMessage = failure.Message
	return message, nil
}

// appendMessage inserts message after the chat's last one and moves the
// chat's last_message_at; the returned message has its ID and Seq.
func appendMessage(
	ctx context.Context,
	tx *sql.Tx,
	location *time.Location,
	message Message,
) (Message, error) {
	err := tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE chat_id = ?`,
		message.ChatID,
	).Scan(&message.Seq)
	if err != nil {
		return Message{}, err
	}
	if message.ID, err = insertMessage(ctx, tx, location, message); err != nil {
		return Message{}, err
	}
	_, err = tx.ExecContext(
		ctx,
		`UPDATE chats SET last_message_at = ? WHERE id = ?`,
		db.FormatTime(message.CreatedAt),
		message.ChatID,
	)
	return message, err
}

// insertMessage stores message and, when it is worth searching, its piece.
func insertMessage(ctx context.Context, tx *sql.Tx, location *time.Location, message Message) (int64, error) {
	var id int64
	err := tx.QueryRowContext(
		ctx,
		`
		INSERT INTO messages (chat_id, seq, turn, round, role, content, tool_calls, tool_call_id, tool_name,
			tool_args, model, tokens_in, tokens_out, duration_ms, is_error, error_id, sync_id, data_fresh, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		message.ChatID,
		message.Seq,
		message.Turn,
		message.Round,
		message.Role,
		message.Content,
		message.ToolCalls,
		message.ToolCallID,
		message.ToolName,
		message.ToolArgs,
		message.Model,
		message.TokensIn,
		message.TokensOut,
		message.DurationMS,
		message.IsError,
		nullableID(message.ErrorID),
		nullableID(message.SyncID),
		message.DataFresh,
		db.FormatTime(message.CreatedAt),
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	message.ID = id
	return id, insertMessagePiece(ctx, tx, location, message)
}

// nullableID stores 0 as NULL, for ids that point at another table.
func nullableID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}

// GetChats returns every chat, newest last_message_at first.
func GetChats(ctx context.Context, database *db.DB) ([]Chat, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT `+chatColumns+` FROM chats ORDER BY last_message_at DESC, id DESC`,
	)
	conversations, err := db.ScanAll(rows, err, scanChat)
	if err != nil {
		return nil, fmt.Errorf("chats: %w", err)
	}
	return conversations, nil
}

// Chat returns one chat, or ErrNotFound.
func GetChat(ctx context.Context, database *db.DB, id int64) (Chat, error) {
	rows, err := database.SQL().QueryContext(ctx, `SELECT `+chatColumns+` FROM chats WHERE id = ?`, id)
	conversations, err := db.ScanAll(rows, err, scanChat)
	if err != nil {
		return Chat{}, fmt.Errorf("chat %d: %w", id, err)
	}
	if len(conversations) == 0 {
		return Chat{}, fmt.Errorf("chat %d: %w", id, db.ErrNotFound)
	}
	return conversations[0], nil
}

func scanChat(rows *sql.Rows) (Chat, error) {
	var chat Chat
	var started, last string
	if err := rows.Scan(&chat.ID, &chat.Title, &started, &last); err != nil {
		return Chat{}, err
	}
	var err error
	if chat.StartedAt, err = db.ParseTime(started); err != nil {
		return Chat{}, fmt.Errorf("chat %d started_at: %w", chat.ID, err)
	}
	if chat.LastMessageAt, err = db.ParseTime(last); err != nil {
		return Chat{}, fmt.Errorf("chat %d last_message_at: %w", chat.ID, err)
	}
	return chat, nil
}

// GetMessages returns the messages of a chat with Seq above afterSeq, in order.
func GetMessages(ctx context.Context, database *db.DB, chatID int64, afterSeq int) ([]Message, error) {
	rows, err := database.SQL().QueryContext(
		ctx,
		`SELECT `+messageColumns+`
		FROM messages LEFT JOIN errors ON errors.id = messages.error_id
		WHERE messages.chat_id = ? AND messages.seq > ?
		ORDER BY messages.seq`,
		chatID,
		afterSeq,
	)
	messages, err := db.ScanAll(rows, err, scanMessage)
	if err != nil {
		return nil, fmt.Errorf("messages of chat %d: %w", chatID, err)
	}
	return messages, nil
}

func scanMessage(rows *sql.Rows) (Message, error) {
	var message Message
	var errorID, syncID sql.NullInt64
	var created string
	err := rows.Scan(
		&message.ID,
		&message.ChatID,
		&message.Seq,
		&message.Turn,
		&message.Round,
		&message.Role,
		&message.Content,
		&message.ToolCalls,
		&message.ToolCallID,
		&message.ToolName,
		&message.ToolArgs,
		&message.Model,
		&message.TokensIn,
		&message.TokensOut,
		&message.DurationMS,
		&message.IsError,
		&errorID,
		&syncID,
		&message.DataFresh,
		&created,
		&message.ErrorMessage,
	)
	if err != nil {
		return Message{}, err
	}
	message.ErrorID, message.SyncID = errorID.Int64, syncID.Int64
	if message.CreatedAt, err = db.ParseTime(created); err != nil {
		return Message{}, fmt.Errorf("message %d created_at: %w", message.ID, err)
	}
	return message, nil
}

// insertMessagePiece writes the piece of message, if it has one: a user
// message, or a final reply (text, no tool calls, not an error).
func insertMessagePiece(ctx context.Context, tx *sql.Tx, location *time.Location, message Message) error {
	var documentType string
	switch {
	case message.Role == "user":
		documentType = history.TypeUserMessage
	case message.Role == "assistant" && message.Content != "" && message.ToolCalls == "" && !message.IsError:
		documentType = history.TypeModelReply
	default:
		return nil
	}
	return history.Add(ctx, tx, history.Piece{
		Type:   documentType,
		Date:   message.CreatedAt.In(location).Format(history.DateLayout),
		Text:   message.Content,
		LinkID: message.ID,
	})
}

// AddMessageWithMemory saves message like AddMessage and applies change in
// the same transaction, so a tool result never exists without its effect.
// Remember archives the chat entry it replaces and writes the new one; Forget
// archives and deletes the chat entry with the key, or changes nothing when
// there is none.
func AddMessageWithMemory(
	ctx context.Context, database *db.DB,
	message Message,
	change memories.Change,
) (Message, error) {
	var saved Message
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if saved, err = appendMessage(ctx, tx, database.Location(), message); err != nil {
			return err
		}
		return applyMemoryChange(ctx, tx, saved, change)
	})
	if err != nil {
		return Message{}, fmt.Errorf("add message to chat %d with memory: %w", message.ChatID, err)
	}
	message = saved
	message.CreatedAt = message.CreatedAt.UTC()
	return message, nil
}

func applyMemoryChange(ctx context.Context, tx *sql.Tx, message Message, change memories.Change) error {
	key := change.Forget
	if change.Remember != nil {
		key = change.Remember.Key
	}
	archive := archiveRow{
		by:         archivedByModel,
		reason:     change.Reason,
		at:         message.CreatedAt,
		replacedBy: message.ID,
	}
	if err := archive.archiveChatEntry(ctx, tx, `key = ?`, key); err != nil {
		return err
	}
	if change.Remember == nil {
		return nil
	}
	entry := *change.Remember
	entry.Source, entry.MessageID = memories.SourceChat, message.ID
	return insertMemory(ctx, tx, entry)
}
