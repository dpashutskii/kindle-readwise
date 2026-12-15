package device

import "strings"

// ASCII keeps what eips's font can draw: arrows and dashes become ASCII, other letters "?".
func ASCII(s string) string {
	s = strings.NewReplacer("→", "->", "–", "-", "—", "-").Replace(s)
	var b strings.Builder
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		} else {
			b.WriteRune('?')
		}
	}
	return b.String()
}

// Wrap splits s into lines of at most n bytes, at spaces where it can.
func Wrap(s string, n int) []string {
	var out []string
	for len(s) > n {
		cut := strings.LastIndex(s[:n+1], " ")
		if cut <= 0 {
			cut = n
		}
		out = append(out, strings.TrimRight(s[:cut], " "))
		s = strings.TrimLeft(s[cut:], " ")
	}
	return append(out, s)
}

// EventName finds which of names a lipc-wait-event line reports, wherever it is in the line:
// with -m its format differs from a single wait's. "" when none.
func EventName(line string, names []string) string {
	for _, f := range strings.Fields(line) {
		for _, n := range names {
			if f == n {
				return n
			}
		}
	}
	return ""
}
