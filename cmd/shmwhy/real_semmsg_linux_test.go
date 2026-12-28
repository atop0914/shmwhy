//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/atop0914/shmwhy/internal/sysvipc"
)

const (
	// realSemNsems and realMsgText are deliberately distinctive so the row
	// assertions can name exact kernel-printed numbers.
	realSemNsems = 3
	realMsgText  = "shmwhy-day7"
)

// liveReport runs the real code path against the live /proc. A busy runner
// may legitimately make one of the other sections unknown (exit 3), so both 0
// and 3 are accepted here and the lifecycle assertions below stay specific to
// the table under test.
func liveReport(t *testing.T, step string) (string, int) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := run(nil, &out, &errBuf)
	if code != 0 && code != 3 {
		t.Fatalf("%s: exit = %d, want 0 or 3; stderr=%s\n%s", step, code, errBuf.String(), out.String())
	}
	return out.String(), code
}

var (
	liveSemTotalsRE = regexp.MustCompile(`(?m)^  sets (\d+), semaphores (\d+)`)
	liveMsgTotalsRE = regexp.MustCompile(`(?m)^  queues (\d+), queued bytes (\d+)`)
)

// liveSemTotals pulls the sem totals out of a real report. known is false
// when the table was printed as unknown; a known empty table is 0, 0, true.
func liveSemTotals(t *testing.T, out string) (sets, sems uint64, known bool) {
	t.Helper()
	sec := between(t, out, "sem (", "msg (")
	if strings.Contains(sec, "table\n  unknown: ") {
		return 0, 0, false
	}
	if strings.Contains(sec, "  no System V semaphore sets in this IPC namespace") {
		return 0, 0, true
	}
	m := liveSemTotalsRE.FindStringSubmatch(sec)
	if m == nil {
		t.Fatalf("sem section has neither totals nor the empty-table line\n--- section ---\n%s", sec)
	}
	var err error
	if sets, err = strconv.ParseUint(m[1], 10, 64); err != nil {
		t.Fatalf("sem sets %q: %v", m[1], err)
	}
	if sems, err = strconv.ParseUint(m[2], 10, 64); err != nil {
		t.Fatalf("sem sems %q: %v", m[2], err)
	}
	return sets, sems, true
}

// liveMsgTotals is the same reading for the msg section.
func liveMsgTotals(t *testing.T, out string) (queues, cbytes uint64, known bool) {
	t.Helper()
	sec := between(t, out, "msg (", "posix shared memory (")
	if strings.Contains(sec, "table\n  unknown: ") {
		return 0, 0, false
	}
	if strings.Contains(sec, "  no System V message queues in this IPC namespace") {
		return 0, 0, true
	}
	m := liveMsgTotalsRE.FindStringSubmatch(sec)
	if m == nil {
		t.Fatalf("msg section has neither totals nor the empty-table line\n--- section ---\n%s", sec)
	}
	var err error
	if queues, err = strconv.ParseUint(m[1], 10, 64); err != nil {
		t.Fatalf("msg queues %q: %v", m[1], err)
	}
	if cbytes, err = strconv.ParseUint(m[2], 10, 64); err != nil {
		t.Fatalf("msg queued bytes %q: %v", m[2], err)
	}
	return queues, cbytes, true
}

// liveSemTableReadable reports whether the kernel table is readable and
// strictly parseable right now, i.e. whether the report must list rows.
func liveSemTableReadable() bool {
	data, err := os.ReadFile("/proc/sysvipc/sem")
	if err != nil {
		return false
	}
	_, err = sysvipc.ParseSemTable(data)
	return err == nil
}

func liveMsgTableReadable() bool {
	data, err := os.ReadFile("/proc/sysvipc/msg")
	if err != nil {
		return false
	}
	_, err = sysvipc.ParseMsgTable(data)
	return err == nil
}

