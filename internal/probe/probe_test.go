package probe

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/want"
)

func fitsVerdict() want.Verdict {
	return want.Verdict{State: want.Fits, Summary: "everything has room", Note: "size= note"}
}

func blockedVerdict() want.Verdict {
	return want.Verdict{
		State:   want.Blocked,
		Reasons: []want.Reason{{Code: want.CodeAvail, Shortfall: 7, Text: "static blocked reason"}},
		Note:    "size= note",
	}
}

func unknownVerdict() want.Verdict {
	return want.Verdict{
		State:   want.Unknown,
		Reasons: []want.Reason{{Code: want.CodeShmAllSaturated, Text: "static unknown reason"}},
		Note:    "size= note",
	}
}

func grantedAttempt() procfs.ProbeAttempt {
	return procfs.ProbeAttempt{
		Supported: true,
		Allocated: true,
		Action:    "created and removed a probe object",
		Detail:    "the probe object is gone afterwards",
	}
}

func failedAttempt(err error) procfs.ProbeAttempt {
	return procfs.ProbeAttempt{Supported: true, Action: "attempt the probe action", Err: err}
}

func TestGrantedNeverChangesVerdict(t *testing.T) {
	verdicts := []struct {
		name string
		v    want.Verdict
	}{
		{"fits", fitsVerdict()},
		{"blocked", blockedVerdict()},
		{"unknown", unknownVerdict()},
	}
	for _, tc := range verdicts {
		for _, ledger := range []string{LedgerSysV, LedgerPosix} {
			t.Run(tc.name+"/"+ledger, func(t *testing.T) {
				res := want.Result{Bytes: 4096, SysV: tc.v, Posix: tc.v}
				var out Result
				if ledger == LedgerSysV {
					out = Apply(res, grantedAttempt(), failedAttempt(syscall.EPERM))
				} else {
					out = Apply(res, failedAttempt(syscall.EPERM), grantedAttempt())
				}
				if !reflect.DeepEqual(out.Before, res) {
					t.Errorf("Before = %+v, want the static result unchanged", out.Before)
				}
				gotOutcome := out.SysV
				if ledger == LedgerPosix {
					gotOutcome = out.Posix
				}
				if gotOutcome.Evidence != Granted {
					t.Fatalf("evidence = %q, want granted", gotOutcome.Evidence)
				}
				if !strings.HasPrefix(gotOutcome.Line(), "granted: ") {
					t.Errorf("line = %q, want a granted prefix", gotOutcome.Line())
				}
				if !strings.Contains(gotOutcome.Line(), "never makes a verdict more optimistic") {
					t.Errorf("granted line should explain why the verdict did not move: %q", gotOutcome.Line())
				}
				if out.After.SysV.State != tc.v.State || out.After.Posix.State != tc.v.State {
					t.Errorf("granted changed a verdict: sysv %q posix %q, want both %q",
						out.After.SysV.State, out.After.Posix.State, tc.v.State)
				}
				// Reverse: a grant on a non-fits verdict must not produce fits.
				if tc.v.State != want.Fits {
					if out.After.SysV.State == want.Fits || out.After.Posix.State == want.Fits {
						t.Errorf("granted turned a %s verdict into fits", tc.v.State)
					}
				}
			})
		}
	}
}

func TestNoEvidenceNeverChangesVerdict(t *testing.T) {
	attempts := []struct {
		name string
		a    procfs.ProbeAttempt
		line string
	}{
		{"eperm", failedAttempt(syscall.EPERM), "no-evidence: attempt the probe action failed with EPERM (operation not permitted)"},
		{"unsupported", procfs.ProbeAttempt{Action: "System V probe", Why: "probing the kernel is only implemented on Linux"}, "no-evidence: System V probe: probing the kernel is only implemented on Linux"},
		{"cleanup", procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "created a probe object", Problem: "still listed after removal"}, "no-evidence: created a probe object; cleanup or verification failed: still listed after removal"},
	}
	for _, at := range attempts {
		for _, v := range []want.Verdict{fitsVerdict(), blockedVerdict(), unknownVerdict()} {
			t.Run(at.name+"/"+v.State, func(t *testing.T) {
				res := want.Result{Bytes: 4096, SysV: v, Posix: v}
				out := Apply(res, at.a, at.a)
				if out.SysV.Evidence != NoEvidence || out.Posix.Evidence != NoEvidence {
					t.Fatalf("evidence = %q/%q, want no-evidence", out.SysV.Evidence, out.Posix.Evidence)
				}
				if !reflect.DeepEqual(out.After.SysV, v) || !reflect.DeepEqual(out.After.Posix, v) {
					t.Errorf("no-evidence changed the verdict: got %+v / %+v, want %+v",
						out.After.SysV, out.After.Posix, v)
				}
				if !strings.HasPrefix(out.SysV.Line(), at.line) {
					t.Errorf("line = %q, want prefix %q", out.SysV.Line(), at.line)
				}
				if !strings.Contains(out.SysV.Line(), fmt.Sprintf("the verdict is unchanged (%s)", v.State)) {
					t.Errorf("line must say the verdict is unchanged: %q", out.SysV.Line())
				}
			})
		}
	}
}

