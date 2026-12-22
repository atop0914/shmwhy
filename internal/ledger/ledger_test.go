package ledger

import (
	"errors"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/limits"
)

const testHeader = "       key      shmid perms                  size  cpid  lpid nattch   uid   gid  cuid  cgid      atime      dtime      ctime                   rss                  swap"

func row(f ...string) string { return strings.Join(f, "  ") }

// segRow builds one table row with the kernel's column order.
func segRow(key, shmid, perms, size, nattch, uid string) string {
	return row(key, shmid, perms, size, "10", "11", nattch, uid, uid, uid, uid, "100", "0", "100", "0", "0")
}

func tableOf(rows ...string) []byte {
	return []byte(testHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func knownLimits() limits.Shm {
	return limits.Shm{
		MaxBytes:    limits.Quantity{Known: true, Value: 1 << 40},
		TotalPages:  limits.Quantity{Known: true, Value: 1000},
		MaxSegments: limits.Quantity{Known: true, Value: 4096},
		PageSize:    4096,
	}
}

// standardTable has one segment of each shape the ledger distinguishes:
// a named attached segment, a removed one (key rewritten to 0, perms 1600), a
// private unattached one and a named unattached one.
func standardTable() []byte {
	return tableOf(
		segRow("305419896", "0", "600", "4096", "1", "0"), // 0x12345678 attached, uid 0
		segRow("0", "1", "1600", "4096", "1", "0"),        // removed, still attached
		segRow("0", "2", "600", "16384", "0", "1000"),     // private, unattached, uid 1000
		segRow("57005", "3", "600", "8192", "0", "1000"),  // 0x0000dead unattached, uid 1000
	)
}

func standardScan() Scan {
	return Scan{
		ProcsSeen: 2,
		Maps: map[int][]byte{
			100: []byte("74d1-74d2 rw-s 00000000 00:01 0 /SYSV12345678 (deleted)\n55aa-55bb r--p 00000000 08:01 1 /bin/sh\n"),
			200: []byte(strings.Join([]string{
				"74d1-74d2 rw-s 00000000 00:01 0 /SYSV12345678 (deleted)",
				"74d2-74d3 rw-s 00000000 00:01 0 /SYSV12345678 (deleted)",
				"74d3-74d4 rw-s 00000000 00:01 0 /SYSV00000000 (deleted)",
				"74d4-74d5 rw-s 00000000 00:01 0 /SYSV00abcdef (deleted)",
			}, "\n") + "\n"),
		},
	}
}

func TestBuildStandardReport(t *testing.T) {
	rep := Build(knownLimits(), standardTable(), nil, standardScan())
	if !rep.Complete() {
		t.Fatalf("report is not complete: %v", rep.Problems)
	}
	if !rep.TableKnown {
		t.Fatalf("table unknown: %s", rep.TableReason)
	}
	if len(rep.Rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rep.Rows))
	}

	// Row 0: named key, held by two processes (one of them twice).
	r0 := rep.Rows[0]
	if r0.Segment.ShmID != 0 || !r0.Attributed {
		t.Errorf("row 0: %+v", r0)
	}
	if got := r0.Holders; len(got) != 2 || got[0] != 100 || got[1] != 200 {
		t.Errorf("row 0 holders = %v, want [100 200]", got)
	}

	// Row 1: removed segment has key 0 now — not attributable, never matched
	// to the /SYSV12345678 entries, and not reported as a removed-key ref.
	r1 := rep.Rows[1]
	if r1.Segment.ShmID != 1 || r1.Attributed || r1.Holders != nil {
		t.Errorf("row 1: %+v", r1)
	}
	if r1.Note != "not attributable (removed, key 0)" {
		t.Errorf("row 1 note = %q", r1.Note)
	}

	// Row 2: private key — /SYSV00000000 cannot name one shmid.
	r2 := rep.Rows[2]
	if r2.Segment.ShmID != 2 || r2.Attributed || r2.Holders != nil {
		t.Errorf("row 2: %+v", r2)
	}
	if r2.Note != "not attributable (private, key 0)" {
		t.Errorf("row 2 note = %q", r2.Note)
	}

	// Row 3: named but unattached -> attributed, no holders seen.
	r3 := rep.Rows[3]
	if r3.Segment.ShmID != 3 || !r3.Attributed || len(r3.Holders) != 0 {
		t.Errorf("row 3: %+v", r3)
	}

	wantTotals := Totals{Segments: 4, Attached: 2, MarkedForDeletion: 1, Unattached: 2, Bytes: 32768, AttachedBytes: 8192}
	if rep.Totals != wantTotals {
		t.Errorf("totals = %+v, want %+v", rep.Totals, wantTotals)
	}

	if len(rep.ByUID) != 2 {
		t.Fatalf("by uid rows = %d, want 2", len(rep.ByUID))
	}
	// uid 1000 owns 24576 bytes, so it sorts before uid 0's 8192.
	if rep.ByUID[0] != (UIDRow{UID: 1000, Segments: 2, Attached: 0, Bytes: 24576, AttachedBytes: 0}) {
		t.Errorf("by uid[0] = %+v", rep.ByUID[0])
	}
	if rep.ByUID[1] != (UIDRow{UID: 0, Segments: 2, Attached: 2, Bytes: 8192, AttachedBytes: 8192}) {
		t.Errorf("by uid[1] = %+v", rep.ByUID[1])
	}

	m := rep.Maps
	if m.ProcsSeen != 2 || m.ProcsRead != 2 || m.ProcsVanished != 0 || m.ProcsUnreadable != 0 {
		t.Errorf("maps process accounting = %+v", m)
	}
	if m.PrivateMappings != 1 || len(m.PrivateHolders) != 1 || m.PrivateHolders[0] != 200 {
		t.Errorf("private mappings = %d holders=%v, want 1 in [200]", m.PrivateMappings, m.PrivateHolders)
	}
	if len(m.RemovedRefs) != 1 {
		t.Fatalf("removed refs = %+v, want exactly one", m.RemovedRefs)
	}
	ref := m.RemovedRefs[0]
	if ref.Key != 0xabcdef || ref.Mappings != 1 || len(ref.PIDs) != 1 || ref.PIDs[0] != 200 {
		t.Errorf("removed ref = %+v", ref)
	}
}

