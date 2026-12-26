// Package probe combines opt-in empirical probe attempts with the static
// -want verdicts. It is pure logic: the OS side effects (creating a real
// System V segment and removing it, writing one page to /dev/shm and
// unlinking it) live in internal/procfs, and this package only classifies
// what they observed and decides, under a one-way rule, whether a verdict
// may become more conservative.
//
// The direction is absolute: a probe can only make a verdict more cautious,
// never more optimistic.
//
//   - granted: never changes a verdict. A one-shot grant proves only that
//     this moment allowed the allocation; it is printed as evidence but can
//     never turn unknown or blocked into fits.
//   - refused: can only pull a verdict towards blocked. fits becomes blocked
//     and unknown becomes blocked; an already-blocked verdict stays blocked.
//   - no-evidence: never changes a verdict. Errors without definite
//     resource-refusal semantics, unsupported platforms and cleanup
//     failures are all no-evidence (a cleanup failure also becomes a report
//     problem, so the report is incomplete and exits 3).
//
// Only a real refusal counts: a System V shmget answered ENOSPC (shmall or
// shmmni exhausted) or EINVAL (the request exceeds shmmax or the size is not
// valid); a POSIX create or one-page write answered ENOSPC, EDQUOT, EFBIG,
// or a short write of less than one page. Every other failure (EPERM, EACCES,
// ENOMEM, ENOSYS, EMFILE, ...) proves nothing about capacity.
package probe

import (
	"errors"
	"fmt"
	"io"
	"syscall"

	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/want"
)

// Evidence values. The three are never collapsed: no-evidence is neither
// granted nor refused.
const (
	Granted    = "granted"
	Refused    = "refused"
	NoEvidence = "no-evidence"
)

// Ledgers probed. Each attempt touches and can only update its own ledger.
const (
	LedgerSysV  = "sysv"
	LedgerPosix = "posix"
)

// CodeProbeRefused is the want.Reason code a probe refusal adds to a
// verdict. It names that the blocked conclusion comes from a real refused
// allocation, not from a static ceiling.
const CodeProbeRefused = "probe-refused"

// Outcome is the classified observation of one probe attempt.
type Outcome struct {
	Ledger   string
	Evidence string
	Action   string // what was really attempted or done
	Detail   string // refusal/error clause, verification note or why no evidence
	Effect   string // how the verdict was affected (set by Apply)
	Problem  string // cleanup or verification failure; empty when clean
}

// Line renders the evidence line without the "  sysv probe: " prefix. The
// three evidence values get distinct prefixes and are never interchangeable.
func (o Outcome) Line() string {
	switch o.Evidence {
	case Granted:
		s := "granted: " + o.Action
		if o.Detail != "" {
			s += "; " + o.Detail
		}
		return s + "; " + o.Effect
	case Refused:
		return "refused: " + o.Detail + "; " + o.Effect
	default:
		return "no-evidence: " + o.Detail + "; " + o.Effect
	}
}

// refusalText is the verdict reason a refusal contributes.
func (o Outcome) refusalText() string {
	return "a real probe attempt was refused: " + o.Detail
}

// Result is the -probe view of one -want N run: both evidence outcomes and
// both verdicts after applying them. Before keeps the static verdicts so a
// caller or test can compare what the probe changed.
type Result struct {
	Bytes  uint64
	Before want.Result
	After  want.Result
	SysV   Outcome
	Posix  Outcome
}

// HasProblem reports whether either probe's cleanup or verification failed.
func (r Result) HasProblem() bool {
	return r.SysV.Problem != "" || r.Posix.Problem != ""
}

// Problems returns the cleanup/verification failures for the report's
// incomplete section, in ledger order sysv then posix.
func (r Result) Problems() []string {
	var out []string
	if r.SysV.Problem != "" {
		out = append(out, "probe (sysv): "+r.SysV.Problem)
	}
	if r.Posix.Problem != "" {
		out = append(out, "probe (posix): "+r.Posix.Problem)
	}
	return out
}

// Apply classifies both raw attempts and applies the one-way rule to each
// ledger's own verdict. The two ledgers are never mixed: the System V
// attempt only sees res.SysV and the POSIX attempt only res.Posix.
func Apply(res want.Result, sysv, posix procfs.ProbeAttempt) Result {
	out := Result{
		Bytes:  res.Bytes,
		Before: res,
		SysV:   classify(LedgerSysV, sysv),
		Posix:  classify(LedgerPosix, posix),
	}
	out.After = want.Result{Bytes: res.Bytes}
	out.After.SysV, out.SysV.Effect = applyVerdict(res.SysV, out.SysV)
	out.After.Posix, out.Posix.Effect = applyVerdict(res.Posix, out.Posix)
	return out
}

