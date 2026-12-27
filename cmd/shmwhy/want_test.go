package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/procfs"
)

// posixAvailRE matches the live statfs avail number on the POSIX verdict line.
// Two runs can see a slightly different avail when other test binaries write
// to the shared fixture filesystem; only that number is normalized away.
var posixAvailRE = regexp.MustCompile(`statfs avail \d+ bytes`)

func normalizePosixAvail(s string) string {
	return posixAvailRE.ReplaceAllString(s, "statfs avail N bytes")
}

// writeSysctl sets one of the three kernel.shm* fixtures.
func writeSysctl(t *testing.T, f fixture, name, value string) {
	t.Helper()
	writeFile(t, f.sys+"/kernel/"+name, value+"\n")
}

// hugeSysV makes the System V ceilings large enough that a small request is
// not blocked by bytes, while staying far below the saturating range.
func hugeSysV(t *testing.T, f fixture) {
	t.Helper()
	writeSysctl(t, f, "shmmax", "1000000000000000")
	writeSysctl(t, f, "shmall", "1000000000000") // 4096 * 10^12 = 4.096e15 bytes
	writeSysctl(t, f, "shmmni", "1000000")
}

func runWant(t *testing.T, f fixture, n uint64) (string, int) {
	t.Helper()
	args := append(f.args(), "-want", strconv.FormatUint(n, 10))
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	if code != 0 && code != 1 && code != 2 && code != 3 {
		t.Fatalf("exit = %d, want 0/1/2/3; stderr=%s", code, errBuf.String())
	}
	return out.String(), code
}

func lineByPrefix(t *testing.T, out, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	t.Fatalf("no line with prefix %q\n--- output ---\n%s", prefix, out)
	return ""
}

func TestRunWantAllFits(t *testing.T) {
	f := newFixture(t)
	hugeSysV(t, f)
	// A fully readable environment, so the all-fits output really has no
	// "unknown" anywhere: an unknown environment line would be legitimate
	// but this test is about the all-fits verdict wording.
	addKnownEnvironment(t, f)
	o, code := runWant(t, f, 1000)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n--- output ---\n%s", code, o)
	}
	for _, want := range []string{
		"want 1000 bytes (a new System V segment and a new /dev/shm file, judged separately: the two ledgers are never added together)\n",
		"  sysv: fits: shmmax 1000000000000000 bytes, shmall room 4095999999975424 bytes, segments 3 of 1000000 used\n",
		"  posix: fits: statfs avail ",
		" >= the requested 1000 bytes\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// The want section follows the POSIX section (it reads the same two
	// ledgers) and precedes incomplete.
	posixAt := strings.Index(o, "posix shared memory (")
	wantAt := strings.Index(o, "want 1000 bytes")
	if posixAt < 0 || wantAt < 0 || wantAt < posixAt {
		t.Errorf("want section must come after the POSIX section: posix=%d want=%d\n%s", posixAt, wantAt, o)
	}
	if strings.Contains(o, "blocked") || strings.Contains(o, "unknown") || strings.Contains(o, "incomplete") {
		t.Errorf("all-fits output must not mention blocked/unknown/incomplete:\n%s", o)
	}
}

func TestRunWantWithoutFlagLeavesReportUnchanged(t *testing.T) {
	f := newFixture(t)
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	o := out.String()
	if strings.Contains(o, "want ") || strings.Contains(o, "posix size= note:") {
		t.Errorf("output without -want must not contain a want section:\n%s", o)
	}
}

func TestRunWantBlockedByShmmax(t *testing.T) {
	f := newFixture(t)
	writeSysctl(t, f, "shmmax", "1000")
	writeSysctl(t, f, "shmall", "1000000000000")
	writeSysctl(t, f, "shmmni", "1000000")
	o, code := runWant(t, f, 2000)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n--- output ---\n%s", code, o)
	}
	want := "  sysv: blocked: shmmax is 1000 bytes, less than the requested 2000 bytes (short by 1000 bytes)\n"
	if !strings.Contains(o, want) {
		t.Errorf("output missing %q\n--- output ---\n%s", want, o)
	}
	posix := lineByPrefix(t, o, "  posix: ")
	if !strings.HasPrefix(posix, "  posix: fits: statfs avail ") {
		t.Errorf("POSIX ledger must still fit for 2000 bytes: %q", posix)
	}
	if strings.Contains(o, "sysv: unknown") || strings.Contains(o, "sysv: fits") {
		t.Errorf("blocked sysv verdict reads as another state:\n%s", o)
	}
}