func TestRefusedOnlyPullsVerdictToBlocked(t *testing.T) {
	t.Run("fits becomes blocked", func(t *testing.T) {
		res := want.Result{Bytes: 4096, SysV: fitsVerdict(), Posix: fitsVerdict()}
		out := Apply(res, failedAttempt(syscall.EINVAL), failedAttempt(syscall.ENOSPC))
		if out.SysV.Evidence != Refused || out.Posix.Evidence != Refused {
			t.Fatalf("evidence = %q/%q, want refused", out.SysV.Evidence, out.Posix.Evidence)
		}
		for _, v := range []want.Verdict{out.After.SysV, out.After.Posix} {
			if v.State != want.Blocked {
				t.Fatalf("state = %q, want blocked", v.State)
			}
			if len(v.Reasons) != 1 || v.Reasons[0].Code != CodeProbeRefused {
				t.Errorf("reasons = %+v, want one probe-refused reason", v.Reasons)
			}
		}
		if !strings.Contains(out.After.SysV.Describe(), "a real probe attempt was refused: attempt the probe action failed: EINVAL") {
			t.Errorf("blocked sysv verdict lacks the refusal: %q", out.After.SysV.Describe())
		}
		if !strings.HasPrefix(out.SysV.Line(), "refused: attempt the probe action failed: EINVAL (invalid argument); ") {
			t.Errorf("refused line = %q", out.SysV.Line())
		}
		if !strings.Contains(out.SysV.Effect, "becomes blocked (was fits)") {
			t.Errorf("effect = %q, want becomes blocked (was fits)", out.SysV.Effect)
		}
		if out.After.ExitCode() != 1 {
			t.Errorf("ExitCode = %d, want 1", out.After.ExitCode())
		}
		if out.SysV.Line() == out.Posix.Line() {
			t.Errorf("the two ledgers' evidence lines must name their own refusal: %q", out.SysV.Line())
		}
	})

	t.Run("unknown becomes blocked and keeps its reasons", func(t *testing.T) {
		res := want.Result{Bytes: 4096, SysV: unknownVerdict(), Posix: unknownVerdict()}
		out := Apply(res, failedAttempt(syscall.ENOSPC), failedAttempt(syscall.EDQUOT))
		for _, v := range []want.Verdict{out.After.SysV, out.After.Posix} {
			if v.State != want.Blocked {
				t.Fatalf("state = %q, want blocked", v.State)
			}
			if len(v.Reasons) != 2 {
				t.Fatalf("reasons = %+v, want the probe refusal and the original unknown reason", v.Reasons)
			}
			if v.Reasons[0].Code != CodeProbeRefused {
				t.Errorf("first reason = %+v, want probe-refused first", v.Reasons[0])
			}
			if v.Reasons[1].Code != want.CodeShmAllSaturated || v.Reasons[1].Text != "static unknown reason" {
				t.Errorf("original unknown reason was lost: %+v", v.Reasons[1])
			}
			if v.Note != "size= note" {
				t.Errorf("note = %q, want the original note preserved", v.Note)
			}
			if v.Summary != "" {
				t.Errorf("blocked verdict must not keep a fits summary: %q", v.Summary)
			}
		}
		if !strings.Contains(out.SysV.Effect, "becomes blocked (was unknown)") {
			t.Errorf("effect = %q, want becomes blocked (was unknown)", out.SysV.Effect)
		}
		if !strings.HasPrefix(out.After.SysV.Describe(), "blocked: a real probe attempt was refused: ") {
			t.Errorf("verdict = %q", out.After.SysV.Describe())
		}
		if strings.Contains(out.After.SysV.Describe(), "fits") {
			t.Errorf("a refused unknown must never describe itself as fits: %q", out.After.SysV.Describe())
		}
		t.Logf("unknown -> blocked: %s", out.After.SysV.Describe())
	})

	t.Run("blocked stays blocked", func(t *testing.T) {
		res := want.Result{Bytes: 4096, SysV: blockedVerdict(), Posix: blockedVerdict()}
		out := Apply(res, failedAttempt(syscall.EINVAL), failedAttempt(syscall.ENOSPC))
		if !reflect.DeepEqual(out.After, res) {
			t.Errorf("blocked verdict changed: got %+v, want %+v", out.After, res)
		}
		if out.SysV.Effect != "the verdict was already blocked and stays blocked" {
			t.Errorf("effect = %q, want already blocked", out.SysV.Effect)
		}
		if out.After.SysV.State == want.Fits || out.After.Posix.State == want.Fits {
			t.Errorf("a refusal turned blocked into fits")
		}
	})
}

