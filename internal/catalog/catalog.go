// Package catalog reads book titles, authors and reading progress from the Kindle's own
// catalog (/var/local/cc.db) with the sqlite3 program that comes with the Kindle.
package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Book is a book on the Kindle, as its catalog lists it.
type Book struct {
	Key        string
	Type       string // EBOK for Amazon books, PDOC for personal documents
	Title      string
	Authors    []string  // as the Kindle shows them, often "Last, First"
	Percent    float64   // 0-100, as of LastAccess; -1 when unknown
	LastAccess time.Time // the Kindle sets it when the book is closed, to the second
}

// Only ids like these go into the query; the logs are the Kindle's, but quoting is the catalog's
// to get right, not the log's.
var safeKey = regexp.MustCompile(`^[A-Za-z0-9*_-]{1,64}$`)

const sep = "\x1f"

// Load returns the books with the given ids that are on the Kindle (rows with a file), by id.
// When a book has more than one such row, the latest accessed wins.
func Load(sqlite, db string, keys []string) (map[string]Book, error) {
	books := map[string]Book{}
	var quoted []string
	for _, k := range keys {
		if safeKey.MatchString(k) {
			quoted = append(quoted, "'"+k+"'")
		}
	}
	if len(quoted) == 0 {
		return books, nil
	}
	query := ".timeout 5000\n" +
		"select p_cdeKey, ifnull(p_cdeType,''), " +
		"replace(replace(ifnull(p_titles_0_nominal,''), char(10), ' '), char(13), ' '), " +
		"replace(replace(ifnull(j_credits,''), char(10), ' '), char(13), ' '), " +
		"ifnull(p_percentFinished, -1), ifnull(p_lastAccess, 0) " +
		"from Entries where p_location is not null and p_cdeKey in (" + strings.Join(quoted, ",") + ");\n"

	cmd := exec.Command(sqlite, "-batch", "-noheader", "-separator", sep, db)
	cmd.Stdin = strings.NewReader(query)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("reading the Kindle catalog: %v: %s", err, strings.TrimSpace(stderr.String()))
	}

	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(line, sep)
		if len(f) != 6 {
			continue
		}
		percent, err := strconv.ParseFloat(f[4], 64)
		if err != nil {
			percent = -1
		}
		seconds, _ := strconv.ParseInt(f[5], 10, 64)
		b := Book{Key: f[0], Type: f[1], Title: strings.TrimSpace(f[2]), Authors: authors(f[3]), Percent: percent}
		if seconds > 0 {
			b.LastAccess = time.Unix(seconds, 0)
		}
		if old, ok := books[b.Key]; ok && !b.LastAccess.After(old.LastAccess) {
			continue
		}
		books[b.Key] = b
	}
	return books, nil
}

// authors reads the j_credits column: a JSON list of names with a kind. Authors come first; with
// none marked, everyone listed counts.
func authors(credits string) []string {
	var list []struct {
		Name struct {
			Display string `json:"display"`
		} `json:"name"`
		Kind string `json:"kind"`
	}
	if json.Unmarshal([]byte(credits), &list) != nil {
		return nil
	}
	var marked, all []string
	for _, c := range list {
		name := strings.TrimSpace(c.Name.Display)
		if name == "" {
			continue
		}
		all = append(all, name)
		if c.Kind == "Author" {
			marked = append(marked, name)
		}
	}
	if len(marked) > 0 {
		return marked
	}
	return all
}
