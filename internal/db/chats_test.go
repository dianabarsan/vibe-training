package db_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

var chatStart = time.Date(2026, 12, 8, 9, 0, 0, 0, time.FixedZone("east", 2*3600))

func userMessage(content string, at time.Time) db.Message {
	return db.Message{Role: "user", Content: content, CreatedAt: at}
}

func mustCreateChat(t *testing.T, database *db.DB, title string) (db.Chat, db.Message) {
	t.Helper()
	chat, first, err := database.CreateChat(t.Context(), title, userMessage("hello", chatStart))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	return chat, first
}

func TestCreateChatSavesFirstMessage(t *testing.T) {
	database := openStore(t)
	chat, first := mustCreateChat(t, database, "hello")

	if first.CreatedAt.Location() != time.UTC {
		t.Errorf("first.CreatedAt location = %v, want UTC", first.CreatedAt.Location())
	}
	if first.Seq != 1 || first.Turn != 1 || first.ChatID != chat.ID || first.ID == 0 {
		t.Errorf("first message = %+v", first)
	}
	if !chat.StartedAt.Equal(chatStart) || !chat.LastMessageAt.Equal(chatStart) {
		t.Errorf("chat times = %v, %v", chat.StartedAt, chat.LastMessageAt)
	}
	chats, err := database.Chats(t.Context())
	if err != nil {
		t.Fatalf("Chats: %v", err)
	}
	if len(chats) != 1 || chats[0] != chat {
		t.Errorf("Chats = %+v, want [%+v]", chats, chat)
	}
}

func TestAddMessageNumbersSeq(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "hello")

	later := chatStart.Add(time.Minute)
	second, err := database.AddMessage(t.Context(), db.Message{ChatID: chat.ID, Turn: 1, Round: 1, Role: "assistant", CreatedAt: later})
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	third, err := database.AddMessage(t.Context(), db.Message{ChatID: chat.ID, Turn: 1, Round: 1, Role: "tool", CreatedAt: later.Add(time.Minute)})
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	if second.Seq != 2 || third.Seq != 3 {
		t.Errorf("seq = %d, %d, want 2, 3", second.Seq, third.Seq)
	}
	got, err := database.Chat(t.Context(), chat.ID)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if !got.LastMessageAt.Equal(later.Add(time.Minute)) || !got.StartedAt.Equal(chatStart) {
		t.Errorf("chat times = %v, %v", got.StartedAt, got.LastMessageAt)
	}
}

func TestAddMessageKeepsEveryColumn(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "hello")
	errorID, err := errorlog.Add(t.Context(), database.SQL(), errorlog.Error{At: chatStart, Type: "model", Message: "boom"})
	if err != nil {
		t.Fatalf("errorlog.Add: %v", err)
	}
	want := db.Message{
		ChatID:     chat.ID,
		Turn:       1,
		Round:      2,
		Role:       "assistant",
		Content:    "c",
		ToolCalls:  "[]",
		ToolCallID: "call_1",
		ToolName:   "get_sleep",
		ToolArgs:   "{}",
		Model:      "m",
		TokensIn:   10,
		TokensOut:  5,
		DurationMS: 120,
		IsError:    true,
		ErrorID:    errorID,
		DataFresh:  true,
		CreatedAt:  chatStart.Add(time.Second),
	}
	saved, err := database.AddMessage(t.Context(), want)
	if err != nil {
		t.Fatalf("AddMessage: %v", err)
	}
	got, err := database.Messages(t.Context(), chat.ID, 1)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	// AddMessage does not look the error up; Messages joins its message in.
	saved.ErrorMessage = "boom"
	if len(got) != 1 || got[0] != saved {
		t.Errorf("Messages = %+v, want [%+v]", got, saved)
	}
}

func TestMessagesAfterSeq(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "hello")
	for range 3 {
		if _, err := database.AddMessage(t.Context(), db.Message{ChatID: chat.ID, Turn: 1, Role: "tool", CreatedAt: chatStart}); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}
	got, err := database.Messages(t.Context(), chat.ID, 1)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(got) != 3 || got[0].Seq != 2 || got[2].Seq != 4 {
		t.Errorf("Messages after 1 = %+v", got)
	}
}

