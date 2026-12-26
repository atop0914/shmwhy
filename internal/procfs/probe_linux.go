//go:build linux

package procfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/atop0914/shmwhy/internal/sysvipc"
)

const (
	ipcPrivate = 0
	ipcCreat   = 0o1000
	ipcRmid    = 0
)

// probeSeq keeps probe file names unique within this process even when the
// clock does not advance between two probes.
var probeSeq atomic.Uint64

// ProbeSysV attempts one real System V allocation of n bytes and removes it
// at once. It never attaches, so no page is faulted in: shmget alone makes
// the kernel check shmmax, shmall and shmmni for a new segment. On success
// the segment is immediately marked with IPC_RMID, then the configured
// <proc>/sysvipc/shm table is re-read to verify that its shmid is gone. Any
// cleanup or verification failure is reported in Problem, never swallowed.
func ProbeSysV(r Reader, n uint64) ProbeAttempt {
	act := fmt.Sprintf("shmget(IPC_PRIVATE, %d, IPC_CREAT|0600)", n)
	shmid, _, errno := syscall.Syscall(syscall.SYS_SHMGET, ipcPrivate, uintptr(n), ipcCreat|0o600)
	if errno != 0 {
		return ProbeAttempt{Supported: true, Action: act, Err: errno}
	}
	id := int(shmid)
	done := fmt.Sprintf("created and removed a System V segment of %d bytes (shmid %d)", n, id)
	_, _, rerrno := syscall.Syscall(syscall.SYS_SHMCTL, uintptr(id), ipcRmid, 0)
	if rerrno != 0 {
		return ProbeAttempt{
			Supported: true,
			Allocated: true,
			Action:    fmt.Sprintf("created a System V segment of %d bytes (shmid %d)", n, id),
			Problem:   fmt.Sprintf("shmctl(shmid %d, IPC_RMID) failed: %v; the probe segment was not removed", id, rerrno),
		}
	}

	table := filepath.Join(r.Proc, "sysvipc", "shm")
	data, err := r.ShmTable()
	if err != nil {
		return ProbeAttempt{Supported: true, Allocated: true, Action: done,
			Problem: fmt.Sprintf("could not verify cleanup: reading %s: %v", table, err)}
	}
	segs, err := sysvipc.ParseShmTable(data)
	if err != nil {
		return ProbeAttempt{Supported: true, Allocated: true, Action: done,
			Problem: fmt.Sprintf("could not verify cleanup: parsing %s: %v", table, err)}
	}
	for _, s := range segs {
		if s.ShmID == id {
			return ProbeAttempt{Supported: true, Allocated: true, Action: done,
				Problem: fmt.Sprintf("shmid %d is still listed in %s after IPC_RMID", id, table)}
		}
	}
	return ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    done,
		Detail:    fmt.Sprintf("shmid %d is not listed in %s after IPC_RMID", id, table),
	}
}

// ProbePosix attempts one real one-page write inside devshm (it never writes
// the requested N bytes: N may be huge and would really fill the shared
// tmpfs). The unique temporary file is created with O_EXCL, exactly one page
// is written, and the file is closed and unlinked on every path; the probe
// path is then lstat'ed and must be ENOENT, otherwise Problem is set. A
// cleanup failure is never hidden and the file is never left behind
// silently.
func ProbePosix(devshm string) ProbeAttempt {
	page := os.Getpagesize()
	name := fmt.Sprintf(".shmwhy-probe-%d-%d-%d", os.Getpid(), probeSeq.Add(1), time.Now().UnixNano())
	path := filepath.Join(devshm, name)
	act := fmt.Sprintf("write one page (%d bytes) to %s", page, path)

	var (
		created  bool
		allocOK  bool
		allocErr error
		problem  string
	)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		allocErr = err
	} else {
		created = true
		// os.File.Write returns io.ErrShortWrite when fewer than page bytes
		// are written, and that error is a definite refusal in internal/probe.
		if _, werr := f.Write(make([]byte, page)); werr != nil {
			allocErr = werr
		} else {
			allocOK = true
		}
		if cerr := f.Close(); cerr != nil && allocErr == nil {
			allocErr = fmt.Errorf("close %s: %w", path, cerr)
		}
	}

	if created {
		if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			problem = fmt.Sprintf("unlinking %s failed: %v", path, rerr)
		}
	}
	if _, lerr := os.Lstat(path); lerr == nil {
		if problem == "" {
			problem = fmt.Sprintf("%s still exists after cleanup", path)
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		if problem == "" {
			problem = fmt.Sprintf("could not verify cleanup of %s: %v", path, lerr)
		}
	}

	if problem != "" {
		action := act
		if allocOK {
			action = fmt.Sprintf("wrote one page (%d bytes) to %s and unlinked it", page, path)
		}
		return ProbeAttempt{Supported: true, Allocated: allocOK, Action: action,
			Err: allocErr, Problem: problem}
	}
	if !allocOK {
		return ProbeAttempt{Supported: true, Allocated: false, Action: act, Err: allocErr}
	}
	return ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    fmt.Sprintf("wrote one page (%d bytes) to %s and unlinked it", page, path),
		Detail:    fmt.Sprintf("the probe path %s does not exist afterwards", path),
	}
}
