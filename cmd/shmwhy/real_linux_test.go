//go:build linux

package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/sysvipc"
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

// wantReport runs the real code path with -want N against the live /proc and
// /dev/shm.
func wantReport(t *testing.T, n uint64) (string, int) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := run([]string{"-want", strconv.FormatUint(n, 10)}, &out, &errBuf)
	if code != 0 && code != 1 && code != 3 {
		t.Fatalf("-want %d: exit = %d, want 0/1/3; stderr=%s\n%s", n, code, errBuf.String(), out.String())
	}
	return out.String(), code
}

func wantLine(t *testing.T, out, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	t.Fatalf("no %q line\n--- output ---\n%s", prefix, out)
	return ""
}

// TestRealWantDevShmBoundary pins the POSIX verdict to the live /dev/shm
// statfs answer: a request exactly equal to avail must not be blocked, and
// one byte more must be blocked by exactly one byte.
func TestRealWantDevShmBoundary(t *testing.T) {
	for attempt := 0; attempt < 8; attempt++ {
		raw, err := procfs.StatFS("/dev/shm")
		if err != nil {
			t.Fatalf("StatFS(/dev/shm): %v", err)
		}
		avail, sat := testMulSat(raw.Bavail, raw.Bsize)
		if sat {
			// A saturated avail is a lower bound above every 64-bit request.
			out, _ := wantReport(t, math.MaxUint64)
			posix := wantLine(t, out, "  posix: ")
			if !strings.HasPrefix(posix, "  posix: fits: statfs avail is saturated at 2^64-1 bytes") {
				t.Fatalf("saturated avail must fit every request: %q", posix)
			}
			return
		}
		if avail == math.MaxUint64 {
			t.Fatalf("live /dev/shm avail equals 2^64-1 without saturating; cannot ask for avail+1")
		}

		outFits, _ := wantReport(t, avail)
		cf := capacityRE.FindStringSubmatch(outFits)
		if cf == nil {
			t.Fatalf("capacity line not found\n--- output ---\n%s", outFits)
		}
		if cf[5] != strconv.FormatUint(avail, 10) {
			continue // avail moved before the run read it; retry with a fresh snapshot
		}
		outBlocked, _ := wantReport(t, avail+1)
		cb := capacityRE.FindStringSubmatch(outBlocked)
		if cb == nil {
			t.Fatalf("capacity line not found\n--- output ---\n%s", outBlocked)
		}
		if cb[5] != strconv.FormatUint(avail, 10) {
			continue // avail moved between the two requests; retry
		}

		posix := wantLine(t, outFits, "  posix: ")
		wantFits := fmt.Sprintf("  posix: fits: statfs avail %d bytes >= the requested %d bytes", avail, avail)
		if posix != wantFits {
			t.Errorf("request equal to avail = %q, want %q", posix, wantFits)
		}
		if strings.Contains(posix, "blocked") {
			t.Errorf("request equal to avail must not be blocked: %q", posix)
		}

		posix = wantLine(t, outBlocked, "  posix: ")
		wantBlocked := fmt.Sprintf("  posix: blocked: statfs avail is %d bytes, less than the requested %d bytes (short by 1 byte)", avail, avail+1)
		if posix != wantBlocked {
			t.Errorf("request one byte over avail = %q, want %q", posix, wantBlocked)
		}
		return
	}
	t.Fatalf("statfs avail kept moving between snapshots; could not pin the one-byte /dev/shm boundary")
}

type fileLedgerNumbers struct {
	out           string
	code          int
	unlinkedFiles int
	unlinkedBytes uint64
	unlinkedPages uint64
	dirFiles      int
}

var unlinkedLedgerRE = regexp.MustCompile(`(?m)^  unlinked-but-open (\d+) files, (\d+) bytes, page upper bound (\d+) bytes`)

