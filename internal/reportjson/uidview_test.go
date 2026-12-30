package reportjson

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/probe"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/shmfiles"
	"github.com/atop0914/shmwhy/internal/sysvipc"
	"github.com/atop0914/shmwhy/internal/want"
)

// uidInputWithSegments is the complete base input plus three ledger rows:
// two owned by uid 0 (one attributed with a holder, one removed) and one
// owned by uid 1000.
func uidInputWithSegments() Input {
	in := measuredEmptyInput()
	rows := []ledger.SegmentRow{
		{
			Segment:    sysvipc.Segment{Key: 0x12345678, ShmID: 0, Mode: 0o600, Size: 4096, NAttch: 1, UID: 0},
			Attributed: true,
			Holders:    []int{100, 200},
		},
		{
			Segment:    sysvipc.Segment{Key: 0, ShmID: 1, Mode: 0o1600, Size: 4096, NAttch: 1, UID: 0},
			Attributed: false,
			Note:       "not attributable (removed, key 0)",
		},
		{
			Segment:    sysvipc.Segment{Key: 0, ShmID: 2, Mode: 0o600, Size: 16384, NAttch: 0, UID: 1000},
			Attributed: false,
			Note:       "not attributable (private, key 0)",
		},
	}
	in.Ledger.Rows = rows
	in.Ledger.ByUID = []ledger.UIDRow{
		{UID: 1000, Segments: 1, Attached: 0, Bytes: 16384, AttachedBytes: 0},
		{UID: 0, Segments: 2, Attached: 2, Bytes: 8192, AttachedBytes: 8192},
	}
	in.Ledger.Totals = ledger.Totals{Segments: 3, Attached: 2, MarkedForDeletion: 1, Unattached: 1, Bytes: 24576, AttachedBytes: 8192}
	return in
}

// uidFile builds one file ledger entry owned by uid.
func uidFile(ino uint64, name string, named bool, uid uint32, size uint64, page uint64) shmfiles.File {
	return shmfiles.File{
		Dev: 9, Ino: ino, Named: named, Path: "/dev/shm/" + name,
		UID: uid, UIDKnown: true,
		Size: size, SizeKnown: true,
		Nlink: 1, NlinkKnown: true,
		PageUpper: page, PageKnown: true,
		Instances: []shmfiles.Instance{{PID: 300, Kind: shmfiles.SourceFD, FD: 3}},
		Holders:   []int{300},
	}
}

func encodeUIDLine(t *testing.T, v UIDView) (string, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeLine(&buf, v); err != nil {
		t.Fatalf("EncodeLine: %v", err)
	}
	raw := buf.String()
	if strings.Count(raw, "\n") != 1 || !strings.HasSuffix(raw, "\n") {
		t.Fatalf("UIDView line is not exactly one newline-terminated line:\n%q", raw)
	}
	line := strings.TrimSuffix(raw, "\n")
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("line is not one JSON object: %v\n%s", err, raw)
	}
	if dec.More() {
		t.Fatalf("line has trailing content after the object:\n%s", raw)
	}
	return raw, m
}

