package klog

import (
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeGz(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(f)
	for _, l := range lines {
		zw.Write([]byte(l + "\n"))
	}
	zw.Close()
	f.Close()
}

func TestReadNew(t *testing.T) {
	dir := t.TempDir()
	rot, bak := filepath.Join(dir, "log"), filepath.Join(dir, "backup")
	os.Mkdir(rot, 0o755)
	os.Mkdir(bak, 0o755)
	writeGz(t, filepath.Join(rot, "messages_00000007_20261108192456.gz"), fixture(t, "wake"))
	writeGz(t, filepath.Join(rot, "messages_00000008_20261108202355.gz"), fixture(t, "open"), fixture(t, "other"))
	writeGz(t, filepath.Join(rot, "metrics_generic_00000009_20261108202355.gz"), fixture(t, "turn"))
	writeGz(t, filepath.Join(bak, "log_backup_261108191925.txt.gz"), fixture(t, "sleep"))
	live := filepath.Join(dir, "messages")
	// The last line is still being written: no newline yet, so it's left for the next pass.
	os.WriteFile(live, []byte(fixture(t, "turn")+"\n"+fixture(t, "close")[:60]), 0o644)
	p := Paths{Live: live, RotatedDir: rot, BackupDir: bak}

	raws, maxSeq, err := ReadNew(p, 7, false)
	if err != nil {
		t.Fatal(err)
	}
	if maxSeq != 8 || kinds(raws) != "open turn" {
		t.Fatalf("maxSeq %d kinds %q", maxSeq, kinds(raws))
	}

	raws, _, _ = ReadNew(p, 0, true) // first run: backups and every rotated log too
	if kinds(raws) != "sleep wake open turn" {
		t.Fatalf("first run kinds %q", kinds(raws))
	}

	raws, _, _ = ReadNew(p, 5, false) // logs 6 and 7 rotated away unseen: catch up from backups
	if kinds(raws) != "sleep wake open turn" {
		t.Fatalf("gap kinds %q", kinds(raws))
	}

	p.BackupDir = "" // the Kindle's storage is away (USB): no backups
	raws, _, _ = ReadNew(p, 0, true)
	if kinds(raws) != "wake open turn" {
		t.Fatalf("no backups kinds %q", kinds(raws))
	}
}

func TestReadNewMissingDirs(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "messages")
	os.WriteFile(live, []byte(fixture(t, "wake")+"\n"), 0o644)
	raws, maxSeq, err := ReadNew(Paths{Live: live, RotatedDir: filepath.Join(dir, "none"), BackupDir: filepath.Join(dir, "none")}, 3, true)
	if err != nil || len(raws) != 1 || maxSeq != 3 {
		t.Fatalf("raws %d maxSeq %d err %v", len(raws), maxSeq, err)
	}
}

func kinds(raws []Raw) string {
	s := ""
	for i, r := range raws {
		if i > 0 {
			s += " "
		}
		s += r.Kind.String()
	}
	return s
}

// cutGz writes a gzipped log that stops partway, as one still being written does.
func cutGz(t *testing.T, path string, lines ...string) {
	t.Helper()
	writeGz(t, path, lines...)
	data, _ := os.ReadFile(path)
	os.WriteFile(path, data[:len(data)-12], 0o644) // no end, no checksum
}

func TestRotatedLogStillBeingWritten(t *testing.T) {
	dir := t.TempDir()
	rot := filepath.Join(dir, "log")
	os.Mkdir(rot, 0o755)
	cutGz(t, filepath.Join(rot, "messages_00000008_20261108202355.gz"), fixture(t, "open"), fixture(t, "turn"), fixture(t, "close"))
	p := Paths{Live: filepath.Join(dir, "messages"), RotatedDir: rot}

	raws, maxSeq, err := ReadNew(p, 7, false)
	if !errors.Is(err, ErrBusy) || maxSeq != 7 || raws != nil {
		t.Fatalf("err %v maxSeq %d raws %d: want ErrBusy and nothing read", err, maxSeq, len(raws))
	}

	// The same cut-off log an hour later is broken, not busy: keep what can be read.
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(rot, "messages_00000008_20261108202355.gz"), old, old)
	raws, maxSeq, err = ReadNew(p, 7, false)
	if err != nil || maxSeq != 8 || len(raws) == 0 {
		t.Fatalf("err %v maxSeq %d raws %d", err, maxSeq, len(raws))
	}
}

