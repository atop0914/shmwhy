package shmfiles

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/procfs"
)

const testDev = 172

func baseInput() Input {
	return Input{
		DevShm:        "/dev/shm",
		PageSize:      4096,
		StatUsedKnown: true,
		StatUsed:      1 << 20,
	}
}

func named(name string, ino, size uint64, uid uint32, nlink uint64) procfs.DirEntry {
	return procfs.DirEntry{Name: name, Size: size, Kind: procfs.KindRegular, Dev: testDev, Ino: ino, UID: uid, Nlink: nlink}
}

func fdLink(pid, fd int, target string, ino, size uint64, uid uint32, nlink uint64) procfs.FDLink {
	return procfs.FDLink{
		PID: pid, FD: fd, Target: target, Kind: procfs.KindRegular,
		Dev: testDev, Ino: ino, UID: uid, Nlink: nlink, Size: size,
	}
}

func mapRef(pid int, path string, ino uint64) procfs.MapRef {
	return procfs.MapRef{PID: pid, Path: path, Dev: testDev, Ino: ino}
}

func findFile(t *testing.T, rep Report, ino uint64) File {
	t.Helper()
	for _, f := range rep.Files {
		if f.Ino == ino {
			return f
		}
	}
	t.Fatalf("file with inode %d not found in %+v", ino, rep.Files)
	return File{}
}

func TestPageUpperBoundCases(t *testing.T) {
	cases := []struct {
		name     string
		size     uint64
		pageSize uint64
		want     uint64
		sat      bool
	}{
		{"zero size counts zero", 0, 4096, 0, false},
		{"one byte rounds to one page", 1, 4096, 4096, false},
		{"last byte below page", 4095, 4096, 4096, false},
		{"exact page", 4096, 4096, 4096, false},
		{"one byte over page", 4097, 4096, 8192, false},
		{"two pages exact", 8192, 4096, 8192, false},
		{"9000 bytes", 9000, 4096, 12288, false},
		{"small page size", 1025, 1024, 2048, false},
		{"page size one", 7, 1, 7, false},
		{"large page size", 65537, 65536, 131072, false},
		{"zero page size is unknown", 100, 0, 0, false},
		{"no overflow for max size", math.MaxUint64, 4096, math.MaxUint64, true},
		{"no overflow for odd page size", math.MaxUint64, 7, math.MaxUint64, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, sat := PageUpperBound(tc.size, tc.pageSize)
			if got != tc.want || sat != tc.sat {
				t.Errorf("PageUpperBound(%d, %d) = %d, sat=%v; want %d, sat=%v", tc.size, tc.pageSize, got, sat, tc.want, tc.sat)
			}
		})
	}
}

func TestEmptyDirIsCompleteZeroLedger(t *testing.T) {
	in := baseInput()
	in.StatUsed = 0
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("empty complete input reported incomplete: %v", rep.Problems)
	}
	if len(rep.Files) != 0 || rep.Named.Count != 0 || rep.Unlinked.Count != 0 || rep.Total.Count != 0 {
		t.Errorf("empty dir produced files: %+v", rep)
	}
	if len(rep.UIDRows) != 0 {
		t.Errorf("UIDRows = %+v, want empty", rep.UIDRows)
	}
	if !rep.UnaccountedKnown || rep.Unaccounted != 0 || rep.Exceeds {
		t.Errorf("unaccounted = known %v %d exceeds %v; want 0", rep.UnaccountedKnown, rep.Unaccounted, rep.Exceeds)
	}
	if rep.Accounted != 0 || len(rep.Problems) != 0 {
		t.Errorf("Accounted = %d, Problems = %v; want 0 and none", rep.Accounted, rep.Problems)
	}
}

