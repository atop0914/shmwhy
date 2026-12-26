//go:build linux

package main

import (
	"bytes"
	"math"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atop0914/shmwhy/internal/sysvipc"
	"github.com/atop0914/shmwhy/internal/want"
)

type realShmSnap struct {
	segments int
	bytes    uint64
	ids      map[int]bool
}

func realShmSnapshot(t *testing.T) realShmSnap {
	t.Helper()
	data, err := os.ReadFile("/proc/sysvipc/shm")
	if err != nil {
		t.Fatalf("read /proc/sysvipc/shm: %v", err)
	}
	segs, err := sysvipc.ParseShmTable(data)
	if err != nil {
		t.Fatalf("parse /proc/sysvipc/shm: %v", err)
	}
	snap := realShmSnap{segments: len(segs), ids: map[int]bool{}}
	for _, s := range segs {
		snap.bytes += s.Size
		snap.ids[s.ShmID] = true
	}
	return snap
}

// waitRealShmRestored waits for the live table to return to the baseline.
// Other test binaries in this module can create and remove a segment at the
// same moment, so a snapshot that moved is re-read; the probe's own shmid
// must never be listed in any snapshot.
func waitRealShmRestored(t *testing.T, before realShmSnap, probeID int) {
	t.Helper()
	for attempt := 0; attempt < 100; attempt++ {
		cur := realShmSnapshot(t)
		if probeID >= 0 && cur.ids[probeID] {
			t.Fatalf("probe shmid %d is still listed in /proc/sysvipc/shm after cleanup", probeID)
		}
		if cur.segments == before.segments && cur.bytes == before.bytes {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("System V table did not return to its baseline (%d segments, %d bytes) after the probe",
		before.segments, before.bytes)
}

func listDevShm(t *testing.T) []string {
	t.Helper()
	ents, err := os.ReadDir("/dev/shm")
	if err != nil {
		t.Fatalf("read /dev/shm: %v", err)
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func probeResidue(names []string) []string {
	var out []string
	for _, n := range names {
		if strings.HasPrefix(n, ".shmwhy-probe-") {
			out = append(out, n)
		}
	}
	return out
}

func realVerdictState(t *testing.T, out, prefix string) string {
	t.Helper()
	line := wantLine(t, out, prefix)
	rest := strings.TrimPrefix(line, prefix)
	if i := strings.IndexByte(rest, ':'); i >= 0 {
		return rest[:i]
	}
	t.Fatalf("no verdict state in %q", line)
	return ""
}

var probeShmIDRE = regexp.MustCompile(`\(shmid (\d+)\)`)

// TestRealProbeGrantedNeverChangesVerdictAndLeavesNoTrace runs -want 4096
// -probe against the live kernel and /dev/shm. On this container shmall
// saturates, so the static System V verdict is unknown; after a real granted
// shmget it must still be unknown (never fits). Both probes must clean up
// verifiably: the probe shmid is absent from /proc/sysvipc/shm, the table
// returns to its baseline, and /dev/shm has no .shmwhy-probe- file left.
func TestRealProbeGrantedNeverChangesVerdictAndLeavesNoTrace(t *testing.T) {
	staticOut, _ := wantReport(t, 4096)
	if strings.Contains(strings.ToLower(staticOut), "probe") {
		t.Errorf("output without -probe must not mention probe:\n%s", staticOut)
	}
	beforeState := realVerdictState(t, staticOut, "  sysv: ")
	beforePosix := realVerdictState(t, staticOut, "  posix: ")
	before := realShmSnapshot(t)
	devBefore := listDevShm(t)
	if residue := probeResidue(devBefore); len(residue) > 0 {
		t.Fatalf("pre-existing probe residue in /dev/shm: %v", residue)
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"-want", "4096", "-probe"}, &out, &errBuf)
	if code == 2 {
		t.Fatalf("unexpected usage error: %s", errBuf.String())
	}
	o := out.String()
	if code != 0 && code != 1 && code != 3 {
		t.Fatalf("exit = %d, want 0/1/3\n--- output ---\n%s", code, o)
	}

	sysvLine := wantLine(t, o, "  sysv: ")
	afterState := realVerdictState(t, o, "  sysv: ")
	if afterState != beforeState {
		t.Errorf("a granted probe changed the sysv verdict from %s to %s: %q", beforeState, afterState, sysvLine)
	}
	if beforeState == want.Unknown && (afterState == want.Fits || strings.Contains(sysvLine, "fits")) {
		t.Errorf("saturated shmall stays unknown after a grant, never fits: %q", sysvLine)
	}

	sysvProbe := wantLine(t, o, "  sysv probe: ")
	if !strings.HasPrefix(sysvProbe, "  sysv probe: granted: created and removed a System V segment of 4096 bytes (shmid ") {
		t.Fatalf("sysv probe line = %q, want a verified grant", sysvProbe)
	}
	if !strings.Contains(sysvProbe, "is not listed in /proc/sysvipc/shm after IPC_RMID") {
		t.Errorf("sysv probe line lacks the cleanup verification: %q", sysvProbe)
	}
	if !strings.Contains(sysvProbe, "the verdict is unchanged ("+beforeState+")") {
		t.Errorf("sysv probe line must say the verdict is unchanged (%s): %q", beforeState, sysvProbe)
	}
	m := probeShmIDRE.FindStringSubmatch(sysvProbe)
	if m == nil {
		t.Fatalf("no shmid in %q", sysvProbe)
	}
	shmid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("shmid %q: %v", m[1], err)
	}
	if before.ids[shmid] {
		t.Fatalf("probe shmid %d already existed before the probe", shmid)
	}
	waitRealShmRestored(t, before, shmid)

	posixLine := wantLine(t, o, "  posix: ")
	afterPosix := realVerdictState(t, o, "  posix: ")
	if afterPosix != beforePosix {
		t.Errorf("a granted probe changed the posix verdict from %s to %s: %q", beforePosix, afterPosix, posixLine)
	}
	posixProbe := wantLine(t, o, "  posix probe: ")
	if !strings.HasPrefix(posixProbe, "  posix probe: granted: wrote one page (") {
		t.Fatalf("posix probe line = %q, want a one-page grant", posixProbe)
	}
	if !strings.Contains(posixProbe, "and unlinked it") || !strings.Contains(posixProbe, "does not exist afterwards") {
		t.Errorf("posix probe line lacks unlink verification: %q", posixProbe)
	}
	if !strings.Contains(posixProbe, "the verdict is unchanged ("+beforePosix+")") {
		t.Errorf("posix probe line must say the verdict is unchanged (%s): %q", beforePosix, posixProbe)
	}
	devAfter := listDevShm(t)
	if residue := probeResidue(devAfter); len(residue) > 0 {
		t.Errorf("probe left files in /dev/shm: %v", residue)
	}
	if !reflect.DeepEqual(devAfter, devBefore) {
		t.Errorf("/dev/shm listing changed across a probed run:\n before %v\n after  %v", devBefore, devAfter)
	}

	if beforeState == want.Unknown || beforePosix == want.Unknown {
		if code != 3 {
			t.Errorf("exit = %d, want 3 while a verdict is unknown", code)
		}
	}
	if beforeState == want.Fits && beforePosix == want.Fits && code == 1 {
		t.Errorf("exit = 1 while both verdicts fit")
	}
	t.Logf("live granted probe: sysv=%s posix=%s shmid=%d exit=%d", beforeState, beforePosix, shmid, code)
}

// TestRealProbeRefusedAboveShmmaxLeavesBlockedAndGrantNeverUpgradesBlocked
// asks for 2^64-1 bytes. The static System V verdict is certainly blocked
// (shmmax is smaller) and the real shmget must be refused with EINVAL, while
// the one-page /dev/shm probe is granted: that grant must never turn the
// blocked POSIX verdict into fits.
func TestRealProbeRefusedAboveShmmaxLeavesBlockedAndGrantNeverUpgradesBlocked(t *testing.T) {
	raw, err := os.ReadFile("/proc/sys/kernel/shmmax")
	if err != nil {
		t.Fatalf("read /proc/sys/kernel/shmmax: %v", err)
	}
	shmmax, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		t.Fatalf("parse shmmax %q: %v", raw, err)
	}
	if shmmax == math.MaxUint64 {
		t.Fatalf("live shmmax is 2^64-1; a 64-bit request cannot exceed it")
	}
	const n = ^uint64(0)
	staticOut, _ := wantReport(t, n)
	staticSysvLine := wantLine(t, staticOut, "  sysv: ")
	staticPosixLine := wantLine(t, staticOut, "  posix: ")
	if !strings.HasPrefix(staticSysvLine, "  sysv: blocked: ") {
		t.Fatalf("static sysv verdict for 2^64-1 bytes = %q, want blocked by shmmax", staticSysvLine)
	}
	if !strings.HasPrefix(staticPosixLine, "  posix: blocked: ") {
		t.Fatalf("static posix verdict for 2^64-1 bytes = %q, want blocked", staticPosixLine)
	}

	before := realShmSnapshot(t)
	devBefore := listDevShm(t)
	var out, errBuf bytes.Buffer
	code := run([]string{"-want", strconv.FormatUint(n, 10), "-probe"}, &out, &errBuf)
	if code != 1 && code != 3 {
		t.Fatalf("exit = %d, want 1 or 3; stderr=%s\n--- output ---\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()

	sysvProbe := wantLine(t, o, "  sysv probe: ")
	if !strings.HasPrefix(sysvProbe, "  sysv probe: refused: shmget(IPC_PRIVATE, 18446744073709551615, IPC_CREAT|0600) failed: EINVAL (invalid argument)") {
		t.Fatalf("sysv probe line = %q, want an EINVAL refusal", sysvProbe)
	}
	if !strings.Contains(sysvProbe, "the verdict was already blocked and stays blocked") {
		t.Errorf("sysv probe line = %q, want the already-blocked effect", sysvProbe)
	}
	sysvLine := wantLine(t, o, "  sysv: ")
	if !strings.HasPrefix(sysvLine, "  sysv: blocked: ") {
		t.Errorf("sysv verdict after a refused probe = %q, want blocked", sysvLine)
	}
	if strings.Contains(sysvLine, "fits") || strings.Contains(sysvLine, "unknown") {
		t.Errorf("a refused probe must leave the verdict blocked: %q", sysvLine)
	}
	if sysvLine != staticSysvLine {
		t.Errorf("sysv verdict moved across the refused probe:\n before %q\n after  %q", staticSysvLine, sysvLine)
	}

	posixProbe := wantLine(t, o, "  posix probe: ")
	if !strings.HasPrefix(posixProbe, "  posix probe: granted: wrote one page (") {
		t.Fatalf("posix probe line = %q, want granted (one page is writable in /dev/shm)", posixProbe)
	}
	if !strings.Contains(posixProbe, "never makes a verdict more optimistic") {
		t.Errorf("posix probe line must say a grant never upgrades a verdict: %q", posixProbe)
	}
	posixLine := wantLine(t, o, "  posix: ")
	if !strings.HasPrefix(posixLine, "  posix: blocked: ") {
		t.Errorf("posix verdict after a granted one-page probe = %q, want blocked unchanged", posixLine)
	}
	if strings.Contains(posixLine, "fits") {
		t.Errorf("a granted probe turned the blocked posix verdict into fits: %q", posixLine)
	}

	waitRealShmRestored(t, before, -1)
	devAfter := listDevShm(t)
	if residue := probeResidue(devAfter); len(residue) > 0 {
		t.Errorf("probe left files in /dev/shm: %v", residue)
	}
	if !reflect.DeepEqual(devAfter, devBefore) {
		t.Errorf("/dev/shm listing changed across a refused probe:\n before %v\n after  %v", devBefore, devAfter)
	}
	t.Logf("live refused probe: exit=%d", code)
}
