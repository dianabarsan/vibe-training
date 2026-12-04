// Package garminsync keeps the store's copy of Garmin data up to date: a
// background worker backfills history, then syncs a short recent window on
// request, saving progress after every chunk so a restart resumes.
package garminsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"
	"github.com/dianabarsan/garmin-training/garmin-connect/auth"

	"github.com/dianabarsan/vibe-training/internal/store"
)

const (
	// throttleWait is how long the worker waits after Garmin throttles it.
	throttleWait = 5 * time.Minute
	// staleAfter is how old the last sync must be for TriggerIfStale to sync.
	staleAfter = 15 * time.Minute
	// splitMeters is the length of a run's computed splits.
	splitMeters = 1000
)

// Worker states, as reported by Status.
const (
	StateNotConnected = "not_connected" // no Garmin key configured
	StateKeyRejected  = "key_rejected"  // Garmin rejected the key; stopped until restart
	StateSyncing      = "syncing"
	StateThrottled    = "throttled" // waiting until Status.RetryAt
	StateUpToDate     = "up_to_date"
	StateIdle         = "idle" // not started yet, or the last sync left work for the next
)

// Sync phases, as recorded in the sync log.
const (
	phaseActivities = "activities"
	phaseHealth     = "health"
	phaseSplits     = "splits"
)

// Sync log event kinds.
const (
	eventThrottled = "throttled"
	eventFailed    = "failed"
)

var (
	// errThrottled ends a pass when Garmin throttles; the sync resumes later.
	errThrottled = errors.New("throttled by Garmin")
	// errKeyRejected ends the sync and stops the worker.
	errKeyRejected = errors.New("garmin rejected the API key")
	// errRetryLater stops a phase at an item that failed, leaving it and
	// everything after it to the next sync.
	errRetryLater = errors.New("item failed; retry on the next sync")
)

// Status is the worker's state for the Data page.
type Status struct {
	// State is one of the State constants.
	State string
	// RetryAt is when a throttled worker tries again; zero otherwise.
	RetryAt time.Time
	// LastSyncAt is when the last complete sync ended; zero if never.
	LastSyncAt time.Time
	// SkippedItems counts items that failed store.MaxAttempts times.
	SkippedItems int
	// Unavailable lists the health kinds Garmin refuses to provide.
	Unavailable []string
}

// Worker fetches Garmin data into the store, one sync at a time.
type Worker struct {
	st      *store.Store
	g       Garmin
	counter *RequestCounter
	loc     *time.Location
	log     *slog.Logger
	now     func() time.Time
	// trigger holds at most one pending sync request.
	trigger chan struct{}

	mu          sync.Mutex
	state       string
	retryAt     time.Time
	lastSyncAt  time.Time
	lastRunEnd  time.Time // when the last sync ended, complete or not
	skipped     int
	unavailable []string
	// extend is set by FetchAnotherYear and cleared once a sync has saved the
	// extension, so a second press in between is ignored.
	extend bool
	// retryRefused makes the next sync ask again for the kinds in unavailable.
	retryRefused bool
}

// New returns a worker that syncs g into st, with "today" and the sync window
// in loc. A nil g means no Garmin key is configured: the worker does nothing.
func New(st *store.Store, g Garmin, counter *RequestCounter, loc *time.Location, log *slog.Logger, now func() time.Time) *Worker {
	state := StateIdle
	if g == nil {
		state = StateNotConnected
	}
	return &Worker{
		st: st, g: g, counter: counter, loc: loc, log: log, now: now,
		trigger: make(chan struct{}, 1),
		state:   state,
	}
}

// Run syncs straight away (which starts or resumes the backfill), then once
// per Trigger, until ctx ends. It returns when ctx ends.
func (w *Worker) Run(ctx context.Context) {
	if w.g == nil {
		<-ctx.Done()
		return
	}
	w.loadRefused(ctx)
	for w.sync(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-w.trigger:
		}
	}
	<-ctx.Done()
}

