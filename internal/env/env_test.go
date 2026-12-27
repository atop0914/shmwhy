package env

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/tmpfs"
)

func ipcLink(kind string, ino uint64) procfs.NSLink {
	return procfs.NSLink{
		Text:  kind + ":[" + strconv.FormatUint(ino, 10) + "]",
		Kind:  kind,
		Inode: ino,
	}
}

func TestZeroValueReportIsUnknownWithReasons(t *testing.T) {
	var r Report
	lines := r.Lines()
	if len(lines) != 3 {
		t.Fatalf("Lines() = %d lines, want 3: %q", len(lines), lines)
	}
	for _, line := range lines {
		if !strings.Contains(line, "unknown: ") {
			t.Errorf("zero-value line %q must say unknown with a reason", line)
		}
		reason := line[strings.Index(line, "unknown: ")+len("unknown: "):]
		if strings.TrimSpace(reason) == "" {
			t.Errorf("zero-value line %q has an empty reason", line)
		}
		for _, confident := range []string{"same as pid 1", "different from pid 1", "fstype tmpfs", "trivial (", "non-trivial ("} {
			if strings.Contains(line, confident) {
				t.Errorf("zero-value line %q must not claim %q", line, confident)
			}
		}
	}
	if r.IPCNS.Status() != Unknown || r.DevShm.Status() != Unknown || r.UserNS.Status() != Unknown {
		t.Errorf("zero-value statuses = %q/%q/%q, want all unknown", r.IPCNS.Status(), r.DevShm.Status(), r.UserNS.Status())
	}
}

func TestLinesOrderIsFixed(t *testing.T) {
	r := Report{
		IPCNS:  IPCNS{State: SameAsPID1, Self: "ipc:[4026532221]", PID1: "ipc:[4026532221]"},
		DevShm: DevShm{Path: "/dev/shm", State: MountFound, Fstype: "tmpfs", Compare: posixshm.SizeCompare{State: posixshm.SizeNotDeclared}},
		UserNS: UserNS{State: Trivial},
	}
	lines := r.Lines()
	prefixes := []string{"  ipc namespace: ", "  devshm (", "  user namespace: "}
	for i, p := range prefixes {
		if !strings.HasPrefix(lines[i], p) {
			t.Errorf("line %d = %q, want prefix %q", i, lines[i], p)
		}
	}
}

func TestIPCNSStates(t *testing.T) {
	self := ipcLink("ipc", 4026532221)
	other := ipcLink("ipc", 4026531839)
	cases := []struct {
		name    string
		self    procfs.NSLink
		selfErr error
		pid1    procfs.NSLink
		pid1Err error
		want    string
		line    string
	}{
		{"same", self, nil, ipcLink("ipc", 4026532221), nil, SameAsPID1, "  ipc namespace: same as pid 1 (ipc:[4026532221])"},
		{"different", self, nil, other, nil, Different, "  ipc namespace: different from pid 1 (this process ipc:[4026532221], pid 1 ipc:[4026531839])"},
		{"self unreadable", procfs.NSLink{}, errors.New("readlink /proc/self/ns/ipc: permission denied"), self, nil, Unknown, "unknown: this process: readlink"},
		{"pid1 unreadable", self, nil, procfs.NSLink{}, errors.New("readlink /proc/1/ns/ipc: no such file or directory"), Unknown, "unknown: pid 1: readlink"},
		{"both unreadable", procfs.NSLink{}, errors.New("self failed"), procfs.NSLink{}, errors.New("pid 1 failed"), Unknown, "this process: self failed; pid 1: pid 1 failed"},
		{"zero inodes never same", procfs.NSLink{}, nil, procfs.NSLink{}, nil, Unknown, "unknown: this process: link reports inode 0"},
		{"ipc kind zero inodes never same", procfs.NSLink{Text: "ipc:[0]", Kind: "ipc"}, nil, procfs.NSLink{Text: "ipc:[0]", Kind: "ipc"}, nil, Unknown, "unknown: this process: link reports inode 0"},
		{"self wrong kind", ipcLink("net", 4026532221), nil, self, nil, Unknown, `unknown: this process: link names "net", not an ipc namespace`},
		{"pid1 wrong kind", self, nil, ipcLink("mnt", 4026532221), nil, Unknown, `unknown: pid 1: link names "mnt", not an ipc namespace`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ipcns(c.self, c.selfErr, c.pid1, c.pid1Err)
			if got.Status() != c.want {
				t.Errorf("Status() = %q, want %q (value %+v)", got.Status(), c.want, got)
			}
			line := got.Line()
			if !strings.Contains(line, c.line) {
				t.Errorf("Line() = %q, want it to contain %q", line, c.line)
			}
			if c.want == Unknown {
				if !strings.Contains(line, "unknown: ") {
					t.Errorf("unknown state line %q must say unknown", line)
				}
				for _, forbid := range []string{"same as pid 1", "different from pid 1", "initial", "host"} {
					if strings.Contains(line, forbid) {
						t.Errorf("unknown state line %q must not contain %q", line, forbid)
					}
				}
			}
		})
	}
}

