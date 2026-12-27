//go:build linux

package procfs

import (
	"fmt"
	"os"
	"path/filepath"
)

// ReadNSLink reads the namespace magic link at path with readlink and parses
// its kind and inode. A read or parse failure is an explicit error: it never
// returns a zero inode that could compare equal to another failure and be
// mistaken for the same namespace.
func ReadNSLink(path string) (NSLink, error) {
	text, err := os.Readlink(path)
	if err != nil {
		return NSLink{}, fmt.Errorf("readlink %s: %w", path, err)
	}
	link, perr := ParseNSLink(text)
	if perr != nil {
		return NSLink{}, fmt.Errorf("%s: %w", path, perr)
	}
	return link, nil
}

// UIDMap reads <proc>/self/uid_map: the user namespace's uid mapping as the
// kernel prints it for the reading process.
func (r Reader) UIDMap() ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Proc, "self", "uid_map"))
}
