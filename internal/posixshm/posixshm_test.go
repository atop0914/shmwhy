package posixshm

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/procfs"
)

const shmMountLine = "100 99 0:172 / /dev/shm rw,nosuid,nodev,noexec - tmpfs shm rw,size=65536k\n"

func baseInput() Input {
	return Input{
		DevShm:    "/dev/shm",
		FS:        procfs.FSStat{Blocks: 16384, Bfree: 16380, Bavail: 16380, Files: 100, Ffree: 99, Bsize: 4096},
		MountInfo: []byte(shmMountLine),
	}
}

func TestCapacityIsStatfsDerived(t *testing.T) {
	rep := Build(baseInput())
	if !rep.Complete() {
		t.Fatalf("unexpected problems: %v", rep.Problems)
	}
	st := rep.Stat
	if !st.Known {
		t.Fatalf("Stat not known: %+v", st)
	}
	if st.Total != 16384*4096 || st.TotalSat {
		t.Errorf("Total = %d (sat=%v), want %d", st.Total, st.TotalSat, 16384*4096)
	}
	if st.Used != 4*4096 || st.UsedSat {
		t.Errorf("Used = %d (sat=%v), want %d", st.Used, st.UsedSat, 4*4096)
	}
	if st.Avail != 16380*4096 || st.AvailSat {
		t.Errorf("Avail = %d (sat=%v), want %d", st.Avail, st.AvailSat, 16380*4096)
	}
	if st.InodesTotal != 100 || st.InodesFree != 99 || st.InodesUsed != 1 {
		t.Errorf("inodes = %d/%d/%d, want 100/99/1", st.InodesTotal, st.InodesFree, st.InodesUsed)
	}
	if st.Bsize != 4096 {
		t.Errorf("Bsize = %d, want 4096", st.Bsize)
	}
}

func TestCapacityUnknownNeverZero(t *testing.T) {
	cases := []struct {
		name string
		fs   procfs.FSStat
		err  error
		want string
	}{
		{"statfs error", procfs.FSStat{}, errors.New("permission denied"), "permission denied"},
		{"zero block size", procfs.FSStat{Blocks: 10, Bsize: 0}, nil, "block size of 0"},
		{"bfree above blocks", procfs.FSStat{Blocks: 10, Bfree: 11, Files: 1, Bsize: 4096}, nil, "bfree 11 > blocks 10"},
		{"ffree above files", procfs.FSStat{Blocks: 10, Files: 5, Ffree: 6, Bsize: 4096}, nil, "ffree 6 > files 5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.FS, in.StatErr = tc.fs, tc.err
			rep := Build(in)
			if rep.Stat.Known {
				t.Fatalf("Stat.Known = true, want unknown: %+v", rep.Stat)
			}
			if !strings.Contains(rep.Stat.Reason, tc.want) {
				t.Errorf("Reason = %q, want substring %q", rep.Stat.Reason, tc.want)
			}
			if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "statfs /dev/shm: ") {
				t.Errorf("Problems = %v, want one statfs problem", rep.Problems)
			}
			if rep.Stat.Total != 0 || rep.Stat.Used != 0 {
				t.Errorf("unknown capacity kept numbers: %+v", rep.Stat)
			}
		})
	}
}

func TestCapacitySaturates(t *testing.T) {
	in := baseInput()
	in.FS = procfs.FSStat{
		Blocks: math.MaxUint64,
		Bfree:  1,
		Bavail: math.MaxUint64,
		Files:  10,
		Ffree:  10,
		Bsize:  4096,
	}
	rep := Build(in)
	st := rep.Stat
	if !st.Known {
		t.Fatalf("Stat not known: %+v", st)
	}
	if st.Total != math.MaxUint64 || !st.TotalSat {
		t.Errorf("Total = %d (sat=%v), want saturated MaxUint64", st.Total, st.TotalSat)
	}
	if st.Used != math.MaxUint64 || !st.UsedSat {
		t.Errorf("Used = %d (sat=%v), want saturated MaxUint64", st.Used, st.UsedSat)
	}
	if st.Avail != math.MaxUint64 || !st.AvailSat {
		t.Errorf("Avail = %d (sat=%v), want saturated MaxUint64", st.Avail, st.AvailSat)
	}
}