func TestIPCNSNeverSaysInitialOrHost(t *testing.T) {
	values := []IPCNS{
		{State: SameAsPID1, Self: "ipc:[4026532221]", PID1: "ipc:[4026532221]"},
		{State: Different, Self: "ipc:[4026532221]", PID1: "ipc:[4026531839]"},
		{Reason: "readlink failed"},
		{},
	}
	for _, v := range values {
		line := strings.ToLower(v.Line())
		for _, forbid := range []string{"initial", "host"} {
			if strings.Contains(line, forbid) {
				t.Errorf("ipc line %q must not contain %q: this process can only compare with pid 1", v.Line(), forbid)
			}
		}
	}
}

func TestDevShmStates(t *testing.T) {
	mount := func(fstype string) tmpfs.Mount {
		return tmpfs.Mount{Found: true, MountPoint: "/dev/shm", Fstype: fstype}
	}
	cases := []struct {
		name    string
		in      Input
		want    string
		line    string
		forbids []string
	}{
		{
			name: "tmpfs equal",
			in: Input{DevShm: "/dev/shm", Mount: mount("tmpfs"), Compare: posixshm.SizeCompare{
				State: posixshm.SizeEqual, DeclaredText: "65536k", DeclaredBytes: 67108864, MeasuredTotal: 67108864,
			}},
			want: MountFound,
			line: "  devshm (/dev/shm): fstype tmpfs; size=65536k = 67108864 bytes is declared in the mount options and matches the statfs total 67108864 (a declared value, not a measured capacity)",
		},
		{
			name: "tmpfs differs",
			in: Input{DevShm: "/dev/shm", Mount: mount("tmpfs"), Compare: posixshm.SizeCompare{
				State: posixshm.SizeDiffers, DeclaredText: "64m", DeclaredBytes: 67108864, MeasuredTotal: 67108864, MeasuredSat: true,
			}},
			want:    MountFound,
			line:    "  devshm (/dev/shm): fstype tmpfs; size=64m = 67108864 bytes is declared in the mount options and differs from the statfs total 67108864 (saturated at 2^64-1) (a declared value, not a measured capacity)",
			forbids: []string{"matches the statfs total", "measured capacity is"},
		},
		{
			name: "tmpfs no size declared",
			in:   Input{DevShm: "/dev/shm", Mount: mount("tmpfs"), Compare: posixshm.SizeCompare{State: posixshm.SizeNotDeclared}},
			want: MountFound,
			line: "  devshm (/dev/shm): fstype tmpfs; no size= is declared in the mount options (no size= default is assumed)",
		},
		{
			name: "size unconvertible",
			in:   Input{DevShm: "/dev/shm", Mount: mount("tmpfs"), Compare: posixshm.SizeCompare{State: posixshm.SizeUnconvertible, DeclaredText: "50%"}},
			want: MountFound,
			line: "  devshm (/dev/shm): fstype tmpfs; size=50% is declared but is not a byte count (cannot compare with the statfs total)",
		},
		{
			name: "statfs unknown",
			in:   Input{DevShm: "/dev/shm", Mount: mount("tmpfs"), Compare: posixshm.SizeCompare{State: posixshm.SizeStatUnknown, DeclaredText: "65536k"}},
			want: MountFound,
			line: "  devshm (/dev/shm): fstype tmpfs; size=65536k is declared but the statfs total is unknown (cannot compare)",
		},
		{
			name:    "non tmpfs keeps its fstype",
			in:      Input{DevShm: "/dev/shm", Mount: mount("ext4"), Compare: posixshm.SizeCompare{State: posixshm.SizeNotTmpfs, Fstype: "ext4"}},
			want:    MountFound,
			line:    "  devshm (/dev/shm): fstype ext4; not tmpfs: no size= default is assumed and no tmpfs capacity is claimed",
			forbids: []string{"fstype tmpfs", "matches the statfs total", "65536"},
		},
		{
			name:    "not listed",
			in:      Input{DevShm: "/dev/shm", Mount: tmpfs.Mount{}, Compare: posixshm.SizeCompare{State: posixshm.SizeMountUnknown}},
			want:    MountNotFound,
			line:    "  devshm (/dev/shm): not listed in mountinfo (no fstype or size= claim is made)",
			forbids: []string{"tmpfs", "matches", "65536"},
		},
		{
			name:    "mountinfo unreadable",
			in:      Input{DevShm: "/dev/shm", MountErr: "open /proc/self/mountinfo: permission denied", Compare: posixshm.SizeCompare{State: posixshm.SizeMountUnknown}},
			want:    Unknown,
			line:    "  devshm (/dev/shm): unknown: mountinfo could not be read: open /proc/self/mountinfo: permission denied",
			forbids: []string{"fstype", "tmpfs", "size="},
		},
		{
			name:    "malformed mountinfo line",
			in:      Input{DevShm: "/dev/shm", Mount: tmpfs.Mount{Found: true, Reason: "mountinfo line for /dev/shm has no \" - \" separator"}, Compare: posixshm.SizeCompare{State: posixshm.SizeMountUnknown}},
			want:    Unknown,
			line:    "  devshm (/dev/shm): unknown: the mountinfo line for /dev/shm could not be parsed: mountinfo line for /dev/shm has no",
			forbids: []string{"fstype", "tmpfs"},
		},
		{
			name:    "found without fstype",
			in:      Input{DevShm: "/dev/shm", Mount: tmpfs.Mount{Found: true}, Compare: posixshm.SizeCompare{State: posixshm.SizeMountUnknown}},
			want:    Unknown,
			line:    "  devshm (/dev/shm): unknown: the mountinfo line for /dev/shm names no fstype",
			forbids: []string{"tmpfs"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := devshm(c.in)
			if got.Status() != c.want {
				t.Errorf("Status() = %q, want %q (value %+v)", got.Status(), c.want, got)
			}
			line := got.Line()
			if !strings.Contains(line, c.line) {
				t.Errorf("Line() = %q, want it to contain %q", line, c.line)
			}
			if c.want == Unknown && !strings.Contains(line, "unknown: ") {
				t.Errorf("unknown state line %q must say unknown", line)
			}
			for _, f := range c.forbids {
				if strings.Contains(line, f) {
					t.Errorf("Line() = %q must not contain %q", line, f)
				}
			}
		})
	}
}

