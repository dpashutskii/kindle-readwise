// Package syncer runs one pass: read what's new in the Kindle's logs, turn it into sittings,
// queue them, and send what's ready to Readwise.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/catalog"
	"github.com/dpashutskii/kindle-readwise/internal/config"
	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/matching"
	"github.com/dpashutskii/kindle-readwise/internal/progress"
	"github.com/dpashutskii/kindle-readwise/internal/readwise"
	"github.com/dpashutskii/kindle-readwise/internal/sitting"
	"github.com/dpashutskii/kindle-readwise/internal/state"
)

// Readwise is what a pass needs from the Readwise API.
type Readwise interface {
	Library(context.Context) ([]readwise.Book, error)
	AddBook(ctx context.Context, asin, title, author string) (id int, existing bool, err error)
	SetStatus(ctx context.Context, id int, status string) error
	Sessions(ctx context.Context, bookID int, after, before time.Time) ([]readwise.Session, error)
	AddSessions(context.Context, []readwise.NewSession) ([]readwise.ItemResult, error)
}

// Deps is everything a pass reads, writes and calls.
type Deps struct {
	Logs       klog.Paths
	DB, Sqlite string // the Kindle's catalog and the sqlite3 program
	StatePath  string
	StatusPath string
	Config     config.Config
	RW         Readwise // nil: don't ask Readwise (a dry run on a computer)
	Online     func() bool
	Now        func() time.Time
	Userstore  func() bool // false while the USB storage is away (nil: always there)
}

// Result says what a pass did.
type Result struct {
	NewSittings, Sent, Already, Waiting, Skipped int
	Lines                                        []string
}

var device = readwise.Device{Type: "E-Reader", Vendor: "Amazon", Model: "Kindle Paperwhite"}

// Books on these shelves move to Currently reading with their first session, as the audiobook
// sync does.
var startFrom = map[string]bool{"unsorted": true, "interested": true, "want_to_read": true}

const (
	maxBatch    = 10
	feedWindow  = 24 * time.Hour
	matchWindow = 2 * time.Second // the catalog's last access and the close it belongs to
)

const (
	noteWifi   = "waiting for Wi-Fi"
	noteLength = "waiting for the book's length"
)

type pass struct {
	d    Deps
	st   *state.State
	send bool
	now  time.Time
	res  Result

	lib      []readwise.Book
	libDone  bool
	outcome  map[int]string  // queue index → what happened, for the lines
	done     map[int]bool    // queue indexes that leave the queue
	planned  map[string]int  // dry run: Kindle id → Readwise book it would go to (0: a new book)
	forget   map[string]bool // Kindle ids whose Readwise book to look up again next pass
	stopNote string          // set when Readwise can't be reached at all this pass
}

// Pass runs one pass. With send false it's a dry run: Readwise is only read, and nothing is
// saved.
func Pass(ctx context.Context, d Deps, send bool) (Result, error) {
	st, err := state.Load(d.StatePath)
	if err != nil {
		return Result{}, fmt.Errorf("reading the state file: %w", err)
	}
	p := &pass{d: d, st: st, send: send, now: d.Now().UTC(),
		outcome: map[int]string{}, done: map[int]bool{}, planned: map[string]int{}, forget: map[string]bool{}}

	if err := p.read(); err != nil {
		return Result{}, err
	}
	p.process(ctx)
	p.finish()

	if send {
		st.LastSync = p.now
		if err := st.Save(d.StatePath); err != nil {
			return p.res, fmt.Errorf("saving the state file: %w", err)
		}
		if d.StatusPath != "" && p.userstore() { // asked now: it may have gone during the pass
			if err := writeStatus(d.StatusPath, st, p.res, p.now); err != nil {
				p.res.Lines = append(p.res.Lines, "couldn't write the status file: "+err.Error())
			}
		}
	}
	return p.res, nil
}

