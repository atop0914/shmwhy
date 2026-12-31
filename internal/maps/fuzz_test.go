package maps

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func FuzzParseSYSV(f *testing.F) {
	line := "7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV12345678 (deleted)"
	seeds := []string{
		"",
		"\n\n",
		line,
		line + "\n",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV12345678",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSVABCDEF01 (deleted)",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSVabcdef01",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV00000000 (deleted)",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV1234567",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV123456789",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV1234567g",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV12345678/extra",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV12345678 (deleted) (deleted)",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV12345678 extra",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV 12345678",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSX12345678",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /dev/shm/foo",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 ",
		"  7f0000000000-7f0000001000\trw-s\t00000000\t00:01\t1234\t/SYSV12345678 (deleted)\r\n",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 1234 /SYSV12345678\x00\n",
		"\xff\xfe\n",
		line + "\n" + line + "\n",
		line + "\n" + strings.Repeat("9", 1<<20) + "\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		counts, malformed := ParseSYSV(data)
		counts2, malformed2 := ParseSYSV(data)
		if malformed != malformed2 || !reflect.DeepEqual(counts, counts2) {
			t.Fatalf("non-deterministic: (%v, %d) vs (%v, %d)", counts, malformed, counts2, malformed2)
		}
		lines := countNonEmpty(data)
		total := 0
		for _, n := range counts {
			if n <= 0 {
				t.Fatalf("counts holds a non-positive count %d: %v", n, counts)
			}
			total += n
		}
		if total+malformed > lines {
			t.Fatalf("%d mappings + %d malformed from %d non-empty lines", total, malformed, lines)
		}
		// Every line is classified on its own, so the whole-body result must
		// be the sum of the per-line results: a state leak between lines
		// would show up as a mismatch here.
		if len(data) <= 64<<10 {
			perKey := map[uint32]int{}
			perBad := 0
			for _, ln := range bytes.Split(data, []byte("\n")) {
				c, m := ParseSYSV(ln)
				perBad += m
				for k, n := range c {
					perKey[k] += n
				}
			}
			if perBad != malformed || !reflect.DeepEqual(perKey, counts) {
				t.Fatalf("not additive over lines: whole (%v, %d) vs sum (%v, %d)",
					counts, malformed, perKey, perBad)
			}
		}
	})
}

func countNonEmpty(data []byte) int {
	n := 0
	for _, ln := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(ln)) > 0 {
			n++
		}
	}
	return n
}
