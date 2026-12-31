package main

import (
	"strconv"
	"testing"
)

func FuzzParseUID(f *testing.F) {
	for _, s := range []string{
		"0", "1", "1000", "65534", "4294967295", "4294967296",
		"00000000000000000001", "18446744073709551616",
		"", "-1", "+1", "-0", "0x10", " 1", "1 ", "1\n", "1\x00", "\x001",
		"١", "１２３", "1.0", "1_000",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := parseUID(s)
		n2, err2 := parseUID(s)
		if (err == nil) != (err2 == nil) || n != n2 {
			t.Fatalf("non-deterministic: (%d, %v) vs (%d, %v)", n, err, n2, err2)
		}
		if err == nil {
			// Accepted only as a non-empty plain ASCII decimal that fits in
			// 32 bits, and the value must agree with strconv.
			if s == "" {
				t.Fatal("accepted an empty uid")
			}
			for i := 0; i < len(s); i++ {
				if s[i] < '0' || s[i] > '9' {
					t.Fatalf("accepted %q, which contains non-digit byte %q", s, s[i])
				}
			}
			want, werr := strconv.ParseUint(s, 10, 32)
			if werr != nil || uint32(want) != n {
				t.Fatalf("accepted %q as %d, but strconv says (%d, %v)", s, n, want, werr)
			}
			// The canonical decimal form of an accepted uid parses back to
			// the same number.
			back, err := parseUID(strconv.FormatUint(uint64(n), 10))
			if err != nil || back != n {
				t.Fatalf("canonical form of %d rejected: (%d, %v)", n, back, err)
			}
			return
		}
		// Rejected: it must really be unparseable, not a valid plain decimal
		// the parser refused.
		if uidAllDigits(s) {
			if want, werr := strconv.ParseUint(s, 10, 32); werr == nil {
				t.Fatalf("rejected valid plain decimal %q (value %d): %v", s, want, err)
			}
		}
	})
}

func uidAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