func TestBuildUIDViewMeasuredZero(t *testing.T) {
	in := measuredEmptyInput()
	v := BuildUIDView(in, 4242)
	if v.SchemaVersion != SchemaVersion {
		t.Errorf("schema_version = %d, want %d", v.SchemaVersion, SchemaVersion)
	}
	if v.Scope != (UIDScope{Kind: ScopeKindUID, UID: 4242, DevShm: "/dev/shm"}) {
		t.Errorf("scope = %+v", v.Scope)
	}
	if v.Status != 0 || len(v.Incomplete) != 0 {
		t.Fatalf("status = %d incomplete = %v, want 0 and empty", v.Status, v.Incomplete)
	}
	if !v.Segments.TableKnown {
		t.Error("segments.table_known = false, want true")
	}
	if v.Segments.Rows == nil || len(v.Segments.Rows) != 0 {
		t.Errorf("segments.rows = %#v, want a measured empty list", v.Segments.Rows)
	}
	for _, c := range []struct {
		name string
		n    NullableUint
	}{
		{"segments", v.Segments.Segments},
		{"attached", v.Segments.Attached},
		{"bytes", v.Segments.Bytes},
		{"attached_bytes", v.Segments.AttachedBytes},
		{"files_count", v.Files.FilesCount},
		{"named_files", v.Files.Named},
		{"unlinked_files", v.Files.Unlinked},
		{"file bytes", v.Files.Bytes},
		{"file pages", v.Files.PageUpperBound},
	} {
		n, ok := c.n.Value()
		if !ok || n != 0 {
			t.Errorf("%s = (%d, %v), want measured zero", c.name, n, ok)
		}
	}
	if !v.Files.Known || v.Files.Files == nil || len(v.Files.Files) != 0 {
		t.Errorf("files = %+v, want known and a measured empty list", v.Files)
	}
	if v.Files.UnknownOwnerFiles != 0 {
		t.Errorf("unknown_owner_files = %d, want 0", v.Files.UnknownOwnerFiles)
	}

	raw, m := encodeUIDLine(t, v)
	for _, want := range []string{`"status":0`, `"rows":[]`, `"files":[]`, `"incomplete":[]`, `"unknown_owner_files":0`} {
		if !strings.Contains(raw, want) {
			t.Errorf("measured zero line missing %s:\n%s", want, raw)
		}
	}
	// Reverse assertions: a measured zero never carries a null list or an
	// unknown wrapper.
	for _, bad := range []string{`"rows":null`, `"files":null`, `"value":null`, `"incomplete":null`} {
		if strings.Contains(raw, bad) {
			t.Errorf("measured zero line contains %s:\n%s", bad, raw)
		}
	}
	wantNumber(t, m, "schema_version", "1")
	wantNumber(t, m, "status", "0")
	scope := object(t, m, "scope")
	wantString(t, scope, "kind", "uid")
	wantNumber(t, scope, "uid", "4242")
	wantString(t, scope, "devshm", "/dev/shm")
}

func TestBuildUIDViewSegmentsSlice(t *testing.T) {
	in := uidInputWithSegments()
	v0 := BuildUIDView(in, 0)
	if v0.Status != 0 {
		t.Fatalf("status = %d incomplete = %v, want 0", v0.Status, v0.Incomplete)
	}
	for _, c := range []struct {
		name string
		n    NullableUint
		want uint64
	}{
		{"segments", v0.Segments.Segments, 2},
		{"attached", v0.Segments.Attached, 2},
		{"bytes", v0.Segments.Bytes, 8192},
		{"attached_bytes", v0.Segments.AttachedBytes, 8192},
	} {
		n, ok := c.n.Value()
		if !ok || n != c.want {
			t.Errorf("uid 0 %s = (%d, %v), want %d", c.name, n, ok, c.want)
		}
	}
	if len(v0.Segments.Rows) != 2 {
		t.Fatalf("uid 0 rows len = %d, want 2", len(v0.Segments.Rows))
	}
	if v0.Segments.Rows[0].ShmID != 0 || v0.Segments.Rows[1].ShmID != 1 {
		t.Errorf("uid 0 shmids = %d,%d, want 0,1", v0.Segments.Rows[0].ShmID, v0.Segments.Rows[1].ShmID)
	}
	if !reflect.DeepEqual(v0.Segments.Rows[0].Holders, []int{100, 200}) {
		t.Errorf("row 0 holders = %v, want [100 200]", v0.Segments.Rows[0].Holders)
	}
	if v0.Segments.Rows[1].Holders != nil {
		t.Errorf("removed row holders = %v, want null", v0.Segments.Rows[1].Holders)
	}
	if v0.Segments.Rows[1].Note != "not attributable (removed, key 0)" {
		t.Errorf("removed row note = %q", v0.Segments.Rows[1].Note)
	}

	// Rows in a uid slice are spelled exactly as the full document spells them.
	doc := Build(in)
	for i, row := range doc.Ledger.Rows {
		if row.UID != 0 {
			continue
		}
		if !reflect.DeepEqual(row, v0.Segments.Rows[i]) {
			t.Errorf("slice row %d differs from the document row:\n%+v\n%+v", i, row, v0.Segments.Rows[i])
		}
	}

	v1000 := BuildUIDView(in, 1000)
	if n, _ := v1000.Segments.Segments.Value(); n != 1 {
		t.Errorf("uid 1000 segments = %d, want 1", n)
	}
	if n, _ := v1000.Segments.Attached.Value(); n != 0 {
		t.Errorf("uid 1000 attached = %d, want 0", n)
	}
	if n, _ := v1000.Segments.AttachedBytes.Value(); n != 0 {
		t.Errorf("uid 1000 attached bytes = %d, want 0", n)
	}
	if len(v1000.Segments.Rows) != 1 || v1000.Segments.Rows[0].ShmID != 2 {
		t.Errorf("uid 1000 rows = %+v, want only shmid 2", v1000.Segments.Rows)
	}

	// A uid with no segment at all is a measured zero, not an unknown.
	v7 := BuildUIDView(in, 7)
	if v7.Status != 0 {
		t.Errorf("uid 7 status = %d, want 0", v7.Status)
	}
	if v7.Segments.Rows == nil || len(v7.Segments.Rows) != 0 {
		t.Errorf("uid 7 rows = %#v, want []", v7.Segments.Rows)
	}
	if n, ok := v7.Segments.Bytes.Value(); !ok || n != 0 {
		t.Errorf("uid 7 bytes = (%d, %v), want measured zero", n, ok)
	}
}

