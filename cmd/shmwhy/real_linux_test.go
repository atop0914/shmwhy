//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

const (
	ipcCreat = 0o1000
	ipcRmid  = 0
	// segSize is deliberately distinctive so a fixture-free report on a busy
	// machine can still be searched for "our" row unambiguously.
	realSegSize = 73728
)

// TestRealSysVSegmentLifecycle drives a real segment through the kernel:
// create, attach, read the report, mark with IPC_RMID while still attached,
// read again, detach, read again. Every assertion is about what the kernel
// actually printed, not a fixture.
func TestRealSysVSegmentLifecycle(t *testing.T) {
	key := int(0x51000000 | (os.Getpid() & 0xffff))
	hexKey := fmt.Sprintf("%08x", uint32(key))
	pid := os.Getpid()
	shmid, _, errno := syscall.Syscall(syscall.SYS_SHMGET, uintptr(key), realSegSize, 0o600|ipcCreat)
	if errno != 0 {
		t.Fatalf("shmget: %v", errno)
	}
	var addr uintptr
	attached := false
	marked := false
	t.Cleanup(func() {
		if attached {
			_, _, _ = syscall.Syscall(syscall.SYS_SHMDT, addr, 0, 0)
		}
		if !marked {
			_, _, _ = syscall.Syscall(syscall.SYS_SHMCTL, shmid, ipcRmid, 0)
		}
	})

	addr, _, errno = syscall.Syscall(syscall.SYS_SHMAT, shmid, 0, 0)
	if errno != 0 {
		t.Fatalf("shmat: %v", errno)
	}
	attached = true

	// The report helper runs the real binary code path against the real
	// /proc. A busy CI runner may have an unreadable maps file belonging to
	// another user, which legitimately makes exit 3; the row assertions below
	// hold in both cases.
	report := func(step string) (string, int) {
		var out, errBuf bytes.Buffer
		code := run(nil, &out, &errBuf)
		if code != 0 && code != 3 {
			t.Fatalf("%s: exit = %d, want 0 or 3; stderr=%s\n%s", step, code, errBuf.String(), out.String())
		}
		return out.String(), code
	}

	// 1. Attached under its named key: the row is ours and says so.
	out, code := report("attached")
	id := strconv.Itoa(int(shmid))
	attachedLine := regexp.MustCompile(`(?m)^\s*` + id + `\s+0x` + hexKey + `\s+` + strconv.Itoa(realSegSize) + `\s+1\s+0600\s+attached\s+pid ` + strconv.Itoa(pid) + `(\s*,\s*pid \d+)*\s*$`)
	if !attachedLine.MatchString(out) {
		t.Fatalf("no attached row for the real segment (shmid %s, key 0x%s)\n--- output ---\n%s", id, hexKey, out)
	}
	t.Logf("attached: exit=%d, row found", code)

	// 2. IPC_RMID while attached: perms gains 01000, key becomes 0, the
	// segment is still listed with its attachment count.
	if _, _, errno := syscall.Syscall(syscall.SYS_SHMCTL, shmid, ipcRmid, 0); errno != 0 {
		t.Fatalf("shmctl(IPC_RMID): %v", errno)
	}
	marked = true
	out, code = report("marked")
	// The old key still appears in the removed-key mapping line (that is the
	// point of that line), so the ban is scoped to the ledger's segment rows.
	keyAsTableRow := regexp.MustCompile(`(?m)^\s*\d+\s+0x` + hexKey + `\s`)
	if keyAsTableRow.MatchString(out) {
		t.Errorf("after IPC_RMID the key 0x%s must no longer appear as a table key\n--- output ---\n%s", hexKey, out)
	}
	removedRow := regexp.MustCompile(`(?m)^\s*` + id + `\s+0x00000000\s+` + strconv.Itoa(realSegSize) + `\s+1\s+1600\s+marked-for-deletion\s+not attributable \(removed, key 0\)\s*$`)
	if !removedRow.MatchString(out) {
		t.Errorf("no marked-for-deletion row (perms 1600, key 0) for the real segment\n--- output ---\n%s", out)
	}
	// The attachment still maps the old name, and the report says that name
	// is no table key rather than tying it to the row.
	removedRef := regexp.MustCompile(`(?m)^\s*removed-key mappings: \d+ in [^\n]*pid ` + strconv.Itoa(pid) + `[^\n]*key 0x` + hexKey + `\b`)
	if !removedRef.MatchString(out) {
		t.Errorf("no removed-key mapping line naming pid %d and key 0x%s\n--- output ---\n%s", pid, hexKey, out)
	}
	t.Logf("marked: exit=%d, removed row and removed-key mapping found", code)

	// 3. Detach: the kernel frees a marked segment at its last detach, so the
	// row must be gone from the table.
	if _, _, errno := syscall.Syscall(syscall.SYS_SHMDT, addr, 0, 0); errno != 0 {
		t.Fatalf("shmdt: %v", errno)
	}
	attached = false
	out, _ = report("detached")
	ourRow := regexp.MustCompile(`(?m)^\s*` + id + `\s+0x[0-9a-f]{8}\s+` + strconv.Itoa(realSegSize) + `\s`)
	if ourRow.MatchString(out) {
		t.Errorf("after the last detach the segment must be gone from the table\n--- output ---\n%s", out)
	}
	if strings.Contains(out, "0x"+hexKey) || strings.Contains(out, "key 0x"+hexKey) {
		t.Errorf("after the last detach the old key name must no longer appear anywhere\n--- output ---\n%s", out)
	}
}

