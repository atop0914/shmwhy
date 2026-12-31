package sysvipc

import (
	"bytes"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// fuzzTableSeeds is the boundary corpus shared by the three table parsers.
// The shapes come from real /proc/sysvipc output and from the ways a kernel
// table can be malformed: ragged rows, signs, hex, octal, surrounding
// whitespace, CRLF, overflows, a good row followed by a bad one, a missing
// final newline, NUL bytes, invalid UTF-8 and a one-megabyte single line.
func fuzzTableSeeds(header string, fields []string) [][]byte {
	row := strings.Join(fields, "   ")
	rowWith := func(idx int, v string) string {
		f := append([]string(nil), fields...)
		f[idx] = v
		return strings.Join(f, "   ")
	}
	return [][]byte{
		[]byte(""),
		[]byte("\n\n\n"),
		[]byte(header),
		[]byte(header + "\n"),
		[]byte(header + "\n" + row + "\n"),
		[]byte(header + "\r\n" + row + "\r\n"),
		[]byte(header + "\n" + row),                     // no final newline
		[]byte("  " + header + "  \n  " + row + "  \n"), // surrounding whitespace
		[]byte(strings.ReplaceAll(header, " ", "\t") + "\n" + row + "\n"), // tab-separated header
		[]byte(header + "\n" + strings.Join(fields[:len(fields)-1], " ") + "\n"),
		[]byte(header + "\n" + row + " 0\n"),
		[]byte(header + "\n" + rowWith(0, "-1") + "\n"),
		[]byte(header + "\n" + rowWith(0, "-2147483648") + "\n"),
		[]byte(header + "\n" + rowWith(0, "-2147483649") + "\n"),
		[]byte(header + "\n" + rowWith(0, "+1") + "\n"),
		[]byte(header + "\n" + rowWith(0, "0x10") + "\n"),
		[]byte(header + "\n" + rowWith(0, "4294967296") + "\n"),
		[]byte(header + "\n" + rowWith(2, "7777") + "\n"),
		[]byte(header + "\n" + rowWith(2, "7778") + "\n"),
		[]byte(header + "\n" + rowWith(2, "0x600") + "\n"),
		[]byte(header + "\n" + rowWith(3, "18446744073709551616") + "\n"),
		[]byte(header + "\n" + row + "\n" + rowWith(3, "abc") + "\n"), // good row then bad
		[]byte(header + "\n" + strings.Repeat("9", 1<<20) + "\n"),
		[]byte(header + "\n" + row + "\x00\n"),
		[]byte(header + "\n\xff\xfe\n"),
		[]byte("\xff\xfe" + header + "\n"),
		[]byte(header + "\n" + row + "\n" + row + "\n"),
	}
}

func lineCount(data []byte) int { return bytes.Count(data, []byte("\n")) + 1 }

func FuzzParseShmTable(f *testing.F) {
	for _, s := range fuzzTableSeeds(testHeader, namedFields()) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := ParseShmTable(data)
		got2, err2 := ParseShmTable(data)
		if (err == nil) != (err2 == nil) || (err == nil && !reflect.DeepEqual(got, got2)) {
			t.Fatalf("non-deterministic: (%v, %+v) vs (%v, %+v)", err, got, err2, got2)
		}
		if err != nil {
			// Fail closed: a rejected table must not keep the rows that did
			// parse before the bad line, or a partial ledger would look real.
			if len(got) != 0 {
				t.Fatalf("failed parse kept %d rows (partial accept): %+v", len(got), got)
			}
			return
		}
		if n := lineCount(data); len(got) > n {
			t.Fatalf("parsed %d rows from %d input lines", len(got), n)
		}
		for i, s := range got {
			if s.Mode > maxMode {
				t.Fatalf("row %d: perms %o exceeds %o", i, s.Mode, maxMode)
			}
			h := s.HexKey()
			if len(h) != 8 || strings.ToLower(h) != h {
				t.Fatalf("row %d: HexKey %q is not 8 lowercase hex digits", i, h)
			}
			if v, perr := strconv.ParseUint(h, 16, 32); perr != nil || uint32(v) != s.Key {
				t.Fatalf("row %d: HexKey %q does not round-trip key %d (%v, %v)", i, h, s.Key, v, perr)
			}
		}
	})
}

func FuzzParseSemTable(f *testing.F) {
	for _, s := range fuzzTableSeeds(testSemHeader, semFields()) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := ParseSemTable(data)
		got2, err2 := ParseSemTable(data)
		if (err == nil) != (err2 == nil) || (err == nil && !reflect.DeepEqual(got, got2)) {
			t.Fatalf("non-deterministic: (%v, %+v) vs (%v, %+v)", err, got, err2, got2)
		}
		if err != nil {
			// A failed table must stay unknown with a reason and no rows: a
			// known table with a partial row list would be a ledger claim.
			if got.Known || len(got.Rows) != 0 || got.Reason == "" {
				t.Fatalf("failed parse must be unknown with a reason and no rows: %+v", got)
			}
			return
		}
		if !got.Known || got.Reason != "" {
			t.Fatalf("successful parse must be known without a reason: %+v", got)
		}
		if n := lineCount(data); len(got.Rows) > n {
			t.Fatalf("parsed %d rows from %d input lines", len(got.Rows), n)
		}
		for i, r := range got.Rows {
			if r.Mode > maxMode {
				t.Fatalf("row %d: perms %o exceeds %o", i, r.Mode, maxMode)
			}
		}
	})
}

func FuzzParseMsgTable(f *testing.F) {
	for _, s := range fuzzTableSeeds(testMsgHeader, msgFields()) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := ParseMsgTable(data)
		got2, err2 := ParseMsgTable(data)
		if (err == nil) != (err2 == nil) || (err == nil && !reflect.DeepEqual(got, got2)) {
			t.Fatalf("non-deterministic: (%v, %+v) vs (%v, %+v)", err, got, err2, got2)
		}
		if err != nil {
			if got.Known || len(got.Rows) != 0 || got.Reason == "" {
				t.Fatalf("failed parse must be unknown with a reason and no rows: %+v", got)
			}
			return
		}
		if !got.Known || got.Reason != "" {
			t.Fatalf("successful parse must be known without a reason: %+v", got)
		}
		if n := lineCount(data); len(got.Rows) > n {
			t.Fatalf("parsed %d rows from %d input lines", len(got.Rows), n)
		}
		for i, r := range got.Rows {
			if r.Mode > maxMode {
				t.Fatalf("row %d: perms %o exceeds %o", i, r.Mode, maxMode)
			}
		}
	})
}
