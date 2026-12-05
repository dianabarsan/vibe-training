package garminsync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// syncRun is the state of one sync, kept across the passes that follow a
// throttle so that nothing done before it is fetched again.
type syncRun struct {
	w     *Worker
	ctx   context.Context
	p     store.Progress
	today time.Time
	// startedAt is when the sync started; the phases fetch up to its day, so
	// it is saved as the last sync time.
	startedAt time.Time
	// activities and health are the two chunked phases.
	activities, health *phase
	// attempted holds the chunk items this sync already fetched or failed.
	attempted map[string]bool
	// tried holds the runs whose splits this sync already attempted.
	tried map[int64]bool
	// refused holds the health kinds not to request in this sync: refused by
	// Garmin in it, or in an earlier sync unless Refresh asked to retry them.
	refused map[string]bool
}

// phase is one chunked phase: its saved progress and how to fetch its items.
type phase struct {
	// mark is the newest day done; extendTo and resumeAt describe a pending
	// "Fetch another year" (see store.Progress). They point into syncRun.p.
	mark, extendTo, resumeAt *string
	// items fetch one chunk each, in order. A chunk's failure key is the
	// item's prefix followed by the chunk's first day.
	items []chunkItem
	// blocked marks a phase stopped at a failed chunk; the next sync retries it.
	blocked bool
}

// chunkItem fetches and stores one kind of data for a chunk.
type chunkItem struct {
	prefix string
	fetch  func(item string, c span) error
}

// newSyncRun returns the state of a new sync.
func newSyncRun(w *Worker, ctx context.Context) *syncRun {
	r := &syncRun{w: w, ctx: ctx, attempted: map[string]bool{}, tried: map[int64]bool{}, refused: map[string]bool{}}
	r.activities = &phase{
		mark: &r.p.ActivitiesDoneTo, extendTo: &r.p.ActivitiesExtendTo, resumeAt: &r.p.ActivitiesResumeAt,
		items: []chunkItem{{phaseActivities + ":", r.activityChunk}},
	}
	r.health = &phase{
		mark: &r.p.HealthDoneTo, extendTo: &r.p.HealthExtendTo, resumeAt: &r.p.HealthResumeAt,
	}
	for _, kind := range healthKinds {
		r.health.items = append(r.health.items, chunkItem{kind + ":", func(item string, c span) error {
			return r.healthChunk(kind, item, c)
		}})
	}
	return r
}

// start loads the progress and sets the phases' starting points: the saved
// backfill progress, moved back to the sync window once a sync has completed.
func (r *syncRun) start(extend bool) error {
	p, err := r.w.st.GetProgress(r.ctx)
	if err != nil {
		return err
	}
	r.p = p
	r.startedAt = r.w.now()
	r.today = dayOf(r.startedAt, r.w.loc)
	switch {
	case r.p.BackfillFrom == "":
		r.p.BackfillFrom = formatDay(r.today.AddDate(0, -backfillMonths, 0))
	case extend:
		if err := r.extend(); err != nil {
			return err
		}
	}
	if !r.p.LastSyncAt.IsZero() {
		mark := formatDay(addDays(windowStart(r.today, r.p.LastSyncAt, r.w.loc), -1))
		for _, ph := range []*phase{r.activities, r.health} {
			*ph.mark = earlierMark(*ph.mark, mark)
			if *ph.resumeAt != "" {
				*ph.resumeAt = earlierMark(*ph.resumeAt, mark)
			}
		}
	}
	r.w.setLastSyncAt(r.p.LastSyncEnd)
	return r.w.st.SetProgress(r.ctx, r.p)
}

// extend moves the backfill start 12 months back. Each phase fetches the
// added year from its start, then jumps back to where it was, so the days it
// already has aren't fetched again.
func (r *syncRun) extend() error {
	from, err := parseDay(r.p.BackfillFrom)
	if err != nil {
		return fmt.Errorf("saved backfill start: %w", err)
	}
	r.p.BackfillFrom = formatDay(from.AddDate(0, -backfillMonths, 0))
	gapEnd := formatDay(addDays(from, -1))
	for _, ph := range []*phase{r.activities, r.health} {
		// FetchAnotherYear waits for the backfill and any earlier extension,
		// so the mark is set and no other jump is pending.
		*ph.resumeAt, *ph.extendTo, *ph.mark = *ph.mark, gapEnd, ""
	}
	return nil
}

// pass runs the phases in order. A phase stopped at a failed item doesn't
// stop the later ones.
func (r *syncRun) pass() error {
	if err := r.chunkPhase(r.activities); err != nil {
		return err
	}
	if err := r.chunkPhase(r.health); err != nil {
		return err
	}
	return r.splits()
}