// loadRefused shows the kinds Garmin refused before the restart as
// unavailable, while the first sync asks for each of them once more.
func (w *Worker) loadRefused(ctx context.Context) {
	missing, err := w.st.RefusedKinds(ctx)
	if err != nil {
		w.log.Error("garmin sync: read refused kinds", "err", err)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, kind := range healthKinds {
		if _, ok := missing[kind]; ok {
			w.unavailable = append(w.unavailable, kind)
		}
	}
	w.retryRefused = true
}

// Trigger asks for a sync. During a sync it queues one more (further requests
// are dropped); while throttled, not connected or rejected it does nothing.
func (w *Worker) Trigger() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.triggerLocked()
}

// triggerLocked queues a sync if the state allows one, and reports whether it
// did. w.mu must be held.
func (w *Worker) triggerLocked() bool {
	if !w.canSyncLocked() {
		return false
	}
	select {
	case w.trigger <- struct{}{}:
	default: // one is already pending
	}
	return true
}

// canSyncLocked reports whether the state allows a new sync request. w.mu
// must be held.
func (w *Worker) canSyncLocked() bool {
	switch w.state {
	case StateNotConnected, StateKeyRejected, StateThrottled:
		return false
	}
	return true
}

// TriggerIfStale asks for a sync when none is running and the last one ended
// at least staleAfter ago.
func (w *Worker) TriggerIfStale() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state != StateIdle && w.state != StateUpToDate {
		return
	}
	if w.now().Sub(w.lastRunEnd) < staleAfter {
		return
	}
	w.triggerLocked()
}

// Refresh gives skipped items another attempt and asks for a sync. Like
// Trigger, it does nothing while throttled, not connected or rejected.
func (w *Worker) Refresh() {
	w.mu.Lock()
	canSync := w.canSyncLocked()
	w.mu.Unlock()
	if !canSync {
		return
	}
	// Reset before triggering, so the sync sees the reset.
	ctx := context.Background()
	if err := w.st.ResetSkipped(ctx); err != nil {
		w.log.Error("garmin sync: reset skipped items", "err", err)
		return
	}
	w.updateSkipped(ctx)
	w.mu.Lock()
	w.retryRefused = true
	w.mu.Unlock()
	w.Trigger()
}

// FetchAnotherYear extends the history 12 months further back and asks for a
// sync that fetches it. It does nothing while an earlier extension, or the
// first backfill, is unfinished, so repeated presses add only one year.
func (w *Worker) FetchAnotherYear() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.extend || !w.canSyncLocked() {
		return
	}
	// Read under w.mu: a sync clears w.extend under it only after saving the
	// extension, so this read sees either the flag or the saved extension.
	p, err := w.st.GetProgress(context.Background())
	if err != nil {
		w.log.Error("garmin sync: read progress", "err", err)
		return
	}
	if p.LastSyncAt.IsZero() || p.ActivitiesResumeAt != "" || p.HealthResumeAt != "" {
		return
	}
	if w.triggerLocked() {
		w.extend = true
	}
}

// Status returns the worker's current state.
func (w *Worker) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Status{
		State:        w.state,
		RetryAt:      w.retryAt,
		LastSyncAt:   w.lastSyncAt,
		SkippedItems: w.skipped,
		Unavailable:  slices.Clone(w.unavailable),
	}
}

// sync runs one sync to its end, waiting out throttles. It reports whether
// the worker should keep going: false once ctx ends or the key is rejected.
func (w *Worker) sync(ctx context.Context) bool {
	w.mu.Lock()
	select {
	case <-w.trigger: // this sync answers any request made before it started
	default:
	}
	extend, retryRefused := w.extend, w.retryRefused
	w.retryRefused = false
	refused := slices.Clone(w.unavailable)
	w.state = StateSyncing
	w.mu.Unlock()
	w.counter.Reset()

	r := newSyncRun(w, ctx)
	if !retryRefused {
		for _, kind := range refused {
			r.refused[kind] = true
		}
	}
	err := r.start(extend)
	if extend && err == nil {
		w.mu.Lock()
		w.extend = false // saved by start; if start failed, the next sync retries
		w.mu.Unlock()
	}
	for err == nil {
		err = r.pass()
		if !errors.Is(err, errThrottled) {
			break
		}
		err = w.waitOutThrottle(ctx)
	}
	return w.finish(ctx, r, err)
}

