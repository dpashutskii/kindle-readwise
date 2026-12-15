package klog

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Paths are where the Kindle keeps its log: the live file, the rotated copies (gzipped, with a
// sequence number) and the daily backups on the USB storage. An empty BackupDir means don't read
// backups: the USB storage may not be there.
type Paths struct {
	Live       string // /var/log/messages
	RotatedDir string // /var/local/log
	BackupDir  string // /mnt/us/system/logbackup

	// Away says the USB storage has gone (plugged into a computer): nil means never. Asked
	// before the backups and before each backup file.
	Away func() bool
}

var rotatedRe = regexp.MustCompile(`^messages_(\d+)_\d+\.gz$`)

// ReadNew reads the live log, then the rotated logs newer than rotatedSeq, and returns their
// events and the newest rotated sequence number read. On the first run, when rotated logs were
// removed before they were read, or when their numbers started again, it reads the backups too.
// The live log's last line is left out when it doesn't end in a newline yet. ErrBusy means a
// rotated log is still being written; nothing was read.
//
// The live log goes first: if the Kindle rotates it meanwhile, its lines are in a rotated log
// listed afterwards, and the copies read twice are dropped by Resolve.
func ReadNew(p Paths, rotatedSeq int, firstRun bool) (raws []Raw, maxSeq int, err error) {
	live, err := readFile(p.Live, false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, rotatedSeq, err
	}
	betweenReads()

	type rotated struct {
		seq  int
		path string
	}
	var files []rotated
	entries, err := os.ReadDir(p.RotatedDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, rotatedSeq, err
	}
	minSeq, maxOnDisk := 0, 0
	for _, e := range entries {
		m := rotatedRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		seq, _ := strconv.Atoi(m[1])
		if minSeq == 0 || seq < minSeq {
			minSeq = seq
		}
		maxOnDisk = max(maxOnDisk, seq)
		files = append(files, rotated{seq, filepath.Join(p.RotatedDir, e.Name())})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].seq < files[j].seq })

	from := rotatedSeq
	restarted := len(files) > 0 && maxOnDisk < rotatedSeq // after a reset of the Kindle, say
	if restarted {
		from = 0
	}
	missed := restarted || minSeq > from+1
	if (firstRun || missed) && p.BackupDir != "" {
		away := func() bool { return p.Away != nil && p.Away() }
		if away() {
			return nil, rotatedSeq, ErrAway // with the storage gone they'd look like none
		}
		backups, _ := filepath.Glob(filepath.Join(p.BackupDir, "log_backup_*.txt.gz"))
		sort.Strings(backups)
		// Each daily backup holds about the last two weeks, so they overlap a lot. Newest first:
		// an older one is read only up to where the next whole one starts.
		parts := make([][]Raw, len(backups))
		cutoff := ""
		for i := len(backups) - 1; i >= 0; i-- {
			if away() {
				return nil, rotatedSeq, ErrAway
			}
			got, first, whole, err := readLog(backups[i], true, cutoff)
			if err != nil {
				return nil, rotatedSeq, err
			}
			parts[i] = got
			if whole && first != "" && (cutoff == "" || first < cutoff) {
				cutoff = first
			}
		}
		for _, part := range parts {
			raws = append(raws, part...)
		}
	}
	maxSeq = from
	for _, f := range files {
		if f.seq <= from {
			continue
		}
		got, err := readFile(f.path, true)
		if err != nil {
			return nil, rotatedSeq, err
		}
		raws = append(raws, got...)
		maxSeq = max(maxSeq, f.seq)
	}
	return append(raws, live...), maxSeq, nil
}

// busyFor is how long a gzipped log that doesn't end properly counts as still being written.
// After that it's a broken copy, and what can be read of it is kept.
const busyFor = 2 * time.Minute

func readFile(path string, complete bool) ([]Raw, error) {
	raws, _, _, err := readLog(path, complete, "")
	return raws, err
}

// readLog reads a log. With stopAfter set (a syslog stamp), it stops at the first line stamped
// later: lines are in time order. It returns the events, the first line's stamp, and whether the
// file was whole as far as it was read.
func readLog(path string, complete bool, stopAfter string) (raws []Raw, first string, whole bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", false, err
	}
	defer f.Close()
	var r io.Reader = f
	gz := strings.HasSuffix(path, ".gz")
	if gz {
		zr, err := gzip.NewReader(f)
		if err != nil {
			raws, err := unfinished(f, nil)
			return raws, "", false, err
		}
		defer zr.Close()
		r = zr
	}
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadString('\n')
		if stamp, ok := stampOf(line); ok {
			if first == "" {
				first = stamp
			}
			if stopAfter != "" && stamp > stopAfter {
				return raws, first, true, nil
			}
		}
		if err == io.EOF {
			// A last line without a newline: a gzipped log is finished, the live one may not be.
			if line != "" && complete {
				if raw, ok := ParseLine(line); ok {
					raws = append(raws, raw)
				}
			}
			return raws, first, true, nil
		}
		if err != nil {
			if gz {
				raws, err := unfinished(f, raws) // the cut-off last line is never parsed
				return raws, first, false, err
			}
			return raws, first, false, nil
		}
		if raw, ok := ParseLine(strings.TrimRight(line, "\r\n")); ok {
			raws = append(raws, raw)
		}
	}
}

// stampOf is the syslog stamp a line starts with, YYMMDD:HHMMSS: in this form, a later time
// sorts later.
func stampOf(line string) (string, bool) {
	if len(line) < 13 || line[6] != ':' {
		return "", false
	}
	for i := range 13 {
		if i != 6 && (line[i] < '0' || line[i] > '9') {
			return "", false
		}
	}
	return line[:13], true
}

// unfinished handles a gzipped log that stops partway: busy if it was written to just now,
// otherwise broken, keeping the lines read.
func unfinished(f *os.File, raws []Raw) ([]Raw, error) {
	if st, err := f.Stat(); err == nil && time.Since(st.ModTime()) < busyFor {
		return nil, ErrBusy
	}
	return raws, nil
}

// ErrBusy means a rotated log is still being written: try again in a moment.
var ErrBusy = errors.New("the Kindle is writing its log, try again")

// ErrAway means the backups are needed but the USB storage went away: try again later.
var ErrAway = errors.New("the Kindle's storage is plugged into a computer, will try again")

// betweenReads runs after the live log is read and before the rotated logs are listed (tests).
var betweenReads = func() {}
