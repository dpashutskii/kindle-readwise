// Package progress turns the reader's positions into a fraction of the book.
//
// The Kindle logs positions, not percentages, and its catalog stores one percentage: the one for
// the position the book was last closed at. That pair gives the book's length.
package progress

import "math"

// Length is the book's length in positions, from a position and the percentage (0-100) shown
// at it. It's false when the pair can't give one.
func Length(pos int, percent float64) (float64, bool) {
	if pos <= 0 || percent <= 0 {
		return 0, false
	}
	return float64(pos) / (percent / 100), true
}

// Fraction is how far pos is into a book of the given length, from 0 to 1, to four decimals.
func Fraction(pos int, length float64) float64 {
	if length <= 0 {
		return 0
	}
	f := math.Max(0, math.Min(1, float64(pos)/length))
	return math.Round(f*10000) / 10000
}