func TestChatsNewestFirst(t *testing.T) {
	database := openStore(t)
	older, _, err := database.CreateChat(t.Context(), "older", userMessage("a", chatStart))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	newer, _, err := database.CreateChat(t.Context(), "newer", userMessage("b", chatStart.Add(time.Hour)))
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	chats, err := database.Chats(t.Context())
	if err != nil {
		t.Fatalf("Chats: %v", err)
	}
	if len(chats) != 2 || chats[0].ID != newer.ID || chats[1].ID != older.ID {
		t.Errorf("Chats = %+v", chats)
	}
}

func TestChatUnknown(t *testing.T) {
	database := openStore(t)
	if _, err := database.Chat(t.Context(), 99); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Chat(99) error = %v, want ErrNotFound", err)
	}
	if _, err := database.AddMessage(t.Context(), db.Message{ChatID: 99, Role: "user"}); err == nil {
		t.Error("AddMessage to an unknown chat succeeded")
	}
}

func typedActivity(id int64, day, typeKey string, typeID, parentID int64) db.Activity {
	activity := run(id, day)
	activity.TypeKey, activity.TypeID = typeKey, typeID
	activity.ParentTypeID = parentID
	return activity
}

func seedTypedActivities(t *testing.T, database *db.DB) {
	t.Helper()
	mustUpsert(t, database, typedActivity(1, "2026-12-01", "running", 1, 17))
	mustUpsert(t, database, typedActivity(2, "2026-12-02", "trail_running", 6, 1))
	mustUpsert(t, database, typedActivity(3, "2026-12-03", "treadmill_running", 18, 1))
	mustUpsert(t, database, typedActivity(4, "2026-12-04", "strength_training", 13, 29))
	mustUpsert(t, database, typedActivity(5, "2026-12-09", "running", 1, 17))
}

func activityIDs(activities []db.Activity) []int64 {
	ids := make([]int64, len(activities))
	for index, activity := range activities {
		ids[index] = activity.ID
	}
	return ids
}

func TestActivitiesBetweenParentKey(t *testing.T) {
	database := openStore(t)
	seedTypedActivities(t, database)

	tests := []struct {
		name    string
		typeKey string
		want    []int64
	}{
		{"running includes its sub types", "running", []int64{1, 2, 3}},
		{"a sub type returns only itself", "trail_running", []int64{2}},
		{"empty type returns all in range", "", []int64{1, 2, 3, 4}},
		{"unknown type returns none", "swimming", nil},
	}
	for _, test := range tests {
		got, err := database.ActivitiesBetween(t.Context(), "2026-12-01", "2026-12-04", test.typeKey)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		for _, activity := range got {
			if len(activity.Raw) == 0 {
				t.Errorf("%s: activity %d has no Raw", test.name, activity.ID)
			}
		}
		ids := activityIDs(got)
		if len(ids) != len(test.want) {
			t.Errorf("%s: ids = %v, want %v", test.name, ids, test.want)
			continue
		}
		for index := range ids {
			if ids[index] != test.want[index] {
				t.Errorf("%s: ids = %v, want %v", test.name, ids, test.want)
			}
		}
	}
}

func TestActivityTypesCounts(t *testing.T) {
	database := openStore(t)
	seedTypedActivities(t, database)
	got, err := database.ActivityTypes(t.Context())
	if err != nil {
		t.Fatalf("ActivityTypes: %v", err)
	}
	if len(got) != 4 || got[0] != (db.TypeCount{Key: "running", Count: 2}) {
		t.Errorf("ActivityTypes = %+v", got)
	}
	for _, typeCount := range got {
		if typeCount.Key == "trail_running" && typeCount.ParentKey != "running" {
			t.Errorf("trail_running parent = %q, want running", typeCount.ParentKey)
		}
		if typeCount.Key == "treadmill_running" && typeCount.ParentKey != "running" {
			t.Errorf("treadmill_running parent = %q, want running", typeCount.ParentKey)
		}
	}
}