func TestNamedAndUnlinkedStaySeparate(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{named("kept.bin", 10, 5000, 0, 1)}
	in.Scan.FDs = []procfs.FDLink{
		fdLink(100, 4, "/dev/shm/orphan.bin (deleted)", 20, 9000, 0, 0),
	}
	in.Scan.Maps = []procfs.MapRef{mapRef(200, "/dev/shm/kept.bin", 10)}
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("unexpected problems: %v", rep.Problems)
	}
	if len(rep.Files) != 2 {
		t.Fatalf("Files = %+v, want 2", rep.Files)
	}
	namedF := findFile(t, rep, 10)
	if !namedF.Named || namedF.Path != "/dev/shm/kept.bin" {
		t.Errorf("named file = %+v", namedF)
	}
	if len(namedF.Holders) != 1 || namedF.Holders[0] != 200 {
		t.Errorf("named holders = %v, want [200]", namedF.Holders)
	}
	unlinkedF := findFile(t, rep, 20)
	if unlinkedF.Named || unlinkedF.Path != "/dev/shm/orphan.bin (deleted)" {
		t.Errorf("unlinked file = %+v", unlinkedF)
	}
	if len(unlinkedF.Holders) != 1 || unlinkedF.Holders[0] != 100 {
		t.Errorf("unlinked holders = %v, want [100]", unlinkedF.Holders)
	}
	if rep.Named.Count != 1 || rep.Named.Bytes != 5000 || rep.Named.Pages != 8192 {
		t.Errorf("Named tally = %+v, want 1 file, 5000 bytes, 8192 pages", rep.Named)
	}
	if rep.Unlinked.Count != 1 || rep.Unlinked.Bytes != 9000 || rep.Unlinked.Pages != 12288 {
		t.Errorf("Unlinked tally = %+v, want 1 file, 9000 bytes, 12288 pages", rep.Unlinked)
	}
	if rep.Total.Count != 2 || rep.Total.Bytes != 14000 || rep.Total.Pages != 20480 {
		t.Errorf("Total tally = %+v, want 2 files, 14000 bytes, 20480 pages", rep.Total)
	}
	if rep.UnknownSizeCount != 0 || rep.UnknownUIDCount != 0 {
		t.Errorf("unknown counts = size %d uid %d, want 0/0", rep.UnknownSizeCount, rep.UnknownUIDCount)
	}
}

func TestInodeDedupAcrossFDsAndMaps(t *testing.T) {
	in := baseInput()
	in.StatUsed = 32768
	in.Entries = []procfs.DirEntry{named("shared.bin", 10, 5000, 0, 1)}
	in.Scan.FDs = []procfs.FDLink{
		fdLink(100, 4, "/dev/shm/orphan.bin (deleted)", 20, 9000, 0, 0),
		fdLink(100, 5, "/dev/shm/orphan.bin (deleted)", 20, 9000, 0, 0),
		fdLink(200, 7, "/dev/shm/orphan.bin (deleted)", 20, 9000, 0, 0),
		fdLink(300, 3, "/dev/shm/shared.bin", 10, 5000, 0, 1),
	}
	in.Scan.Maps = []procfs.MapRef{
		mapRef(200, "/dev/shm/orphan.bin (deleted)", 20),
		mapRef(200, "/dev/shm/orphan.bin (deleted)", 20),
		mapRef(300, "/dev/shm/shared.bin", 10),
		mapRef(400, "/dev/shm/orphan.bin (deleted)", 20),
	}
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("unexpected problems: %v", rep.Problems)
	}
	if len(rep.Files) != 2 {
		t.Fatalf("Files = %+v, want 2 inodes", rep.Files)
	}
	if rep.Unlinked.Bytes != 9000 {
		t.Errorf("Unlinked.Bytes = %d, want 9000 counted once (not per holder/fd)", rep.Unlinked.Bytes)
	}
	if rep.Unlinked.Pages != 12288 {
		t.Errorf("Unlinked.Pages = %d, want 12288 counted once", rep.Unlinked.Pages)
	}
	if rep.Named.Bytes != 5000 || rep.Named.Pages != 8192 {
		t.Errorf("Named tally = %+v, want 5000 bytes / 8192 pages once", rep.Named)
	}
	orphan := findFile(t, rep, 20)
	if len(orphan.Holders) != 3 || orphan.Holders[0] != 100 || orphan.Holders[1] != 200 || orphan.Holders[2] != 400 {
		t.Errorf("orphan holders = %v, want [100 200 400]", orphan.Holders)
	}
	if len(orphan.Instances) != 5 {
		t.Errorf("orphan instances = %+v, want 5 (2 fds pid 100, fd pid 200, map pid 200, map pid 400)", orphan.Instances)
	}
	shared := findFile(t, rep, 10)
	if len(shared.Holders) != 1 || shared.Holders[0] != 300 {
		t.Errorf("shared holders = %v, want [300]", shared.Holders)
	}
	if len(shared.Instances) != 2 || shared.Instances[0].Source() != "fd 3" || shared.Instances[1].Source() != "map" {
		t.Errorf("shared instances = %+v, want fd 3 then map", shared.Instances)
	}
	// The unlinked inode must not leak into the named count or vice versa.
	if rep.Named.Count != 1 || rep.Unlinked.Count != 1 || rep.Named.Bytes == rep.Unlinked.Bytes {
		t.Errorf("tallies mixed: named %+v unlinked %+v", rep.Named, rep.Unlinked)
	}
}

