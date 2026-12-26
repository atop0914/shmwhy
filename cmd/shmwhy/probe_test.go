package main

import (
	"bytes"
	"strings"
	"syscall"
	"testing"

	"github.com/atop0914/shmwhy/internal/probe"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/want"
)

func fixtureSysvUnknown() want.Verdict {
	return want.Verdict{
		State:   want.Unknown,
		Reasons: []want.Reason{{Code: want.CodeShmAllSaturated, Text: "shmall 18446744073692774399 pages of 4096 bytes saturate at 2^64-1 bytes, so the room left under it cannot be computed"}},
	}
}

func fixtureFits() want.Verdict {
	return want.Verdict{State: want.Fits, Summary: "statfs avail 67108864 bytes >= the requested 4096 bytes"}
}

func fixtureBlocked() want.Verdict {
	return want.Verdict{
		State:   want.Blocked,
		Reasons: []want.Reason{{Code: want.CodeAvail, Shortfall: 1, Text: "statfs avail is 100 bytes, less than the requested 101 bytes (short by 1 byte)"}},
	}
}

func fakeSysvGranted() procfs.ProbeAttempt {
	return procfs.ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    "created and removed a System V segment of 4096 bytes (shmid 42)",
		Detail:    "shmid 42 is not listed in /proc/sysvipc/shm after IPC_RMID",
	}
}

func fakePosixGranted() procfs.ProbeAttempt {
	return procfs.ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    "wrote one page (4096 bytes) to /dev/shm/.shmwhy-probe-1-1-1 and unlinked it",
		Detail:    "the probe path /dev/shm/.shmwhy-probe-1-1-1 does not exist afterwards",
	}
}

func fakeSysvRefused() procfs.ProbeAttempt {
	return procfs.ProbeAttempt{
		Supported: true,
		Action:    "shmget(IPC_PRIVATE, 4096, IPC_CREAT|0600)",
		Err:       syscall.EINVAL,
	}
}

func fakePosixRefused() procfs.ProbeAttempt {
	return procfs.ProbeAttempt{
		Supported: true,
		Action:    "write one page (4096 bytes) to /dev/shm/.shmwhy-probe-1-1-1",
		Err:       syscall.ENOSPC,
	}
}

func fakeNoEvidence(ledger string) procfs.ProbeAttempt {
	if ledger == probe.LedgerSysV {
		return procfs.ProbeAttempt{Supported: true, Action: "shmget(IPC_PRIVATE, 4096, IPC_CREAT|0600)", Err: syscall.EPERM}
	}
	return procfs.ProbeAttempt{Supported: true, Action: "write one page (4096 bytes) to /dev/shm/.shmwhy-probe-1-1-1", Err: syscall.EACCES}
}

func fakeAttemptFor(ledger, evidence string) procfs.ProbeAttempt {
	switch evidence {
	case probe.Granted:
		if ledger == probe.LedgerSysV {
			return fakeSysvGranted()
		}
		return fakePosixGranted()
	case probe.Refused:
		if ledger == probe.LedgerSysV {
			return fakeSysvRefused()
		}
		return fakePosixRefused()
	default:
		return fakeNoEvidence(ledger)
	}
}

// wantSectionLines returns the lines of the want section (from the "want N
// bytes" header up to the next section header).
func wantSectionLines(out string) []string {
	var lines []string
	in := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "want ") {
			in = true
		} else if in && !strings.HasPrefix(line, "  ") {
			break
		}
		if in && line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func renderWantLines(t *testing.T, res want.Result, pres *probe.Result) []string {
	t.Helper()
	var b bytes.Buffer
	e := &errWriter{w: &b}
	renderWant(e, &res, pres)
	if e.err != nil {
		t.Fatalf("renderWant: %v", e.err)
	}
	var lines []string
	for _, line := range strings.Split(b.String(), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestRunProbeWithoutWantIsUsageError(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name string
		args []string
	}{
		{"bare -probe", append(f.args(), "-probe")},
		{"-probe=true", append(f.args(), "-probe=true")},
		{"-probe before other flags", []string{"-probe", "-proc", f.proc, "-sys", f.sys, "-devshm", f.devshm}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := run(tc.args, &out, &errBuf)
			if code != 2 {
				t.Errorf("exit = %d, want 2", code)
			}
			if out.Len() != 0 {
				t.Errorf("usage error wrote to stdout: %q", out.String())
			}
			if !strings.Contains(errBuf.String(), "-probe requires -want N") {
				t.Errorf("stderr = %q, want the -probe/-want requirement", errBuf.String())
			}
		})
	}
}

