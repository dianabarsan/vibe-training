package garminsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/garminconnector"
	"github.com/dianabarsan/vibe-training/internal/health"
)

// syncRun is the state of one sync, kept across the passes that follow a
// throttle so that nothing done before it is fetched again.
type syncRun struct {
	// worker receives the state shown by Status; everything else the run
	// reads or writes goes through the fields below.
	worker   *Worker
	database *db.DB
	garmin   garminconnector.Garmin
	location *time.Location
	log      *slog.Logger
	now      func() time.Time

	progress Progress
	today    time.Time
	// startedAt is when the sync started; the phases fetch up to its day, so
	// it is saved as the last sync time.
	startedAt time.Time
	// activities and health are the two chunked phases.
	activities, health *phase
	// attempted holds the chunk items this sync already fetched or failed.
	attempted map[string]bool
	// tried holds the runs whose splits this sync already attempted.
	tried map[int64]bool
	// refused holds the health types not to request in this sync: refused by
	// Garmin in it, or in an earlier sync unless this is the first since a
	// restart.
	refused map[string]bool

	// syncID is the run's row in the syncs table.
	syncID int64
	// stopErrorID is the error that left work for the next sync (the first
	// item failure before its last attempt, or the rejected key); 0 if none.
	stopErrorID int64
	// fromDay and toDay are the window the run fetches, set by start.
	fromDay, toDay string
	// savedActivities, savedDays and savedSplits count what the run stored:
	// activity ids, health days and runs with splits.
	savedActivities map[int64]bool
	savedDays       map[string]bool
	savedSplits     int
}

// phase is one chunked phase: its saved progress and how to fetch its items.
type phase struct {
	// mark is the newest day done; extendTo and resumeAt describe a pending
	// "Fetch another year" (see db.Progress). They point into syncRun.progress.
	mark, extendTo, resumeAt *string
	// items fetch one chunk each, in order. A chunk's failure key is the
	// item's prefix followed by the chunk's first day.
	items []chunkItem
	// blocked marks a phase stopped at a failed chunk; the next sync retries it.
	blocked bool
}

// chunkItem fetches and stores one type of data for a chunk.
type chunkItem struct {
	prefix string
	fetch  func(ctx context.Context, item string, chunk span) error
}

// newSyncRun returns the state of a new sync for worker.
func newSyncRun(worker *Worker) *syncRun {
	run := &syncRun{
		worker:          worker,
		database:        worker.database,
		garmin:          worker.garmin,
		location:        worker.location,
		log:             worker.log,
		now:             worker.now,
		attempted:       map[string]bool{},
		tried:           map[int64]bool{},
		refused:         map[string]bool{},
		savedActivities: map[int64]bool{},
		savedDays:       map[string]bool{},
	}
	progress := &run.progress
	run.activities = &phase{
		mark:     &progress.ActivitiesDoneTo,
		extendTo: &progress.ActivitiesExtendTo,
		resumeAt: &progress.ActivitiesResumeAt,
		items:    []chunkItem{{phaseActivities + ":", run.activityChunk}},
	}
	run.health = &phase{
		mark:     &progress.HealthDoneTo,
		extendTo: &progress.HealthExtendTo,
		resumeAt: &progress.HealthResumeAt,
	}
	for _, healthType := range health.Types {
		run.health.items = append(
			run.health.items,
			chunkItem{
				healthType + ":",
				func(ctx context.Context, item string, chunk span) error {
					return run.healthChunk(ctx, healthType, item, chunk)
				},
			},
		)
	}
	return run
}