// read takes the new log lines, builds sittings and queues the new ones.
func (p *pass) read() error {
	st := p.st
	logs := p.d.Logs
	logs.Away = func() bool { return !p.userstore() }
	raws, maxSeq, err := klog.ReadNew(logs, st.RotatedSeq, st.Watermark.IsZero())
	if err != nil {
		return fmt.Errorf("reading the Kindle's log: %w", err)
	}
	if off, ok := klog.LastOffset(raws); ok {
		st.Offset = off
	}
	var fresh []klog.Event
	for _, e := range klog.Resolve(raws, st.Offset) {
		if e.At.After(st.Watermark) {
			fresh = append(fresh, e)
		}
	}
	for _, e := range fresh {
		if e.Kind == klog.Close {
			st.RecentCloses = append(st.RecentCloses, state.Mark{At: e.At, Pos: e.Pos})
		}
	}
	events := append(slices.Clone(st.Carry), fresh...)
	slices.SortStableFunc(events, func(a, b klog.Event) int { return a.At.Compare(b.At) })

	done, carry, skipped := sitting.Build(events, sitting.Default)
	st.Carry = carry
	if len(fresh) > 0 {
		// Never past now: a line with only a local time, moved by an offset that has gone
		// stale, can land in the future, and the reading after it would be taken as seen.
		st.Watermark = fresh[len(fresh)-1].At
		if st.Watermark.After(p.now) {
			st.Watermark = p.now
		}
	}
	st.RotatedSeq = maxSeq

	for _, s := range done {
		if !p.known(s) {
			st.Queue = append(st.Queue, state.Pending{Sitting: s})
			p.res.NewSittings++
		}
	}
	for _, sk := range skipped {
		msg := fmt.Sprintf("%s: %s, not sent", p.local(sk.At), sk.Reason)
		if !slices.Contains(st.Failed, msg) {
			st.Failed = append(st.Failed, msg)
			p.res.Skipped++
			p.res.Lines = append(p.res.Lines, msg)
		}
	}
	return nil
}

func (p *pass) userstore() bool { return p.d.Userstore == nil || p.d.Userstore() }

func (p *pass) known(s sitting.Sitting) bool {
	for _, q := range p.st.Queue {
		if q.Sitting.Key == s.Key && q.Sitting.Start.Equal(s.Start) {
			return true
		}
	}
	for _, x := range p.st.Sent {
		if x.Key == s.Key && x.Start.Equal(s.Start) {
			return true
		}
	}
	return false
}

// process gets each queued sitting as far as it can go.
func (p *pass) process(ctx context.Context) {
	st := p.st
	if len(st.Queue) == 0 {
		return
	}
	var keys []string
	for _, q := range st.Queue {
		if !slices.Contains(keys, q.Sitting.Key) {
			keys = append(keys, q.Sitting.Key)
		}
	}
	books, err := catalog.Load(p.d.Sqlite, p.d.DB, keys)
	if err != nil {
		st.LastError = err.Error()
		p.noteAll(nil, "can't read the Kindle's catalog")
		return
	}
	p.learnLengths(books)

	var ready []int
	for i := range st.Queue {
		q := &st.Queue[i]
		q.Note = ""
		b, ok := books[q.Sitting.Key]
		if !ok {
			q.Note = "not in the Kindle's catalog"
			continue
		}
		q.Title, q.Authors = b.Title, b.Authors
		if b.Type != "EBOK" && b.Type != "PDOC" {
			p.fail(i, fmt.Sprintf("%s %s: not a book (%s), not sent", p.local(q.Sitting.Start), p.title(*q), b.Type))
			continue
		}
		if _, ok := st.Lengths[q.Sitting.Key]; !ok {
			q.Note = noteLength
			continue
		}
		ready = append(ready, i)
	}
	if len(ready) == 0 {
		return
	}
	if p.d.RW == nil {
		if p.send {
			p.noteAll(ready, "Readwise isn't set up: check config.txt")
			return
		}
		for _, i := range ready {
			p.outcome[i] = "(Readwise not asked)"
		}
		return
	}
	if !p.d.Online() {
		p.noteAll(ready, noteWifi)
		return
	}

	byBook := map[int][]int{}
	var order []int
	for _, i := range ready {
		key := st.Queue[i].Sitting.Key
		id, ok := p.bookFor(ctx, key, books[key])
		if p.stopNote != "" {
			p.noteAll(ready, p.stopNote)
			return
		}
		if !ok {
			continue
		}
		if _, seen := byBook[id]; !seen {
			order = append(order, id)
		}
		byBook[id] = append(byBook[id], i)
	}

	var toSend []int
	for _, id := range order {
		toSend = append(toSend, p.dropDuplicates(ctx, id, byBook[id])...)
		if p.stopNote != "" {
			p.noteAll(ready, p.stopNote)
			return
		}
	}
	sort.Ints(toSend)
	p.sendAll(ctx, toSend)
}