func TestBuildUIDViewTableUnknownIsNullNotEmpty(t *testing.T) {
	in := allUnknownInput()
	v := BuildUIDView(in, 0)
	if v.Status != 3 {
		t.Errorf("status = %d, want 3", v.Status)
	}
	if v.Segments.TableKnown {
		t.Fatal("segments.table_known = true, want false")
	}
	if v.Segments.Rows != nil {
		t.Errorf("segments.rows = %#v, want nil", v.Segments.Rows)
	}
	for _, c := range []struct {
		name string
		n    NullableUint
	}{
		{"segments", v.Segments.Segments},
		{"attached", v.Segments.Attached},
		{"bytes", v.Segments.Bytes},
		{"attached_bytes", v.Segments.AttachedBytes},
	} {
		if _, ok := c.n.Value(); ok {
			t.Errorf("%s is known, want null when the table is unknown", c.name)
		}
		if c.n.Reason() == "" {
			t.Errorf("%s is unknown without a reason", c.name)
		}
	}

	raw, m := encodeUIDLine(t, v)
	if !strings.Contains(raw, `"rows":null`) {
		t.Errorf("unknown table must encode rows as null:\n%s", raw)
	}
	if strings.Contains(raw, `"rows":[]`) {
		t.Errorf("unknown table encoded rows as a measured empty list:\n%s", raw)
	}
	seg := object(t, m, "segments")
	wantBool(t, seg, "table_known", false)
	wantString(t, seg, "table_reason", "shm table: permission denied")
	assertNull(t, seg, "rows")
	wrapperNull(t, seg, "segments", "shm table: permission denied")
	found := false
	for _, p := range array(t, m, "incomplete") {
		if strings.Contains(p.(string), "uid view: the System V shm table is unknown, so the segments of uid 0 are unknown") {
			found = true
		}
	}
	if !found {
		t.Errorf("incomplete does not explain the unknown table:\n%v", m["incomplete"])
	}
}

