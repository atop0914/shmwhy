package procfs

import (
	"strings"
	"testing"
)

func TestDecodeMapDevMatchesStatEncoding(t *testing.T) {
	cases := []struct {
		col  string
		want uint64
		ok   bool
	}{
		{"00:ac", 172, true},            // tmpfs 0:172 -> Stat_t.Dev 172 (probed in container)
		{"08:01", 2049, true},           // 8:1 -> 0x801
		{"00:0a", 10, true},             // hex minor
		{"00:100", 1048576, true},       // minor >= 256 uses the high encoding
		{"ff:fffff", 0xfff0ffff, true},  // major 0xff, minor 0xfffff
		{"fff:fffff", 0xffffffff, true}, // both extremes: all 32 bits set
		{"00", 0, false},                // no colon
		{"", 0, false},                  // empty
		{"00:", 0, false},               // missing minor
		{":01", 0, false},               // missing major
		{"00:01:02", 0, false},          // extra colon
		{"zz:01", 0, false},             // non-hex major
		{"00:zz", 0, false},             // non-hex minor
		{"1000:00", 0, false},           // major beyond 12 bits
		{"00:100000", 0, false},         // minor beyond 20 bits
		{"-1:00", 0, false},             // sign is not a device column
		{" 00:01", 0, false},            // whitespace is not part of the column
	}
	for _, tc := range cases {
		got, ok := DecodeMapDev(tc.col)
		if got != tc.want || ok != tc.ok {
			t.Errorf("DecodeMapDev(%q) = %d, %v; want %d, %v", tc.col, got, ok, tc.want, tc.ok)
		}
	}
}

func TestUnderDirRejectsSiblingsAndParent(t *testing.T) {
	cases := []struct {
		p, dir string
		want   bool
	}{
		{"/dev/shm/a", "/dev/shm", true},
		{"/dev/shm/a (deleted)", "/dev/shm", true},
		{"/dev/shm/sub/a b", "/dev/shm", true},
		{"/dev/shm", "/dev/shm", false},
		{"/dev/shm/", "/dev/shm", false},
		{"/dev/shm-evil/a", "/dev/shm", false},
		{"/dev/shm2/a", "/dev/shm/", false},
		{"/dev/shm/../etc/passwd", "/dev/shm", false},
		{"/dev/shm/a (deleted)", "/dev/shm/", true},
		{"/a", "/", true},
		{"/", "/", false},
	}
	for _, tc := range cases {
		if got := UnderDir(tc.p, tc.dir); got != tc.want {
			t.Errorf("UnderDir(%q, %q) = %v, want %v", tc.p, tc.dir, got, tc.want)
		}
	}
}

func TestParseDevShmMapsKeepsPathsAndCountsMalformed(t *testing.T) {
	maps := strings.Join([]string{
		"7a18c5a1c000-7a18c5a1d000 rw-s 00000000 00:ac 2 /dev/shm/plain",
		"7a18c5a1d000-7a18c5a1e000 rw-s 00000000 00:ac 3 /dev/shm/orphan (deleted)",
		"7a18c5a1e000-7a18c5a1f000 rw-s 00000000 08:01 9 /dev/shm/with space.bin",
		"7a18c5a1f000-7a18c5a20000 rw-p 00000000 08:01 10 /usr/bin/thing",
		"7a18c5a20000-7a18c5a21000 rw-p 00000000 08:01 11",
		"7a18c5a21000-7a18c5a22000 rw-s 00000000 zz:01 5 /dev/shm/bad-dev",
		"7a18c5a22000-7a18c5a23000 rw-s 00000000 00:ac xx /dev/shm/bad-ino",
		"7a18c5a23000-7a18c5a24000 rw-s 00000000 00:ac 7 /dev/shm-evil/not-ours",
		"",
	}, "\n")
	refs, malformed := ParseDevShmMaps(42, []byte(maps), "/dev/shm")
	if malformed != 2 {
		t.Errorf("malformed = %d, want 2", malformed)
	}
	want := []MapRef{
		{PID: 42, Path: "/dev/shm/plain", Dev: 172, Ino: 2},
		{PID: 42, Path: "/dev/shm/orphan (deleted)", Dev: 172, Ino: 3},
		{PID: 42, Path: "/dev/shm/with space.bin", Dev: 2049, Ino: 9},
	}
	if len(refs) != len(want) {
		t.Fatalf("refs = %+v, want %d refs", refs, len(want))
	}
	for i := range want {
		if refs[i] != want[i] {
			t.Errorf("refs[%d] = %+v, want %+v", i, refs[i], want[i])
		}
	}
}

func TestParseDevShmMapsTrailingSlashAndSubdir(t *testing.T) {
	maps := "1-2 rw-s 0 00:ac 5 /dev/shm/sub/file\n1-2 rw-s 0 00:ac 6 /dev/shm\n"
	refs, malformed := ParseDevShmMaps(7, []byte(maps), "/dev/shm/")
	if malformed != 0 {
		t.Errorf("malformed = %d, want 0", malformed)
	}
	if len(refs) != 1 || refs[0].Path != "/dev/shm/sub/file" || refs[0].Ino != 5 {
		t.Errorf("refs = %+v, want only /dev/shm/sub/file ino 5 (mount point itself is not a file)", refs)
	}
}
