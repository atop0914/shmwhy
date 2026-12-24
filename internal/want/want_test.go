package want

import (
	"math"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/posixshm"
)

// baseLimits has room for small requests on all three ceilings: 1 GiB shmmax,
// 1024 pages (4 MiB) shmall, 8 segments shmmni.
func baseLimits() limits.Shm {
	return limits.Shm{
		MaxBytes:    limits.Quantity{Known: true, Value: 1 << 30},
		TotalPages:  limits.Quantity{Known: true, Value: 1024},
		MaxSegments: limits.Quantity{Known: true, Value: 8},
		PageSize:    4096,
	}
}

func baseLedger() ledger.Report {
	return ledger.Report{
		Limits:     baseLimits(),
		TableKnown: true,
		Totals:     ledger.Totals{Segments: 2, Bytes: 8192},
	}
}

func basePosix() posixshm.Report {
	return posixshm.Report{
		DevShm: "/dev/shm",
		Stat: posixshm.FSStat{
			Known: true, Bsize: 4096,
			Total: 64 << 20, Used: 1 << 20, Avail: 1 << 20,
		},
		Compare: posixshm.SizeCompare{State: posixshm.SizeNotDeclared},
	}
}

func codesOf(v Verdict) []string {
	out := make([]string, len(v.Reasons))
	for i, r := range v.Reasons {
		out[i] = r.Code
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDescribeJoinsReasons(t *testing.T) {
	cases := []struct {
		name string
		v    Verdict
		want string
	}{
		{"fits", Verdict{State: Fits, Summary: "all room"}, "fits: all room"},
		{
			"blocked",
			Verdict{State: Blocked, Reasons: []Reason{{Text: "first fact"}, {Text: "second fact"}}},
			"blocked: first fact; second fact",
		},
		{
			"unknown",
			Verdict{State: Unknown, Reasons: []Reason{{Text: "one gap"}}},
			"unknown: one gap",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.v.Describe(); got != tc.want {
				t.Errorf("Describe() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestJudgeSysVFits(t *testing.T) {
	const room = 1024*4096 - 8192
	rep := baseLedger()
	got := Judge(1, rep, basePosix()).SysV
	if got.State != Fits || len(got.Reasons) != 0 {
		t.Fatalf("verdict = %+v, want fits with no reasons", got)
	}
	want := "fits: shmmax 1073741824 bytes, shmall room 4186112 bytes, segments 2 of 8 used"
	if got.Describe() != want {
		t.Errorf("Describe() = %q, want %q", got.Describe(), want)
	}
	if !strings.Contains(got.Summary, "shmall room 4186112 bytes") {
		t.Errorf("summary %q does not state the exact shmall room %d", got.Summary, room)
	}
}

func TestJudgeSysVShmallRoomBoundary(t *testing.T) {
	const room = 1024*4096 - 8192
	t.Run("exactly the room fits", func(t *testing.T) {
		got := Judge(room, baseLedger(), basePosix()).SysV
		if got.State != Fits {
			t.Fatalf("state = %q, want fits; %s", got.State, got.Describe())
		}
	})
	t.Run("one byte over blocks with shortfall 1", func(t *testing.T) {
		got := Judge(room+1, baseLedger(), basePosix()).SysV
		if got.State != Blocked {
			t.Fatalf("state = %q, want blocked; %s", got.State, got.Describe())
		}
		if len(got.Reasons) != 1 || got.Reasons[0].Code != CodeShmAll || got.Reasons[0].Shortfall != 1 {
			t.Fatalf("reasons = %+v, want one shmall reason with shortfall 1", got.Reasons)
		}
		want := "room left under shmall is 4186112 bytes (total 4194304 bytes minus 8192 bytes in the table), less than the requested 4186113 bytes (short by 1 byte)"
		if got.Reasons[0].Text != want {
			t.Errorf("text = %q, want %q", got.Reasons[0].Text, want)
		}
		if strings.Contains(got.Describe(), "unknown") || strings.Contains(got.Describe(), "fits") {
			t.Errorf("blocked verdict reads ambiguously: %q", got.Describe())
		}
	})
}

func TestJudgeSysVShmmaxBoundary(t *testing.T) {
	rep := baseLedger()
	rep.Limits.TotalPages = limits.Quantity{Known: true, Value: 1 << 20} // 4 GiB of shmall room
	if got := Judge(1<<30, rep, basePosix()).SysV; got.State != Fits {
		t.Fatalf("shmmax exactly equal to the request: state = %q, want fits; %s", got.State, got.Describe())
	}
	got := Judge(1<<30+1, rep, basePosix()).SysV
	if got.State != Blocked {
		t.Fatalf("one byte over shmmax: state = %q, want blocked; %s", got.State, got.Describe())
	}
	if len(got.Reasons) != 1 || got.Reasons[0].Code != CodeShmMax || got.Reasons[0].Shortfall != 1 {
		t.Fatalf("reasons = %+v, want one shmmax reason with shortfall 1", got.Reasons)
	}
	want := "shmmax is 1073741824 bytes, less than the requested 1073741825 bytes (short by 1 byte)"
	if got.Reasons[0].Text != want {
		t.Errorf("text = %q, want %q", got.Reasons[0].Text, want)
	}
}

func TestJudgeSysVBlockedReasons(t *testing.T) {
	cases := []struct {
		name       string
		n          uint64
		mutate     func(*ledger.Report)
		wantCodes  []string
		wantShort  []uint64
		wantSubstr []string
	}{
		{
			name: "shmmax too small",
			n:    1500,
			mutate: func(r *ledger.Report) {
				r.Limits.MaxBytes = limits.Quantity{Known: true, Value: 1000}
			},
			wantCodes:  []string{CodeShmMax},
			wantShort:  []uint64{500},
			wantSubstr: []string{"shmmax is 1000 bytes, less than the requested 1500 bytes (short by 500 bytes)"},
		},
		{
			name: "shmall room too small",
			n:    5000,
			mutate: func(r *ledger.Report) {
				r.Limits.TotalPages = limits.Quantity{Known: true, Value: 2} // 8192 bytes
				r.Totals.Bytes = 4096                                        // room 4096
			},
			wantCodes:  []string{CodeShmAll},
			wantShort:  []uint64{904},
			wantSubstr: []string{"room left under shmall is 4096 bytes (total 8192 bytes minus 4096 bytes in the table), less than the requested 5000 bytes (short by 904 bytes)"},
		},
		{
			name: "shmall already at or above its total",
			n:    1,
			mutate: func(r *ledger.Report) {
				r.Limits.TotalPages = limits.Quantity{Known: true, Value: 1} // 4096 bytes
				r.Totals.Bytes = 10000
			},
			wantCodes:  []string{CodeShmAll},
			wantShort:  []uint64{1},
			wantSubstr: []string{"room left under shmall is 0 bytes (the table holds 10000 bytes, at or above the shmall total 4096 bytes), less than the requested 1 byte (short by 1 byte)"},
		},
		{
			name: "shmmni exactly full",
			n:    1,
			mutate: func(r *ledger.Report) {
				r.Totals.Segments = 8
			},
			wantCodes:  []string{CodeShmMni},
			wantShort:  []uint64{1},
			wantSubstr: []string{"the table already holds 8 segments and shmmni is 8, so a new segment has no free slot (short by 1 segment)"},
		},
		{
			name: "shmmni over its limit",
			n:    1,
			mutate: func(r *ledger.Report) {
				r.Totals.Segments = 10
			},
			wantCodes:  []string{CodeShmMni},
			wantShort:  []uint64{3},
			wantSubstr: []string{"the table already holds 10 segments and shmmni is 8", "short by 3 segments"},
		},
		{
			name: "shmmax and shmmni both block",
			n:    2000,
			mutate: func(r *ledger.Report) {
				r.Limits.MaxBytes = limits.Quantity{Known: true, Value: 1000}
				r.Totals.Segments = 8
			},
			wantCodes:  []string{CodeShmMax, CodeShmMni},
			wantShort:  []uint64{1000, 1},
			wantSubstr: []string{"shmmax is 1000 bytes", "the table already holds 8 segments"},
		},
		{
			name: "shmmax and shmall both block",
			n:    10000,
			mutate: func(r *ledger.Report) {
				r.Limits.MaxBytes = limits.Quantity{Known: true, Value: 1000}
				r.Limits.TotalPages = limits.Quantity{Known: true, Value: 1} // 4096 bytes
				r.Totals.Bytes = 0
			},
			wantCodes:  []string{CodeShmMax, CodeShmAll},
			wantShort:  []uint64{9000, 5904},
			wantSubstr: []string{"shmmax is 1000 bytes", "room left under shmall is 4096 bytes"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := baseLedger()
			tc.mutate(&rep)
			got := Judge(tc.n, rep, basePosix()).SysV
			if got.State != Blocked {
				t.Fatalf("state = %q, want blocked; %s", got.State, got.Describe())
			}
			if !equalStrings(codesOf(got), tc.wantCodes) {
				t.Errorf("codes = %v, want %v", codesOf(got), tc.wantCodes)
			}
			if len(got.Reasons) != len(tc.wantShort) {
				t.Fatalf("reasons = %+v, want shortfalls %v", got.Reasons, tc.wantShort)
			}
			for i, short := range tc.wantShort {
				if got.Reasons[i].Shortfall != short {
					t.Errorf("reason %d shortfall = %d, want %d", i, got.Reasons[i].Shortfall, short)
				}
			}
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(got.Describe(), sub) {
					t.Errorf("Describe() = %q, missing %q", got.Describe(), sub)
				}
			}
			if strings.HasPrefix(got.Describe(), "unknown") {
				t.Errorf("blocked verdict must not describe itself as unknown: %q", got.Describe())
			}
		})
	}
}

func TestJudgeSysVBlockedWinsOverUnknown(t *testing.T) {
	t.Run("known shmmax blocks while everything else is unknown", func(t *testing.T) {
		rep := baseLedger()
		rep.Limits.MaxBytes = limits.Quantity{Known: true, Value: 1000}
		rep.Limits.TotalPages = limits.Quantity{Reason: "open shmall: permission denied"}
		rep.Limits.MaxSegments = limits.Quantity{Reason: "open shmmni: permission denied"}
		rep.TableKnown = false
		rep.TableReason = "parse shm table: ragged row"
		got := Judge(2000, rep, basePosix()).SysV
		if got.State != Blocked {
			t.Fatalf("state = %q, want blocked; %s", got.State, got.Describe())
		}
		if !equalStrings(codesOf(got), []string{CodeShmMax}) {
			t.Errorf("codes = %v, want only shmmax (unknowns are not reasons for a blocked verdict)", codesOf(got))
		}
		if got.Reasons[0].Shortfall != 1000 {
			t.Errorf("shortfall = %d, want 1000", got.Reasons[0].Shortfall)
		}
	})
	t.Run("full shmmni blocks despite saturated shmall and unknown shmmax", func(t *testing.T) {
		rep := baseLedger()
		rep.Limits.MaxBytes = limits.Quantity{Reason: "open shmmax: permission denied"}
		rep.Limits.TotalPages = limits.Quantity{Known: true, Value: math.MaxUint64}
		rep.Totals.Segments = 8
		got := Judge(1, rep, basePosix()).SysV
		if got.State != Blocked {
			t.Fatalf("state = %q, want blocked; %s", got.State, got.Describe())
		}
		if !equalStrings(codesOf(got), []string{CodeShmMni}) {
			t.Errorf("codes = %v, want only shmmni", codesOf(got))
		}
	})
}

func TestJudgeSysVUnknownReasons(t *testing.T) {
	cases := []struct {
		name       string
		mutate     func(*ledger.Report)
		wantCodes  []string
		wantSubstr []string
	}{
		{
			name: "shmmax unreadable",
			mutate: func(r *ledger.Report) {
				r.Limits.MaxBytes = limits.Quantity{Reason: "open shmmax: permission denied"}
			},
			wantCodes:  []string{CodeShmMax},
			wantSubstr: []string{"shmmax is unknown: open shmmax: permission denied"},
		},
		{
			name: "shmall unreadable",
			mutate: func(r *ledger.Report) {
				r.Limits.TotalPages = limits.Quantity{Reason: "open shmall: no such file or directory"}
			},
			wantCodes:  []string{CodeShmAll},
			wantSubstr: []string{"shmall is unknown: open shmall: no such file or directory"},
		},
		{
			name: "page size not known",
			mutate: func(r *ledger.Report) {
				r.Limits.PageSize = 0
			},
			wantCodes:  []string{CodePageSize},
			wantSubstr: []string{"page size is not known (0 bytes), so shmall pages cannot be converted to bytes"},
		},
		{
			name: "shmall product saturates",
			mutate: func(r *ledger.Report) {
				r.Limits.TotalPages = limits.Quantity{Known: true, Value: math.MaxUint64}
			},
			wantCodes:  []string{CodeShmAllSaturated},
			wantSubstr: []string{"shmall 18446744073709551615 pages of 4096 bytes saturate at 2^64-1 bytes, so the room left under it cannot be computed"},
		},
		{
			name: "shmmni unreadable",
			mutate: func(r *ledger.Report) {
				r.Limits.MaxSegments = limits.Quantity{Reason: "open shmmni: permission denied"}
			},
			wantCodes:  []string{CodeShmMni},
			wantSubstr: []string{"shmmni is unknown: open shmmni: permission denied"},
		},
		{
			name: "shm table unreadable",
			mutate: func(r *ledger.Report) {
				r.TableKnown = false
				r.TableReason = "parse shm table: ragged row"
			},
			wantCodes:  []string{CodeShmTable},
			wantSubstr: []string{"the shm table is unknown: parse shm table: ragged row"},
		},
		{
			name: "everything unreadable keeps a fixed order",
			mutate: func(r *ledger.Report) {
				r.Limits.MaxBytes = limits.Quantity{Reason: "open shmmax"}
				r.Limits.TotalPages = limits.Quantity{Reason: "open shmall"}
				r.Limits.MaxSegments = limits.Quantity{Reason: "open shmmni"}
				r.TableKnown = false
				r.TableReason = "open shm table"
			},
			wantCodes:  []string{CodeShmMax, CodeShmAll, CodeShmMni, CodeShmTable},
			wantSubstr: []string{"shmmax is unknown: open shmmax", "shmall is unknown: open shmall", "shmmni is unknown: open shmmni", "the shm table is unknown: open shm table"},
		},
		{
			name: "saturated shmall plus unknown shmmax",
			mutate: func(r *ledger.Report) {
				r.Limits.MaxBytes = limits.Quantity{Reason: "open shmmax"}
				r.Limits.TotalPages = limits.Quantity{Known: true, Value: math.MaxUint64}
			},
			wantCodes:  []string{CodeShmMax, CodeShmAllSaturated},
			wantSubstr: []string{"shmmax is unknown: open shmmax", "saturate at 2^64-1 bytes"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := baseLedger()
			tc.mutate(&rep)
			got := Judge(4096, rep, basePosix()).SysV
			if got.State != Unknown {
				t.Fatalf("state = %q, want unknown; %s", got.State, got.Describe())
			}
			if !equalStrings(codesOf(got), tc.wantCodes) {
				t.Errorf("codes = %v, want %v", codesOf(got), tc.wantCodes)
			}
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(got.Describe(), sub) {
					t.Errorf("Describe() = %q, missing %q", got.Describe(), sub)
				}
			}
			if !strings.HasPrefix(got.Describe(), "unknown: ") {
				t.Errorf("Describe() = %q, want an unknown prefix", got.Describe())
			}
			if strings.Contains(got.Describe(), "fits") {
				t.Errorf("unknown verdict must never mention fits: %q", got.Describe())
			}
		})
	}
}

func TestJudgeSysVSaturatedShmallIsNeverFits(t *testing.T) {
	rep := baseLedger()
	rep.Limits.TotalPages = limits.Quantity{Known: true, Value: math.MaxUint64}
	got := Judge(1, rep, basePosix()).SysV
	if got.State == Fits {
		t.Fatalf("a saturated shmall total must not yield fits: %s", got.Describe())
	}
	if got.State != Unknown {
		t.Fatalf("state = %q, want unknown; %s", got.State, got.Describe())
	}
	if len(got.Reasons) != 1 || got.Reasons[0].Code != CodeShmAllSaturated {
		t.Fatalf("reasons = %+v, want one saturated-shmall reason", got.Reasons)
	}
}

func TestJudgePosixVerdicts(t *testing.T) {
	cases := []struct {
		name      string
		n         uint64
		stat      posixshm.FSStat
		wantState string
		wantCode  string
		wantShort uint64
		wantLine  string
	}{
		{
			name:      "exactly avail fits",
			n:         1 << 20,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			wantState: Fits,
			wantLine:  "fits: statfs avail 1048576 bytes >= the requested 1048576 bytes",
		},
		{
			name:      "one byte over avail blocks",
			n:         1<<20 + 1,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			wantState: Blocked,
			wantCode:  CodeAvail,
			wantShort: 1,
			wantLine:  "blocked: statfs avail is 1048576 bytes, less than the requested 1048577 bytes (short by 1 byte)",
		},
		{
			name:      "statfs unknown",
			n:         1024,
			stat:      posixshm.FSStat{Reason: "statfs /dev/shm: permission denied"},
			wantState: Unknown,
			wantCode:  CodeStatfs,
			wantLine:  "unknown: statfs is unknown: statfs /dev/shm: permission denied",
		},
		{
			name:      "saturated avail fits any 64-bit request",
			n:         math.MaxUint64,
			stat:      posixshm.FSStat{Known: true, Avail: math.MaxUint64, AvailSat: true},
			wantState: Fits,
			wantLine:  "fits: statfs avail is saturated at 2^64-1 bytes, a lower bound above the requested 18446744073709551615 bytes",
		},
		{
			name:      "one byte available blocks a two byte request",
			n:         2,
			stat:      posixshm.FSStat{Known: true, Avail: 1},
			wantState: Blocked,
			wantCode:  CodeAvail,
			wantShort: 1,
			wantLine:  "blocked: statfs avail is 1 byte, less than the requested 2 bytes (short by 1 byte)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos := basePosix()
			pos.Stat = tc.stat
			got := Judge(tc.n, baseLedger(), pos).Posix
			if got.State != tc.wantState {
				t.Fatalf("state = %q, want %q; %s", got.State, tc.wantState, got.Describe())
			}
			if got.Describe() != tc.wantLine {
				t.Errorf("Describe() = %q, want %q", got.Describe(), tc.wantLine)
			}
			if tc.wantCode == "" {
				if len(got.Reasons) != 0 {
					t.Errorf("reasons = %+v, want none", got.Reasons)
				}
				return
			}
			if len(got.Reasons) != 1 || got.Reasons[0].Code != tc.wantCode {
				t.Fatalf("reasons = %+v, want one %s reason", got.Reasons, tc.wantCode)
			}
			if got.Reasons[0].Shortfall != tc.wantShort {
				t.Errorf("shortfall = %d, want %d", got.Reasons[0].Shortfall, tc.wantShort)
			}
		})
	}
}

func TestJudgePosixSizeModifierNeverChangesVerdict(t *testing.T) {
	const tail = "size= is a declared value, not a hard ceiling, and does not change this verdict"
	cases := []struct {
		name      string
		n         uint64
		stat      posixshm.FSStat
		compare   posixshm.SizeCompare
		wantState string
		wantCode  string
		wantNote  string
	}{
		{
			name:      "declared below the request but avail fits",
			n:         2048,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeDiffers, DeclaredText: "1024", DeclaredBytes: 1024},
			wantState: Fits,
			wantNote:  "the mount declares size=1024 = 1024 bytes, which is below the requested 2048 bytes; " + tail,
		},
		{
			name:      "declared equals total and avail fits",
			n:         1000,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeEqual, DeclaredText: "65536k", DeclaredBytes: 64 << 20},
			wantState: Fits,
			wantNote:  "the mount declares size=65536k = 67108864 bytes; " + tail,
		},
		{
			name:      "declared above the request",
			n:         1000,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeDiffers, DeclaredText: "1073741824", DeclaredBytes: 1 << 30},
			wantState: Fits,
			wantNote:  "the mount declares size=1073741824 = 1073741824 bytes; " + tail,
		},
		{
			name:      "declared below the request and avail blocks",
			n:         2 << 20,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeDiffers, DeclaredText: "1024", DeclaredBytes: 1024},
			wantState: Blocked,
			wantCode:  CodeAvail,
			wantNote:  "the mount declares size=1024 = 1024 bytes, which is below the requested 2097152 bytes; " + tail,
		},
		{
			name:      "declared value is not a byte count",
			n:         1000,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeUnconvertible, DeclaredText: "50%"},
			wantState: Fits,
			wantNote:  "the mount declares size=50%, which is not a byte count; " + tail,
		},
		{
			name:      "no size declaration",
			n:         1000,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeNotDeclared},
			wantState: Fits,
			wantNote:  "",
		},
		{
			name:      "non tmpfs mount",
			n:         1000,
			stat:      posixshm.FSStat{Known: true, Avail: 1 << 20},
			compare:   posixshm.SizeCompare{State: posixshm.SizeNotTmpfs, Fstype: "ext4"},
			wantState: Fits,
			wantNote:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos := basePosix()
			pos.Stat = tc.stat
			pos.Compare = tc.compare
			got := Judge(tc.n, baseLedger(), pos).Posix
			if got.State != tc.wantState {
				t.Fatalf("state = %q, want %q; %s", got.State, tc.wantState, got.Describe())
			}
			if got.Note != tc.wantNote {
				t.Errorf("Note = %q, want %q", got.Note, tc.wantNote)
			}
			if tc.wantCode == "" {
				if len(got.Reasons) != 0 {
					t.Errorf("reasons = %+v, want none (a size= note never adds a reason)", got.Reasons)
				}
				return
			}
			if len(got.Reasons) != 1 || got.Reasons[0].Code != tc.wantCode {
				t.Fatalf("reasons = %+v, want one %s reason", got.Reasons, tc.wantCode)
			}
		})
	}
}