func TestEntriesCountsFilesAndSymlinksButNotDirs(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		{Name: "a", Size: 100, Kind: procfs.KindRegular, Dev: 172, Ino: 11, UID: 0, Nlink: 1},
		{Name: "b", Size: 50, Kind: procfs.KindRegular, Dev: 172, Ino: 12, UID: 0, Nlink: 1},
		{Name: "link", Size: 6, Kind: procfs.KindSymlink, Dev: 172, Ino: 13, UID: 0, Nlink: 1},
		{Name: "sub", Size: 4096, Kind: procfs.KindDir, Dev: 172, Ino: 14, UID: 0, Nlink: 2},
		{Name: "sock", Size: 0, Kind: procfs.KindOther, Dev: 172, Ino: 15, UID: 0, Nlink: 1},
	}
	rep := Build(in)
	e := rep.Entries
	if !e.Known {
		t.Fatalf("Entries not known: %+v", e)
	}
	if e.Files != 2 || e.Symlinks != 1 || e.Dirs != 1 || e.Other != 1 {
		t.Errorf("counts = files %d, symlinks %d, dirs %d, other %d; want 2/1/1/1", e.Files, e.Symlinks, e.Dirs, e.Other)
	}
	if e.Bytes != 156 || e.BytesSat {
		t.Errorf("Bytes = %d (sat=%v), want 156 (regular files + symlink lstat size, no dir)", e.Bytes, e.BytesSat)
	}
}

func TestEntriesSaturateBytes(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		{Name: "a", Size: math.MaxUint64, Kind: procfs.KindRegular, Dev: 172, Ino: 21, UID: 0, Nlink: 1},
		{Name: "b", Size: 1, Kind: procfs.KindRegular, Dev: 172, Ino: 22, UID: 0, Nlink: 1},
	}
	rep := Build(in)
	if !rep.Entries.Known {
		t.Fatalf("Entries not known: %+v", rep.Entries)
	}
	if rep.Entries.Bytes != math.MaxUint64 || !rep.Entries.BytesSat {
		t.Errorf("Bytes = %d (sat=%v), want saturated MaxUint64", rep.Entries.Bytes, rep.Entries.BytesSat)
	}
}

func TestEntriesErrorIsUnknown(t *testing.T) {
	in := baseInput()
	in.EntriesErr = errors.New("permission denied")
	rep := Build(in)
	if rep.Entries.Known {
		t.Fatalf("Entries.Known = true, want unknown: %+v", rep.Entries)
	}
	if rep.Entries.Files != 0 || rep.Entries.Bytes != 0 {
		t.Errorf("unknown entries kept numbers: %+v", rep.Entries)
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "entries /dev/shm: permission denied") {
		t.Errorf("Problems = %v, want one entries problem", rep.Problems)
	}
}

