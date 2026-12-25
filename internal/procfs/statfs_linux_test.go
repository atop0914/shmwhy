//go:build linux

package procfs

import (
	"path/filepath"
	"syscall"
	"testing"
)

func rawStatFS(t *testing.T, dir string) FSStat {
	t.Helper()
	var want syscall.Statfs_t
	if err := syscall.Statfs(dir, &want); err != nil {
		t.Fatalf("syscall.Statfs: %v", err)
	}
	return FSStat{
		Blocks: uint64(want.Blocks),
		Bfree:  uint64(want.Bfree),
		Bavail: uint64(want.Bavail),
		Files:  uint64(want.Files),
		Ffree:  uint64(want.Ffree),
		Bsize:  uint64(want.Bsize),
	}
}

// TestStatFSMatchesStatfsSyscall compares StatFS with a raw statfs call. The
// directory lives on a filesystem shared with other test binaries, so free
// counters can move between two calls; the fixed properties must match
// exactly and the live counters must lie between snapshots taken around the
// call.
func TestStatFSMatchesStatfsSyscall(t *testing.T) {
	dir := t.TempDir()
	before := rawStatFS(t, dir)
	got, err := StatFS(dir)
	if err != nil {
		t.Fatalf("StatFS: %v", err)
	}
	after := rawStatFS(t, dir)

	for _, f := range []struct {
		name string
		got  uint64
		a, b uint64
		live bool
	}{
		{"Blocks", got.Blocks, before.Blocks, after.Blocks, false},
		{"Bsize", got.Bsize, before.Bsize, after.Bsize, false},
		{"Files", got.Files, before.Files, after.Files, false},
		{"Bfree", got.Bfree, before.Bfree, after.Bfree, true},
		{"Bavail", got.Bavail, before.Bavail, after.Bavail, true},
		{"Ffree", got.Ffree, before.Ffree, after.Ffree, true},
	} {
		if f.live {
			lo, hi := f.a, f.b
			if lo > hi {
				lo, hi = hi, lo
			}
			if f.got < lo || f.got > hi {
				t.Errorf("StatFS.%s = %d, want between the two statfs snapshots %d and %d (got=%+v before=%+v after=%+v)",
					f.name, f.got, lo, hi, got, before, after)
			}
			continue
		}
		if f.got != f.a || f.a != f.b {
			t.Errorf("StatFS.%s = %d, snapshots %d and %d; fixed filesystem property must match exactly", f.name, f.got, f.a, f.b)
		}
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
