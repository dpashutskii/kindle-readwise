// Package matching finds a Kindle book in the Readwise library.
//
// Same order as the audiobook sync (audiobookshelf-readwise): a manual link, then the ASIN, then
// title and author. Each step stops at one hit; more than one hit stops the search and returns
// them as candidates, because guessing could put reading on the wrong book.
package matching

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/dpashutskii/kindle-readwise/internal/catalog"
	"github.com/dpashutskii/kindle-readwise/internal/readwise"
)

var (
	trailingGroup = regexp.MustCompile(`\s*[(\[][^()\[\]]*[)\]]\s*$`)
	nonAlnum      = regexp.MustCompile(`[^\p{L}\p{N}]+`) // keeps Cyrillic, Greek, Japanese letters
	idJunk        = regexp.MustCompile(`[\s-]`)
	articles      = []string{"the ", "a ", "an "}
	fold          = cases.Fold()
)

func plain(s string) string {
	s = norm.NFKD.String(fold.String(s))
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
	s = strings.ReplaceAll(s, "&", " and ")
	return strings.TrimSpace(nonAlnum.ReplaceAllString(s, " "))
}

// NormaliseTitle drops case, accents, punctuation, a subtitle, trailing bracketed notes such as
// "(Kindle Edition)" and a leading article.
func NormaliseTitle(title string) string {
	// NFKC first, so full-width brackets and colons cut like ASCII ones
	text := strings.TrimSpace(fold.String(norm.NFKC.String(title)))
	for {
		stripped := trailingGroup.ReplaceAllString(text, "")
		if stripped == text {
			break
		}
		text = stripped
	}
	text, _, _ = strings.Cut(text, ":")
	text = plain(text)
	for _, a := range articles {
		if strings.HasPrefix(text, a) {
			return text[len(a):]
		}
	}
	return text
}

// Surnames returns the last name of each author, reading "Last, First" and "First Last" alike;
// several authors are separated by ";".
func Surnames(author string) map[string]bool {
	out := map[string]bool{}
	for _, group := range strings.Split(author, ";") {
		var parts []string
		for _, p := range strings.Split(group, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) == 2 && len(strings.Fields(parts[1])) == 1 {
			parts = parts[:1] // "Last, First"
		}
		for _, p := range parts {
			if words := strings.Fields(plain(p)); len(words) > 0 {
				out[words[len(words)-1]] = true
			}
		}
	}
	return out
}

func normaliseID(s string) string { return strings.ToUpper(idJunk.ReplaceAllString(s, "")) }

// Find returns the Readwise book for a Kindle book and how it was found ("link", "asin" or
// "title"). With more than one match it returns no book and the candidates; with none, neither.
func Find(b catalog.Book, lib []readwise.Book, links map[string]int) (int, string, []readwise.Book) {
	if id, ok := links[b.Key]; ok {
		return id, "link", nil
	}

	// Only Amazon books have an ASIN for an id; a personal document's id is the Kindle's own.
	if b.Type == "EBOK" {
		if wanted := normaliseID(b.Key); wanted != "" {
			var hits []readwise.Book
			for _, rb := range lib {
				if normaliseID(rb.ASIN) == wanted {
					hits = append(hits, rb)
				}
			}
			if id, candidates, done := settle(hits); done {
				return id, how(id, "asin"), candidates
			}
		}
	}

	title := NormaliseTitle(b.Title)
	if title == "" {
		return 0, "", nil
	}
	wanted := map[string]bool{}
	for _, a := range b.Authors {
		for s := range Surnames(a) {
			wanted[s] = true
		}
	}
	var hits []readwise.Book
	for _, rb := range lib {
		if NormaliseTitle(rb.Title) != title {
			continue
		}
		if len(wanted) == 0 || shares(wanted, Surnames(rb.Author)) {
			hits = append(hits, rb)
		}
	}
	if id, candidates, done := settle(hits); done {
		return id, how(id, "title"), candidates
	}
	return 0, "", nil
}

// settle: one hit is the answer, several are candidates, none means keep looking.
func settle(hits []readwise.Book) (int, []readwise.Book, bool) {
	switch len(hits) {
	case 0:
		return 0, nil, false
	case 1:
		return hits[0].ID, nil, true
	default:
		return 0, hits, true
	}
}

func how(id int, step string) string {
	if id == 0 {
		return ""
	}
	return step
}

func shares(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}
