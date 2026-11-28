package competition

import (
	"testing"
	"time"
)

func TestCompetitionSeasonBoundaries(t *testing.T) {
	prev := League(leagueEpoch - 1)
	current := League(leagueEpoch)
	if prev.Id != current.PreId || League(current.EndTime+1000).Id != current.NextId {
		t.Fatal("league weekly rollover inconsistent")
	}
	for _, start := range []int64{leagueEpoch, leagueEpoch + 6*DayMillis} {
		noon := start + (12 * time.Hour).Milliseconds()
		if Day(noon-1) != start || CheckinDate(noon-1) != start || CheckinDate(noon) != start+DayMillis || CheckinDate(start+DayMillis-1) != start+DayMillis {
			t.Fatal("incorrect noon JST enrollment cutoff")
		}
	}
}