func TestRefusedDoesNotCrossLedgers(t *testing.T) {
	t.Run("sysv refusal leaves posix untouched", func(t *testing.T) {
		res := want.Result{Bytes: 4096, SysV: unknownVerdict(), Posix: fitsVerdict()}
		out := Apply(res, failedAttempt(syscall.EINVAL), grantedAttempt())
		if out.After.SysV.State != want.Blocked {
			t.Fatalf("sysv state = %q, want blocked", out.After.SysV.State)
		}
		if !reflect.DeepEqual(out.After.Posix, res.Posix) {
			t.Errorf("posix verdict moved by the sysv refusal: got %+v, want %+v", out.After.Posix, res.Posix)
		}
		if out.Posix.Evidence != Granted {
			t.Errorf("posix evidence = %q, want granted", out.Posix.Evidence)
		}
		if strings.Contains(out.Posix.Line(), "EINVAL") || strings.Contains(out.Posix.Line(), "refused") {
			t.Errorf("posix evidence line leaked the sysv refusal: %q", out.Posix.Line())
		}
	})
	t.Run("posix refusal leaves sysv untouched", func(t *testing.T) {
		res := want.Result{Bytes: 4096, SysV: fitsVerdict(), Posix: unknownVerdict()}
		out := Apply(res, grantedAttempt(), failedAttempt(syscall.ENOSPC))
		if out.After.Posix.State != want.Blocked {
			t.Fatalf("posix state = %q, want blocked", out.After.Posix.State)
		}
		if !reflect.DeepEqual(out.After.SysV, res.SysV) {
			t.Errorf("sysv verdict moved by the posix refusal: got %+v, want %+v", out.After.SysV, res.SysV)
		}
		if out.SysV.Evidence != Granted {
			t.Errorf("sysv evidence = %q, want granted", out.SysV.Evidence)
		}
		if strings.Contains(out.SysV.Line(), "ENOSPC") || strings.Contains(out.SysV.Line(), "refused") {
			t.Errorf("sysv evidence line leaked the posix refusal: %q", out.SysV.Line())
		}
	})
}