// waitOutThrottle waits throttleWait, or until ctx ends.
func (w *Worker) waitOutThrottle(ctx context.Context) error {
	w.setState(StateThrottled, w.now().Add(throttleWait))
	timer := time.NewTimer(throttleWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		w.setState(StateSyncing, time.Time{})
		return nil
	}
}

// finish records how the sync ended and reports whether to keep going.
func (w *Worker) finish(ctx context.Context, r *syncRun, err error) bool {
	if ctx.Err() != nil {
		return false // shutting down; progress is saved
	}
	state, keepGoing := StateIdle, true
	switch {
	case errors.Is(err, errKeyRejected):
		state, keepGoing = StateKeyRejected, false
	case err != nil:
		w.log.Error("garmin sync: stopped", "err", err)
	case r.complete():
		if err := r.markSynced(); err != nil {
			w.log.Error("garmin sync: save sync time", "err", err)
		} else {
			state = StateUpToDate
		}
	}
	w.updateSkipped(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state, w.retryAt = state, time.Time{}
	w.lastRunEnd = w.now()
	return keepGoing
}

func (w *Worker) setState(state string, retryAt time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state, w.retryAt = state, retryAt
}

func (w *Worker) setLastSyncAt(t time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastSyncAt = t
}

// updateSkipped refreshes the skipped item count shown by Status.
func (w *Worker) updateSkipped(ctx context.Context) {
	n, err := w.st.SkippedItems(ctx)
	if err != nil {
		w.log.Error("garmin sync: count skipped items", "err", err)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.skipped = n
}

// markUnavailable records that Garmin refuses to provide kind.
func (w *Worker) markUnavailable(kind string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.unavailable, kind) {
		w.unavailable = append(w.unavailable, kind)
	}
}

// markAvailable removes kind from the kinds Garmin refuses.
func (w *Worker) markAvailable(kind string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.unavailable = slices.DeleteFunc(w.unavailable, func(k string) bool { return k == kind })
}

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
		if *ph.resumeAt != "" && *ph.mark != "" && *ph.mark >= *ph.extendTo {
			// The added year is fetched: go back to where the phase was.
			*ph.mark, *ph.extendTo, *ph.resumeAt = *ph.resumeAt, "", ""
			if err := r.w.st.SetProgress(r.ctx, r.p); err != nil {
				return err
			}
		}
		from, err := r.firstDay(*ph.mark)
		if err != nil {
			return err
		}
		if from.After(r.today) {
			return nil
		}
		limit, err := r.limit(ph)
		if err != nil {
			return err
		}
		c := nextChunk(from, limit)
		if err := r.fetchChunk(ph, c); errors.Is(err, errRetryLater) {
			ph.blocked = true
			return nil
		} else if err != nil {
			return err
		}
		*ph.mark = formatDay(c.to)
		if err := r.w.st.SetProgress(r.ctx, r.p); err != nil {
			return err
		}
	}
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

// catchUpRefused fetches the history of health kinds Garmin refused earlier
// and provides again: from the first day missed to the last day the health
// phase has done, saving the next day to fetch after each chunk.
func (r *syncRun) catchUpRefused() error {
	missing, err := r.w.st.RefusedKinds(r.ctx)
	if err != nil {
		return err
	}
	end := *r.health.mark
	if *r.health.resumeAt != "" {
		end = *r.health.resumeAt
	}
	for i, kind := range healthKinds {
		from, ok := missing[kind]
		if !ok || r.refused[kind] {
			continue
		}
		if err := r.catchUp(r.health.items[i], kind, from, end); err != nil {
			return err
		}
	}
	return nil
}

