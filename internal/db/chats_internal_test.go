package db

import "testing"

func TestChatWriteFailuresAreReported(t *testing.T) {
	checkWriteFaults(
		t,
		[]writeFault{
			{
				"chat that can't be created",
				"INSERT",
				"chats",
				func(t *testing.T, database *DB) error {
					_, _, err := database.CreateChat(t.Context(), "t", Message{Role: "user"})
					return err
				},
			},
			{
				"first message that can't be saved",
				"INSERT",
				"messages",
				func(t *testing.T, database *DB) error {
					_, _, err := database.CreateChat(t.Context(), "t", Message{Role: "user"})
					return err
				},
			},
			{
				"message that can't be saved",
				"INSERT",
				"messages",
				func(t *testing.T, database *DB) error {
					_, err := database.AddMessage(t.Context(), Message{ChatID: 1, Role: "user"})
					return err
				},
			},
			{
				"chat time that can't be moved",
				"UPDATE",
				"chats",
				func(t *testing.T, database *DB) error {
					execSQL(t, database, "INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '')")
					_, err := database.AddMessage(t.Context(), Message{ChatID: 1, Role: "user"})
					return err
				},
			},
		},
	)
}

func TestChatReadsOnAClosedDatabaseAreReported(t *testing.T) {
	database := openTestStore(t)
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ctx := t.Context()
	reads := map[string]func() error{
		"Chats":             func() error { _, err := database.Chats(ctx); return err },
		"Chat":              func() error { _, err := database.Chat(ctx, 1); return err },
		"Messages":          func() error { _, err := database.Messages(ctx, 1, 0); return err },
		"ActivityTypes":     func() error { _, err := database.ActivityTypes(ctx); return err },
		"ActivitiesBetween": func() error { _, err := database.ActivitiesBetween(ctx, "a", "b", ""); return err },
		"Activity":          func() error { _, err := database.Activity(ctx, 1); return err },
		"LastSync":          func() error { _, err := database.LastSync(ctx); return err },
		"HealthDays":        func() error { _, err := database.HealthDays(ctx, KindSleep, "a", "b"); return err },
	}
	for name, read := range reads {
		if err := read(); err == nil {
			t.Errorf("%s on a closed database succeeded", name)
		}
	}
}

func TestCorruptChatRowsAreReported(t *testing.T) {
	checkCorruptRows(
		t,
		[]corruptRow{
			{
				"bad chat start",
				"INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', 'then', '')",
				func(t *testing.T, database *DB) error {
					_, err := database.Chats(t.Context())
					return err
				},
			},
			{
				"bad chat last message",
				"INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', 'then')",
				func(t *testing.T, database *DB) error {
					_, err := database.Chat(t.Context(), 1)
					return err
				},
			},
			{
				"bad message time",
				`INSERT INTO chats (title, started_at, last_message_at) VALUES ('t', '', '');
			INSERT INTO messages (chat_id, seq, turn, role, created_at) VALUES (1, 1, 1, 'user', 'then')`,
				func(t *testing.T, database *DB) error {
					_, err := database.Messages(t.Context(), 1, 0)
					return err
				},
			},
			{
				"bad about-me time",
				"INSERT INTO about_me (text, created_at, split_status) VALUES ('t', 'then', 'done')",
				func(t *testing.T, database *DB) error {
					_, err := database.AboutMeVersions(t.Context())
					return err
				},
			},
			{
				"bad activity start",
				"UPDATE activities SET start_local = 'then'",
				func(t *testing.T, database *DB) error {
					_, err := database.ActivitiesBetween(t.Context(), "2026-12-01", "2026-12-01", "")
					return err
				},
			},
			{
				"bad activity start by id",
				"UPDATE activities SET start_local = 'then'",
				func(t *testing.T, database *DB) error {
					_, err := database.Activity(t.Context(), 1)
					return err
				},
			},
		},
	)
}
