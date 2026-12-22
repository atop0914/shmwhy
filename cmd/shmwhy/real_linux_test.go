//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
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
