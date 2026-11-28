package league

import (
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/makino/competition"
)

func TestLeagueResultCutoff(t *testing.T) {
	day := competition.Day(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC).UnixMilli())
	at := day + 15*hour
	if settledThrough(day) != day-competition.DayMillis || settledThrough(at-1) != day-competition.DayMillis || settledThrough(at) != day || settledThrough(day+competition.DayMillis-1) != day {
		t.Fatal("daily results must become eligible at 15:00 JST")
	}
}
