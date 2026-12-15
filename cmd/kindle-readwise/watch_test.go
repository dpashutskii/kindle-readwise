package main

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/klog"
)

type fakeWatch struct {
	passes  []bool // whether the USB storage was there, at the end of each pass
	waits   []time.Duration
	queue   int
	wifi    []bool // answers to online(), in order; then true
	configs int
	errs    []error // what each pass returns, in order; then nil
}

func (f *fakeWatch) watcher() *watcher {
	w := &watcher{
		pass: func(_ context.Context, userstore func() bool) (int, error) {
			f.passes = append(f.passes, userstore())
			if len(f.errs) > 0 {
				err := f.errs[0]
				f.errs = f.errs[1:]
				return 0, err
			}
			return f.queue, nil
		},
		online: func() bool {
			if len(f.wifi) == 0 {
				return true
			}
			up := f.wifi[0]
			f.wifi = f.wifi[1:]
			return up
		},
		wait:         func(d time.Duration) { f.waits = append(f.waits, d) },
		reloadConfig: func() { f.configs++ },
	}
	w.userstore.Store(true)
	return w
}

func feed(events ...string) <-chan string {
	ch := make(chan string, len(events))
	for _, e := range events {
		ch <- e
	}
	close(ch)
	return ch
}

func TestWatchLoop(t *testing.T) {
	f := &fakeWatch{}
	f.watcher().run(context.Background(), feed(
		"goingToScreenSaver",
		"outOfScreenSaver", // nothing waiting: no pass
		"goingToScreenSaver",
		"userstoreAvailable",
		"somethingElse",
	))
	if len(f.passes) != 3 {
		t.Fatalf("passes %v, want the start pass and one per sleep", f.passes)
	}
	if want := []time.Duration{3 * time.Second, 3 * time.Second}; !slices.Equal(f.waits, want) {
		t.Fatalf("waits %v, want %v", f.waits, want)
	}
	if f.configs != 1 {
		t.Fatalf("config read %d times after the storage came back", f.configs)
	}
}

func TestUnmountDuringPass(t *testing.T) {
	events := make(chan string)
	started, release, done := make(chan bool), make(chan bool), make(chan bool)
	var seen []bool
	w := &watcher{
		pass: func(_ context.Context, userstore func() bool) (int, error) {
			if len(seen) == 1 { // the sleep pass: the Kindle is plugged in while it runs
				started <- true
				<-release
			}
			seen = append(seen, userstore())
			return 0, nil
		},
		online:       func() bool { return true },
		wait:         func(time.Duration) {},
		reloadConfig: func() {},
	}
	w.userstore.Store(true)
	go func() { w.run(context.Background(), events); done <- true }()

	events <- "goingToScreenSaver"
	<-started
	events <- "userstoreIsLikelyToUnMount"
	events <- "somethingElse" // taken once the warning above has been handled
	close(release)
	close(events)
	<-done
	if want := []bool{true, false}; !slices.Equal(seen, want) {
		t.Fatalf("storage seen by each pass %v, want %v: the warning must count at once", seen, want)
	}
}

func TestBusyLogRetried(t *testing.T) {
	f := &fakeWatch{errs: []error{nil, fmt.Errorf("reading the Kindle's log: %w", klog.ErrBusy)}}
	f.watcher().run(context.Background(), feed("goingToScreenSaver"))
	if len(f.passes) != 3 {
		t.Fatalf("passes %v: want the start pass, the busy one and one more", f.passes)
	}
	if want := []time.Duration{3 * time.Second, 3 * time.Second}; !slices.Equal(f.waits, want) {
		t.Fatalf("waits %v", f.waits)
	}
}

func TestWakeWithQueueWaitsForWifi(t *testing.T) {
	f := &fakeWatch{queue: 2, wifi: []bool{false, false, true}}
	f.watcher().run(context.Background(), feed("outOfScreenSaver"))
	if len(f.passes) != 2 {
		t.Fatalf("passes %v: want the start pass and one after Wi-Fi", f.passes)
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second}; !slices.Equal(f.waits, want) {
		t.Fatalf("waits %v", f.waits)
	}
}

func TestWakeWithQueueNoWifi(t *testing.T) {
	never := make([]bool, 100)
	f := &fakeWatch{queue: 2, wifi: never}
	f.watcher().run(context.Background(), feed("outOfScreenSaver"))
	if len(f.passes) != 1 || len(f.waits) != 12 {
		t.Fatalf("passes %v waits %d: want no pass after a minute without Wi-Fi", f.passes, len(f.waits))
	}
}

func TestUnplugBeforeStartPass(t *testing.T) {
	f := &fakeWatch{}
	w := f.watcher()
	w.userstore.Store(false)
	w.run(context.Background(), feed("goingToScreenSaver"))
	if want := []bool{false, false}; !slices.Equal(f.passes, want) {
		t.Fatalf("passes %v", f.passes)
	}
}
