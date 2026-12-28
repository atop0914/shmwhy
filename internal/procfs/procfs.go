// Package procfs is the only place shmwhy touches the operating system's
// kernel text interfaces: the procfs files, the sysctl files and the process
// list. Everything above it takes bytes, so the ledger can be tested against
// captured fixtures without a kernel.
package procfs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

// Reader reads one procfs root and one sysctl root. Both are explicit so a
// caller can point the tool at a captured tree instead of the live kernel.
type Reader struct {
	Proc string // e.g. /proc
	Sys  string // e.g. /proc/sys
}

// New returns a Reader for the live kernel interfaces.
func New() Reader { return Reader{Proc: "/proc", Sys: "/proc/sys"} }

// ShmTable reads <proc>/sysvipc/shm.
func (r Reader) ShmTable() ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Proc, "sysvipc", "shm"))
}

// SemTable reads <proc>/sysvipc/sem.
func (r Reader) SemTable() ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Proc, "sysvipc", "sem"))
}

// MsgTable reads <proc>/sysvipc/msg.
func (r Reader) MsgTable() ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Proc, "sysvipc", "msg"))
}

// SysctlPath is the file <sys>/kernel/<name> reads from. It is exposed so
// messages about a malformed value can name the same path a read error does.
func (r Reader) SysctlPath(name string) string {
	return filepath.Join(r.Sys, "kernel", name)
}

// Sysctl reads <sys>/kernel/<name>. Every name reachable this way is a
// kernel.* sysctl; that is the only subtree shmwhy needs.
func (r Reader) Sysctl(name string) ([]byte, error) {
	return os.ReadFile(r.SysctlPath(name))
}

// PIDs lists the numeric entries of <proc>, ascending. Entries that are not
// numbers are not processes and are skipped; an unreadable directory is an
// error, not an empty list.
func (r Reader) PIDs() ([]int, error) {
	ents, err := os.ReadDir(r.Proc)
	if err != nil {
		return nil, err
	}
	pids := make([]int, 0, len(ents))
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	return pids, nil
}

// Maps reads <proc>/<pid>/maps.
func (r Reader) Maps(pid int) ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Proc, strconv.Itoa(pid), "maps"))
}

// MountInfo reads <proc>/self/mountinfo. The kernel prints the mount table of
// the reading process's mount namespace there.
func (r Reader) MountInfo() ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Proc, "self", "mountinfo"))
}

// FSStat is the raw statfs(2) answer: block and inode counts before any
// multiplication by Bsize.
type FSStat struct {
	Blocks, Bfree, Bavail uint64
	Files, Ffree          uint64
	Bsize                 uint64
}

// EntryKind classifies a directory entry without following symbolic links.
type EntryKind string

const (
	KindRegular EntryKind = "regular"
	KindSymlink EntryKind = "symlink"
	KindDir     EntryKind = "dir"
	KindOther   EntryKind = "other"
)

// DirEntry is one entry of a directory, measured on the entry itself: a
// symlink is not followed, so its Size is the length of the link text.
// Dev/Ino/UID/Nlink are the lstat identity fields; Dev and Ino together are
// the file identity used by the file-level ledger.
type DirEntry struct {
	Name  string
	Size  uint64
	Kind  EntryKind
	Dev   uint64
	Ino   uint64
	UID   uint32
	Nlink uint64
}

// kindOf maps a file mode to its entry kind.
func kindOf(mode os.FileMode) EntryKind {
	switch {
	case mode.IsRegular():
		return KindRegular
	case mode&os.ModeSymlink != 0:
		return KindSymlink
	case mode.IsDir():
		return KindDir
	default:
		return KindOther
	}
}

// ReadDir lists path in name order. A symlink is reported with its own lstat
// metadata, never its target's. Any failure to read the directory, one of
// its entries or its stat metadata is an error, not an empty list.
func ReadDir(path string) ([]DirEntry, error) {
	ents, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(ents))
	for _, e := range ents {
		info, err := e.Info()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		var size uint64
		if info.Size() > 0 {
			size = uint64(info.Size())
		}
		ino, dev, uid, nlink, err := entryMeta(info)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out = append(out, DirEntry{
			Name:  e.Name(),
			Size:  size,
			Kind:  kindOf(info.Mode()),
			Dev:   dev,
			Ino:   ino,
			UID:   uid,
			Nlink: nlink,
		})
	}
	return out, nil
}