func TestRunWantBlockedByPosixAvail(t *testing.T) {
	f := newFixture(t)
	// The fixture filesystem is shared with other test binaries, so a statfs
	// snapshot taken outside the run can drift before the run reads it. Retry
	// until the report's own capacity line names the snapshot the request was
	// sized against, then assert the one-byte boundary.
	var (
		o        string
		code     int
		avail, n uint64
		pages    uint64
	)
	stable := false
	for attempt := 0; attempt < 8; attempt++ {
		raw, err := procfs.StatFS(f.devshm)
		if err != nil {
			t.Fatalf("StatFS(%s): %v", f.devshm, err)
		}
		var sat bool
		avail, sat = testMulSat(raw.Bavail, raw.Bsize)
		if sat || avail == math.MaxUint64 {
			t.Fatalf("fixture filesystem avail saturates (%d, sat=%v); blocked-by-avail cannot be exercised", avail, sat)
		}
		n = avail + 1
		// Size the SysV ceilings just above this request so the result isolates
		// the POSIX verdict: 8 extra pages minus the 24576 table bytes leaves
		// room well above n without saturating.
		pages = avail/4096 + 8
		writeSysctl(t, f, "shmmax", strconv.FormatUint(n, 10))
		writeSysctl(t, f, "shmall", strconv.FormatUint(pages, 10))
		writeSysctl(t, f, "shmmni", "1000000")

		o, code = runWant(t, f, n)
		cm := capacityRE.FindStringSubmatch(o)
		if cm == nil {
			t.Fatalf("capacity line not found\n--- output ---\n%s", o)
		}
		if cm[5] == strconv.FormatUint(avail, 10) {
			stable = true
			break
		}
	}
	if !stable {
		t.Fatalf("statfs avail kept moving between snapshots; could not pin the one-byte POSIX boundary\n--- output ---\n%s", o)
	}
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n--- output ---\n%s", code, o)
	}
	room := pages*4096 - 24576
	wantSysV := fmt.Sprintf("  sysv: fits: shmmax %d bytes, shmall room %d bytes, segments 3 of 1000000 used\n", n, room)
	if !strings.Contains(o, wantSysV) {
		t.Errorf("output missing %q\n--- output ---\n%s", wantSysV, o)
	}
	wantPosix := fmt.Sprintf("  posix: blocked: statfs avail is %d bytes, less than the requested %d bytes (short by 1 byte)\n", avail, n)
	if !strings.Contains(o, wantPosix) {
		t.Errorf("output missing %q\n--- output ---\n%s", wantPosix, o)
	}
	if strings.Contains(o, "posix: unknown") || strings.Contains(o, "posix: fits") {
		t.Errorf("blocked POSIX verdict reads as another state:\n%s", o)
	}
}

func TestRunWantUnknownSysVSaturatedShmall(t *testing.T) {
	f := newFixture(t)
	// This is the container's real value: multiplying it by the page size
	// overflows uint64, so the room left under shmall cannot be computed.
	writeSysctl(t, f, "shmmax", "68719476736")
	writeSysctl(t, f, "shmall", "18446744073692774399")
	writeSysctl(t, f, "shmmni", "4096")

	o, code := runWant(t, f, 1000)
	if code != 3 {
		t.Fatalf("exit = %d, want 3\n--- output ---\n%s", code, o)
	}
	want := fmt.Sprintf("  sysv: unknown: shmall 18446744073692774399 pages of %d bytes saturate at 2^64-1 bytes, so the room left under it cannot be computed\n", os.Getpagesize())
	if !strings.Contains(o, want) {
		t.Errorf("output missing %q\n--- output ---\n%s", want, o)
	}
	sysv := lineByPrefix(t, o, "  sysv: ")
	if strings.Contains(sysv, "fits") || strings.Contains(sysv, "blocked") {
		t.Errorf("saturated shmall must yield unknown, not another state: %q", sysv)
	}
	posix := lineByPrefix(t, o, "  posix: ")
	if !strings.HasPrefix(posix, "  posix: fits: ") {
		t.Errorf("POSIX ledger should still fit for 1000 bytes: %q", posix)
	}
	if strings.Contains(o, "incomplete") {
		t.Errorf("report itself is complete; exit 3 comes from the unknown verdict:\n%s", o)
	}
}

func TestRunWantUnknownSysVShmmaxUnreadable(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(f.sys + "/kernel/shmmax"); err != nil {
		t.Fatal(err)
	}
	o, code := runWant(t, f, 1000)
	if code != 3 {
		t.Fatalf("exit = %d, want 3\n--- output ---\n%s", code, o)
	}
	sysv := lineByPrefix(t, o, "  sysv: ")
	if !strings.HasPrefix(sysv, "  sysv: unknown: shmmax is unknown: open ") {
		t.Errorf("sysv line = %q, want shmmax unknown with its read error", sysv)
	}
	if strings.Contains(sysv, "fits") {
		t.Errorf("unknown input must never turn into fits: %q", sysv)
	}
	if !strings.Contains(o, "incomplete\n") {
		t.Errorf("report must still list the unreadable shmmax:\n%s", o)
	}
}

