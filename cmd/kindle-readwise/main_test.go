package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionPrintsVersion(t *testing.T) {
	version = "1.2.3"
	var out, errOut bytes.Buffer
	code := run([]string{"version"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if got := out.String(); got != "kindle-readwise 1.2.3\n" {
		t.Fatalf("got %q", got)
	}
}

func TestUnknownCommandShowsUsage(t *testing.T) {
	for _, args := range [][]string{{"fly"}, {}} {
		var out, errOut bytes.Buffer
		code := run(args, &out, &errOut)
		if code != 2 {
			t.Fatalf("%v: exit %d, want 2", args, code)
		}
		if !strings.Contains(errOut.String(), "usage: kindle-readwise") {
			t.Fatalf("%v: no usage in %q", args, errOut.String())
		}
	}
}

func TestDryRunWithoutReadwise(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	code := run([]string{"dry-run", "--no-readwise", "--logs", dir, "--db", dir + "/cc.db", "--state", dir + "/state.json", "--config", dir + "/config.txt"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Nothing to send") {
		t.Fatalf("got %q", out.String())
	}
}

func TestSyncNeedsToken(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	code := run([]string{"sync", "--logs", dir, "--state", dir + "/state.json", "--config", dir + "/config.txt"}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "config.txt") {
		t.Fatalf("exit %d: %q", code, errOut.String())
	}
}

func TestStatusEmpty(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if code := run([]string{"status", "--state", dir + "/state.json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "never") {
		t.Fatalf("exit %d: %q %q", code, out.String(), errOut.String())
	}
}