// start loads the progress and sets the phases' starting points: the saved
// backfill progress, moved back to the sync window once a sync has completed.
func (run *syncRun) start(ctx context.Context, extend bool) error {
	progress, err := GetProgress(ctx, run.database)
	if err != nil {
		return err
	}
	run.progress = progress
	run.startedAt = run.now()
	run.today = dayOf(run.startedAt, run.location)
	switch {
	case run.progress.BackfillFrom == "":
		run.progress.BackfillFrom = formatDay(run.today.AddDate(0, -backfillMonths, 0))
	case extend:
		if err := run.extend(); err != nil {
			return err
		}
	}
	if !run.progress.LastSyncAt.IsZero() {
		run.moveMarksToWindow()
	}
	run.setWindow()
	run.worker.setLastSyncAt(run.progress.LastSyncEnd)
	return SetProgress(ctx, run.database, run.progress)
}

// moveMarksToWindow moves each phase's mark, and the mark a pending extension
// resumes at, back to the day before the sync window.
func (run *syncRun) moveMarksToWindow() {
	mark := formatDay(addDays(windowStart(run.today, run.progress.LastSyncAt, run.location), -1))
	for _, phase := range []*phase{run.activities, run.health} {
		*phase.mark = earlierMark(*phase.mark, mark)
		if *phase.resumeAt != "" {
			*phase.resumeAt = earlierMark(*phase.resumeAt, mark)
		}
	}
}

// extend moves the backfill start 12 months back. Each phase fetches the
// added year from its start, then jumps back to where it was, so the days it
// already has aren't fetched again.
func (run *syncRun) extend() error {
	from, err := parseDay(run.progress.BackfillFrom)
	if err != nil {
		return fmt.Errorf("saved backfill start: %w", err)
	}
	run.progress.BackfillFrom = formatDay(from.AddDate(0, -backfillMonths, 0))
	gapEnd := formatDay(addDays(from, -1))
	for _, phase := range []*phase{run.activities, run.health} {
		// FetchAnotherYear waits for the backfill and any earlier extension,
		// so the mark is set and no other jump is pending.
		*phase.resumeAt, *phase.extendTo, *phase.mark = *phase.mark, gapEnd, ""
	}
	return nil
}

// pass runs the phases in order. A phase stopped at a failed item doesn't
// stop the later ones.
func (run *syncRun) pass(ctx context.Context) error {
	if err := run.chunkPhase(ctx, run.activities); err != nil {
		return err
	}
	if err := run.chunkPhase(ctx, run.health); err != nil {
		return err
	}
	return run.splits(ctx)
}

// complete reports whether every phase reached today.
func (run *syncRun) complete() bool { return !run.activities.blocked && !run.health.blocked }

// markSynced saves a complete sync's start, the basis of the next window
// (the phases fetched up to its day, however long the sync took), and its
// end, shown on the Data page.
func (run *syncRun) markSynced(ctx context.Context) error {
	run.progress.LastSyncAt, run.progress.LastSyncEnd = run.startedAt, run.now()
	if err := SetProgress(ctx, run.database, run.progress); err != nil {
		return err
	}
	run.worker.setLastSyncAt(run.progress.LastSyncEnd)
	return nil
}

// chunkPhase first retries the phase's failed chunks that lie in days already
// done, then fetches chunks from the day after its mark to today, saving the
// mark after each. A chunk that fails blocks the phase until the next sync.
func (run *syncRun) chunkPhase(ctx context.Context, phase *phase) error {
	if phase.blocked {
		return nil
	}
	if phase == run.health {
		if err := run.catchUpRefused(ctx); err != nil {
			return err
		}
	}
	if err := run.retryDone(ctx, phase); err != nil {
		return err
	}
	for {
		more, err := run.nextPhaseChunk(ctx, phase)
		if err != nil || !more {
			return err
		}
	}
}

// nextPhaseChunk fetches the chunk after phase's mark and saves the new mark.
// It reports false once the phase has reached its end or is blocked at a
// failed chunk.
func (run *syncRun) nextPhaseChunk(ctx context.Context, phase *phase) (bool, error) {
	if err := run.endFetchedExtension(ctx, phase); err != nil {
		return false, err
	}
	chunk, ok, err := run.chunkAfterMark(phase)
	if err != nil || !ok {
		return false, err
	}
	if err := run.fetchChunk(ctx, phase, chunk); errors.Is(err, errRetryLater) {
		phase.blocked = true
		return false, nil
	} else if err != nil {
		return false, err
	}
	*phase.mark = formatDay(chunk.to)
	return true, SetProgress(ctx, run.database, run.progress)
}

