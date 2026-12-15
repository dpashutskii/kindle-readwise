package matching

import (
	"slices"
	"testing"

	"github.com/dpashutskii/kindle-readwise/internal/catalog"
	"github.com/dpashutskii/kindle-readwise/internal/readwise"
)

var lib = []readwise.Book{
	{ID: 1, Title: "Test Book", Author: "Jane Austen", ASIN: "0000000001"},
	{ID: 2, Title: "Other Book: A Subtitle", Author: "Herman Melville", ASIN: "B0TESTBOOK2"},
	{ID: 3, Title: "Two Editions", Author: "Jane Doe"},
	{ID: 4, Title: "Two Editions (Anniversary Edition)", Author: "Jane Doe"},
	{ID: 5, Title: "Тихий дом", Author: "Анна Петрова"},
	{ID: 6, Title: "Тихий дом", Author: "Другой Автор"},
}

func ebook(key, title string, authors ...string) catalog.Book {
	return catalog.Book{Key: key, Type: "EBOK", Title: title, Authors: authors}
}

func TestFindByLink(t *testing.T) {
	id, how, _ := Find(ebook("B0TESTBOOK3", "Two Editions", "Doe, Jane"), lib, map[string]int{"B0TESTBOOK3": 4})
	if id != 4 || how != "link" {
		t.Fatalf("got %d %q", id, how)
	}
}

func TestFindByASIN(t *testing.T) {
	id, how, _ := Find(ebook("B0TESTBOOK2", "Something else entirely"), lib, nil)
	if id != 2 || how != "asin" {
		t.Fatalf("got %d %q", id, how)
	}
}

func TestFindByTitleAuthor(t *testing.T) {
	id, how, _ := Find(ebook("B003TESTXX", "Test Book", "Austen, Jane"), lib, nil)
	if id != 1 || how != "title" {
		t.Fatalf("got %d %q", id, how)
	}
	id, _, _ = Find(ebook("B003TESTXY", "Other Book", "Melville, Herman"), lib, nil)
	if id != 2 {
		t.Fatalf("subtitle: got %d", id)
	}
	id, _, _ = Find(ebook("B003TESTXZ", "Test Book", "Someone Else"), lib, nil)
	if id != 0 {
		t.Fatalf("other author: got %d", id)
	}
}

func TestFindAmbiguous(t *testing.T) {
	id, how, candidates := Find(ebook("B0TESTBOOK3", "Two Editions", "Doe, Jane"), lib, nil)
	ids := []int{}
	for _, c := range candidates {
		ids = append(ids, c.ID)
	}
	if id != 0 || how != "" || !slices.Equal(ids, []int{3, 4}) {
		t.Fatalf("got %d %q %v", id, how, ids)
	}
}

func TestFindCyrillic(t *testing.T) {
	doc := catalog.Book{Key: "TESTDOCKEY000000000000000000TEST", Type: "PDOC", Title: "Тихий дом", Authors: []string{"Анна Петрова"}}
	id, how, _ := Find(doc, lib, nil)
	if id != 5 || how != "title" {
		t.Fatalf("got %d %q", id, how)
	}
	if id, _, _ := Find(catalog.Book{Key: "X", Type: "PDOC", Title: "Воля"}, lib, nil); id != 0 {
		t.Fatalf("different title matched %d", id)
	}
}

func TestPersonalDocumentKeyIsNotAnASIN(t *testing.T) {
	library := []readwise.Book{{ID: 9, Title: "Unrelated", ASIN: "TESTDOCKEY000000000000000000TEST"}}
	doc := catalog.Book{Key: "TESTDOCKEY000000000000000000TEST", Type: "PDOC", Title: "Тихий дом"}
	if id, _, _ := Find(doc, library, nil); id != 0 {
		t.Fatalf("matched %d by a personal document's key", id)
	}
}

func TestNormaliseTitle(t *testing.T) {
	for in, want := range map[string]string{
		"The Quiet House: Stories From Home":      "quiet house",
		"Test Book (Kindle Edition) [Unabridged]": "test book",
		"Pilgrim's Progress":                      "pilgrim s progress",
		"Café & Bar":                              "cafe and bar",
		"Тихий дом":                               "тихии дом",
	} {
		if got := NormaliseTitle(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestSurnames(t *testing.T) {
	for in, want := range map[string][]string{
		"Austen, Jane":              {"austen"},
		"Jane Austen":               {"austen"},
		"Jane Austen; Mary Shelley": {"austen", "shelley"},
		"Herman Melville, Jr.":      {"melville"},
	} {
		got := []string{}
		for s := range Surnames(in) {
			got = append(got, s)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", in, got, want)
		}
	}
}
