package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/config"
	"github.com/dpashutskii/kindle-readwise/internal/device"
	"github.com/dpashutskii/kindle-readwise/internal/klog"
	"github.com/dpashutskii/kindle-readwise/internal/syncer"
)

const (
	afterSleep  = 3 * time.Second  // let the reader finish writing the close
	sleepBudget = 45 * time.Second // the Kindle suspends about 60 s after the screensaver
	wifiCheck   = 5 * time.Second
	wifiChecks  = 12 // a minute
	otherBudget = 60 * time.Second
	maxLogBytes = 256 << 10
)

// watcher reacts to the Kindle's events. Its parts are functions so the loop can be tested.
type watcher struct {
	pass         func(ctx context.Context, userstore func() bool) (waiting int, err error)
	online       func() bool
	wait         func(time.Duration)
	reloadConfig func()
	userstore    atomic.Bool
	waiting      int
}

func (w *watcher) run(ctx context.Context, events <-chan string) {
	// The USB storage events count the moment they arrive, even while a pass or a wait is
	// running: a pass asks right before it touches the storage. The rest are handled in order.
	queue := make(chan string, 64)
	go func() {
		defer close(queue)
		for {
			select {
			case name, ok := <-events:
				if !ok {
					return
				}
				switch name {
				case "userstoreIsLikelyToUnMount", "userstoreUnAvailable":
					w.userstore.Store(false)
				case "userstoreAvailable":
					w.userstore.Store(true)
				}
				select {
				case queue <- name:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	w.runPass(ctx, otherBudget)
	for name := range queue {
		switch name {
		case "goingToScreenSaver":
			w.wait(afterSleep)
			w.runPass(ctx, sleepBudget)
		case "outOfScreenSaver":
			if w.waiting == 0 {
				continue
			}
			for range wifiChecks {
				if w.online() {
					w.runPass(ctx, otherBudget)
					break
				}
				w.wait(wifiCheck)
			}
		case "userstoreAvailable":
			w.reloadConfig()
		}
	}
}

func (w *watcher) runPass(ctx context.Context, budget time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	waiting, err := w.pass(ctx, w.userstore.Load)
	if errors.Is(err, klog.ErrBusy) { // the log was rotating just then
		w.wait(afterSleep)
		waiting, err = w.pass(ctx, w.userstore.Load)
	}
	if err == nil {
		w.waiting = waiting
	}
}

// runWatch is the background job the Kindle starts.
func runWatch(args []string, out, errOut io.Writer) int {
	o, err := parseOptions("watch", args, errOut)
	if err != nil {
		return 2
	}
	if err := os.MkdirAll(filepath.Dir(o.state), 0o755); err != nil {
		fmt.Fprintln(errOut, "kindle-readwise:", err)
		return 1
	}
	logf := logger(filepath.Join(filepath.Dir(o.state), "watch.log"))
	logf("started, version %s", version)

	var mu sync.Mutex
	var cfg config.Config
	var cfgErr error
	reload := func() {
		c, err := readConfig(o.config)
		mu.Lock()
		cfg, cfgErr = c, err
		mu.Unlock()
		if err != nil {
			logf("settings: %v", err)
		}
	}
	userstore := dirExists(filepath.Dir(o.config))
	if userstore {
		reload()
	}

	ctx := context.Background()
	events, err := device.Events(ctx)
	if err != nil {
		logf("can't listen to the Kindle's events: %v", err)
		fmt.Fprintln(errOut, "kindle-readwise:", err)
		return 1
	}
	w := &watcher{
		pass: func(ctx context.Context, userstore func() bool) (int, error) {
			unlock, err := syncer.Lock(filepath.Join(filepath.Dir(o.state), "lock"), 20*time.Second)
			if err != nil {
				logf("%v", err)
				return 0, err
			}
			defer unlock()
			mu.Lock()
			d := deps(o, cfg)
			if cfgErr != nil || cfg.Token == "" {
				d.RW = nil
			}
			mu.Unlock()
			d.Userstore = userstore
			res, err := syncer.Pass(ctx, d, true)
			if err != nil {
				logf("pass: %v", err)
				return 0, err
			}
			if res.NewSittings+res.Sent+res.Already+res.Skipped > 0 || res.Waiting > 0 {
				logf("%s", summary(res, true))
				for _, l := range res.Lines {
					logf("  %s", l)
				}
			}
			return res.Waiting, nil
		},
		online:       online,
		wait:         time.Sleep,
		reloadConfig: reload,
	}
	w.userstore.Store(userstore)
	w.run(ctx, events)
	return 0
}

// logger appends timestamped lines to path, keeping one older file when it grows.
func logger(path string) func(format string, args ...any) {
	var mu sync.Mutex
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if st, err := os.Stat(path); err == nil && st.Size() > maxLogBytes {
			os.Rename(path, path+".1")
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		defer f.Close()
		fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format("2006-01-02 15:04:05Z"), fmt.Sprintf(format, args...))
	}
}