func TestDuplicateInstancesCollapse(t *testing.T) {
	in := baseInput()
	in.Scan.FDs = []procfs.FDLink{
		fdLink(100, 4, "/dev/shm/a.bin (deleted)", 1, 100, 0, 0),
		fdLink(100, 4, "/dev/shm/a.bin (deleted)", 1, 100, 0, 0),
	}
	in.Scan.Maps = []procfs.MapRef{
		mapRef(100, "/dev/shm/a.bin (deleted)", 1),
		mapRef(100, "/dev/shm/a.bin (deleted)", 1),
		mapRef(100, "/dev/shm/a.bin (deleted)", 1),
	}
	rep := Build(in)
	if len(rep.Files) != 1 {
		t.Fatalf("Files = %+v, want 1", rep.Files)
	}
	f := rep.Files[0]
	if len(f.Instances) != 2 {
		t.Errorf("instances = %+v, want exactly 2 (fd 4 and map)", f.Instances)
	}
	if len(f.Holders) != 1 || f.Holders[0] != 100 {
		t.Errorf("holders = %v, want [100]", f.Holders)
	}
	if f.Instances[0].Source() != "fd 4" || f.Instances[1].Source() != "map" {
		t.Errorf("sources = %q, %q; want fd 4, map", f.Instances[0].Source(), f.Instances[1].Source())
	}
}

func TestMapsOnlyUnlinkedIsUnknownNotZero(t *testing.T) {
	in := baseInput()
	in.StatUsed = 8192
	in.Scan.Maps = []procfs.MapRef{mapRef(500, "/dev/shm/mapped-only.bin (deleted)", 99)}
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("Complete = true, want false: a maps-only unlinked file has unknown size/owner")
	}
	if rep.ScanIncomplete {
		t.Error("ScanIncomplete = true, want false: the scan itself was complete")
	}
	if len(rep.Files) != 1 {
		t.Fatalf("Files = %+v, want 1", rep.Files)
	}
	f := rep.Files[0]
	if f.Named || f.SizeKnown || f.UIDKnown || f.PageKnown || f.NlinkKnown {
		t.Errorf("maps-only file claimed metadata: %+v", f)
	}
	if f.Path != "/dev/shm/mapped-only.bin (deleted)" {
		t.Errorf("path = %q, want (deleted) suffix", f.Path)
	}
	if len(f.Holders) != 1 || f.Holders[0] != 500 {
		t.Errorf("holders = %v, want [500]", f.Holders)
	}
	if rep.Unlinked.Count != 1 || rep.Unlinked.Bytes != 0 || rep.Unlinked.Pages != 0 {
		t.Errorf("Unlinked tally = %+v, want count 1 and no bytes/pages", rep.Unlinked)
	}
	if rep.UnknownSizeCount != 1 || rep.UnknownUIDCount != 1 {
		t.Errorf("unknown counts = size %d uid %d, want 1/1", rep.UnknownSizeCount, rep.UnknownUIDCount)
	}
	if len(rep.UIDRows) != 0 {
		t.Errorf("UIDRows = %+v, want none (owner unknown)", rep.UIDRows)
	}
	if len(rep.Problems) != 1 {
		t.Fatalf("Problems = %v, want one unknown-size problem", rep.Problems)
	}
	for _, want := range []string{"unlinked file ino 99", "dev 172", "mapped by pid 500", "size and owner unknown"} {
		if !strings.Contains(rep.Problems[0], want) {
			t.Errorf("problem %q missing %q", rep.Problems[0], want)
		}
	}
	if !rep.UnaccountedKnown || rep.Unaccounted != 8192 {
		t.Errorf("unaccounted = %v %d, want known 8192 (lower bound)", rep.UnaccountedKnown, rep.Unaccounted)
	}
}