// complete reports whether every phase reached today.
func (r *syncRun) complete() bool { return !r.activities.blocked && !r.health.blocked }

// markSynced saves a complete sync's start, the basis of the next window
// (the phases fetched up to its day, however long the sync took), and its
// end, shown on the Data page.
func (r *syncRun) markSynced() error {
	r.p.LastSyncAt, r.p.LastSyncEnd = r.startedAt, r.w.now()
	if err := r.w.st.SetProgress(r.ctx, r.p); err != nil {
		return err
	}
	r.w.setLastSyncAt(r.p.LastSyncEnd)
	return nil
}

// chunkPhase first retries the phase's failed chunks that lie in days already
// done, then fetches chunks from the day after its mark to today, saving the
// mark after each. A chunk that fails blocks the phase until the next sync.
func (r *syncRun) chunkPhase(ph *phase) error {
	if ph.blocked {
		return nil
	}
	if ph == r.health {
		if err := r.catchUpRefused(); err != nil {
			return err
		}
	}
	if err := r.retryDone(ph); err != nil {
		return err
	}
	for {
		more, err := r.nextPhaseChunk(ph)
		if err != nil || !more {
			return err
		}
	}
}

// nextPhaseChunk fetches the chunk after ph's mark and saves the new mark. It
// reports false once the phase has reached its end or is blocked at a failed
// chunk.
func (r *syncRun) nextPhaseChunk(ph *phase) (bool, error) {
	if err := r.endFetchedExtension(ph); err != nil {
		return false, err
	}
	c, ok, err := r.chunkAfterMark(ph)
	if err != nil || !ok {
		return false, err
	}
	if err := r.fetchChunk(ph, c); errors.Is(err, errRetryLater) {
		ph.blocked = true
		return false, nil
	} else if err != nil {
		return false, err
	}
	*ph.mark = formatDay(c.to)
	return true, r.w.st.SetProgress(r.ctx, r.p)
}

// endFetchedExtension sends ph back to where it was once the added year is
// fetched.
func (r *syncRun) endFetchedExtension(ph *phase) error {
	if *ph.resumeAt == "" || *ph.mark == "" || *ph.mark < *ph.extendTo {
		return nil
	}
	*ph.mark, *ph.extendTo, *ph.resumeAt = *ph.resumeAt, "", ""
	return r.w.st.SetProgress(r.ctx, r.p)
}

// chunkAfterMark returns the chunk that follows ph's mark, or false when the
// mark has reached today.
func (r *syncRun) chunkAfterMark(ph *phase) (span, bool, error) {
	from, err := r.firstDay(*ph.mark)
	if err != nil {
		return span{}, false, err
	}
	if from.After(r.today) {
		return span{}, false, nil
	}
	limit, err := r.limit(ph)
	if err != nil {
		return span{}, false, err
	}
	return nextChunk(from, limit), true, nil
}

// limit returns the last day a chunk of ph may cover: today, or the end of
// the added year while an extension is pending.
func (r *syncRun) limit(ph *phase) (time.Time, error) {
	if *ph.resumeAt == "" {
		return r.today, nil
	}
	end, err := parseDay(*ph.extendTo)
	if err != nil {
		return time.Time{}, fmt.Errorf("saved extension end: %w", err)
	}
	return end, nil
}

// fetchChunk fetches each item of ph for c that this sync hasn't attempted
// yet, so a pass resumed after a throttle doesn't fetch them again.
func (r *syncRun) fetchChunk(ph *phase, c span) error {
	for _, it := range ph.items {
		if err := r.fetchItem(it, it.prefix+formatDay(c.from), c); err != nil {
			return err
		}
	}
	return nil
}

// fetchItem fetches item unless this sync already attempted it.
func (r *syncRun) fetchItem(it chunkItem, item string, c span) error {
	if r.attempted[item] {
		return nil
	}
	err := it.fetch(item, c)
	if err == nil || errors.Is(err, errRetryLater) {
		r.attempted[item] = true
	}
	return err
}

// retryDone retries, once per sync, the failed chunks of ph that its mark has
// already passed: ones skipped after too many attempts and then given another
// go by Refresh, or ones a differently aligned chunk has since covered. Each
// starts on its failed chunk's first day, so success clears the failure.
func (r *syncRun) retryDone(ph *phase) error {
	for _, it := range ph.items {
		items, err := r.w.st.RetryableItems(r.ctx, it.prefix)
		if err != nil {
			return err
		}
		for _, item := range items {
			day := strings.TrimPrefix(item, it.prefix)
			if r.attempted[item] || !ph.done(day) {
				continue
			}
			from, err := parseDay(day)
			if err != nil {
				return fmt.Errorf("failed item %q: %w", item, err)
			}
			limit, err := r.limit(ph)
			if err != nil {
				return err
			}
			if day > *ph.extendTo {
				limit = r.today // past the added year
			}
			if err := r.fetchItem(it, item, nextChunk(from, limit)); err != nil &&
				!errors.Is(err, errRetryLater) {
				return err
			}
		}
	}
	return nil
}