func TestUserNSStates(t *testing.T) {
	cases := []struct {
		name   string
		data   string
		err    error
		want   string
		line   string
		forbid []string
	}{
		{"trivial", "         0          0 4294967295\n", nil, Trivial, "  user namespace: trivial (uid_map is the single full-range mapping 0 0 4294967295)", nil},
		{"trivial tabs", "0\t0\t4294967295\n", nil, Trivial, "user namespace: trivial", nil},
		{"partial single mapping", "0 0 65536\n", nil, NonTrivial, "  user namespace: non-trivial (uid_map has one mapping 0 0 65536, not the single full-range mapping 0 0 4294967295)", nil},
		{"mapped outside zero", "0 100000 4294967295\n", nil, NonTrivial, "user namespace: non-trivial (uid_map has one mapping 0 100000 4294967295", nil},
		{"two lines", "0 0 1\n1 1 4294967294\n", nil, NonTrivial, "  user namespace: non-trivial (uid_map has 2 mapping lines)", nil},
		{"empty file", "", nil, Unknown, "  user namespace: unknown: uid_map is empty", []string{"trivial"}},
		{"only newlines", "\n\n", nil, Unknown, "  user namespace: unknown: uid_map is empty", []string{"trivial"}},
		{"two fields", "0 0\n", nil, Unknown, "  user namespace: unknown: uid_map line 1 has 2 fields, want 3", []string{"trivial"}},
		{"non numeric", "0 zero 4294967295\n", nil, Unknown, "  user namespace: unknown: uid_map line 1 field 2 \"zero\" is not a decimal number", []string{"trivial"}},
		{"negative", "0 -1 4294967295\n", nil, Unknown, "  user namespace: unknown: uid_map line 1 field 2 \"-1\" is not a decimal number", []string{"trivial"}},
		{"zero length", "0 0 0\n", nil, Unknown, "  user namespace: unknown: uid_map line 1 maps a zero-length range", []string{"trivial"}},
		{"second line bad", "0 0 4294967295\nextra\n", nil, Unknown, "  user namespace: unknown: uid_map line 2 has 1 fields, want 3", []string{"trivial"}},
		{"read error", "", errors.New("open /proc/self/uid_map: permission denied"), Unknown, "  user namespace: unknown: uid_map: open /proc/self/uid_map: permission denied", []string{"trivial"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := userns([]byte(c.data), c.err)
			if got.Status() != c.want {
				t.Errorf("Status() = %q, want %q (value %+v)", got.Status(), c.want, got)
			}
			line := got.Line()
			if !strings.Contains(line, c.line) {
				t.Errorf("Line() = %q, want it to contain %q", line, c.line)
			}
			for _, f := range c.forbid {
				if strings.Contains(line, f) {
					t.Errorf("Line() = %q must not contain %q", line, f)
				}
			}
		})
	}
}

