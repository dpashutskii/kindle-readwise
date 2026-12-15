package device

import (
	"slices"
	"testing"
)

func TestASCII(t *testing.T) {
	if got := ASCII("Test Book  38.5% → 39.3%  2026-11-08 14:23–14:38"); got != "Test Book  38.5% -> 39.3%  2026-11-08 14:23-14:38" {
		t.Fatalf("got %q", got)
	}
	if got := ASCII("Дом"); got != "???" {
		t.Fatalf("got %q", got)
	}
}

func TestWrap(t *testing.T) {
	got := Wrap("one two three four", 9)
	if want := []string{"one two", "three", "four"}; !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := Wrap("abcdefghij", 4); !slices.Equal(got, []string{"abcd", "efgh", "ij"}) {
		t.Fatalf("got %q", got)
	}
}

func TestEventName(t *testing.T) {
	names := []string{"goingToScreenSaver", "outOfScreenSaver"}
	for line, want := range map[string]string{
		"goingToScreenSaver 2":                                  "goingToScreenSaver",
		"com.lab126.powerd goingToScreenSaver 2":                "goingToScreenSaver",
		"[1797289489.000] com.lab126.powerd outOfScreenSaver 1": "outOfScreenSaver",
		"somethingElse 1":                                       "",
	} {
		if got := EventName(line, names); got != want {
			t.Fatalf("%q: got %q, want %q", line, got, want)
		}
	}
}
