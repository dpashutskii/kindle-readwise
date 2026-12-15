package klog

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"time"
)

// fixture returns the line labelled name in testdata/lines.txt.
func fixture(t *testing.T, name string) string {
	t.Helper()
	f, err := os.Open("testdata/lines.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		label, line, ok := strings.Cut(sc.Text(), "\t")
		if ok && label == name {
			return line
		}
	}
	t.Fatalf("no fixture %q", name)
	return ""
}

func parse(t *testing.T, name string) Raw {
	t.Helper()
	raw, ok := ParseLine(fixture(t, name))
	if !ok {
		t.Fatalf("%s: not parsed", name)
	}
	return raw
}

func utc(s string) time.Time {
	at, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return at
}

func TestParseClose(t *testing.T) {
	raw := parse(t, "close")
	if raw.Kind != Close || raw.Pos != 392849 || raw.Method != "GoingToScreensaver" {
		t.Fatalf("got %+v", raw)
	}
	if !raw.HasEpoch || !raw.At.Equal(time.UnixMilli(1794166730182)) {
		t.Fatalf("At %v HasEpoch %v", raw.At, raw.HasEpoch)
	}
	if raw.At.Location() != time.UTC {
		t.Fatalf("At not in UTC: %v", raw.At.Location())
	}
	if !raw.Local.Equal(utc("2026-11-08 14:38:50")) {
		t.Fatalf("Local %v", raw.Local)
	}
}

func TestParseOpen(t *testing.T) {
	raw := parse(t, "open")
	if raw.Kind != Open || raw.Pos != 385000 || raw.HasEpoch {
		t.Fatalf("got %+v", raw)
	}
	if !raw.Local.Equal(utc("2026-11-08 14:23:54")) {
		t.Fatalf("Local %v", raw.Local)
	}
}

func TestParseTurn(t *testing.T) {
	raw := parse(t, "turn")
	if raw.Kind != Turn || !raw.HasEpoch || !raw.At.Equal(time.UnixMilli(1794165866117)) {
		t.Fatalf("got %+v", raw)
	}
}

func TestParseKey(t *testing.T) {
	raw := parse(t, "key")
	if raw.Kind != Key || raw.Key != "B0TESTBOOK1" || raw.HasEpoch {
		t.Fatalf("got %+v", raw)
	}
}

func TestParseSleepWake(t *testing.T) {
	if raw := parse(t, "sleep"); raw.Kind != Sleep {
		t.Fatalf("sleep: got %v", raw.Kind)
	}
	if raw := parse(t, "wake"); raw.Kind != Wake {
		t.Fatalf("wake: got %v", raw.Kind)
	}
	for _, name := range []string{"fmsleep"} { // cvm's line is a Clock: TestParseClockLine
		if raw, ok := ParseLine(fixture(t, name)); ok {
			t.Fatalf("%s: parsed as %v, want nothing", name, raw.Kind)
		}
	}
}

func TestParseOther(t *testing.T) {
	for _, name := range []string{"openfail", "timer", "other"} {
		if raw, ok := ParseLine(fixture(t, name)); ok {
			t.Fatalf("%s: parsed as %v, want nothing", name, raw.Kind)
		}
	}
	for _, line := range []string{"", "garbage", "261399:999999 powerd[1]: I lipc:evts:name=goingToScreenSaver, origin=com.lab126.powerd"} {
		if _, ok := ParseLine(line); ok {
			t.Fatalf("%q parsed", line)
		}
	}
}

func TestResolveOffset(t *testing.T) {
	open, close := parse(t, "open"), parse(t, "close")
	events := Resolve([]Raw{open, close}, 0)
	if len(events) != 2 {
		t.Fatalf("got %d events", len(events))
	}
	if events[0].Kind != Open || !events[0].At.Equal(utc("2026-11-08 19:23:54")) {
		t.Fatalf("open resolved to %v", events[0].At)
	}
	if !events[1].At.Equal(time.UnixMilli(1794166730182)) {
		t.Fatalf("close moved to %v", events[1].At)
	}
}

func TestResolveUsesFallbackWithoutEpoch(t *testing.T) {
	events := Resolve([]Raw{parse(t, "wake")}, -5*time.Hour)
	if !events[0].At.Equal(utc("2026-11-08 19:22:53")) {
		t.Fatalf("got %v", events[0].At)
	}
}

func TestResolveTakesOffsetFromNearestEarlierEpoch(t *testing.T) {
	// The clocks went back an hour between the two reading events: each line without an
	// epoch takes the offset of the epoch line just before it.
	turn := parse(t, "turn") // offset -5h
	later := parse(t, "close")
	later.At = later.At.Add(2 * time.Hour)
	later.Local = later.At // offset 0 from here on
	open := parse(t, "open")
	open.Local = later.Local.Add(time.Minute)
	events := Resolve([]Raw{turn, later, open}, 0)
	last := events[len(events)-1]
	if last.Kind != Open || !last.At.Equal(open.Local) {
		t.Fatalf("got %v at %v, want open at %v", last.Kind, last.At, open.Local)
	}
}

func TestResolveDedup(t *testing.T) {
	key := parse(t, "key")
	events := Resolve([]Raw{key, key, parse(t, "turn")}, time.Hour)
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
}

func TestResolveSorts(t *testing.T) {
	events := Resolve([]Raw{parse(t, "close"), parse(t, "turn"), parse(t, "open")}, 0)
	for i := 1; i < len(events); i++ {
		if events[i].At.Before(events[i-1].At) {
			t.Fatalf("not sorted: %v", events)
		}
	}
}

func TestLastOffset(t *testing.T) {
	if _, ok := LastOffset([]Raw{parse(t, "open"), parse(t, "key")}); ok {
		t.Fatal("offset found without an epoch line")
	}
	got, ok := LastOffset([]Raw{parse(t, "close"), parse(t, "open"), parse(t, "turn")})
	if !ok || got != -5*time.Hour {
		t.Fatalf("got %v %v, want -5h", got, ok)
	}
}

func TestParseCutOffEpoch(t *testing.T) {
	// The last line of a log cut off partway: its epoch time is a few digits, a date in 1970.
	line := fixture(t, "close")
	cut := line[:strings.Index(line, `"close_timestamp" : `)+len(`"close_timestamp" : `)+5]
	if raw, ok := ParseLine(cut); ok {
		t.Fatalf("parsed a cut-off close: %+v", raw)
	}
}

func TestParseClockLine(t *testing.T) {
	// cvm logs every sleep and wake with the epoch time: no event, but it gives the offset.
	raw := parse(t, "cvmsleep")
	if raw.Kind != Clock || !raw.HasEpoch || raw.Local.Sub(raw.At) != -5*time.Hour {
		t.Fatalf("got %+v", raw)
	}
	events := Resolve([]Raw{parse(t, "cvmsleep"), parse(t, "sleep")}, 0)
	if len(events) != 1 || events[0].Kind != Sleep || !events[0].At.Equal(raw.At) {
		t.Fatalf("events %+v: want the sleep alone, at the cvm time", events)
	}
}
