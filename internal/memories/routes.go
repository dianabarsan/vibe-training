package memories

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/server"
)

// memoryTimeLayout is the date format of the memory API, the same as the data
// tools and the stored entries, in the configured zone.
const memoryTimeLayout = "2006-01-02 15:04:05"

// Routes returns the memory routes: about-me, its versions and split, and the
// entries.
func (feature *Feature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/memory":             feature.get,
		"GET /api/memory/me/versions": feature.versions,
		"PUT /api/memory/me":          feature.putAboutMe,
		"POST /api/memory/me/split":   feature.splitAgain,
		"PUT /api/memory/{id}":        feature.put,
		"DELETE /api/memory/{id}":     feature.delete,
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
	Type   string  `json:"type"`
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

// editRequest is the PUT /api/memory/{id} body: an edit changes text, reason,
// date and approx; key and type stay fixed.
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

func (feature *Feature) get(writer http.ResponseWriter, request *http.Request) {
	ctx := request.Context()
	newest, err := GetNewestAboutMe(ctx, feature.database)
	hasBlock := err == nil
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		server.InternalError(writer, "read about me", err)
		return
	}
	entries, err := GetMemories(ctx, feature.database)
	if err != nil {
		server.InternalError(writer, "read memories", err)
		return
	}
	var block *AboutMe
	if hasBlock {
		block = &newest
	}
	server.WriteJSON(writer, http.StatusOK, feature.toMemoryJSON(block, entries))
}

// toMemoryJSON builds the GET body; block is nil before the first save.
func (feature *Feature) toMemoryJSON(block *AboutMe, entries []Memory) memoryJSON {
	out := memoryJSON{ChatEntries: []chatEntryJSON{}}
	if block != nil {
		out.AboutMe = &aboutMeJSON{
			ID:          block.ID,
			Text:        block.Text,
			CreatedAt:   block.CreatedAt.In(feature.location).Format(memoryTimeLayout),
			SplitStatus: block.SplitStatus,
			SplitError:  block.SplitError,
			Entries:     []blockEntryJSON{},
		}
	}
	for _, entry := range entries {
		if entry.Source == SourceBlock {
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
			Type:   entry.Type,
			Text:   entry.Text,
			Reason: entry.Reason,
			Date:   dateOrNil(entry.Date),
			Approx: entry.Approx,
		})
	}
	return out
}

func (feature *Feature) versions(writer http.ResponseWriter, request *http.Request) {
	found, err := GetAboutMeVersions(request.Context(), feature.database)
	if err != nil {
		server.InternalError(writer, "read about me versions", err)
		return
	}
	out := make([]versionJSON, 0, len(found))
	for _, version := range slices.Backward(found) {
		out = append(out, versionJSON{
			ID:        version.ID,
			Text:      version.Text,
			CreatedAt: version.CreatedAt.In(feature.location).Format(memoryTimeLayout),
		})
	}
	server.WriteJSON(writer, http.StatusOK, map[string][]versionJSON{"versions": out})
}

// aboutMeRequest is the body of PUT /api/memory/me.
type aboutMeRequest struct {
	Text string `json:"text"`
}

func (feature *Feature) putAboutMe(writer http.ResponseWriter, request *http.Request) {
	var body aboutMeRequest
	if !server.ReadBody(writer, request, &body) {
		return
	}
	if err := feature.splitter.Save(request.Context(), strings.TrimSpace(body.Text)); err != nil {
		server.InternalError(writer, "save about me", err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (feature *Feature) splitAgain(writer http.ResponseWriter, request *http.Request) {
	err := feature.splitter.SplitAgain(request.Context())
	switch {
	case err == nil:
		writer.WriteHeader(http.StatusNoContent)
	case errors.Is(err, ErrNotFailed):
		server.WriteError(writer, http.StatusConflict, "the newest about-me version has not failed")
	default:
		server.InternalError(writer, "split about me again", err)
	}
}

func (feature *Feature) put(writer http.ResponseWriter, request *http.Request) {
	id, ok := memoryIDOf(writer, request)
	if !ok {
		return
	}
	var body editRequest
	if !server.ReadBody(writer, request, &body) {
		return
	}
	ctx := request.Context()
	entries, err := GetMemories(ctx, feature.database)
	if err != nil {
		server.InternalError(writer, "read memories", err)
		return
	}
	found := findChatEntry(entries, id)
	if found == nil {
		server.WriteError(writer, http.StatusNotFound, "memory entry not found")
		return
	}
	body.Text = OneLine(body.Text)
	date, err := CheckEntry(found.Key, body.Text, body.Date, body.Approx)
	if err != nil {
		server.WriteError(writer, http.StatusBadRequest, err.Error())
		return
	}
	body.Reason, err = CheckReason(body.Reason)
	if err != nil {
		server.WriteError(writer, http.StatusBadRequest, err.Error())
		return
	}
	if found.Type == TypeCoachNote && body.Reason == "" {
		server.WriteError(writer, http.StatusBadRequest, "a coach_note needs a reason")
		return
	}
	err = feature.editMemory(ctx, id, MemoryEdit{
		Text:          body.Text,
		Reason:        body.Reason,
		Date:          date,
		ArchiveReason: body.ArchiveReason,
		Approx:        body.Approx,
	})
	feature.finish(writer, "edit memory", err)
}

// findChatEntry returns the chat entry with id, or nil.
func findChatEntry(entries []Memory, id int64) *Memory {
	for index := range entries {
		if entries[index].ID == id && entries[index].Source == SourceChat {
			return &entries[index]
		}
	}
	return nil
}

func (feature *Feature) delete(writer http.ResponseWriter, request *http.Request) {
	id, ok := memoryIDOf(writer, request)
	if !ok {
		return
	}
	feature.finish(writer, "delete memory", feature.deleteMemory(request.Context(), id))
}

// finish answers an edit or delete: 204, 404 for an unknown id or a block entry.
func (feature *Feature) finish(writer http.ResponseWriter, what string, err error) {
	switch {
	case err == nil:
		writer.WriteHeader(http.StatusNoContent)
	case errors.Is(err, db.ErrNotFound):
		server.WriteError(writer, http.StatusNotFound, "memory entry not found")
	default:
		server.InternalError(writer, what, err)
	}
}

func memoryIDOf(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil {
		server.WriteError(writer, http.StatusBadRequest, "bad memory id")
		return 0, false
	}
	return id, true
}
