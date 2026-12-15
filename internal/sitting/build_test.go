package sitting

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/klog"
)

var t0 = time.Date(2026, 11, 8, 19, 23, 54, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

func open(d time.Duration, pos int) klog.Event {
	return klog.Event{Kind: klog.Open, At: at(d), Pos: pos}
}

func closeAt(d time.Duration, pos int, method string) klog.Event {
	return klog.Event{Kind: klog.Close, At: at(d), Pos: pos, Method: method}
}

func turn(d time.Duration) klog.Event { return klog.Event{Kind: klog.Turn, At: at(d)} }

func key(d time.Duration, k string) klog.Event {
	return klog.Event{Kind: klog.Key, At: at(d), Key: k}
}

// turns returns n page turns every step from start, each followed by its book key.
func turns(start, step time.Duration, n int, k string) []klog.Event {
	var out []klog.Event
	for i := range n {
		d := start + time.Duration(i)*step
		out = append(out, turn(d), key(d, k))
	}
	return out
}

func events(parts ...any) []klog.Event {
	var out []klog.Event
	for _, p := range parts {
		switch v := p.(type) {
		case klog.Event:
			out = append(out, v)
		case []klog.Event:
			out = append(out, v...)
		}
	}
	slices.SortStableFunc(out, func(a, b klog.Event) int { return a.At.Compare(b.At) })
	return out
}

func TestOneSitting(t *testing.T) {
	end := 14*time.Minute + 56*time.Second
	evs := events(
		open(0, 385000),
		turns(30*time.Second, 27*time.Second, 33, "B0TESTBOOK1"),
		closeAt(end, 392849, "GoingToScreensaver"),
	)
	done, carry, skipped := Build(evs, Default)
	if len(done) != 1 || len(carry) != 0 || len(skipped) != 0 {
		t.Fatalf("done %v carry %v skipped %v", done, carry, skipped)
	}
	s := done[0]
	want := Sitting{Key: "B0TESTBOOK1", Start: at(0), End: at(end), PosStart: 385000, PosEnd: 392849, Turns: 33}
	if s != want {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}
	if s.Reading() != end {
		t.Fatalf("Reading %v", s.Reading())
	}
}

func TestSecondOpenRestarts(t *testing.T) {
	evs := events(
		open(0, 100),
		open(time.Hour, 200),
		turns(time.Hour+30*time.Second, 30*time.Second, 10, "B0TESTBOOK1"),
		closeAt(time.Hour+10*time.Minute, 300, "GoingToScreensaver"),
	)
	done, _, _ := Build(evs, Default)
	if len(done) != 1 || !done[0].Start.Equal(at(time.Hour)) || done[0].PosStart != 200 {
		t.Fatalf("got %+v", done)
	}
}

func TestNoTurnSkipped(t *testing.T) {
	evs := events(open(0, 100), key(time.Second, "B0TESTBOOK1"), closeAt(11*time.Minute, 100, "GoingToScreensaver"))
	done, carry, skipped := Build(evs, Default)
	if len(done)+len(carry)+len(skipped) != 0 {
		t.Fatalf("done %v carry %v skipped %v", done, carry, skipped)
	}
}

func TestUnderAMinuteSkipped(t *testing.T) {
	evs := events(open(0, 100), turns(10*time.Second, time.Second, 1, "B0TESTBOOK1"), closeAt(40*time.Second, 120, "Navigation"))
	done, _, skipped := Build(evs, Default)
	if len(done)+len(skipped) != 0 {
		t.Fatalf("done %v skipped %v", done, skipped)
	}
}

func TestIdlePaused(t *testing.T) {
	evs := events(
		open(0, 100),
		turns(30*time.Second, 30*time.Second, 6, "B0TESTBOOK1"), // last turn at 3m
		closeAt(13*time.Minute, 200, "GoingToScreensaver"),      // 10 minutes after it
	)
	done, _, _ := Build(evs, Default)
	if len(done) != 1 || done[0].Paused != 5*time.Minute || done[0].Reading() != 8*time.Minute {
		t.Fatalf("got %+v", done)
	}
}

func TestUSBClose(t *testing.T) {
	evs := events(
		open(0, 100),
		turns(30*time.Second, 30*time.Second, 6, "B0TESTBOOK1"),
		closeAt(4*time.Minute, 150, "USBConnected"),
		open(5*time.Minute, 150), // the reader reopens after USB; nothing more happens
	)
	done, _, _ := Build(evs, Default)
	if len(done) != 1 || !done[0].End.Equal(at(4*time.Minute)) || done[0].PosEnd != 150 {
		t.Fatalf("got %+v", done)
	}
}

func TestTwoKeysSetAside(t *testing.T) {
	evs := events(
		open(0, 100),
		turns(30*time.Second, 30*time.Second, 3, "B0TESTBOOK1"),
		turns(2*time.Minute, 30*time.Second, 3, "B0TESTBOOK2"),
		closeAt(4*time.Minute, 150, "GoingToScreensaver"),
	)
	done, _, skipped := Build(evs, Default)
	if len(done) != 0 || len(skipped) != 1 || skipped[0].Reason != "two book ids" || !skipped[0].At.Equal(at(0)) {
		t.Fatalf("done %v skipped %v", done, skipped)
	}

	var noKey []klog.Event
	for _, e := range evs {
		if e.Kind != klog.Key {
			noKey = append(noKey, e)
		}
	}
	done, _, skipped = Build(noKey, Default)
	if len(done) != 0 || len(skipped) != 1 || skipped[0].Reason != "no book id" {
		t.Fatalf("done %v skipped %v", done, skipped)
	}
}

func TestKeysOfLibraryItemsIgnored(t *testing.T) {
	evs := events(
		open(0, 100),
		key(-10*time.Second, "*0123456789abcdef"),
		turns(30*time.Second, 30*time.Second, 4, "B0TESTBOOK1"),
		closeAt(3*time.Minute, 150, "GoingToScreensaver"),
	)
	done, _, skipped := Build(evs, Default)
	if len(done) != 1 || done[0].Key != "B0TESTBOOK1" || len(skipped) != 0 {
		t.Fatalf("done %v skipped %v", done, skipped)
	}
}

func TestKeyOfThePreviousBookNotTaken(t *testing.T) {
	// One book closes and another opens within the look-back: the first book's last key, logged
	// just after its close, belongs to that book only.
	evs := events(
		open(0, 100),
		turns(30*time.Second, 30*time.Second, 4, "B0TESTBOOK1"),
		closeAt(3*time.Minute, 150, "Navigation"),
		key(3*time.Minute+2*time.Second, "B0TESTBOOK1"),
		open(3*time.Minute+30*time.Second, 900),
		turns(4*time.Minute, 30*time.Second, 4, "B0TESTBOOK2"),
		closeAt(7*time.Minute, 950, "GoingToScreensaver"),
	)
	done, _, skipped := Build(evs, Default)
	if len(done) != 2 || done[1].Key != "B0TESTBOOK2" || len(skipped) != 0 {
		t.Fatalf("done %v skipped %v", done, skipped)
	}
}

func TestCarryOpenSitting(t *testing.T) {
	evs := events(
		open(0, 100),
		turns(30*time.Second, 30*time.Second, 4, "B0TESTBOOK1"),
		closeAt(3*time.Minute, 150, "GoingToScreensaver"),
		key(3*time.Minute+2*time.Second, "B0TESTBOOK1"),
		klog.Event{Kind: klog.Wake, At: at(time.Hour)},
		key(time.Hour+5*time.Second, "B0TESTBOOK1"),
		open(time.Hour+10*time.Second, 150),
		turns(time.Hour+40*time.Second, 30*time.Second, 3, "B0TESTBOOK1"),
	)
	done, carry, _ := Build(evs, Default)
	if len(done) != 1 {
		t.Fatalf("done %v", done)
	}
	want := events(
		klog.Event{Kind: klog.Wake, At: at(time.Hour)},
		key(time.Hour+5*time.Second, "B0TESTBOOK1"),
		open(time.Hour+10*time.Second, 150),
		turns(time.Hour+40*time.Second, 30*time.Second, 3, "B0TESTBOOK1"),
	)
	if !slices.Equal(carry, want) {
		t.Fatalf("carry\n%v\nwant\n%v", carry, want)
	}

	// Carried and finished later, it's built once.
	more := events(carry, turns(time.Hour+3*time.Minute, 30*time.Second, 2, "B0TESTBOOK1"), closeAt(time.Hour+5*time.Minute, 180, "GoingToScreensaver"))
	done, carry, _ = Build(more, Default)
	if len(done) != 1 || done[0].Turns != 5 || !done[0].Start.Equal(at(time.Hour+10*time.Second)) || len(carry) != 0 {
		t.Fatalf("done %v carry %v", done, carry)
	}
}

func TestCloseWithoutOpen(t *testing.T) {
	done, carry, skipped := Build(events(turn(0), closeAt(time.Minute, 100, "GoingToScreensaver")), Default)
	if len(done)+len(carry)+len(skipped) != 0 {
		t.Fatalf("done %v carry %v skipped %v", done, carry, skipped)
	}
}

func TestSittingJSONRoundTrip(t *testing.T) {
	s := Sitting{Key: "B0TESTBOOK1", Start: at(0), End: at(time.Minute), PosStart: 1, PosEnd: 2, Turns: 3, Paused: time.Second}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Sitting
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back != s {
		t.Fatalf("got %+v from %s", back, b)
	}
}

func TestNextBookOpenedQuickly(t *testing.T) {
	// Book 1 closed, book 2 opened 2 s later: book 2's id doesn't belong to book 1's sitting.
	end := 10 * time.Minute
	events := []klog.Event{open(0, 1000), turn(time.Minute), key(time.Minute, "B0TESTBOOK1"), turn(9 * time.Minute)}
	events = append(events, closeAt(end, 2000, "Navigation"), open(end+2*time.Second, 5000),
		key(end+3*time.Second, "B0TESTBOOK2"), turn(end+time.Minute), key(end+time.Minute, "B0TESTBOOK2"),
		turn(end+4*time.Minute), closeAt(end+5*time.Minute, 5500, "GoingToScreensaver"))
	done, _, skipped := Build(events, Default)
	if len(skipped) != 0 || len(done) != 2 || done[0].Key != "B0TESTBOOK1" || done[1].Key != "B0TESTBOOK2" {
		t.Fatalf("done %+v skipped %+v", done, skipped)
	}
}

func TestNextBookPickedSoonAfterClose(t *testing.T) {
	// From a real evening: book 1 closed, book 2's id logged 5 s later when it was picked, its
	// open logged 14 s after the close. Book 1's ids during its reading settle it.
	end := 13*time.Minute + 182*time.Millisecond
	events := []klog.Event{open(0, 1000), turn(2 * time.Minute), key(2*time.Minute, "B0TESTBOOK1"),
		turn(13 * time.Minute), key(13*time.Minute, "B0TESTBOOK1"),
		closeAt(end, 2000, "Navigation"), key(13*time.Minute+2*time.Second, "B0TESTBOOK1"),
		key(13*time.Minute+5*time.Second, "B0TESTBOOK2"), open(13*time.Minute+14*time.Second, 5000),
		turn(15 * time.Minute), key(15*time.Minute, "B0TESTBOOK2"), turn(18 * time.Minute),
		key(18*time.Minute, "B0TESTBOOK2"), closeAt(20*time.Minute, 5500, "GoingToScreensaver")}
	done, _, skipped := Build(events, Default)
	if len(skipped) != 0 || len(done) != 2 || done[0].Key != "B0TESTBOOK1" || done[1].Key != "B0TESTBOOK2" {
		t.Fatalf("done %+v skipped %+v", done, skipped)
	}
}
