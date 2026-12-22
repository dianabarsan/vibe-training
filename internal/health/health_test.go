package health_test

import (
	"errors"
	"fmt"
	"testing"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/health"
)

func TestFetchDaysSkipsEntriesWithoutDate(t *testing.T) {
	body := `[{"cycling":{"calendarDate":"2026-12-01","vo2MaxValue":48}},{}]`
	list, err := viaLibrary(body).VO2Max(t.Context(), base, base)
	if err != nil {
		t.Fatal(err)
	}

	days, err := health.FetchDays(t.Context(), stubGarmin{vo2Max: list}, health.TypeVO2Max, base, base)
	if err != nil {
		t.Fatalf("FetchDays: %v", err)
	}
	if len(days) != 1 || days[0].Day != "2026-12-01" {
		t.Errorf("days = %+v, want only 2026-12-01", days)
	}
}

func TestFetchDaysReturnsGarminError(t *testing.T) {
	fake := stubGarmin{err: fmt.Errorf("garmin: sleep: %w", garminconnect.ErrForbidden)}

	days, err := health.FetchDays(t.Context(), fake, health.TypeSleep, base, base)

	if !errors.Is(err, garminconnect.ErrForbidden) || days != nil {
		t.Errorf("FetchDays = %v, %v; want nil and Garmin's ErrForbidden", days, err)
	}
}

func TestFetchDaysEachType(t *testing.T) {
	dailies, err := viaLibrary(`{"data":[{"calendarDate":"2026-12-01"}]}`).DailySummaries(t.Context(), base, base)
	if err != nil {
		t.Fatal(err)
	}
	sleep, err := viaLibrary(`[{"calendarDate":"2026-12-02"}]`).SleepRange(t.Context(), base, base)
	if err != nil {
		t.Fatal(err)
	}
	hrv, err := viaLibrary(`{"hrvSummaries":[{"calendarDate":"2026-12-03"}]}`).HRVRange(t.Context(), base, base)
	if err != nil {
		t.Fatal(err)
	}
	vo2Max, err := viaLibrary(`[{"generic":{"calendarDate":"2026-12-04","vo2MaxValue":50}}]`).VO2Max(t.Context(), base, base)
	if err != nil {
		t.Fatal(err)
	}
	garmin := stubGarmin{dailies: dailies, sleep: sleep, hrv: hrv, vo2Max: vo2Max}
	want := map[string]string{
		health.TypeDaily:  "2026-12-01",
		health.TypeSleep:  "2026-12-02",
		health.TypeHRV:    "2026-12-03",
		health.TypeVO2Max: "2026-12-04",
	}

	for _, healthType := range health.Types {
		days, err := health.FetchDays(t.Context(), garmin, healthType, base, base)
		if err != nil || len(days) != 1 || days[0].Day != want[healthType] || len(days[0].Raw) == 0 {
			t.Errorf("FetchDays(%s) = %+v, %v; want one day %s with its JSON", healthType, days, err, want[healthType])
		}
	}
}