func TestWantFlagDefaultAddsNoEvidenceLines(t *testing.T) {
	f := newFixture(t)
	hugeSysV(t, f)
	out, code := runWant(t, f, 1000)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n--- output ---\n%s", code, out)
	}
	if strings.Contains(strings.ToLower(out), "probe") {
		t.Errorf("output without -probe must not mention probe:\n%s", out)
	}
	lines := wantSectionLines(out)
	if len(lines) != 3 {
		t.Errorf("want section has %d lines, want 3 (header, sysv, posix):\n%s", len(lines), strings.Join(lines, "\n"))
	}
	for i, prefix := range []string{"want 1000 bytes", "  sysv: fits: ", "  posix: fits: "} {
		if i < len(lines) && !strings.HasPrefix(lines[i], prefix) {
			t.Errorf("want line %d = %q, want prefix %q", i, lines[i], prefix)
		}
	}

	// Explicitly false is the default: still no probe line and same shape.
	var out2, errBuf bytes.Buffer
	args := append(f.args(), "-want", "1000", "-probe=false")
	if code2 := run(args, &out2, &errBuf); code2 != 0 {
		t.Fatalf("-probe=false exit = %d, want 0; stderr=%s", code2, errBuf.String())
	}
	if strings.Contains(strings.ToLower(out2.String()), "probe") {
		t.Errorf("-probe=false must not add probe lines:\n%s", out2.String())
	}
	if got := len(wantSectionLines(out2.String())); got != 3 {
		t.Errorf("-probe=false want section has %d lines, want 3", got)
	}
}

func TestRenderWantProbeShowsEvidenceAfterEachVerdict(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: fixtureSysvUnknown(), Posix: fixtureFits()}
	applied := probe.Apply(res, fakeSysvGranted(), fakePosixGranted())
	lines := renderWantLines(t, applied.After, &applied)
	if len(lines) != 5 {
		t.Fatalf("want section has %d lines, want 5 (header + verdict/evidence per ledger):\n%s", len(lines), strings.Join(lines, "\n"))
	}
	wantPrefixes := []string{
		"want 4096 bytes (",
		"  sysv: unknown: ",
		"  sysv probe: granted: created and removed a System V segment of 4096 bytes (shmid 42); shmid 42 is not listed in /proc/sysvipc/shm after IPC_RMID; the verdict is unchanged (unknown)",
		"  posix: fits: ",
		"  posix probe: granted: wrote one page (4096 bytes) to /dev/shm/.shmwhy-probe-1-1-1 and unlinked it; the probe path /dev/shm/.shmwhy-probe-1-1-1 does not exist afterwards; the verdict is unchanged (fits)",
	}
	for i, p := range wantPrefixes {
		if !strings.HasPrefix(lines[i], p) {
			t.Errorf("line %d = %q, want prefix %q", i, lines[i], p)
		}
	}
	if strings.Contains(lines[1], "fits") {
		t.Errorf("granted must not turn the unknown sysv verdict into fits: %q", lines[1])
	}
}