// TestRealSysVSemLifecycle drives a real semaphore set through the kernel:
// create, read the report, remove with IPC_RMID, read again. Unless the
// runner hides /proc/sysvipc (the report then says unknown and exits 3), the
// set's row, its uid and its nsems must appear and then disappear.
func TestRealSysVSemLifecycle(t *testing.T) {
	baseOut, _ := liveReport(t, "baseline")
	baseSets, baseSems, baseKnown := liveSemTotals(t, baseOut)

	key := int(0x52000000 | (os.Getpid() & 0xffff))
	hexKey := fmt.Sprintf("%08x", uint32(key))
	uid := os.Geteuid()
	gid := os.Getegid()
	semid, _, errno := syscall.Syscall(syscall.SYS_SEMGET, uintptr(key), uintptr(realSemNsems), 0o600|ipcCreat)
	if errno != 0 {
		t.Fatalf("semget(key 0x%s, nsems %d): %v", hexKey, realSemNsems, errno)
	}
	removed := false
	t.Cleanup(func() {
		if !removed {
			_, _, _ = syscall.Syscall6(syscall.SYS_SEMCTL, semid, 0, ipcRmid, 0, 0, 0)
		}
	})
	id := strconv.Itoa(int(semid))

	// 1. Created: the live table (when readable) must show our row with the
	// kernel's own key, permissions, nsems and uid.
	out, code := liveReport(t, "created")
	sec := between(t, out, "sem (", "msg (")
	if liveSemTableReadable() {
		if strings.Contains(sec, "table\n  unknown: ") {
			t.Errorf("readable sem table must not be printed as unknown\n--- section ---\n%s", sec)
		}
		row := regexp.MustCompile(`(?m)^  ` + id + `[ \t]+0x` + hexKey + `[ \t]+0600[ \t]+` +
			strconv.Itoa(realSemNsems) + `[ \t]+` + strconv.Itoa(uid) + `[ \t]+` + strconv.Itoa(gid) + `[ \t]*$`)
		if !row.MatchString(sec) {
			t.Errorf("no sem row for semid %s (key 0x%s, nsems %d, uid %d, gid %d)\n--- section ---\n%s",
				id, hexKey, realSemNsems, uid, gid, sec)
		}
		uidRow := regexp.MustCompile(`(?m)^    ` + strconv.Itoa(uid) + `[ \t]+\d+[ \t]+\d+[ \t]*$`)
		if !uidRow.MatchString(sec) {
			t.Errorf("no by-uid line for uid %d\n--- section ---\n%s", uid, sec)
		}
		sets, sems, known := liveSemTotals(t, out)
		if !known {
			t.Fatalf("created sem totals not readable\n--- section ---\n%s", sec)
		}
		if baseKnown {
			if sets != baseSets+1 || sems != baseSems+realSemNsems {
				t.Errorf("sem totals after create = %d sets / %d semaphores, want baseline %d / %d + 1 / %d\n--- section ---\n%s",
					sets, sems, baseSets, baseSems, realSemNsems, sec)
			}
		} else if sets < 1 || sems < realSemNsems {
			t.Errorf("sem totals after create = %d sets / %d semaphores, want at least 1 / %d", sets, sems, realSemNsems)
		}
		t.Logf("created: semid %s exit=%d, sets %d -> %d, semaphores %d -> %d", id, code, baseSets, sets, baseSems, sems)
	} else {
		if !strings.Contains(sec, "table\n  unknown: ") {
			t.Errorf("unreadable sem table must be printed as unknown\n--- section ---\n%s", sec)
		}
		if code != 3 {
			t.Errorf("unknown sem table exit = %d, want 3", code)
		}
		if regexp.MustCompile(`(?m)^  ` + id + `[ \t]`).MatchString(sec) {
			t.Errorf("unknown sem table must not list semid %s\n--- section ---\n%s", id, sec)
		}
		t.Logf("created: semid %s exit=%d, table unknown on this runner", id, code)
	}

	// 2. IPC_RMID: the set must be gone from the table and its key name must
	// no longer appear in the sem section at all.
	if _, _, errno := syscall.Syscall6(syscall.SYS_SEMCTL, semid, 0, ipcRmid, 0, 0, 0); errno != 0 {
		t.Fatalf("semctl(IPC_RMID): %v", errno)
	}
	removed = true
	afterOut, afterCode := liveReport(t, "removed")
	afterSec := between(t, afterOut, "sem (", "msg (")
	if regexp.MustCompile(`(?m)^  ` + id + `[ \t]`).MatchString(afterSec) {
		t.Errorf("after IPC_RMID semid %s must be gone from the sem table\n--- section ---\n%s", id, afterSec)
	}
	if strings.Contains(afterSec, hexKey) {
		t.Errorf("after IPC_RMID key 0x%s must no longer appear in the sem section\n--- section ---\n%s", hexKey, afterSec)
	}
	if liveSemTableReadable() {
		sets, sems, known := liveSemTotals(t, afterOut)
		if !known {
			t.Fatalf("sem totals not readable after removal\n--- section ---\n%s", afterSec)
		}
		if baseKnown && (sets != baseSets || sems != baseSems) {
			t.Errorf("sem totals after removal = %d sets / %d semaphores, want baseline %d / %d\n--- section ---\n%s",
				sets, sems, baseSets, baseSems, afterSec)
		}
	}
	t.Logf("removed: exit=%d, row and key gone", afterCode)
}

