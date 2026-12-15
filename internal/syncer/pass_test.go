package syncer

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/readwise"
	"github.com/dpashutskii/kindle-readwise/internal/state"
)

func TestPassSendsOneSitting(t *testing.T) {
	e := newEnv(t)
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	if res.NewSittings != 1 || res.Sent != 1 || res.Waiting != 0 {
		t.Fatalf("result %+v", res)
	}
	want := readwise.NewSession{BookID: 1234, StartedAt: "2026-11-08T19:23:54Z", EndedAt: "2026-11-08T19:38:50Z",
		Format: "ebook", PercentAtStart: 0.385, PercentAtEnd: 0.3928, PausedSeconds: 0,
		Device: readwise.Device{Type: "E-Reader", Vendor: "Amazon", Model: "Kindle Paperwhite"}, PublishToFeed: false}
	if len(e.rw.sent) != 1 || e.rw.sent[0] != want {
		t.Fatalf("sent %+v", e.rw.sent)
	}
	st := e.state()
	if len(st.Sent) != 1 || st.Sent[0].SessionID != 1 || len(st.Queue) != 0 || st.Books["B0TESTBOOK1"] != 1234 {
		t.Fatalf("state sent %+v queue %+v books %v", st.Sent, st.Queue, st.Books)
	}
}

func TestPassTwiceSendsOnce(t *testing.T) {
	e := newEnv(t)
	e.log(sitting1("B0TESTBOOK1")...)
	e.pass(true)
	if res := e.pass(true); res.NewSittings != 0 || res.Sent != 0 || len(e.rw.sent) != 1 {
		t.Fatalf("second pass %+v, sent %d", res, len(e.rw.sent))
	}
}

func TestFeedOnlyRecent(t *testing.T) {
	for _, c := range []struct {
		after time.Duration
		feed  bool
	}{{2 * time.Hour, true}, {30 * time.Hour, false}} {
		e := newEnv(t)
		e.deps.Config.Feed = true
		e.deps.Now = func() time.Time { return close1.Add(c.after) }
		e.log(sitting1("B0TESTBOOK1")...)
		e.pass(true)
		if len(e.rw.sent) != 1 || e.rw.sent[0].PublishToFeed != c.feed {
			t.Fatalf("%v after: sent %+v", c.after, e.rw.sent)
		}
	}
}

func TestCarryAcrossRotation(t *testing.T) {
	e := newEnv(t)
	open := reading(base, 385000, 20, 27*time.Second, "B0TESTBOOK1")
	e.log(open...)
	e.deps.Now = func() time.Time { return base.Add(10 * time.Minute) }
	if res := e.pass(true); res.Sent != 0 || len(e.state().Carry) == 0 {
		t.Fatalf("pass 1: %+v carry %d", res, len(e.state().Carry))
	}

	// The log rotates: what pass 1 read moves into a gzipped copy, the close lands in a new live log.
	gz, _ := os.Create(filepath.Join(e.dir, "log", "messages_00000001_20261108193400.gz"))
	zw := gzip.NewWriter(gz)
	zw.Write([]byte(strings.Join(open, "\n") + "\n"))
	zw.Close()
	gz.Close()
	os.Remove(e.deps.Logs.Live)
	e.log(turnLine(base.Add(13*time.Minute)), keyLine(base.Add(13*time.Minute), "B0TESTBOOK1"), closeLine(close1, 392849))
	e.deps.Now = func() time.Time { return close1.Add(time.Minute) }

	if res := e.pass(true); res.Sent != 1 || len(e.rw.sent) != 1 {
		t.Fatalf("pass 2: %+v sent %+v", res, e.rw.sent)
	}
	if e.rw.sent[0].StartedAt != "2026-11-08T19:23:54Z" || len(e.state().Carry) != 0 {
		t.Fatalf("sent %+v", e.rw.sent[0])
	}
}

func TestLostAnswer(t *testing.T) {
	e := newEnv(t)
	e.rw.sessions = []readwise.Session{{ID: 99, BookID: 1234, Start: base, End: close1.Truncate(time.Second)}}
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	if res.Sent != 0 || res.Already != 1 || len(e.rw.sent) != 0 {
		t.Fatalf("result %+v sent %+v", res, e.rw.sent)
	}
	st := e.state()
	if len(st.Sent) != 1 || !st.Sent[0].Already || len(st.Queue) != 0 {
		t.Fatalf("state %+v", st.Sent)
	}
}

