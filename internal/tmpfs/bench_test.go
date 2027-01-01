package tmpfs

import (
	"fmt"
	"strings"
	"testing"
)

// benchMountInfo builds a realistic /proc/self/mountinfo body: 40 unrelated
// mounts followed by the captured /dev/shm line, so the benchmark measures
// both the scan through unrelated lines and the hit.
func benchMountInfo() []byte {
	lines := make([]string, 0, 41)
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("%d %d 0:%d / /mnt/bench%d rw,relatime - tmpfs tmpfs rw,size=%dk",
			100+i, 99+i, i+1, i, 64))
	}
	lines = append(lines, realDevShmLine)
	return []byte(strings.Join(lines, "\n") + "\n")
}

// checkMountBench is the benchmark's premise assertion: the /dev/shm line
// must be found and carry the documented fstype, source and declared size.
func checkMountBench(data []byte, mountPoint string) error {
	m := ParseMountInfo(data, mountPoint)
	if !m.Found {
		return fmt.Errorf("mount point %q not found", mountPoint)
	}
	if m.Reason != "" {
		return fmt.Errorf("unexpected reason %q", m.Reason)
	}
	if m.Fstype != "tmpfs" || m.Source != "shm" || m.MountPoint != "/dev/shm" {
		return fmt.Errorf("fstype/source/mountpoint = %q/%q/%q, want tmpfs/shm//dev/shm", m.Fstype, m.Source, m.MountPoint)
	}
	if !m.SizeDeclared || m.DeclaredSize != "65536k" {
		return fmt.Errorf("declared size = (%v, %q), want (true, 65536k)", m.SizeDeclared, m.DeclaredSize)
	}
	return nil
}

func BenchmarkParseMountInfo(b *testing.B) {
	data := benchMountInfo()
	if err := checkMountBench(data, "/dev/shm"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = ParseMountInfo(data, "/dev/shm")
	}
}

func TestBenchMountPremiseRejectsWrongShape(t *testing.T) {
	if err := checkMountBench(benchMountInfo(), "/dev/shm"); err != nil {
		t.Fatalf("valid premise rejected: %v", err)
	}
	if err := checkMountBench(benchMountInfo(), "/dev/shm-absent"); err == nil {
		t.Error("checkMountBench accepted a missing mount point")
	}
	changed := strings.Replace(realDevShmLine, "size=65536k", "size=1024k", 1)
	if err := checkMountBench([]byte(changed+"\n"), "/dev/shm"); err == nil {
		t.Error("checkMountBench accepted a different declared size")
	}
	if err := checkMountBench([]byte("garbage\n"), "/dev/shm"); err == nil {
		t.Error("checkMountBench accepted unparseable input")
	}
}
