package garminsync

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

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