// endFetchedExtension sends phase back to where it was once the added year
// is fetched.
func (run *syncRun) endFetchedExtension(ctx context.Context, phase *phase) error {
	if *phase.resumeAt == "" || *phase.mark == "" || *phase.mark < *phase.extendTo {
		return nil
	}
	*phase.mark, *phase.extendTo, *phase.resumeAt = *phase.resumeAt, "", ""
	return SetProgress(ctx, run.database, run.progress)
}

// chunkAfterMark returns the chunk that follows phase's mark, or false when
// the mark has reached today.
func (run *syncRun) chunkAfterMark(phase *phase) (span, bool, error) {
	from, err := run.firstDay(*phase.mark)
	if err != nil {
		return span{}, false, err
	}
	if from.After(run.today) {
		return span{}, false, nil
	}
	limit, err := run.limit(phase)
	if err != nil {
		return span{}, false, err
	}
	return nextChunk(from, limit), true, nil
}

// limit returns the last day a chunk of phase may cover: today, or the end of
// the added year while an extension is pending.
func (run *syncRun) limit(phase *phase) (time.Time, error) {
	if *phase.resumeAt == "" {
		return run.today, nil
	}
	end, err := parseDay(*phase.extendTo)
	if err != nil {
		return time.Time{}, fmt.Errorf("saved extension end: %w", err)
	}
	return end, nil
}

// fetchChunk fetches each item of phase for chunk that this sync hasn't
// attempted yet, so a pass resumed after a throttle doesn't fetch them again.
func (run *syncRun) fetchChunk(ctx context.Context, phase *phase, chunk span) error {
	for _, healthTypeItem := range phase.items {
		if err := run.fetchItem(ctx, healthTypeItem, healthTypeItem.prefix+formatDay(chunk.from), chunk); err != nil {
			return err
		}
	}
	return nil
}

// fetchItem fetches item unless this sync already attempted it.
func (run *syncRun) fetchItem(ctx context.Context, healthTypeItem chunkItem, item string, chunk span) error {
	if run.attempted[item] {
		return nil
	}
	err := healthTypeItem.fetch(ctx, item, chunk)
	if err == nil || errors.Is(err, errRetryLater) {
		run.attempted[item] = true
	}
	return err
}

// retryDone retries, once per sync, the failed chunks of phase that its mark
// has already passed: ones skipped after too many attempts and then given
// another go by Refresh, or ones a differently aligned chunk has since
// covered. Each starts on its failed chunk's first day, so success clears the
// failure.
func (run *syncRun) retryDone(ctx context.Context, phase *phase) error {
	for _, healthTypeItem := range phase.items {
		items, err := GetRetryableItems(ctx, run.database, healthTypeItem.prefix)
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := run.retryFailedChunk(ctx, phase, healthTypeItem, item); err != nil {
				return err
			}
		}
	}
	return nil
}

// retryFailedChunk fetches the failed chunk item again if phase has passed its
// day and this sync hasn't attempted it yet.
func (run *syncRun) retryFailedChunk(ctx context.Context, phase *phase, healthTypeItem chunkItem, item string) error {
	day := strings.TrimPrefix(item, healthTypeItem.prefix)
	if run.attempted[item] || !phase.done(day) {
		return nil
	}
	from, err := parseDay(day)
	if err != nil {
		return fmt.Errorf("failed item %q: %w", item, err)
	}
	limit, err := run.limit(phase)
	if err != nil {
		return err
	}
	if day > *phase.extendTo {
		limit = run.today // past the added year
	}
	if err := run.fetchItem(ctx, healthTypeItem, item, nextChunk(from, limit)); err != nil && !errors.Is(err, errRetryLater) {
		return err
	}
	return nil
}