func TestBuildTableUnreadableIsUnknownNotZero(t *testing.T) {
	readErr := errors.New("open /proc/sysvipc/shm: permission denied")
	rep := Build(knownLimits(), nil, readErr, standardScan())
	if rep.TableKnown {
		t.Fatal("table must be unknown when the read failed")
	}
	if rep.TableReason != readErr.Error() {
		t.Errorf("table reason = %q", rep.TableReason)
	}
	if len(rep.Rows) != 0 || rep.Totals != (Totals{}) || len(rep.ByUID) != 0 {
		t.Errorf("unknown table must not carry rows/totals: rows=%v totals=%+v", rep.Rows, rep.Totals)
	}
	if len(rep.Maps.RemovedRefs) != 0 {
		t.Errorf("removed refs must not be computed without a table: %+v", rep.Maps.RemovedRefs)
	}
	if rep.Complete() {
		t.Fatal("unreadable table must be incomplete")
	}
	want := "shm table: open /proc/sysvipc/shm: permission denied"
	if len(rep.Problems) != 1 || rep.Problems[0] != want {
		t.Errorf("problems = %v, want [%s]", rep.Problems, want)
	}
	// The maps scan itself still happened and is still reported.
	if rep.Maps.ProcsRead != 2 || rep.Maps.PrivateMappings != 1 {
		t.Errorf("maps summary lost when table unreadable: %+v", rep.Maps)
	}
}

func TestBuildTableParseErrorIsUnknown(t *testing.T) {
	bad := tableOf(segRow("305419896", "0", "600", "4096", "1", "0"), "garbage row here")
	rep := Build(knownLimits(), bad, nil, Scan{})
	if rep.TableKnown {
		t.Fatal("table must be unknown when a row cannot be parsed")
	}
	if !strings.Contains(rep.TableReason, "line 3") {
		t.Errorf("table reason = %q, want the offending line number", rep.TableReason)
	}
	if rep.Complete() {
		t.Fatal("parse failure must be incomplete")
	}
	if len(rep.Problems) != 1 || !strings.HasPrefix(rep.Problems[0], "shm table: ") {
		t.Errorf("problems = %v", rep.Problems)
	}
}