func TestTwoLedgersAreIndependent(t *testing.T) {
	const n = 1024
	base := Judge(n, baseLedger(), basePosix())
	if base.SysV.State != Fits || base.Posix.State != Fits {
		t.Fatalf("base verdicts = %s | %s, want both fits", base.SysV.Describe(), base.Posix.Describe())
	}

	// Block the SysV side only: the POSIX verdict must not move.
	sysvBlocked := baseLedger()
	sysvBlocked.Limits.MaxBytes = limits.Quantity{Known: true, Value: 100}
	got := Judge(n, sysvBlocked, basePosix())
	if got.SysV.State != Blocked {
		t.Fatalf("sysv state = %q, want blocked", got.SysV.State)
	}
	if got.Posix.State != base.Posix.State || got.Posix.Describe() != base.Posix.Describe() || got.Posix.Note != base.Posix.Note {
		t.Errorf("POSIX verdict moved when only the SysV fixture changed: %+v -> %+v", base.Posix, got.Posix)
	}

	// Make the SysV table unknown: the POSIX verdict still must not move, and
	// the SysV line must not borrow POSIX words.
	sysvUnknown := baseLedger()
	sysvUnknown.TableKnown = false
	sysvUnknown.TableReason = "parse shm table: ragged row"
	got = Judge(n, sysvUnknown, basePosix())
	if got.SysV.State != Unknown {
		t.Fatalf("sysv state = %q, want unknown", got.SysV.State)
	}
	if got.Posix.State != base.Posix.State || got.Posix.Describe() != base.Posix.Describe() {
		t.Errorf("POSIX verdict moved when only the SysV table changed: %+v -> %+v", base.Posix, got.Posix)
	}
	if strings.Contains(got.SysV.Describe(), "statfs") || strings.Contains(got.SysV.Describe(), "avail") {
		t.Errorf("SysV verdict names POSIX inputs: %q", got.SysV.Describe())
	}

	// Block the POSIX side only: the SysV verdict must not move.
	posixBlocked := basePosix()
	posixBlocked.Stat.Avail = 100
	got = Judge(n, baseLedger(), posixBlocked)
	if got.Posix.State != Blocked {
		t.Fatalf("posix state = %q, want blocked", got.Posix.State)
	}
	if got.SysV.State != base.SysV.State || got.SysV.Describe() != base.SysV.Describe() {
		t.Errorf("SysV verdict moved when only the POSIX fixture changed: %+v -> %+v", base.SysV, got.SysV)
	}
	if strings.Contains(got.Posix.Describe(), "shmmax") || strings.Contains(got.Posix.Describe(), "shmall") || strings.Contains(got.Posix.Describe(), "shmmni") {
		t.Errorf("POSIX verdict names SysV inputs: %q", got.Posix.Describe())
	}

	// Make statfs unknown: the SysV verdict must not move.
	posixUnknown := basePosix()
	posixUnknown.Stat = posixshm.FSStat{Reason: "statfs /dev/shm: permission denied"}
	got = Judge(n, baseLedger(), posixUnknown)
	if got.Posix.State != Unknown {
		t.Fatalf("posix state = %q, want unknown", got.Posix.State)
	}
	if got.SysV.State != Fits || got.SysV.Describe() != base.SysV.Describe() {
		t.Errorf("SysV verdict moved when only statfs became unknown: %+v -> %+v", base.SysV, got.SysV)
	}
}

func TestExitCodeMerge(t *testing.T) {
	cases := []struct {
		name  string
		sysv  string
		posix string
		want  int
	}{
		{"both fit", Fits, Fits, 0},
		{"sysv blocked", Blocked, Fits, 1},
		{"posix blocked", Fits, Blocked, 1},
		{"both blocked", Blocked, Blocked, 1},
		{"sysv unknown", Unknown, Fits, 3},
		{"posix unknown", Fits, Unknown, 3},
		{"unknown beats blocked (sysv unknown)", Unknown, Blocked, 3},
		{"unknown beats blocked (posix unknown)", Blocked, Unknown, 3},
		{"both unknown", Unknown, Unknown, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Result{Bytes: 1, SysV: Verdict{State: tc.sysv}, Posix: Verdict{State: tc.posix}}
			if got := r.ExitCode(); got != tc.want {
				t.Errorf("ExitCode() = %d, want %d", got, tc.want)
			}
		})
	}
}
