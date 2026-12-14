package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/chat"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/memory"
)

// memoryTimeLayout is the date format of the memory API (decision 7), in the
// configured zone.
const memoryTimeLayout = "2006-01-02 15:04:05"

// MemoryService is the memory the /api/memory routes use. *LiveMemory is the
// real one.
type MemoryService interface {
	// NewestAboutMe is db.ErrNotFound before the first save.
	NewestAboutMe(ctx context.Context) (db.AboutMe, error)
	// AboutMeVersions returns every version, oldest first.
	AboutMeVersions(ctx context.Context) ([]db.AboutMe, error)
	Memories(ctx context.Context) ([]db.Memory, error)
	Save(ctx context.Context, text string) error
	// SplitAgain is db.ErrNotFailed unless the newest version failed.
	SplitAgain(ctx context.Context) error
	// EditMemory and DeleteMemory are db.ErrNotFound for an unknown id or a
	// block entry.
	EditMemory(ctx context.Context, id int64, edit db.MemoryEdit) error
	DeleteMemory(ctx context.Context, id int64) error
}

// LiveMemory joins the splitter and the store behind MemoryService.
type LiveMemory struct {
	*memory.Splitter
	database *db.DB
	waker    chat.Waker
	now      func() time.Time
}

// NewLiveMemory returns the MemoryService over splitter and db. waker is told
// after each edit or delete, so the archived entry's piece gets embedded; it
// must not be nil.
func NewLiveMemory(splitter *memory.Splitter, database *db.DB, waker chat.Waker, now func() time.Time) *LiveMemory {
	return &LiveMemory{Splitter: splitter, database: database, waker: waker, now: now}
}

// NewestAboutMe returns the newest version, or db.ErrNotFound.
func (live *LiveMemory) NewestAboutMe(ctx context.Context) (db.AboutMe, error) {
	return live.database.NewestAboutMe(ctx)
}

// AboutMeVersions returns every version, oldest first.
func (live *LiveMemory) AboutMeVersions(ctx context.Context) ([]db.AboutMe, error) {
	return live.database.AboutMeVersions(ctx)
}

// Memories returns every entry.
func (live *LiveMemory) Memories(ctx context.Context) ([]db.Memory, error) {
	return live.database.Memories(ctx)
}

// EditMemory changes a chat entry, archiving the old one, and wakes the waker.
func (live *LiveMemory) EditMemory(ctx context.Context, id int64, edit db.MemoryEdit) error {
	return live.wakeAfter(live.database.EditMemory(ctx, id, edit, live.now()))
}

// DeleteMemory archives and deletes a chat entry, and wakes the waker.
func (live *LiveMemory) DeleteMemory(ctx context.Context, id int64) error {
	return live.wakeAfter(live.database.DeleteMemory(ctx, id, live.now()))
}

// wakeAfter wakes the waker unless err is set, and returns err.
func (live *LiveMemory) wakeAfter(err error) error {
	if err == nil {
		live.waker.Wake()
	}
	return err
}

type memoryHandlers struct {
	memory   MemoryService
	location *time.Location
}

// MemoryRoutes is the memory feature: about-me, its versions and split, and
// the entries. location is the zone of entry dates; nil means UTC.
func MemoryRoutes(service MemoryService, location *time.Location) Feature {
	if location == nil {
		location = time.UTC
	}
	return &memoryHandlers{memory: service, location: location}
}

func (handlers *memoryHandlers) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/memory":             handlers.get,
		"GET /api/memory/me/versions": handlers.versions,
		"PUT /api/memory/me":          handlers.putAboutMe,
		"POST /api/memory/me/split":   handlers.splitAgain,
		"PUT /api/memory/{id}":        handlers.put,
		"DELETE /api/memory/{id}":     handlers.delete,
	}
}

type aboutMeJSON struct {
	ID          int64            `json:"id"`
	Text        string           `json:"text"`
	CreatedAt   string           `json:"created_at"`
	SplitStatus string           `json:"split_status"`
	SplitError  string           `json:"split_error"`
	Entries     []blockEntryJSON `json:"entries"`
}

type blockEntryJSON struct {
	ID     int64   `json:"id"`
	Key    string  `json:"key"`
	Text   string  `json:"text"`
	Date   *string `json:"date"`
	Approx bool    `json:"approx"`
}

type chatEntryJSON struct {
	ID     int64   `json:"id"`
	Key    string  `json:"key"`
	Kind   string  `json:"kind"`
	Text   string  `json:"text"`
	Reason string  `json:"reason"`
	Date   *string `json:"date"`
	Approx bool    `json:"approx"`
}

type memoryJSON struct {
	AboutMe     *aboutMeJSON    `json:"about_me"`
	ChatEntries []chatEntryJSON `json:"chat_entries"`
}

