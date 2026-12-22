package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
)

// run holds what one sync or fetch history needs.
type run struct {
	database *db.DB
	garmin   garminconnector.Garmin
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
	syncID   int64
	// errorID is the id of the last errors row failed wrote; 0 for none.
	errorID int64
}

// Errors that end a whole run, not just one item type.
var (
	errThrottled   = errors.New("throttled by Garmin")
	errKeyRejected = errors.New("garmin rejected the API key")
	errForbidden   = errors.New("garmin denied access to data")
)

// Error codes (errors.code) of sync errors.
const (
	codeThrottled        = "throttled"
	codeKeyRejected      = "key_rejected"
	codePermissionsError = "permissions_error"
	codeFailed           = "failed"       // any other Garmin error
	codeStore            = "store"        // a database write failed
	codeParseFailed      = "parse_failed" // a downloaded activity file couldn't be read
	codeInterrupted      = "interrupted"  // the previous sync never ended (restart)
)

// syncErrorDetail is errors.detail of sync errors, as JSON.
type syncErrorDetail struct {
	ItemType      string `json:"item_type"`
	ActivityID    int64  `json:"activity_id,omitempty"` // file failures
	RequestsSoFar int    `json:"requests_so_far"`
}

// errStore marks a failed database write, so failed records it as one.
type errStore struct{ err error }

func (failure errStore) Error() string { return failure.err.Error() }

func (failure errStore) Unwrap() error { return failure.err }

// errParse marks a downloaded file that couldn't be read, so failed records
// it as one.
type errParse struct{ err error }

func (failure errParse) Error() string { return failure.err.Error() }

func (failure errParse) Unwrap() error { return failure.err }

// failed records err for itemType (and activityID, for a file) in the errors
// table and returns it. A throttle, a rejected key or a denied access comes
// back joined with errThrottled, errKeyRejected or errForbidden, so the
// worker ends the run.
func (run *run) failed(ctx context.Context, itemType string, activityID int64, err error) error {
	code, ends := classify(err)
	detail, marshalErr := json.Marshal(syncErrorDetail{
		ItemType:      itemType,
		ActivityID:    activityID,
		RequestsSoFar: run.garmin.RequestCount(),
	})
	if marshalErr != nil {
		run.log.Error("garmin sync: encode error detail", "err", marshalErr)
	}
	run.log.Warn("garmin sync: failed", "type", itemType, "activity", activityID, "code", code, "err", err)
	errorID, addErr := errorlog.Add(ctx, run.database.SQL(), errorlog.Error{
		At:      run.now(),
		Type:    "sync",
		Code:    code,
		Message: err.Error(),
		Detail:  string(detail),
		LinkID:  run.syncID,
	})
	if addErr != nil {
		run.log.Error("garmin sync: record error", "code", code, "err", addErr)
	} else {
		run.errorID = errorID
	}
	if ends != nil {
		return errors.Join(ends, err)
	}
	return err
}

// classify returns err's error code and, for an error that ends the run, the
// error the worker checks for.
func classify(err error) (code string, ends error) {
	switch {
	case errors.Is(err, garminconnect.ErrRateLimited):
		return codeThrottled, errThrottled
	// Any 401 is a rejected key, from the token exchange or any request
	// (owner, 2026-12-22).
	case errors.Is(err, auth.ErrInvalidKey), errors.Is(err, garminconnect.ErrUnauthorized):
		return codeKeyRejected, errKeyRejected
	case errors.Is(err, garminconnect.ErrForbidden):
		return codePermissionsError, errForbidden
	case errors.As(err, new(errStore)):
		return codeStore, nil
	case errors.As(err, new(errParse)):
		return codeParseFailed, nil
	}
	return codeFailed, nil
}

// endsRun reports whether err ends the whole run.
func endsRun(err error) bool {
	return errors.Is(err, errThrottled) || errors.Is(err, errKeyRejected) || errors.Is(err, errForbidden)
}
