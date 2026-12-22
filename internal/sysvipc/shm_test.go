package sysvipc

import (
	"strings"
	"testing"
)

const testHeader = "       key      shmid perms                  size  cpid  lpid nattch   uid   gid  cuid  cgid      atime      dtime      ctime                   rss                  swap"

// namedFields is one real row captured from /proc/sysvipc/shm: a 0600 segment
// with a non-zero key and one attachment.
func namedFields() []string {
	return []string{
		"305419896", "0", "600", "4096", "62", "62", "1",
		"0", "0", "0", "0", "1797942961", "0", "1797942961", "0", "0",
	}
}

func rowOf(f []string) string { return strings.Join(f, "   ") }

func tableOf(rows ...string) []byte {
	return []byte(testHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func TestShmHeaderMatchesKernelColumnOrder(t *testing.T) {
	// parseShmRow reads columns by index. If the header list is reordered
	// without re-reading the kernel's output, every field would land in the
	// wrong place and still parse.
	want := "key shmid perms size cpid lpid nattch uid gid cuid cgid atime dtime ctime rss swap"
	if got := strings.Join(shmHeader, " "); got != want {
		t.Fatalf("shmHeader = %q, want %q", got, want)
	}
}

func TestParseShmTableValid(t *testing.T) {
	dest := namedFields()
	dest[0], dest[2], dest[3], dest[6] = "0", "1600", "4096", "1"
	priv := namedFields()
	priv[0], priv[1], priv[2], priv[3], priv[4], priv[5], priv[6] = "0", "1", "600", "16384", "70", "0", "0"
	priv[7], priv[8], priv[9], priv[10], priv[14] = "1000", "1000", "1000", "1000", "8192"

	segs, err := ParseShmTable(tableOf(rowOf(namedFields()), rowOf(dest), rowOf(priv)))
	if err != nil {
		t.Fatalf("ParseShmTable: %v", err)
	}
	if len(segs) != 3 {
		t.Fatalf("got %d segments, want 3", len(segs))
	}

	s := segs[0]
	if s.Key != 0x12345678 || s.ShmID != 0 || s.Mode != 0o600 || s.Size != 4096 {
		t.Errorf("named segment = %+v", s)
	}
	if s.CPID != 62 || s.LPID != 62 || s.NAttch != 1 {
		t.Errorf("named pids/nattch = %+v", s)
	}
	if s.ATime != 1797942961 || s.CTime != 1797942961 || s.DTime != 0 || s.RSS != 0 || s.Swap != 0 {
		t.Errorf("named times = %+v", s)
	}
	if s.Dest() || s.Locked() || s.Perms() != 0o600 || !s.Identifiable() {
		t.Errorf("named flags: dest=%v locked=%v perms=%o identifiable=%v", s.Dest(), s.Locked(), s.Perms(), s.Identifiable())
	}

	d := segs[1]
	if d.Key != 0 || d.ShmID != 0 || !d.Dest() || d.Perms() != 0o600 || d.Mode != 0o1600 {
		t.Errorf("dest segment: %+v", d)
	}
	if d.Identifiable() {
		t.Error("a segment with key 0 must not be identifiable")
	}

	p := segs[2]
	if p.Key != 0 || p.ShmID != 1 || p.Dest() || p.NAttch != 0 || p.Size != 16384 || p.UID != 1000 || p.RSS != 8192 {
		t.Errorf("private segment: %+v", p)
	}
}

func TestParseShmTableHeaderOnlyIsEmptyNotError(t *testing.T) {
	for _, in := range []string{
		testHeader + "\n",
		"\n\n" + testHeader + "\n\n",
		testHeader,
	} {
		segs, err := ParseShmTable([]byte(in))
		if err != nil {
			t.Errorf("ParseShmTable(%q): %v", in, err)
			continue
		}
		if len(segs) != 0 {
			t.Errorf("ParseShmTable(%q) = %d segments, want 0", in, len(segs))
		}
	}
}

func TestParseShmTableRejectsBadHeaders(t *testing.T) {
	swapped := strings.Replace(testHeader, "key      shmid", "shmid      key", 1)
	short := strings.Replace(testHeader, " swap", "", 1)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty input", "", "empty table"},
		{"whitespace only", "  \n\n", "empty table"},
		{"data without header", rowOf(namedFields()), `header column 1 is "305419896", want "key"`},
		{"swapped columns", swapped + "\n", `header column 1 is "shmid", want "key"`},
		{"missing column", short + "\n", "header has 15 columns, want 16"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseShmTable([]byte(tc.in))
			if err == nil {
				t.Fatalf("ParseShmTable: want error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestParseShmTableRejectsBadRows(t *testing.T) {
	mutate := func(index int, value string) string {
		f := namedFields()
		f[index] = value
		return rowOf(f)
	}
	fewer := namedFields()[:15]
	more := append(namedFields(), "0")

	cases := []struct {
		name string
		row  string
		want string
	}{
		{"fifteen fields", rowOf(fewer), "15 fields, want 16"},
		{"seventeen fields", rowOf(more), "17 fields, want 16"},
		{"key not a number", mutate(0, "0x1234"), `key: "0x1234" is not a decimal number`},
		{"key out of 32-bit range", mutate(0, "4294967296"), "outside the 32-bit key range"},
		{"shmid not a number", mutate(1, "x"), `shmid: "x" is not a decimal number`},
		{"shmid negative", mutate(1, "-1"), `shmid: "-1" is not a decimal number`},
		{"perms not octal", mutate(2, "128"), `perms: "128" is not an octal number`},
		{"perms too large", mutate(2, "17777"), "outside 0..7777 octal"},
		{"size trailing junk", mutate(3, "4096k"), `size: "4096k" is not a decimal number`},
		{"size overflow", mutate(3, "18446744073709551616"), "does not fit in 64 bits"},
		{"nattch negative", mutate(6, "-1"), `nattch: "-1" is not a decimal number`},
		{"uid overflow", mutate(7, "4294967296"), "uid: 4294967296 does not fit in 32 bits"},
		{"gid not numeric", mutate(8, "root"), `gid: "root" is not a decimal number`},
		{"rss overflow", mutate(14, "99999999999999999999999"), "rss: \"99999999999999999999999\" does not fit in 64 bits"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseShmTable(tableOf(rowOf(namedFields()), tc.row))
			if err == nil {
				t.Fatalf("ParseShmTable: want error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), "line 3") {
				t.Errorf("error %q does not name the offending line (input line 3)", err)
			}
		})
	}
}

func TestParseShmTableKeyRepresentations(t *testing.T) {
	cases := []struct {
		text string
		want uint32
	}{
		{"0", 0},
		{"305419896", 0x12345678},
		{"2147483647", 0x7fffffff},
		{"2147483648", 0x80000000},  // unsigned decimal of the same key
		{"4294967295", 0xffffffff},  // unsigned decimal
		{"-2147483648", 0x80000000}, // signed decimal, as "%d" prints it
		{"-1", 0xffffffff},
	}
	for _, tc := range cases {
		f := namedFields()
		f[0] = tc.text
		// Use the kernel's own per-row guard: nattch etc. stay valid.
		f[1] = "0"
		segs, err := ParseShmTable(tableOf(rowOf(f)))
		if err != nil {
			t.Errorf("key %q: %v", tc.text, err)
			continue
		}
		if segs[0].Key != tc.want {
			t.Errorf("key %q = 0x%08x, want 0x%08x", tc.text, segs[0].Key, tc.want)
		}
	}
}

func TestParseShmTableRejectsHugeKey(t *testing.T) {
	f := namedFields()
	f[0] = "4294967296"
	if _, err := ParseShmTable(tableOf(rowOf(f))); err == nil || !strings.Contains(err.Error(), "outside the 32-bit key range") {
		t.Fatalf("err = %v, want 32-bit key range error", err)
	}
}

func TestSegmentHelpers(t *testing.T) {
	s := Segment{Key: 0x12345678}
	if got := s.HexKey(); got != "12345678" {
		t.Errorf("HexKey = %q", got)
	}
	if got := s.MapsName(); got != "/SYSV12345678" {
		t.Errorf("MapsName = %q", got)
	}
	if s.Identifiable() != true {
		t.Error("key 0x12345678 must be identifiable")
	}

	zero := Segment{Key: 0}
	if zero.HexKey() != "00000000" || zero.MapsName() != "/SYSV00000000" || zero.Identifiable() {
		t.Errorf("zero key helpers: hex=%q name=%q identifiable=%v", zero.HexKey(), zero.MapsName(), zero.Identifiable())
	}

	locked := Segment{Mode: 0o2600}
	if !locked.Locked() || locked.Dest() || locked.Perms() != 0o600 {
		t.Errorf("mode 02600: locked=%v dest=%v perms=%o", locked.Locked(), locked.Dest(), locked.Perms())
	}
	dest := Segment{Mode: 0o1600}
	if dest.Locked() || !dest.Dest() || dest.Perms() != 0o600 {
		t.Errorf("mode 01600: locked=%v dest=%v perms=%o", dest.Locked(), dest.Dest(), dest.Perms())
	}
	plain := Segment{Mode: 0o600}
	if plain.Locked() || plain.Dest() || plain.Perms() != 0o600 {
		t.Errorf("mode 600: locked=%v dest=%v perms=%o", plain.Locked(), plain.Dest(), plain.Perms())
	}
}
