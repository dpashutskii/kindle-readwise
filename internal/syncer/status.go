package syncer

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dpashutskii/kindle-readwise/internal/state"
)

// writeStatus writes status.txt on the Kindle's USB storage, for "Readwise: sync now" to show
// and for a look from a computer.
func writeStatus(path string, st *state.State, res Result, now time.Time) error {
	local := func(t time.Time) string { return t.Add(st.Offset).UTC().Format("2006-01-02 15:04") }
	sent := 0
	for _, s := range st.Sent {
		if now.Sub(s.SentAt) < 24*time.Hour {
			sent++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "kindle-readwise\n\nLast sync: %s\nSent in the last 24 hours: %d\nWaiting: %d\n", local(now), sent, len(st.Queue))
	if st.LastError != "" {
		fmt.Fprintf(&b, "Last error: %s\n", st.LastError)
	}
	if len(res.Lines) > 0 {
		b.WriteString("\nThis sync:\n")
		for _, l := range res.Lines {
			b.WriteString("  " + l + "\n")
		}
	}
	if len(st.Failed) > 0 {
		b.WriteString("\nRecent problems:\n")
		from := max(0, len(st.Failed)-10)
		for _, f := range st.Failed[from:] {
			b.WriteString("  " + f + "\n")
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
