//go:build !linux

package procfs

import (
	"errors"
	"path/filepath"
)

// StatFS is only implemented on Linux: the rest of the tool reads Linux
// /proc, and an empty FSStat on another system would be indistinguishable
// from "nothing used". It fails explicitly instead.
func StatFS(path string) (FSStat, error) {
	return FSStat{}, errors.New("statfs " + filepath.Clean(path) + ": only implemented on Linux")
}
