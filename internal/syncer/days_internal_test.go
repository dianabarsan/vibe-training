package syncer

import (
	"testing"
	"time"
)

func TestDayOfUsesTheLocation(t *testing.T) {
	got := dayOf(localTime(t, "2026-12-18", "01:30"), testZone())
	if formatDay(got) != "2026-12-18" {
		t.Errorf("dayOf = %s, want 2026-12-18", formatDay(got))
	}
}

func TestDayStartIsLocalMidnight(t *testing.T) {
	got := dayStart(mustDay(t, "2026-12-18"), testZone())
	want := time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("dayStart = %s, want %s", got, want)
	}
}

func TestMonthEnd(t *testing.T) {
	for _, test := range []struct{ day, want string }{
		{"2026-02-10", "2026-02-28"},
		{"2024-02-10", "2024-02-29"},
		{"2026-12-01", "2026-12-31"},
	} {
		if got := formatDay(monthEnd(mustDay(t, test.day))); got != test.want {
			t.Errorf("monthEnd(%s) = %s, want %s", test.day, got, test.want)
		}
	}
}

func TestParseDayRejectsBadInput(t *testing.T) {
	if _, err := parseDay("2026-13-01"); err == nil {
		t.Error("parseDay accepted month 13")
	}
}