func TestBuildUIDViewFilesUnknownWhenListingUnknown(t *testing.T) {
	in := measuredEmptyInput()
	in.Files.EntriesKnown = false
	in.Files.EntriesReason = "readdir /dev/shm: permission denied"
	in.Files.Problems = []string{"entries /dev/shm: permission denied"}
	v := BuildUIDView(in, 0)
	if v.Status != 3 {
		t.Errorf("status = %d, want 3", v.Status)
	}
	if v.Files.Known {
		t.Fatal("files.known = true, want false when the listing is unknown")
	}
	if v.Files.Files != nil {
		t.Errorf("files.files = %#v, want nil", v.Files.Files)
	}
	if !strings.Contains(v.Files.Reason, "directory listing is unknown") || !strings.Contains(v.Files.Reason, "permission denied") {
		t.Errorf("files.reason = %q", v.Files.Reason)
	}
	for _, n := range []NullableUint{v.Files.FilesCount, v.Files.Named, v.Files.Unlinked, v.Files.Bytes, v.Files.PageUpperBound} {
		if _, ok := n.Value(); ok || n.Reason() == "" {
			t.Errorf("unknown file list tally = known %v, reason %q; want null with a reason", ok, n.Reason())
		}
	}
	if _, ok := v.Files.BytesSat.Value(); ok {
		t.Error("bytes_saturated is known, want null when the file list is unknown")
	}

	raw, m := encodeUIDLine(t, v)
	if strings.Contains(raw, `"files":[]`) {
		t.Errorf("unknown listing must not claim an empty file list:\n%s", raw)
	}
	files := object(t, m, "files")
	wantBool(t, files, "known", false)
	assertNull(t, files, "files")
	wrapperNull(t, files, "files_count", "permission denied")
	found := false
	for _, p := range array(t, m, "incomplete") {
		if strings.Contains(p.(string), "uid view: the file list of uid 0 in /dev/shm is unknown") {
			found = true
		}
	}
	if !found {
		t.Errorf("incomplete does not explain the unknown file list:\n%v", m["incomplete"])
	}
}

func TestBuildUIDViewFilesUnknownWhenScanIncomplete(t *testing.T) {
	in := measuredEmptyInput()
	in.Files.ScanIncomplete = true
	in.Files.Scan = procfs.FileScan{Gaps: []procfs.ScanGap{{PID: 300, Stage: "fd", Reason: "permission denied"}}}
	in.Files.Problems = []string{"file scan fd pid 300: permission denied"}
	v := BuildUIDView(in, 0)
	if v.Files.Known {
		t.Fatal("files.known = true, want false when the scan is incomplete")
	}
	if v.Files.Files != nil {
		t.Errorf("files.files = %#v, want nil", v.Files.Files)
	}
	if !strings.Contains(v.Files.Reason, "scan is incomplete") {
		t.Errorf("files.reason = %q, want the incomplete-scan reason", v.Files.Reason)
	}
	if v.Status != 3 {
		t.Errorf("status = %d, want 3", v.Status)
	}
	raw, _ := encodeUIDLine(t, v)
	if strings.Contains(raw, `"files":[]`) || !strings.Contains(raw, `"files":null`) {
		t.Errorf("incomplete scan must encode the list as null:\n%s", raw)
	}
}

