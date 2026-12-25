package procfs

import (
	"os"
	"path/filepath"
	"reflect"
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

func TestMountInfoReadsSelfMountinfo(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := "1 0 0:1 / / rw - overlay overlay rw\n"
	if err := os.WriteFile(filepath.Join(proc, "self", "mountinfo"), []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	r := Reader{Proc: proc, Sys: filepath.Join(root, "sys")}
	got, err := r.MountInfo()
	if err != nil || string(got) != want {
		t.Fatalf("MountInfo = %q, %v; want %q", got, err, want)
	}
	if _, err := (Reader{Proc: filepath.Join(root, "missing"), Sys: ""}).MountInfo(); err == nil {
		t.Error("MountInfo on a missing proc root: want error")
	}
}

func lstatEntry(t *testing.T, path, name string, kind EntryKind) DirEntry {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	ino, dev, uid, nlink, err := entryMeta(info)
	if err != nil {
		t.Fatalf("entryMeta %s: %v", path, err)
	}
	var size uint64
	if info.Size() > 0 {
		size = uint64(info.Size())
	}
	return DirEntry{Name: name, Size: size, Kind: kind, Dev: dev, Ino: ino, UID: uid, Nlink: nlink}
}

func TestReadDirClassifiesWithoutFollowingSymlinks(t *testing.T) {
	dir := t.TempDir()
	// A target whose content is much larger than its name: if the symlink
	// were followed the symlink's size would be 500, not len("target").
	if err := os.WriteFile(filepath.Join(dir, "target"), make([]byte, 500), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	ents, err := ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	// One link name per inode: the symlink carries its own inode, not the
	// target's, and reports the link text length as its size.
	want := []DirEntry{
		lstatEntry(t, filepath.Join(dir, "link"), "link", KindSymlink),
		lstatEntry(t, filepath.Join(dir, "plain"), "plain", KindRegular),
		lstatEntry(t, filepath.Join(dir, "sub"), "sub", KindDir),
		lstatEntry(t, filepath.Join(dir, "target"), "target", KindRegular),
	}
	if !reflect.DeepEqual(ents, want) {
		t.Fatalf("ReadDir = %+v, want %+v", ents, want)
	}
	if ents[0].Size != uint64(len("target")) {
		t.Errorf("symlink size = %d, want %d (link text, not target content)", ents[0].Size, len("target"))
	}
	if ents[0].Ino == ents[3].Ino {
		t.Errorf("symlink inode = target inode = %d: ReadDir must not follow symlinks", ents[0].Ino)
	}
	if ents[1].Nlink != 1 || ents[1].UID == ^uint32(0) {
		t.Errorf("plain metadata = %+v, want real nlink/uid", ents[1])
	}
}

func TestReadDirErrorsAreNotEmptyLists(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadDir(filepath.Join(dir, "missing")); err == nil {
		t.Error("ReadDir on a missing directory: want error")
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ents, err := ReadDir(file)
	if err == nil {
		t.Errorf("ReadDir on a regular file = %v, want error (ENOTDIR)", ents)
	}
}
