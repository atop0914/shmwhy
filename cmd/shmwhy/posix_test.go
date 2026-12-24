package main

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/procfs"
)

var (
	capacityRE = regexp.MustCompile(`(?m)^  total (\d+) bytes( \(saturated at 2\^64-1\))?, used (\d+) bytes( \(saturated at 2\^64-1\))?, avail (\d+) bytes( \(saturated at 2\^64-1\))? \(block size (\d+)\)$`)
	entriesRE  = regexp.MustCompile(`(?m)^  (\d+) files, (\d+) symlinks \(not followed; lstat size counted\), (\d+) directories, (\d+) other; apparent bytes (\d+) \(regular files and symlink lstat sizes; other entries are not counted\)$`)
)

func expectedFS(t *testing.T, path string) procfs.FSStat {
	t.Helper()
	st, err := procfs.StatFS(path)
	if err != nil {
		t.Fatalf("StatFS(%s): %v", path, err)
	}
	return st
}

func writeMountInfoLine(t *testing.T, f fixture, line string) {
	t.Helper()
	writeFile(t, filepath.Join(f.proc, "self", "mountinfo"), line+"\n")
}

func testMulSat(a, b uint64) (uint64, bool) {
	if a != 0 && b > math.MaxUint64/a {
		return math.MaxUint64, true
	}
	return a * b, false
}