func TestBuildUIDViewFilesAttributed(t *testing.T) {
	in := measuredEmptyInput()
	in.Files.Files = []shmfiles.File{
		uidFile(10, "a.bin", true, 0, 4096, 4096),
		uidFile(11, "b.bin", false, 0, 8192, 8192),
		uidFile(12, "c.bin", true, 1000, 16384, 16384),
	}
	in.Files.UIDRows = []shmfiles.UIDRow{
		{UID: 1000, Files: 1, Named: 1, Bytes: 16384, Pages: 16384},
		{UID: 0, Files: 2, Named: 1, Unlinked: 1, Bytes: 12288, Pages: 12288},
	}
	v := BuildUIDView(in, 0)
	if v.Status != 0 {
		t.Fatalf("status = %d incomplete = %v, want 0", v.Status, v.Incomplete)
	}
	if !v.Files.Known || v.Files.UnknownOwnerFiles != 0 {
		t.Fatalf("files = known %v unknown owners %d", v.Files.Known, v.Files.UnknownOwnerFiles)
	}
	if len(v.Files.Files) != 2 {
		t.Fatalf("uid 0 files len = %d, want 2", len(v.Files.Files))
	}
	if v.Files.Files[0].Inode != 10 || v.Files.Files[1].Inode != 11 {
		t.Errorf("uid 0 inodes = %d,%d, want 10,11 (report order)", v.Files.Files[0].Inode, v.Files.Files[1].Inode)
	}
	if v.Files.Files[1].Named {
		t.Error("second uid 0 file is named=true, want unlinked")
	}
	for _, c := range []struct {
		name string
		n    NullableUint
		want uint64
	}{
		{"files_count", v.Files.FilesCount, 2},
		{"named_files", v.Files.Named, 1},
		{"unlinked_files", v.Files.Unlinked, 1},
		{"bytes", v.Files.Bytes, 12288},
		{"page upper bound", v.Files.PageUpperBound, 12288},
	} {
		n, ok := c.n.Value()
		if !ok || n != c.want {
			t.Errorf("uid 0 %s = (%d, %v), want %d", c.name, n, ok, c.want)
		}
	}
	if sat, ok := v.Files.BytesSat.Value(); !ok || sat {
		t.Errorf("bytes_saturated = (%v, %v), want measured false", sat, ok)
	}

	// The other uid sees only its own file, and a third uid sees a measured zero.
	v1000 := BuildUIDView(in, 1000)
	if len(v1000.Files.Files) != 1 || v1000.Files.Files[0].Inode != 12 {
		t.Errorf("uid 1000 files = %+v, want only inode 12", v1000.Files.Files)
	}
	v7 := BuildUIDView(in, 7)
	if v7.Status != 0 || v7.Files.Files == nil || len(v7.Files.Files) != 0 {
		t.Errorf("uid 7 files = %#v status %d, want measured [] and 0", v7.Files.Files, v7.Status)
	}

	raw, m := encodeUIDLine(t, v)
	if !strings.Contains(raw, `"files_count":{"value":2,"reason":""}`) {
		t.Errorf("line missing the measured file count:\n%s", raw)
	}
	files := object(t, m, "files")
	arr, ok := files["files"].([]any)
	if !ok || len(arr) != 2 {
		t.Errorf("files.files = %v, want an array of 2", files["files"])
	}
}

func TestBuildUIDViewUnknownOwnerFilesDisclosed(t *testing.T) {
	in := measuredEmptyInput()
	// One file owned by uid 0, plus two maps-only files whose owner is unknown.
	in.Files.Files = []shmfiles.File{
		uidFile(10, "owned.bin", true, 0, 4096, 4096),
		{
			Dev: 9, Ino: 77, Path: "/dev/shm/orphan.bin (deleted)",
			Instances: []shmfiles.Instance{{PID: 301, Kind: shmfiles.SourceMap}},
			Holders:   []int{301},
		},
		{
			Dev: 9, Ino: 78, Path: "/dev/shm/orphan2.bin (deleted)",
			Instances: []shmfiles.Instance{{PID: 302, Kind: shmfiles.SourceMap}},
			Holders:   []int{302},
		},
	}
	in.Files.UnknownUIDCount = 2
	in.Files.UnknownSizeCount = 2
	in.Files.Problems = []string{
		"unlinked file ino 77 dev 9 (mapped by pid 301): size and owner unknown: no open fd refers to it and /proc/<pid>/maps records neither",
		"unlinked file ino 78 dev 9 (mapped by pid 302): size and owner unknown: no open fd refers to it and /proc/<pid>/maps records neither",
	}

	v := BuildUIDView(in, 0)
	if v.Status != 3 {
		t.Errorf("status = %d, want 3 when files of unknown owner exist", v.Status)
	}
	if v.Files.UnknownOwnerFiles != 2 {
		t.Errorf("unknown_owner_files = %d, want 2", v.Files.UnknownOwnerFiles)
	}
	if !v.Files.Known {
		t.Errorf("files.known = false: the listing and scan were complete, the unknown-owner files are disclosed separately")
	}
	if len(v.Files.Files) != 1 || v.Files.Files[0].Inode != 10 {
		t.Errorf("uid 0 files = %+v, want only the owned file (inode 10)", v.Files.Files)
	}
	disclosed := false
	for _, p := range v.Incomplete {
		if strings.Contains(p, "uid view: 2 file(s) have an unknown owner and cannot be attributed to uid 0") {
			disclosed = true
		}
	}
	if !disclosed {
		t.Errorf("incomplete does not disclose the unknown-owner files:\n%v", v.Incomplete)
	}

	raw, m := encodeUIDLine(t, v)
	if !strings.Contains(raw, `"unknown_owner_files":2`) {
		t.Errorf("line does not carry unknown_owner_files=2:\n%s", raw)
	}
	if strings.Contains(raw, `"inode":77`) || strings.Contains(raw, `"inode":78`) {
		t.Errorf("an unknown-owner file was attributed to uid 0:\n%s", raw)
	}

	// Another uid is told the same count and also cannot claim a clean list.
	v7 := BuildUIDView(in, 7)
	if v7.Status != 3 || v7.Files.UnknownOwnerFiles != 2 {
		t.Errorf("uid 7 status=%d unknown_owner_files=%d, want 3 and 2", v7.Status, v7.Files.UnknownOwnerFiles)
	}
	files := object(t, m, "files")
	wantNumber(t, files, "unknown_owner_files", "2")
}