func TestActivityByID(t *testing.T) {
	database := openStore(t)
	seedTypedActivities(t, database)
	got, err := database.Activity(t.Context(), 2)
	if err != nil {
		t.Fatalf("Activity: %v", err)
	}
	if got.TypeKey != "trail_running" || got.ParentTypeKey != "running" || got.TypeID != 6 || got.ParentTypeID != 1 || len(got.Raw) == 0 {
		t.Errorf("Activity = %+v", got)
	}
	if _, err := database.Activity(t.Context(), 99); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Activity(99) error = %v, want ErrNotFound", err)
	}
}

func TestHealthDays(t *testing.T) {
	database := openStore(t)
	for _, day := range []string{"2026-12-03", "2026-12-01", "2026-12-02"} {
		if err := database.UpsertHealthDay(t.Context(), db.KindSleep, day, json.RawMessage(`{"d":"`+day+`"}`)); err != nil {
			t.Fatalf("UpsertHealthDay: %v", err)
		}
	}
	if err := database.UpsertHealthDay(t.Context(), db.KindHRV, "2026-12-02", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("UpsertHealthDay: %v", err)
	}
	got, err := database.HealthDays(t.Context(), db.KindSleep, "2026-12-01", "2026-12-02")
	if err != nil {
		t.Fatalf("HealthDays: %v", err)
	}
	if len(got) != 2 || got[0].Day != "2026-12-01" || string(got[1].Raw) != `{"d":"2026-12-02"}` {
		t.Errorf("HealthDays = %+v", got)
	}
}

func TestAddErrorMessageLinksBothWays(t *testing.T) {
	database := openStore(t)
	chat, _ := mustCreateChat(t, database, "hello")
	failedAt := chatStart.Add(time.Minute)
	message := db.Message{ChatID: chat.ID, Turn: 1, Round: 1, Role: "assistant", IsError: true, CreatedAt: failedAt}
	failure := errorlog.Error{At: failedAt, Type: "model", Code: "http_429", Message: "rate limited", Detail: "{}"}

	saved, err := database.AddErrorMessage(t.Context(), message, failure)
	if err != nil {
		t.Fatalf("AddErrorMessage: %v", err)
	}
	rows, err := database.Messages(t.Context(), chat.ID, 1)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if saved.ErrorMessage != "rate limited" {
		t.Errorf("saved.ErrorMessage = %q, want the failure's message", saved.ErrorMessage)
	}
	if len(rows) != 1 || rows[0] != saved || saved.Seq != 2 || saved.ErrorID == 0 {
		t.Fatalf("Messages = %+v, want [%+v] with seq 2 and an error id", rows, saved)
	}
	recorded := listErrors(t, database, "model", 10)
	if len(recorded) != 1 || recorded[0].ID != saved.ErrorID || recorded[0].LinkID != saved.ID {
		t.Errorf("errors = %+v, want one linked to message %d with id %d", recorded, saved.ID, saved.ErrorID)
	}
	got, err := database.Chat(t.Context(), chat.ID)
	if err != nil || !got.LastMessageAt.Equal(failedAt) {
		t.Errorf("Chat = %+v, %v; want last_message_at %v", got, err, failedAt)
	}
}

func TestAddErrorMessageUnknownChat(t *testing.T) {
	database := openStore(t)
	message := db.Message{ChatID: 99, Role: "tool", IsError: true, CreatedAt: chatStart}

	if _, err := database.AddErrorMessage(t.Context(), message, errorlog.Error{At: chatStart, Type: "tool"}); err == nil {
		t.Fatal("AddErrorMessage for an unknown chat: want an error")
	}
	if recorded := listErrors(t, database, "tool", 10); len(recorded) != 0 {
		t.Errorf("errors = %+v, want none left behind", recorded)
	}
}
