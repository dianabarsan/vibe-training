package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dianabarsan/vibe-training/internal/errorlog"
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
	// empty when there is none. Messages fills it; it is never stored here.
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
func (database *DB) CreateChat(ctx context.Context, title string, first Message) (Chat, Message, error) {
	var chat Chat
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		stamp := FormatTime(first.CreatedAt)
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
		first.ID, err = insertMessage(ctx, tx, database.location, first)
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
func (database *DB) AddMessage(ctx context.Context, message Message) (Message, error) {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		message, err = appendMessage(ctx, tx, database.location, message)
		return err
	})
	if err != nil {
		return Message{}, fmt.Errorf("add message to chat %d: %w", message.ChatID, err)
	}
	message.CreatedAt = message.CreatedAt.UTC()
	return message, nil
}

// AddErrorMessage saves message like AddMessage together with failure, in one
// transaction, linked both ways: the message's ErrorID is the error's id and
// the error's LinkID is the message's id.
func (database *DB) AddErrorMessage(ctx context.Context, message Message, failure errorlog.Error) (Message, error) {
	err := database.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if message.ErrorID, err = errorlog.Add(ctx, tx, failure); err != nil {
			return err
		}
		if message, err = appendMessage(ctx, tx, database.location, message); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE errors SET link_id = ? WHERE id = ?`, message.ID, message.ErrorID)
		return err
	})
	if err != nil {
		return Message{}, fmt.Errorf("add error message to chat %d: %w", message.ChatID, err)
	}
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
		FormatTime(message.CreatedAt),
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
		FormatTime(message.CreatedAt),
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

// Chats returns every chat, newest last_message_at first.
func (database *DB) Chats(ctx context.Context) ([]Chat, error) {
	rows, err := database.conn.QueryContext(
		ctx,
		`SELECT `+chatColumns+` FROM chats ORDER BY last_message_at DESC, id DESC`,
	)
	chats, err := ScanAll(rows, err, scanChat)
	if err != nil {
		return nil, fmt.Errorf("chats: %w", err)
	}
	return chats, nil
}

// Chat returns one chat, or ErrNotFound.
func (database *DB) Chat(ctx context.Context, id int64) (Chat, error) {
	rows, err := database.conn.QueryContext(ctx, `SELECT `+chatColumns+` FROM chats WHERE id = ?`, id)
	chats, err := ScanAll(rows, err, scanChat)
	if err != nil {
		return Chat{}, fmt.Errorf("chat %d: %w", id, err)
	}
	if len(chats) == 0 {
		return Chat{}, fmt.Errorf("chat %d: %w", id, ErrNotFound)
	}
	return chats[0], nil
}

func scanChat(rows *sql.Rows) (Chat, error) {
	var chat Chat
	var started, last string
	if err := rows.Scan(&chat.ID, &chat.Title, &started, &last); err != nil {
		return Chat{}, err
	}
	var err error
	if chat.StartedAt, err = ParseTime(started); err != nil {
		return Chat{}, fmt.Errorf("chat %d started_at: %w", chat.ID, err)
	}
	if chat.LastMessageAt, err = ParseTime(last); err != nil {
		return Chat{}, fmt.Errorf("chat %d last_message_at: %w", chat.ID, err)
	}
	return chat, nil
}

// Messages returns the messages of a chat with Seq above afterSeq, in order.
func (database *DB) Messages(ctx context.Context, chatID int64, afterSeq int) ([]Message, error) {
	rows, err := database.conn.QueryContext(
		ctx,
		`SELECT `+messageColumns+`
		FROM messages LEFT JOIN errors ON errors.id = messages.error_id
		WHERE messages.chat_id = ? AND messages.seq > ?
		ORDER BY messages.seq`,
		chatID,
		afterSeq,
	)
	messages, err := ScanAll(rows, err, scanMessage)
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
	if message.CreatedAt, err = ParseTime(created); err != nil {
		return Message{}, fmt.Errorf("message %d created_at: %w", message.ID, err)
	}
	return message, nil
}
