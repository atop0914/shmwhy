// Command docscheck verifies that the embedded JSON contracts and the Go
// types in internal/reportjson agree, and that README.md, the usage text and
// the CI workflow agree with the repository. It exits non-zero on any drift
// or malformed input, so `make docs-check` can gate changes.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/atop0914/shmwhy/internal/docs"
	"github.com/atop0914/shmwhy/internal/jsonschema"
)

const okLine = "docs-check: contract and reportjson document agree; uidview contract and reportjson.UIDView agree; readme, usage flags, links and CI agree with the repository"

func main() {
	os.Exit(run(checkEmbedded, os.Stdout, os.Stderr))
}

// readmeCheck is a variable so a test can prove checkEmbedded actually calls
// the README gate instead of silently skipping it.
var readmeCheck = docs.CheckEmbedded

// checkEmbedded runs every gate. A failure in a later gate is reported even
// when the earlier ones pass, so none can hide another.
func checkEmbedded() error {
	if err := jsonschema.CheckEmbedded(); err != nil {
		return err
	}
	if err := jsonschema.CheckUIDViewEmbedded(); err != nil {
		return fmt.Errorf("uidview contract: %w", err)
	}
	if err := readmeCheck(); err != nil {
		return fmt.Errorf("readme: %w", err)
	}
	return nil
}

func run(check func() error, stdout, stderr io.Writer) int {
	if check == nil {
		_, _ = fmt.Fprintln(stderr, "docs-check: no check function supplied")
		return 1
	}
	if err := check(); err != nil {
		_, _ = fmt.Fprintf(stderr, "docs-check: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, okLine)
	return 0
}