func TestCompareStates(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		fs      *procfs.FSStat
		statErr error
		mountEr error
		want    string
	}{
		{"equal", "1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=65536k\n", nil, nil, nil, SizeEqual},
		{"differs", "1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=1k\n", nil, nil, nil, SizeDiffers},
		{"not declared", "1 0 0:1 / /dev/shm rw - tmpfs shm rw\n", nil, nil, nil, SizeNotDeclared},
		{"percentage is unconvertible", "1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=50%\n", nil, nil, nil, SizeUnconvertible},
		{"empty value is unconvertible", "1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=\n", nil, nil, nil, SizeUnconvertible},
		{"non tmpfs with size option", "1 0 0:1 / /dev/shm rw - ext4 /dev/sda1 rw,size=65536k\n", nil, nil, nil, SizeNotTmpfs},
		{"mount not listed", "1 0 0:1 / /other rw - tmpfs shm rw,size=65536k\n", nil, nil, nil, SizeMountUnknown},
		{"mountinfo unreadable", "", nil, nil, errors.New("no such file"), SizeMountUnknown},
		{"malformed mount line", "1 0 0:1 / /dev/shm rw - tmpfs\n", nil, nil, nil, SizeMountUnknown},
		{"statfs unknown", "1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=65536k\n", &procfs.FSStat{}, errors.New("boom"), nil, SizeStatUnknown},
		{"condensed suffix equal", "1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=64M\n", nil, nil, nil, SizeEqual},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.MountInfo = []byte(tc.line)
			in.MountInfoErr = tc.mountEr
			in.StatErr = tc.statErr
			if tc.fs != nil {
				in.FS = *tc.fs
			}
			rep := Build(in)
			if rep.Compare.State != tc.want {
				t.Errorf("Compare.State = %q, want %q (%+v)", rep.Compare.State, tc.want, rep.Compare)
			}
			if tc.want == SizeDiffers && rep.Compare.DeclaredBytes != 1024 {
				t.Errorf("DeclaredBytes = %d, want 1024", rep.Compare.DeclaredBytes)
			}
			if tc.want == SizeEqual {
				if rep.Compare.DeclaredBytes != 65536*1024 || rep.Compare.MeasuredTotal != 16384*4096 {
					t.Errorf("equal comparison lost a side: %+v", rep.Compare)
				}
			}
			if tc.want == SizeNotTmpfs && rep.Compare.Fstype != "ext4" {
				t.Errorf("Fstype = %q, want ext4", rep.Compare.Fstype)
			}
		})
	}
}

func TestCompareSaturatedTotalNeverMatches(t *testing.T) {
	in := baseInput()
	in.FS = procfs.FSStat{Blocks: math.MaxUint64, Bfree: 0, Bavail: math.MaxUint64, Files: 1, Ffree: 1, Bsize: 4096}
	in.MountInfo = []byte("1 0 0:1 / /dev/shm rw - tmpfs shm rw,size=18446744073709551615\n")
	rep := Build(in)
	if rep.Compare.State != SizeDiffers {
		t.Errorf("Compare.State = %q, want differs: a saturated total cannot equal a declared byte count (%+v)", rep.Compare.State, rep.Compare)
	}
	if !rep.Compare.MeasuredSat {
		t.Errorf("MeasuredSat = false, want true")
	}
}

func TestBuildProblemsAreSeparate(t *testing.T) {
	in := Input{
		DevShm:       "/dev/shm",
		StatErr:      errors.New("stat boom"),
		MountInfoErr: errors.New("mountinfo boom"),
		EntriesErr:   errors.New("entries boom"),
	}
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("Complete() = true, want false")
	}
	if len(rep.Problems) != 3 {
		t.Fatalf("Problems = %v, want 3 separate entries", rep.Problems)
	}
	for i, want := range []string{"statfs /dev/shm: stat boom", "mountinfo: mountinfo boom", "entries /dev/shm: entries boom"} {
		if rep.Problems[i] != want {
			t.Errorf("Problems[%d] = %q, want %q", i, rep.Problems[i], want)
		}
	}
}

func TestBuildMalformedMountLineIsAProblem(t *testing.T) {
	in := baseInput()
	in.MountInfo = []byte("1 0 0:1 / /dev/shm rw - tmpfs\n")
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("Complete() = true for a malformed mount line, want false")
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "mountinfo /dev/shm: ") {
		t.Errorf("Problems = %v, want one mountinfo problem naming the mount point", rep.Problems)
	}
}

func TestBuildUnknownMountPointIsNotAProblem(t *testing.T) {
	in := baseInput()
	in.MountInfo = []byte("1 0 0:1 / /other rw - tmpfs shm rw\n")
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("Problems = %v, want none: a mount point that is not listed is a state, not a read failure", rep.Problems)
	}
	if rep.Mount.Found {
		t.Errorf("Mount.Found = true for an unlisted mount point")
	}
}

func TestEntriesDisclosurePinned(t *testing.T) {
	const want = "unlinked-but-open files are not in this directory listing and are not counted here"
	if EntriesDisclosure != want {
		t.Fatalf("EntriesDisclosure = %q, want %q", EntriesDisclosure, want)
	}
}