func TestBuildUnknownLimitMakesIncompleteButKeepsLedger(t *testing.T) {
	lim := knownLimits()
	lim.TotalPages = limits.Quantity{Reason: "open /proc/sys/kernel/shmall: permission denied"}
	rep := Build(lim, standardTable(), nil, standardScan())
	if rep.Complete() {
		t.Fatal("an unreadable limit must make the report incomplete")
	}
	if len(rep.Problems) != 1 || rep.Problems[0] != "shm shmall: open /proc/sys/kernel/shmall: permission denied" {
		t.Errorf("problems = %v", rep.Problems)
	}
	if !rep.TableKnown || rep.Totals.Segments != 4 {
		t.Errorf("ledger should still be built: known=%v segments=%d", rep.TableKnown, rep.Totals.Segments)
	}
}

func TestBuildGapMakesIncomplete(t *testing.T) {
	scan := standardScan()
	scan.Gaps = []Gap{{PID: 77, Reason: "open /proc/77/maps: permission denied"}}
	rep := Build(knownLimits(), standardTable(), nil, scan)
	if rep.Complete() {
		t.Fatal("a maps gap must make the report incomplete")
	}
	if len(rep.Problems) != 1 || rep.Problems[0] != "pid 77: open /proc/77/maps: permission denied" {
		t.Errorf("problems = %v", rep.Problems)
	}
	if rep.Maps.ProcsUnreadable != 1 || rep.Maps.ProcsRead != 2 {
		t.Errorf("maps accounting = %+v", rep.Maps)
	}
}

func TestBuildProcessListFailureIsItsOwnGap(t *testing.T) {
	scan := Scan{Gaps: []Gap{{Reason: "open /nope: no such file or directory"}}}
	rep := Build(knownLimits(), standardTable(), nil, scan)
	if rep.Maps.ListReason != "open /nope: no such file or directory" {
		t.Errorf("list reason = %q", rep.Maps.ListReason)
	}
	if rep.Maps.ProcsUnreadable != 0 {
		t.Errorf("a list failure is not an unreadable process: %+v", rep.Maps)
	}
	if len(rep.Problems) != 1 || rep.Problems[0] != "process list: open /nope: no such file or directory" {
		t.Errorf("problems = %v", rep.Problems)
	}
}

func TestBuildMalformedMapNameMakesIncomplete(t *testing.T) {
	scan := standardScan()
	scan.Maps[300] = []byte("a-b rw-s 0 00:01 0 /SYSVnothex (deleted)\n")
	rep := Build(knownLimits(), standardTable(), nil, scan)
	if rep.Complete() {
		t.Fatal("a malformed /SYSV map name must make the report incomplete")
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "/SYSV map name(s) do not have the kernel's /SYSV%08x shape") {
		t.Errorf("problems = %v", rep.Problems)
	}
	if rep.Maps.Malformed != 1 {
		t.Errorf("malformed = %d, want 1", rep.Maps.Malformed)
	}
}

func TestBuildRemovedKeyNeverTiedToADestRow(t *testing.T) {
	// Only a removed row exists; a maps entry still names its old key.
	tbl := tableOf(segRow("0", "7", "1600", "4096", "2", "0"))
	scan := Scan{
		ProcsSeen: 2,
		Maps: map[int][]byte{
			100: []byte("a-b rw-s 0 00:01 0 /SYSV12345678 (deleted)\n"),
			200: []byte("a-b rw-s 0 00:01 0 /SYSV12345678 (deleted)\n"),
		},
	}
	rep := Build(knownLimits(), tbl, nil, scan)
	if !rep.TableKnown || len(rep.Rows) != 1 {
		t.Fatalf("rows = %v", rep.Rows)
	}
	row := rep.Rows[0]
	if row.Attributed || len(row.Holders) != 0 {
		t.Errorf("removed row must not be attributed: %+v", row)
	}
	if len(rep.Maps.RemovedRefs) != 1 {
		t.Fatalf("removed refs = %+v, want one", rep.Maps.RemovedRefs)
	}
	ref := rep.Maps.RemovedRefs[0]
	if ref.Key != 0x12345678 || ref.Mappings != 2 || len(ref.PIDs) != 2 {
		t.Errorf("removed ref = %+v", ref)
	}
	// The row still carries the kernel's attachment count for the reader.
	if row.Segment.NAttch != 2 || rep.Totals.Attached != 1 || rep.Totals.MarkedForDeletion != 1 {
		t.Errorf("row nattch=%d totals=%+v", row.Segment.NAttch, rep.Totals)
	}
	if !rep.Complete() {
		t.Errorf("complete report expected: %v", rep.Problems)
	}
}