func TestRenderWantProbeRefusedPullsUnknownToBlockedAndKeepsOriginalReason(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: fixtureSysvUnknown(), Posix: fixtureFits()}
	applied := probe.Apply(res, fakeSysvRefused(), fakePosixGranted())
	if applied.After.SysV.State != want.Blocked || applied.After.Posix.State != want.Fits {
		t.Fatalf("after states = %s / %s, want blocked / fits", applied.After.SysV.State, applied.After.Posix.State)
	}
	lines := renderWantLines(t, applied.After, &applied)
	if len(lines) != 5 {
		t.Fatalf("want section has %d lines, want 5:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if !strings.HasPrefix(lines[1], "  sysv: blocked: a real probe attempt was refused: shmget(IPC_PRIVATE, 4096, IPC_CREAT|0600) failed: EINVAL (invalid argument); shmall 18446744073692774399") {
		t.Errorf("updated sysv verdict line = %q, want blocked with the refusal and the original unknown reason", lines[1])
	}
	if !strings.Contains(lines[1], "saturate at 2^64-1 bytes") {
		t.Errorf("the original unknown reason was dropped: %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "  sysv probe: refused: shmget(IPC_PRIVATE, 4096, IPC_CREAT|0600) failed: EINVAL (invalid argument); the verdict becomes blocked (was unknown)") {
		t.Errorf("sysv probe line = %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "  posix: fits: statfs avail 67108864") {
		t.Errorf("posix verdict must be untouched by the sysv refusal: %q", lines[3])
	}
	if !strings.HasPrefix(lines[4], "  posix probe: granted: ") {
		t.Errorf("posix evidence must be its own grant: %q", lines[4])
	}
}

func TestRenderWantProbeGridKeepsLedgersIndependent(t *testing.T) {
	evidenceValues := []string{probe.Granted, probe.Refused, probe.NoEvidence}
	staticCases := []struct {
		name  string
		sysv  want.Verdict
		posix want.Verdict
	}{
		{"unknown+fits", fixtureSysvUnknown(), fixtureFits()},
		{"blocked+blocked", fixtureBlocked(), fixtureBlocked()},
		{"fits+fits", fixtureFits(), fixtureFits()},
		{"fits+unknown", fixtureFits(), fixtureSysvUnknown()},
	}

	for _, sc := range staticCases {
		t.Run(sc.name, func(t *testing.T) {
			type rendered struct {
				sysvLine, sysvProbe, posixLine, posixProbe string
			}
			grid := map[[2]string]rendered{}
			for _, sv := range evidenceValues {
				for _, pv := range evidenceValues {
					res := want.Result{Bytes: 4096, SysV: sc.sysv, Posix: sc.posix}
					applied := probe.Apply(res,
						fakeAttemptFor(probe.LedgerSysV, sv),
						fakeAttemptFor(probe.LedgerPosix, pv))
					lines := renderWantLines(t, applied.After, &applied)
					if len(lines) != 5 {
						t.Fatalf("%s/%s: want section has %d lines, want 5:\n%s", sv, pv, len(lines), strings.Join(lines, "\n"))
					}
					cur := rendered{lines[1], lines[2], lines[3], lines[4]}
					if !strings.HasPrefix(cur.sysvProbe, "  sysv probe: "+sv+": ") {
						t.Errorf("%s/%s: sysv probe line = %q, want evidence %q", sv, pv, cur.sysvProbe, sv)
					}
					if !strings.HasPrefix(cur.posixProbe, "  posix probe: "+pv+": ") {
						t.Errorf("%s/%s: posix probe line = %q, want evidence %q", sv, pv, cur.posixProbe, pv)
					}
					grid[[2]string{sv, pv}] = cur
				}
			}
			// Each ledger's verdict and evidence depend only on its own
			// static verdict and its own attempt, never on the other ledger.
			for _, sv := range evidenceValues {
				var base rendered
				for i, pv := range evidenceValues {
					cur := grid[[2]string{sv, pv}]
					if i == 0 {
						base = cur
						continue
					}
					if cur.sysvLine != base.sysvLine || cur.sysvProbe != base.sysvProbe {
						t.Errorf("sysv output changed when only the posix evidence changed (%s):\n%s\nvs\n%s",
							pv, cur.sysvLine, base.sysvLine)
					}
				}
			}
			for _, pv := range evidenceValues {
				var base rendered
				for i, sv := range evidenceValues {
					cur := grid[[2]string{sv, pv}]
					if i == 0 {
						base = cur
						continue
					}
					if cur.posixLine != base.posixLine || cur.posixProbe != base.posixProbe {
						t.Errorf("posix output changed when only the sysv evidence changed (%s):\n%s\nvs\n%s",
							sv, cur.posixLine, base.posixLine)
					}
				}
			}
			// Direction of movement per ledger, for every combination.
			for _, sv := range evidenceValues {
				for _, pv := range evidenceValues {
					cur := grid[[2]string{sv, pv}]
					checkLedgerMove(t, "sysv", sc.sysv.State, sv, cur.sysvLine, cur.sysvProbe)
					checkLedgerMove(t, "posix", sc.posix.State, pv, cur.posixLine, cur.posixProbe)
				}
			}
		})
	}
}

// checkLedgerMove asserts the one-way rule on rendered text: granted and
// no-evidence leave the verdict state untouched; a refusal turns fits or
// unknown into blocked and leaves blocked blocked.
func checkLedgerMove(t *testing.T, ledger, before, evidence, verdictLine, probeLine string) {
	t.Helper()
	const prefix = "  "
	rest := strings.TrimPrefix(verdictLine, prefix+ledger+": ")
	got := rest
	if i := strings.IndexByte(rest, ':'); i >= 0 {
		got = rest[:i]
	}
	switch evidence {
	case probe.Granted, probe.NoEvidence:
		if got != before {
			t.Errorf("%s %s changed a %s verdict to %s: %q", ledger, evidence, before, got, verdictLine)
		}
		if evidence == probe.Granted && before != want.Fits && got == want.Fits {
			t.Errorf("%s granted turned %s into fits", ledger, before)
		}
	case probe.Refused:
		if before == want.Fits || before == want.Unknown {
			if got != want.Blocked {
				t.Errorf("%s refused must pull %s to blocked, got %s: %q", ledger, before, got, verdictLine)
			}
		} else if got != before {
			t.Errorf("%s refused changed a blocked verdict to %s", ledger, got)
		}
		if got == want.Fits {
			t.Errorf("%s refused produced fits: %q", ledger, verdictLine)
		}
	}
	if !strings.HasPrefix(probeLine, "  "+ledger+" probe: "+evidence+": ") {
		t.Errorf("%s probe line = %q, want evidence %s", ledger, probeLine, evidence)
	}
}

func TestRenderWantProbeRefusedOnFitsBlocksBoth(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: fixtureFits(), Posix: fixtureFits()}
	applied := probe.Apply(res, fakeSysvRefused(), fakePosixRefused())
	if applied.After.ExitCode() != 1 {
		t.Errorf("ExitCode = %d, want 1 when a refusal blocks both ledgers", applied.After.ExitCode())
	}
	lines := renderWantLines(t, applied.After, &applied)
	for _, i := range []int{1, 3} {
		if !strings.HasPrefix(lines[i], "  sysv: blocked: ") && !strings.HasPrefix(lines[i], "  posix: blocked: ") {
			t.Errorf("line %d = %q, want a blocked verdict", i, lines[i])
		}
		if strings.Contains(lines[i], "fits:") || strings.Contains(lines[i], "fits ") {
			t.Errorf("line %d still claims fits: %q", i, lines[i])
		}
	}
}

func TestRenderWantProbeCleanupProblemIsNoEvidenceAndGoesToIncomplete(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: fixtureSysvUnknown(), Posix: fixtureFits()}
	sysvProblem := procfs.ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    "created and removed a System V segment of 4096 bytes (shmid 42)",
		Problem:   "shmid 42 is still listed in /proc/sysvipc/shm after IPC_RMID",
	}
	posixProblem := procfs.ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    "wrote one page (4096 bytes) to /dev/shm/.shmwhy-probe-1-1-1 and unlinked it",
		Problem:   "/dev/shm/.shmwhy-probe-1-1-1 still exists after cleanup",
	}
	applied := probe.Apply(res, sysvProblem, posixProblem)
	if !applied.HasProblem() {
		t.Fatal("HasProblem = false, want true")
	}
	if applied.After.SysV.State != want.Unknown || applied.After.Posix.State != want.Fits {
		t.Fatalf("cleanup failures changed a verdict: %s / %s", applied.After.SysV.State, applied.After.Posix.State)
	}
	lines := renderWantLines(t, applied.After, &applied)
	if !hasPrefixesInOrder(lines[1:], []string{
		"  sysv: unknown: ",
		"  sysv probe: no-evidence: created and removed a System V segment of 4096 bytes (shmid 42); cleanup or verification failed: shmid 42 is still listed in /proc/sysvipc/shm after IPC_RMID; the verdict is unchanged (unknown)",
		"  posix: fits: ",
		"  posix probe: no-evidence: wrote one page (4096 bytes) to /dev/shm/.shmwhy-probe-1-1-1 and unlinked it; cleanup or verification failed: /dev/shm/.shmwhy-probe-1-1-1 still exists after cleanup; the verdict is unchanged (fits)",
	}) {
		t.Errorf("probe evidence lines are wrong:\n%s", strings.Join(lines, "\n"))
	}
	if applied.SysV.Evidence != probe.NoEvidence || applied.Posix.Evidence != probe.NoEvidence {
		t.Errorf("evidence = %q/%q, want no-evidence for both cleanup failures", applied.SysV.Evidence, applied.Posix.Evidence)
	}

	var b bytes.Buffer
	e := &errWriter{w: &b}
	renderProblems(e, applied.Problems())
	if e.err != nil {
		t.Fatalf("renderProblems: %v", e.err)
	}
	got := b.String()
	wantProblems := "incomplete\n" +
		"  - probe (sysv): shmid 42 is still listed in /proc/sysvipc/shm after IPC_RMID\n" +
		"  - probe (posix): /dev/shm/.shmwhy-probe-1-1-1 still exists after cleanup\n"
	if got != wantProblems {
		t.Errorf("incomplete section = %q, want %q", got, wantProblems)
	}
}

func hasPrefixesInOrder(lines []string, prefixes []string) bool {
	if len(lines) < len(prefixes) {
		return false
	}
	for i, p := range prefixes {
		if !strings.HasPrefix(lines[i], p) {
			return false
		}
	}
	return true
}