// done reports whether day, YYYY-MM-DD, is in the days phase has fetched: up
// to its mark, or between the added year and the mark it resumes at.
func (phase *phase) done(day string) bool {
	if *phase.mark != "" && day <= *phase.mark {
		return true
	}
	return *phase.resumeAt != "" && day > *phase.extendTo && day <= *phase.resumeAt
}

// firstDay returns the day after mark, or the backfill start if mark is "".
func (run *syncRun) firstDay(mark string) (time.Time, error) {
	if mark == "" {
		day, err := parseDay(run.progress.BackfillFrom)
		if err != nil {
			return time.Time{}, fmt.Errorf("saved backfill start: %w", err)
		}
		return day, nil
	}
	day, err := parseDay(mark)
	if err != nil {
		return time.Time{}, fmt.Errorf("saved progress: %w", err)
	}
	return addDays(day, 1), nil
}

// activityChunk stores the activities of chunk and deletes the stored ones in
// chunk that Garmin no longer has. A changed activity loses its splits in the
// store, so the splits phase fetches them again.
func (run *syncRun) activityChunk(ctx context.Context, item string, chunk span) error {
	from, to := chunk.request()
	list, err := activities.FetchActivities(ctx, run.garmin, run.location, from, to)
	if err != nil {
		return run.failed(ctx, phaseActivities, item, err)
	}
	// Only the chunk itself: the extra days at each end belong to the chunks
	// either side, and Garmin may file an activity near midnight differently.
	touched, err := activities.ReplaceBetween(ctx, run.database, formatDay(chunk.from), formatDay(chunk.to), list)
	// A changed or deleted run's splits start again from a clean count. The
	// runs written before an error or a stop are cleared too, so none keeps
	// an old give-up count.
	if deleteErr := run.deleteSplitFailures(context.WithoutCancel(ctx), touched); deleteErr != nil {
		return errors.Join(err, deleteErr)
	}
	if err != nil {
		return err
	}
	for _, activity := range list {
		run.savedActivities[activity.ID] = true
	}
	return DeleteFailure(ctx, run.database, item)
}

// failed handles a failed Garmin request for item. A throttle, a rejected
// key or the end of ctx stop the pass. Any other error is recorded and
// logged: errRetryLater until the item has failed db.MaxAttempts times,
// then nil so the sync goes on without it.
func (run *syncRun) failed(ctx context.Context, phaseName, item string, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, auth.ErrInvalidKey):
		return run.keyRejected(ctx, phaseName, item, err)
	case errors.Is(err, garminconnect.ErrRateLimited):
		return run.throttled(ctx, phaseName, item, err)
	}
	return run.recordFailure(ctx, phaseName, item, err)
}

func scanSync(rows *sql.Rows) (Sync, error) {
	var run Sync
	var startedAt string
	var endedAt sql.NullString
	var errorID sql.NullInt64
	if err := rows.Scan(
		&run.ID,
		&startedAt,
		&endedAt,
		&run.Trigger,
		&run.FromDay,
		&run.ToDay,
		&run.Activities,
		&run.HealthDays,
		&run.Splits,
		&run.Outcome,
		&errorID,
	); err != nil {
		return Sync{}, err
	}
	run.ErrorID = errorID.Int64
	var err error
	if run.StartedAt, err = db.ParseTime(startedAt); err != nil {
		return Sync{}, fmt.Errorf("sync start: %w", err)
	}
	if run.EndedAt, err = db.ParseTime(endedAt.String); err != nil {
		return Sync{}, fmt.Errorf("sync end: %w", err)
	}
	return run, nil
}

// deleteSplitFailures forgets the failed split fetches of the runs ids.
func (run *syncRun) deleteSplitFailures(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		if err := DeleteFailure(ctx, run.database, SplitsItem(id)); err != nil {
			return err
		}
	}
	return nil
}
