// Command kindle-readwise sends reading sessions from a Kindle's own reader to Readwise Books.
//
// The Kindle's root certificates are old, so the binary carries its own and always uses them.
//
//go:debug x509usefallbackroots=1
package main

import (
	"fmt"
	"io"
	"os"

	_ "golang.org/x/crypto/x509roots/fallback"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: kindle-readwise <command>

  watch     run in the background, send after each sleep (started by the Kindle)
  sync      send what's new now
  dry-run   show what would be sent, send nothing
  status    show the last sync and what's waiting
  version   show the version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(out, "kindle-readwise %s\n", version)
		return 0
	case "watch":
		return runWatch(args[1:], out, errOut)
	case "sync":
		return runPass("sync", args[1:], out, errOut, true)
	case "dry-run":
		return runPass("dry-run", args[1:], out, errOut, false)
	case "status":
		return runStatus(args[1:], out, errOut)
	default:
		fmt.Fprint(errOut, usage)
		return 2
	}
}