// classify turns one raw attempt into an Outcome. A cleanup or verification
// failure outranks everything else: the attempt is no-evidence and carries
// the problem, because a probe that did not clean up cannot be trusted as a
// clean observation.
func classify(ledger string, a procfs.ProbeAttempt) Outcome {
	o := Outcome{Ledger: ledger, Action: a.Action}
	switch {
	case a.Problem != "":
		o.Evidence = NoEvidence
		o.Detail = fmt.Sprintf("%s; cleanup or verification failed: %s", a.Action, a.Problem)
		o.Problem = a.Problem
	case !a.Supported:
		o.Evidence = NoEvidence
		why := a.Why
		if why == "" {
			why = "probing is not supported on this platform"
		}
		if a.Action != "" {
			o.Detail = a.Action + ": " + why
		} else {
			o.Detail = why
		}
	case a.Allocated:
		o.Evidence = Granted
		o.Detail = a.Detail
	default:
		o.Evidence, o.Detail = classifyFailure(ledger, a.Action, a.Err)
	}
	return o
}

// classifyFailure maps a failed attempt to evidence. Only definite
// resource-refusal semantics may be refused; everything else is no-evidence.
func classifyFailure(ledger, action string, err error) (evidence, detail string) {
	if err == nil {
		return NoEvidence, action + " failed without an error value"
	}
	if refusedErrno(ledger, err) {
		return Refused, action + " failed: " + errText(err)
	}
	rule := "only ENOSPC, EDQUOT, EFBIG and a short write are definite POSIX refusals"
	if ledger == LedgerSysV {
		rule = "only ENOSPC and EINVAL are definite System V refusals"
	}
	return NoEvidence, action + " failed with " + errText(err) + "; " + rule + ", so this is no evidence"
}

func refusedErrno(ledger string, err error) bool {
	switch ledger {
	case LedgerSysV:
		return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EINVAL)
	case LedgerPosix:
		return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) ||
			errors.Is(err, syscall.EFBIG) || errors.Is(err, io.ErrShortWrite)
	}
	return false
}

// errnoName never invents a name for an unknown errno; it returns "".
func errnoName(e syscall.Errno) string {
	switch e {
	case syscall.ENOSPC:
		return "ENOSPC"
	case syscall.EINVAL:
		return "EINVAL"
	case syscall.EPERM:
		return "EPERM"
	case syscall.EACCES:
		return "EACCES"
	case syscall.ENOMEM:
		return "ENOMEM"
	case syscall.ENOSYS:
		return "ENOSYS"
	case syscall.EMFILE:
		return "EMFILE"
	case syscall.EDQUOT:
		return "EDQUOT"
	case syscall.EFBIG:
		return "EFBIG"
	}
	return ""
}

func errText(err error) string {
	if errors.Is(err, io.ErrShortWrite) {
		return "a short write (fewer than one page was written)"
	}
	var e syscall.Errno
	if errors.As(err, &e) {
		if name := errnoName(e); name != "" {
			return name + " (" + e.Error() + ")"
		}
		return e.Error()
	}
	return err.Error()
}

// applyVerdict is the one-way rule. Only a refusal moves a verdict, and it
// can only move it to blocked: fits and unknown become blocked, an already
// blocked verdict is returned unchanged. granted and no-evidence return the
// verdict untouched. It also returns the Effect sentence for the evidence
// line so the printed transcript states what happened to the verdict.
func applyVerdict(v want.Verdict, o Outcome) (want.Verdict, string) {
	if o.Evidence != Refused {
		effect := fmt.Sprintf("the verdict is unchanged (%s)", v.State)
		if o.Evidence == Granted {
			effect += "; a granted probe never makes a verdict more optimistic"
		}
		return v, effect
	}
	reason := want.Reason{Code: CodeProbeRefused, Text: o.refusalText()}
	switch v.State {
	case want.Blocked:
		return v, "the verdict was already blocked and stays blocked"
	case want.Fits:
		out := want.Verdict{State: want.Blocked, Reasons: []want.Reason{reason}}
		return out, "the verdict becomes blocked (was fits)"
	case want.Unknown:
		reasons := make([]want.Reason, 0, len(v.Reasons)+1)
		reasons = append(reasons, reason)
		reasons = append(reasons, v.Reasons...)
		out := want.Verdict{State: want.Blocked, Reasons: reasons, Note: v.Note}
		return out, "the verdict becomes blocked (was unknown)"
	default:
		return v, fmt.Sprintf("the verdict is unchanged (%s)", v.State)
	}
}