// realFileLedger runs the real code path against the live /proc and /dev/shm
// and pulls the unlinked tally and the directory file count out of the output.
func realFileLedger(t *testing.T, step string) fileLedgerNumbers {
	t.Helper()
	r := runRealReport(t, step)
	m := unlinkedLedgerRE.FindStringSubmatch(r.out)
	if m == nil {
		t.Fatalf("%s: no unlinked-but-open line\n--- output ---\n%s", step, r.out)
	}
	uf, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("%s: unlinked files %q: %v", step, m[1], err)
	}
	ub, err := strconv.ParseUint(m[2], 10, 64)
	if err != nil {
		t.Fatalf("%s: unlinked bytes %q: %v", step, m[2], err)
	}
	up, err := strconv.ParseUint(m[3], 10, 64)
	if err != nil {
		t.Fatalf("%s: unlinked page bound %q: %v", step, m[3], err)
	}
	return fileLedgerNumbers{out: r.out, code: r.code, unlinkedFiles: uf, unlinkedBytes: ub, unlinkedPages: up, dirFiles: r.files}
}

// TestRealDevShmUnlinkedOpenAppearsInFileLedger pins the Day 4 case on a real
// tmpfs: open a file, write N bytes, unlink it while open. The directory
// listing must not change, but the file ledger must show one unlinked file
// with at least N bytes of page upper bound, held by this process. Closing
// the descriptor must remove it from the ledger again.
func TestRealDevShmUnlinkedOpenAppearsInFileLedger(t *testing.T) {
	base := realFileLedger(t, "baseline")
	const n = 8192
	path := filepath.Join("/dev/shm", fmt.Sprintf("shmwhy-day4-unlinked-%d.bin", os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	unlinked := false
	closed := false
	defer func() {
		if !unlinked {
			_ = os.Remove(path)
		}
		if !closed {
			_ = f.Close()
		}
	}()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("lstat %s: no syscall.Stat_t", path)
	}
	ino := uint64(st.Ino)
	if _, err := f.Write(make([]byte, n)); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("unlink %s while open: %v", path, err)
	}
	unlinked = true

	during := realFileLedger(t, "unlinked-open")
	if during.dirFiles != base.dirFiles {
		t.Errorf("directory listing files = %d, want baseline %d: an unlinked-but-open file is not listed", during.dirFiles, base.dirFiles)
	}
	if during.unlinkedFiles != base.unlinkedFiles+1 {
		t.Errorf("unlinked file count = %d, want baseline %d + 1\n--- output ---\n%s", during.unlinkedFiles, base.unlinkedFiles, during.out)
	}
	if during.unlinkedBytes < base.unlinkedBytes+n {
		t.Errorf("unlinked bytes = %d, want at least baseline %d + %d\n--- output ---\n%s", during.unlinkedBytes, base.unlinkedBytes, n, during.out)
	}
	if during.unlinkedPages < base.unlinkedPages+n {
		t.Errorf("unlinked page upper bound = %d, want at least baseline %d + %d (whole pages >= size)\n--- output ---\n%s", during.unlinkedPages, base.unlinkedPages, n, during.out)
	}
	rowRE := regexp.MustCompile(`(?m)^\s*` + strconv.FormatUint(ino, 10) + `\s+\d+\s+\d+\s+` + strconv.Itoa(n) + `\s+` + strconv.Itoa(n) + `\s+unlinked\s+[^\n]*pid ` + strconv.Itoa(os.Getpid()) + `[^\n]*$`)
	if !rowRE.MatchString(during.out) {
		t.Errorf("no unlinked top-files row for inode %d with size/page %d/%d held by pid %d\n--- output ---\n%s", ino, n, n, os.Getpid(), during.out)
	}
	if !strings.Contains(during.out, " (deleted)") {
		t.Errorf("the unlinked row must show the (deleted) path\n--- output ---\n%s", during.out)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	closed = true
	after := realFileLedger(t, "after-close")
	if after.unlinkedFiles != base.unlinkedFiles || after.unlinkedBytes != base.unlinkedBytes || after.unlinkedPages != base.unlinkedPages {
		t.Errorf("after close = %d files / %d bytes / %d pages, want baseline %d / %d / %d\n--- output ---\n%s",
			after.unlinkedFiles, after.unlinkedBytes, after.unlinkedPages, base.unlinkedFiles, base.unlinkedBytes, base.unlinkedPages, after.out)
	}
	// Reverse: the closed inode must disappear from the ledger entirely.
	if regexp.MustCompile(`(?m)^\s*` + strconv.FormatUint(ino, 10) + `\s+\d+\s+\d+\s+`).MatchString(after.out) {
		t.Errorf("closed unlinked inode %d is still listed\n--- output ---\n%s", ino, after.out)
	}
}

// TestRealWantSysVAggreesWithLiveSysctls reads the three live sysctl files
// and the live shm table itself, derives the expected System V verdict for a
// 1-byte request, and demands the printed verdict match it. On this
// container shmall is 18446744073692774399 pages, which saturates when
// multiplied by the page size, so the verdict must be unknown and must not
// say fits.
func TestRealWantSysVAggreesWithLiveSysctls(t *testing.T) {
	ps := uint64(os.Getpagesize())
	readQ := func(name string) (uint64, bool) {
		data, err := os.ReadFile("/proc/sys/kernel/" + name)
		if err != nil {
			return 0, false
		}
		v, err := limits.ParseUint(string(data))
		if err != nil {
			return 0, false
		}
		return v, true
	}
	shmmax, maxOK := readQ("shmmax")
	shmall, allOK := readQ("shmall")
	shmmni, mniOK := readQ("shmmni")

	var segs int
	var usedBytes uint64
	tableOK := false
	if data, err := os.ReadFile("/proc/sysvipc/shm"); err == nil {
		if parsed, err := sysvipc.ParseShmTable(data); err == nil {
			tableOK = true
			segs = len(parsed)
			for _, s := range parsed {
				usedBytes += s.Size
			}
		}
	}

	const n = 1
	saturated := allOK && ps > 0 && shmall > math.MaxUint64/ps
	totalKnown := allOK && ps > 0 && !saturated

	blocked := maxOK && shmmax < n
	if tableOK && mniOK && uint64(segs) >= shmmni {
		blocked = true
	}
	if tableOK && totalKnown {
		total := shmall * ps
		room := uint64(0)
		if usedBytes < total {
			room = total - usedBytes
		}
		if room < n {
			blocked = true
		}
	}
	unknown := !maxOK || !allOK || ps <= 0 || saturated || !mniOK || !tableOK
	expected := "fits"
	if blocked {
		expected = "blocked"
	} else if unknown {
		expected = "unknown"
	}

	out, code := wantReport(t, n)
	sysv := wantLine(t, out, "  sysv: ")
	gotState := strings.TrimPrefix(sysv, "  sysv: ")
	if i := strings.IndexByte(gotState, ':'); i >= 0 {
		gotState = gotState[:i]
	}
	if gotState != expected {
		t.Errorf("sysv verdict = %q, want %q (shmmax=%d known=%v shmall=%d known=%v saturated=%v shmmni=%d known=%v segments=%d table=%v bytes=%d)\n--- output ---\n%s",
			gotState, expected, shmmax, maxOK, shmall, allOK, saturated, shmmni, mniOK, segs, tableOK, usedBytes, out)
	}
	if expected == "unknown" && !blocked {
		if strings.Contains(sysv, "fits") {
			t.Errorf("unknown sysv verdict must not say fits: %q", sysv)
		}
		if code != 3 {
			t.Errorf("unknown verdict exit = %d, want 3", code)
		}
	}
	if saturated && !blocked {
		wantSub := fmt.Sprintf("shmall %d pages of %d bytes saturate at 2^64-1 bytes", shmall, ps)
		if !strings.Contains(sysv, wantSub) {
			t.Errorf("saturated shmall disclosure missing: %q", sysv)
		}
	}
	if blocked && maxOK && shmmax < n {
		wantSub := fmt.Sprintf("shmmax is %d bytes", shmmax)
		if !strings.Contains(sysv, wantSub) {
			t.Errorf("blocked sysv verdict must name the measured shmmax: %q", sysv)
		}
	}
	t.Logf("live sysctls: shmmax=%d(known=%v) shmall=%d(known=%v) saturated=%v shmmni=%d(known=%v) ps=%d segments=%d bytes=%d table=%v -> %s",
		shmmax, maxOK, shmall, allOK, saturated, shmmni, mniOK, ps, segs, usedBytes, tableOK, sysv)
}