func TestRunPosixSectionOnCompleteFixture(t *testing.T) {
	f := newFixture(t)
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()

	for _, want := range []string{
		"posix shared memory (" + f.devshm + "; a separate ledger: SysV bytes are not counted here and these bytes are not in the SysV totals)\n",
		"mount\n  mountpoint " + f.devshm + ": fstype tmpfs, source shm\n",
		"  size=: not declared in the mount options\n",
		"capacity (statfs)\n",
		"directory (" + f.devshm + ")\n",
		"  note: unlinked-but-open files are not in this directory listing and are not counted here\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}

	raw := expectedFS(t, f.devshm)
	total, totSat := testMulSat(raw.Blocks, raw.Bsize)
	used, usedSat := testMulSat(raw.Blocks-raw.Bfree, raw.Bsize)
	avail, availSat := testMulSat(raw.Bavail, raw.Bsize)
	m := capacityRE.FindStringSubmatch(o)
	if m == nil {
		t.Fatalf("capacity line not found\n--- output ---\n%s", o)
	}
	checkNum := func(label, got, want string, satGot, satWant bool) {
		t.Helper()
		if got != want || satGot != satWant {
			t.Errorf("%s = %s (saturated=%v), want %s (saturated=%v)", label, got, satGot, want, satWant)
		}
	}
	checkNum("total", m[1], strconv.FormatUint(total, 10), m[2] != "", totSat)
	checkNum("used", m[3], strconv.FormatUint(used, 10), m[4] != "", usedSat)
	checkNum("avail", m[5], strconv.FormatUint(avail, 10), m[6] != "", availSat)
	if m[7] != strconv.FormatUint(raw.Bsize, 10) {
		t.Errorf("block size = %s, want %d", m[7], raw.Bsize)
	}
	if !strings.Contains(o, "  inodes: "+strconv.FormatUint(raw.Files-raw.Ffree, 10)+" used, "+strconv.FormatUint(raw.Ffree, 10)+" free, "+strconv.FormatUint(raw.Files, 10)+" total\n") {
		t.Errorf("inode line does not match statfs\n--- output ---\n%s", o)
	}
	if !strings.Contains(o, "  0 files, 0 symlinks (not followed; lstat size counted), 0 directories, 0 other; apparent bytes 0 (regular files and symlink lstat sizes; other entries are not counted)\n") {
		t.Errorf("empty directory line not as expected\n--- output ---\n%s", o)
	}
}

func TestRunPosixSizeEqualSaysMatches(t *testing.T) {
	f := newFixture(t)
	raw := expectedFS(t, f.devshm)
	total, sat := testMulSat(raw.Blocks, raw.Bsize)
	if sat {
		t.Fatalf("test filesystem total saturates; cannot construct an equal declared size")
	}
	declared := strconv.FormatUint(total, 10)
	writeMountInfoLine(t, f, mountLine(f.devshm, "tmpfs", "shm", "rw,size="+declared))

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	want := "  size=" + declared + " = " + declared + " bytes: matches the statfs total " + declared + "\n"
	if !strings.Contains(o, want) {
		t.Errorf("output missing %q\n--- output ---\n%s", want, o)
	}
}

func TestRunPosixSizeDiffersNeverSaysMatches(t *testing.T) {
	f := newFixture(t)
	raw := expectedFS(t, f.devshm)
	total, sat := testMulSat(raw.Blocks, raw.Bsize)
	declaredBytes := total + 1
	if sat || declaredBytes == 0 {
		declaredBytes = total - 1
	}
	declared := strconv.FormatUint(declaredBytes, 10)
	writeMountInfoLine(t, f, mountLine(f.devshm, "tmpfs", "shm", "rw,size="+declared))

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	want := "  size=" + declared + " = " + declared + " bytes: differs from the statfs total " + strconv.FormatUint(total, 10)
	if !strings.Contains(o, want) {
		t.Errorf("output missing %q\n--- output ---\n%s", want, o)
	}
	if strings.Contains(o, "matches") {
		t.Errorf("a differing size= must not print matches anywhere\n--- output ---\n%s", o)
	}
}

func TestRunPosixNonTmpfsNeverClaimsTmpfs(t *testing.T) {
	f := newFixture(t)
	// The size= option on a non-tmpfs mount must not be read as a tmpfs
	// declaration, and no 64 MiB default may appear.
	writeMountInfoLine(t, f, mountLine(f.devshm, "ext4", "/dev/sda1", "rw,size=64m"))

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	for _, want := range []string{
		"  mountpoint " + f.devshm + ": fstype ext4, source /dev/sda1\n",
		"  size= option: not applicable (fstype ext4 is not tmpfs; no size= default is assumed)\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	for _, forbid := range []string{
		"fstype tmpfs",
		"matches the statfs total",
		"size=65536k",
		"size=64m =",
	} {
		if strings.Contains(o, forbid) {
			t.Errorf("non-tmpfs mount output must not contain %q\n--- output ---\n%s", forbid, o)
		}
	}
}

func TestRunPosixMissingDevShmIsUnknownNotZero(t *testing.T) {
	f := newFixture(t)
	missing := filepath.Join(filepath.Dir(f.devshm), "missing-shm")
	args := []string{"-proc", f.proc, "-sys", f.sys, "-devshm", missing}

	var out, errBuf bytes.Buffer
	if code := run(args, &out, &errBuf); code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	for _, want := range []string{
		"  mountpoint " + missing + ": not listed in mountinfo\n",
		"capacity (statfs)\n  unknown: ",
		"directory (" + missing + ")\n  unknown: open ",
		"incomplete\n",
		"  - statfs " + missing + ": ",
		"  - entries " + missing + ": open ",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	for _, forbid := range []string{
		"apparent bytes",
	} {
		if strings.Contains(o, forbid) {
			t.Errorf("missing /dev/shm output must not contain %q\n--- output ---\n%s", forbid, o)
		}
	}
	for _, re := range []string{
		`(?m)^\s*total\s+0\s`,
		`(?:\s|^)0 bytes\b`,
		`(?:\s|^)0 files\b`,
	} {
		if regexp.MustCompile(re).MatchString(o) {
			t.Errorf("missing /dev/shm output matches forbidden %s\n--- output ---\n%s", re, o)
		}
	}
	if strings.Contains(o, "mountinfo unknown") {
		t.Errorf("readable mountinfo should not be reported as unknown\n--- output ---\n%s", o)
	}
}

func TestRunPosixDevShmIsAFileEntriesFail(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(f.devshm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.devshm, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	for _, want := range []string{
		"capacity (statfs)\n  total ",
		"directory (" + f.devshm + ")\n  unknown: ",
		"incomplete\n  - entries " + f.devshm + ": ",
		"  note: unlinked-but-open files are not in this directory listing and are not counted here\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	if strings.Contains(o, "0 files") || strings.Contains(o, "apparent bytes") {
		t.Errorf("unreadable directory must not be printed as an empty one\n--- output ---\n%s", o)
	}
}

func TestRunPosixMountInfoUnreadable(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.proc, "self", "mountinfo")); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	for _, want := range []string{
		"mount\n  mountinfo unknown: open ",
		"capacity (statfs)\n  total ",
		"incomplete\n",
		"  - mountinfo: open ",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	for _, forbid := range []string{
		"fstype tmpfs",
		"size=",
		"matches the statfs total",
	} {
		if strings.Contains(o, forbid) {
			t.Errorf("unreadable mountinfo output must not contain %q\n--- output ---\n%s", forbid, o)
		}
	}
}

func TestRunPosixDoesNotMixSysVAndDevShmLedgers(t *testing.T) {
	f := newFixture(t)
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	if !strings.Contains(o, "bytes 24576 total, 8192 attached") {
		t.Fatalf("SysV fixture total missing:\n%s", o)
	}
	// The POSIX capacity numbers must be exactly statfs-derived, with no
	// SysV bytes folded in (the fixture's SysV total is 24576 and non-zero).
	raw := expectedFS(t, f.devshm)
	used, usedSat := testMulSat(raw.Blocks-raw.Bfree, raw.Bsize)
	total, totalSat := testMulSat(raw.Blocks, raw.Bsize)
	m := capacityRE.FindStringSubmatch(o)
	if m == nil {
		t.Fatalf("capacity line not found\n%s", o)
	}
	if m[1] != strconv.FormatUint(total, 10) || (m[2] != "") != totalSat {
		t.Errorf("POSIX total = %s, want statfs-only %d (saturated=%v)", m[1], total, totalSat)
	}
	if m[3] != strconv.FormatUint(used, 10) || (m[4] != "") != usedSat {
		t.Errorf("POSIX used = %s, want statfs-only %d (saturated=%v)", m[3], used, usedSat)
	}
	if !strings.Contains(o, "a separate ledger: SysV bytes are not counted here and these bytes are not in the SysV totals") {
		t.Errorf("POSIX section must state the two ledgers are separate\n%s", o)
	}
}

func TestRunPosixEntriesAccountRealFiles(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.devshm, "a"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.devshm, "b"), make([]byte, 50), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(f.devshm, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.devshm, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	m := entriesRE.FindStringSubmatch(o)
	if m == nil {
		t.Fatalf("entries line not found\n--- output ---\n%s", o)
	}
	// The symlink contributes its lstat size (1 = len("a")), not the
	// target's 100 bytes; the directory contributes neither count nor bytes.
	if m[1] != "2" || m[2] != "1" || m[3] != "1" || m[4] != "0" || m[5] != "151" {
		t.Errorf("entries = %v, want 2 files, 1 symlink, 1 dir, 0 other, 151 bytes", m[1:6])
	}
	if !strings.Contains(o, "  note: unlinked-but-open files are not in this directory listing and are not counted here\n") {
		t.Errorf("entries disclosure missing\n%s", o)
	}
}

func TestRenderPosixSaturationIsDisclosed(t *testing.T) {
	var buf bytes.Buffer
	pos := posixshm.Report{
		DevShm: "/dev/shm",
		Stat: posixshm.FSStat{
			Known: true, Bsize: 4096,
			Total: math.MaxUint64, TotalSat: true,
			Used: math.MaxUint64, UsedSat: true,
			Avail: math.MaxUint64, AvailSat: true,
			InodesTotal: 10, InodesFree: 9, InodesUsed: 1,
		},
		Entries: posixshm.Entries{Known: true, Files: 1, Bytes: math.MaxUint64, BytesSat: true},
	}
	if err := render(&buf, ledger.Report{}, pos, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	if strings.Count(o, "saturated at 2^64-1") != 4 {
		t.Errorf("want 4 saturation disclosures (total, used, avail, entries bytes)\n--- output ---\n%s", o)
	}
	if !strings.Contains(o, "total 18446744073709551615 bytes (saturated at 2^64-1)") {
		t.Errorf("saturated total not disclosed\n%s", o)
	}
}