func TestBuildCombinesAllThree(t *testing.T) {
	in := Input{
		DevShm:   "/dev/shm",
		Mount:    tmpfs.Mount{Found: true, MountPoint: "/dev/shm", Fstype: "tmpfs"},
		Compare:  posixshm.SizeCompare{State: posixshm.SizeEqual, DeclaredText: "65536k", DeclaredBytes: 67108864, MeasuredTotal: 67108864},
		SelfLink: ipcLink("ipc", 4026532221),
		PID1Link: ipcLink("ipc", 4026532221),
		UIDMap:   []byte("         0          0 4294967295\n"),
	}
	got := Build(in)
	if got.IPCNS.Status() != SameAsPID1 || got.DevShm.Status() != MountFound || got.UserNS.Status() != Trivial {
		t.Fatalf("Build = %+v, want same/found/trivial", got)
	}
	lines := got.Lines()
	for i, want := range []string{
		"  ipc namespace: same as pid 1 (ipc:[4026532221])",
		"  devshm (/dev/shm): fstype tmpfs; size=65536k = 67108864 bytes is declared in the mount options and matches the statfs total 67108864",
		"  user namespace: trivial (uid_map is the single full-range mapping 0 0 4294967295)",
	} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %q, want it to contain %q", i, lines[i], want)
		}
	}
	// Every single unreadable piece only turns its own line unknown.
	broken := Build(Input{
		DevShm:   "/dev/shm",
		Mount:    in.Mount,
		Compare:  in.Compare,
		SelfLink: in.SelfLink,
		SelfErr:  errors.New("permission denied"),
		PID1Link: in.PID1Link,
		UIDMap:   in.UIDMap,
	})
	if broken.IPCNS.Status() != Unknown {
		t.Errorf("IPCNS = %q, want unknown when its link failed", broken.IPCNS.Status())
	}
	if broken.DevShm.Status() != MountFound || broken.UserNS.Status() != Trivial {
		t.Errorf("one failed reading turned another value unknown: %+v", broken)
	}
}
