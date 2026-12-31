package limits

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func FuzzParseUint(f *testing.F) {
	for _, s := range []string{
		"0", "1", "4096", " 42\n", "\t7\r\n", "007", "0000000000000000000000001",
		"18446744073709551615", "18446744073709551616", "99999999999999999999",
		"", "   ", "\t\n", "-1", "+1", "-0", "0x10", "0X10", "0b101", "1_000", "1,000",
		"1.0", "1e3", "1 2", "1\n2", "12a", "a12", "\x001", "1\x00", "١٢٣", "１２３", "\xff\xfe",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		got, err := ParseUint(text)
		got2, err2 := ParseUint(text)
		if (err == nil) != (err2 == nil) || got != got2 {
			t.Fatalf("non-deterministic: (%d, %v) vs (%d, %v)", got, err, got2, err2)
		}
		trimmed := strings.TrimSpace(text)
		if err == nil {
			// Accepted only as plain ASCII decimal digits that fit in 64
			// bits, and the value must agree with strconv.
			if trimmed == "" {
				t.Fatalf("accepted an empty value %q", text)
			}
			for i := 0; i < len(trimmed); i++ {
				if trimmed[i] < '0' || trimmed[i] > '9' {
					t.Fatalf("accepted %q, which contains non-digit byte %q", text, trimmed[i])
				}
			}
			want, werr := strconv.ParseUint(trimmed, 10, 64)
			if werr != nil || want != got {
				t.Fatalf("accepted %q as %d, but strconv says (%d, %v)", text, got, want, werr)
			}
			return
		}
		// Rejected: it must really be unparseable, not a valid decimal the
		// parser refused.
		if trimmed != "" && allDigits(trimmed) {
			if want, werr := strconv.ParseUint(trimmed, 10, 64); werr == nil {
				t.Fatalf("rejected valid plain decimal %q (value %d): %v", text, want, err)
			}
		}
	})
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func FuzzParseKernelSem(f *testing.F) {
	for _, s := range []string{
		"32000\t1024000000\t500\t32000\n",
		"32000 1024000000 500 32000",
		"  250   32000   32   128  \n",
		"0\t0\t0\t0",
		"18446744073709551615\t1\t1\t1",
		"18446744073709551616\t1\t1\t1",
		"",
		"   ",
		"1 2 3",
		"1 2 3 4 5",
		"a b c d",
		"1 2 3 -4",
		"+1 2 3 4",
		"1\t2\n3\t4",
		"1 2 3 4\x00",
		"\xff\xfe 1 2 3",
		"1 2 3 0x4",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		got, err := ParseKernelSem(text)
		got2, err2 := ParseKernelSem(text)
		if (err == nil) != (err2 == nil) || (err == nil && !reflect.DeepEqual(got, got2)) {
			t.Fatalf("non-deterministic: (%+v, %v) vs (%+v, %v)", got, err, got2, err2)
		}
		fields := strings.Fields(text)
		if err != nil {
			// A bad group makes all four numbers unknown: no partial accept.
			if got != (Sem{}) {
				t.Fatalf("failed parse returned %+v, want the zero Sem", got)
			}
			// It must only fail for a real reason: wrong field count, a
			// non-decimal field, or an overflow.
			if len(fields) == 4 && allParsableDecimals(fields) {
				t.Fatalf("rejected four plain decimals %q: %v", text, err)
			}
			return
		}
		if !got.Known || got.Reason != "" {
			t.Fatalf("successful parse must be known without a reason: %+v", got)
		}
		if len(fields) != 4 {
			t.Fatalf("accepted %d fields, want 4: %q", len(fields), text)
		}
		vals := [4]uint64{got.MaxSemsPerSet, got.MaxSems, got.MaxOpsPerCall, got.MaxSets}
		for i, fld := range fields {
			want, werr := ParseUint(fld)
			if werr != nil || want != vals[i] {
				t.Fatalf("field %d = %d, want %d from %q (%v)", i, vals[i], want, fld, werr)
			}
		}
		// The four numbers survive a round trip through the kernel's own
		// tab-separated shape.
		again, err := ParseKernelSem(fmt.Sprintf("%d\t%d\t%d\t%d\n", vals[0], vals[1], vals[2], vals[3]))
		if err != nil || !reflect.DeepEqual(again, got) {
			t.Fatalf("round trip changed the group: %+v vs %+v (%v)", again, got, err)
		}
	})
}

func allParsableDecimals(fields []string) bool {
	for _, fld := range fields {
		if _, err := ParseUint(fld); err != nil {
			return false
		}
	}
	return true
}