func TestRotationDuringRead(t *testing.T) {
	dir := t.TempDir()
	rot := filepath.Join(dir, "log")
	os.Mkdir(rot, 0o755)
	live := filepath.Join(dir, "messages")
	os.WriteFile(live, []byte(fixture(t, "open")+"\n"+fixture(t, "turn")+"\n"), 0o644)
	// The Kindle rotates between the two reads: the live log's lines move to a new gzipped log
	// and the live log starts again.
	betweenReads = func() {
		data, _ := os.ReadFile(live)
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		writeGz(t, filepath.Join(rot, "messages_00000008_20261108202355.gz"), append(lines, fixture(t, "close"))...)
		os.WriteFile(live, []byte(fixture(t, "sleep")+"\n"), 0o644)
	}
	defer func() { betweenReads = func() {} }()

	raws, _, err := ReadNew(Paths{Live: live, RotatedDir: rot}, 7, false)
	got := map[string]bool{}
	for _, r := range raws {
		got[r.Kind.String()] = true
	}
	if err != nil || !got["open"] || !got["turn"] || !got["close"] {
		t.Fatalf("err %v kinds %q: the lines that moved to the new log were lost", err, kinds(raws))
	}
}

func TestRotationCounterRestarted(t *testing.T) {
	dir := t.TempDir()
	rot, bak := filepath.Join(dir, "log"), filepath.Join(dir, "backup")
	os.Mkdir(rot, 0o755)
	os.Mkdir(bak, 0o755)
	writeGz(t, filepath.Join(rot, "messages_00000001_20261108202355.gz"), fixture(t, "open"))
	writeGz(t, filepath.Join(bak, "log_backup_261108191925.txt.gz"), fixture(t, "sleep"))
	raws, maxSeq, err := ReadNew(Paths{Live: filepath.Join(dir, "messages"), RotatedDir: rot, BackupDir: bak}, 50, false)
	if err != nil || maxSeq != 1 || kinds(raws) != "sleep open" {
		t.Fatalf("err %v maxSeq %d kinds %q: after a restart of the numbers, read everything", err, maxSeq, kinds(raws))
	}
}

func TestBackupsNeedTheStorage(t *testing.T) {
	dir := t.TempDir()
	bak := filepath.Join(dir, "backup")
	os.Mkdir(bak, 0o755)
	writeGz(t, filepath.Join(bak, "log_backup_261107191925.txt.gz"), fixture(t, "wake"))
	writeGz(t, filepath.Join(bak, "log_backup_261108191925.txt.gz"), fixture(t, "sleep"))
	p := Paths{Live: filepath.Join(dir, "messages"), RotatedDir: filepath.Join(dir, "log"), BackupDir: bak}

	p.Away = func() bool { return true }
	if raws, _, err := ReadNew(p, 0, true); !errors.Is(err, ErrAway) || raws != nil {
		t.Fatalf("err %v raws %d: want ErrAway", err, len(raws))
	}
	calls := 0
	p.Away = func() bool { calls++; return calls > 1 } // unplugged after the first backup
	if _, _, err := ReadNew(p, 0, true); !errors.Is(err, ErrAway) {
		t.Fatalf("err %v: want ErrAway", err)
	}
}

// stamped gives a fixture line another syslog time.
func stamped(t *testing.T, name, stamp string) string { return stamp + fixture(t, name)[13:] }

func TestOverlappingBackups(t *testing.T) {
	// Each daily backup holds the last two weeks or so: an older one is read only up to where
	// the next one starts.
	dir := t.TempDir()
	bak := filepath.Join(dir, "backup")
	os.Mkdir(bak, 0o755)
	writeGz(t, filepath.Join(bak, "log_backup_261103000000.txt.gz"),
		stamped(t, "wake", "261101:100000"), stamped(t, "open", "261103:100000")) // the open is in the next one too
	newer := filepath.Join(bak, "log_backup_261105000000.txt.gz")
	writeGz(t, newer, stamped(t, "sleep", "261102:100000"), stamped(t, "key", "261104:100000"))
	p := Paths{Live: filepath.Join(dir, "messages"), RotatedDir: filepath.Join(dir, "log"), BackupDir: bak}

	raws, _, err := ReadNew(p, 0, true)
	if err != nil || kinds(raws) != "wake sleep key" {
		t.Fatalf("err %v kinds %q", err, kinds(raws))
	}

	// A newer backup that's cut off can't stand in for the older one's lines.
	cutGz(t, newer, stamped(t, "sleep", "261102:100000"), stamped(t, "key", "261104:100000"))
	old := time.Now().Add(-time.Hour)
	os.Chtimes(newer, old, old)
	raws, _, err = ReadNew(p, 0, true)
	if err != nil || !strings.HasPrefix(kinds(raws), "wake open") {
		t.Fatalf("err %v kinds %q: the older backup must be read whole", err, kinds(raws))
	}
}