func TestClassificationTable(t *testing.T) {
	type row struct {
		name string
		err  error
		want string // evidence on the ledger under test
	}
	wrappedENOSPC := fmt.Errorf("wrap: %w", syscall.ENOSPC)
	sysvRows := []row{
		{"ENOSPC", syscall.ENOSPC, Refused},
		{"EINVAL", syscall.EINVAL, Refused},
		{"wrapped ENOSPC", wrappedENOSPC, Refused},
		{"EPERM", syscall.EPERM, NoEvidence},
		{"EACCES", syscall.EACCES, NoEvidence},
		{"ENOMEM", syscall.ENOMEM, NoEvidence},
		{"ENOSYS", syscall.ENOSYS, NoEvidence},
		{"EMFILE", syscall.EMFILE, NoEvidence},
		{"EDQUOT", syscall.EDQUOT, NoEvidence},
		{"EFBIG", syscall.EFBIG, NoEvidence},
		{"short write", io.ErrShortWrite, NoEvidence},
		{"plain error", errors.New("boom"), NoEvidence},
	}
	posixRows := []row{
		{"ENOSPC", syscall.ENOSPC, Refused},
		{"EDQUOT", syscall.EDQUOT, Refused},
		{"EFBIG", syscall.EFBIG, Refused},
		{"short write", io.ErrShortWrite, Refused},
		{"wrapped short write", fmt.Errorf("write: %w", io.ErrShortWrite), Refused},
		{"EINVAL", syscall.EINVAL, NoEvidence},
		{"EPERM", syscall.EPERM, NoEvidence},
		{"EACCES", syscall.EACCES, NoEvidence},
		{"ENOMEM", syscall.ENOMEM, NoEvidence},
		{"ENOSYS", syscall.ENOSYS, NoEvidence},
		{"EMFILE", syscall.EMFILE, NoEvidence},
		{"plain error", errors.New("boom"), NoEvidence},
	}

	res := want.Result{Bytes: 4096, SysV: unknownVerdict(), Posix: unknownVerdict()}
	for _, r := range sysvRows {
		t.Run("sysv/"+r.name, func(t *testing.T) {
			out := Apply(res, failedAttempt(r.err), grantedAttempt())
			if out.SysV.Evidence != r.want {
				t.Errorf("evidence = %q, want %q; line=%q", out.SysV.Evidence, r.want, out.SysV.Line())
			}
			if r.want == Refused && out.After.SysV.State != want.Blocked {
				t.Errorf("refused did not block: %q", out.After.SysV.State)
			}
			if r.want == NoEvidence && out.After.SysV.State != want.Unknown {
				t.Errorf("no-evidence moved the verdict: %q", out.After.SysV.State)
			}
			if got := out.Posix.Evidence; got != Granted {
				t.Errorf("posix evidence = %q, want granted (untouched)", got)
			}
		})
	}
	for _, r := range posixRows {
		t.Run("posix/"+r.name, func(t *testing.T) {
			out := Apply(res, grantedAttempt(), failedAttempt(r.err))
			if out.Posix.Evidence != r.want {
				t.Errorf("evidence = %q, want %q; line=%q", out.Posix.Evidence, r.want, out.Posix.Line())
			}
			if r.want == Refused && out.After.Posix.State != want.Blocked {
				t.Errorf("refused did not block: %q", out.After.Posix.State)
			}
			if r.want == NoEvidence && out.After.Posix.State != want.Unknown {
				t.Errorf("no-evidence moved the verdict: %q", out.After.Posix.State)
			}
			if got := out.SysV.Evidence; got != Granted {
				t.Errorf("sysv evidence = %q, want granted (untouched)", got)
			}
		})
	}
}

func TestEvidenceLinesAreDistinct(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: unknownVerdict(), Posix: fitsVerdict()}
	granted := Apply(res, grantedAttempt(), grantedAttempt()).SysV.Line()
	refused := Apply(res, failedAttempt(syscall.EINVAL), grantedAttempt()).SysV.Line()
	noEvidence := Apply(res, failedAttempt(syscall.EPERM), grantedAttempt()).SysV.Line()
	unsupported := Apply(res, procfs.ProbeAttempt{Action: "System V probe", Why: "only on Linux"}, grantedAttempt()).SysV.Line()

	if !strings.HasPrefix(granted, "granted: ") {
		t.Errorf("granted line = %q", granted)
	}
	if !strings.HasPrefix(refused, "refused: ") || !strings.Contains(refused, "EINVAL (invalid argument)") {
		t.Errorf("refused line = %q, want prefix and errno name", refused)
	}
	if !strings.HasPrefix(noEvidence, "no-evidence: ") || !strings.Contains(noEvidence, "EPERM") {
		t.Errorf("no-evidence line = %q, want prefix and errno name", noEvidence)
	}
	if !strings.HasPrefix(unsupported, "no-evidence: ") || !strings.Contains(unsupported, "only on Linux") {
		t.Errorf("unsupported line = %q", unsupported)
	}
	seen := map[string]string{
		"granted":     strings.SplitN(granted, ":", 2)[0],
		"refused":     strings.SplitN(refused, ":", 2)[0],
		"no-evidence": strings.SplitN(noEvidence, ":", 2)[0],
	}
	if seen["granted"] == seen["refused"] || seen["granted"] == seen["no-evidence"] || seen["refused"] == seen["no-evidence"] {
		t.Errorf("evidence prefixes collapsed: %v", seen)
	}
	if strings.HasPrefix(noEvidence, "granted:") || strings.HasPrefix(noEvidence, "refused:") {
		t.Errorf("no-evidence rendered as another value: %q", noEvidence)
	}
	if refused == noEvidence || granted == noEvidence {
		t.Errorf("evidence lines are not distinct: %q", noEvidence)
	}
}