func TestRunWantIncompleteReportKeepsExitThree(t *testing.T) {
	f := newFixture(t)
	writeSysctl(t, f, "shmmax", "1000")
	writeSysctl(t, f, "shmall", "1000000000000")
	writeSysctl(t, f, "shmmni", "1000000")
	// The table cannot be read, but shmmax alone already blocks 2000 bytes.
	if err := os.RemoveAll(f.proc + "/sysvipc"); err != nil {
		t.Fatal(err)
	}
	o, code := runWant(t, f, 2000)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 (an incomplete report outranks a certain block)\n--- output ---\n%s", code, o)
	}
	sysv := lineByPrefix(t, o, "  sysv: ")
	if !strings.HasPrefix(sysv, "  sysv: blocked: shmmax is 1000 bytes") {
		t.Errorf("sysv line = %q, want the shmmax block", sysv)
	}
	if !strings.Contains(o, "incomplete\n") {
		t.Errorf("unreadable table must be reported incomplete:\n%s", o)
	}
}

func TestRunWantSizeDeclaredBelowRequestStillFits(t *testing.T) {
	f := newFixture(t)
	hugeSysV(t, f)
	writeMountInfoLine(t, f, mountLine(f.devshm, "tmpfs", "shm", "rw,size=1"))
	o, code := runWant(t, f, 1000)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n--- output ---\n%s", code, o)
	}
	wantNote := "  posix size= note: the mount declares size=1 = 1 byte, which is below the requested 1000 bytes; size= is a declared value, not a hard ceiling, and does not change this verdict\n"
	if !strings.Contains(o, wantNote) {
		t.Errorf("output missing %q\n--- output ---\n%s", wantNote, o)
	}
	posix := lineByPrefix(t, o, "  posix: ")
	if !strings.HasPrefix(posix, "  posix: fits: ") {
		t.Errorf("declared size= below the request must not block while avail fits: %q", posix)
	}
	if strings.Contains(o, "blocked") {
		t.Errorf("a declared size= option must never produce blocked:\n%s", o)
	}
}

func TestRunWantLedgersAreIndependent(t *testing.T) {
	f := newFixture(t)
	hugeSysV(t, f)
	baseOut, baseCode := runWant(t, f, 1000)
	if baseCode != 0 {
		t.Fatalf("base exit = %d, want 0\n%s", baseCode, baseOut)
	}
	baseSysV := lineByPrefix(t, baseOut, "  sysv: ")
	basePosix := normalizePosixAvail(lineByPrefix(t, baseOut, "  posix: "))

	// Change only the SysV fixtures: the POSIX verdict line must not move.
	writeSysctl(t, f, "shmmax", "100")
	sysvOut, code := runWant(t, f, 1000)
	if code != 1 {
		t.Fatalf("sysv-blocked exit = %d, want 1\n%s", code, sysvOut)
	}
	if got := normalizePosixAvail(lineByPrefix(t, sysvOut, "  posix: ")); got != basePosix {
		t.Errorf("POSIX verdict moved when only SysV limits changed:\n got %q\nwant %q", got, basePosix)
	}

	// Change only /dev/shm (remove it): the SysV verdict line must not move.
	f2 := newFixture(t)
	hugeSysV(t, f2)
	if err := os.RemoveAll(f2.devshm); err != nil {
		t.Fatal(err)
	}
	posixOut, code := runWant(t, f2, 1000)
	if code != 3 {
		t.Fatalf("missing devshm exit = %d, want 3\n%s", code, posixOut)
	}
	if got := lineByPrefix(t, posixOut, "  sysv: "); got != baseSysV {
		t.Errorf("SysV verdict moved when only /dev/shm became unreadable:\n got %q\nwant %q", got, baseSysV)
	}
	if got := lineByPrefix(t, posixOut, "  posix: "); !strings.HasPrefix(got, "  posix: unknown: statfs is unknown: ") {
		t.Errorf("missing devshm posix line = %q, want unknown statfs", got)
	}
}

func TestRunWantUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"zero", []string{"-want", "0"}, "greater than zero"},
		{"negative", []string{"-want", "-1"}, "not a plain decimal"},
		{"unit suffix", []string{"-want", "1k"}, "not a plain decimal"},
		{"decimal point", []string{"-want", "1.5"}, "not a plain decimal"},
		{"overflow", []string{"-want", "18446744073709551616"}, "does not fit in 64 bits"},
		{"empty value", []string{"-want="}, "empty value"},
		{"plus sign", []string{"-want", "+5"}, "not a plain decimal"},
		{"hex", []string{"-want", "0x10"}, "not a plain decimal"},
		{"embedded space", []string{"-want", " 5"}, "not a plain decimal"},
		{"want after positional argument", []string{"extra", "-want", "5"}, "unexpected argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if code := run(tc.args, &out, &errBuf); code != 2 {
				t.Errorf("exit = %d, want 2; stderr=%s", code, errBuf.String())
			}
			if out.Len() != 0 {
				t.Errorf("usage error wrote to stdout: %q", out.String())
			}
			if !strings.Contains(errBuf.String(), tc.want) {
				t.Errorf("stderr = %q, want substring %q", errBuf.String(), tc.want)
			}
		})
	}
}