// learnLengths takes a book's length from the catalog's percent when it belongs to a close seen
// in the logs: the Kindle sets the last access to the second of the close.
func (p *pass) learnLengths(books map[string]catalog.Book) {
	for key, b := range books {
		if b.Percent <= 0 || b.LastAccess.IsZero() {
			continue
		}
		for _, m := range p.st.RecentCloses {
			if d := m.At.Sub(b.LastAccess); d > -matchWindow && d < matchWindow {
				if length, ok := progress.Length(m.Pos, b.Percent); ok {
					p.st.Lengths[key] = length
				}
			}
		}
	}
}

// bookFor finds the Readwise book for a Kindle book: a link, the id found before, the library,
// or a new book. It's false when the sitting has to wait (its note says why).
func (p *pass) bookFor(ctx context.Context, key string, b catalog.Book) (int, bool) {
	if id, ok := p.d.Config.Links[key]; ok {
		return id, true
	}
	if id, ok := p.st.Books[key]; ok {
		return id, true
	}
	if id, ok := p.planned[key]; ok {
		return id, true
	}
	lib, ok := p.library(ctx)
	if !ok {
		return 0, false
	}
	id, _, candidates := matching.Find(b, lib, nil)
	switch {
	case id != 0:
		p.useBook(ctx, key, id, statusOf(lib, id))
		return id, true
	case len(candidates) > 0:
		var ids []string
		for _, c := range candidates {
			ids = append(ids, fmt.Sprint(c.ID))
		}
		p.noteKey(key, fmt.Sprintf("matches Readwise books %s: add a link in config.txt", strings.Join(ids, " and ")))
		return 0, false
	case !p.send:
		p.planned[key] = 0
		return 0, true
	}
	asin := ""
	if b.Type == "EBOK" {
		asin = key
	}
	id, existing, err := p.d.RW.AddBook(ctx, asin, b.Title, strings.Join(b.Authors, ", "))
	if err != nil {
		p.readwiseTrouble(err)
		if p.stopNote == "" {
			p.noteKey(key, err.Error())
		}
		return 0, false
	}
	status := "want_to_read"
	if existing {
		status = statusOf(lib, id)
	}
	p.useBook(ctx, key, id, status)
	return id, true
}

func (p *pass) useBook(ctx context.Context, key string, id int, status string) {
	if !p.send {
		p.planned[key] = id
		return
	}
	p.st.Books[key] = id
	if startFrom[status] {
		if err := p.d.RW.SetStatus(ctx, id, "currently_reading"); err != nil {
			p.st.Failed = append(p.st.Failed, fmt.Sprintf("couldn't move Readwise book %d to Currently reading: %v", id, err))
		}
	}
}

func statusOf(lib []readwise.Book, id int) string {
	for _, b := range lib {
		if b.ID == id {
			return b.Status
		}
	}
	return ""
}

func (p *pass) library(ctx context.Context) ([]readwise.Book, bool) {
	if !p.libDone {
		lib, err := p.d.RW.Library(ctx)
		if err != nil {
			p.readwiseTrouble(err)
			return nil, false
		}
		p.lib, p.libDone = lib, true
	}
	return p.lib, true
}

