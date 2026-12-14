package garminsync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// catchUpRefused fetches the history of health kinds Garmin refused earlier
// and provides again: from the first day missed to the last day the health
// phase has done, saving the next day to fetch after each chunk.
func (run *syncRun) catchUpRefused(ctx context.Context) error {
	missing, err := RefusedKinds(ctx, run.database)
	if err != nil {
		return err
	}
	end := *run.health.mark
	if *run.health.resumeAt != "" {
		end = *run.health.resumeAt
	}
	for index, kind := range healthKinds {
		from, ok := missing[kind]
		if !ok || run.refused[kind] {
			continue
		}
		if err := run.catchUp(ctx, run.health.items[index], kind, from, end); err != nil {
			return err
		}
	}
	return nil
}

// catchUp fetches kind's chunks from from to end, both YYYY-MM-DD, stopping
// at a failure or a new refusal.
func (run *syncRun) catchUp(ctx context.Context, kindItem chunkItem, kind, from, end string) error {
	if end == "" { // the health phase hasn't started; it fetches everything
		return ClearRefused(ctx, run.database, kind)
	}
	last, err := parseDay(end)
	if err != nil {
		return fmt.Errorf("saved health progress: %w", err)
	}
	day, err := parseDay(from)
	if err != nil {
		return fmt.Errorf("refused %s from %q: %w", kind, from, err)
	}
	for !day.After(last) {
		next, more, err := run.catchUpChunk(ctx, kindItem, kind, day, last)
		if err != nil || !more {
			return err
		}
		day = next
	}
	return ClearRefused(ctx, run.database, kind)
}

// catchUpChunk fetches kind's chunk starting on day and saves the day after
// it as the next to fetch. It reports false when the catch-up must stop: the
// chunk failed, now or earlier in this sync, or Garmin refused the kind again.
func (run *syncRun) catchUpChunk(ctx context.Context, kindItem chunkItem, kind string, day, last time.Time) (time.Time, bool, error) {
	item := kindItem.prefix + formatDay(day)
	if run.attempted[item] { // failed earlier in this sync
		return time.Time{}, false, nil
	}
	chunk := nextChunk(day, last)
	if err := run.fetchItem(ctx, kindItem, item, chunk); errors.Is(err, errRetryLater) || err == nil && run.refused[kind] {
		return time.Time{}, false, nil
	} else if err != nil {
		return time.Time{}, false, err
	}
	next := addDays(chunk.to, 1)
	return next, true, SetRefusedFrom(ctx, run.database, kind, formatDay(next))
}

// refuse stops requesting kind for the rest of the sync and remembers the
// first day of its history still to fetch: from, or an earlier failed chunk
// of the kind, whose failures it forgets so they don't count as skipped.
func (run *syncRun) refuse(ctx context.Context, kind string, from time.Time) error {
	run.refused[kind] = true
	run.worker.markUnavailable(kind)
	first := formatDay(from)
	failed, err := ClearFailures(ctx, run.database, kind+":")
	if err != nil {
		return err
	}
	if day := strings.TrimPrefix(failed, kind+":"); failed != "" && day < first {
		first = day
	}
	return RefuseFrom(ctx, run.database, kind, first) // keeps an earlier missing day
}