func TestContinuationIsNotADuplicate(t *testing.T) {
	e := newEnv(t)
	// A session that ended exactly when this sitting starts doesn't overlap it.
	e.rw.sessions = []readwise.Session{{ID: 99, BookID: 1234, Start: base.Add(-10 * time.Minute), End: base}}
	e.log(sitting1("B0TESTBOOK1")...)
	if res := e.pass(true); res.Sent != 1 {
		t.Fatalf("result %+v", res)
	}
}

func TestOfflineQueues(t *testing.T) {
	e := newEnv(t)
	e.deps.Online = func() bool { return false }
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	if res.Waiting != 1 || res.Sent != 0 || e.state().Queue[0].Note != "waiting for Wi-Fi" {
		t.Fatalf("result %+v queue %+v", res, e.state().Queue)
	}
	e.deps.Online = func() bool { return true }
	if res := e.pass(true); res.Sent != 1 || res.Waiting != 0 {
		t.Fatalf("online: %+v", res)
	}
}

func TestAmbiguousWaits(t *testing.T) {
	e := newEnv(t)
	e.rw.lib = append(e.rw.lib, readwise.Book{ID: 1235, Title: "Test Book (Another Edition)", Author: "Jane Austen", Status: "unsorted"})
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	note := e.state().Queue[0].Note
	if res.Waiting != 1 || !strings.Contains(note, "1234") || !strings.Contains(note, "1235") || !strings.Contains(note, "link") {
		t.Fatalf("result %+v note %q", res, note)
	}
	e.deps.Config.Links["B0TESTBOOK1"] = 1235
	if res := e.pass(true); res.Sent != 1 || e.rw.sent[0].BookID != 1235 {
		t.Fatalf("linked: %+v %+v", res, e.rw.sent)
	}
}

func TestNotInLibraryAdds(t *testing.T) {
	e := newEnv(t)
	e.rw.lib = nil
	e.rw.addID = 77
	e.log(sitting1("B0TESTBOOK1")...)
	if res := e.pass(true); res.Sent != 1 {
		t.Fatalf("result %+v", res)
	}
	if len(e.rw.addedBooks) != 1 || e.rw.addedBooks[0] != "B0TESTBOOK1|Test Book|Austen, Jane" {
		t.Fatalf("added %v", e.rw.addedBooks)
	}
	if e.rw.statuses[77] != "currently_reading" || e.rw.sent[0].BookID != 77 {
		t.Fatalf("statuses %v sent %+v", e.rw.statuses, e.rw.sent)
	}
}

func TestShelfMove(t *testing.T) {
	for status, moved := range map[string]bool{"want_to_read": true, "unsorted": true, "interested": true, "finished": false, "currently_reading": false} {
		e := newEnv(t)
		e.rw.lib[0].Status = status
		e.log(sitting1("B0TESTBOOK1")...)
		e.pass(true)
		if got := e.rw.statuses[1234] == "currently_reading"; got != moved {
			t.Fatalf("%s: moved %v", status, got)
		}
	}
}

func TestNoLengthWaits(t *testing.T) {
	e := newEnv(t)
	e.catalog("B0TESTBOOK1", "Test Book", "Austen, Jane", "null", close1)
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	if res.Waiting != 1 || e.state().Queue[0].Note != "waiting for the book's length" {
		t.Fatalf("result %+v queue %+v", res, e.state().Queue)
	}
}

func TestLengthNeedsMatchingClose(t *testing.T) {
	// The catalog's percent was moved by another device: its last access matches no close here.
	e := newEnv(t)
	e.catalog("B0TESTBOOK1", "Test Book", "Austen, Jane", "60", close1.Add(-3*time.Hour))
	e.log(sitting1("B0TESTBOOK1")...)
	if res := e.pass(true); res.Waiting != 1 {
		t.Fatalf("result %+v", res)
	}
	// With the length known from before, it goes.
	st := e.state()
	st.Lengths["B0TESTBOOK1"] = 1000000
	st.Save(e.deps.StatePath)
	if res := e.pass(true); res.Sent != 1 || e.rw.sent[0].PercentAtEnd != 0.3928 {
		t.Fatalf("result %+v sent %+v", res, e.rw.sent)
	}
}

func TestBatches(t *testing.T) {
	e := newEnv(t)
	var last time.Time
	for i := range 23 {
		start := base.Add(time.Duration(i) * 10 * time.Minute)
		last = start.Add(2*time.Minute + 182*time.Millisecond)
		e.log(append(reading(start, 1000+i*100, 3, 30*time.Second, "B0TESTBOOK1"), closeLine(last, 1100+i*100))...)
	}
	e.catalog("B0TESTBOOK1", "Test Book", "Austen, Jane", "10", last)
	e.deps.Now = func() time.Time { return last.Add(time.Minute) }
	res := e.pass(true)
	if res.Sent != 23 || len(e.rw.batches) != 3 || e.rw.batches[0] != 10 || e.rw.batches[1] != 10 || e.rw.batches[2] != 3 {
		t.Fatalf("result %+v batches %v", res, e.rw.batches)
	}
}