func TestSameNameDifferentInodeNotMerged(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{named("x.bin", 2, 100, 0, 1)}
	in.Scan.FDs = []procfs.FDLink{fdLink(100, 4, "/dev/shm/x.bin (deleted)", 5, 100, 0, 0)}
	rep := Build(in)
	if len(rep.Files) != 2 {
		t.Fatalf("Files = %+v, want 2: same path text with different inode must not merge", rep.Files)
	}
	if rep.Named.Count != 1 || rep.Unlinked.Count != 1 {
		t.Errorf("named %d unlinked %d, want 1/1", rep.Named.Count, rep.Unlinked.Count)
	}
	if rep.Total.Bytes != 200 {
		t.Errorf("Total.Bytes = %d, want 200 (two separate files)", rep.Total.Bytes)
	}
}

func TestHardlinkNamedCollapsedAndFlagged(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		named("a.bin", 7, 100, 1, 2),
		named("b.bin", 7, 100, 1, 2),
	}
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("problems: %v", rep.Problems)
	}
	if len(rep.Files) != 1 {
		t.Fatalf("Files = %+v, want one inode for a hard link pair", rep.Files)
	}
	f := rep.Files[0]
	if !f.Named || !f.Hardlink || f.Nlink != 2 || f.Path != "/dev/shm/a.bin" {
		t.Errorf("hardlink file = %+v, want named, Hardlink true, nlink 2, path a.bin", f)
	}
	if rep.Named.Count != 1 || rep.Named.Bytes != 100 {
		t.Errorf("Named tally = %+v, want one file / 100 bytes", rep.Named)
	}
}

func TestSymlinkDirOtherExcludedFromFileLedger(t *testing.T) {
	in := baseInput()
	in.StatUsed = 0
	in.Entries = []procfs.DirEntry{
		{Name: "link", Size: 9, Kind: procfs.KindSymlink, Dev: testDev, Ino: 30, UID: 0, Nlink: 1},
		{Name: "sub", Size: 4096, Kind: procfs.KindDir, Dev: testDev, Ino: 31, UID: 0, Nlink: 2},
		{Name: "sock", Size: 0, Kind: procfs.KindOther, Dev: testDev, Ino: 32, UID: 0, Nlink: 1},
	}
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("problems: %v", rep.Problems)
	}
	if len(rep.Files) != 0 || rep.Named.Count != 0 || rep.Total.Bytes != 0 || rep.Total.Pages != 0 {
		t.Errorf("non-regular entries leaked into file ledger: %+v", rep)
	}
	if len(rep.UIDRows) != 0 {
		t.Errorf("UIDRows = %+v, want empty", rep.UIDRows)
	}
}

func TestUIDSummaryNumbersAndOrder(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		named("a", 1, 100, 1000, 1),
		named("b", 2, 50, 1000, 1),
		named("c", 3, 200, 0, 1),
		named("d", 4, 400, 500, 1),
	}
	in.Scan.FDs = []procfs.FDLink{
		fdLink(9, 3, "/dev/shm/e (deleted)", 5, 10, 500, 0),
	}
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("problems: %v", rep.Problems)
	}
	if len(rep.UIDRows) != 3 {
		t.Fatalf("UIDRows = %+v, want 3", rep.UIDRows)
	}
	want := []UIDRow{
		{UID: 500, Files: 2, Named: 1, Unlinked: 1, Bytes: 410, Pages: 8192},
		{UID: 0, Files: 1, Named: 1, Unlinked: 0, Bytes: 200, Pages: 4096},
		{UID: 1000, Files: 2, Named: 2, Unlinked: 0, Bytes: 150, Pages: 8192},
	}
	for i, w := range want {
		got := rep.UIDRows[i]
		if got.UID != w.UID || got.Files != w.Files || got.Named != w.Named || got.Unlinked != w.Unlinked || got.Bytes != w.Bytes || got.Pages != w.Pages {
			t.Errorf("UIDRows[%d] = %+v, want %+v", i, got, w)
		}
	}
}

