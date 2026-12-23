//go:build linux

package procfs

import "syscall"

// StatFS calls statfs(2) on path. The kernel returns block counts and the
// block size separately; no multiplication happens here, so the caller can
// saturate instead of wrapping.
func StatFS(path string) (FSStat, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return FSStat{}, err
	}
	return FSStat{
		Blocks: uint64(st.Blocks),
		Bfree:  uint64(st.Bfree),
		Bavail: uint64(st.Bavail),
		Files:  uint64(st.Files),
		Ffree:  uint64(st.Ffree),
		Bsize:  uint64(st.Bsize),
	}, nil
}
