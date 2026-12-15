package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/sitting"
)

var t0 = time.Date(2026, 11, 8, 19, 23, 54, 0, time.UTC)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := &State{
		Watermark:    t0,
		RotatedSeq:   8295,
		Offset:       time.Hour,
		Carry:        []klog.Event{{Kind: klog.Open, At: t0, Pos: 5}},
		Lengths:      map[string]float64{"B0TESTBOOK1": 1000000},
		RecentCloses: []Mark{{At: t0, Pos: 392849}},
		Books:        map[string]int{"B0TESTBOOK1": 1234},
		Queue:        []Pending{{Sitting: sitting.Sitting{Key: "B0TESTBOOK1", Start: t0, End: t0.Add(time.Minute)}, Title: "Test Book", Authors: []string{"A"}, Note: "offline"}},
		Sent:         []Sent{{Key: "B0TESTBOOK1", Start: t0, End: t0.Add(time.Minute), SessionID: 9, SentAt: t0}},
		Failed:       []string{"x"},
		LastSync:     t0,
		LastError:    "none",
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, back) {
		t.Fatalf("got\n%+v\nwant\n%+v", back, s)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestLoadMissing(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Lengths == nil || s.Books == nil {
		t.Fatalf("maps not made: %+v", s)
	}
}

func TestLoadBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(path, []byte("{not json"), 0o600)
	if _, err := Load(path); err == nil {
		t.Fatal("no error for a broken state file")
	}
}

func TestSaveTrims(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, _ := Load(path)
	for i := range 600 {
		s.Sent = append(s.Sent, Sent{SessionID: i})
	}
	for range 70 {
		s.Failed = append(s.Failed, "f")
	}
	for i := range 30 {
		s.RecentCloses = append(s.RecentCloses, Mark{Pos: i})
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	back, _ := Load(path)
	if len(back.Sent) != 500 || back.Sent[0].SessionID != 100 || len(back.Failed) != 50 || len(back.RecentCloses) != 20 || back.RecentCloses[0].Pos != 10 {
		t.Fatalf("sent %d failed %d closes %d", len(back.Sent), len(back.Failed), len(back.RecentCloses))
	}
}
