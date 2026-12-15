package config

import (
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	c, err := Parse(strings.NewReader("# Readwise\r\ntoken = abc123\nfeed = yes\n\nlink B0TESTBOOK1 = 4321\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Token != "abc123" || !c.Feed || c.Links["B0TESTBOOK1"] != 4321 {
		t.Fatalf("got %+v", c)
	}

	c, err = Parse(strings.NewReader("token = abc123\n"))
	if err != nil || c.Feed || c.Links == nil {
		t.Fatalf("defaults: %+v %v", c, err)
	}
}

func TestParseConfigErrors(t *testing.T) {
	for in, want := range map[string]string{
		"token = a\nthis is junk\n": "line 2",
		"colour = red\n":            "line 1",
		"feed = maybe\n":            "line 1",
		"link B0TESTBOOK1 = abc\n":  "line 1",
		"token = a\nlink = 5\n":     "line 2",
	} {
		_, err := Parse(strings.NewReader(in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: got %v, want %q", in, err, want)
		}
	}
}

func TestParseConfigNeverEchoesToken(t *testing.T) {
	_, err := Parse(strings.NewReader("token secret-value-123\n"))
	if err == nil || strings.Contains(err.Error(), "secret-value-123") {
		t.Fatalf("got %v", err)
	}
}

func TestParseConfigQuotedToken(t *testing.T) {
	for _, in := range []string{`token = "abc123"`, `token = 'abc123'`, `token="abc123"`} {
		c, err := Parse(strings.NewReader(in + "\n"))
		if err != nil || c.Token != "abc123" {
			t.Fatalf("%s: got %q %v", in, c.Token, err)
		}
	}
}