func TestDryRunSavesNothing(t *testing.T) {
	e := newEnv(t)
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(false)
	if len(e.rw.sent)+len(e.rw.addedBooks)+len(e.rw.statuses) != 0 {
		t.Fatalf("dry run changed Readwise: %+v %v %v", e.rw.sent, e.rw.addedBooks, e.rw.statuses)
	}
	if _, err := os.Stat(e.deps.StatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state written: %v", err)
	}
	want := "2026-11-08 14:23–14:38  Test Book  38.5% → 39.3%  → Readwise book 1234"
	if !strings.Contains(strings.Join(res.Lines, "\n"), want) {
		t.Fatalf("lines:\n%s\nwant %q", strings.Join(res.Lines, "\n"), want)
	}
}

func TestDryRunWithoutReadwise(t *testing.T) {
	e := newEnv(t)
	e.deps.RW = nil
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(false)
	if res.NewSittings != 1 || !strings.Contains(strings.Join(res.Lines, "\n"), "Test Book  38.5% → 39.3%") {
		t.Fatalf("result %+v", res)
	}
}

func TestTokenRefusedWaits(t *testing.T) {
	e := newEnv(t)
	e.rw.libErr = readwise.ErrToken
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	st := e.state()
	if res.Waiting != 1 || !strings.Contains(st.LastError, "token") || !strings.Contains(strings.Join(res.Lines, "\n"), "token") {
		t.Fatalf("result %+v last error %q", res, st.LastError)
	}
}

func TestSkippedRecorded(t *testing.T) {
	e := newEnv(t)
	lines := reading(base, 100, 4, 30*time.Second, "B0TESTBOOK1")
	lines = append(lines, keyLine(base.Add(time.Minute), "B0TESTBOOK2"), closeLine(base.Add(3*time.Minute), 200))
	e.log(lines...)
	res := e.pass(true)
	st := e.state()
	if res.Skipped != 1 || len(st.Failed) != 1 || !strings.Contains(st.Failed[0], "two book ids") {
		t.Fatalf("result %+v failed %v", res, st.Failed)
	}
	if res := e.pass(true); res.Skipped != 0 || len(e.state().Failed) != 1 {
		t.Fatalf("recorded twice: %+v", e.state().Failed)
	}
}