type realReport struct {
	out   string
	code  int
	used  uint64
	files int
	bytes uint64
}

// runRealReport runs the real binary code path against the live /proc and
// /dev/shm and pulls the POSIX numbers back out of the printed lines.
func runRealReport(t *testing.T, step string) realReport {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := run(nil, &out, &errBuf)
	if code != 0 && code != 3 {
		t.Fatalf("%s: exit = %d, want 0 or 3; stderr=%s\n%s", step, code, errBuf.String(), out.String())
	}
	o := out.String()
	cm := capacityRE.FindStringSubmatch(o)
	if cm == nil {
		t.Fatalf("%s: no capacity line\n--- output ---\n%s", step, o)
	}
	em := entriesRE.FindStringSubmatch(o)
	if em == nil {
		t.Fatalf("%s: no directory line\n--- output ---\n%s", step, o)
	}
	used, err := strconv.ParseUint(cm[3], 10, 64)
	if err != nil {
		t.Fatalf("%s: used %q: %v", step, cm[3], err)
	}
	files, err := strconv.Atoi(em[1])
	if err != nil {
		t.Fatalf("%s: files %q: %v", step, em[1], err)
	}
	apparent, err := strconv.ParseUint(em[5], 10, 64)
	if err != nil {
		t.Fatalf("%s: apparent bytes %q: %v", step, em[5], err)
	}
	return realReport{out: o, code: code, used: used, files: files, bytes: apparent}
}

// TestRealDevShmWriteVisibleInPosixSection writes a real file into the real
// /dev/shm: the directory listing must grow by one file and N bytes, the
// statfs used count must grow by at least N (rounded up to whole blocks),
// and removing the file must restore the listing.
func TestRealDevShmWriteVisibleInPosixSection(t *testing.T) {
	base := runRealReport(t, "baseline")
	for _, want := range []string{
		"posix shared memory (/dev/shm; a separate ledger:",
		"  mountpoint /dev/shm: fstype tmpfs, source ",
		"  note: unlinked-but-open files are not in this directory listing and are not counted here\n",
	} {
		if !strings.Contains(base.out, want) {
			t.Fatalf("baseline missing %q\n--- output ---\n%s", want, base.out)
		}
	}

	const n = 8192
	path := filepath.Join("/dev/shm", fmt.Sprintf("shmwhy-day2-%d.bin", os.Getpid()))
	if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
		t.Fatalf("write %s in /dev/shm: %v", path, err)
	}
	defer func() { _ = os.Remove(path) }()

	withFile := runRealReport(t, "with-file")
	if withFile.files != base.files+1 {
		t.Errorf("files = %d, want baseline %d + 1\n--- output ---\n%s", withFile.files, base.files, withFile.out)
	}
	if withFile.bytes != base.bytes+n {
		t.Errorf("apparent bytes = %d, want baseline %d + %d", withFile.bytes, base.bytes, n)
	}
	if withFile.used < base.used+n {
		t.Errorf("statfs used = %d, want at least baseline %d + %d (whole blocks)", withFile.used, base.used, n)
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	after := runRealReport(t, "after-remove")
	if after.files != base.files || after.bytes != base.bytes {
		t.Errorf("listing after remove = %d files / %d bytes, want baseline %d / %d", after.files, after.bytes, base.files, base.bytes)
	}
	if after.used+n > withFile.used {
		t.Errorf("used after remove = %d, want at least %d less than %d", after.used, n, withFile.used)
	}
}

// TestRealDevShmUnlinkedOpenFileNotListedButHoldsSpace pins the Day 2
// boundary on a real tmpfs: an open file that was unlinked is not in the
// directory listing, yet its pages still count in statfs used. The report
// must therefore print the disclosure, and closing the file must give the
// space back.
func TestRealDevShmUnlinkedOpenFileNotListedButHoldsSpace(t *testing.T) {
	base := runRealReport(t, "baseline")
	const n = 8192
	path := filepath.Join("/dev/shm", fmt.Sprintf("shmwhy-day2-unlinked-%d.bin", os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	unlinked := false
	defer func() {
		if !unlinked {
			_ = os.Remove(path)
		}
		_ = f.Close()
	}()
	if _, err := f.Write(make([]byte, n)); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("unlink %s while open: %v", path, err)
	}
	unlinked = true

	during := runRealReport(t, "unlinked-open")
	if during.files != base.files {
		t.Errorf("a plain directory listing must not count an unlinked-but-open file: files = %d, baseline %d", during.files, base.files)
	}
	if during.used < base.used+n {
		t.Errorf("statfs used = %d, want at least baseline %d + %d: the unlinked file still holds pages", during.used, base.used, n)
	}
	if !strings.Contains(during.out, "  note: unlinked-but-open files are not in this directory listing and are not counted here\n") {
		t.Errorf("unlinked-open disclosure missing\n--- output ---\n%s", during.out)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	after := runRealReport(t, "after-close")
	if after.used+n > during.used {
		t.Errorf("closing the unlinked file freed less than %d bytes: used %d -> %d", n, during.used, after.used)
	}
	if after.files != base.files {
		t.Errorf("files after close = %d, want baseline %d", after.files, base.files)
	}
}