func TestUIDSummaryTieBreakers(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		named("a", 1, 100, 7, 1),
		named("b", 2, 100, 3, 1),
		named("c", 3, 50, 9, 1),
		named("d", 4, 50, 9, 1),
	}
	rep := Build(in)
	if len(rep.UIDRows) != 3 {
		t.Fatalf("UIDRows = %+v, want 3", rep.UIDRows)
	}
	// Equal bytes: more files first (uid 9), then uid ascending (3 before 7).
	got := []uint32{rep.UIDRows[0].UID, rep.UIDRows[1].UID, rep.UIDRows[2].UID}
	want := []uint32{9, 3, 7}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("uid order = %v, want %v", got, want)
		}
	}
	if rep.UIDRows[0].Files != 2 || rep.UIDRows[1].Files != 1 || rep.UIDRows[2].Files != 1 {
		t.Errorf("file counts = %d/%d/%d, want 2/1/1", rep.UIDRows[0].Files, rep.UIDRows[1].Files, rep.UIDRows[2].Files)
	}
}

func TestFileOrderAndTopSelection(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		named("small", 5, 30, 0, 1),
		named("tie-high", 30, 50, 0, 1),
		named("big-b", 20, 100, 0, 1),
		named("big-a", 10, 100, 0, 1),
		named("big-c", 25, 100, 0, 1),
	}
	in.Scan.Maps = []procfs.MapRef{mapRef(1, "/dev/shm/unknown (deleted)", 99)}
	rep := Build(in)
	wantOrder := []uint64{10, 20, 25, 30, 5, 99}
	if len(rep.Files) != len(wantOrder) {
		t.Fatalf("Files = %+v, want %d", rep.Files, len(wantOrder))
	}
	for i, ino := range wantOrder {
		if rep.Files[i].Ino != ino {
			t.Errorf("Files[%d].Ino = %d, want %d (size desc, inode asc, unknown size last)", i, rep.Files[i].Ino, ino)
		}
	}
}

func TestInodeTieOrderIsNotInsertionOrder(t *testing.T) {
	in := baseInput()
	// Insert in descending inode order; output must be ascending inode for
	// equal sizes, independent of input order.
	in.Entries = []procfs.DirEntry{
		named("d", 40, 4096, 0, 1),
		named("c", 30, 4096, 0, 1),
		named("b", 20, 4096, 0, 1),
		named("a", 10, 4096, 0, 1),
	}
	rep := Build(in)
	for i, ino := range []uint64{10, 20, 30, 40} {
		if rep.Files[i].Ino != ino {
			t.Fatalf("Files order = %+v, want inode ascending 10,20,30,40", rep.Files)
		}
	}
}

