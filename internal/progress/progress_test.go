package progress

import (
	"math"
	"testing"
)

func TestLength(t *testing.T) {
	got, ok := Length(392849, 39.2849)
	if !ok || math.Abs(got-1000000) > 1 {
		t.Fatalf("got %v %v", got, ok)
	}
	for _, c := range []struct {
		pos     int
		percent float64
	}{{1, 0}, {1, -1}, {0, 50}} {
		if _, ok := Length(c.pos, c.percent); ok {
			t.Fatalf("Length(%d, %v) ok", c.pos, c.percent)
		}
	}
}

func TestFraction(t *testing.T) {
	if got := Fraction(385000, 1000000); got != 0.385 {
		t.Fatalf("got %v", got)
	}
	if got := Fraction(392849, 1000000); got != 0.3928 {
		t.Fatalf("got %v", got)
	}
	if got := Fraction(-5, 1000); got != 0 {
		t.Fatalf("below zero: %v", got)
	}
	if got := Fraction(2000, 1000); got != 1 {
		t.Fatalf("past the end: %v", got)
	}
}