// done reports whether day, YYYY-MM-DD, is in the days ph has fetched: up to
// its mark, or between the added year and the mark it resumes at.
func (ph *phase) done(day string) bool {
	if *ph.mark != "" && day <= *ph.mark {
		return true
	}
	return *ph.resumeAt != "" && day > *ph.extendTo && day <= *ph.resumeAt
}

// firstDay returns the day after mark, or the backfill start if mark is "".
func (r *syncRun) firstDay(mark string) (time.Time, error) {
	if mark == "" {
		d, err := parseDay(r.p.BackfillFrom)
		if err != nil {
			return time.Time{}, fmt.Errorf("saved backfill start: %w", err)
		}
		return d, nil
	}
	d, err := parseDay(mark)
	if err != nil {
		return time.Time{}, fmt.Errorf("saved progress: %w", err)
	}
	return addDays(d, 1), nil
}

// activityChunk stores the activities of c and deletes the stored ones in c
// that Garmin no longer has. A changed activity loses its splits in the
// store, so the splits phase fetches them again.
func (r *syncRun) activityChunk(item string, c span) error {
	from, to := c.request()
	list, err := r.w.g.Activities(r.ctx, from, to)
	if err != nil {
		return r.failed(phaseActivities, item, err)
	}
	keep := make([]int64, 0, len(list))
	for _, a := range list {
		if _, err := r.w.st.UpsertActivity(r.ctx, toActivity(a, r.w.loc)); err != nil {
			return err
		}
		keep = append(keep, a.ID)
	}
	// Only the chunk itself: the extra days at each end belong to the chunks
	// either side, and Garmin may file an activity near midnight differently.
	if _, err := r.w.st.DeleteActivitiesNotIn(r.ctx, formatDay(c.from), formatDay(c.to), keep); err != nil {
		return err
	}
	return r.w.st.ClearFailure(r.ctx, item)
}

// failed handles a failed Garmin request for item. A throttle, a rejected
// key or the end of ctx stop the pass. Any other error is recorded and
// logged: errRetryLater until the item has failed store.MaxAttempts times,
// then nil so the sync goes on without it.
func (r *syncRun) failed(phase, item string, err error) error {
	switch {
	case r.ctx.Err() != nil:
		return r.ctx.Err()
	case errors.Is(err, auth.ErrInvalidKey):
		r.w.log.Error("garmin sync: Garmin rejected the API key; fix GARMIN_API_KEY and restart", "err", err)
		return errKeyRejected
	case errors.Is(err, garminconnect.ErrRateLimited):
		return r.throttled(phase, item, err)
	}
	return r.recordFailure(phase, item, err)
}

// throttled logs a throttle by Garmin and returns errThrottled.
func (r *syncRun) throttled(phase, item string, err error) error {
	w := r.w
	requests := w.counter.Count()
	w.log.Warn("garmin sync: throttled by Garmin; retrying later",
		"phase", phase, "item", item, "requests", requests, "retry_in", throttleWait)
	if err := w.st.LogEvent(r.ctx, store.Event{
		At: w.now(), Kind: eventThrottled, Phase: phase, Item: item, RequestsSoFar: requests, Reason: err.Error(),
	}); err != nil {
		return err
	}
	return errThrottled
}

// recordFailure counts a failed attempt at item and logs it. It returns
// errRetryLater until the item has failed store.MaxAttempts times, then nil.
func (r *syncRun) recordFailure(phase, item string, err error) error {
	w := r.w
	attempts, serr := w.st.RecordFailure(r.ctx, item, err.Error())
	if serr != nil {
		return serr
	}
	w.log.Warn("garmin sync: item failed", "phase", phase, "item", item, "attempt", attempts, "err", err)
	if serr := w.st.LogEvent(r.ctx, store.Event{
		At: w.now(), Kind: eventFailed, Phase: phase, Item: item, Attempt: attempts,
		RequestsSoFar: w.counter.Count(), Reason: err.Error(),
	}); serr != nil {
		return serr
	}
	if attempts >= store.MaxAttempts {
		return nil
	}
	return errRetryLater
}
