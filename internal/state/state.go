// Package state keeps what kindle-readwise remembers between runs, in one JSON file on the
// Kindle's own storage (not the USB storage, so it's there when the Kindle is plugged in).
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/sitting"
)

const (
	keepSent   = 500
	keepFailed = 50
	keepCloses = 20
)

// Mark is a place a book was closed at.
type Mark struct {
	At  time.Time `json:"at"`
	Pos int       `json:"pos"`
}

// Pending is a sitting waiting to be sent, with why it's waiting.
type Pending struct {
	Sitting sitting.Sitting `json:"sitting"`
	Title   string          `json:"title,omitempty"`
	Authors []string        `json:"authors,omitempty"`
	Note    string          `json:"note,omitempty"`
}

// Sent is a sitting that's in Readwise. Already means it was found there, not sent this time.
type Sent struct {
	Key       string    `json:"key"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	SessionID int       `json:"session_id,omitempty"`
	SentAt    time.Time `json:"sent_at"`
	Already   bool      `json:"already,omitempty"`
}

// State is everything remembered between runs.
type State struct {
	Watermark    time.Time          `json:"watermark"`     // events up to here are done
	RotatedSeq   int                `json:"rotated_seq"`   // the last rotated log read
	Offset       time.Duration      `json:"offset"`        // local time minus UTC, last seen in the logs
	Carry        []klog.Event       `json:"carry"`         // a sitting still open at the last run
	Lengths      map[string]float64 `json:"lengths"`       // Kindle book id → length in positions
	RecentCloses []Mark             `json:"recent_closes"` // the last closes, to match the catalog's percent
	Books        map[string]int     `json:"books"`         // Kindle book id → Readwise book id
	Queue        []Pending          `json:"queue"`
	Sent         []Sent             `json:"sent"`
	Failed       []string           `json:"failed"` // recent problems, newest last
	LastSync     time.Time          `json:"last_sync"`
	LastError    string             `json:"last_error,omitempty"`
}

// Load reads the state file. A missing file is a first run: an empty state.
func Load(path string) (*State, error) {
	s := &State{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		s.init()
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, err
	}
	s.init()
	return s, nil
}

func (s *State) init() {
	if s.Lengths == nil {
		s.Lengths = map[string]float64{}
	}
	if s.Books == nil {
		s.Books = map[string]int{}
	}
}

// Save writes the state so that a crash or a power cut leaves the old file or the new one,
// never half of one.
func (s *State) Save(path string) error {
	s.Sent = last(s.Sent, keepSent)
	s.Failed = last(s.Failed, keepFailed)
	s.RecentCloses = last(s.RecentCloses, keepCloses)

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func last[T any](items []T, n int) []T {
	if len(items) <= n {
		return items
	}
	return append([]T(nil), items[len(items)-n:]...)
}