func TestUnaccountedBranches(t *testing.T) {
	cases := []struct {
		name        string
		used        uint64
		usedKnown   bool
		usedSat     bool
		entriesErr  error
		pageSize    uint64
		wantKnown   bool
		wantUnacc   uint64
		wantExceeds bool
		wantBy      uint64
		wantNote    string
	}{
		{"used above accounted", 16384, true, false, nil, 4096, true, 4096, false, 0, ""},
		{"used equals accounted", 12288, true, false, nil, 4096, true, 0, false, 0, ""},
		{"accounted exceeds used is flagged", 4096, true, false, nil, 4096, true, 0, true, 8192, ""},
		{"statfs unknown", 0, false, false, nil, 4096, false, 0, false, 0, "statfs used is unknown"},
		{"statfs saturated", 0, true, true, nil, 4096, false, 0, false, 0, "saturated"},
		{"entries unknown", 16384, true, false, errors.New("permission denied"), 4096, false, 0, false, 0, "directory listing is unknown"},
		{"page size unknown", 16384, true, false, nil, 0, false, 0, false, 0, "page size is unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Entries = []procfs.DirEntry{named("a", 1, 9000, 0, 1)} // page upper bound 12288
			in.StatUsed, in.StatUsedKnown, in.StatUsedSat = tc.used, tc.usedKnown, tc.usedSat
			in.EntriesErr = tc.entriesErr
			in.PageSize = tc.pageSize
			rep := Build(in)
			if rep.UnaccountedKnown != tc.wantKnown {
				t.Fatalf("UnaccountedKnown = %v, want %v (note %q)", rep.UnaccountedKnown, tc.wantKnown, rep.UnaccountedNote)
			}
			if tc.wantKnown {
				if rep.Unaccounted != tc.wantUnacc || rep.Exceeds != tc.wantExceeds || rep.ExceedsBy != tc.wantBy {
					t.Errorf("unaccounted = %d exceeds=%v by=%d; want %d / %v / %d",
						rep.Unaccounted, rep.Exceeds, rep.ExceedsBy, tc.wantUnacc, tc.wantExceeds, tc.wantBy)
				}
			} else if !strings.Contains(rep.UnaccountedNote, tc.wantNote) {
				t.Errorf("UnaccountedNote = %q, want substring %q", rep.UnaccountedNote, tc.wantNote)
			}
		})
	}
}

func TestUnaccountedSaturatedWhenAccountedSaturates(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		named("huge", 1, math.MaxUint64, 0, 1),
		named("more", 2, 1, 0, 1),
	}
	in.StatUsed = 4096
	rep := Build(in)
	if rep.AccountedSat != true || rep.Accounted != math.MaxUint64 {
		t.Errorf("Accounted = %d sat=%v, want MaxUint64 saturated", rep.Accounted, rep.AccountedSat)
	}
	if rep.UnaccountedKnown {
		t.Errorf("UnaccountedKnown = true with saturated accounted (unaccounted %d)", rep.Unaccounted)
	}
	if !strings.Contains(rep.UnaccountedNote, "saturated") {
		t.Errorf("note = %q, want saturated disclosure", rep.UnaccountedNote)
	}
}

func TestGapsBudgetAndMalformedAreProblems(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*Input)
		want  string
	}{
		{"fd directory gap", func(in *Input) {
			in.Scan.Gaps = []procfs.ScanGap{{PID: 300, Stage: "fd directory", Reason: "permission denied"}}
		}, "file scan fd directory pid 300: permission denied"},
		{"fd stat gap", func(in *Input) {
			in.Scan.Gaps = []procfs.ScanGap{{PID: 301, Stage: "fd stat", Reason: "input/output error"}}
		}, "file scan fd stat pid 301: input/output error"},
		{"process list gap", func(in *Input) {
			in.Scan.Gaps = []procfs.ScanGap{{Stage: "process list", Reason: "open /proc: no such file"}}
		}, "file scan process list: open /proc: no such file"},
		{"budget hit", func(in *Input) {
			in.Scan.BudgetHit = "fd budget reached: stopped after 10 file descriptors (limit 10)"
		}, "file scan: fd budget reached"},
		{"malformed maps", func(in *Input) {
			in.Scan.MapsMalformed = 2
		}, "2 /dev/shm mapping line(s) could not be parsed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			tc.tweak(&in)
			rep := Build(in)
			if rep.Complete() {
				t.Fatal("Complete = true, want false")
			}
			if !rep.ScanIncomplete {
				t.Error("ScanIncomplete = false, want true")
			}
			if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], tc.want) {
				t.Errorf("Problems = %v, want one containing %q", rep.Problems, tc.want)
			}
		})
	}
}

func TestChurnCountsAreNotProblems(t *testing.T) {
	in := baseInput()
	in.Scan.ProcsSeen = 10
	in.Scan.ProcsScanned = 10
	in.Scan.ProcsVanished = 2
	in.Scan.FDDirsGone = 1
	in.Scan.FDsVanished = 3
	rep := Build(in)
	if !rep.Complete() {
		t.Errorf("Complete = false on churn only: %v", rep.Problems)
	}
	if rep.ScanIncomplete {
		t.Error("ScanIncomplete = true on churn only, want false")
	}
	if len(rep.Problems) != 0 {
		t.Errorf("Problems = %v, want none", rep.Problems)
	}
}