// catchUp fetches kind's chunks from from to end, both YYYY-MM-DD, stopping
// at a failure or a new refusal.
func (r *syncRun) catchUp(it chunkItem, kind, from, end string) error {
	if end == "" { // the health phase hasn't started; it fetches everything
		return r.w.st.ClearRefused(r.ctx, kind)
	}
	last, err := parseDay(end)
	if err != nil {
		return fmt.Errorf("saved health progress: %w", err)
	}
	d, err := parseDay(from)
	if err != nil {
		return fmt.Errorf("refused %s from %q: %w", kind, from, err)
	}
	for !d.After(last) {
		item := it.prefix + formatDay(d)
		if r.attempted[item] { // failed earlier in this sync
			return nil
		}
		c := nextChunk(d, last)
		if err := r.fetchItem(it, item, c); errors.Is(err, errRetryLater) || err == nil && r.refused[kind] {
			return nil
		} else if err != nil {
			return err
		}
		d = addDays(c.to, 1)
		if err := r.w.st.SetRefusedFrom(r.ctx, kind, formatDay(d)); err != nil {
			return err
		}
	}
	return r.w.st.ClearRefused(r.ctx, kind)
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

// healthChunk stores kind for c, unless Garmin refuses to provide it.
func (r *syncRun) healthChunk(kind, item string, c span) error {
	if r.refused[kind] {
		// Keep the skipped days in the history to fetch later, such as an
		// added year fetched while the kind is refused.
		return r.w.st.RefuseFrom(r.ctx, kind, formatDay(c.from))
	}
	from, to := c.request()
	days, err := r.fetchHealth(kind, from, to)
	if errors.Is(err, garminconnect.ErrForbidden) && r.ctx.Err() == nil {
		r.w.log.Warn("garmin sync: Garmin refuses this data type; skipping it", "kind", kind, "err", err)
		return r.refuse(kind, c.from)
	}
	if err != nil {
		return r.failed(phaseHealth, item, err)
	}
	for _, d := range days {
		if err := r.w.st.UpsertHealthDay(r.ctx, kind, d.day, d.raw); err != nil {
			return err
		}
	}
	r.w.markAvailable(kind)
	return r.w.st.ClearFailure(r.ctx, item)
}

// refuse stops requesting kind for the rest of the sync and remembers the
// first day of its history still to fetch: from, or an earlier failed chunk
// of the kind, whose failures it forgets so they don't count as skipped.
func (r *syncRun) refuse(kind string, from time.Time) error {
	r.refused[kind] = true
	r.w.markUnavailable(kind)
	first := formatDay(from)
	failed, err := r.w.st.ClearFailures(r.ctx, kind+":")
	if err != nil {
		return err
	}
	if d := strings.TrimPrefix(failed, kind+":"); failed != "" && d < first {
		first = d
	}
	return r.w.st.RefuseFrom(r.ctx, kind, first) // keeps an earlier missing day
}

// healthKinds are the health data types fetched, in order.
var healthKinds = []string{store.KindDaily, store.KindSleep, store.KindHRV, store.KindVO2Max}

// healthDay is one day of one health kind, as Garmin sent it.
type healthDay struct {
	day string
	raw json.RawMessage
}

// fetchHealth fetches kind for [from, to], skipping entries without a date.
func (r *syncRun) fetchHealth(kind string, from, to time.Time) ([]healthDay, error) {
	g, ctx := r.w.g, r.ctx
	switch kind {
	case store.KindDaily:
		list, err := g.Dailies(ctx, from, to)
		return healthDays(list, err, func(d garminconnect.DailySummary) string { return d.CalendarDate })
	case store.KindSleep:
		list, err := g.Sleep(ctx, from, to)
		return healthDays(list, err, func(s garminconnect.Sleep) string { return s.CalendarDate })
	case store.KindHRV:
		list, err := g.HRV(ctx, from, to)
		return healthDays(list, err, func(h garminconnect.HRVSummary) string { return h.CalendarDate })
	default: // store.KindVO2Max
		list, err := g.VO2Max(ctx, from, to)
		return healthDays(list, err, vo2MaxDate)
	}
}

// vo2MaxDate returns the day of a VO2 max entry, from whichever estimate it has.
func vo2MaxDate(v garminconnect.VO2MaxDay) string {
	switch {
	case v.Generic != nil:
		return v.Generic.CalendarDate
	case v.Cycling != nil:
		return v.Cycling.CalendarDate
	}
	return ""
}

// healthDays pairs each entry of list with its day.
func healthDays[T interface{ Raw() json.RawMessage }](list []T, err error, day func(T) string) ([]healthDay, error) {
	if err != nil {
		return nil, err
	}
	out := make([]healthDay, 0, len(list))
	for _, v := range list {
		if d := day(v); d != "" {
			out = append(out, healthDay{d, v.Raw()})
		}
	}
	return out, nil
}

// splits fetches the splits of each run that needs them, newest first. A run
// whose splits fail is left for the next sync.
func (r *syncRun) splits() error {
	for {
		// Every run tried in this sync may still be listed, so ask for one more.
		ids, err := r.w.st.RunsNeedingSplits(r.ctx, len(r.tried)+1)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(ids, func(id int64) bool { return !r.tried[id] })
		if i < 0 {
			return nil
		}
		if err := r.runSplits(ids[i]); err != nil && !errors.Is(err, errRetryLater) {
			return err
		}
		r.tried[ids[i]] = true
	}
}

// runSplits fetches and stores one run's splits.
func (r *syncRun) runSplits(id int64) error {
	item := store.SplitsItem(id)
	series, err := r.w.g.Series(r.ctx, id)
	var splits []garminconnect.Split
	if err == nil {
		splits, err = series.Splits(splitMeters)
	}
	switch {
	case errors.Is(err, garminconnect.ErrNoDistance):
		// A treadmill run without a footpod: it has no splits, which is not a failure.
		if err := r.w.st.MarkNoSplits(r.ctx, id); err != nil {
			return err
		}
	case err != nil:
		return r.failed(phaseSplits, item, err)
	default:
		if err := r.w.st.ReplaceSplits(r.ctx, id, toSplits(splits)); err != nil {
			return err
		}
	}
	return r.w.st.ClearFailure(r.ctx, item)
}

// failed handles a failed Garmin request for item. A throttle, a rejected
// key or the end of ctx stop the pass. Any other error is recorded and
// logged: errRetryLater until the item has failed store.MaxAttempts times,
// then nil so the sync goes on without it.
func (r *syncRun) failed(phase, item string, err error) error {
	w := r.w
	switch {
	case r.ctx.Err() != nil:
		return r.ctx.Err()
	case errors.Is(err, auth.ErrInvalidKey):
		w.log.Error("garmin sync: Garmin rejected the API key; fix GARMIN_API_KEY and restart", "err", err)
		return errKeyRejected
	case errors.Is(err, garminconnect.ErrRateLimited):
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

// toActivity converts a Garmin activity for the store.
func toActivity(a garminconnect.Activity, loc *time.Location) store.Activity {
	start := localStart(a, loc)
	return store.Activity{
		ID:         a.ID,
		StartLocal: start,
		Day:        start.Format(time.DateOnly),
		TypeKey:    a.Type.Key,
		Name:       a.Name,
		DistanceM:  a.Distance,
		DurationS:  a.Duration,
		AvgHR:      a.AverageHR,
		Raw:        a.Raw(),
	}
}

// localStart returns a's start on the local clock where it was recorded, so
// a 23:30 run counts on that day. Garmin sends that time without an offset
// as startTimeLocal; the offset is its difference from startTimeGMT. An
// activity without it is placed in loc.
func localStart(a garminconnect.Activity, loc *time.Location) time.Time {
	var aux struct {
		Local garminconnect.Timestamp `json:"startTimeLocal"`
	}
	if err := json.Unmarshal(a.Raw(), &aux); err != nil || aux.Local.IsZero() {
		return a.StartTime.In(loc)
	}
	offset := aux.Local.Sub(a.StartTime.Time)
	return a.StartTime.In(time.FixedZone("", int(offset/time.Second)))
}

// toSplits converts computed splits for the store.
func toSplits(in []garminconnect.Split) []store.Split {
	out := make([]store.Split, 0, len(in))
	for _, s := range in {
		out = append(out, store.Split{
			Index:     s.Index,
			DistanceM: s.Distance,
			DurationS: s.Duration,
			AvgHR:     s.AvgHeartRate,
			Partial:   s.Partial,
		})
	}
	return out
}
