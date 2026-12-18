package syncer

import (
	"time"

	"github.com/dianabarsan/vibe-training/internal/health"
)

// typeActivities is the item type of activities and their splits.
const typeActivities = "activities"

// itemTypes are the data types the sync fetches, in the order it fetches
// them: the health types first (they are faster), activities last.
var itemTypes = []string{health.TypeSleep, health.TypeDaily, health.TypeHRV, health.TypeVO2Max, typeActivities}

// maxPermanentFails is how many catch-ups of a type may fail for good in a
// day before the type is left alone until the next day.
const maxPermanentFails = 3

// job is one item type's work in a sync.
type job struct {
	itemType string
	from, to time.Time // days, as dayOf returns them; both included
	catchup  bool
}

// planJobs decides a sync's work, in itemTypes order. today is the local day
// the sync started on; hrvToday reports whether today's HRV is stored.
//
// A type with no successful catch-up yet gets nothing: the user fills the
// past with a fetch history first. A type not caught up today gets a
// catch-up from its last successful one, unless it already failed for good
// maxPermanentFails times today. A type caught up today gets today again,
// except VO2 max, and HRV once today's value is stored.
func planJobs(today time.Time, location *time.Location, histories map[string]typeHistory, hrvToday bool) []job {
	var jobs []job
	for _, itemType := range itemTypes {
		history := histories[itemType]
		if history.lastCatchup.IsZero() {
			continue
		}
		if from := dayOf(history.lastCatchup, location); from.Before(today) {
			if history.permanentFailsToday < maxPermanentFails {
				jobs = append(jobs, job{itemType: itemType, from: from, to: today, catchup: true})
			}
			continue
		}
		if itemType == health.TypeVO2Max || itemType == health.TypeHRV && hrvToday {
			continue
		}
		jobs = append(jobs, job{itemType: itemType, from: today, to: today})
	}
	return jobs
}