func TestEntriesErrorLeavesNamedUnknownButKeepsUnlinked(t *testing.T) {
	in := baseInput()
	in.EntriesErr = errors.New("permission denied")
	in.Scan.FDs = []procfs.FDLink{fdLink(100, 4, "/dev/shm/open (deleted)", 8, 4096, 0, 0)}
	rep := Build(in)
	if rep.EntriesKnown {
		t.Fatal("EntriesKnown = true, want false")
	}
	if rep.EntriesReason != "permission denied" {
		t.Errorf("EntriesReason = %q", rep.EntriesReason)
	}
	if rep.Complete() {
		t.Error("Complete = true with unreadable entries, want false")
	}
	if len(rep.Problems) != 0 {
		t.Errorf("Problems = %v, want none (the POSIX section owns the entries problem)", rep.Problems)
	}
	if rep.Unlinked.Count != 1 || rep.Unlinked.Bytes != 4096 {
		t.Errorf("Unlinked = %+v, want the readable fd still tallied", rep.Unlinked)
	}
	if rep.UnaccountedKnown || !strings.Contains(rep.UnaccountedNote, "directory listing is unknown") {
		t.Errorf("unaccounted = known %v note %q, want unknown naming the listing", rep.UnaccountedKnown, rep.UnaccountedNote)
	}
}

func TestInodeZeroIsRejectedNotMerged(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{named("a", 0, 100, 0, 1), named("b", 0, 100, 0, 1)}
	in.Scan.FDs = []procfs.FDLink{fdLink(1, 2, "/dev/shm/c (deleted)", 0, 100, 0, 0)}
	in.Scan.Maps = []procfs.MapRef{mapRef(3, "/dev/shm/d (deleted)", 0)}
	rep := Build(in)
	if len(rep.Files) != 0 {
		t.Errorf("Files = %+v, want none: inode 0 is not an identity", rep.Files)
	}
	if len(rep.Problems) != 4 {
		t.Fatalf("Problems = %v, want 4 (2 named, 1 fd, 1 maps)", rep.Problems)
	}
	for i, want := range []string{"named file /dev/shm/a", "named file /dev/shm/b", "fd link pid 1 fd 2", "maps pid 3"} {
		if !strings.Contains(rep.Problems[i], want) {
			t.Errorf("Problems[%d] = %q, want substring %q", i, rep.Problems[i], want)
		}
	}
}

func TestUnknownSizeSortsLastAndExcludedFromTallies(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{named("small", 1, 1, 0, 1)}
	in.Scan.Maps = []procfs.MapRef{mapRef(9, "/dev/shm/ghost (deleted)", 500)}
	rep := Build(in)
	if len(rep.Files) != 2 {
		t.Fatalf("Files = %+v, want 2", rep.Files)
	}
	if rep.Files[0].Ino != 1 || !rep.Files[0].SizeKnown {
		t.Errorf("Files[0] = %+v, want known-size file first", rep.Files[0])
	}
	if rep.Files[1].Ino != 500 || rep.Files[1].SizeKnown {
		t.Errorf("Files[1] = %+v, want unknown-size file last", rep.Files[1])
	}
	if rep.Unlinked.Count != 1 || rep.Unlinked.Bytes != 0 || rep.Unlinked.Pages != 0 {
		t.Errorf("Unlinked = %+v, want count 1 with no bytes/pages", rep.Unlinked)
	}
	if rep.Total.Count != 2 || rep.Total.Bytes != 1 || rep.Total.Pages != 4096 {
		t.Errorf("Total = %+v, want 2 files with only the known 1 byte / 4096 page", rep.Total)
	}
	if rep.UnknownUIDCount != 1 || rep.UnknownSizeCount != 1 {
		t.Errorf("unknown counts = uid %d size %d, want 1/1", rep.UnknownUIDCount, rep.UnknownSizeCount)
	}
}

