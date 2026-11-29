package competition

// PvpRatingChange returns the signed change for one match. The bracket and
// ratio use both ratings immediately before the live. The CSV gives no loss
// value from 7000 upward, so keep the last documented loss of 25 points.
func PvpRatingChange(self, opponent int64, won bool) int64 {
	if !won {
		switch {
		case self < 2000:
			return 25
		case self < 3000:
			return 15
		case self < 4000:
			return 12
		case self < 5000:
			return -5
		case self < 6000:
			return -15
		default:
			return -25
		}
	}
	if self <= 0 {
		return 162
	}
	if self >= 7000 {
		return 50
	}
	if self >= 6000 {
		return 52
	}
	difficulty := [...]int64{45, 40, 35, 25, 20, 15}[self/1000]
	// Compare before multiplying the opponent's rating; even MaxInt64 is safe.
	if opponent >= (5*self+1)/2 {
		return 50 + 5*difficulty/2
	}
	return 50 + difficulty*opponent/self
}
