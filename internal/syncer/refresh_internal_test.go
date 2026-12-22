package syncer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/activities/fittest"
	"github.com/dianabarsan/vibe-training/internal/db"
)

// storeActivity stores activity as a sync would, with no file or splits.
func storeActivity(t *testing.T, database *db.DB, activity fakeActivity) {
	t.Helper()
	fake := newFakeGarmin(t)
	fake.addActivity(activity)
	day := mustDay(t, activity.Day)
	list, err := activities.FetchActivities(t.Context(), fake, testZone(), day, day)
	if err != nil || len(list) != 1 {
		t.Fatalf("FetchActivities = %d, %v", len(list), err)
	}
	if _, err := activities.Upsert(t.Context(), database, list[0]); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
}

// storeOldRun stores a 5 km run with one split and no file on day, as runs
// synced before files were kept are, and forgets the calls it made.
func (harness *harness) storeOldRun(id int64, day string) {
	harness.t.Helper()
	activity := fakeActivity{ID: id, TypeKey: "running", Day: day, DistanceM: 5000, DurationS: 1500}
	harness.fake.addActivity(activity)
	storeActivity(harness.t, harness.database, activity)
	if err := activities.ReplaceSplits(harness.t.Context(), harness.database, id, []activities.Split{{Index: 1, DistanceM: 5000, DurationS: 1500}}); err != nil {
		harness.t.Fatalf("ReplaceSplits: %v", err)
	}
	harness.fake.resetCalls()
}

// refreshActivity asks for a refresh of run 1 and waits until the worker
// settles.
func (harness *harness) refreshActivity() error {
	harness.t.Helper()
	err := harness.worker.RefreshActivity(1)
	synctest.Wait()
	return err
}

// downloadedIDs returns the ids of the Download calls, in order.
func downloadedIDs(fake *fakeGarmin) []int64 {
	var ids []int64
	for _, made := range fake.callsOf("Download") {
		ids = append(ids, made.ID)
	}
	return ids
}

// startIdle starts the worker after a catch-up yesterday, so its first sync
// fetches today only, and forgets that sync's calls.
func (harness *harness) startIdle() {
	harness.t.Helper()
	harness.caughtUp(localTime(harness.t, "2026-12-17", "07:00"))
	harness.start()
	harness.fake.resetCalls()
}

func TestRefreshActivity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.storeOldRun(1, "2026-12-10")
		harness.startIdle()

		if err := harness.refreshActivity(); err != nil {
			t.Fatalf("RefreshActivity: %v", err)
		}

		if got, want := harness.fake.allCalls(), []call{
			{Method: "Activities", From: "2026-12-10", To: "2026-12-10"},
			{Method: "Download", ID: 1},
		}; !slices.Equal(got, want) {
			t.Errorf("calls = %+v, want %+v", got, want)
		}
		if got := storedFileCount(t, harness.database, 1); got != 1 {
			t.Errorf("stored files = %d, want 1", got)
		}
		if splits := storedSplits(t, harness.database); len(splits) != 1 || splits[0].DistanceM != oneKilometre.DistanceM {
			t.Errorf("splits = %+v, want the file's one 1 km lap", splits)
		}
		row := harness.lastRow()
		if row.trigger != triggerActivityRefresh || row.catchup || row.outcome != outcomeDone {
			t.Errorf("sync row = %+v, want a finished, non-catch-up %s row", row, triggerActivityRefresh)
		}
		if got := harness.results(row.id); len(got) != 1 || got[typeActivities] != succeeded {
			t.Errorf("results = %+v, want activities succeeded only", got)
		}
		harness.wantState(StateIdle)
	})
}

func TestRefreshOverwritesFileOfAChangedRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		edited := run5k(1)
		harness.fake.addActivity(edited)
		harness.startIdle() // today's sync downloads run 1's file
		edited.DistanceM = 5200
		harness.fake.addActivity(edited)
		newFile := fittest.Zip(t, fittest.Lap{DistanceM: 800, TimerS: 240, AvgHR: 140, AscentM: 2})
		harness.fake.setFile(newFile)

		if err := harness.refreshActivity(); err != nil {
			t.Fatalf("RefreshActivity: %v", err)
		}

		if got := downloadedIDs(harness.fake); !slices.Equal(got, []int64{1}) {
			t.Errorf("downloads after the sync = %v, want [1]", got)
		}
		if got := storedFile(t, harness.database); !bytes.Equal(got, newFile) {
			t.Error("stored file was not replaced")
		}
		if splits := storedSplits(t, harness.database); len(splits) != 1 || splits[0].DistanceM != 800 {
			t.Errorf("splits = %+v, want the new file's lap", splits)
		}
	})
}

func TestRefreshDownloadsTheSelectedRunOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.fake.addActivity(run5k(1))
		harness.fake.addActivity(run5k(2))
		harness.startIdle() // today's sync downloads both files

		if err := harness.refreshActivity(); err != nil {
			t.Fatalf("RefreshActivity: %v", err)
		}

		if got := downloadedIDs(harness.fake); !slices.Equal(got, []int64{1}) {
			t.Errorf("downloads after the sync = %v, want [1] (the selected run, though unchanged)", got)
		}
	})
}

func TestRefreshFailedDownloadKeepsFile(t *testing.T) {
	for _, test := range []struct {
		name string
		file []byte
		hook func(context.Context, call) error
	}{
		{name: "rejected", hook: func(_ context.Context, made call) error {
			if made.Method == "Download" {
				return errors.New("HTTP 500")
			}
			return nil
		}},
		{name: "unreadable", file: []byte("not a zip")},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
				edited := run5k(1)
				harness.fake.addActivity(edited)
				harness.startIdle() // today's sync stores run 1's file
				oldFile := storedFile(t, harness.database)
				oldSplits := storedSplits(t, harness.database)
				edited.DistanceM = 5200
				harness.fake.addActivity(edited)
				if test.file != nil {
					harness.fake.setFile(test.file)
				}
				harness.fake.setHook(test.hook)

				if err := harness.refreshActivity(); err != nil {
					t.Fatalf("RefreshActivity: %v", err)
				}

				if got := downloadedIDs(harness.fake); !slices.Equal(got, []int64{1}) {
					t.Errorf("downloads after the sync = %v, want [1]", got)
				}
				if got := storedFile(t, harness.database); !bytes.Equal(got, oldFile) {
					t.Error("the stored file was replaced; want it kept, like a sync")
				}
				if got := storedSplits(t, harness.database); !slices.Equal(got, oldSplits) {
					t.Errorf("splits = %+v, want the stored file's splits %+v kept with it", got, oldSplits)
				}
			})
		})
	}
}

func TestRefreshOfANonRunRemovesFileAndSplits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		run := run5k(1)
		harness.fake.addActivity(run)
		harness.startIdle() // today's sync stores run 1's file and splits
		run.TypeKey = "walking"
		harness.fake.addActivity(run)

		if err := harness.refreshActivity(); err != nil {
			t.Fatalf("RefreshActivity: %v", err)
		}

		if got := downloadedIDs(harness.fake); len(got) != 0 {
			t.Errorf("downloads after the sync = %v, want none", got)
		}
		if got := storedFileCount(t, harness.database, 1); got != 0 {
			t.Errorf("activity_files rows = %d, want none", got)
		}
		if got := storedSplits(t, harness.database); len(got) != 0 {
			t.Errorf("splits = %+v, want none", got)
		}
	})
}

func TestRefreshDeletesMissingRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.storeOldRun(1, "2026-12-10")
		if err := activities.StoreFile(t.Context(), harness.database, 1, []byte("zip"), harness.now(), nil); err != nil {
			t.Fatalf("StoreFile: %v", err)
		}
		harness.fake.removeActivity(1)
		harness.startIdle()

		if err := harness.refreshActivity(); err != nil {
			t.Fatalf("RefreshActivity: %v", err)
		}

		if _, err := activities.GetByID(t.Context(), harness.database, 1); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("GetByID = %v, want ErrNotFound", err)
		}
		if got := storedSplits(t, harness.database); len(got) != 0 {
			t.Errorf("splits = %+v, want none", got)
		}
		if got := storedFileCount(t, harness.database, 1); got != 1 {
			t.Errorf("stored files = %d, want the file kept", got)
		}
		if got := downloadedIDs(harness.fake); len(got) != 0 {
			t.Errorf("downloads = %v, want none", got)
		}
	})
}

func TestRefreshQueuesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.storeOldRun(1, "2026-12-10")
		harness.storeOldRun(2, "2026-12-11")
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Activities" && made.To == "2026-12-18" {
				<-release
			}
			return nil
		})
		harness.start() // today's sync waits on release

		for _, id := range []int64{1, 1, 2} {
			if err := harness.worker.RefreshActivity(id); err != nil {
				t.Fatalf("RefreshActivity(%d): %v", id, err)
			}
		}
		close(release)
		synctest.Wait()

		if got := downloadedIDs(harness.fake); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("downloads = %v, want [1 2]", got)
		}
		var triggers []string
		for _, row := range harness.syncRows() {
			triggers = append(triggers, row.trigger)
		}
		if want := []string{triggerServerStart, triggerActivityRefresh, triggerActivityRefresh}; !slices.Equal(triggers[1:], want) {
			t.Errorf("triggers = %v, want the caught-up row then %v", triggers, want)
		}
	})
}

