// Package shmwhy is the repository root package. It exists only to embed the
// repository tree that the documentation gate (internal/docs) checks, so the
// gate reads the same bytes that ship in the tree regardless of the working
// directory it runs from.
package shmwhy

import (
	"embed"
	"io/fs"
)

//go:embed README.md CHANGELOG.md Makefile go.mod cmd internal scripts all:.github/workflows
var repo embed.FS

// Repo returns a read-only filesystem view of the embedded repository tree.
func Repo() fs.FS { return repo }

// ReadFile returns the contents of one embedded repository file.
func ReadFile(name string) ([]byte, error) { return fs.ReadFile(repo, name) }
