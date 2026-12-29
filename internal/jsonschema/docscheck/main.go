// Command docscheck verifies that the embedded JSON contract and the Go
// document types in internal/reportjson agree. It exits non-zero on any
// drift or malformed contract, so `make docs-check` can gate changes.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/atop0914/shmwhy/internal/jsonschema"
)

func main() {
	os.Exit(run(checkEmbedded, os.Stdout, os.Stderr))
}

func checkEmbedded() error { return jsonschema.CheckEmbedded() }

func run(check func() error, stdout, stderr io.Writer) int {
	if err := check(); err != nil {
		_, _ = fmt.Fprintf(stderr, "docs-check: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "docs-check: contract and reportjson document agree")
	return 0
}
