// Package procfs is the only place shmwhy touches the operating system's
// kernel text interfaces: the procfs files, the sysctl files and the process
// list. Everything above it takes bytes, so the ledger can be tested against
// captured fixtures without a kernel.
package procfs

import (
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

// Sysctl reads <sys>/kernel/<name>. Every name reachable this way is a
// kernel.* sysctl; that is the only subtree shmwhy needs.
func (r Reader) Sysctl(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Sys, "kernel", name))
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
