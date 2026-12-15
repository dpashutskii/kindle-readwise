package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/config"
	"github.com/dpashutskii/kindle-readwise/internal/device"
	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/readwise"
	"github.com/dpashutskii/kindle-readwise/internal/state"
	"github.com/dpashutskii/kindle-readwise/internal/syncer"
)

// Where things live on the Kindle. The program and its state are on the Kindle's own storage;
// settings, status and the dry run are on the USB storage, where they can be seen from a computer.
const (
	releaseDir = "/mnt/us/extensions/kindle-readwise"
	stateDir   = "/var/local/kindle-readwise"
)

type options struct {
	logs       klog.Paths
	db, sqlite string
	state      string
	config     string
	noReadwise bool
	show       bool
}

func parseOptions(name string, args []string, errOut io.Writer) (options, error) {
	o := options{}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	logs := fs.String("logs", "", "a folder with messages and messages_*.gz (default: the Kindle's)")
	backups := fs.String("backups", "", "a folder with log_backup_*.txt.gz (default: the Kindle's, or --logs)")
	fs.StringVar(&o.db, "db", "/var/local/cc.db", "the Kindle's catalog")
	fs.StringVar(&o.state, "state", filepath.Join(stateDir, "state.json"), "the state file")
	fs.StringVar(&o.config, "config", filepath.Join(releaseDir, "config.txt"), "the settings file")
	fs.BoolVar(&o.noReadwise, "no-readwise", false, "don't ask Readwise (dry run only)")
	fs.BoolVar(&o.show, "show", false, "also show the result on the Kindle's screen")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.logs = klog.Paths{Live: "/var/log/messages", RotatedDir: "/var/local/log", BackupDir: "/mnt/us/system/logbackup"}
	if *logs != "" {
		o.logs = klog.Paths{Live: filepath.Join(*logs, "messages"), RotatedDir: *logs, BackupDir: *logs}
	}
	if *backups != "" {
		o.logs.BackupDir = *backups
	}
	o.sqlite = "/usr/bin/sqlite3"
	if _, err := os.Stat(o.sqlite); err != nil {
		if p, err := exec.LookPath("sqlite3"); err == nil {
			o.sqlite = p
		}
	}
	return o, nil
}

func readConfig(path string) (config.Config, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config.Config{Links: map[string]int{}}, fmt.Errorf("no %s yet: copy config.example.txt to config.txt and add your Readwise token", filepath.Base(path))
	}
	if err != nil {
		return config.Config{}, err
	}
	defer f.Close()
	return config.Parse(f)
}

func newClient(cfg config.Config) *readwise.Client {
	return &readwise.Client{
		Base:      readwise.DefaultBase,
		Token:     cfg.Token,
		HTTP:      &http.Client{Timeout: 20 * time.Second},
		UserAgent: "kindle-readwise/" + version,
	}
}

// deps builds what a pass needs from the options and settings.
func deps(o options, cfg config.Config) syncer.Deps {
	d := syncer.Deps{
		Logs:       o.logs,
		DB:         o.db,
		Sqlite:     o.sqlite,
		StatePath:  o.state,
		StatusPath: filepath.Join(filepath.Dir(o.config), "status.txt"),
		Config:     cfg,
		Online:     online,
		Now:        time.Now,
	}
	if !o.noReadwise {
		d.RW = newClient(cfg)
	}
	return d
}

// runPass is "sync" (send) and "dry-run" (don't).
func runPass(name string, args []string, out, errOut io.Writer, send bool) int {
	o, err := parseOptions(name, args, errOut)
	if err != nil {
		return 2
	}
	if send && o.noReadwise {
		fmt.Fprintln(errOut, "--no-readwise is for dry runs only")
		return 2
	}
	cfg, err := readConfig(o.config)
	if err == nil && cfg.Token == "" && !o.noReadwise {
		err = fmt.Errorf("%s has no token yet", filepath.Base(o.config))
	}
	if err != nil && !o.noReadwise {
		return fail(o, errOut, err)
	}
	if err := os.MkdirAll(filepath.Dir(o.state), 0o755); err != nil {
		return fail(o, errOut, err)
	}

	if send {
		unlock, err := syncer.Lock(filepath.Join(filepath.Dir(o.state), "lock"), 30*time.Second)
		if err != nil {
			return fail(o, errOut, err)
		}
		defer unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := syncer.Pass(ctx, deps(o, cfg), send)
	if err != nil {
		return fail(o, errOut, err)
	}

	report := summary(res, send)
	for _, l := range res.Lines {
		report += "\n" + l
	}
	fmt.Fprintln(out, report)
	if !send && o.config != "" {
		// On the Kindle the dry run is read from a computer: keep it next to the settings.
		if dir := filepath.Dir(o.config); dirExists(dir) {
			os.WriteFile(filepath.Join(dir, "dry-run.txt"), []byte(report+"\n"), 0o644)
		}
	}
	if o.show {
		show(report)
	}
	return 0
}

func summary(res syncer.Result, send bool) string {
	if !send {
		if res.Waiting == 0 && res.Already == 0 {
			return "Nothing to send."
		}
		return fmt.Sprintf("Dry run, nothing was sent. Sittings found: %d.", res.Waiting)
	}
	if res.Sent+res.Already+res.Waiting == 0 {
		return "Nothing new to send."
	}
	return fmt.Sprintf("Sent %d, already in Readwise %d, waiting %d.", res.Sent, res.Already, res.Waiting)
}

func fail(o options, errOut io.Writer, err error) int {
	fmt.Fprintln(errOut, "kindle-readwise:", err)
	if o.show {
		show("Readwise: " + err.Error())
	}
	return 1
}

func dirExists(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func runStatus(args []string, out, errOut io.Writer) int {
	o, err := parseOptions("status", args, errOut)
	if err != nil {
		return 2
	}
	st, err := state.Load(o.state)
	if err != nil {
		fmt.Fprintln(errOut, "kindle-readwise:", err)
		return 1
	}
	local := func(t time.Time) string { return t.Add(st.Offset).UTC().Format("2006-01-02 15:04") }
	var b strings.Builder
	if st.LastSync.IsZero() {
		b.WriteString("Last sync: never\n")
	} else {
		fmt.Fprintf(&b, "Last sync: %s\n", local(st.LastSync))
	}
	fmt.Fprintf(&b, "Sent so far: %d\nWaiting: %d\n", len(st.Sent), len(st.Queue))
	for _, q := range st.Queue {
		title := q.Title
		if title == "" {
			title = q.Sitting.Key
		}
		fmt.Fprintf(&b, "  %s %s: %s\n", local(q.Sitting.Start), title, q.Note)
	}
	if st.LastError != "" {
		fmt.Fprintf(&b, "Last error: %s\n", st.LastError)
	}
	for _, f := range st.Failed[max(0, len(st.Failed)-10):] {
		fmt.Fprintf(&b, "  %s\n", f)
	}
	fmt.Fprint(out, b.String())
	return 0
}

// online and show are the Kindle's Wi-Fi and screen; off a Kindle, always online and no screen.
var (
	online = device.WifiConnected
	show   = device.Show
)