func TestTalliesSaturateWithoutWrapping(t *testing.T) {
	in := baseInput()
	in.Entries = []procfs.DirEntry{
		named("huge", 1, math.MaxUint64, 5, 1),
		named("tiny", 2, 1, 5, 1),
	}
	rep := Build(in)
	if rep.Named.Bytes != math.MaxUint64 || !rep.Named.BytesSat {
		t.Errorf("Named.Bytes = %d sat=%v, want MaxUint64 saturated", rep.Named.Bytes, rep.Named.BytesSat)
	}
	if rep.Total.Bytes != math.MaxUint64 || !rep.Total.BytesSat {
		t.Errorf("Total.Bytes = %d sat=%v, want MaxUint64 saturated", rep.Total.Bytes, rep.Total.BytesSat)
	}
	if rep.Named.Pages != math.MaxUint64 || !rep.Named.PagesSat {
		t.Errorf("Named.Pages = %d sat=%v, want MaxUint64 saturated", rep.Named.Pages, rep.Named.PagesSat)
	}
	if len(rep.UIDRows) != 1 || rep.UIDRows[0].Bytes != math.MaxUint64 || !rep.UIDRows[0].BytesSat {
		t.Errorf("UIDRows = %+v, want uid 5 saturated", rep.UIDRows)
	}
}

func TestPageSizeZeroMakesPagesUnknown(t *testing.T) {
	in := baseInput()
	in.PageSize = 0
	in.Entries = []procfs.DirEntry{named("a", 1, 100, 0, 1)}
	rep := Build(in)
	if rep.PagesKnown {
		t.Fatal("PagesKnown = true with page size 0")
	}
	f := rep.Files[0]
	if f.PageKnown || f.PageUpper != 0 || f.PageSat {
		t.Errorf("file page fields = known %v upper %d, want unknown/0", f.PageKnown, f.PageUpper)
	}
	if rep.Total.Pages != 0 || rep.Total.PagesSat {
		t.Errorf("Total.Pages = %d, want 0 with no saturation claim", rep.Total.Pages)
	}
	if rep.UnaccountedKnown {
		t.Error("UnaccountedKnown = true without page size")
	}
	found := false
	for _, p := range rep.Problems {
		if strings.Contains(p, "page size is unknown") {
			found = true
		}
	}
	if !found {
		t.Errorf("Problems = %v, want page size disclosure", rep.Problems)
	}
}

func TestUnlinkedFileMetadataFilledFromLaterFD(t *testing.T) {
	// Even if an inode is first seen through maps, a stat-backed fd in the
	// same scan supplies size and owner.
	in := baseInput()
	in.Scan.Maps = []procfs.MapRef{mapRef(200, "/dev/shm/zombie (deleted)", 77)}
	in.Scan.FDs = []procfs.FDLink{fdLink(100, 3, "/dev/shm/zombie (deleted)", 77, 5000, 42, 0)}
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("problems: %v", rep.Problems)
	}
	f := findFile(t, rep, 77)
	if !f.SizeKnown || f.Size != 5000 || !f.UIDKnown || f.UID != 42 || !f.PageKnown || f.PageUpper != 8192 {
		t.Errorf("merged file = %+v, want metadata from fd", f)
	}
	if len(f.Holders) != 2 || f.Holders[0] != 100 || f.Holders[1] != 200 {
		t.Errorf("holders = %v, want [100 200]", f.Holders)
	}
}

func TestInstanceSourceRendering(t *testing.T) {
	cases := []struct {
		inst Instance
		want string
	}{
		{Instance{PID: 1, Kind: SourceFD, FD: 4}, "fd 4"},
		{Instance{PID: 1, Kind: SourceFD, FD: 0}, "fd 0"},
		{Instance{PID: 1, Kind: SourceMap}, "map"},
	}
	for _, tc := range cases {
		if got := tc.inst.Source(); got != tc.want {
			t.Errorf("Source() = %q, want %q", got, tc.want)
		}
	}
}

func TestDeletedPathNormalizesOnce(t *testing.T) {
	if got := deletedPath("/dev/shm/a"); got != "/dev/shm/a (deleted)" {
		t.Errorf("deletedPath plain = %q", got)
	}
	if got := deletedPath("/dev/shm/a (deleted)"); got != "/dev/shm/a (deleted)" {
		t.Errorf("deletedPath already = %q", got)
	}
}
