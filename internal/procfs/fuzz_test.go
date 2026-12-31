package procfs

import (
	"bytes"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func FuzzParseNSLink(f *testing.F) {
	for _, s := range []string{
		"ipc:[4026532221]",
		"net:[4026531840]",
		"user:[4026531837]",
		"a_b:[1]",
		"ipc:[00042]",
		"ipc:[18446744073709551615]",
		"ipc:[18446744073709551616]",
		"ipc:[0]",
		"ipc:[00]",
		"ipc:[]",
		"ipc:",
		"ipc",
		"",
		":[1]",
		"ipc:[1]x",
		"ipc:[1]:[2]",
		"ipc:[ 1]",
		"ipc:[+1]",
		"ipc:[-1]",
		"ipc:[1.0]",
		"IPC:[1]",
		"ipc:[1]\n",
		" ipc:[1]",
		"ipc:[1] ",
		"ipc:[1\x00]",
		"\xff:[1]",
		"ipc:[\xff]",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		link, err := ParseNSLink(text)
		link2, err2 := ParseNSLink(text)
		if (err == nil) != (err2 == nil) || link != link2 {
			t.Fatalf("non-deterministic: (%+v, %v) vs (%+v, %v)", link, err, link2, err2)
		}
		if err != nil {
			if link != (NSLink{}) {
				t.Fatalf("failed parse returned %+v, want the zero NSLink", link)
			}
			return
		}
		if link.Text != text {
			t.Fatalf("Text = %q, want the raw input %q", link.Text, text)
		}
		if link.Kind == "" {
			t.Fatalf("accepted %q with an empty kind", text)
		}
		for i := 0; i < len(link.Kind); i++ {
			c := link.Kind[i]
			if (c < 'a' || c > 'z') && c != '_' {
				t.Fatalf("accepted %q with kind byte %q", text, c)
			}
		}
		if link.Inode == 0 {
			t.Fatalf("accepted %q with inode 0", text)
		}
		// An accepted link is exactly <kind>:[<decimal inode>] and its
		// canonical rendering parses back to the same namespace.
		canonical := link.Kind + ":[" + strconv.FormatUint(link.Inode, 10) + "]"
		again, err := ParseNSLink(canonical)
		if err != nil || again.Kind != link.Kind || again.Inode != link.Inode || again.Text != canonical {
			t.Fatalf("%q -> canonical %q -> (%+v, %v)", text, canonical, again, err)
		}
	})
}

const fuzzDevShm = "/dev/shm"

func devShmSeeds() [][]byte {
	line := "7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm/foo"
	return [][]byte{
		[]byte(""),
		[]byte("\n\n"),
		[]byte(line + "\n"),
		[]byte(line + " (deleted)\n"),
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345\n"),                  // five columns, no path
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 zz:1a 12345 /dev/shm/foo\n"),     // bad major
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 1000:0 12345 /dev/shm/foo\n"),    // major out of range
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:100000 12345 /dev/shm/foo\n"), // minor out of range
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 001a 12345 /dev/shm/foo\n"),      // no colon
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a abc /dev/shm/foo\n"),       // bad inode
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 18446744073709551616 /dev/shm/foo\n"),
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm/a b\n"),      // space in path
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm\n"),          // the directory itself
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm-evil/foo\n"), // sibling prefix
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm/../etc/passwd\n"),
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm/sub/../f\n"),
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /tmp/foo\n"),
		[]byte("7f8b2c000000-7f8b2c001000\trw-s\t00000000\t00:1a\t12345\t/dev/shm/foo\n"),
		[]byte(line + "\r\n"),
		[]byte(line + "\x00\n"),
		[]byte("7f8b2c000000-7f8b2c001000 rw-s 00000000 00:1a 12345 /dev/shm/\xff\n"),
		[]byte(line + "\n" + strings.Repeat("9", 1<<20) + "\n"),
		[]byte(line + "\n" + line + "\n" + strings.Replace(line, "00:1a", "00:1a:1", 1) + "\n"),
	}
}

func FuzzParseDevShmMaps(f *testing.F) {
	for _, s := range devShmSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		refs, malformed := ParseDevShmMaps(1, data, fuzzDevShm)
		refs2, malformed2 := ParseDevShmMaps(1, data, fuzzDevShm)
		if malformed != malformed2 || !reflect.DeepEqual(refs, refs2) {
			t.Fatalf("non-deterministic: (%+v, %d) vs (%+v, %d)", refs, malformed, refs2, malformed2)
		}
		lines := nonEmptyLines(data)
		if len(refs)+malformed > lines {
			t.Fatalf("%d refs + %d malformed from %d non-empty lines", len(refs), malformed, lines)
		}
		for i, r := range refs {
			if r.PID != 1 {
				t.Fatalf("ref %d: PID = %d, want 1", i, r.PID)
			}
			if !UnderDir(r.Path, fuzzDevShm) {
				t.Fatalf("ref %d: path %q is not inside %s", i, r.Path, fuzzDevShm)
			}
			if r.Path == "" {
				t.Fatalf("ref %d: empty path", i)
			}
		}
		// Every line is parsed on its own, so the whole-body result must be
		// the sum of the per-line results. A state leak between lines would
		// break additivity.
		if len(data) <= 64<<10 {
			total := 0
			bad := 0
			for _, ln := range bytes.Split(data, []byte("\n")) {
				r, m := ParseDevShmMaps(1, ln, fuzzDevShm)
				total += len(r)
				bad += m
			}
			if total != len(refs) || bad != malformed {
				t.Fatalf("not additive over lines: whole (%d, %d) vs sum (%d, %d)",
					len(refs), malformed, total, bad)
			}
		}
	})
}

func nonEmptyLines(data []byte) int {
	n := 0
	for _, ln := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(ln)) > 0 {
			n++
		}
	}
	return n
}
