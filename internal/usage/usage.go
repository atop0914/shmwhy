// Package usage holds the command's usage text as data, so both the CLI and
// the documentation gate read the same single source of truth.
package usage

// Text is the complete usage text printed on -h and on a usage error. Every
// flag the CLI accepts is documented here; internal/docs checks both
// directions against README.md.
const Text = `usage: shmwhy [-proc DIR] [-sys DIR] [-devshm DIR] [-want N [-probe]] [-json]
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