func TestBuildUIDViewUnknownSizeWrappedNotZero(t *testing.T) {
	in := measuredEmptyInput()
	// A file owned by uid 0 whose size (and therefore page bound) is unknown.
	in.Files.Files = []shmfiles.File{{
		Dev: 9, Ino: 20, Named: false, Path: "/dev/shm/ghost (deleted)",
		UID: 0, UIDKnown: true,
		Instances: []shmfiles.Instance{{PID: 300, Kind: shmfiles.SourceFD, FD: 3}},
		Holders:   []int{300},
	}}
	in.Files.Problems = []string{"named file /dev/shm/ghost: size is unknown"}

	v := BuildUIDView(in, 0)
	if v.Status != 3 {
		t.Errorf("status = %d, want 3", v.Status)
	}
	if len(v.Files.Files) != 1 {
		t.Fatalf("files len = %d, want 1", len(v.Files.Files))
	}
	if _, ok := v.Files.Bytes.Value(); ok {
		t.Errorf("bytes is known, want null when an owned file has an unknown size")
	}
	if v.Files.Bytes.Reason() == "" {
		t.Error("unknown bytes carry no reason")
	}
	if _, ok := v.Files.PageUpperBound.Value(); ok || v.Files.PageUpperBound.Reason() == "" {
		t.Errorf("page upper bound = known %v reason %q, want null with reason", ok, v.Files.PageUpperBound.Reason())
	}
	if _, ok := v.Files.Files[0].SizeBytes.Value(); ok {
		t.Error("per-file size is known, want the null wrapper")
	}

	raw, m := encodeUIDLine(t, v)
	files := object(t, m, "files")
	wrapperNull(t, files, "bytes", "unknown size")
	wrapperNull(t, files, "page_upper_bound_bytes", "no page upper bound")
	f0 := array(t, files, "files")[0].(map[string]any)
	wrapperNull(t, f0, "size_bytes", "the file was seen only in maps")
	wrapperNull(t, f0, "page_upper_bound_bytes", "the file was seen only in maps")
	if strings.Contains(raw, `"files_count":{"value":0`) {
		t.Errorf("a uid with one unknown-size file was counted as zero files:\n%s", raw)
	}
	if n, ok := v.Files.FilesCount.Value(); !ok || n != 1 {
		t.Errorf("files_count = (%d, %v), want measured 1 even when the size is unknown", n, ok)
	}
	explained := false
	for _, p := range v.Incomplete {
		if strings.Contains(p, "uid view: the bytes of uid 0 are unknown") {
			explained = true
		}
	}
	if !explained {
		t.Errorf("incomplete does not explain the unknown bytes:\n%v", v.Incomplete)
	}
}

