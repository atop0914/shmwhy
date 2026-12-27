//go:build !linux

package procfs

import (
	"errors"
	"path/filepath"
)

// ReadNSLink is only implemented on Linux: namespace magic links are read
// from Linux /proc. Other systems report an explicit error instead of an
// empty link that could compare equal to another one.
func ReadNSLink(path string) (NSLink, error) {
	return NSLink{}, errors.New("readlink " + filepath.Clean(path) + ": only implemented on Linux")
}

// UIDMap is only implemented on Linux for the same reason; an empty body
// would read as "no mapping" instead of "could not read".
func (r Reader) UIDMap() ([]byte, error) {
	return nil, errors.New("uid_map: only implemented on Linux")
}
