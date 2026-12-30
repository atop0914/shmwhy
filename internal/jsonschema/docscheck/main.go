// Command docscheck verifies that the embedded JSON contracts and the Go
// types in internal/reportjson agree: the full document contract, and the
// per-uid view contract. It exits non-zero on any drift or malformed
// contract, so `make docs-check` can gate changes.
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

// checkEmbedded runs every contract gate. A failure in the second contract
// is reported even when the first one passes, so neither can hide the other.
func checkEmbedded() error {
	if err := jsonschema.CheckEmbedded(); err != nil {
		return err
	}
	if err := jsonschema.CheckUIDViewEmbedded(); err != nil {
		return fmt.Errorf("uidview contract: %w", err)
	}
	return nil
}

func run(check func() error, stdout, stderr io.Writer) int {
	if err := check(); err != nil {
		_, _ = fmt.Fprintf(stderr, "docs-check: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "docs-check: contract and reportjson document agree; uidview contract and reportjson.UIDView agree")
	return 0
}
