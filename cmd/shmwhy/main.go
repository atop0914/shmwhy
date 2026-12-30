// Command shmwhy explains why shared memory is full: the System V ledger of
// this IPC namespace (three ceilings, every segment, who maps what) and the
// separate POSIX /dev/shm ledger (tmpfs capacity, the declared size= option,
// the directory listing).
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/atop0914/shmwhy/internal/env"
	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/probe"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/reportjson"
	"github.com/atop0914/shmwhy/internal/semmsg"
	"github.com/atop0914/shmwhy/internal/shmfiles"
	"github.com/atop0914/shmwhy/internal/want"
)

const usageText = `usage: shmwhy [-proc DIR] [-sys DIR] [-devshm DIR] [-want N [-probe]] [-json]
       shmwhy [-proc DIR] [-sys DIR] [-ndjson [-devshm DIR]... [-want N]... [-uid U]...]

Reports the System V shared-memory ledger of this IPC namespace (the three
limits, every segment in <proc>/sysvipc/shm, and which processes
<proc>/<pid>/maps can tie to a segment) and, separately, the POSIX /dev/shm
ledger (statfs capacity, the declared size= option, the directory listing and
the file-level inode ledger of named and unlinked-but-open files).

Between the maps and the POSIX ledger the report also describes the other two
System V IPC families under the same rules: sem (<proc>/sysvipc/sem and
kernel.sem) and msg (<proc>/sysvipc/msg and kernel.msgmni/msgmax/msgmnb).
They are separate from the shm ledger and a -want verdict never judges them;
an unreadable limit or table makes the report incomplete.

An environment section follows the limits: this process's IPC namespace
compared with pid 1 (never called initial), the /dev/shm mount type and
whether its size= option is declared or measured, and whether the user
namespace is trivial. An unknown environment line never changes the exit
status.

  -proc DIR    procfs root to read (default /proc)
  -sys DIR     sysctl root to read (default /proc/sys)
  -devshm DIR  POSIX shared-memory directory to measure (default /dev/shm;
               repeatable with -ndjson, each target gets its own line)
  -want N      judge whether a new N-byte System V segment and a new N-byte
               /dev/shm file would fit, each ledger separately (N is a
               positive decimal byte count; repeatable with -ndjson)
  -probe       with -want N only: really try one allocation per ledger (a
               System V segment removed at once; one page written to <devshm>
               and unlinked). granted / refused / no-evidence are kept apart
               and a refusal can only make a verdict more conservative
  -json        write the report as one JSON document on stdout: null means
               not measured, 0 and [] mean measured and empty; diagnostics
               stay on stderr and the exit status is unchanged
  -ndjson      write one compact JSON object per line on stdout (NDJSON):
               one full document per (-devshm target, -want N) pair, or one
               per-uid slice per (-devshm target, -uid) pair when -uid is
               given. Every line is self-contained, the exit status is the
               most severe status of any line (3 > 1 > 0), and diagnostics
               stay on stderr. -json and -ndjson cannot be combined
  -uid U       with -ndjson only: report only what uid U owns (System V
               segments and files in each measured directory) as a UIDView
               line. It is a slice, not a budget: System V limits are per IPC
               namespace, so there is no fits/blocked verdict and -uid cannot
               be combined with -want or -probe

exit status: 0 complete (with -want: every ledger fits), 1 with -want: a
ledger is certainly blocked, 2 usage error (including -probe without -want),
3 something could not be read, a probe could not be cleaned up, or a ledger
verdict is unknown.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fsn := flag.NewFlagSet("shmwhy", flag.ContinueOnError)
	fsn.SetOutput(stderr)
	proc := fsn.String("proc", "/proc", "procfs root to read")
	sys := fsn.String("sys", "/proc/sys", "sysctl root to read")
	var devshmOpts devshmList
	fsn.Var(&devshmOpts, "devshm", "POSIX shared-memory directory to measure (default /dev/shm; repeatable with -ndjson)")
	var wantOpts wantList
	fsn.Var(&wantOpts, "want", "bytes a new System V segment or a new /dev/shm file would need (positive decimal; repeatable with -ndjson)")
	var uidOpts uidList
	fsn.Var(&uidOpts, "uid", "with -ndjson only: report the per-uid slice for this uid (plain decimal uint32; repeatable)")
	probeOpt := fsn.Bool("probe", false, "with -want N: really try one allocation per ledger (a refusal can only make a verdict more conservative)")
	jsonOpt := fsn.Bool("json", false, "write the report as one JSON document on stdout (exit status unchanged)")
	ndjsonOpt := fsn.Bool("ndjson", false, "write one compact JSON object per line on stdout (NDJSON)")
	fsn.Usage = func() { _, _ = io.WriteString(stderr, usageText) }
	if err := fsn.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fsn.NArg() != 0 {
		_, _ = fmt.Fprintf(stderr, "shmwhy: unexpected argument %q (shmwhy takes no positional arguments)\n", fsn.Arg(0))
		return 2
	}
	// Every usage error is decided before a single byte is written, so a
	// rejected command line always leaves stdout empty.
	if msg := optionConflict(*jsonOpt, *ndjsonOpt, *probeOpt, wantOpts.vals, devshmOpts.vals, uidOpts.vals); msg != "" {
		_, _ = fmt.Fprintf(stderr, "shmwhy: %s\n", msg)
		return 2
	}
	if runtime.GOOS != "linux" {
		_, _ = fmt.Fprintf(stderr, "shmwhy: cannot answer on %s: it reads the Linux /proc and /proc/sys interfaces\n", runtime.GOOS)
		return 3
	}

	reader := procfs.Reader{Proc: *proc, Sys: *sys}
	lim := limits.Shm{
		MaxBytes:    limits.FromBytes(reader.Sysctl("shmmax")),
		TotalPages:  limits.FromBytes(reader.Sysctl("shmall")),
		MaxSegments: limits.FromBytes(reader.Sysctl("shmmni")),
		PageSize:    os.Getpagesize(),
	}
	table, tableErr := reader.ShmTable()
	rep := ledger.Build(lim, table, tableErr, scanMaps(reader))
	// The sem and msg families use the same strict rules but are their own
	// sections: they never enter the shm ledger or a -want verdict.
	smRep := measureSemMsg(reader)
	// The IPC namespace and user namespace readings do not depend on the
	// measured directory: they are taken once and repeated on every line.
	links := readEnvLinks(reader)
	dirs := devshmOpts.vals
	if len(dirs) == 0 {
		dirs = []string{"/dev/shm"}
	}
	targets := make([]measuredTarget, 0, len(dirs))
	for _, d := range dirs {
		dir := filepath.Clean(d)
		pos, files := measureLedgers(reader, dir)
		// The environment is a description, not a verdict: an unreadable
		// namespace link or uid_map prints an unknown line and never moves
		// the exit status. Its devshm line describes this target's own
		// directory.
		targets = append(targets, measuredTarget{
			devshm: dir,
			pos:    pos,
			files:  files,
			env:    buildEnvironment(links, dir, pos),
		})
	}

	if *ndjsonOpt {
		return runNDJSON(stdout, stderr, reader, rep, smRep, targets, wantOpts.vals, uidOpts.vals, *probeOpt)
	}

	t := targets[0]
	var wres *want.Result
	var pres *probe.Result
	if len(wantOpts.vals) == 1 {
		r := want.Judge(wantOpts.vals[0], rep, t.pos)
		wres = &r
		if *probeOpt {
			// Each probe touches only its own ledger; the OS layer reports
			// raw attempts and internal/probe applies the one-way rule.
			applied := probe.Apply(r, procfs.ProbeSysV(reader, wantOpts.vals[0]), procfs.ProbePosix(t.devshm))
			pres = &applied
			wres = &pres.After
		}
	}

	var writeErr error
	if *jsonOpt {
		// The JSON document is built from the very report values the text
		// renderer prints; diagnostics go to stderr, stdout carries only JSON.
		doc := reportjson.Build(reportjson.Input{
			Ledger: rep,
			Posix:  t.pos,
			Files:  t.files,
			Env:    t.env,
			SemMsg: smRep,
			Want:   wres,
			Probe:  pres,
		})
		writeErr = reportjson.Encode(stdout, doc)
	} else {
		writeErr = render(stdout, rep, t.pos, t.files, t.env, smRep, wres, pres)
	}
	if writeErr != nil {
		_, _ = fmt.Fprintf(stderr, "shmwhy: write report: %v\n", writeErr)
		return 3
	}
	return documentExitCode(rep, t.pos, t.files, smRep, wres, pres)
}

// measuredTarget is one measured directory: the POSIX ledger, the file
// ledger and the environment statement that names that directory. The
// System V side does not depend on a directory and is measured once.
type measuredTarget struct {
	devshm string
	pos    posixshm.Report
	files  shmfiles.Report
	env    env.Report
}

// optionConflict names the first usage error among the selectors, or ""
// when the command line is acceptable. The rules exist so a request that
// would be ambiguous or would fabricate an answer is rejected before any
// measurement:
//   - -json and -ndjson are two different outputs of stdout;
//   - -probe is evidence for exactly one -want verdict;
//   - -devshm, -want and -uid repeat only in NDJSON line mode (each becomes
//     a line);
//   - -uid is a slice, and System V limits are namespace-wide, so it never
//     combines with -want or -probe.
func optionConflict(jsonOpt, ndjson, probe bool, wants []uint64, devshms []string, uids []uint32) string {
	switch {
	case jsonOpt && ndjson:
		return "-json and -ndjson cannot be combined: stdout carries one document or NDJSON lines, not both"
	case probe && len(wants) == 0:
		return "-probe requires -want N (it is evidence for a verdict, not a standalone mode)"
	case !ndjson && len(wants) > 1:
		return "-want may be repeated only with -ndjson"
	case !ndjson && len(devshms) > 1:
		return "-devshm may be repeated only with -ndjson"
	case !ndjson && len(uids) > 0:
		return "-uid requires -ndjson (a uid slice is written as NDJSON lines)"
	case len(uids) > 0 && len(wants) > 0:
		return "-uid cannot be combined with -want: System V limits are per IPC namespace, not per uid, so a uid view never carries a fits/blocked verdict"
	case len(uids) > 0 && probe:
		return "-uid cannot be combined with -probe (a uid view never carries a verdict)"
	case probe && len(wants) > 1:
		return "-probe accepts exactly one -want target"
	}
	return ""
}

// runNDJSON writes the NDJSON lines: one full Document per (-devshm, -want)
// pair, or one UIDView per (-devshm, -uid) pair. Targets are outer and
// selectors inner, in command-line order with duplicates kept, so the same
// input always produces the same bytes in the same order. The returned exit
// status is the most severe line status (3 > 1 > 0); a write failure is
// diagnosed on stderr and returns 3 rather than claiming success.
func runNDJSON(w, errW io.Writer, reader procfs.Reader, rep ledger.Report, sm semmsg.Report, targets []measuredTarget, wants []uint64, uids []uint32, probeOpt bool) int {
	code := 0
	write := func(v any, lineCode int) bool {
		if err := reportjson.EncodeLine(w, v); err != nil {
			_, _ = fmt.Fprintf(errW, "shmwhy: write report: %v\n", err)
			return false
		}
		if lineCode > code {
			code = lineCode
		}
		return true
	}

	if len(uids) > 0 {
		for _, t := range targets {
			for _, uid := range uids {
				view := reportjson.BuildUIDView(reportjson.Input{
					Ledger: rep,
					Posix:  t.pos,
					Files:  t.files,
					Env:    t.env,
					SemMsg: sm,
				}, uid)
				if !write(view, view.Status) {
					return 3
				}
			}
		}
		return code
	}

	// The System V probe allocates in the one shared IPC namespace, so it
	// runs once for the single allowed -want; the POSIX probe runs once per
	// measured directory, each in its own target.
	hasWant := len(wants) > 0
	var sysvAttempt procfs.ProbeAttempt
	if probeOpt {
		sysvAttempt = procfs.ProbeSysV(reader, wants[0])
	}
	for _, t := range targets {
		if !hasWant {
			// No -want: one line per devshm target with want null.
			doc := reportjson.Build(reportjson.Input{
				Ledger: rep,
				Posix:  t.pos,
				Files:  t.files,
				Env:    t.env,
				SemMsg: sm,
			})
			if !write(doc, documentExitCode(rep, t.pos, t.files, sm, nil, nil)) {
				return 3
			}
			continue
		}
		var posixAttempt procfs.ProbeAttempt
		if probeOpt {
			posixAttempt = procfs.ProbePosix(t.devshm)
		}
		for _, n := range wants {
			r := want.Judge(n, rep, t.pos)
			wres := &r
			var pres *probe.Result
			if probeOpt {
				applied := probe.Apply(r, sysvAttempt, posixAttempt)
				pres = &applied
				wres = &pres.After
			}
			doc := reportjson.Build(reportjson.Input{
				Ledger: rep,
				Posix:  t.pos,
				Files:  t.files,
				Env:    t.env,
				SemMsg: sm,
				Want:   wres,
				Probe:  pres,
			})
			if !write(doc, documentExitCode(rep, t.pos, t.files, sm, wres, pres)) {
				return 3
			}
		}
	}
	return code
}

// documentExitCode is the exit status of one document (the whole run in
// single-target mode, one line in NDJSON mode). Codes 0 < 1 < 3 are in
// severity order: something that could not be read outranks a certain block.
func documentExitCode(rep ledger.Report, pos posixshm.Report, files shmfiles.Report, sm semmsg.Report, wres *want.Result, pres *probe.Result) int {
	code := 0
	if !rep.Complete() || !pos.Complete() || !files.Complete() || !sm.Complete() {
		code = 3
	}
	if pres != nil && pres.HasProblem() {
		code = 3
	}
	if wres != nil {
		if c := wres.ExitCode(); c > code {
			code = c
		}
	}
	return code
}

// wantList collects -want N. A flag.Value keeps an absent flag
// distinguishable from "-want=" (an empty value), which is a usage error
// rather than a request that is silently ignored.
type wantList struct {
	vals []uint64
}

func (w *wantList) String() string { return "" }

func (w *wantList) Set(s string) error {
	n, err := parseWantBytes(s)
	if err != nil {
		return err
	}
	w.vals = append(w.vals, n)
	return nil
}

// devshmList collects -devshm DIR in command-line order, duplicates kept.
type devshmList struct {
	vals []string
}

func (d *devshmList) String() string { return "" }

func (d *devshmList) Set(s string) error {
	d.vals = append(d.vals, s)
	return nil
}

// uidList collects -uid U in command-line order, duplicates kept.
type uidList struct {
	vals []uint32
}

func (u *uidList) String() string { return "" }

func (u *uidList) Set(s string) error {
	n, err := parseUID(s)
	if err != nil {
		return err
	}
	u.vals = append(u.vals, n)
	return nil
}

// parseUID accepts only a plain decimal uint32: no sign, no hex, no
// whitespace, nothing above 4294967295 and no empty value.
func parseUID(s string) (uint32, error) {
	if s == "" {
		return 0, errors.New("uid must be a plain decimal uint32, got an empty value")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%q is not a plain decimal uid", s)
		}
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%q does not fit in 32 bits", s)
	}
	return uint32(n), nil
}

// parseWantBytes accepts only a plain positive decimal byte count: no sign,
// no units, no hex, no whitespace, no zero and nothing above uint64.
func parseWantBytes(s string) (uint64, error) {
	if s == "" {
		return 0, errors.New("want a positive decimal byte count, got an empty value")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%q is not a plain decimal byte count", s)
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q does not fit in 64 bits", s)
	}
	if n == 0 {
		return 0, errors.New("byte count must be greater than zero")
	}
	return n, nil
}

// measureLedgers collects both POSIX-side ledgers from one set of reads:
// the capacity/mount/directory report and the file-level inode ledger. Each
// read keeps its own error so one unreadable piece never turns another into
// a zero claim.
func measureLedgers(r procfs.Reader, devshm string) (posixshm.Report, shmfiles.Report) {
	in := posixshm.Input{DevShm: devshm}
	in.FS, in.StatErr = procfs.StatFS(devshm)
	in.MountInfo, in.MountInfoErr = r.MountInfo()
	in.Entries, in.EntriesErr = procfs.ReadDir(devshm)
	pos := posixshm.Build(in)
	scan := procfs.ScanFiles(r, devshm, procfs.FileScanBudget{})
	files := shmfiles.Build(shmfiles.Input{
		DevShm:        devshm,
		Entries:       in.Entries,
		EntriesErr:    in.EntriesErr,
		Scan:          scan,
		StatUsed:      pos.Stat.Used,
		StatUsedSat:   pos.Stat.UsedSat,
		StatUsedKnown: pos.Stat.Known,
		PageSize:      uint64(os.Getpagesize()),
	})
	return pos, files
}

// envLinks holds the readings that do not depend on the measured directory:
// this process's IPC namespace link, pid 1's, and the user namespace's
// uid_map. Each failure is kept as its own error so one unreadable link
// never turns another into a claim.
type envLinks struct {
	selfLink, pid1Link          procfs.NSLink
	uidMap                      []byte
	selfErr, pid1Err, uidMapErr error
}

func readEnvLinks(r procfs.Reader) envLinks {
	var l envLinks
	l.selfLink, l.selfErr = procfs.ReadNSLink(filepath.Join(r.Proc, "self", "ns", "ipc"))
	l.pid1Link, l.pid1Err = procfs.ReadNSLink(filepath.Join(r.Proc, "1", "ns", "ipc"))
	l.uidMap, l.uidMapErr = r.UIDMap()
	return l
}

// buildEnvironment collects the three environment statements for one
// measured directory: the IPC namespace links read once, the mount facts
// that directory's POSIX ledger already read, and the uid_map. A failure
// becomes an unknown line with a reason and never makes the report
// incomplete or changes the exit status.
func buildEnvironment(l envLinks, devshm string, pos posixshm.Report) env.Report {
	return env.Build(env.Input{
		DevShm:    devshm,
		Mount:     pos.Mount,
		MountErr:  pos.MountErr,
		Compare:   pos.Compare,
		SelfLink:  l.selfLink,
		SelfErr:   l.selfErr,
		PID1Link:  l.pid1Link,
		PID1Err:   l.pid1Err,
		UIDMap:    l.uidMap,
		UIDMapErr: l.uidMapErr,
	})
}

// scanMaps reads every process's maps body it is allowed to read. A process
// that vanished between listing and reading is normal churn; anything else is
// a gap and travels with its reason.
func scanMaps(r procfs.Reader) ledger.Scan {
	scan := ledger.Scan{Maps: map[int][]byte{}}
	pids, err := r.PIDs()
	if err != nil {
		scan.Gaps = append(scan.Gaps, ledger.Gap{Reason: err.Error()})
		return scan
	}
	scan.ProcsSeen = len(pids)
	for _, pid := range pids {
		data, err := r.Maps(pid)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				scan.Vanished++
				continue
			}
			scan.Gaps = append(scan.Gaps, ledger.Gap{PID: pid, Reason: err.Error()})
			continue
		}
		scan.Maps[pid] = data
	}
	return scan
}

// errWriter remembers the first write error so a report truncated by a closed
// pipe cannot end with exit 0.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) printf(format string, args ...any) {
	if e.err != nil {
		return
	}
	_, e.err = fmt.Fprintf(e.w, format, args...)
}

func (e *errWriter) str(s string) {
	if e.err != nil {
		return
	}
	_, e.err = io.WriteString(e.w, s)
}

func render(w io.Writer, rep ledger.Report, pos posixshm.Report, files shmfiles.Report, er env.Report, sm semmsg.Report, wres *want.Result, pres *probe.Result) error {
	e := &errWriter{w: w}
	e.str("sysv shared memory (System V IPC, this IPC namespace)\n")
	renderLimits(e, rep.Limits)
	renderEnvironment(e, er)
	renderLedger(e, rep)
	renderMaps(e, rep.Maps)
	renderSemMsg(e, sm)
	renderPosix(e, pos)
	renderFiles(e, files)
	if wres != nil {
		renderWant(e, wres, pres)
	}
	problems := append(append(append(append([]string{}, rep.Problems...), sm.Problems...), pos.Problems...), files.Problems...)
	if pres != nil {
		problems = append(problems, pres.Problems()...)
	}
	renderProblems(e, problems)
	return e.err
}

// renderEnvironment prints the environment section between the limits and
// the ledger: it says what this process sees when it measures. An unknown
// line keeps its place and its reason; it is never dropped and never
// changes the exit status.
func renderEnvironment(e *errWriter, r env.Report) {
	e.str("environment (what this process sees when it measures: its own view, not a claim about the machine as a whole; a line that could not be read stays in place and never changes the exit status)\n")
	for _, line := range r.Lines() {
		e.str(line)
		e.str("\n")
	}
}

// renderWant prints the two verdicts side by side without ever combining
// them: the System V and /dev/shm ledgers are different budgets. With
// -probe each verdict line is followed by its own ledger's evidence line.
func renderWant(e *errWriter, r *want.Result, pr *probe.Result) {
	e.printf("want %d bytes (a new System V segment and a new /dev/shm file, judged separately: the two ledgers are never added together)\n", r.Bytes)
	e.printf("  sysv: %s\n", r.SysV.Describe())
	if pr != nil {
		e.printf("  sysv probe: %s\n", pr.SysV.Line())
	}
	e.printf("  posix: %s\n", r.Posix.Describe())
	if pr != nil {
		e.printf("  posix probe: %s\n", pr.Posix.Line())
	}
	if r.Posix.Note != "" {
		e.printf("  posix size= note: %s\n", r.Posix.Note)
	}
}

func satNote(saturated bool) string {
	if saturated {
		return " (saturated at 2^64-1)"
	}
	return ""
}

func renderPosix(e *errWriter, pos posixshm.Report) {
	e.printf("posix shared memory (%s; a separate ledger: SysV bytes are not counted here and these bytes are not in the SysV totals)\n", pos.DevShm)
	e.str("mount\n")
	switch {
	case pos.MountErr != "":
		e.printf("  mountinfo unknown: %s\n", pos.MountErr)
	case pos.Mount.Found && pos.Mount.Reason != "":
		e.printf("  mountpoint %s: unknown: %s\n", pos.DevShm, pos.Mount.Reason)
	case !pos.Mount.Found:
		e.printf("  mountpoint %s: not listed in mountinfo\n", pos.DevShm)
	default:
		e.printf("  mountpoint %s: fstype %s, source %s\n", pos.Mount.MountPoint, pos.Mount.Fstype, pos.Mount.Source)
		renderDeclaredSize(e, pos.Compare)
	}
	e.str("capacity (statfs)\n")
	if !pos.Stat.Known {
		e.printf("  unknown: %s\n", pos.Stat.Reason)
	} else {
		st := pos.Stat
		e.printf("  total %d bytes%s, used %d bytes%s, avail %d bytes%s (block size %d)\n",
			st.Total, satNote(st.TotalSat), st.Used, satNote(st.UsedSat), st.Avail, satNote(st.AvailSat), st.Bsize)
		e.printf("  inodes: %d used, %d free, %d total\n", st.InodesUsed, st.InodesFree, st.InodesTotal)
	}
	e.printf("directory (%s)\n", pos.DevShm)
	if !pos.Entries.Known {
		e.printf("  unknown: %s\n", pos.Entries.Reason)
	} else {
		en := pos.Entries
		e.printf("  %d files, %d symlinks (not followed; lstat size counted), %d directories, %d other; apparent bytes %d%s (regular files and symlink lstat sizes; other entries are not counted)\n",
			en.Files, en.Symlinks, en.Dirs, en.Other, en.Bytes, satNote(en.BytesSat))
	}
	e.printf("  note: %s\n", posixshm.EntriesDisclosure)
}

// renderFiles prints the file-level inode ledger that follows the directory
// listing. It is additive: capacity, directory and -want lines are unchanged.
func renderFiles(e *errWriter, r shmfiles.Report) {
	e.printf("files (inode ledger, %s; symlinks are excluded here and stay in the directory listing; identity is (device, inode) so a file opened or mapped by many processes is counted once; page upper bound = ceil(size/pageSize)*pageSize, tmpfs allocates whole pages so it is a lower bound on tmpfs pages for a non-sparse file and is not a claim that files add up to statfs used; SysV bytes are not counted here)\n", r.DevShm)

	scan := r.Scan
	budget := "no budget hit"
	if scan.BudgetHit != "" {
		budget = scan.BudgetHit
	}
	e.printf("  scan: %d of %d processes scanned, %d fds examined, %d devshm fd links, %d devshm mappings, %d gaps, vanished churn %d (not gaps), %s\n",
		scan.ProcsScanned, scan.ProcsSeen, scan.FDsSeen, len(scan.FDs), len(scan.Maps), len(scan.Gaps),
		scan.ProcsVanished+scan.FDDirsGone+scan.FDsVanished, budget)

	if !r.EntriesKnown {
		if r.EntriesReason != "" {
			e.printf("  named: unknown: %s\n", r.EntriesReason)
		} else {
			e.str("  named: unknown\n")
		}
	} else {
		renderFileTally(e, "named", r.Named, r.PagesKnown, 0, "")
	}
	if !r.EntriesKnown && r.Unlinked.Count == 0 {
		e.str("  unlinked-but-open: none observed from the fd/maps scan\n")
	} else {
		lower := ""
		if r.ScanIncomplete {
			lower = " (lower bound: the scan is incomplete, unreadable processes may hold more)"
		}
		renderFileTally(e, "unlinked-but-open", r.Unlinked, r.PagesKnown, r.UnknownSizeCount, lower)
	}

	switch {
	case r.UnaccountedKnown && !r.Exceeds:
		extra := ""
		if r.UnknownSizeCount > 0 {
			extra += fmt.Sprintf("; includes any pages held by %d file(s) of unknown size", r.UnknownSizeCount)
		}
		if r.ScanIncomplete {
			extra += "; the scan is incomplete so unscanned files are also inside this difference"
		}
		e.printf("  unaccounted: statfs used %d bytes - page upper bound %d bytes = %d bytes (directory entries, inode metadata and kernel overhead are not in the file ledger%s)\n",
			r.StatUsed, r.Accounted, r.Unaccounted, extra)
	case r.UnaccountedKnown && r.Exceeds:
		e.printf("  INCONSISTENT: page upper bound %d bytes exceeds statfs used %d bytes by %d bytes (the file ledger and statfs disagree; sparse files can make a size-based page bound overestimate, but the difference is not hidden)\n",
			r.Accounted, r.StatUsed, r.ExceedsBy)
	default:
		if r.UnaccountedNote != "" {
			e.printf("  unaccounted: unknown: %s\n", r.UnaccountedNote)
		} else {
			e.str("  unaccounted: unknown\n")
		}
	}

	if r.UnknownUIDCount > 0 {
		e.printf("  files of unknown owner: %d (mapped but never seen as an open fd: /proc/<pid>/maps records neither owner nor size; not in the uid table)\n", r.UnknownUIDCount)
	}

	if len(r.UIDRows) == 0 {
		e.str("  by uid: no files with a known owner\n")
	} else {
		table, err := renderFileUIDTable(r.UIDRows)
		if err != nil {
			if e.err == nil {
				e.err = err
			}
			return
		}
		e.str(table)
	}

	if len(r.Files) == 0 {
		switch {
		case r.ScanIncomplete && !r.EntriesKnown:
			e.str("  top files: none observed (scan incomplete and directory listing unknown)\n")
		case r.ScanIncomplete:
			e.str("  top files: none observed (scan incomplete: files may be missing)\n")
		case !r.EntriesKnown:
			e.str("  top files: none observed (directory listing unknown)\n")
		default:
			e.str("  top files: none\n")
		}
		return
	}
	table, err := renderTopFiles(r)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(table)
	if len(r.Files) > 10 {
		e.printf("    showing top 10 of %d files\n", len(r.Files))
	}
	if r.ScanIncomplete || !r.EntriesKnown {
		e.str("    (this file list is a lower bound: the listing or scan is incomplete)\n")
	}
}

func renderFileTally(e *errWriter, label string, t shmfiles.Tally, pagesKnown bool, unknownSize int, suffix string) {
	e.printf("  %s %d files, %d bytes%s", label, t.Count, t.Bytes, satNote(t.BytesSat))
	if pagesKnown {
		e.printf(", page upper bound %d bytes%s", t.Pages, satNote(t.PagesSat))
	} else {
		e.str(", page upper bound unknown")
	}
	if unknownSize > 0 {
		e.printf("; %d file(s) of unknown size counted in files but not in bytes or page upper bound", unknownSize)
	}
	e.str(suffix)
	e.str("\n")
}

func fileNumCell(v uint64, sat bool) string {
	if sat {
		return strconv.FormatUint(v, 10) + " (saturated at 2^64-1)"
	}
	return strconv.FormatUint(v, 10)
}

func renderFileUIDTable(rows []shmfiles.UIDRow) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "  by uid"); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintln(tw, "    uid\tfiles\tnamed\tunlinked\tbytes\tpage upper bound"); err != nil {
		return "", err
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(tw, "    %d\t%d\t%d\t%d\t%s\t%s\n",
			r.UID, r.Files, r.Named, r.Unlinked,
			fileNumCell(r.Bytes, r.BytesSat), fileNumCell(r.Pages, r.PagesSat)); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func renderTopFiles(r shmfiles.Report) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "  top files (largest first; ties by inode ascending)"); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintln(tw, "    inode\tdev\tuid\tsize\tpage upper bound\tsource\tholders\tpath"); err != nil {
		return "", err
	}
	show := len(r.Files)
	if show > 10 {
		show = 10
	}
	for _, f := range r.Files[:show] {
		uid := "unknown"
		if f.UIDKnown {
			uid = strconv.FormatUint(uint64(f.UID), 10)
		}
		size := "unknown"
		if f.SizeKnown {
			size = strconv.FormatUint(f.Size, 10)
		}
		page := "unknown"
		if f.PageKnown {
			page = fileNumCell(f.PageUpper, f.PageSat)
		}
		source := "unlinked"
		if f.Named {
			source = "named"
		}
		if f.Hardlink {
			source += fmt.Sprintf(" (hardlink, nlink %s)", func() string {
				if f.NlinkKnown {
					return strconv.FormatUint(f.Nlink, 10)
				}
				return "unknown"
			}())
		}
		holders := topHolders(r, f)
		if _, err := fmt.Fprintf(tw, "    %d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
			f.Ino, f.Dev, uid, size, page, source, holders, f.Path); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func topHolders(r shmfiles.Report, f shmfiles.File) string {
	if len(f.Holders) == 0 {
		if r.ScanIncomplete {
			return "unknown (scan incomplete)"
		}
		return "none seen"
	}
	s := pidsText(f.Holders)
	if r.ScanIncomplete {
		s += " (scan incomplete: lower bound)"
	}
	return s
}

func renderDeclaredSize(e *errWriter, c posixshm.SizeCompare) {
	switch c.State {
	case posixshm.SizeNotTmpfs:
		e.printf("  size= option: not applicable (fstype %s is not tmpfs; no size= default is assumed)\n", c.Fstype)
	case posixshm.SizeNotDeclared:
		e.str("  size=: not declared in the mount options\n")
	case posixshm.SizeUnconvertible:
		e.printf("  size=%s: declared but not a byte count (cannot compare with the statfs total)\n", c.DeclaredText)
	case posixshm.SizeStatUnknown:
		e.printf("  size=%s: declared but the statfs total is unknown (cannot compare)\n", c.DeclaredText)
	case posixshm.SizeEqual:
		e.printf("  size=%s = %d bytes: matches the statfs total %d\n", c.DeclaredText, c.DeclaredBytes, c.MeasuredTotal)
	case posixshm.SizeDiffers:
		e.printf("  size=%s = %d bytes: differs from the statfs total %d%s (size= is a declared value, not a hard ceiling)\n",
			c.DeclaredText, c.DeclaredBytes, c.MeasuredTotal, satNote(c.MeasuredSat))
	default:
		e.str("  size=: not compared\n")
	}
}

func renderLimits(e *errWriter, lim limits.Shm) {
	e.str("limits\n")
	writeQ := func(label, unit string, q limits.Quantity) {
		if !q.Known {
			e.printf("  %-7s unknown: %s\n", label, q.Reason)
			return
		}
		e.printf("  %-7s %d %s\n", label, q.Value, unit)
	}
	writeQ("shmmax", "bytes", lim.MaxBytes)
	switch {
	case !lim.TotalPages.Known:
		e.printf("  %-7s unknown: %s\n", "shmall", lim.TotalPages.Reason)
	default:
		total, saturated, known := lim.TotalBytes()
		switch {
		case !known:
			e.printf("  %-7s %d pages (byte size unknown: page size is not known)\n", "shmall", lim.TotalPages.Value)
		case saturated:
			e.printf("  %-7s %d pages = %d bytes (saturated at 2^64-1: the page count does not fit in bytes)\n", "shmall", lim.TotalPages.Value, total)
		default:
			e.printf("  %-7s %d pages = %d bytes\n", "shmall", lim.TotalPages.Value, total)
		}
	}
	writeQ("shmmni", "segments", lim.MaxSegments)
}

func renderLedger(e *errWriter, rep ledger.Report) {
	e.str("ledger\n")
	if !rep.TableKnown {
		e.printf("  unknown: %s\n", rep.TableReason)
		e.str("  (no segment, byte or holder claim is made)\n")
		return
	}
	t := rep.Totals
	if t.Segments == 0 {
		e.str("  no System V shared-memory segments in this IPC namespace\n")
		return
	}
	e.printf("  segments %d, attached %d, marked-for-deletion %d, unattached %d\n",
		t.Segments, t.Attached, t.MarkedForDeletion, t.Unattached)
	e.printf("  bytes %d total, %d attached\n", t.Bytes, t.AttachedBytes)
	table, err := renderSegmentTable(rep.Rows)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(table)
	uidTable, err := renderUIDTable(rep.ByUID)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(uidTable)
}

func renderSegmentTable(rows []ledger.SegmentRow) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "  shmid\tkey\tsize\tnattch\tperms\tstate\tholders"); err != nil {
		return "", err
	}
	for _, row := range rows {
		s := row.Segment
		if _, err := fmt.Fprintf(tw, "  %d\t0x%s\t%d\t%d\t%04o\t%s\t%s\n",
			s.ShmID, s.HexKey(), s.Size, s.NAttch, s.Mode, row.State(), holdersText(row)); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func renderUIDTable(rows []ledger.UIDRow) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "  by uid"); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintln(tw, "    uid\tsegments\tattached\tbytes\tattached bytes"); err != nil {
		return "", err
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(tw, "    %d\t%d\t%d\t%d\t%d\n", r.UID, r.Segments, r.Attached, r.Bytes, r.AttachedBytes); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func holdersText(row ledger.SegmentRow) string {
	if !row.Attributed {
		return row.Note
	}
	if len(row.Holders) == 0 {
		return "none seen"
	}
	return pidsText(row.Holders)
}

func pidsText(pids []int) string {
	parts := make([]string, len(pids))
	for i, pid := range pids {
		parts[i] = "pid " + strconv.Itoa(pid)
	}
	return strings.Join(parts, ", ")
}

func renderMaps(e *errWriter, m ledger.MapSummary) {
	e.str("maps\n")
	if m.ListReason != "" {
		e.printf("  processes: unknown: %s\n", m.ListReason)
	} else {
		e.printf("  processes: %d seen, %d readable, %d vanished, %d unreadable\n",
			m.ProcsSeen, m.ProcsRead, m.ProcsVanished, m.ProcsUnreadable)
	}
	if m.PrivateMappings == 0 {
		e.str("  private-key mappings: none\n")
	} else {
		e.printf("  private-key mappings: %d in %s (all named /SYSV00000000; cannot be tied to one shmid)\n",
			m.PrivateMappings, pidsText(m.PrivateHolders))
	}
	for _, ref := range m.RemovedRefs {
		e.printf("  removed-key mappings: %d in %s name key 0x%08x, which no table row has (a removed segment stops recording its key)\n",
			ref.Mappings, pidsText(ref.PIDs), ref.Key)
	}
}

func renderProblems(e *errWriter, problems []string) {
	if len(problems) == 0 {
		return
	}
	e.str("incomplete\n")
	for _, p := range problems {
		e.printf("  - %s\n", p)
	}
}
