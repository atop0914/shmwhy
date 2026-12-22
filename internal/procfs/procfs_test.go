package procfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPIDsListsNumericEntriesAscending(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"300", "self", "100", "cpuinfo", "20"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "uptime"), []byte("1 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := Reader{Proc: dir, Sys: dir}
	pids, err := r.PIDs()
	if err != nil {
		t.Fatalf("PIDs: %v", err)
	}
	want := []int{20, 100, 300}
	if len(pids) != len(want) {
		t.Fatalf("PIDs = %v, want %v", pids, want)
	}
	for i := range want {
		if pids[i] != want[i] {
			t.Fatalf("PIDs = %v, want %v", pids, want)
		}
	}
}

func TestPIDsUnreadableRootIsAnError(t *testing.T) {
	r := Reader{Proc: filepath.Join(t.TempDir(), "nope"), Sys: t.TempDir()}
	if pids, err := r.PIDs(); err == nil {
		t.Fatalf("PIDs on missing root = %v, want error", pids)
	}
}

func TestReaderUsesBothRoots(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	if err := os.MkdirAll(filepath.Join(proc, "sysvipc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proc, "42"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sys, "kernel"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "sysvipc", "shm"), []byte("TABLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "42", "maps"), []byte("MAPS\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sys, "kernel", "shmmax"), []byte("4096\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := Reader{Proc: proc, Sys: sys}
	if got, err := r.ShmTable(); err != nil || string(got) != "TABLE\n" {
		t.Errorf("ShmTable = %q, %v", got, err)
	}
	if got, err := r.Maps(42); err != nil || string(got) != "MAPS\n" {
		t.Errorf("Maps = %q, %v", got, err)
	}
	if got, err := r.Sysctl("shmmax"); err != nil || string(got) != "4096\n" {
		t.Errorf("Sysctl = %q, %v", got, err)
	}
	if _, err := r.Sysctl("no-such-sysctl"); err == nil {
		t.Error("Sysctl on a missing name: want error")
	}
	if _, err := r.Maps(43); err == nil {
		t.Error("Maps on a missing pid: want error")
	}
}