type versionJSON struct {
	ID        int64  `json:"id"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// editRequest is the PUT /api/memory/{id} body (decision 24).
type editRequest struct {
	Text          string `json:"text"`
	Reason        string `json:"reason"`
	Date          string `json:"date"`
	Approx        bool   `json:"approx"`
	ArchiveReason string `json:"archive_reason"`
}

func dateOrNil(date string) *string {
	if date == "" {
		return nil
	}
	return &date
}

func (handlers *memoryHandlers) get(writer http.ResponseWriter, request *http.Request) {
	ctx := request.Context()
	newest, err := handlers.memory.NewestAboutMe(ctx)
	hasBlock := err == nil
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		InternalError(writer, "read about me", err)
		return
	}
	entries, err := handlers.memory.Memories(ctx)
	if err != nil {
		InternalError(writer, "read memories", err)
		return
	}
	var block *db.AboutMe
	if hasBlock {
		block = &newest
	}
	WriteJSON(writer, http.StatusOK, handlers.toMemoryJSON(block, entries))
}

// toMemoryJSON builds the GET body; block is nil before the first save.
func (handlers *memoryHandlers) toMemoryJSON(block *db.AboutMe, entries []db.Memory) memoryJSON {
	out := memoryJSON{ChatEntries: []chatEntryJSON{}}
	if block != nil {
		out.AboutMe = &aboutMeJSON{
			ID:          block.ID,
			Text:        block.Text,
			CreatedAt:   block.CreatedAt.In(handlers.location).Format(memoryTimeLayout),
			SplitStatus: block.SplitStatus,
			SplitError:  block.SplitError,
			Entries:     []blockEntryJSON{},
		}
	}
	for _, entry := range entries {
		if entry.Source == db.SourceBlock {
			if block != nil {
				out.AboutMe.Entries = append(out.AboutMe.Entries, blockEntryJSON{
					ID:     entry.ID,
					Key:    entry.Key,
					Text:   entry.Text,
					Date:   dateOrNil(entry.Date),
					Approx: entry.Approx,
				})
			}
			continue
		}
		out.ChatEntries = append(out.ChatEntries, chatEntryJSON{
			ID:     entry.ID,
			Key:    entry.Key,
			Kind:   entry.Kind,
			Text:   entry.Text,
			Reason: entry.Reason,
			Date:   dateOrNil(entry.Date),
			Approx: entry.Approx,
		})
	}
	return out
}

func (handlers *memoryHandlers) versions(writer http.ResponseWriter, request *http.Request) {
	found, err := handlers.memory.AboutMeVersions(request.Context())
	if err != nil {
		InternalError(writer, "read about me versions", err)
		return
	}
	out := make([]versionJSON, 0, len(found))
	for _, version := range slices.Backward(found) {
		out = append(out, versionJSON{
			ID:        version.ID,
			Text:      version.Text,
			CreatedAt: version.CreatedAt.In(handlers.location).Format(memoryTimeLayout),
		})
	}
	WriteJSON(writer, http.StatusOK, map[string][]versionJSON{"versions": out})
}

func (handlers *memoryHandlers) putAboutMe(writer http.ResponseWriter, request *http.Request) {
	var body textRequest
	if !ReadBody(writer, request, &body) {
		return
	}
	if err := handlers.memory.Save(request.Context(), strings.TrimSpace(body.Text)); err != nil {
		InternalError(writer, "save about me", err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (handlers *memoryHandlers) splitAgain(writer http.ResponseWriter, request *http.Request) {
	err := handlers.memory.SplitAgain(request.Context())
	switch {
	case err == nil:
		writer.WriteHeader(http.StatusNoContent)
	case errors.Is(err, db.ErrNotFailed):
		WriteError(writer, http.StatusConflict, "the newest about-me version has not failed")
	default:
		InternalError(writer, "split about me again", err)
	}
}

func (handlers *memoryHandlers) put(writer http.ResponseWriter, request *http.Request) {
	id, ok := memoryIDOf(writer, request)
	if !ok {
		return
	}
	var body editRequest
	if !ReadBody(writer, request, &body) {
		return
	}
	ctx := request.Context()
	entries, err := handlers.memory.Memories(ctx)
	if err != nil {
		InternalError(writer, "read memories", err)
		return
	}
	found := findChatEntry(entries, id)
	if found == nil {
		WriteError(writer, http.StatusNotFound, "memory entry not found")
		return
	}
	body.Text = memory.OneLine(body.Text)
	date, err := memory.CheckEntry(found.Key, body.Text, body.Date, body.Approx)
	if err != nil {
		WriteError(writer, http.StatusBadRequest, err.Error())
		return
	}
	body.Reason, err = memory.CheckReason(body.Reason)
	if err != nil {
		WriteError(writer, http.StatusBadRequest, err.Error())
		return
	}
	if found.Kind == db.KindCoachNote && body.Reason == "" {
		WriteError(writer, http.StatusBadRequest, "a coach_note needs a reason")
		return
	}
	err = handlers.memory.EditMemory(ctx, id, db.MemoryEdit{
		Text:          body.Text,
		Reason:        body.Reason,
		Date:          date,
		ArchiveReason: body.ArchiveReason,
		Approx:        body.Approx,
	})
	handlers.finish(writer, "edit memory", err)
}

// findChatEntry returns the chat entry with id, or nil.
func findChatEntry(entries []db.Memory, id int64) *db.Memory {
	for index := range entries {
		if entries[index].ID == id && entries[index].Source == db.SourceChat {
			return &entries[index]
		}
	}
	return nil
}

func (handlers *memoryHandlers) delete(writer http.ResponseWriter, request *http.Request) {
	id, ok := memoryIDOf(writer, request)
	if !ok {
		return
	}
	handlers.finish(writer, "delete memory", handlers.memory.DeleteMemory(request.Context(), id))
}

// finish answers an edit or delete: 204, 404 for an unknown id or a block entry.
func (handlers *memoryHandlers) finish(writer http.ResponseWriter, what string, err error) {
	switch {
	case err == nil:
		writer.WriteHeader(http.StatusNoContent)
	case errors.Is(err, db.ErrNotFound):
		WriteError(writer, http.StatusNotFound, "memory entry not found")
	default:
		InternalError(writer, what, err)
	}
}

func memoryIDOf(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(writer, http.StatusBadRequest, "bad memory id")
		return 0, false
	}
	return id, true
}