func TestBuildUIDViewUnknownPageSizeWrappedNotZero(t *testing.T) {
	in := measuredEmptyInput()
	in.Files.PagesKnown = false
	in.Files.PageSize = 0
	in.Files.Files = []shmfiles.File{uidFile(30, "known.bin", true, 0, 4096, 0)}
	in.Files.Files[0].PageKnown = false
	in.Files.Problems = []string{"page size is unknown (0 bytes): page upper bounds cannot be computed"}

	v := BuildUIDView(in, 0)
	if v.Status != 3 {
		t.Errorf("status = %d, want 3", v.Status)
	}
	if n, ok := v.Files.Bytes.Value(); !ok || n != 4096 {
		t.Errorf("bytes = (%d, %v), want 4096: the size is known even when the page size is not", n, ok)
	}
	if _, ok := v.Files.PageUpperBound.Value(); ok || v.Files.PageUpperBound.Reason() == "" {
		t.Errorf("page upper bound = known %v reason %q, want null with reason", ok, v.Files.PageUpperBound.Reason())
	}
	if _, ok := v.Files.Files[0].PageUpperBound.Value(); ok {
		t.Error("per-file page upper bound is known, want the null wrapper")
	}
	raw, m := encodeUIDLine(t, v)
	if strings.Contains(raw, `"page_upper_bound_bytes":{"value":0`) {
		t.Errorf("unknown page upper bound was written as a measured zero:\n%s", raw)
	}
	files := object(t, m, "files")
	wrapperNull(t, files, "page_upper_bound_bytes", "page size is not known")
	explained := false
	for _, p := range v.Incomplete {
		if strings.Contains(p, "uid view: the page upper bound of uid 0 is unknown: page size is not known") {
			explained = true
		}
	}
	if !explained {
		t.Errorf("incomplete does not explain the unknown page bound:\n%v", v.Incomplete)
	}
}

func TestBuildUIDViewIncompleteOrder(t *testing.T) {
	in := measuredEmptyInput()
	in.Ledger.Problems = []string{"shm shmmax: permission denied"}
	in.SemMsg.Problems = []string{"sem table: permission denied"}
	in.Posix.Problems = []string{"statfs /dev/shm: permission denied"}
	in.Files.Problems = []string{"file scan fd pid 300: permission denied"}
	v := BuildUIDView(in, 0)
	if v.Status != 3 {
		t.Fatalf("status = %d, want 3", v.Status)
	}
	wantPrefix := []string{
		"shm shmmax: permission denied",
		"sem table: permission denied",
		"statfs /dev/shm: permission denied",
		"file scan fd pid 300: permission denied",
	}
	if len(v.Incomplete) < len(wantPrefix) {
		t.Fatalf("incomplete = %v, want the four base problems first", v.Incomplete)
	}
	for i, want := range wantPrefix {
		if v.Incomplete[i] != want {
			t.Errorf("incomplete[%d] = %q, want %q", i, v.Incomplete[i], want)
		}
	}
	for _, p := range v.Incomplete[len(wantPrefix):] {
		if !strings.HasPrefix(p, "uid view: ") {
			t.Errorf("view-added problem %q does not start with the uid view prefix", p)
		}
	}
}

func TestUIDViewNeverCarriesAVerdict(t *testing.T) {
	in := uidInputWithSegments()
	plain := BuildUIDView(in, 0)

	// Even if the caller hands in a want and a probe, a uid view ignores
	// them: System V ceilings are namespace-wide and a per-uid fits/blocked
	// answer would be a fabricated budget.
	r := want.Result{Bytes: 4096}
	in.Want = &r
	in.Probe = &probe.Result{}
	withWant := BuildUIDView(in, 0)
	if !reflect.DeepEqual(plain, withWant) {
		t.Errorf("want/probe changed the uid view:\n%+v\n%+v", plain, withWant)
	}

	raw, _ := encodeUIDLine(t, plain)
	for _, bad := range []string{`"want"`, `"probe"`, `"verdict"`, `"fits"`, `"blocked"`, `"reasons"`, `"evidence"`} {
		if strings.Contains(raw, bad) {
			t.Errorf("uid view line contains %s:\n%s", bad, raw)
		}
	}
}