func TestRefreshRefusals(t *testing.T) {
	for _, test := range []struct {
		name string
		id   int64
		// setUp brings the worker into the state; the worker isn't started.
		setUp func(harness *harness)
		want  error
	}{
		{name: "unknown id", id: 99, setUp: func(*harness) {}, want: errNotARun},
		{
			name: "strength",
			id:   3,
			setUp: func(harness *harness) {
				storeActivity(harness.t, harness.database, fakeActivity{ID: 3, TypeKey: "strength_training", Day: "2026-12-12", DurationS: 1800})
			},
			want: errNotARun,
		},
		{
			name: "not connected",
			id:   1,
			setUp: func(harness *harness) {
				harness.worker = newWorker(harness.database, nil, testZone(), slog.New(slog.NewTextHandler(io.Discard, nil)), harness.now)
			},
			want: errNotConnected,
		},
		{name: "key rejected", id: 1, setUp: func(harness *harness) { harness.worker.state = StateKeyRejected }, want: errHistoryKeyRejected},
		{name: "forbidden", id: 1, setUp: func(harness *harness) { harness.worker.state = StatePermissionsError }, want: errHistoryForbidden},
		{
			name: "throttled",
			id:   1,
			setUp: func(harness *harness) {
				harness.worker.state, harness.worker.retryAt = StateThrottled, harness.now().Add(time.Minute)
			},
			want: errHistoryThrottled,
		},
		{
			name: "throttled, retry time passed",
			id:   1,
			setUp: func(harness *harness) {
				harness.worker.state, harness.worker.retryAt = StateThrottled, harness.now().Add(-time.Minute)
			},
			want: nil,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
				harness.storeOldRun(1, "2026-12-10")
				test.setUp(harness)

				if err := harness.worker.RefreshActivity(test.id); !errors.Is(err, test.want) {
					t.Errorf("RefreshActivity = %v, want %v", err, test.want)
				}
				if queued := len(harness.worker.refreshes) > 0; queued != (test.want == nil) {
					t.Errorf("queued = %v, want %v", queued, test.want == nil)
				}
			})
		})
	}
}

func TestStopDropsWaitingRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.storeOldRun(1, "2026-12-10")
		harness.storeOldRun(2, "2026-12-11")
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.fake.setHook(func(ctx context.Context, made call) error {
			if made.Method == "Activities" && made.To == "2026-12-18" {
				<-ctx.Done() // today's sync runs until stopped
				return ctx.Err()
			}
			return nil
		})
		harness.start()
		for _, id := range []int64{1, 2} {
			if err := harness.worker.RefreshActivity(id); err != nil {
				t.Fatalf("RefreshActivity(%d): %v", id, err)
			}
		}

		harness.worker.Stop()
		synctest.Wait()

		if got := downloadedIDs(harness.fake); len(got) != 0 {
			t.Errorf("downloads = %v, want none (Stop drops the waiting refreshes)", got)
		}
		for _, row := range harness.syncRows() {
			if row.trigger == triggerActivityRefresh {
				t.Errorf("sync row %+v: want no refresh run after Stop", row)
			}
		}
	})
}

func TestRefreshWaitsForQueuedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.storeOldRun(1, "2026-12-10")
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		harness.worker.Sync(triggerAppOpen) // queued before the worker starts
		if err := harness.worker.RefreshActivity(1); err != nil {
			t.Fatalf("RefreshActivity: %v", err)
		}
		harness.fake.setHook(func(_ context.Context, made call) error {
			if made.Method == "Download" {
				return garminconnect.ErrRateLimited
			}
			return nil
		})

		harness.start()

		var triggers []string
		for _, row := range harness.syncRows()[1:] {
			triggers = append(triggers, row.trigger)
		}
		if want := []string{triggerServerStart, triggerAppOpen, triggerActivityRefresh}; !slices.Equal(triggers, want) {
			t.Errorf("triggers = %v, want %v (the queued sync before the refresh)", triggers, want)
		}
		harness.wantState(StateThrottled)
	})
}

func TestRefreshThrottleEmptiesQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newHarness(t, localTime(t, "2026-12-18", "08:00"))
		harness.storeOldRun(1, "2026-12-10")
		harness.storeOldRun(2, "2026-12-11")
		harness.caughtUp(localTime(t, "2026-12-17", "07:00"))
		release := make(chan struct{})
		harness.fake.setHook(func(_ context.Context, made call) error {
			switch {
			case made.Method == "Activities" && made.To == "2026-12-18":
				<-release
			case made.Method == "Download":
				return garminconnect.ErrRateLimited
			}
			return nil
		})
		harness.start()
		for _, id := range []int64{1, 2} {
			if err := harness.worker.RefreshActivity(id); err != nil {
				t.Fatalf("RefreshActivity(%d): %v", id, err)
			}
		}

		close(release)
		synctest.Wait()

		if got := downloadedIDs(harness.fake); !slices.Equal(got, []int64{1}) {
			t.Errorf("downloads = %v, want [1] (2 dropped)", got)
		}
		harness.wantState(StateThrottled)
		harness.worker.mutex.Lock()
		waiting := len(harness.worker.refreshes)
		harness.worker.mutex.Unlock()
		if waiting != 0 {
			t.Errorf("%d refreshes wait, want none", waiting)
		}
	})
}
