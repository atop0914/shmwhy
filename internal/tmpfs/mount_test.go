package tmpfs

import (
	"strings"
	"testing"
)

const realDevShmLine = "1453 1448 0:172 / /dev/shm rw,nosuid,nodev,noexec,relatime - tmpfs shm rw,size=65536k"

func TestParseMountInfoRealDevShmLine(t *testing.T) {
	m := ParseMountInfo([]byte(realDevShmLine+"\n"), "/dev/shm")
	if !m.Found {
		t.Fatalf("mount not found: %+v", m)
	}
	if m.Reason != "" {
		t.Fatalf("unexpected reason: %q", m.Reason)
	}
	if m.Fstype != "tmpfs" || m.Source != "shm" || m.MountPoint != "/dev/shm" {
		t.Errorf("fstype/source/mountpoint = %q/%q/%q, want tmpfs/shm//dev/shm", m.Fstype, m.Source, m.MountPoint)
	}
	if !m.SizeDeclared || m.DeclaredSize != "65536k" {
		t.Errorf("declared size = (%v, %q), want (true, 65536k)", m.SizeDeclared, m.DeclaredSize)
	}
	if len(m.Options) != 2 || m.Options[0] != "rw" || m.Options[1] != "size=65536k" {
		t.Errorf("super options = %v, want [rw size=65536k]", m.Options)
	}
	if len(m.MountOptions) != 5 || m.MountOptions[4] != "relatime" {
		t.Errorf("mount options = %v, want 5 fields ending in relatime", m.MountOptions)
	}
}

func TestParseMountInfoNotFoundIsAStateNotAnError(t *testing.T) {
	data := "1 0 0:1 / / rw - overlay overlay rw\n" + realDevShmLine + "\n"
	m := ParseMountInfo([]byte(data), "/dev/shm-does-not-exist")
	if m.Found {
		t.Fatalf("Found = true for an absent mount point: %+v", m)
	}
	if m.Reason != "" {
		t.Errorf("Reason = %q for an absent mount point, want empty", m.Reason)
	}
	if m.Fstype != "" || m.DeclaredSize != "" {
		t.Errorf("absent mount carried claims: %+v", m)
	}
}

func TestParseMountInfoDecodesEscapes(t *testing.T) {
	// A mount point containing a space, a backslash and a tab, escaped the
	// way the kernel prints it.
	line := `10 9 0:50 / /mnt/a\040b\134c\011d rw - tmpfs none rw,size=65536k`
	m := ParseMountInfo([]byte(line+"\n"), "/mnt/a b\\c\td")
	if !m.Found {
		t.Fatalf("escaped mount point not matched: %+v", m)
	}
	if m.MountPoint != "/mnt/a b\\c\td" {
		t.Errorf("mount point = %q, want decoded path", m.MountPoint)
	}
	if m.Fstype != "tmpfs" || m.DeclaredSize != "65536k" {
		t.Errorf("fstype/size = %q/%q, want tmpfs/65536k", m.Fstype, m.DeclaredSize)
	}
}

func TestParseMountInfoSourceAndNewlineEscape(t *testing.T) {
	line := `10 9 0:50 / /mnt/x rw - tmpfs src\012name rw`
	m := ParseMountInfo([]byte(line+"\n"), "/mnt/x")
	if !m.Found {
		t.Fatalf("not found: %+v", m)
	}
	if m.Source != "src\nname" {
		t.Errorf("source = %q, want newline escape decoded", m.Source)
	}
}

func TestParseMountInfoStakedMountLastLineWins(t *testing.T) {
	data := strings.Join([]string{
		"10 9 0:50 / /dev/shm rw - tmpfs shm rw,size=100k",
		"11 10 0:51 / /dev/shm rw - tmpfs shm rw,size=200k",
	}, "\n") + "\n"
	m := ParseMountInfo([]byte(data), "/dev/shm")
	if !m.Found {
		t.Fatal("not found")
	}
	if m.DeclaredSize != "200k" {
		t.Errorf("DeclaredSize = %q, want the last (visible) mount's 200k", m.DeclaredSize)
	}
}

func TestParseMountInfoSizeInMountOptions(t *testing.T) {
	line := `10 9 0:50 / /dev/shm rw,size=4096k - tmpfs shm rw`
	m := ParseMountInfo([]byte(line+"\n"), "/dev/shm")
	if !m.SizeDeclared || m.DeclaredSize != "4096k" {
		t.Errorf("size from mount options = (%v, %q), want (true, 4096k)", m.SizeDeclared, m.DeclaredSize)
	}
}

func TestParseMountInfoSizeDeclaredEmptyValue(t *testing.T) {
	line := `10 9 0:50 / /dev/shm rw - tmpfs shm rw,size=`
	m := ParseMountInfo([]byte(line+"\n"), "/dev/shm")
	if !m.SizeDeclared || m.DeclaredSize != "" {
		t.Errorf("empty size= = (%v, %q), want declared with empty text", m.SizeDeclared, m.DeclaredSize)
	}
}

func TestParseMountInfoMalformedLinesCarryReason(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "no separator",
			line: "10 9 0:50 / /dev/shm rw,nosuid,nodev,noexec",
			want: "no",
		},
		{
			name: "too few fields before separator",
			line: "10 9 0:50 / /dev/shm - tmpfs shm rw",
			want: "before",
		},
		{
			name: "too few fields after separator",
			line: "10 9 0:50 / /dev/shm rw - tmpfs",
			want: "after",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := ParseMountInfo([]byte(tc.line+"\n"), "/dev/shm")
			if !m.Found {
				t.Fatalf("malformed line with the mount point must stay Found=true: %+v", m)
			}
			if !strings.Contains(m.Reason, tc.want) {
				t.Errorf("Reason = %q, want substring %q", m.Reason, tc.want)
			}
			if m.Fstype != "" || m.SizeDeclared {
				t.Errorf("malformed line carried claims: %+v", m)
			}
		})
	}
}

func TestDeclaredSizeBytes(t *testing.T) {
	cases := []struct {
		in   string
		want uint64
		ok   bool
	}{
		{"65536k", 65536 << 10, true},
		{"65536K", 65536 << 10, true},
		{"64m", 64 << 20, true},
		{"64M", 64 << 20, true},
		{"1g", 1 << 30, true},
		{"1G", 1 << 30, true},
		{"4096", 4096, true},
		{"0", 0, true},
		{" 64m ", 64 << 20, true},
		{"18446744073709551615", ^uint64(0), true},
		{"16777216g", 16777216 << 30, true}, // 2^54 fits
		{"", 0, false},
		{"   ", 0, false},
		{"50%", 0, false},
		{"1.5g", 0, false},
		{"-1", 0, false},
		{"+1", 0, false},
		{"12x", 0, false},
		{"k", 0, false},
		{"1 g", 0, false},
		{"18014398509481984k", 0, false},
		{"18446744073709551615k", 0, false},
		{"18446744073709551616", 0, false},
	}
	for _, tc := range cases {
		got, ok := DeclaredSizeBytes(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("DeclaredSizeBytes(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
