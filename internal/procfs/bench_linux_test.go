//go:build linux

package procfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// benchScanTree builds a real procfs-shaped fixture on disk: procs numeric
// process directories, each with a maps file naming a real file under devshm
// and one fd symlink open on that same file. ScanFiles walks it without
// reading the live /proc.
func benchScanTree(tb testing.TB, procs int) (Reader, string) {
	tb.Helper()
	root := tb.TempDir()
	proc := filepath.Join(root, "proc")
	devshm := filepath.Join(root, "devshm")
	if err := os.MkdirAll(devshm, 0o755); err != nil {
		tb.Fatal(err)
	}
	file := filepath.Join(devshm, "bench.bin")
	if err := os.WriteFile(file, make([]byte, 4096), 0o600); err != nil {
		tb.Fatal(err)
	}
	for i := 0; i < procs; i++ {
		dir := filepath.Join(proc, strconv.Itoa(1000+i))
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			tb.Fatal(err)
		}
		maps := "55a000000000-55a000001000 r--p 00000000 08:01 1000 /usr/lib/libc.so.6\n" +
			"7f0000000000-7f0000001000 rw-s 00000000 00:01 0 " + file + "\n"
		if err := os.WriteFile(filepath.Join(dir, "maps"), []byte(maps), 0o644); err != nil {
			tb.Fatal(err)
		}
		if err := os.Symlink(file, filepath.Join(dir, "fd", "3")); err != nil {
			tb.Fatal(err)
		}
	}
	return Reader{Proc: proc, Sys: filepath.Join(root, "sys")}, devshm
}

// checkScanBench is the benchmark's premise assertion: a clean scan of the
// fixture must see every process, every fd and every mapping, with no gaps
// and no budget hit.
func checkScanBench(scan FileScan, wantProcs, wantFDs, wantMaps int) error {
	if len(scan.Gaps) != 0 {
		return fmt.Errorf("gaps = %d (%v), want 0", len(scan.Gaps), scan.Gaps)
	}
	if scan.BudgetHit != "" {
		return fmt.Errorf("budget hit: %s", scan.BudgetHit)
	}
	if scan.ProcsSeen != wantProcs || scan.ProcsScanned != wantProcs {
		return fmt.Errorf("procs seen/scanned = %d/%d, want %d/%d", scan.ProcsSeen, scan.ProcsScanned, wantProcs, wantProcs)
	}
	if scan.ProcsVanished != 0 || scan.FDDirsGone != 0 || scan.FDsVanished != 0 {
		return fmt.Errorf("churn = %d/%d/%d, want 0/0/0", scan.ProcsVanished, scan.FDDirsGone, scan.FDsVanished)
	}
	if scan.MapsMalformed != 0 {
		return fmt.Errorf("maps malformed = %d, want 0", scan.MapsMalformed)
	}
	if len(scan.FDs) != wantFDs || scan.FDsSeen != wantFDs {
		return fmt.Errorf("fds seen/under-devshm = %d/%d, want %d/%d", scan.FDsSeen, len(scan.FDs), wantFDs, wantFDs)
	}
	if len(scan.Maps) != wantMaps {
		return fmt.Errorf("maps under devshm = %d, want %d", len(scan.Maps), wantMaps)
	}
	return nil
}

var benchScanSink FileScan

func BenchmarkScanFiles(b *testing.B) {
	r, devshm := benchScanTree(b, 8)
	if err := checkScanBench(ScanFiles(r, devshm, FileScanBudget{}), 8, 8, 8); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		benchScanSink = ScanFiles(r, devshm, FileScanBudget{})
	}
}

func TestBenchScanPremiseRejectsWrongShape(t *testing.T) {
	r, devshm := benchScanTree(t, 8)
	if err := checkScanBench(ScanFiles(r, devshm, FileScanBudget{}), 8, 8, 8); err != nil {
		t.Fatalf("valid fixture rejected: %v", err)
	}
	if err := checkScanBench(ScanFiles(r, devshm, FileScanBudget{}), 7, 8, 8); err == nil {
		t.Error("checkScanBench accepted the wrong process count")
	}
	if err := checkScanBench(ScanFiles(r, devshm, FileScanBudget{}), 8, 8, 7); err == nil {
		t.Error("checkScanBench accepted the wrong map count")
	}
	// A scan of a missing proc root reports a gap and must be rejected.
	missing := Reader{Proc: filepath.Join(t.TempDir(), "absent"), Sys: devshm}
	if err := checkScanBench(ScanFiles(missing, devshm, FileScanBudget{}), 0, 0, 0); err == nil {
		t.Error("checkScanBench accepted a scan with gaps")
	}
}
