package limits

import (
	"math"
	"math/big"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestTotalBytesUnknownIsNeverAKnownZero(t *testing.T) {
	unknownPages := []Quantity{
		{},
		{Known: false, Value: 12345},
		{Known: false, Value: math.MaxUint64, Reason: "read failed"},
	}
	for _, pages := range unknownPages {
		for _, ps := range []int{0, -1, -4096, 4096} {
			b, sat, known := Shm{TotalPages: pages, PageSize: ps}.TotalBytes()
			if b != 0 || sat || known {
				t.Errorf("pages=%+v ps=%d: got (%d, %v, %v), want (0, false, false)", pages, ps, b, sat, known)
			}
		}
	}
	for _, ps := range []int{0, -1, -4096} {
		for _, pages := range []Quantity{{Known: true, Value: 0}, {Known: true, Value: 1 << 40}} {
			b, sat, known := Shm{TotalPages: pages, PageSize: ps}.TotalBytes()
			if b != 0 || sat || known {
				t.Errorf("pages=%+v ps=%d: got (%d, %v, %v), want (0, false, false)", pages, ps, b, sat, known)
			}
		}
	}
}

func TestTotalBytesSaturationBoundaries(t *testing.T) {
	for _, ps := range []int{1, 4096, 65536, 1 << 20, math.MaxUint32} {
		maxPages := math.MaxUint64 / uint64(ps)
		pages := []uint64{0, 1, maxPages - 1, maxPages}
		if maxPages < math.MaxUint64 {
			pages = append(pages, maxPages+1)
		}
		pages = append(pages, math.MaxUint64)
		for _, p := range pages {
			gotB, gotSat, gotKnown := Shm{TotalPages: Quantity{Known: true, Value: p}, PageSize: ps}.TotalBytes()
			wantSat := p > maxPages
			wantB := p * uint64(ps)
			if wantSat {
				wantB = math.MaxUint64
			}
			if gotB != wantB || gotSat != wantSat || !gotKnown {
				t.Errorf("ps=%d pages=%d: got (%d, sat=%v, known=%v), want (%d, sat=%v, true)",
					ps, p, gotB, gotSat, gotKnown, wantB, wantSat)
			}
		}
	}
}

// TestTotalBytesMatchesBigIntOracle compares the saturating multiply against
// exact arithmetic on boundary and random inputs: saturated exactly when the
// true product exceeds MaxUint64, and never a wrapped small number.
func TestTotalBytesMatchesBigIntOracle(t *testing.T) {
	maxBig := new(big.Int).SetUint64(math.MaxUint64)
	pageSizes := []int{1, 3, 7, 4096, 65536, 1 << 20, math.MaxUint32}
	rng := rand.New(rand.NewSource(101))
	for _, ps := range pageSizes {
		maxPages := math.MaxUint64 / uint64(ps)
		pages := []uint64{0, 1, 2, maxPages - 1, maxPages, math.MaxUint64}
		if maxPages < math.MaxUint64 {
			pages = append(pages, maxPages+1)
		}
		for i := 0; i < 100; i++ {
			pages = append(pages, rng.Uint64())
		}
		for _, p := range pages {
			b, sat, known := Shm{TotalPages: Quantity{Known: true, Value: p}, PageSize: ps}.TotalBytes()
			if !known {
				t.Fatalf("ps=%d pages=%d: known=false", ps, p)
			}
			prod := new(big.Int).Mul(new(big.Int).SetUint64(p), new(big.Int).SetUint64(uint64(ps)))
			if prod.Cmp(maxBig) > 0 {
				if b != math.MaxUint64 || !sat {
					t.Fatalf("ps=%d pages=%d: product %s overflows, got (%d, sat=%v)", ps, p, prod, b, sat)
				}
				continue
			}
			if sat || b != prod.Uint64() {
				t.Fatalf("ps=%d pages=%d: got (%d, sat=%v), want (%d, false)", ps, p, b, sat, prod.Uint64())
			}
		}
	}
}

// TestTotalBytesIsMonotonicAndNeverWraps walks pages upward for each page
// size: bytes never decrease, saturation is sticky, a saturated result is
// MaxUint64 (never a small wrapped number), and an unsaturated result
// satisfies pages == bytes/ps.
func TestTotalBytesIsMonotonicAndNeverWraps(t *testing.T) {
	for _, ps := range []int{1, 4096, 65536, 1 << 20, math.MaxUint32} {
		maxPages := math.MaxUint64 / uint64(ps)
		pages := []uint64{0, 1, 2, maxPages / 2, maxPages - 1, maxPages, math.MaxUint64}
		if maxPages < math.MaxUint64 {
			pages = append(pages, maxPages+1)
		}
		sort.Slice(pages, func(i, j int) bool { return pages[i] < pages[j] })
		var prev uint64
		sawSat := false
		for _, p := range pages {
			b, sat, known := Shm{TotalPages: Quantity{Known: true, Value: p}, PageSize: ps}.TotalBytes()
			if !known {
				t.Fatalf("ps=%d pages=%d: known=false", ps, p)
			}
			if b < prev {
				t.Fatalf("ps=%d pages=%d: bytes %d fell below previous %d", ps, p, b, prev)
			}
			if sawSat && !sat {
				t.Fatalf("ps=%d pages=%d: saturation did not stick", ps, p)
			}
			if sat {
				sawSat = true
				if b != math.MaxUint64 {
					t.Fatalf("ps=%d pages=%d: saturated result %d is not MaxUint64", ps, p, b)
				}
				if b < prev {
					t.Fatalf("ps=%d pages=%d: saturated %d below unsaturated %d", ps, p, b, prev)
				}
			} else {
				if b != p*uint64(ps) {
					t.Fatalf("ps=%d pages=%d: bytes %d, want %d", ps, p, b, p*uint64(ps))
				}
				if p != b/uint64(ps) {
					t.Fatalf("ps=%d pages=%d: bytes %d does not divide back", ps, p, b)
				}
			}
			prev = b
		}
	}
}

func TestParseUintMatchesStrconvOnDigits(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	ws := []string{"", " ", "\n", "\t", " \n\t ", "\r\n"}
	for i := 0; i < 300; i++ {
		n := 1 + rng.Intn(25)
		var sb strings.Builder
		for j := 0; j < n; j++ {
			sb.WriteByte(byte('0' + rng.Intn(10)))
		}
		digits := sb.String()
		text := ws[rng.Intn(len(ws))] + digits + ws[rng.Intn(len(ws))]
		got, err := ParseUint(text)
		want, werr := strconv.ParseUint(digits, 10, 64)
		if (err == nil) != (werr == nil) {
			t.Fatalf("%q: ParseUint err=%v, strconv err=%v", text, err, werr)
		}
		if err == nil && got != want {
			t.Fatalf("%q: ParseUint=%d, strconv=%d", text, got, want)
		}
		if err != nil && werr == nil {
			t.Fatalf("%q: rejected a plain decimal (value %d): %v", text, want, err)
		}
	}
}

func TestParseUintRejectsNonDecimal(t *testing.T) {
	for _, s := range []string{
		"", " ", "\t\n", "+1", "-1", "-0", "+0", "0x10", "0X10", "0b101", "0o7",
		"1_000", "1,000", "1.0", "1e3", "1 2", "1\n2", "12a", "a12", "\x001", "1\x00",
		"١٢٣", "１２３", "²", "18446744073709551616", "99999999999999999999",
	} {
		if v, err := ParseUint(s); err == nil {
			t.Errorf("ParseUint(%q) = %d, want an error", s, v)
		}
	}
}

func TestParseUintBoundaryValues(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want uint64
	}{
		{"0", 0},
		{"00", 0},
		{"0000000000000000000000001", 1},
		{"18446744073709551615", math.MaxUint64},
		{" 18446744073709551615\n", math.MaxUint64},
	} {
		got, err := ParseUint(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseUint(%q) = (%d, %v), want %d", tc.in, got, err, tc.want)
		}
	}
}

func TestParseKernelSemProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(13))
	for i := 0; i < 200; i++ {
		vals := [4]uint64{rng.Uint64(), rng.Uint64() >> 1, rng.Uint64() >> 32, uint64(rng.Intn(1 << 20))}
		seps := []string{"\t", " ", "  ", " \t ", "\n"}
		text := strings.Join([]string{
			strconv.FormatUint(vals[0], 10),
			strconv.FormatUint(vals[1], 10),
			strconv.FormatUint(vals[2], 10),
			strconv.FormatUint(vals[3], 10),
		}, seps[rng.Intn(len(seps))]) + "\n"
		got, err := ParseKernelSem(text)
		if err != nil {
			t.Fatalf("ParseKernelSem(%q): %v", text, err)
		}
		if !got.Known || got.Reason != "" {
			t.Fatalf("ParseKernelSem(%q) not known: %+v", text, got)
		}
		if got.MaxSemsPerSet != vals[0] || got.MaxSems != vals[1] || got.MaxOpsPerCall != vals[2] || got.MaxSets != vals[3] {
			t.Fatalf("ParseKernelSem(%q) = %+v, want %v", text, got, vals)
		}
	}
}
