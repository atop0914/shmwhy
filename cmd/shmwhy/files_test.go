//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/atop0914/shmwhy/internal/env"
	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/semmsg"
	"github.com/atop0914/shmwhy/internal/shmfiles"
)

// statIdentity returns the metadata the file ledger identifies a file by.
func statIdentity(t *testing.T, path string) (dev, ino uint64, uid uint32, nlink uint64) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("lstat %s: no syscall.Stat_t", path)
	}
	return uint64(st.Dev), uint64(st.Ino), uint32(st.Uid), uint64(st.Nlink)
}

// writeDevShmFile writes a real regular file under the fixture devshm tree.
// A name containing a subdirectory creates that directory, which keeps it out
// of the top-level listing while its stats stay real.
func (f fixture) writeDevShmFile(t *testing.T, name string, size int) string {
	t.Helper()
	p := filepath.Join(f.devshm, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// addUnlinkedFixture writes a real file in a subdirectory of devshm whose
// name ends in " (deleted)". The top-level listing never shows it, so a fd
// symlink and a maps line are the only ways the ledger can see it, while its
// stat data is genuine.
func (f fixture) addUnlinkedFixture(t *testing.T, name string, size int) (path string, dev, ino uint64, uid uint32, nlink uint64) {
	t.Helper()
	p := f.writeDevShmFile(t, filepath.Join(".gone", name+" (deleted)"), size)
	dev, ino, uid, nlink = statIdentity(t, p)
	return p, dev, ino, uid, nlink
}

func (f fixture) addFD(t *testing.T, pid, fd int, target string) {
	t.Helper()
	dir := filepath.Join(f.proc, strconv.Itoa(pid), "fd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, strconv.Itoa(fd))); err != nil {
		t.Fatal(err)
	}
}

// mapDevColumn renders a stat dev_t the way /proc/<pid>/maps prints it,
// verifying that the production decoder turns it back into the same value.
func mapDevColumn(t *testing.T, dev uint64) string {
	t.Helper()
	major := ((dev >> 8) & 0xfff) | ((dev >> 32) << 12)
	minor := (dev & 0xff) | ((dev >> 12) & 0xffffff00)
	col := fmt.Sprintf("%02x:%02x", major, minor)
	if got, ok := procfs.DecodeMapDev(col); !ok || got != dev {
		t.Fatalf("mapDevColumn(%#x) = %q, decodes to %#x (ok=%v); cannot express this dev in a maps line", dev, col, got, ok)
	}
	return col
}

// addDevShmMap appends one devshm mapping line to a process maps file so the
// existing System V fixture lines stay in place.
func (f fixture) addDevShmMap(t *testing.T, pid int, path string, dev, ino uint64) {
	t.Helper()
	mapsPath := filepath.Join(f.proc, strconv.Itoa(pid), "maps")
	existing, err := os.ReadFile(mapsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	content := string(existing)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += fmt.Sprintf("7a18c5a1c000-7a18c5a1d000 rw-s 00000000 %s %d %s\n", mapDevColumn(t, dev), ino, path)
	writeFile(t, mapsPath, content)
}

// filesSection extracts the file-level ledger block from a full report.
func filesSection(t *testing.T, out string) string {
	t.Helper()
	start := strings.Index(out, "files (inode ledger")
	if start < 0 {
		t.Fatalf("report has no file-level ledger section\n--- output ---\n%s", out)
	}
	rest := out[start:]
	end := len(rest)
	for _, marker := range []string{"\nwant ", "\nincomplete\n"} {
		if i := strings.Index(rest, marker); i >= 0 && i < end {
			end = i
		}
	}
	if end < len(rest) {
		end++ // keep the newline that ended the last section line
	}
	return rest[:end]
}

var filesUnaccountedRE = regexp.MustCompile(`^(  unaccounted: statfs used )\d+( bytes - page upper bound )(\d+)( bytes = )\d+( bytes.*)$`)

// normalizeFilesSection hides only the statfs used input and the difference
// derived from it; the page upper bound and every other number stay exact.
func normalizeFilesSection(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if m := filesUnaccountedRE.FindStringSubmatch(l); m != nil {
			lines[i] = m[1] + "N" + m[2] + m[3] + m[4] + "N" + m[5]
		}
	}
	return strings.Join(lines, "\n")
}

func TestRunFilesEmptyDirectoryAndSectionOrder(t *testing.T) {
	f := newFixture(t)
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	dirIdx := strings.Index(o, "directory ("+f.devshm+")\n")
	filesIdx := strings.Index(o, "files (inode ledger, "+f.devshm+";")
	if dirIdx < 0 || filesIdx < 0 {
		t.Fatalf("missing directory or files section\n--- output ---\n%s", o)
	}
	if filesIdx <= dirIdx {
		t.Errorf("files section must come after the directory section\n--- output ---\n%s", o)
	}
	sec := filesSection(t, o)
	for _, want := range []string{
		"  scan: 2 of 2 processes scanned, 0 fds examined, 0 devshm fd links, 0 devshm mappings, 0 gaps, vanished churn 0 (not gaps), no budget hit\n",
		"  named 0 files, 0 bytes, page upper bound 0 bytes\n",
		"  unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes\n",
		"  by uid: no files with a known owner\n",
		"  top files: none\n",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("files section missing %q\n--- section ---\n%s", want, sec)
		}
	}
	if !regexp.MustCompile(`(?m)^  unaccounted: statfs used \d+ bytes - page upper bound 0 bytes = \d+ bytes \(directory entries, inode metadata and kernel overhead are not in the file ledger\)$`).MatchString(sec) {
		t.Errorf("empty directory unaccounted line not as expected\n--- section ---\n%s", sec)
	}

	// With -want the files section must sit between directory and want.
	out.Reset()
	errBuf.Reset()
	if code := run(append(f.args(), "-want", "100"), &out, &errBuf); code != 0 {
		t.Fatalf("-want 100 exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o = out.String()
	wantIdx := strings.Index(o, "\nwant ")
	if wantIdx < 0 {
		t.Fatalf("-want report has no want section\n--- output ---\n%s", o)
	}
	if fi := strings.Index(o, "\nfiles (inode ledger"); fi < 0 || fi > wantIdx || fi < dirIdx {
		t.Errorf("files section must be between directory (%d) and want (%d), got %d\n--- output ---\n%s", dirIdx, wantIdx, fi, o)
	}
}

func TestRunFilesNamedAndUnlinkedDeduplicatedByInode(t *testing.T) {
	f := newFixture(t)
	namedPath := f.writeDevShmFile(t, "a.bin", 100)
	nDev, nIno, _, _ := statIdentity(t, namedPath)
	upath, uDev, uIno, _, _ := f.addUnlinkedFixture(t, "orphan.bin", 9000)

	// One named file is opened by two pids and mapped by both; one unlinked
	// file is opened by pid 100 and mapped by the same pid.
	f.addFD(t, 100, 4, namedPath)
	f.addFD(t, 100, 5, upath)
	f.addFD(t, 200, 4, namedPath)
	f.addDevShmMap(t, 100, namedPath, nDev, nIno)
	f.addDevShmMap(t, 100, upath, uDev, uIno)
	f.addDevShmMap(t, 200, namedPath, nDev, nIno)

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	sec := filesSection(t, o)

	for _, want := range []string{
		"  scan: 2 of 2 processes scanned, 3 fds examined, 3 devshm fd links, 3 devshm mappings, 0 gaps, vanished churn 0 (not gaps), no budget hit\n",
		"  named 1 files, 100 bytes, page upper bound 4096 bytes\n",
		"  unlinked-but-open 1 files, 9000 bytes, page upper bound 12288 bytes\n",
		"  unaccounted: statfs used ",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("files section missing %q\n--- section ---\n%s", want, sec)
		}
	}
	// The unaccounted line subtracts the deduplicated page bound (4096+12288),
	// not one entry per instance.
	if !regexp.MustCompile(`(?m)^  unaccounted: statfs used \d+ bytes - page upper bound 16384 bytes = \d+ bytes \(directory entries, inode metadata and kernel overhead are not in the file ledger\)$`).MatchString(sec) {
		t.Errorf("page upper bound was not deduplicated to 16384\n--- section ---\n%s", sec)
	}
	uid := strconv.Itoa(os.Getuid())
	if !regexp.MustCompile(`(?m)^\s*` + uid + `\s+2\s+1\s+1\s+9100\s+16384$`).MatchString(sec) {
		t.Errorf("by-uid row for uid %s not as expected (want files 2, named 1, unlinked 1, bytes 9100, pages 16384)\n--- section ---\n%s", uid, sec)
	}
	orphanRow := regexp.MustCompile(`(?m)^\s*` + strconv.FormatUint(uIno, 10) + `\s+` + strconv.FormatUint(uDev, 10) + `\s+` + uid + `\s+9000\s+12288\s+unlinked\s+pid 100\s+` + regexp.QuoteMeta(upath) + `$`)
	orphanIdx := -1
	for _, line := range strings.Split(sec, "\n") {
		if orphanRow.MatchString(line) {
			orphanIdx = strings.Index(sec, line)
		}
	}
	if orphanIdx < 0 {
		t.Errorf("unlinked top row for ino %d (uid %s, 9000 bytes, 12288 page bound, pid 100) missing\n--- section ---\n%s", uIno, uid, sec)
	}
	namedRow := regexp.MustCompile(`(?m)^\s*` + strconv.FormatUint(nIno, 10) + `\s+` + strconv.FormatUint(nDev, 10) + `\s+` + uid + `\s+100\s+4096\s+named\s+pid 100, pid 200\s+` + regexp.QuoteMeta(namedPath) + `$`)
	namedIdx := strings.Index(sec, namedPath)
	if !namedRow.MatchString(sec) || namedIdx < 0 {
		t.Errorf("named top row for ino %d (uid %s, 100 bytes, 4096 page bound, holders pid 100, pid 200) missing\n--- section ---\n%s", nIno, uid, sec)
	}
	if orphanIdx >= 0 && namedIdx >= 0 && orphanIdx > namedIdx {
		t.Errorf("top files must list the 9000-byte file before the 100-byte file")
	}
	if !strings.Contains(sec, "by uid\n") || !strings.Contains(sec, "page upper bound\n") {
		t.Errorf("by-uid table header missing\n--- section ---\n%s", sec)
	}

	// Reverse: the unlinked fixture lives in a subdirectory, so the directory
	// listing stays at one 100-byte file; the unlinked 9000 bytes are not in it.
	if !strings.Contains(o, "  1 files, 0 symlinks (not followed; lstat size counted), 1 directories, 0 other; apparent bytes 100 (regular files and symlink lstat sizes; other entries are not counted)\n") {
		t.Errorf("directory listing should stay at one 100-byte file and one directory\n--- output ---\n%s", o)
	}
	if strings.Contains(o, "apparent bytes 9100") {
		t.Errorf("directory listing must not include the unlinked file\n--- output ---\n%s", o)
	}
	// Reverse: duplicate instances never double the named byte tally.
	if strings.Contains(sec, "named 2 files") || strings.Contains(sec, "named 1 files, 200 bytes") || strings.Contains(sec, "named 1 files, 300 bytes") {
		t.Errorf("named file bytes were counted more than once\n--- section ---\n%s", sec)
	}
	// Reverse: System V totals are unchanged and absent from the files block.
	if !strings.Contains(o, "  bytes 24576 total, 8192 attached\n") {
		t.Errorf("System V totals changed\n--- output ---\n%s", o)
	}
	if strings.Contains(sec, "24576") || strings.Contains(sec, "8192 attached") {
		t.Errorf("System V bytes leaked into the file ledger\n--- section ---\n%s", sec)
	}
}

func TestRunFilesHardlinkAndSymlinkExcluded(t *testing.T) {
	f := newFixture(t)
	a := f.writeDevShmFile(t, "a.bin", 100)
	if err := os.Link(a, filepath.Join(f.devshm, "h.bin")); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := os.Symlink("a.bin", filepath.Join(f.devshm, "s")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	_, ino, _, _ := statIdentity(t, a)

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	sec := filesSection(t, o)
	if !strings.Contains(sec, "  named 1 files, 100 bytes, page upper bound 4096 bytes\n") {
		t.Errorf("hard-linked inodes must count once and symlinks are excluded\n--- section ---\n%s", sec)
	}
	row := regexp.MustCompile(`(?m)^\s*` + strconv.FormatUint(ino, 10) + `\s+\d+\s+\d+\s+100\s+4096\s+named \(hardlink, nlink 2\)\s+none seen\s+` + regexp.QuoteMeta(a) + `$`)
	if !row.MatchString(sec) {
		t.Errorf("hardlink row missing (want source 'named (hardlink, nlink 2)')\n--- section ---\n%s", sec)
	}
	// Reverse: the symlink is never followed, so its name is not a ledger row
	// and the directory section still reports it separately from the files.
	if strings.Contains(sec, filepath.Join(f.devshm, "s")) {
		t.Errorf("a symlink must not appear as a file ledger row\n--- section ---\n%s", sec)
	}
	if strings.Contains(sec, "named 2 files") || strings.Contains(sec, "named 3 files") {
		t.Errorf("hardlink/symlink inflated the named file count\n--- section ---\n%s", sec)
	}
	if !strings.Contains(o, "  2 files, 1 symlinks (not followed; lstat size counted), 0 directories, 0 other; apparent bytes 205 (regular files and symlink lstat sizes; other entries are not counted)\n") {
		t.Errorf("directory section should count 2 files (both hardlink names), 1 symlink with lstat size 5\n--- output ---\n%s", o)
	}
}

func TestRunFilesGapMakesIncompleteAndExit3(t *testing.T) {
	f := newFixture(t)
	f.writeDevShmFile(t, "a.bin", 100)
	// pid 300 has a readable maps file but a non-numeric entry in its fd
	// directory: a real read failure, not process churn.
	writeFile(t, filepath.Join(f.proc, "300", "maps"), "1-2 rw-p 0 08:01 1 /bin/sh\n")
	writeFile(t, filepath.Join(f.proc, "300", "fd", "not-a-fd"), "x")

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 3 {
		t.Fatalf("exit = %d, want 3; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	sec := filesSection(t, o)
	for _, want := range []string{
		"  scan: 3 of 3 processes scanned, 0 fds examined, 0 devshm fd links, 0 devshm mappings, 1 gaps, vanished churn 0 (not gaps), no budget hit\n",
		"  named 1 files, 100 bytes, page upper bound 4096 bytes\n",
		"  unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes (lower bound: the scan is incomplete, unreadable processes may hold more)\n",
		"    (this file list is a lower bound: the listing or scan is incomplete)\n",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("files section missing %q\n--- section ---\n%s", want, sec)
		}
	}
	if !strings.Contains(o, "incomplete\n  - file scan fd directory pid 300: ") {
		t.Errorf("gap problem missing\n--- output ---\n%s", o)
	}
	// Reverse: an incomplete scan must not present the zero as a clean answer.
	if strings.Contains(sec, "top files: none") {
		t.Errorf("incomplete scan with a known file must not say top files: none\n--- section ---\n%s", sec)
	}
	if strings.Contains(o, "incomplete") == false {
		t.Errorf("exit 3 report must be marked incomplete")
	}
	if strings.Contains(sec, "unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes\n") {
		t.Errorf("incomplete scan presented zero unlinked bytes without a lower-bound marker\n--- section ---\n%s", sec)
	}
}

func TestRunFilesChurnIsNotAGap(t *testing.T) {
	f := newFixture(t)
	// pid 300: maps readable, one fd symlink whose target no longer exists
	// (ENOENT is process churn, not a read failure).
	writeFile(t, filepath.Join(f.proc, "300", "maps"), "1-2 rw-p 0 08:01 1 /bin/sh\n")
	f.addFD(t, 300, 5, filepath.Join(f.devshm, "gone.bin (deleted)"))

	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0 (ENOENT churn is not a gap); stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	sec := filesSection(t, o)
	if !strings.Contains(sec, "  scan: 3 of 3 processes scanned, 1 fds examined, 0 devshm fd links, 0 devshm mappings, 0 gaps, vanished churn 1 (not gaps), no budget hit\n") {
		t.Errorf("churn count not as expected\n--- section ---\n%s", sec)
	}
	if strings.Contains(o, "incomplete") {
		t.Errorf("ENOENT churn must not make the report incomplete\n--- output ---\n%s", o)
	}
	// Reverse: the dangling link must not become a file row or an unknown
	// zero-sized file.
	if strings.Contains(sec, "gone.bin") {
		t.Errorf("dangling fd target must not appear in the file ledger\n--- section ---\n%s", sec)
	}
	if !strings.Contains(sec, "  unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes\n") {
		t.Errorf("no file should be observed for dangling churn\n--- section ---\n%s", sec)
	}
}

func TestRunFilesIndependentOfSysVFixture(t *testing.T) {
	f := newFixture(t)
	f.writeDevShmFile(t, "a.bin", 4096)
	var outA, errA bytes.Buffer
	if code := run(f.args(), &outA, &errA); code != 0 {
		t.Fatalf("baseline exit = %d: %s\n%s", code, errA.String(), outA.String())
	}
	secA := filesSection(t, outA.String())

	table := strings.Join([]string{
		testHeader,
		segRow("305419896", "0", "600", "65536", "1", "0"),
	}, "\n") + "\n"
	writeFile(t, filepath.Join(f.proc, "sysvipc", "shm"), table)
	var outB, errB bytes.Buffer
	if code := run(f.args(), &outB, &errB); code != 0 {
		t.Fatalf("second exit = %d: %s\n%s", code, errB.String(), outB.String())
	}
	oB := outB.String()
	if !strings.Contains(oB, "  bytes 65536 total, 65536 attached\n") {
		t.Fatalf("System V fixture change did not take effect\n--- output ---\n%s", oB)
	}
	secB := filesSection(t, oB)
	if normalizeFilesSection(secA) != normalizeFilesSection(secB) {
		t.Errorf("changing the System V table changed the file ledger\n--- A ---\n%s\n--- B ---\n%s", secA, secB)
	}
	// Reverse: the changed SysV byte total never leaks into the files block.
	if strings.Contains(secA, "65536") {
		t.Errorf("SysV bytes leaked into the file ledger\n--- section ---\n%s", secA)
	}
}

func TestRenderFilesExceedsIsLoud(t *testing.T) {
	files := shmfiles.Build(shmfiles.Input{
		DevShm: "/dev/shm",
		Entries: []procfs.DirEntry{
			{Name: "big.bin", Kind: procfs.KindRegular, Dev: 0xac, Ino: 7, UID: 1000, Nlink: 1, Size: 8192},
		},
		StatUsed: 4096, StatUsedKnown: true, PageSize: 4096,
	})
	if !files.Exceeds || files.ExceedsBy != 4096 {
		t.Fatalf("fixture report Exceeds=%v by %d, want true by 4096", files.Exceeds, files.ExceedsBy)
	}
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	if !strings.Contains(o, "  INCONSISTENT: page upper bound 8192 bytes exceeds statfs used 4096 bytes by 4096 bytes (the file ledger and statfs disagree; sparse files can make a size-based page bound overestimate, but the difference is not hidden)\n") {
		t.Errorf("INCONSISTENT line missing\n--- output ---\n%s", o)
	}
	// Reverse: a contradiction must not be printed as an ordinary subtraction.
	if strings.Contains(o, "unaccounted: statfs used") {
		t.Errorf("Exceeds report must not print the normal unaccounted subtraction\n--- output ---\n%s", o)
	}
}

func TestRenderFilesUnknownSizeAndOwner(t *testing.T) {
	files := shmfiles.Build(shmfiles.Input{
		DevShm: "/dev/shm",
		Scan: procfs.FileScan{
			Maps: []procfs.MapRef{{PID: 100, Path: "/dev/shm/gone.bin", Dev: 0xac, Ino: 5}},
		},
		PageSize: 4096,
	})
	if files.Complete() {
		t.Fatalf("maps-only unlinked file must be incomplete (unknown size/owner)")
	}
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	for _, want := range []string{
		"  unlinked-but-open 1 files, 0 bytes, page upper bound 0 bytes; 1 file(s) of unknown size counted in files but not in bytes or page upper bound\n",
		"  files of unknown owner: 1 (mapped but never seen as an open fd: /proc/<pid>/maps records neither owner nor size; not in the uid table)\n",
		"  by uid: no files with a known owner\n",
		"  unaccounted: unknown: statfs used is unknown\n",
		"  - unlinked file ino 5 dev 172 (mapped by pid 100): size and owner unknown: no open fd refers to it and /proc/<pid>/maps records neither\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	if !regexp.MustCompile(`(?m)^\s*5\s+172\s+unknown\s+unknown\s+unknown\s+unlinked\s+pid 100\s+/dev/shm/gone\.bin \(deleted\)$`).MatchString(o) {
		t.Errorf("unknown-size top row not as expected\n--- output ---\n%s", o)
	}
	// Reverse: the unknown-size file must not be entered as a zero-byte row
	// in any uid aggregate or as a 0 page upper bound.
	if strings.Contains(o, "unlinked-but-open 1 files, 0 bytes, page upper bound 0 bytes\n") {
		t.Errorf("unknown-size file was presented as a clean zero-byte entry\n--- output ---\n%s", o)
	}
	if !strings.Contains(o, "incomplete\n") {
		t.Errorf("unknown-size file must be listed under incomplete\n--- output ---\n%s", o)
	}
}

func TestRenderFilesUnknownPageSize(t *testing.T) {
	files := shmfiles.Build(shmfiles.Input{
		DevShm: "/dev/shm",
		Entries: []procfs.DirEntry{
			{Name: "a.bin", Kind: procfs.KindRegular, Dev: 0xac, Ino: 1, UID: 7, Nlink: 1, Size: 100},
		},
		StatUsed: 4096, StatUsedKnown: true, PageSize: 0,
	})
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	for _, want := range []string{
		"  named 1 files, 100 bytes, page upper bound unknown\n",
		"  unaccounted: unknown: page size is unknown, so page upper bounds cannot be computed\n",
		"  - page size is unknown (0 bytes): page upper bounds cannot be computed\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// Reverse: with an unknown page size no page upper bound number may be
	// invented as zero.
	if strings.Contains(o, "page upper bound 0 bytes") {
		t.Errorf("unknown page size must not print a zero page upper bound\n--- output ---\n%s", o)
	}
	if files.Complete() {
		t.Errorf("unknown page size must make the report incomplete")
	}
}

func TestRenderFilesEntriesUnknown(t *testing.T) {
	files := shmfiles.Build(shmfiles.Input{
		DevShm:     "/dev/shm",
		EntriesErr: errors.New("open /dev/shm: permission denied"),
		Scan: procfs.FileScan{
			FDs: []procfs.FDLink{{PID: 100, FD: 4, Target: "/dev/shm/open.bin", Kind: procfs.KindRegular, Dev: 0xac, Ino: 9, UID: 0, Size: 4096, Nlink: 1}},
		},
		StatUsedKnown: false, PageSize: 4096,
	})
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	for _, want := range []string{
		"  named: unknown: open /dev/shm: permission denied\n",
		"  unlinked-but-open 1 files, 4096 bytes, page upper bound 4096 bytes\n",
		"  unaccounted: unknown: the directory listing is unknown, so the file ledger is incomplete\n",
		"    (this file list is a lower bound: the listing or scan is incomplete)\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// Reverse: an unreadable listing is not an empty one.
	if strings.Contains(o, "named 0 files") {
		t.Errorf("unreadable directory listing must not read as zero files\n--- output ---\n%s", o)
	}
	if files.Complete() {
		t.Errorf("unreadable directory listing must be incomplete")
	}
}

func TestRenderFilesTopTenLimit(t *testing.T) {
	entries := make([]procfs.DirEntry, 0, 12)
	for i := 1; i <= 12; i++ {
		entries = append(entries, procfs.DirEntry{
			Name: fmt.Sprintf("f%02d.bin", i), Kind: procfs.KindRegular, Dev: 0xac, Ino: uint64(i), UID: 7, Nlink: 1, Size: uint64(i * 100),
		})
	}
	files := shmfiles.Build(shmfiles.Input{
		DevShm: "/dev/shm", Entries: entries, StatUsed: 1 << 20, StatUsedKnown: true, PageSize: 4096,
	})
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	if !strings.Contains(o, "    showing top 10 of 12 files\n") {
		t.Errorf("top-10 disclosure missing\n--- output ---\n%s", o)
	}
	rows := regexp.MustCompile(`(?m)^\s*(\d+)\s+172\s+7\s+(\d+)\s+\d+\s+named\s+`).FindAllStringSubmatch(o, -1)
	if len(rows) != 10 {
		t.Fatalf("top table has %d rows, want 10\n--- output ---\n%s", len(rows), o)
	}
	if rows[0][2] != "1200" || rows[9][2] != "300" {
		t.Errorf("top rows sizes = %s..%s, want 1200 down to 300 (largest first)", rows[0][2], rows[9][2])
	}
	// Reverse: the two smallest files are not printed and their sizes are
	// not claimed as row entries in the truncated table.
	if strings.Contains(o, "showing top 10 of 11 files") || strings.Contains(o, "showing top 10 of 13 files") {
		t.Errorf("wrong top-10 total\n--- output ---\n%s", o)
	}
	if strings.Contains(o, "\n    1\t172\t7\t100\t") || strings.Contains(o, "\n    2\t172\t7\t200\t") {
		t.Errorf("the truncated top table includes rows beyond the top 10\n--- output ---\n%s", o)
	}
}

func TestRenderFilesIncompleteHoldersAndLowerBound(t *testing.T) {
	files := shmfiles.Build(shmfiles.Input{
		DevShm: "/dev/shm",
		Entries: []procfs.DirEntry{
			{Name: "a.bin", Kind: procfs.KindRegular, Dev: 0xac, Ino: 1, UID: 7, Nlink: 1, Size: 100},
			{Name: "b.bin", Kind: procfs.KindRegular, Dev: 0xac, Ino: 2, UID: 7, Nlink: 1, Size: 50},
		},
		Scan: procfs.FileScan{
			Gaps: []procfs.ScanGap{{PID: 300, Stage: "maps", Reason: "permission denied"}},
		},
		StatUsed: 1 << 20, StatUsedKnown: true, PageSize: 4096,
	})
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	for _, want := range []string{
		"  unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes (lower bound: the scan is incomplete, unreadable processes may hold more)\n",
		"unknown (scan incomplete)",
		"  - file scan maps pid 300: permission denied\n",
		"  unaccounted: statfs used ",
		"unscanned files are also inside this difference",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// Reverse: with an incomplete scan the unaccounted difference must carry
	// the disclosure that unscanned files sit inside it.
	if !strings.Contains(o, "(directory entries, inode metadata and kernel overhead are not in the file ledger; the scan is incomplete so unscanned files are also inside this difference)") {
		t.Errorf("incomplete-scan unaccounted disclosure missing\n--- output ---\n%s", o)
	}
}

func TestRenderFilesSaturatedNumbers(t *testing.T) {
	files := shmfiles.Report{
		DevShm: "/dev/shm", PageSize: 4096, PagesKnown: true, EntriesKnown: true,
		Files: []shmfiles.File{{
			Dev: 0xac, Ino: 1, Named: true, Path: "/dev/shm/a.bin",
			UID: 7, UIDKnown: true, Size: 100, SizeKnown: true, Nlink: 1, NlinkKnown: true,
			PageUpper: ^uint64(0), PageSat: true, PageKnown: true,
		}},
		Named:    shmfiles.Tally{Count: 1, Bytes: ^uint64(0), BytesSat: true, Pages: ^uint64(0), PagesSat: true},
		Total:    shmfiles.Tally{Count: 1, Bytes: ^uint64(0), BytesSat: true, Pages: ^uint64(0), PagesSat: true},
		UIDRows:  []shmfiles.UIDRow{{UID: 7, Files: 1, Named: 1, Bytes: ^uint64(0), BytesSat: true, Pages: ^uint64(0), PagesSat: true}},
		StatUsed: ^uint64(0), StatUsedSat: true, StatUsedKnown: true,
		Accounted: ^uint64(0), AccountedSat: true,
		UnaccountedNote: "statfs used or the page upper bound is saturated at 2^64-1, so the difference cannot be computed",
	}
	var buf bytes.Buffer
	if err := render(&buf, ledger.Report{}, posixshm.Report{}, files, env.Report{}, semmsg.Report{}, nil, nil); err != nil {
		t.Fatalf("render: %v", err)
	}
	o := buf.String()
	for _, want := range []string{
		"  named 1 files, 18446744073709551615 bytes (saturated at 2^64-1), page upper bound 18446744073709551615 bytes (saturated at 2^64-1)\n",
		"  unaccounted: unknown: statfs used or the page upper bound is saturated at 2^64-1, so the difference cannot be computed\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// Reverse: saturated values must never wrap to a small difference.
	if strings.Contains(o, "unaccounted: statfs used 18446744073709551615") {
		t.Errorf("saturated statfs used must not be subtracted\n--- output ---\n%s", o)
	}
}
