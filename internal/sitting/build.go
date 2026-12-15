// Package sitting turns reading events into sittings: one book, from opening it to closing it.
package sitting

import (
	"strings"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/klog"
)

// Sitting is one stretch of reading one book, from the reader opening it to closing it. Each
// sleep closes the book, so it also ends the sitting.
type Sitting struct {
	Key      string        `json:"key"` // the Kindle's id for the book (an ASIN for Amazon books)
	Start    time.Time     `json:"start"`
	End      time.Time     `json:"end"`
	PosStart int           `json:"pos_start"`
	PosEnd   int           `json:"pos_end"`
	Turns    int           `json:"turns"`
	Paused   time.Duration `json:"paused"` // idle time not counted as reading
}

// Reading is the time spent reading: the whole sitting less the idle time.
func (s Sitting) Reading() time.Duration { return s.End.Sub(s.Start) - s.Paused }

// Skip is a sitting that was read but can't be sent, with the reason.
type Skip struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

// Rules are the thresholds that decide what counts as reading.
type Rules struct {
	MinReading  time.Duration // shorter sittings are dropped
	IdleLimit   time.Duration // a longer gap without a page turn counts only this much
	KeyLookback time.Duration // how long before the open a book id still belongs to the sitting
}

// Default is what the design settled on.
var Default = Rules{MinReading: time.Minute, IdleLimit: 5 * time.Minute, KeyLookback: 90 * time.Second}

// keyTail is how long after a close the reader may still log the closed book's id.
const keyTail = 5 * time.Second

// Build reads events in time order. It returns the finished sittings, the events of a sitting
// still open at the end (to pass back in with the next events), and the sittings that were read
// but can't be sent. Opens with no page turn, or under MinReading of reading, are dropped
// without a note: they are the Kindle woken and put back.
func Build(events []klog.Event, r Rules) (done []Sitting, carry []klog.Event, skipped []Skip) {
	openIdx := -1
	var turns []time.Time
	var lastClose time.Time // zero until a close is seen

	keyFloor := func(openAt time.Time) time.Time {
		floor := openAt.Add(-r.KeyLookback)
		if !lastClose.IsZero() && lastClose.Add(keyTail).After(floor) {
			floor = lastClose.Add(keyTail)
		}
		if floor.After(openAt) { // a book opened right after the last one closed
			floor = openAt
		}
		return floor
	}
	// keyEnd is where a closed book's ids stop: keyTail after the close, or the next open.
	keyEnd := func(i int) time.Time {
		end := events[i].At.Add(keyTail)
		for _, e := range events[i+1:] {
			if !e.At.Before(end) {
				break
			}
			if e.Kind == klog.Open {
				return e.At.Add(-time.Nanosecond)
			}
		}
		return end
	}

	for i, e := range events {
		switch e.Kind {
		case klog.Open:
			openIdx, turns = i, nil
		case klog.Turn:
			if openIdx >= 0 {
				turns = append(turns, e.At)
			}
		case klog.Close:
			if openIdx >= 0 {
				o := events[openIdx]
				s := Sitting{Start: o.At, End: e.At, PosStart: o.Pos, PosEnd: e.Pos, Turns: len(turns)}
				s.Paused = paused(o.At, turns, e.At, r.IdleLimit)
				if s.Turns > 0 && s.Reading() >= r.MinReading {
					// The ids logged while it was read settle it; the few seconds after the close
					// only count when there are none (the next book's id can show up there).
					keys := keysBetween(events, keyFloor(o.At), e.At)
					if len(keys) == 0 {
						keys = keysBetween(events, keyFloor(o.At), keyEnd(i))
					}
					switch len(keys) {
					case 1:
						s.Key = keys[0]
						done = append(done, s)
					case 0:
						skipped = append(skipped, Skip{At: s.Start, Reason: "no book id"})
					default:
						skipped = append(skipped, Skip{At: s.Start, Reason: "two book ids"})
					}
				}
			}
			openIdx, turns, lastClose = -1, nil, e.At
		}
	}

	if openIdx >= 0 {
		floor := keyFloor(events[openIdx].At)
		for _, e := range events {
			if !e.At.Before(floor) {
				carry = append(carry, e)
			}
		}
	}
	return done, carry, skipped
}

// paused adds up, for each gap between the open, the page turns and the close, the part longer
// than limit.
func paused(start time.Time, turns []time.Time, end time.Time, limit time.Duration) time.Duration {
	var total time.Duration
	prev := start
	for _, t := range append(turns[:len(turns):len(turns)], end) {
		if gap := t.Sub(prev); gap > limit {
			total += gap - limit
		}
		prev = t
	}
	return total
}

// keysBetween lists the distinct book ids logged from..to, leaving out library items (their
// ids start with "*": the scriptlets in the Kindle's library).
func keysBetween(events []klog.Event, from, to time.Time) []string {
	var keys []string
	for _, e := range events {
		if e.Kind != klog.Key || e.At.Before(from) || e.At.After(to) || strings.HasPrefix(e.Key, "*") {
			continue
		}
		known := false
		for _, k := range keys {
			known = known || k == e.Key
		}
		if !known {
			keys = append(keys, e.Key)
		}
	}
	return keys
}
