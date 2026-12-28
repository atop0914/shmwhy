package sysvipc

import (
	"strings"
	"testing"
)

const testSemHeader = "       key      semid perms      nsems   uid   gid  cuid  cgid      otime      ctime"

// semFields is one real row captured from /proc/sysvipc/sem: a 0600 set with
// one semaphore owned by uid 0.
func semFields() []string {
	return []string{
		"305419896", "0", "600", "1", "0", "0", "0", "0", "1797942961", "1797942961",
	}
}

func semTableOf(rows ...string) []byte {
	return []byte(testSemHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func TestSemHeaderMatchesKernelColumnOrder(t *testing.T) {
	// parseSemRow reads columns by index. Reordering semHeader without
	// re-reading the kernel's output would file every value in the wrong spot
	// and still parse cleanly.
	want := "key semid perms nsems uid gid cuid cgid otime ctime"
	if got := strings.Join(semHeader, " "); got != want {
		t.Fatalf("semHeader = %q, want %q", got, want)
	}
}

func TestParseSemTableValid(t *testing.T) {
	second := []string{"0", "1", "600", "3", "1000", "1000", "1000", "1000", "0", "1797943000"}
	tbl, err := ParseSemTable(semTableOf(strings.Join(semFields(), "   "), strings.Join(second, "  ")))
	if err != nil {
		t.Fatalf("ParseSemTable: %v", err)
	}
	if !tbl.Known || tbl.Reason != "" {
		t.Fatalf("valid table reported Known=%v Reason=%q", tbl.Known, tbl.Reason)
	}
	if len(tbl.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(tbl.Rows))
	}
	s := tbl.Rows[0]
	if s.Key != 0x12345678 || s.SemID != 0 || s.Mode != 0o600 || s.NSems != 1 || s.Perms() != 0o600 {
		t.Errorf("first sem = %+v", s)
	}
	if s.UID != 0 || s.GID != 0 || s.CUID != 0 || s.CGID != 0 {
		t.Errorf("first sem ids = %+v", s)
	}
	if s.OTime != 1797942961 || s.CTime != 1797942961 {
		t.Errorf("first sem times = %+v", s)
	}
	s2 := tbl.Rows[1]
	if s2.Key != 0 || s2.SemID != 1 || s2.NSems != 3 || s2.UID != 1000 || s2.OTime != 0 || s2.CTime != 1797943000 {
		t.Errorf("second sem = %+v", s2)
	}
}

func TestParseSemTableHeaderOnlyIsEmptyNotError(t *testing.T) {
	for _, in := range []string{semTableHeaderOnly(), "\n\n" + semTableHeaderOnly(), semTableHeaderOnly() + "\n\n"} {
		tbl, err := ParseSemTable([]byte(in))
		if err != nil {
			t.Errorf("header-only table returned error: %v", err)
			continue
		}
		if !tbl.Known || len(tbl.Rows) != 0 || tbl.Reason != "" {
			t.Errorf("header-only table = %+v, want known and 0 rows", tbl)
		}
	}
}

func semTableHeaderOnly() string { return testSemHeader + "\n" }

func TestParseSemTableRejectsBadInput(t *testing.T) {
	good := strings.Join(semFields(), " ")
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", "no header line"},
		{"blank lines only", "\n \n", "no header line"},
		{"short header", "key semid perms\n", "header has 3 columns, want 10"},
		{"extra header column", testSemHeader + " extra\n", "header has 11 columns, want 10"},
		{"drifted column name", strings.Replace(testSemHeader, "nsems", "n_sems", 1) + "\n", `header column 4 is "n_sems", want "nsems"`},
		{"swapped header columns", strings.Replace(testSemHeader, "uid   gid", "gid   uid", 1) + "\n", `header column 5 is "gid", want "uid"`},
		{"ragged row too few", testSemHeader + "\n" + "305419896 0 600 1 0 0 0 0 1\n", "9 fields, want 10"},
		{"row too many", testSemHeader + "\n" + good + " 99\n", "11 fields, want 10"},
		{"non numeric semid", testSemHeader + "\n" + strings.Replace(good, " 0 600 ", " x 600 ", 1) + "\n", "semid"},
		{"negative nsems", testSemHeader + "\n" + strings.Replace(good, " 1 0 0 ", " -1 0 0 ", 1) + "\n", "nsems"},
		{"non octal perms", testSemHeader + "\n" + strings.Replace(good, " 600 ", " 900 ", 1) + "\n", "octal"},
		{"perms empty", testSemHeader + "\n" + strings.Replace(good, " 600 ", "  ", 1) + "\n", "want 10"},
		{"hex nsems", testSemHeader + "\n" + strings.Replace(good, " 1 0 0 ", " 0x1 0 0 ", 1) + "\n", "nsems"},
		{"uid overflow", testSemHeader + "\n" + strings.Join([]string{"1", "0", "600", "1", "4294967296", "0", "0", "0", "1", "1"}, " ") + "\n", "does not fit in 32 bits"},
		{"otime overflow", testSemHeader + "\n" + strings.Join([]string{"1", "0", "600", "1", "0", "0", "0", "0", "18446744073709551616", "1"}, " ") + "\n", "does not fit in 64 bits"},
		{"bad row after good row", testSemHeader + "\n" + good + "\n" + "garbage row here\n", "line 3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, err := ParseSemTable([]byte(tc.in))
			if err == nil {
				t.Fatalf("ParseSemTable accepted bad input: %+v", tbl)
			}
			if tbl.Known {
				t.Errorf("bad table reported Known=true: %+v", tbl)
			}
			if tbl.Rows != nil {
				t.Errorf("bad table kept partial rows: %+v", tbl.Rows)
			}
			if tbl.Reason == "" {
				t.Errorf("bad table has empty Reason (err=%v)", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseSemTableSignedKey(t *testing.T) {
	// The kernel prints keys with "%d", so a key with the top bit set arrives
	// negative. That is a valid key, not a negative number to reject.
	row := strings.Join([]string{"-2147483648", "5", "600", "2", "0", "0", "0", "0", "0", "0"}, " ")
	tbl, err := ParseSemTable(semTableOf(row))
	if err != nil {
		t.Fatalf("ParseSemTable: %v", err)
	}
	if tbl.Rows[0].Key != 0x80000000 {
		t.Errorf("signed key = %#x, want 0x80000000", tbl.Rows[0].Key)
	}
}