func TestCleanupProblemOutranksGrantAndRefusal(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: unknownVerdict(), Posix: fitsVerdict()}

	t.Run("granted attempt with problem is no-evidence", func(t *testing.T) {
		a := procfs.ProbeAttempt{
			Supported: true,
			Allocated: true,
			Action:    "created a probe object",
			Problem:   "shmid 9 is still listed after IPC_RMID",
		}
		out := Apply(res, a, grantedAttempt())
		if out.SysV.Evidence != NoEvidence {
			t.Fatalf("evidence = %q, want no-evidence", out.SysV.Evidence)
		}
		if out.SysV.Problem != a.Problem {
			t.Errorf("problem = %q, want %q", out.SysV.Problem, a.Problem)
		}
		if !out.HasProblem() {
			t.Errorf("HasProblem = false, want true")
		}
		if got := out.Problems(); len(got) != 1 || got[0] != "probe (sysv): "+a.Problem {
			t.Errorf("Problems = %v", got)
		}
		if !reflect.DeepEqual(out.After.SysV, res.SysV) {
			t.Errorf("a failed cleanup changed the sysv verdict: got %+v, want %+v", out.After.SysV, res.SysV)
		}
		if strings.Contains(out.SysV.Line(), "granted") {
			t.Errorf("a failed cleanup must not print as granted: %q", out.SysV.Line())
		}
	})

	t.Run("refused attempt with problem is not accepted as refusal evidence", func(t *testing.T) {
		a := procfs.ProbeAttempt{
			Supported: true,
			Action:    "write one page",
			Err:       syscall.ENOSPC,
			Problem:   "/dev/shm/.shmwhy-probe-1 still exists after cleanup",
		}
		out := Apply(res, grantedAttempt(), a)
		if out.Posix.Evidence != NoEvidence {
			t.Fatalf("evidence = %q, want no-evidence when cleanup failed", out.Posix.Evidence)
		}
		if !reflect.DeepEqual(out.After.Posix, res.Posix) {
			t.Errorf("cleanup failure must not change the verdict: got %+v, want %+v", out.After.Posix, res.Posix)
		}
		if !out.HasProblem() {
			t.Errorf("HasProblem = false, want true")
		}
		if got := out.Problems(); len(got) != 1 || !strings.HasPrefix(got[0], "probe (posix): ") {
			t.Errorf("Problems = %v", got)
		}
	})

	t.Run("both problems listed in ledger order", func(t *testing.T) {
		a := procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "sysv probe", Problem: "sysv problem"}
		b := procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "posix probe", Problem: "posix problem"}
		out := Apply(res, a, b)
		got := out.Problems()
		wantList := []string{"probe (sysv): sysv problem", "probe (posix): posix problem"}
		if !reflect.DeepEqual(got, wantList) {
			t.Errorf("Problems = %v, want %v", got, wantList)
		}
		if out.SysV.Problem != "sysv problem" || out.Posix.Problem != "posix problem" {
			t.Errorf("problems crossed ledgers: %+v / %+v", out.SysV, out.Posix)
		}
	})
}

func TestUnsupportedPlatformIsExplicitNoEvidence(t *testing.T) {
	res := want.Result{Bytes: 4096, SysV: unknownVerdict(), Posix: fitsVerdict()}
	a := procfs.ProbeAttempt{Action: "System V probe", Why: "probing the kernel is only implemented on Linux"}
	out := Apply(res, a, a)
	for _, o := range []Outcome{out.SysV, out.Posix} {
		if o.Evidence != NoEvidence {
			t.Errorf("evidence = %q, want no-evidence", o.Evidence)
		}
		if !strings.Contains(o.Line(), "only implemented on Linux") {
			t.Errorf("line = %q, want the unsupported reason", o.Line())
		}
	}
	if !reflect.DeepEqual(out.After, res) {
		t.Errorf("unsupported platform changed verdicts: %+v", out.After)
	}
	if out.HasProblem() {
		t.Errorf("an unsupported platform is no-evidence, not a cleanup problem")
	}
}
