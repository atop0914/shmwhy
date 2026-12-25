//go:build linux

package procfs

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeTree builds a captured procfs root and a real devshm directory so a
// scan can be exercised without the live kernel. Regular files in devshm
// give real stat metadata; fd entries are symlinks whose readlink text and
// stat target mimic /proc/<pid>/fd/<n>.
type fakeTree struct {
	root   string
	proc   string
	devshm string
}

func newFakeTree(t *testing.T) fakeTree {
	t.Helper()
	root := t.TempDir()
	tr := fakeTree{
		root:   root,
		proc:   filepath.Join(root, "proc"),
		devshm: filepath.Join(root, "devshm"),
	}
	for _, d := range []string{tr.proc, tr.devshm} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

func (tr fakeTree) mkpid(t *testing.T, pid int, maps string) string {
	t.Helper()
	dir := filepath.Join(tr.proc, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if maps != "" {
		if err := os.WriteFile(filepath.Join(dir, "maps"), []byte(maps), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func (tr fakeTree) mkfd(t *testing.T, pid, fd int, target string) {
	t.Helper()
	fdDir := filepath.Join(tr.proc, strconv.Itoa(pid), "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(fdDir, strconv.Itoa(fd))); err != nil {
		t.Fatal(err)
	}
}

func (tr fakeTree) writeFile(t *testing.T, name string, size int) string {
	t.Helper()
	p := filepath.Join(tr.devshm, name)
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func mapLineFor(devCol, ino, p string) string {
	return "7a18c5a1c000-7a18c5a1d000 rw-s 00000000 " + devCol + " " + ino + " " + p
}

func TestScanFilesReadsFDsWithMetadataAndDevShmMaps(t *testing.T) {
	tr := newFakeTree(t)
	named := tr.writeFile(t, "named.bin", 100)
	// A real file whose literal name ends in " (deleted)" lets an ordinary
	// symlink produce both a " (deleted)" readlink text and a successful
	// stat, mimicking a real unlinked-but-open fd.
	deletedName := "orphan.bin (deleted)"
	deleted := tr.writeFile(t, deletedName, 9000)
	sub := filepath.Join(tr.devshm, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(tr.root, "outside.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	maps := strings.Join([]string{
		mapLineFor("00:ac", "2", named),
		mapLineFor("00:ac", "3", deleted),
		mapLineFor("08:01", "9", outside),
		"7a18c5a1c000-7a18c5a1d000 rw-p 00000000 08:01 11",
		mapLineFor("zz:01", "5", filepath.Join(tr.devshm, "bad-dev")),
	}, "\n") + "\n"
	tr.mkpid(t, 100, maps)
	tr.mkfd(t, 100, 4, named)
	tr.mkfd(t, 100, 7, deleted)
	tr.mkfd(t, 100, 9, outside)
	tr.mkfd(t, 100, 10, sub)

	maps200 := mapLineFor("00:ac", "2", named) + "\n"
	tr.mkpid(t, 200, maps200)
	if err := os.MkdirAll(filepath.Join(tr.proc, "200", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}

	scan := ScanFiles(Reader{Proc: tr.proc, Sys: tr.root}, tr.devshm, FileScanBudget{})
	if len(scan.Gaps) != 0 {
		t.Fatalf("Gaps = %+v, want none", scan.Gaps)
	}
	if scan.BudgetHit != "" {
		t.Errorf("BudgetHit = %q, want empty", scan.BudgetHit)
	}
	if scan.ProcsSeen != 2 || scan.ProcsScanned != 2 || scan.ProcsVanished != 0 || scan.FDDirsGone != 0 {
		t.Errorf("process counts = seen %d scanned %d vanished %d fd-dirs-gone %d", scan.ProcsSeen, scan.ProcsScanned, scan.ProcsVanished, scan.FDDirsGone)
	}
	if scan.FDsSeen != 4 {
		t.Errorf("FDsSeen = %d, want 4", scan.FDsSeen)
	}
	if len(scan.FDs) != 2 {
		t.Fatalf("FDs = %+v, want 2 devshm regular files (outside file and directory skipped)", scan.FDs)
	}
	// FD order is directory name order ("4" then "7").
	if scan.FDs[0].PID != 100 || scan.FDs[0].FD != 4 || scan.FDs[0].Target != named {
		t.Errorf("FDs[0] identity = pid %d fd %d target %q, want pid 100 fd 4 target %q", scan.FDs[0].PID, scan.FDs[0].FD, scan.FDs[0].Target, named)
	}
	if scan.FDs[0].Kind != KindRegular || scan.FDs[0].Size != 100 || scan.FDs[0].Ino == 0 || scan.FDs[0].Dev == 0 {
		t.Errorf("FDs[0] metadata = %+v, want regular size 100 with real dev/ino", scan.FDs[0])
	}
	if scan.FDs[1].FD != 7 || scan.FDs[1].Target != deleted || scan.FDs[1].Size != 9000 {
		t.Errorf("FDs[1] = %+v, want fd 7 target %q size 9000", scan.FDs[1], deleted)
	}
	if !strings.HasSuffix(scan.FDs[1].Target, " (deleted)") {
		t.Errorf("FDs[1].Target = %q, want the (deleted) suffix kept", scan.FDs[1].Target)
	}

	if scan.MapsMalformed != 1 {
		t.Errorf("MapsMalformed = %d, want 1", scan.MapsMalformed)
	}
	if len(scan.Maps) != 3 {
		t.Fatalf("Maps = %+v, want 3 devshm lines (pid 100 named+deleted, pid 200 named)", scan.Maps)
	}
	// Ordered by pid then line order.
	if scan.Maps[0].PID != 100 || scan.Maps[0].Path != named || scan.Maps[0].Dev != 172 || scan.Maps[0].Ino != 2 {
		t.Errorf("Maps[0] = %+v", scan.Maps[0])
	}
	if scan.Maps[1].PID != 100 || scan.Maps[1].Path != deleted || scan.Maps[1].Ino != 3 {
		t.Errorf("Maps[1] = %+v", scan.Maps[1])
	}
	if scan.Maps[2].PID != 200 || scan.Maps[2].Path != named || scan.Maps[2].Ino != 2 {
		t.Errorf("Maps[2] = %+v", scan.Maps[2])
	}
}

func TestScanFilesChurnIsCountedNotAGap(t *testing.T) {
	tr := newFakeTree(t)
	target := tr.writeFile(t, "a.bin", 10)
	// pid 100: listed but its maps vanished (process exit race).
	tr.mkpid(t, 100, "")
	// pid 200: maps readable, fd directory missing.
	tr.mkpid(t, 200, mapLineFor("00:ac", "2", target)+"\n")
	// pid 300: maps readable, fd directory exists but holds a dangling
	// symlink into devshm: readlink succeeds, stat gets ENOENT.
	tr.mkpid(t, 300, mapLineFor("00:ac", "2", target)+"\n")
	tr.mkfd(t, 300, 5, filepath.Join(tr.devshm, "gone.bin (deleted)"))

	scan := ScanFiles(Reader{Proc: tr.proc, Sys: tr.root}, tr.devshm, FileScanBudget{})
	if len(scan.Gaps) != 0 {
		t.Fatalf("Gaps = %+v, want none (ENOENT churn is not a gap)", scan.Gaps)
	}
	if scan.ProcsVanished != 1 || scan.FDDirsGone != 1 || scan.FDsVanished != 1 {
		t.Errorf("churn counts = vanished processes %d, fd dirs gone %d, fds vanished %d; want 1/1/1",
			scan.ProcsVanished, scan.FDDirsGone, scan.FDsVanished)
	}
	if scan.ProcsSeen != 3 || scan.ProcsScanned != 3 {
		t.Errorf("ProcsSeen/Scanned = %d/%d, want 3/3", scan.ProcsSeen, scan.ProcsScanned)
	}
	if len(scan.FDs) != 0 {
		t.Errorf("FDs = %+v, want none for dangling links", scan.FDs)
	}
	if len(scan.Maps) != 2 {
		t.Errorf("Maps = %+v, want 2 parsed refs", scan.Maps)
	}
}

func TestScanFilesReadFailuresBecomeGaps(t *testing.T) {
	tr := newFakeTree(t)
	// pid 100: maps is a directory (EISDIR) and fd is a regular file (ENOTDIR).
	dir100 := tr.mkpid(t, 100, "")
	if err := os.MkdirAll(filepath.Join(dir100, "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir100, "fd"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	// pid 200: fd directory contains a non-numeric entry.
	dir200 := tr.mkpid(t, 200, "1-2 rw-p 0 08:01 1 /bin/sh\n")
	fd200 := filepath.Join(dir200, "fd")
	if err := os.MkdirAll(fd200, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fd200, "x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	scan := ScanFiles(Reader{Proc: tr.proc, Sys: tr.root}, tr.devshm, FileScanBudget{})
	stages := map[string]int{}
	for _, g := range scan.Gaps {
		stages[g.Stage+"@"+strconv.Itoa(g.PID)]++
		if g.Reason == "" {
			t.Errorf("gap %+v has empty reason", g)
		}
	}
	for _, want := range []string{"maps@100", "fd directory@100", "fd directory@200"} {
		if stages[want] != 1 {
			t.Errorf("gaps = %+v, want one %s", scan.Gaps, want)
		}
	}
	if len(scan.Gaps) != 3 {
		t.Errorf("gaps = %+v, want exactly 3", scan.Gaps)
	}
}

func TestScanFilesProcessListFailureIsAWholeScanGap(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-proc")
	scan := ScanFiles(Reader{Proc: missing, Sys: missing}, "/dev/shm", FileScanBudget{})
	if len(scan.Gaps) != 1 || scan.Gaps[0].Stage != "process list" || scan.Gaps[0].PID != 0 || scan.Gaps[0].Reason == "" {
		t.Fatalf("Gaps = %+v, want one process list gap with a reason", scan.Gaps)
	}
	if len(scan.FDs) != 0 || len(scan.Maps) != 0 {
		t.Errorf("failed scan kept data: %+v", scan)
	}
}

func TestScanFilesProcessBudgetReportsAndStops(t *testing.T) {
	tr := newFakeTree(t)
	target := tr.writeFile(t, "a.bin", 10)
	for _, pid := range []int{100, 200, 300} {
		tr.mkpid(t, pid, mapLineFor("00:ac", "2", target)+"\n")
		tr.mkfd(t, pid, 4, target)
	}
	scan := ScanFiles(Reader{Proc: tr.proc, Sys: tr.root}, tr.devshm, FileScanBudget{MaxProcs: 2})
	if scan.ProcsSeen != 3 || scan.ProcsScanned != 2 {
		t.Errorf("ProcsSeen/Scanned = %d/%d, want 3/2", scan.ProcsSeen, scan.ProcsScanned)
	}
	if !strings.Contains(scan.BudgetHit, "process budget reached") || !strings.Contains(scan.BudgetHit, "2 of 3") {
		t.Errorf("BudgetHit = %q, want process budget naming 2 of 3", scan.BudgetHit)
	}
	for _, f := range scan.FDs {
		if f.PID == 300 {
			t.Errorf("process 300 was scanned after the process budget hit: %+v", f)
		}
	}
	if len(scan.FDs) != 2 {
		t.Errorf("FDs = %d, want 2 (one per scanned process)", len(scan.FDs))
	}
}

func TestScanFilesFDBudgetReportsAndStops(t *testing.T) {
	tr := newFakeTree(t)
	a := tr.writeFile(t, "a.bin", 10)
	b := tr.writeFile(t, "b.bin", 20)
	c := tr.writeFile(t, "c.bin", 30)
	tr.mkpid(t, 100, "1-2 rw-p 0 08:01 1 /bin/sh\n")
	tr.mkfd(t, 100, 4, a)
	tr.mkfd(t, 100, 5, b)
	tr.mkfd(t, 100, 6, c)

	scan := ScanFiles(Reader{Proc: tr.proc, Sys: tr.root}, tr.devshm, FileScanBudget{MaxFDs: 2})
	if scan.FDsSeen != 2 || len(scan.FDs) != 2 {
		t.Errorf("FDsSeen=%d FDs=%d, want 2/2", scan.FDsSeen, len(scan.FDs))
	}
	if !strings.Contains(scan.BudgetHit, "fd budget reached") || !strings.Contains(scan.BudgetHit, "limit 2") {
		t.Errorf("BudgetHit = %q, want fd budget naming limit 2", scan.BudgetHit)
	}

	// Exactly at the limit must not report a budget hit: the cap was not
	// crossed and every entry was examined.
	scan = ScanFiles(Reader{Proc: tr.proc, Sys: tr.root}, tr.devshm, FileScanBudget{MaxFDs: 3})
	if scan.BudgetHit != "" || scan.FDsSeen != 3 || len(scan.FDs) != 3 {
		t.Errorf("exact-limit scan = BudgetHit %q, FDsSeen %d, FDs %d; want no hit and 3/3", scan.BudgetHit, scan.FDsSeen, len(scan.FDs))
	}
}
