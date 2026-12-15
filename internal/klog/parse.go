package klog

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	lineRe     = regexp.MustCompile(`^(\d{6}:\d{6}) ([^\s\[:]+)(?:\[\d+\])?: (.*)$`)
	startPosRe = regexp.MustCompile(`"start_reading_position" : (\d+)`)
	closePosRe = regexp.MustCompile(`"close_position" : (\d+)`)
	closeAtRe  = regexp.MustCompile(`"close_timestamp" : (\d+)`)
	methodRe   = regexp.MustCompile(`"close_method" : "([^"]*)"`)
	turnAtRe   = regexp.MustCompile(`"action_start_time" : (\d+)`)
	keyRe      = regexp.MustCompile(`Payload key cde_key value (\S+)`)
	clockRe    = regexp.MustCompile(`Source - com\.lab126\.powerd .*Time Start - (\d+)`)
)

const (
	openMark  = "SchemaName[ereader_open_book]"
	closeMark = "SchemaName[ereader_close_book]"
	turnMark  = "SchemaName[ereader_book_page_turn]"
	sleepMark = "I lipc:evts:name=goingToScreenSaver,"
	wakeMark  = "I lipc:evts:name=outOfScreenSaver,"
)

// ParseLine reads one syslog line. It returns false for lines that say nothing about reading.
func ParseLine(line string) (Raw, bool) {
	if !mayMatter(line) { // most lines: skip them before the slower pattern match
		return Raw{}, false
	}
	m := lineRe.FindStringSubmatch(line)
	if m == nil {
		return Raw{}, false
	}
	local, err := time.ParseInLocation("060102:150405", m[1], time.UTC)
	if err != nil {
		return Raw{}, false
	}
	process, msg := m[2], m[3]
	raw := Raw{Local: local}

	switch {
	case strings.Contains(msg, openMark):
		pos, ok := number(startPosRe, msg)
		if !ok {
			return Raw{}, false
		}
		raw.Kind, raw.Pos = Open, int(pos)
	case strings.Contains(msg, closeMark):
		pos, ok := number(closePosRe, msg)
		if !ok {
			return Raw{}, false
		}
		raw.Kind, raw.Pos = Close, int(pos)
		if mm := methodRe.FindStringSubmatch(msg); mm != nil {
			raw.Method = mm[1]
		}
		raw.setEpoch(closeAtRe, msg)
	case strings.Contains(msg, turnMark):
		raw.Kind = Turn
		raw.setEpoch(turnAtRe, msg)
	case strings.Contains(msg, "Payload key cde_key value "):
		mm := keyRe.FindStringSubmatch(msg)
		if mm == nil {
			return Raw{}, false
		}
		raw.Kind, raw.Key = Key, mm[1]
	case process == "powerd" && strings.HasPrefix(msg, sleepMark):
		raw.Kind = Sleep
	case process == "powerd" && strings.HasPrefix(msg, wakeMark):
		raw.Kind = Wake
	case process == "cvm" && clockRe.MatchString(msg):
		raw.Kind = Clock
		raw.setEpoch(clockRe, msg)
	default:
		return Raw{}, false
	}
	if raw.HasEpoch {
		// Local time and UTC are never more than 14 hours apart: anything else is a cut-off
		// or broken line.
		if d := raw.Local.Sub(raw.At); d > maxOffset || d < -maxOffset {
			return Raw{}, false
		}
	}
	return raw, true
}

const maxOffset = 15 * time.Hour

// mayMatter is a quick test that a line could be one ParseLine reads: every such line has one
// of these in it.
func mayMatter(line string) bool {
	return strings.Contains(line, "SchemaName[ereader_") || strings.Contains(line, "cde_key value") ||
		strings.Contains(line, "lipc:evts:name=") || strings.Contains(line, "Time Start - ")
}

func number(re *regexp.Regexp, s string) (int64, bool) {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return n, err == nil
}

func (r *Raw) setEpoch(re *regexp.Regexp, msg string) {
	if ms, ok := number(re, msg); ok {
		r.At, r.HasEpoch = time.UnixMilli(ms).UTC(), true
	}
}

// Resolve settles every event's time in UTC and returns them in time order, without exact
// duplicates (the same line read from two copies of a log). A line without an epoch time is
// moved by the offset between local time and UTC that the nearest earlier epoch line shows
// (the first one after it when there is none before, fallback when there is none at all), so
// a change of clocks takes effect from the first reading event after it.
func Resolve(raws []Raw, fallback time.Duration) []Event {
	sorted := slices.Clone(raws)
	slices.SortStableFunc(sorted, func(a, b Raw) int { return a.Local.Compare(b.Local) })

	offsets := make([]time.Duration, len(sorted))
	first := -1
	current := fallback
	for i, r := range sorted {
		if r.HasEpoch {
			current = offsetOf(r)
			if first < 0 {
				first = i
				for j := range i {
					offsets[j] = current
				}
			}
		}
		offsets[i] = current
	}

	type id struct {
		kind   Kind
		ms     int64
		pos    int
		method string
		key    string
	}
	seen := make(map[id]bool, len(sorted))
	events := make([]Event, 0, len(sorted))
	for i, r := range sorted {
		if r.Kind == Clock {
			continue // it only gave the offset
		}
		e := r.Event
		if !r.HasEpoch {
			e.At = r.Local.Add(-offsets[i])
		}
		e.At = e.At.UTC()
		k := id{e.Kind, e.At.UnixMilli(), e.Pos, e.Method, e.Key}
		if seen[k] {
			continue
		}
		seen[k] = true
		events = append(events, e)
	}
	slices.SortStableFunc(events, func(a, b Event) int { return a.At.Compare(b.At) })
	return events
}

// offsetOf is how far the line's local stamp is ahead of UTC, to the nearest quarter hour.
func offsetOf(r Raw) time.Duration {
	return r.Local.Sub(r.At).Round(15 * time.Minute)
}

// LastOffset is the offset the latest epoch line shows, kept for passes that have none.
func LastOffset(raws []Raw) (time.Duration, bool) {
	var latest *Raw
	for i := range raws {
		if raws[i].HasEpoch && (latest == nil || raws[i].Local.After(latest.Local)) {
			latest = &raws[i]
		}
	}
	if latest == nil {
		return 0, false
	}
	return offsetOf(*latest), true
}