// readwiseTrouble stops sending for this pass when the error isn't about one item.
func (p *pass) readwiseTrouble(err error) {
	switch {
	case errors.Is(err, readwise.ErrToken):
		p.stopNote = "Readwise refused the token: check config.txt"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		p.stopNote = "out of time, will try again"
	default:
		var item *readwise.ItemError
		if errors.As(err, &item) {
			return // only this book: its note says why
		}
		p.stopNote = "Readwise unreachable: " + err.Error()
	}
	if p.stopNote != "" {
		p.st.LastError = p.stopNote
	}
}

// dropDuplicates takes out the sittings Readwise already has (a session that overlaps), for
// example when the answer to an earlier send was lost to sleep. It returns the rest.
func (p *pass) dropDuplicates(ctx context.Context, bookID int, items []int) []int {
	if bookID == 0 { // a new book in a dry run: nothing to check against
		return items
	}
	first, last := p.st.Queue[items[0]].Sitting.Start, p.st.Queue[items[0]].Sitting.End
	for _, i := range items {
		s := p.st.Queue[i].Sitting
		if s.Start.Before(first) {
			first = s.Start
		}
		if s.End.After(last) {
			last = s.End
		}
	}
	existing, err := p.d.RW.Sessions(ctx, bookID, first.Add(-24*time.Hour), last)
	if err != nil {
		p.readwiseTrouble(err)
		return nil
	}
	var rest []int
	for _, i := range items {
		s := p.st.Queue[i].Sitting
		dup := false
		for _, e := range existing {
			dup = dup || (mayBeThis(e) && s.Start.Before(e.End) && e.Start.Before(s.End))
		}
		if !dup {
			rest = append(rest, i)
			continue
		}
		p.res.Already++
		p.outcome[i] = "already in Readwise"
		if p.send {
			p.done[i] = true
			p.st.Sent = append(p.st.Sent, state.Sent{Key: s.Key, Start: s.Start, End: s.End, SentAt: p.now, Already: true})
		}
	}
	return rest
}

// mayBeThis says whether a Readwise session could be a copy of a Kindle sitting: an ebook
// session, or one with no format (the Readwise app's timer) of a minute or more, as the
// audiobook sync does. Audiobook and paper sessions are other reading, and a shorter timer is a
// tap: a sitting is never under a minute.
func mayBeThis(e readwise.Session) bool {
	return e.Format == "ebook" || (e.Format == "" && e.End.Sub(e.Start) >= sitting.Default.MinReading)
}

func (p *pass) sendAll(ctx context.Context, items []int) {
	defer func() { // books to look up again, once every batch has gone with the id it had
		for key := range p.forget {
			delete(p.st.Books, key)
		}
	}()
	var batch []int
	var payload []readwise.NewSession
	for _, i := range items {
		q := p.st.Queue[i]
		s := q.Sitting
		if s.End.Sub(s.Start) > 24*time.Hour {
			p.fail(i, fmt.Sprintf("%s %s: longer than 24 hours, not sent", p.local(s.Start), p.title(q)))
			continue
		}
		id := p.bookID(s.Key)
		if !p.send {
			if id == 0 {
				p.outcome[i] = "→ a new Readwise book"
			} else {
				p.outcome[i] = fmt.Sprintf("→ Readwise book %d", id)
			}
			continue
		}
		length := p.st.Lengths[s.Key]
		payload = append(payload, readwise.NewSession{
			BookID:         id,
			StartedAt:      readwise.Time(s.Start),
			EndedAt:        readwise.Time(s.End),
			Format:         "ebook",
			PercentAtStart: progress.Fraction(s.PosStart, length),
			PercentAtEnd:   progress.Fraction(s.PosEnd, length),
			PausedSeconds:  int(s.Paused.Seconds()),
			Device:         device,
			PublishToFeed:  p.d.Config.Feed && p.now.Sub(s.End) < feedWindow,
		})
		batch = append(batch, i)
		if len(batch) == maxBatch {
			if !p.post(ctx, batch, payload) {
				return
			}
			batch, payload = nil, nil
		}
	}
	if len(batch) > 0 {
		p.post(ctx, batch, payload)
	}
}

