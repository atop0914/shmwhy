package sysvipc

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/maps"
)

// mapsLine renders one /proc/<pid>/maps line whose path column is path. The
// first five columns are what the kernel prints before the path; only the
// path is under test here.
func mapsLine(path string) string {
	return "7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 " + path
}

func mixedCaseHex(h string) string {
	b := []byte(h)
	for i := range b {
		if i%2 == 0 && b[i] >= 'a' && b[i] <= 'f' {
			b[i] = b[i] - 'a' + 'A'
		}
	}
	return string(b)
}

// TestHexKeyMapsNameRoundTrip pins the contract between a segment's key and
// the /SYSV%08x name /proc/<pid>/maps prints: every uint32 key must render as
// exactly eight lowercase hex digits, parse back to the same key, and be
// counted under that key by maps.ParseSYSV — with or without the kernel's
// " (deleted)" suffix and regardless of hex case.
func TestHexKeyMapsNameRoundTrip(t *testing.T) {
	keys := []uint32{0, 1, 0x0f, 0x12345678, 0x7fffffff, 0x80000000, 0xdeadbeef, 0xffffffff, 0x0a0b0c0d}
	rng := rand.New(rand.NewSource(10))
	for i := 0; i < 200; i++ {
		keys = append(keys, rng.Uint32())
	}
	for _, k := range keys {
		seg := Segment{Key: k}
		h := seg.HexKey()
		if len(h) != 8 || strings.ToLower(h) != h {
			t.Fatalf("key %#x: HexKey %q is not 8 lowercase hex digits", k, h)
		}
		for i := 0; i < len(h); i++ {
			c := h[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				t.Fatalf("key %#x: HexKey %q has non-lowercase-hex byte %q", k, h, c)
			}
		}
		if v, err := strconv.ParseUint(h, 16, 32); err != nil || uint32(v) != k {
			t.Fatalf("key %#x: HexKey %q does not round-trip (%v, %v)", k, h, v, err)
		}
		if name := seg.MapsName(); name != "/SYSV"+h {
			t.Fatalf("key %#x: MapsName %q, want /SYSV%s", k, name, h)
		}
		for _, suffix := range []string{"", " (deleted)"} {
			for _, form := range []string{h, strings.ToUpper(h), mixedCaseHex(h)} {
				path := "/SYSV" + form + suffix
				counts, malformed := maps.ParseSYSV([]byte(mapsLine(path) + "\n"))
				if malformed != 0 || len(counts) != 1 || counts[k] != 1 {
					t.Fatalf("key %#x path %q: counts=%v malformed=%d, want counts[%#x]=1 only",
						k, path, counts, malformed, k)
				}
			}
		}
	}
}

// TestHexKeyZeroIsPadded pins the mutation that drops the zero padding: key 0
// must still be the eight-digit name the kernel prints.
func TestHexKeyZeroIsPadded(t *testing.T) {
	for _, tc := range []struct {
		key  uint32
		want string
	}{
		{0, "/SYSV00000000"},
		{1, "/SYSV00000001"},
		{0xabc, "/SYSV00000abc"},
	} {
		if got := (Segment{Key: tc.key}).MapsName(); got != tc.want {
			t.Errorf("key %#x: MapsName %q, want %q", tc.key, got, tc.want)
		}
	}
}

// TestMapsParseSYSVCountsRepeatedMappings: a process can attach the same
// segment more than once, so two lines for one key count twice.
func TestMapsParseSYSVCountsRepeatedMappings(t *testing.T) {
	name := (Segment{Key: 0x12345678}).MapsName()
	body := mapsLine(name+" (deleted)") + "\n" + mapsLine(name) + "\n"
	counts, malformed := maps.ParseSYSV([]byte(body))
	if malformed != 0 || counts[0x12345678] != 2 {
		t.Fatalf("counts=%v malformed=%d, want counts[0x12345678]=2", counts, malformed)
	}
}

// TestMapsParseSYSVRejectsMalformedNames: a path that starts with /SYSV but
// is not exactly /SYSV + eight hex digits is counted as malformed and never
// lands in counts.
func TestMapsParseSYSVRejectsMalformedNames(t *testing.T) {
	bad := []string{
		"/SYSV",
		"/SYSV1234567",
		"/SYSV123456789",
		"/SYSV1234567g",
		"/SYSV 12345678",
		"/SYSV1234567 ",
		"/SYSV12345678x",
		"/SYSV-1234567",
		"/SYSV12345678/extra",
		"/SYSV12345678 (deleted) (deleted)",
	}
	for _, p := range bad {
		counts, malformed := maps.ParseSYSV([]byte(mapsLine(p) + "\n"))
		if malformed != 1 || len(counts) != 0 {
			t.Errorf("path %q: counts=%v malformed=%d, want malformed=1 and no counts", p, counts, malformed)
		}
	}
	for _, p := range []string{"/SYSX12345678", "/dev/shm/x", "SYSV12345678"} {
		counts, malformed := maps.ParseSYSV([]byte(mapsLine(p) + "\n"))
		if malformed != 0 || len(counts) != 0 {
			t.Errorf("non-SYSV path %q: counts=%v malformed=%d, want 0/0", p, counts, malformed)
		}
	}
}