func TestBuildZeroKeyIsNeverARemovedRef(t *testing.T) {
	scan := standardScan()
	rep := Build(knownLimits(), standardTable(), nil, scan)
	for _, ref := range rep.Maps.RemovedRefs {
		if ref.Key == 0 {
			t.Fatalf("key 0 reported as a removed ref: %+v", ref)
		}
	}
}

func TestBuildEmptyTableIsCompleteAndEmpty(t *testing.T) {
	rep := Build(knownLimits(), []byte(testHeader+"\n"), nil, Scan{})
	if !rep.TableKnown || !rep.Complete() {
		t.Fatalf("known=%v complete=%v problems=%v", rep.TableKnown, rep.Complete(), rep.Problems)
	}
	if rep.Totals != (Totals{}) || len(rep.Rows) != 0 || len(rep.ByUID) != 0 {
		t.Errorf("empty table must give empty totals: %+v", rep.Totals)
	}
}

func TestBuildImpossibleDestRowIsReported(t *testing.T) {
	tbl := tableOf(segRow("0", "9", "1600", "4096", "0", "0"))
	rep := Build(knownLimits(), tbl, nil, Scan{})
	if rep.Totals.Impossible != 1 {
		t.Errorf("impossible = %d, want 1", rep.Totals.Impossible)
	}
	if rep.Complete() {
		t.Fatal("a dest row with 0 attachments must be reported as incomplete")
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "marked for deletion with 0 attachments") {
		t.Errorf("problems = %v", rep.Problems)
	}
}

func TestBuildRowsSortedByShmID(t *testing.T) {
	tbl := tableOf(
		segRow("57005", "9", "600", "4096", "0", "0"),
		segRow("305419896", "2", "600", "8192", "0", "0"),
		segRow("0", "5", "600", "16384", "0", "0"),
	)
	rep := Build(knownLimits(), tbl, nil, Scan{})
	var ids []int
	for _, r := range rep.Rows {
		ids = append(ids, r.Segment.ShmID)
	}
	want := []int{2, 5, 9}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v", ids)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("row order = %v, want %v", ids, want)
		}
	}
}

func TestBuildByUIDOrderIsDeterministic(t *testing.T) {
	tbl := tableOf(
		segRow("0", "0", "600", "4096", "0", "5"),
		segRow("0", "1", "600", "8192", "0", "4"),
		segRow("0", "2", "600", "8192", "0", "3"),
		segRow("0", "3", "600", "8192", "0", "3"),
	)
	rep := Build(knownLimits(), tbl, nil, Scan{})
	type row struct {
		uid      uint32
		segments int
		bytes    uint64
	}
	var got []row
	for _, u := range rep.ByUID {
		got = append(got, row{u.UID, u.Segments, u.Bytes})
	}
	want := []row{{3, 2, 16384}, {4, 1, 8192}, {5, 1, 4096}}
	if len(got) != len(want) {
		t.Fatalf("by uid = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("by uid = %v, want %v", got, want)
		}
	}
}

func TestBuildHoldersSortedAscending(t *testing.T) {
	tbl := tableOf(segRow("305419896", "0", "600", "4096", "3", "0"))
	scan := Scan{
		ProcsSeen: 3,
		Maps: map[int][]byte{
			900: []byte("a-b rw-s 0 00:01 0 /SYSV12345678 (deleted)\n"),
			30:  []byte("a-b rw-s 0 00:01 0 /SYSV12345678 (deleted)\n"),
			500: []byte("a-b rw-s 0 00:01 0 /SYSV12345678 (deleted)\n"),
		},
	}
	rep := Build(knownLimits(), tbl, nil, scan)
	got := rep.Rows[0].Holders
	want := []int{30, 500, 900}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("holders = %v, want %v", got, want)
	}
}