func (p *pass) bookID(key string) int {
	if id, ok := p.d.Config.Links[key]; ok {
		return id
	}
	if id, ok := p.st.Books[key]; ok {
		return id
	}
	return p.planned[key]
}

func (p *pass) post(ctx context.Context, batch []int, payload []readwise.NewSession) bool {
	results, err := p.d.RW.AddSessions(ctx, payload)
	if err != nil {
		p.readwiseTrouble(err)
		note := p.stopNote
		if note == "" {
			note = "Readwise unreachable: " + err.Error()
		}
		p.noteAll(batch, note)
		return false
	}
	for j, i := range batch {
		q := &p.st.Queue[i]
		if r := results[j]; r.ID != 0 {
			p.done[i] = true
			p.res.Sent++
			p.outcome[i] = fmt.Sprintf("sent to Readwise book %d", payload[j].BookID)
			p.st.Sent = append(p.st.Sent, state.Sent{Key: q.Sitting.Key, Start: q.Sitting.Start, End: q.Sitting.End, SessionID: r.ID, SentAt: p.now})
		} else {
			q.Note = "Readwise said: " + r.Code
			p.forget[q.Sitting.Key] = true // look the book up again next time
			if msg := fmt.Sprintf("%s %s: Readwise said %s", p.local(q.Sitting.Start), p.title(*q), r.Code); !slices.Contains(p.st.Failed, msg) {
				p.st.Failed = append(p.st.Failed, msg)
			}
		}
	}
	return true
}

func (p *pass) fail(i int, msg string) {
	p.done[i] = true
	p.outcome[i] = msg
	if !slices.Contains(p.st.Failed, msg) {
		p.st.Failed = append(p.st.Failed, msg)
	}
}

func (p *pass) noteAll(items []int, note string) {
	for i := range p.st.Queue {
		if items == nil || slices.Contains(items, i) {
			if !p.done[i] {
				p.st.Queue[i].Note = note
			}
		}
	}
}

func (p *pass) noteKey(key, note string) {
	for i := range p.st.Queue {
		if p.st.Queue[i].Sitting.Key == key {
			p.st.Queue[i].Note = note
		}
	}
}

// finish writes the lines, takes sent sittings out of the queue and counts what's waiting.
func (p *pass) finish() {
	st := p.st
	var keep []state.Pending
	for i, q := range st.Queue {
		line := p.describe(q)
		switch {
		case p.outcome[i] != "" && q.Note == "":
			line += "  " + p.outcome[i]
		case q.Note != "":
			line += "  waiting: " + q.Note
		}
		p.res.Lines = append(p.res.Lines, line)
		if !p.done[i] {
			keep = append(keep, q)
		}
	}
	if p.stopNote != "" {
		p.res.Lines = append(p.res.Lines, p.stopNote)
	}
	if p.send {
		st.Queue = keep
		if p.stopNote == "" && p.res.Sent+p.res.Already > 0 {
			st.LastError = ""
		}
	}
	p.res.Waiting = len(keep)
}

// describe: "2026-11-08 14:23–14:38  Test Book  38.5% → 39.3%".
func (p *pass) describe(q state.Pending) string {
	s := q.Sitting
	line := fmt.Sprintf("%s–%s  %s", p.local(s.Start), p.local(s.End)[11:], p.title(q))
	if length, ok := p.st.Lengths[s.Key]; ok {
		line += fmt.Sprintf("  %.1f%% → %.1f%%", progress.Fraction(s.PosStart, length)*100, progress.Fraction(s.PosEnd, length)*100)
	}
	return line
}

func (p *pass) title(q state.Pending) string {
	if q.Title != "" {
		return q.Title
	}
	return q.Sitting.Key
}

// local shows a time as the Kindle's clock did.
func (p *pass) local(t time.Time) string {
	return t.Add(p.st.Offset).UTC().Format("2006-01-02 15:04")
}
