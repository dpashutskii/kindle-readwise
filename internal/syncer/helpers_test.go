package syncer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/config"
	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/readwise"
	"github.com/dpashutskii/kindle-readwise/internal/state"
)

// The Kindle in these tests is five hours behind UTC.
const zone = -5 * time.Hour

var base = time.Date(2026, 11, 8, 19, 23, 54, 0, time.UTC)

func stamp(utc time.Time) string { return utc.Add(zone).Format("060102:150405") }

func openLine(at time.Time, pos int) string {
	return fmt.Sprintf("%s fastmetrics[7787]: D fastmetrics:KindleFastMetricsPublisher:[1.0]: Emitting a new record. SchemaName[ereader_open_book], Fields[{ \t\"book_category\" : \"EBOK\", \t\"start_reading_position\" : %d, \t\"weblab_treatment\" : \"null\" } ]. :", stamp(at), pos)
}

func turnLine(at time.Time) string {
	return fmt.Sprintf("%s fastmetrics[7787]: D fastmetrics:KindleFastMetricsPublisher:[1.0]: Emitting a new record. SchemaName[ereader_book_page_turn], Fields[{ \t\"action_id\" : \"NextPageTurnWithTAP\", \t\"action_start_time\" : %d, \t\"failure_key\" : \"NextPageTurn.SUCCESS\" } ]. :", stamp(at), at.UnixMilli())
}

func keyLine(at time.Time, key string) string {
	return fmt.Sprintf("%s fastmetrics[7787]: D fastmetrics:emitPayload:[1.0]: Payload key cde_key value %s  :", stamp(at), key)
}

func closeLine(at time.Time, pos int) string {
	return fmt.Sprintf("%s fastmetrics[7787]: D fastmetrics:KindleFastMetricsPublisher:[1.0]: Emitting a new record. SchemaName[ereader_close_book], Fields[{ \t\"close_method\" : \"GoingToScreensaver\", \t\"close_position\" : %d, \t\"close_timestamp\" : %d, \t\"is_opened_by_kpp_reader\" : \"Yes\" } ]. :", stamp(at), pos, at.UnixMilli())
}

// reading is a sitting's lines: an open, page turns every step with the book's key, no close.
func reading(start time.Time, pos, turns int, step time.Duration, key string) []string {
	lines := []string{openLine(start, pos)}
	for i := range turns {
		at := start.Add(30*time.Second + time.Duration(i)*step)
		lines = append(lines, turnLine(at), keyLine(at, key))
	}
	return lines
}

// sitting1 is the evening the design was checked against: 22:49:54 to 23:04:50.182 UTC.
var close1 = base.Add(14*time.Minute + 56*time.Second + 182*time.Millisecond)

func sitting1(key string) []string {
	return append(reading(base, 385000, 33, 27*time.Second, key), closeLine(close1, 392849))
}

type fakeRW struct {
	lib        []readwise.Book
	libErr     error
	sessions   []readwise.Session
	sent       []readwise.NewSession
	batches    []int
	addedBooks []string
	addID      int
	addExists  bool
	statuses   map[int]string
	nextID     int
}

func (f *fakeRW) Library(context.Context) ([]readwise.Book, error) { return f.lib, f.libErr }

func (f *fakeRW) AddBook(_ context.Context, asin, title, author string) (int, bool, error) {
	f.addedBooks = append(f.addedBooks, asin+"|"+title+"|"+author)
	return f.addID, f.addExists, nil
}

func (f *fakeRW) SetStatus(_ context.Context, id int, status string) error {
	if f.statuses == nil {
		f.statuses = map[int]string{}
	}
	f.statuses[id] = status
	return nil
}

func (f *fakeRW) Sessions(_ context.Context, book int, after, before time.Time) ([]readwise.Session, error) {
	var out []readwise.Session
	for _, s := range f.sessions {
		if s.BookID == book && s.Start.After(after) && s.Start.Before(before) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeRW) AddSessions(_ context.Context, items []readwise.NewSession) ([]readwise.ItemResult, error) {
	f.batches = append(f.batches, len(items))
	var out []readwise.ItemResult
	for _, it := range items {
		f.nextID++
		f.sent = append(f.sent, it)
		start, _ := time.Parse(time.RFC3339, it.StartedAt)
		end, _ := time.Parse(time.RFC3339, it.EndedAt)
		f.sessions = append(f.sessions, readwise.Session{ID: f.nextID, BookID: it.BookID, Start: start, End: end, Format: it.Format})
		out = append(out, readwise.ItemResult{ID: f.nextID})
	}
	return out, nil
}

type env struct {
	t    *testing.T
	dir  string
	rw   *fakeRW
	deps Deps
}

func newEnv(t *testing.T) *env {
	t.Helper()
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3")
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "log"), 0o755)
	rw := &fakeRW{lib: []readwise.Book{{ID: 1234, Title: "Test Book", Author: "Jane Austen", Status: "currently_reading"}}}
	e := &env{t: t, dir: dir, rw: rw}
	e.deps = Deps{
		Logs:       klog.Paths{Live: filepath.Join(dir, "messages"), RotatedDir: filepath.Join(dir, "log")},
		DB:         filepath.Join(dir, "cc.db"),
		Sqlite:     sqlite,
		StatePath:  filepath.Join(dir, "state.json"),
		StatusPath: filepath.Join(dir, "status.txt"),
		Config:     config.Config{Links: map[string]int{}},
		RW:         rw,
		Online:     func() bool { return true },
		Now:        func() time.Time { return close1.Add(time.Minute) },
	}
	e.catalog("B0TESTBOOK1", "Test Book", "Austen, Jane", "39.2849", close1)
	return e
}

func (e *env) log(lines ...string) {
	e.t.Helper()
	f, err := os.OpenFile(e.deps.Logs.Live, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, l := range lines {
		fmt.Fprintln(f, l)
	}
	f.Close()
}

// catalog writes the Kindle's catalog with one book; percent is SQL ("null" for none).
func (e *env) catalog(key, title, author, percent string, lastAccess time.Time) {
	e.t.Helper()
	os.Remove(e.deps.DB)
	sql := fmt.Sprintf(`create table Entries (p_cdeKey text, p_cdeType text, p_titles_0_nominal text,
		j_credits text, p_percentFinished real, p_lastAccess integer, p_location text);
		insert into Entries values ('%s','EBOK','%s','[{"name":{"display":"%s"},"kind":"Author"}]',%s,%d,'/mnt/us/documents/x.kfx');`,
		key, title, author, percent, lastAccess.Unix())
	cmd := exec.Command(e.deps.Sqlite, e.deps.DB)
	cmd.Stdin = stringsReader(sql)
	if out, err := cmd.CombinedOutput(); err != nil {
		e.t.Fatalf("%v %s", err, out)
	}
}

func (e *env) pass(send bool) Result {
	e.t.Helper()
	res, err := Pass(context.Background(), e.deps, send)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *env) state() *state.State {
	e.t.Helper()
	s, err := state.Load(e.deps.StatePath)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func sleepLine(at time.Time) string {
	return stamp(at) + " powerd[1993]: I lipc:evts:name=goingToScreenSaver, origin=com.lab126.powerd, fparam=2:Event sent"
}

func wakeLine(at time.Time) string {
	return stamp(at) + " powerd[1993]: I lipc:evts:name=outOfScreenSaver, origin=com.lab126.powerd, fparam=1:Event sent"
}