// TestRealSysVMsgLifecycle drives a real message queue through the kernel:
// create, send one message, read the report, remove with IPC_RMID, read
// again. Unless the runner hides /proc/sysvipc (the report then says unknown
// and exits 3), the row must show the real cbytes, qnum and uid, then vanish.
func TestRealSysVMsgLifecycle(t *testing.T) {
	baseOut, _ := liveReport(t, "baseline")
	baseQueues, baseBytes, baseKnown := liveMsgTotals(t, baseOut)

	key := int(0x53000000 | (os.Getpid() & 0xffff))
	hexKey := fmt.Sprintf("%08x", uint32(key))
	uid := os.Geteuid()
	gid := os.Getegid()
	msgid, _, errno := syscall.Syscall(syscall.SYS_MSGGET, uintptr(key), uintptr(0o600|ipcCreat), 0)
	if errno != 0 {
		t.Fatalf("msgget(key 0x%s): %v", hexKey, errno)
	}
	removed := false
	t.Cleanup(func() {
		if !removed {
			_, _, _ = syscall.Syscall(syscall.SYS_MSGCTL, msgid, ipcRmid, 0)
		}
	})
	id := strconv.Itoa(int(msgid))

	// Send one message: the kernel buffer layout is one 64-bit mtype followed
	// by the payload, and the msgsz argument excludes the mtype.
	text := []byte(realMsgText)
	buf := make([]byte, 8+len(text))
	binary.LittleEndian.PutUint64(buf[:8], 1)
	copy(buf[8:], text)
	_, _, errno = syscall.Syscall6(syscall.SYS_MSGSND, msgid, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(text)), 0, 0, 0)
	runtime.KeepAlive(buf)
	if errno != 0 {
		t.Fatalf("msgsnd(msgid %s, %d bytes): %v", id, len(text), errno)
	}

	// 1. One queued message: the row must show cbytes = len(text), qnum = 1.
	out, code := liveReport(t, "queued")
	sec := between(t, out, "msg (", "posix shared memory (")
	if liveMsgTableReadable() {
		if strings.Contains(sec, "table\n  unknown: ") {
			t.Errorf("readable msg table must not be printed as unknown\n--- section ---\n%s", sec)
		}
		row := regexp.MustCompile(`(?m)^  ` + id + `[ \t]+0x` + hexKey + `[ \t]+0600[ \t]+` +
			strconv.Itoa(len(text)) + `[ \t]+1[ \t]+` + strconv.Itoa(uid) + `[ \t]+` + strconv.Itoa(gid) + `[ \t]*$`)
		if !row.MatchString(sec) {
			t.Errorf("no msg row for msqid %s (key 0x%s, cbytes %d, qnum 1, uid %d, gid %d)\n--- section ---\n%s",
				id, hexKey, len(text), uid, gid, sec)
		}
		uidRow := regexp.MustCompile(`(?m)^    ` + strconv.Itoa(uid) + `[ \t]+\d+[ \t]+\d+[ \t]*$`)
		if !uidRow.MatchString(sec) {
			t.Errorf("no by-uid line for uid %d\n--- section ---\n%s", uid, sec)
		}
		queues, cbytes, known := liveMsgTotals(t, out)
		if !known {
			t.Fatalf("queued msg totals not readable\n--- section ---\n%s", sec)
		}
		if baseKnown {
			if queues != baseQueues+1 || cbytes != baseBytes+uint64(len(text)) {
				t.Errorf("msg totals after send = %d queues / %d bytes, want baseline %d / %d + 1 / %d\n--- section ---\n%s",
					queues, cbytes, baseQueues, baseBytes, len(text), sec)
			}
		} else if queues < 1 || cbytes < uint64(len(text)) {
			t.Errorf("msg totals after send = %d queues / %d bytes, want at least 1 / %d", queues, cbytes, len(text))
		}
		t.Logf("queued: msqid %s exit=%d, queues %d -> %d, bytes %d -> %d", id, code, baseQueues, queues, baseBytes, cbytes)
	} else {
		if !strings.Contains(sec, "table\n  unknown: ") {
			t.Errorf("unreadable msg table must be printed as unknown\n--- section ---\n%s", sec)
		}
		if code != 3 {
			t.Errorf("unknown msg table exit = %d, want 3", code)
		}
		if regexp.MustCompile(`(?m)^  ` + id + `[ \t]`).MatchString(sec) {
			t.Errorf("unknown msg table must not list msqid %s\n--- section ---\n%s", id, sec)
		}
		t.Logf("queued: msqid %s exit=%d, table unknown on this runner", id, code)
	}

	// 2. IPC_RMID: the queue (with its queued message) must vanish.
	if _, _, errno := syscall.Syscall(syscall.SYS_MSGCTL, msgid, ipcRmid, 0); errno != 0 {
		t.Fatalf("msgctl(IPC_RMID): %v", errno)
	}
	removed = true
	afterOut, afterCode := liveReport(t, "removed")
	afterSec := between(t, afterOut, "msg (", "posix shared memory (")
	if regexp.MustCompile(`(?m)^  ` + id + `[ \t]`).MatchString(afterSec) {
		t.Errorf("after IPC_RMID msqid %s must be gone from the msg table\n--- section ---\n%s", id, afterSec)
	}
	if strings.Contains(afterSec, hexKey) {
		t.Errorf("after IPC_RMID key 0x%s must no longer appear in the msg section\n--- section ---\n%s", hexKey, afterSec)
	}
	if liveMsgTableReadable() {
		queues, cbytes, known := liveMsgTotals(t, afterOut)
		if !known {
			t.Fatalf("msg totals not readable after removal\n--- section ---\n%s", afterSec)
		}
		if baseKnown && (queues != baseQueues || cbytes != baseBytes) {
			t.Errorf("msg totals after removal = %d queues / %d bytes, want baseline %d / %d\n--- section ---\n%s",
				queues, cbytes, baseQueues, baseBytes, afterSec)
		}
	}
	t.Logf("removed: exit=%d, row and key gone", afterCode)
}
