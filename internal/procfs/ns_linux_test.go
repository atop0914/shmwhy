//go:build linux

package procfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadNSLinkReadsSymlinkText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ipc")
	if err := os.Symlink("ipc:[4026532221]", path); err != nil {
		t.Fatal(err)
	}
	link, err := ReadNSLink(path)
	if err != nil {
		t.Fatalf("ReadNSLink: %v", err)
	}
	if link.Kind != "ipc" || link.Inode != 4026532221 || link.Text != "ipc:[4026532221]" {
		t.Errorf("ReadNSLink = %+v", link)
	}
}

func TestReadNSLinkMissingIsAnErrorNotZeroInode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ipc")
	link, err := ReadNSLink(path)
	if err == nil {
		t.Fatalf("ReadNSLink(%s) = %+v, want an error for a missing link", path, link)
	}
	if link.Inode != 0 {
		t.Errorf("inode = %d on error, want 0", link.Inode)
	}
	if !strings.Contains(err.Error(), "readlink") || !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name the readlink and the path", err)
	}
}

func TestReadNSLinkRejectsNonLinkAndMalformedLink(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("ipc:[4026532221]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	malformed := filepath.Join(dir, "malformed")
	if err := os.Symlink("not-a-ns-link", malformed); err != nil {
		t.Fatal(err)
	}
	zeroInode := filepath.Join(dir, "zero")
	if err := os.Symlink("ipc:[0]", zeroInode); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{regular, malformed, zeroInode} {
		link, err := ReadNSLink(path)
		if err == nil {
			t.Errorf("ReadNSLink(%s) = %+v, want an error", path, link)
		}
		if link.Inode != 0 {
			t.Errorf("ReadNSLink(%s) inode = %d on error, want 0", path, link.Inode)
		}
	}
}

func TestReaderUIDMapReadsProcRoot(t *testing.T) {
	proc := t.TempDir()
	const body = "         0          0 4294967295\n"
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "self", "uid_map"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	r := Reader{Proc: proc, Sys: filepath.Join(proc, "sys")}
	got, err := r.UIDMap()
	if err != nil {
		t.Fatalf("UIDMap: %v", err)
	}
	if string(got) != body {
		t.Errorf("UIDMap = %q, want %q", got, body)
	}
	missing := Reader{Proc: filepath.Join(proc, "nope")}
	if _, err := missing.UIDMap(); err == nil {
		t.Errorf("UIDMap on a missing proc root succeeded, want an error")
	}
}