func TestStatusFile(t *testing.T) {
	e := newEnv(t)
	e.log(sitting1("B0TESTBOOK1")...)
	e.pass(true)
	data, err := os.ReadFile(e.deps.StatusPath)
	if err != nil || !strings.Contains(string(data), "Last sync") || !strings.Contains(string(data), "Test Book") {
		t.Fatalf("status %q %v", data, err)
	}

	e2 := newEnv(t)
	e2.deps.Userstore = func() bool { return false }
	e2.log(sitting1("B0TESTBOOK1")...)
	e2.pass(true)
	if _, err := os.Stat(e2.deps.StatusPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status written with the USB storage away: %v", err)
	}
}

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := Lock(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(path, 100*time.Millisecond); err == nil {
		t.Fatal("locked twice")
	}
	unlock()
	unlock2, err := Lock(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	unlock2()
}

func TestSendWithoutReadwiseWaits(t *testing.T) {
	e := newEnv(t)
	e.deps.RW = nil // no token in config.txt yet: sittings wait, the log keeps being read
	e.log(sitting1("B0TESTBOOK1")...)
	res := e.pass(true)
	st := e.state()
	if res.Waiting != 1 || len(st.Queue) != 1 || !strings.Contains(st.Queue[0].Note, "config.txt") {
		t.Fatalf("result %+v queue %+v", res, st.Queue)
	}
}

func TestStaleOffsetDoesNotLoseNextSitting(t *testing.T) {
	e := newEnv(t)
	// The offset saved before is wrong (the clocks changed since), and a pass sees only a wake
	// and a sleep: lines with only a local time land hours in the future.
	old := &state.State{Offset: -10 * time.Hour, Watermark: base.Add(-2 * time.Hour)}
	if err := old.Save(e.deps.StatePath); err != nil {
		t.Fatal(err)
	}
	e.log(wakeLine(base.Add(-40*time.Minute)), sleepLine(base.Add(-35*time.Minute)))
	now := e.deps.Now
	e.deps.Now = func() time.Time { return base.Add(-34 * time.Minute) }
	e.pass(true)

	e.deps.Now = now
	e.log(sitting1("B0TESTBOOK1")...)
	if res := e.pass(true); res.Sent != 1 {
		t.Fatalf("result %+v: the evening after was dropped", res)
	}
}

func TestUnplugDuringPass(t *testing.T) {
	e := newEnv(t)
	there := true
	e.deps.Userstore = func() bool { return there }
	e.deps.Online = func() bool { there = false; return true } // plugged in while sending
	e.log(sitting1("B0TESTBOOK1")...)
	if res := e.pass(true); res.Sent != 1 {
		t.Fatalf("result %+v", res)
	}
	if _, err := os.Stat(e.deps.StatusPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status written after the USB storage went away: %v", err)
	}
}

func TestFirstRunWaitsForTheStorage(t *testing.T) {
	e := newEnv(t)
	bak := filepath.Join(e.dir, "backup")
	os.Mkdir(bak, 0o755)
	e.deps.Logs.BackupDir = bak
	gz, _ := os.Create(filepath.Join(bak, "log_backup_261108000000.txt.gz"))
	zw := gzip.NewWriter(gz)
	for _, l := range sitting1("B0TESTBOOK1") {
		zw.Write([]byte(l + "\n"))
	}
	zw.Close()
	gz.Close()

	e.deps.Userstore = func() bool { return false } // first run with the Kindle plugged in
	if _, err := Pass(context.Background(), e.deps, true); !errors.Is(err, klog.ErrAway) {
		t.Fatalf("err %v: want the pass to wait for the storage", err)
	}
	e.deps.Userstore = nil
	if res := e.pass(true); res.Sent != 1 {
		t.Fatalf("result %+v: the backups were never read", res)
	}
}

// refuseOne makes Readwise refuse every session that starts at start.
type refuseOne struct {
	*fakeRW
	start string
}

func (r refuseOne) AddSessions(ctx context.Context, items []readwise.NewSession) ([]readwise.ItemResult, error) {
	out := make([]readwise.ItemResult, len(items))
	var keep []readwise.NewSession
	var idx []int
	for i, it := range items {
		if it.StartedAt == r.start {
			out[i] = readwise.ItemResult{Code: "invalid"}
			continue
		}
		keep = append(keep, it)
		idx = append(idx, i)
	}
	res, err := r.fakeRW.AddSessions(ctx, keep)
	if err != nil {
		return nil, err
	}
	for j, i := range idx {
		out[i] = res[j]
	}
	return out, nil
}

func TestRefusedItemKeepsTheBookForTheRest(t *testing.T) {
	e := newEnv(t)
	e.deps.RW = refuseOne{e.rw, readwise.Time(base)}
	for i := range 12 {
		start := base.Add(time.Duration(i) * time.Hour)
		e.log(append(reading(start, 385000+i*100, 3, 27*time.Second, "B0TESTBOOK1"), closeLine(start.Add(3*time.Minute), 385050+i*100))...)
	}
	e.catalog("B0TESTBOOK1", "Test Book", "Austen, Jane", "38.5161", base.Add(11*time.Hour+3*time.Minute))
	e.deps.Now = func() time.Time { return base.Add(12 * time.Hour) }
	e.pass(true)
	for _, s := range e.rw.sent {
		if s.BookID != 1234 {
			t.Fatalf("a session went to book %d after one was refused", s.BookID)
		}
	}
	e.pass(true)
	e.pass(true)
	failed := 0
	for _, f := range e.state().Failed {
		if strings.Contains(f, "Readwise said") {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("%d copies of the refusal in the problems list, want 1", failed)
	}
}

func TestOverlapCountsOnlyReadingSessions(t *testing.T) {
	e := newEnv(t)
	e.log(sitting1("B0TESTBOOK1")...)
	e.rw.sessions = []readwise.Session{
		{ID: 1, BookID: 1234, Start: base, End: close1, Format: "audiobook"},                             // the audiobook, same book
		{ID: 2, BookID: 1234, Start: base.Add(time.Minute), End: base.Add(90 * time.Second), Format: ""}, // a tap on the app's timer
	}
	if res := e.pass(true); res.Sent != 1 || res.Already != 0 {
		t.Fatalf("result %+v: an audiobook session or a timer tap isn't this reading", res)
	}
	e2 := newEnv(t)
	e2.log(sitting1("B0TESTBOOK1")...)
	e2.rw.sessions = []readwise.Session{{ID: 3, BookID: 1234, Start: base, End: close1, Format: ""}}
	if res := e2.pass(true); res.Already != 1 {
		t.Fatalf("result %+v: a session with no format of over a minute may be this one", res)
	}
}
