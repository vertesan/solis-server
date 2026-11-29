package competition

import (
	"math"
	"testing"
)

// Worked examples from the VENUSバトル calculation sheet, including adjacent
// ratings on either side of a rounding boundary.
func TestPvpRatingExamples(t *testing.T) {
	for _, x := range []struct{ self, opponent, after int64 }{
		{0, 25, 162}, {162, 360, 312}, {312, 507, 435}, {435, 629, 550}, {550, 746, 661},
		{550, 734, 660}, {1000, 1200, 1098}, {1001, 1201, 1098}, {1906, 2096, 1999},
		{2000, 2172, 2088}, {2000, 2171, 2087}, {3000, 3120, 3076}, {4000, 4200, 4071},
		{4000, 4199, 4070}, {4999, 4998, 5068}, {5000, 4999, 5064}, {5999, 5999, 6064},
		{6000, 5800, 6052}, {6999, 7199, 7051},
	} {
		if got := x.self + PvpRatingChange(x.self, x.opponent, true); got != x.after {
			t.Errorf("%d vs %d: got %d want %d", x.self, x.opponent, got, x.after)
		}
	}
}

func TestPvpRatingBoundaries(t *testing.T) {
	for _, test := range []struct{ point, change int64 }{
		{0, 25}, {999, 25}, {1000, 25}, {1999, 25}, {2000, 15}, {2999, 15},
		{3000, 12}, {3999, 12}, {4000, -5}, {4999, -5}, {5000, -15},
		{5999, -15}, {6000, -25}, {6999, -25}, {7000, -25},
	} {
		for _, opponent := range []int64{1, math.MaxInt64} {
			if got := PvpRatingChange(test.point, opponent, false); got != test.change {
				t.Errorf("loss at %d vs %d: got %d want %d", test.point, opponent, got, test.change)
			}
		}
	}
	for _, test := range []struct{ self, rival, delta int64 }{
		{1, math.MaxInt64, 162}, {434, 628, 115}, {549, 745, 111},
		{6999, 1, 52}, {7000, 1, 50}, {9000, math.MaxInt64, 50},
	} {
		if got := PvpRatingChange(test.self, test.rival, true); got != test.delta {
			t.Errorf("win at %d vs %d: got %d want %d", test.self, test.rival, got, test.delta)
		}
	}
}
