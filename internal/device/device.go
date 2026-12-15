//go:build linux

// Package device is the Kindle itself: its Wi-Fi, its events and its screen, through the lipc
// and eips programs that come with it.
package device

import (
	"bufio"
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// WifiConnected says whether the Kindle is on Wi-Fi. It never turns Wi-Fi on.
func WifiConnected() bool {
	out, err := exec.Command("lipc-get-prop", "com.lab126.wifid", "cmState").Output()
	return err == nil && strings.TrimSpace(string(out)) == "CONNECTED"
}

// Events sends the names of the Kindle's sleep, wake and USB storage events as they happen.
func Events(ctx context.Context) (<-chan string, error) {
	if _, err := exec.LookPath("lipc-wait-event"); err != nil {
		return nil, err
	}
	ch := make(chan string, 16)
	go listen(ctx, ch, "com.lab126.powerd", "goingToScreenSaver,outOfScreenSaver")
	go listen(ctx, ch, "com.lab126.volumd", "userstoreIsLikelyToUnMount,userstoreUnAvailable,userstoreAvailable")
	return ch, nil
}

// listen keeps a lipc-wait-event running for one publisher. With -m it reports every event; if
// it ends anyway, it's started again, slower when it keeps failing straight away.
func listen(ctx context.Context, ch chan<- string, publisher, events string) {
	names := strings.Split(events, ",")
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		cmd := exec.CommandContext(ctx, "lipc-wait-event", "-m", publisher, events)
		out, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			sc := bufio.NewScanner(out)
			for sc.Scan() {
				if name := EventName(sc.Text(), names); name != "" {
					select {
					case ch <- name:
					case <-ctx.Done():
					}
				}
			}
			cmd.Wait()
		}
		if time.Since(started) > 10*time.Second {
			backoff = time.Second
		} else if backoff < time.Minute {
			backoff *= 2
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
		}
	}
}

// Show writes text on the screen with eips, over whatever is there, best effort.
func Show(text string) {
	row := 2
	for _, line := range strings.Split(text, "\n") {
		for _, part := range Wrap(ASCII(line), 46) {
			if row > 40 {
				return
			}
			exec.Command("eips", "1", strconv.Itoa(row), part).Run()
			row++
		}
	}
}
