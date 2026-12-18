package syncer

import (
	"slices"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/health"
)

// histories returns the same history for every item type, with overrides.
func histories(every typeHistory, overrides map[string]typeHistory) map[string]typeHistory {
	out := map[string]typeHistory{}
	for _, itemType := range itemTypes {
		out[itemType] = every
	}
	for itemType, history := range overrides {
		out[itemType] = history
	}
	return out
}

func TestPlanJobs(t *testing.T) {
	today := mustDay(t, "2026-12-18")
	yesterday := mustDay(t, "2026-12-17")
	caughtUpYesterday := typeHistory{lastCatchup: localTime(t, "2026-12-17", "07:00")}
	caughtUpToday := typeHistory{lastCatchup: localTime(t, "2026-12-18", "06:00")}
	// 00:30 local on Dec 18 is 22:30 UTC on Dec 17: still today.
	caughtUpJustAfterMidnight := typeHistory{lastCatchup: time.Date(2026, 12, 17, 22, 30, 0, 0, time.UTC)}
	todayOnly := func(itemType string) job { return job{itemType: itemType, from: today, to: today} }

	for _, test := range []struct {
		name      string
		histories map[string]typeHistory
		hrvToday  bool
		want      []job
	}{
		{
			name:      "fresh install",
			histories: histories(typeHistory{}, nil),
		},
		{
			name:      "first sync of the day",
			histories: histories(caughtUpYesterday, nil),
			want: []job{
				{itemType: health.TypeSleep, from: yesterday, to: today, catchup: true},
				{itemType: health.TypeDaily, from: yesterday, to: today, catchup: true},
				{itemType: health.TypeHRV, from: yesterday, to: today, catchup: true},
				{itemType: health.TypeVO2Max, from: yesterday, to: today, catchup: true},
				{itemType: typeActivities, from: yesterday, to: today, catchup: true},
			},
		},
		{
			name:      "later sync, today's HRV missing",
			histories: histories(caughtUpToday, nil),
			want: []job{
				todayOnly(health.TypeSleep),
				todayOnly(health.TypeDaily),
				todayOnly(health.TypeHRV),
				todayOnly(typeActivities),
			},
		},
		{
			name:      "later sync, today's HRV stored",
			histories: histories(caughtUpToday, nil),
			hrvToday:  true,
			want: []job{
				todayOnly(health.TypeSleep),
				todayOnly(health.TypeDaily),
				todayOnly(typeActivities),
			},
		},
		{
			name:      "catch-up just after local midnight counts as today",
			histories: histories(caughtUpJustAfterMidnight, nil),
			hrvToday:  true,
			want: []job{
				todayOnly(health.TypeSleep),
				todayOnly(health.TypeDaily),
				todayOnly(typeActivities),
			},
		},
		{
			name: "sleep failed three times today",
			histories: histories(caughtUpToday, map[string]typeHistory{
				health.TypeSleep: {lastCatchup: caughtUpYesterday.lastCatchup, permanentFailsToday: 3},
			}),
			hrvToday: true,
			want: []job{
				todayOnly(health.TypeDaily),
				todayOnly(typeActivities),
			},
		},
		{
			name: "sleep failed twice today",
			histories: histories(caughtUpToday, map[string]typeHistory{
				health.TypeSleep: {lastCatchup: caughtUpYesterday.lastCatchup, permanentFailsToday: 2},
			}),
			hrvToday: true,
			want: []job{
				{itemType: health.TypeSleep, from: yesterday, to: today, catchup: true},
				todayOnly(health.TypeDaily),
				todayOnly(typeActivities),
			},
		},
		{
			name:      "no sync for four days",
			histories: histories(typeHistory{lastCatchup: localTime(t, "2026-12-14", "21:00")}, nil),
			want: []job{
				{itemType: health.TypeSleep, from: mustDay(t, "2026-12-14"), to: today, catchup: true},
				{itemType: health.TypeDaily, from: mustDay(t, "2026-12-14"), to: today, catchup: true},
				{itemType: health.TypeHRV, from: mustDay(t, "2026-12-14"), to: today, catchup: true},
				{itemType: health.TypeVO2Max, from: mustDay(t, "2026-12-14"), to: today, catchup: true},
				{itemType: typeActivities, from: mustDay(t, "2026-12-14"), to: today, catchup: true},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := planJobs(today, testZone(), test.histories, test.hrvToday)
			if !slices.Equal(got, test.want) {
				t.Errorf("planJobs =\n%+v\nwant\n%+v", got, test.want)
			}
		})
	}
}
