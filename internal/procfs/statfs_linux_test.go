//go:build linux

package procfs

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestStatFSMatchesStatfsSyscall(t *testing.T) {
	dir := t.TempDir()
	got, err := StatFS(dir)
	if err != nil {
		t.Fatalf("StatFS: %v", err)
	}
	var want syscall.Statfs_t
	if err := syscall.Statfs(dir, &want); err != nil {
		t.Fatalf("syscall.Statfs: %v", err)
	}
	w := FSStat{
		Blocks: uint64(want.Blocks),
		Bfree:  uint64(want.Bfree),
		Bavail: uint64(want.Bavail),
		Files:  uint64(want.Files),
		Ffree:  uint64(want.Ffree),
		Bsize:  uint64(want.Bsize),
	}
	if got != w {
		t.Fatalf("StatFS = %+v, want %+v", got, w)
	}
	if got.Bsize == 0 || got.Blocks == 0 {
		t.Fatalf("unexpected empty statfs on a real directory: %+v", got)
	}
}

func TestStatFSErrorsOnMissingPath(t *testing.T) {
	if _, err := StatFS(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("StatFS on a missing path: want error")
	}
	if _, err := StatFS(""); err == nil {
		t.Fatal("StatFS on an empty path: want error")
	}
}
