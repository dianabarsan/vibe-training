package garminsync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dianabarsan/vibe-training/internal/health"
)

// catchUpRefused fetches the history of health types Garmin refused earlier
// and provides again: from the first day missed to the last day the health
// phase has done, saving the next day to fetch after each chunk.
func (run *syncRun) catchUpRefused(ctx context.Context) error {
	missing, err := GetRefusedHealthTypes(ctx, run.database)
	if err != nil {
		return err
	}
	end := *run.health.mark
	if *run.health.resumeAt != "" {
		end = *run.health.resumeAt
	}
	for index, healthType := range health.Types {
		from, ok := missing[healthType]
		if !ok || run.refused[healthType] {
			continue
		}
		if err := run.catchUp(ctx, run.health.items[index], healthType, from, end); err != nil {
			return err
		}
	}
	return nil
}

// catchUp fetches healthType's chunks from from to end, both YYYY-MM-DD, stopping
// at a failure or a new refusal.
func (run *syncRun) catchUp(ctx context.Context, healthTypeItem chunkItem, healthType, from, end string) error {
	if end == "" { // the health phase hasn't started; it fetches everything
		return DeleteRefused(ctx, run.database, healthType)
	}
	last, err := parseDay(end)
	if err != nil {
		return fmt.Errorf("saved health progress: %w", err)
	}
	day, err := parseDay(from)
	if err != nil {
		return fmt.Errorf("refused %s from %q: %w", healthType, from, err)
	}
	for !day.After(last) {
		next, more, err := run.catchUpChunk(ctx, healthTypeItem, healthType, day, last)
		if err != nil || !more {
			return err
		}
		day = next
	}
	return DeleteRefused(ctx, run.database, healthType)
}

// catchUpChunk fetches healthType's chunk starting on day and saves the day after
// it as the next to fetch. It reports false when the catch-up must stop: the
// chunk failed, now or earlier in this sync, or Garmin refused healthType again.
func (run *syncRun) catchUpChunk(ctx context.Context, healthTypeItem chunkItem, healthType string, day, last time.Time) (time.Time, bool, error) {
	item := healthTypeItem.prefix + formatDay(day)
	if run.attempted[item] { // failed earlier in this sync
		return time.Time{}, false, nil
	}
	chunk := nextChunk(day, last)
	if err := run.fetchItem(ctx, healthTypeItem, item, chunk); errors.Is(err, errRetryLater) || err == nil && run.refused[healthType] {
		return time.Time{}, false, nil
	} else if err != nil {
		return time.Time{}, false, err
	}
	next := addDays(chunk.to, 1)
	return next, true, SetRefusedFrom(ctx, run.database, healthType, formatDay(next))
}

// refuse stops requesting healthType for the rest of the sync and remembers the
// first day of its history still to fetch: from, or an earlier failed chunk
// of healthType, whose failures it forgets so they don't count as skipped.
func (run *syncRun) refuse(ctx context.Context, healthType string, from time.Time) error {
	run.refused[healthType] = true
	run.worker.markUnavailable(healthType)
	first := formatDay(from)
	failed, err := DeleteFailures(ctx, run.database, healthType+":")
	if err != nil {
		return err
	}
	if day := strings.TrimPrefix(failed, healthType+":"); failed != "" && day < first {
		first = day
	}
	return RefuseFrom(ctx, run.database, healthType, first) // keeps an earlier missing day
}
