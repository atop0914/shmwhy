# shmwhy

Explain why shared memory is full: which ceiling, whose memory, who holds it,
and what leaked.

`shmwhy` reads the Linux kernel's text interfaces — `/proc/sysvipc/shm`,
`/proc/sysvipc/sem`, `/proc/sysvipc/msg`,
`/proc/sys/kernel/{shmmax,shmall,shmmni}`, `/proc/sys/kernel/sem`,
`/proc/sys/kernel/{msgmni,msgmax,msgmnb}`, `/proc/<pid>/maps`,
`/proc/self/mountinfo`, `/proc/self/ns/ipc`, `/proc/1/ns/ipc`,
`/proc/self/uid_map`, `statfs(2)` and the `/dev/shm` directory listing —
and prints two separate ledgers instead of a pile of tables.

Status: **v1.0.0 released (Day 12 of 12)**. The first tagged release; what
each day added is recorded in [CHANGELOG.md](CHANGELOG.md) and the
[v1.0.0 release notes](https://github.com/atop0914/shmwhy/releases/tag/v1.0.0)
are on GitHub. Day 3 added `-want N`; Day 4 added the file-level
inode ledger of `/dev/shm`; Day 5 added `-probe` (with `-want N`); Day 6
added the `environment` section; Day 7 added the `sem` and `msg` sections
(System V semaphores and message queues); Day 8 adds `-json` (the whole
report as one fixed-shape JSON document) and the docs consistency gate
`make docs-check` that keeps the JSON contract and the Go document types in
step; Day 9 adds `-ndjson` (batch many targets and per-UID slices, one
self-contained JSON object per line, global exit status = the most severe
line) and `-uid U` (a self-contained `UIDView` slice, never a verdict);
Day 10 adds no flags: it fuzzes every parser and adds property tests for the
saturating byte arithmetic and the key-to-maps round trip (see
[Fuzz and property tests](#fuzz-and-property-tests)); Day 11 adds no flags
either: it makes the CI workflow, every README command, the documentation
gate and the parser/scan cost checkable — `make readme` runs the commands
shown here against the real binary (see
[README rehearsal](#readme-rehearsal)), `make docs-check` now also checks
README paths, flags, links and the CI steps (see
[the contract and `make docs-check`](#the-contract-and-make-docs-check)),
and `make bench` measures the parsers and the proc scan (see
[Performance](#performance)); Day 12 adds no flags either: it cuts `v1.0.0`
— the CHANGELOG, an annotated tag, the GitHub release, `main` aligned with
`dev`, and `make release-check`, the fail-closed release-day gate (see
[Release](#release)). What is printed below is what the binary does today.

## Usage

```
shmwhy [-proc DIR] [-sys DIR] [-devshm DIR] [-want N [-probe]] [-json]
shmwhy [-proc DIR] [-sys DIR] [-ndjson [-devshm DIR]... [-want N]... [-uid U]...]
```

- `-proc DIR` — procfs root to read (default `/proc`)
- `-sys DIR` — sysctl root to read (default `/proc/sys`)
- `-devshm DIR` — POSIX shared-memory directory to measure (default `/dev/shm`);
  repeatable only with `-ndjson` (order and duplicates kept)
- `-want N` — judge whether a new N-byte System V segment and a new N-byte
  `/dev/shm` file would fit, each ledger separately. N is a plain positive
  decimal byte count (anything else is a usage error). Repeatable only with
  `-ndjson`
- `-probe` — with `-want N` only (`-probe` alone is a usage error, exit 2):
  really attempt one allocation per ledger and report the evidence under each
  verdict line. With `-ndjson` it requires exactly one `-want`
- `-json` — write the report as one JSON document on stdout instead of the
  text report. `null` means "not measured", `0` and `[]` mean "measured and
  empty". Diagnostics stay on stderr and the exit status is unchanged.
  Mutually exclusive with `-ndjson` (exit 2, stdout empty)
- `-ndjson` — write one compact JSON object per line: one full `Document`
  per `(devshm, want)` combination, or one `UIDView` slice per
  `(devshm, uid)` combination with `-uid`. No header, no blank lines, no
  indentation, diagnostics on stderr only. See “Batch mode” below
- `-uid U` — with `-ndjson` only: print a `UIDView` for UID `U` (a plain
  decimal uint32). UID rows and `-want`/`-probe` are mutually exclusive
  (exit 2): System V limits are per IPC namespace, so no per-UID verdict
  exists

Exit status without `-want`: `0` complete, `2` usage error, `3` something
could not be read.

Exit status with `-want`: `0` both ledgers fit, `1` a ledger is certainly
blocked (and neither is unknown), `2` usage error, `3` a ledger verdict is
unknown or the report itself is incomplete. `unknown` outranks `blocked`
(`3 > 1 > 0`); a report that could not be read keeps exit 3 even when a
known ceiling already says blocked.

Exit status with `-ndjson`: every line has its own severity under the same
rules (a `Document` line 0/1/3, a `UIDView` line 0/3) and the process exits
with the **most severe** line, not the last one (`3 > 1 > 0`). Usage errors
are decided before the first line is written: exit 2 and stdout stays empty.
A write failure prints a diagnostic on stderr and exits 3.

The POSIX section is printed after the System V sections (limits,
environment, ledger, maps, sem, msg) because the capacity is the second
ledger, not a column of the first. A complete POSIX section inside a container
looks like this:

```
posix shared memory (/dev/shm; a separate ledger: SysV bytes are not counted here and these bytes are not in the SysV totals)
mount
  mountpoint /dev/shm: fstype tmpfs, source shm
  size=65536k = 67108864 bytes: matches the statfs total 67108864
capacity (statfs)
  total 67108864 bytes, used 0 bytes, avail 67108864 bytes (block size 4096)
  inodes: 1 used, 2029550 free, 2029551 total
directory (/dev/shm)
  0 files, 0 symlinks (not followed; lstat size counted), 0 directories, 0 other; apparent bytes 0 (regular files and symlink lstat sizes; other entries are not counted)
  note: unlinked-but-open files are not in this directory listing and are not counted here
files (inode ledger, /dev/shm; symlinks are excluded here and stay in the directory listing; identity is (device, inode) so a file opened or mapped by many processes is counted once; page upper bound = ceil(size/pageSize)*pageSize, tmpfs allocates whole pages so it is a lower bound on tmpfs pages for a non-sparse file and is not a claim that files add up to statfs used; SysV bytes are not counted here)
  scan: 3 of 3 processes scanned, 18 fds examined, 0 devshm fd links, 0 devshm mappings, 0 gaps, vanished churn 1 (not gaps), no budget hit
  named 0 files, 0 bytes, page upper bound 0 bytes
  unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes
  unaccounted: statfs used 0 bytes - page upper bound 0 bytes = 0 bytes (directory entries, inode metadata and kernel overhead are not in the file ledger)
  by uid: no files with a known owner
  top files: none
```

With one 5000-byte file created in an otherwise empty `/dev/shm`, the file
ledger becomes:

```
  named 1 files, 5000 bytes, page upper bound 8192 bytes
  unlinked-but-open 0 files, 0 bytes, page upper bound 0 bytes
  unaccounted: statfs used 8192 bytes - page upper bound 8192 bytes = 0 bytes (directory entries, inode metadata and kernel overhead are not in the file ledger)
  by uid
    uid  files  named  unlinked  bytes  page upper bound
    0    1      1      0         5000   8192
  top files (largest first; ties by inode ascending)
    inode  dev  uid  size  page upper bound  source  holders    path
    2      172  0    5000  8192              named   none seen  /dev/shm/probe.bin
```

## The environment section (`environment`)

Between the limits and the ledger the report states what this process sees
when it measures, so the numbers can be read in context:

```
environment (what this process sees when it measures: its own view, not a claim about the machine as a whole; a line that could not be read stays in place and never changes the exit status)
  ipc namespace: same as pid 1 (ipc:[4026532644])
  devshm (/dev/shm): fstype tmpfs; size=65536k = 67108864 bytes is declared in the mount options and matches the statfs total 67108864 (a declared value, not a measured capacity)
  user namespace: trivial (uid_map is the single full-range mapping 0 0 4294967295)
```

Each line has three states and the zero value is `unknown`:

- **ipc namespace** — compares `<proc>/self/ns/ipc` with `<proc>/1/ns/ipc`
  and says only `same as pid 1`, `different from pid 1`, or `unknown` with
  the reason (unreadable link, malformed text, inode 0, a link that names
  another namespace kind). It never says `initial`: inside a container pid 1
  is the container's init, so equality with it proves nothing about the
  machine's initial namespace. Inode 0 is rejected as unparseable, so two
  failures can never compare equal and be printed as `same`.
- **devshm** — the fstype `mountinfo` really names for `<devshm>` and the
  same `size=` comparison states the POSIX section uses (`matches`,
  `differs`, `cannot compare`, `not declared`, `not tmpfs`). A declared
  `size=` is always named as declared, never as a measured capacity; a
  non-tmpfs mount gets its real fstype and no `size=` default; a mount point
  `mountinfo` does not list is printed as `not listed in mountinfo` with no
  fstype or `size=` claim.
- **user namespace** — `trivial` only when `<proc>/self/uid_map` is exactly
  the single full-range mapping `0 0 4294967295`. Any other well-formed
  mapping is `non-trivial` (the report says how many lines or which single
  range); an empty, ragged or non-numeric `uid_map` is `unknown`, never
  `trivial`.

An unreadable line stays in place with `unknown: <reason>` and **never
changes the exit status**: it is a description, not a verdict, so a complete
report stays exit 0 and an incomplete one stays exit 3. The section is
printed with and without `-want`, and its lines are identical in both runs.

## The file-level ledger (`files (inode ledger)`)

- **Identity is `(device, inode)`, not a path.** A file opened or mapped by
  several processes, or opened twice in one process, is one file with several
  instances and holders; its bytes and page bound are counted once. Two files
  that happen to share a name but have different inodes are never merged. A
  hard link (`nlink > 1`, or two listed names sharing an inode) is one file
  and is marked `hardlink, nlink N`.
- **Two kinds, kept apart.** `named` files come from the directory listing;
  `unlinked-but-open` files are absent from the listing and visible only
  through an open descriptor (`/proc/<pid>/fd`) or a mapping line in
  `/proc/<pid>/maps`. Their printed path carries the kernel's ` (deleted)`
  suffix. Symlinks stay in the directory section (at their lstat size, never
  followed) and are not file-ledger entries.
- **Page upper bound = `ceil(size/pageSize)*pageSize`.** tmpfs allocates whole
  pages, so this is a page-granular upper bound on what `st_size` implies; for
  a non-sparse file it is a lower bound on the tmpfs pages it occupies, and
  sparse files can allocate less. A zero-sized file counts 0. The ledger never
  claims the sum of file bytes equals `statfs` `used`: directories, inode
  metadata and kernel overhead are not files. The report prints the difference
  as `unaccounted: statfs used - page upper bound`; if the page bound is
  **larger** than `statfs` `used` it prints `INCONSISTENT: ... exceeds ...`
  instead of hiding the contradiction.
- **What can never be found.** A deleted file that has no directory entry and
  no remaining open descriptor or mapping leaves no name or inode for this
  scan to see; its pages are inside `unaccounted`, not in any row. Files that
  are only mapped (never seen as an fd) have no size or owner in `maps`: they
  are counted with unknown size/owner, listed under `incomplete`, and make the
  exit status 3.
- **Churn is not a gap; read failures are.** A process, fd link or fd stat
  that disappears (`ENOENT`) is normal churn, counted as `vanished churn` and
  not treated as a gap. Any other read failure (`EACCES`, `EISDIR`, ...) or a
  scan budget hit becomes a gap, marks the ledger incomplete and makes the
  exit status 3; incomplete tallies are labelled as lower bounds rather than
  printed as clean zeroes.
- **Ordering is fixed.** UID rows sort by bytes descending, then file count
  descending, then UID ascending; top files sort by size descending (unknown
  size last), then inode, device and path ascending, and only the first 10
  rows are printed with `showing top 10 of N files` when there are more.
- **The System V ledger is untouched.** `/dev/shm` file bytes are never added
  to the System V totals, and System V bytes are never added to the POSIX file
  ledger.

## `-want N`: would another N bytes fit?

`-want N` answers one question per ledger: would a new N-byte System V
segment fit, and would a new N-byte file in `/dev/shm` fit? The two ledgers
are different budgets, so the section prints two verdicts that are never
added together:

- `fits` — every input needed was read and every ceiling has room for N;
- `blocked` — a known ceiling is certainly too small, with the exact
  shortfall;
- `unknown` — an input needed for a `fits` conclusion could not be read or
  converted. `unknown` is never turned into `fits`.

In this container `shmall` is `18446744073692774399` pages, whose byte product
saturates, so the System V verdict is `unknown` while the POSIX verdict is
computed from the 64 MiB `/dev/shm` statfs:

```
$ shmwhy -want 67108864          # exactly the 64 MiB /dev/shm avail
want 67108864 bytes (a new System V segment and a new /dev/shm file, judged separately: the two ledgers are never added together)
  sysv: unknown: shmall 18446744073692774399 pages of 4096 bytes saturate at 2^64-1 bytes, so the room left under it cannot be computed
  posix: fits: statfs avail 67108864 bytes >= the requested 67108864 bytes
  posix size= note: the mount declares size=65536k = 67108864 bytes; size= is a declared value, not a hard ceiling, and does not change this verdict
```

One byte more flips only the POSIX verdict:

```
$ shmwhy -want 67108865
  posix: blocked: statfs avail is 67108864 bytes, less than the requested 67108865 bytes (short by 1 byte)
```

Rules the verdicts follow:

- **System V judges a new segment against all three ceilings.** `shmmax < N`
  blocks (`shmmax`); the room left under `shmall` (shmall bytes minus bytes
  already in the table) `< N` blocks (`shmall`); `segments >= shmmni` blocks
  (`shmmni`, one more free slot). Every blocked ceiling is listed with its
  shortfall. A certain block from a known ceiling wins over an unknown input
  on another ceiling.
- **Unknown SysV inputs:** any of the three limits unreadable, the shmall
  product saturated at 2^64-1, page size unknown, or the shm table unknown.
  A saturated `shmall` cannot produce the room left, so it stays `unknown` —
  never `fits`, never a wrapped small number.
- **POSIX is decided by measured `avail` only.** `avail < N` blocks with the
  exact shortfall. A saturated avail is a lower bound above every 64-bit
  request, so the verdict is `fits` and says why.
- **`size=` is a note, not a ceiling.** Even when the mount declares `size=`
  below N, the measured avail decides: the declared value only produces the
  `posix size= note:` line and never changes the verdict in either direction.

Example (inside a container with one named and one removed segment):

```
sysv shared memory (System V IPC, this IPC namespace)
limits
  shmmax  68719476736 bytes
  shmall  268435456 pages = 1099511627776 bytes
  shmmni  4096 segments
environment (what this process sees when it measures: its own view, not a claim about the machine as a whole; a line that could not be read stays in place and never changes the exit status)
  ipc namespace: same as pid 1 (ipc:[4026532644])
  devshm (/dev/shm): fstype tmpfs; size=65536k = 67108864 bytes is declared in the mount options and matches the statfs total 67108864 (a declared value, not a measured capacity)
  user namespace: trivial (uid_map is the single full-range mapping 0 0 4294967295)
ledger
  segments 2, attached 2, marked-for-deletion 1, unattached 0
  bytes 8192 total, 8192 attached
  shmid  key         size  nattch  perms  state                holders
  0      0x12345678  4096  1       0600   attached             pid 100, pid 200
  1      0x00000000  4096  1       1600   marked-for-deletion  not attributable (removed, key 0)
  by uid
    uid  segments  attached  bytes  attached bytes
    0    2         2         8192   8192
maps
  processes: 2 seen, 2 readable, 0 vanished, 0 unreadable
  private-key mappings: none
```

## `-probe`: really try one allocation

A static verdict only reads kernel accounting; `-probe` asks the kernel
itself. With `-want N -probe` the tool makes one real attempt per ledger,
removes it immediately, and prints an evidence line after each verdict line.
The evidence has exactly three values, never collapsed:

- `granted` — the real allocation succeeded and its cleanup was verified;
- `refused` — the attempt failed with a definite resource-refusal error;
- `no-evidence` — anything else (another error, an unsupported platform, or a
  failed cleanup): nothing can be concluded.

The direction is absolute: **a probe may only make a verdict more
conservative**. `granted` never changes a verdict (a one-shot grant is not a
promise about a future allocation, and it cannot lift `unknown` or `blocked`
to `fits`). `no-evidence` never changes a verdict. Only `refused` moves a
verdict, and only towards `blocked`: `fits` becomes `blocked`, `unknown`
becomes `blocked` (the original reason is kept after the refusal), and an
already `blocked` verdict stays blocked. Each ledger's evidence updates only
its own verdict; the two ledgers are never mixed.

What counts as a refusal: a System V `shmget` answered `ENOSPC` (shmall or
shmmni full) or `EINVAL` (request above shmmax or invalid size); a POSIX
create or one-page write answered `ENOSPC`, `EDQUOT`, `EFBIG`, or a short
write of less than one page. `EPERM`, `EACCES`, `ENOMEM`, `ENOSYS`, `EMFILE`
and every other error are `no-evidence`.

```text
$ shmwhy -want 4096 -probe
want 4096 bytes (a new System V segment and a new /dev/shm file, judged separately: the two ledgers are never added together)
  sysv: unknown: shmall 18446744073692774399 pages of 4096 bytes saturate at 2^64-1 bytes, so the room left under it cannot be computed
  sysv probe: granted: created and removed a System V segment of 4096 bytes (shmid 0); shmid 0 is not listed in /proc/sysvipc/shm after IPC_RMID; the verdict is unchanged (unknown); a granted probe never makes a verdict more optimistic
  posix: fits: statfs avail 67108864 bytes >= the requested 4096 bytes
  posix probe: granted: wrote one page (4096 bytes) to /dev/shm/.shmwhy-probe-76-1-1798288993740198811 and unlinked it; the probe path /dev/shm/.shmwhy-probe-76-1-1798288993740198811 does not exist afterwards; the verdict is unchanged (fits); a granted probe never makes a verdict more optimistic
  posix size= note: the mount declares size=65536k = 67108864 bytes; size= is a declared value, not a hard ceiling, and does not change this verdict
```

Asking for more than `shmmax` gets a real `EINVAL` refusal; a one-page grant
on `/dev/shm` cannot lift the blocked POSIX verdict:

```text
$ shmwhy -want 18446744073709551615 -probe
  sysv: blocked: shmmax is 18446744073692774399 bytes, less than the requested 18446744073709551615 bytes (short by 16777216 bytes)
  sysv probe: refused: shmget(IPC_PRIVATE, 18446744073709551615, IPC_CREAT|0600) failed: EINVAL (invalid argument); the verdict was already blocked and stays blocked
  posix: blocked: statfs avail is 67108864 bytes, less than the requested 18446744073709551615 bytes (short by 18446744073642442751 bytes)
  posix probe: granted: wrote one page (4096 bytes) to /dev/shm/.shmwhy-probe-82-1-1798288993742965608 and unlinked it; the probe path /dev/shm/.shmwhy-probe-82-1-1798288993742965608 does not exist afterwards; the verdict is unchanged (blocked); a granted probe never makes a verdict more optimistic
```

How each probe stays small and cleans up after itself:

- **System V**: one `shmget(IPC_PRIVATE, N, IPC_CREAT|0600)` without ever
  attaching (no page is faulted in), followed at once by
  `shmctl(shmid, IPC_RMID)`. The configured `<proc>/sysvipc/shm` is then
  re-read to verify the shmid is gone. `shmget` success with a failed
  `IPC_RMID`, an unreadable/unparseable table, or a shmid still listed is a
  cleanup failure.
- **POSIX**: one file created with `O_CREAT|O_EXCL|O_WRONLY` under
  `<devshm>` (name `.shmwhy-probe-<pid>-<seq>-<nanotime>`), **exactly one
  page** (`os.Getpagesize()` bytes) written, then closed and unlinked on every
  path; `lstat` on the probe path must then say `ENOENT`. It never writes the
  requested N bytes: N may be huge and would really fill the shared tmpfs.
  Writing one page only proves "one page fits right now", which is why a
  grant changes no verdict.
- **Cleanup failures are never silent**: they become `no-evidence` and a
  problem in the `incomplete` section, and the exit status becomes 3. The
  3 > 1 > 0 rule still holds.
- **Without `-probe` nothing is attempted**: `-want N` alone produces the
  same output as before and has no side effects. On non-Linux systems the
  probe is `no-evidence` with an explicit reason (and the tool already
  refuses to answer there with exit 3).
- **A probe is an observation with a tiny transient side effect**, not a
  reservation: another process can take the room right after the probe
  cleans up, and `granted` says nothing about that.

## The sem and msg families (`sem`, `msg`)

`/proc/sysvipc/sem` and `/proc/sysvipc/msg` list System V semaphores and
message queues in the same IPC namespace as the shared-memory segments. They
are kernel accounting separate from shared memory, so they are printed in two
extra sections after `maps` and before the POSIX ledger, and they are **not**
part of the shm ledger, **not** judged by `-want`, and never probed. Their
numbers never move a `sysv:` verdict, and a failure here never changes the shm
totals or the `-want` section. A real sample with one set of three semaphores
and one empty queue (created with `ipcmk`) looks like this:

```
sem (System V semaphores, this IPC namespace; separate from the shm ledger and never judged by -want)
limits (kernel.sem: SEMMSL SEMMNS SEMOPM SEMMNI)
  SEMMSL 32000 (max semaphores per set), SEMMNS 1024000000 (max semaphores in this IPC namespace), SEMOPM 500 (max operations per semop call), SEMMNI 32000 (max semaphore sets)
table
  sets 1, semaphores 3
  semid  key         perms  nsems  uid  gid
  0      0xf39535d1  0644   3      0    0
  by uid
    uid  sets  semaphores
    0    1     3
msg (System V message queues, this IPC namespace; separate from the shm ledger and never judged by -want)
limits
  msgmni 32000 queues (max queues in this IPC namespace)
  msgmax 8192 bytes (max bytes in one message)
  msgmnb 16384 bytes (max bytes in one queue)
table
  queues 1, queued bytes 0
  msqid  key         perms  cbytes  qnum  uid  gid
  0      0x741a5147  0644   0       0     0    0
  by uid
    uid  queues  cbytes
    0    1       0
```

What is read and how it behaves:

- **`sem` limits — `kernel.sem` is one group of four numbers.**
  `<sys>/kernel/sem` is `32000 1024000000 500 32000`: `SEMMSL` (semaphores per
  set), `SEMMNS` (semaphores in this IPC namespace), `SEMOPM` (operations per
  `semop` call) and `SEMMNI` (semaphore sets). The file must hold exactly four
  decimal numbers; three numbers or a non-number makes the whole limit group
  `unknown` — never the first three accepted and the fourth defaulted.
- **`msg` limits — three independent files.** `<sys>/kernel/msgmni` (queues),
  `msgmax` (bytes in one message) and `msgmnb` (bytes in one queue) each
  print `unknown: <reason>` on their own and never turn the others into zero.
- **A partial table is not a table.** Both tables are parsed with the same
  strictness as the shm table: the header columns must match exactly and in
  order, and every row must have the full column count and parse as decimal or
  octal. A ragged row, an unknown column, a negative number, a non-octal perms
  field, or a good row followed by a bad one makes the whole table `unknown`
  with the source path and line number; no row is listed and no total is
  printed. An empty table with only its header is a real answer:
  `no System V semaphore sets in this IPC namespace` or
  `no System V message queues in this IPC namespace`.
- **`unknown` is not zero and makes the report incomplete.** A table or limit
  that cannot be read or parsed prints `unknown: <reason>` and adds one entry
  to `incomplete`, so the exit status is 3. It never prints `sets 0` or
  `queues 0`.
- **The `sem` table keeps the identifying columns.** `semid`, `key`, `perms`
  (octal, e.g. `0600`), `nsems`, `uid`, `gid`. `otime` and `ctime` are parsed
  to validate each row but are not printed. Totals print the number of sets
  and the sum of `nsems`; a `by uid` table sums sets and semaphores per owner.
- **The `msg` table keeps the identifying columns.** `msqid`, `key`, `perms`,
  `cbytes`, `qnum`, `uid`, `gid`. `lspid`, `lrpid`, `stime`, `rtime` and
  `ctime` are parsed to validate each row but are not printed. Totals print
  the number of queues and the sum of `cbytes`; a `by uid` table sums queues
  and bytes per owner.
- **Ordering is fixed.** Rows sort by `semid` / `msqid` ascending. The sem
  `by uid` table sorts by sets descending, then semaphores descending, then
  uid ascending; the msg `by uid` table sorts by bytes descending, then
  queues descending, then uid ascending.
- **Overflow is saturated, not wrapped.** Adding `nsems` or `cbytes` uses the
  same saturating arithmetic as the shm ledger (`saturated at 2^64-1`).
- **These two sections are not shared-memory books.** Bytes and counts in
  `sem` and `msg` are never added to the shm ledger or the POSIX file ledger,
  and shm segment counts never appear in them.

## The JSON document (`-json`)

`-json` swaps the text report for one JSON document on stdout. It is built
from the same report values the text renderer prints — no verdict, count or
comparison is recomputed — so the two outputs always agree, and the exit
status is unchanged:

- `0` complete (with `-want N`: both ledgers fit)
- `1` with `-want N`: a ledger is certainly blocked
- `2` usage error (including `-probe` without `-want`); stdout stays empty
- `3` something could not be read, a probe could not be cleaned up, or a
  ledger verdict is unknown

Diagnostics (including usage errors) go to stderr, never into the JSON on
stdout. Without `-json` the text report is byte-for-byte what Day 7 printed.

### Three states: null is not zero, `[]` is not null

| what happened | JSON |
| --- | --- |
| a count or boolean that could not be measured | `{"value": null, "reason": "..."}` |
| a count or boolean measured as zero/false | `{"value": 0, "reason": ""}` / `{"value": false, "reason": ""}` |
| a list that could not be measured | `null`, with the reason in its named sibling field (`ledger.table_reason`, `maps.list_reason`, `sem.table_reason`, `files.entries_reason`, ...) |
| a list measured and empty | `[]` |
| a nullable object not requested or unknown | `null` (`want` without `-want`, `want.probe` without `-probe`, `ledger.totals` when the table is unknown, `files.named`/`files.total` when the listing is unknown) |

Scalars that can be unknown are always the two-key wrapper
`{"value": <v|null>, "reason": "<text>"}`: `reason` is non-empty exactly when
`value` is `null`, and an unknown value with an empty reason is replaced by
`"reason not recorded"` so a `null` can never appear without a reason. A
measured zero is `{"value": 0, "reason": ""}`, which is a different document
from an unknown. `incomplete` is always an array (`[]` when complete).
Nullable lists include `ledger.rows`, `ledger.by_uid`, `ledger.rows[].holders`
(`null` when not attributed, `[]` when attributed with no holder seen),
`maps.private_holders`, `maps.removed_key_mappings`, `sem.rows`,
`sem.by_uid`, `msg.rows` and `msg.by_uid`; lists that are never null include
`incomplete`, `maps.removed_key_mappings[].pids`, `files.files`,
`files.files[].instances`, `files.files[].holders`, `files.scan.gaps`,
`files.by_uid` and `want.*.reasons`. Enumerated states use the very words the
text report prints (`attached`, `unattached`, `marked-for-deletion`, `fits`,
`blocked`, `unknown`, `granted`, `refused`, `no-evidence`, ...).

For example, with every sysctl unreadable (`-json -sys /nonexistent`) the
document starts like this (shown only through `limits`) and exits 3 — `-json`
does not hide incompleteness:

```json
{
  "schema_version": 1,
  "limits": {
    "shmmax_bytes": {
      "value": null,
      "reason": "open /nonexistent/kernel/shmmax: no such file or directory"
    },
    "shmall_pages": {
      "value": null,
      "reason": "open /nonexistent/kernel/shmall: no such file or directory"
    },
    "shmall_bytes": {
      "value": null,
      "reason": "open /nonexistent/kernel/shmall: no such file or directory"
    },
    "shmall_bytes_saturated": {
      "value": null,
      "reason": "open /nonexistent/kernel/shmall: no such file or directory"
    },
    "shmmni_segments": {
      "value": null,
      "reason": "open /nonexistent/kernel/shmmni: no such file or directory"
    },
    "page_size_bytes": {
      "value": 4096,
      "reason": ""
    }
  }
}
```

### Fixed shape and stable bytes

The top-level object always has the same keys in this order: `schema_version`,
`limits`, `environment`, `ledger`, `maps`, `sem`, `msg`, `posix`, `files`,
`want`, `incomplete`. Field names and order are the struct order in
`internal/reportjson`; output is two-space indented with a single trailing
newline, HTML escaping is off (`/dev/shm<a&b>` stays literal), there is no
`omitempty`, and `schema_version` is `1`. Volatile kernel timestamps
(`atime`, `dtime`, `ctime` of segments, `otime`/`ctime` of semaphore sets,
`stime`/`rtime`/`ctime` of message queues) are parsed for validation but
excluded with `json:"-"`, so the same measurement encodes to the same bytes.
The top of a real `-json` run (remaining sections elided):

```json
{
  "schema_version": 1,
  "limits": {
    "shmmax_bytes": {
      "value": 18446744073692774399,
      "reason": ""
    },
    "shmall_pages": {
      "value": 18446744073692774399,
      "reason": ""
    },
    "shmall_bytes": {
      "value": 18446744073709551615,
      "reason": ""
    },
    "shmall_bytes_saturated": {
      "value": true,
      "reason": ""
    },
    "shmmni_segments": {
      "value": 4096,
      "reason": ""
    },
    "page_size_bytes": {
      "value": 4096,
      "reason": ""
    }
  },
  "environment": {
    "ipc_namespace": {
      "state": "same-as-pid-one",
      "self": "ipc:[4026532646]",
      "pid1": "ipc:[4026532646]",
      "reason": ""
    },
    "devshm": {
      "path": "/dev/shm",
      "state": "found",
      "fstype": "tmpfs",
      "reason": ""
    },
    "user_namespace": {
      "state": "trivial",
      "detail": ""
    }
  },
  "ledger": {
    "table_known": true,
    "table_reason": "",
    "totals": {
      "segments": 0,
      "attached": 0,
      "marked_for_deletion": 0,
      "unattached": 0,
      "impossible": 0,
      "bytes": 0,
      "attached_bytes": 0
    },
    "rows": [],
    "by_uid": []
  }
}
```

The excerpt above stops after the first sections; a real run is one complete
JSON object containing every section in the fixed order above and ending in
`}\n`.

### The contract and `make docs-check`

`internal/jsonschema/contract.json` is the machine-readable contract of the
document: `schema_version` plus a tree whose every node declares `type`
(`int`, `uint64`, `uint32`, `string`, `bool`, `enum`, `nullable`, `object`,
`array`), `nullable` explicitly for every object and array, `allowed` for
every enum, `of` and `reason: "string"` for nullable wrappers, `fields` and
optional `excluded` for objects, and `items` for arrays. Field order in the
contract must match the struct order, and every `json:"-"` field on a
contracted struct must be named in that object's `excluded` array.

The contract lives in the same package directory as the code that embeds it
(`//go:embed` cannot reach outside its package). `make docs-check` runs
`go run ./internal/jsonschema/docscheck`, which reflects over
`reportjson.Document` and compares the two in both directions: a Go field
missing from the contract, a contract field missing from Go, a type or
nullability mismatch, an enum value present in only one set, a missing
`reason` companion, an unknown node key or node type, a duplicate JSON key or
field name, a wrong field order, an undeclared or bogus `excluded` field —
each fails with a non-zero exit status. The gate fails closed: an empty,
malformed, truncated or partially updated contract fails; nothing is skipped.
`docs-check` is part of `make check`, and the checked-in contract is also
verified by unit tests.

The `UIDView` line has its own contract, `internal/jsonschema/uidview_contract.json`,
embedded in the same package and compared by the same fail-closed reflection
against `reportjson.UIDView` (`CheckUIDView`). The same `make docs-check`
run also invokes the README/documentation gate in `internal/docs`: every
repository-looking inline code path in this README must exist, every
`make <target>` must be a real target in `Makefile`, every flag name
mentioned here must be defined in the usage text and every usage flag must
be mentioned here, relative links and GitHub-slug anchors must resolve, and
`.github/workflows/ci.yml` must really run every required step (including
`make docs-check` and `make readme`). The whole check is fail-closed: an
empty document, a broken path, a dropped link, a missing flag or a removed
CI line exits non-zero. The three gates run together and print one line on
success:

```
docs-check: contract and reportjson document agree; uidview contract and reportjson.UIDView agree; readme, usage flags, links and CI agree with the repository
```

An empty, malformed or drifted contract for either type, or any README or
CI drift, fails the gate. Change a document and its contract in the same
commit (update `internal/reportjson`, update the matching `*_contract.json`,
run `make docs-check`).

## Batch mode: NDJSON, multiple targets and per-UID slices (`-ndjson`)

One invocation can answer several questions at once. With `-ndjson` stdout is
NDJSON: **one compact JSON object per line**, each line complete in itself,
separated by `\n` and terminated by one `\n`. There is no indentation, no
blank line, no header, no footer, no comment and no log text on stdout —
diagnostics go to stderr only. HTML is not escaped, and newlines inside
strings are JSON-escaped, so a value can never break a line. Each line can be
decoded on its own; no line refers to a previous or later line. The same
inputs always produce the same bytes.

### Which lines are produced

- `-ndjson` alone: one full `Document` line for the default `/dev/shm`, with
  `want: null`.
- `-ndjson -want N...`: one `Document` line per `(devshm, want)` pair. With
  no `-devshm` the only devshm is `/dev/shm`.
- `-ndjson -devshm DIR...`: one line per directory in the order given;
  duplicates are kept and each directory is measured on its own. A missing
  directory is not rejected at the flag layer: its measurement reports the
  usual `unknown`/problem entries.
- `-ndjson -uid U...`: one `UIDView` line per `(devshm, uid)` pair (see below).
- **Order is fixed**: devshm is the outer loop in command-line order (or the
  single default), and inside it either the `-want` list or the `-uid` list is
  in command-line order. Repeated selectors are preserved, never deduplicated.
- **Usage errors are decided before the first line**: `-json -ndjson`,
  repeating `-want`/`-devshm` without `-ndjson`, `-uid` without `-ndjson`,
  `-uid` together with `-want` or `-probe`, `-probe` without `-want`,
  `-probe` with more than one `-want`, a malformed `-want`, or a `-uid` that
  is not a plain decimal uint32 (empty, sign, `+`, hex, whitespace, above
  4294967295) all exit 2 with **zero bytes on stdout**.

### `Document` lines

Without `-uid`, every line is a complete `reportjson.Document` with the same
`schema_version`, field order and contract as `-json` — no new fields, no
omitted fields, just compact single-line encoding. Since a line must stand
alone, the System V parts (`limits`, `environment`, `ledger`, `maps`, `sem`,
`msg`) are measured once per run and repeated identically in every line,
while `posix` and `files` are measured separately for each devshm target;
every line names its target (`posix.devshm`, `files.devshm`) and carries the
full `incomplete` list. With no `-want`, `want` is `null`; with one or more
`-want` values each combination line carries the complete verdict for that
N (`want.bytes` = N) and its probe when `-probe` is allowed (exactly one
`-want`).

A real two-target run (each object is one physical line):

```
$ shmwhy -ndjson -want 4096 -want 18446744073709551615
{"schema_version":1,"limits":{"shmmax_bytes":{"value":18446744073692774399,"reason":""},... 4700 bytes, no newline ..."want":{"bytes":4096,"sysv":{"state":"unknown","summary":"","note":"","reasons":[{"code":"shmall-saturated",...}]},"posix":{"state":"fits",...},"probe":null},"incomplete":[]}
{"schema_version":1,"limits":{"shmmax_bytes":{"value":18446744073692774399,"reason":""},... 4816 bytes, no newline ..."want":{"bytes":18446744073709551615,"sysv":{"state":"blocked",...},"posix":{"state":"blocked",...},"probe":null},"incomplete":[]}
```

The first line's SysV verdict is `unknown` (saturated `shmall`), the second
line is `blocked`, and the process exits **3**: the global exit status is the
most severe line (`3 > 1 > 0`), not the last line's status. A `Document` line
has the same severity as a single run: 0 complete and all fit, 1 certainly
blocked with no unknown and complete, 3 incomplete, unknown, or probe cleanup
failure.

### `UIDView` lines (`-uid U`)

When `-uid` is given, each line is a **per-UID slice**, a new type `UIDView`,
not a full `Document` and not a verdict:

- `schema_version` — `1`.
- `scope` — `{"kind": "uid", "uid": <number>, "devshm": "<path>"}`.
- `status` — only `0` or `3`, **never `1`**: a slice does not judge a quota.
- `segments` — `table_known`, `table_reason`, the nullable wrappers
  `segments`, `attached`, `bytes`, `attached_bytes`, and `rows`: the System V
  shm rows whose `uid` column equals this uid, in the same `SegmentRow` shape
  as the `Document` (holders and state included).
- `files` — `devshm`, `known`, `reason`, `entries_known`, `entries_reason`,
  `scan_incomplete`, `unknown_owner_files`, `files` (same `FileJSON` rows:
  size, page upper bound, instances, holders), and the nullable tallies
  `files_count`, `named_files`, `unlinked_files`, `bytes`,
  `bytes_saturated`, `page_upper_bound_bytes`, `page_upper_bound_saturated`.
  Only files whose **known owner** is this uid are listed.
- `incomplete` — always an array (`[]` when complete): the underlying report
  problems in the `Document` order, followed by the slice's own unknowns.

`UIDView` is explicitly **not** a per-UID budget or verdict: System V shm
ceilings (`shmmax`, `shmall`, `shmmni`) are accounted per IPC namespace, not
per UID, so a UID line never answers `fits` or `blocked` and contains no
`want`, `probe`, `fits`, `blocked`, `reasons` or `evidence` fields at all
(`-uid` with `-want`/`-probe` is a usage error). It also does not include
`sem`/`msg`: those are not shared-memory books and have no UID slice here.

`unknown` is never zero in a `UIDView`, and each case is distinguished:

- shm table unknown → `segments.table_known: false`, `segments.table_reason`
  non-empty, every tally `{"value": null, "reason": "..."}` and `rows: null`,
  `status: 3` — never `[]`, never `0`.
- table known and this uid owns no segment → `"rows": []`, zero tallies,
  which is a measured zero.
- directory listing unknown, file scan incomplete, or a file ledger problem
  → the file list cannot claim a clean empty slice: `files.known: false`,
  `files.reason` set, `files: null`, every file tally `null` with reason,
  `status: 3`.
- files whose owner is unknown cannot be attributed to any uid. They are
  **always disclosed** in `files.unknown_owner_files` on every UID line and
  force `status: 3`; they are never silently dropped and never assigned.
- a file owned by this uid whose size or page bound is unknown keeps the
  `files_count` count but encodes `bytes` / `page_upper_bound_bytes` as
  `{"value": null, "reason": "..."}`, never `0`, and adds an `incomplete`
  entry.
- this uid owns nothing and every source is known → measured zero (`0`/`[]`)
  with `status: 0`.

A real run with no owned segments or files (758 bytes, one physical line):

```
$ shmwhy -ndjson -uid 0 -uid 4294967294
{"schema_version":1,"scope":{"kind":"uid","uid":0,"devshm":"/dev/shm"},"status":0,"segments":{"table_known":true,"table_reason":"","segments":{"value":0,"reason":""},"attached":{"value":0,"reason":""},"bytes":{"value":0,"reason":""},"attached_bytes":{"value":0,"reason":""},"rows":[]},"files":{"devshm":"/dev/shm","known":true,"reason":"","entries_known":true,"entries_reason":"","scan_incomplete":false,"unknown_owner_files":0,"files":[],"files_count":{"value":0,"reason":""},"named_files":{"value":0,"reason":""},"unlinked_files":{"value":0,"reason":""},"bytes":{"value":0,"reason":""},"bytes_saturated":{"value":false,"reason":""},"page_upper_bound_bytes":{"value":0,"reason":""},"page_upper_bound_saturated":{"value":false,"reason":""}},"incomplete":[]}
```

The second line has the same shape with `"uid":4294967294` (767 bytes).
Both exit 0 here; a UID line with any unknown exits 3 and the run exits with
the most severe line across all lines.

## What it can and cannot say

- **Three limits, never merged.** `SHMMAX` caps one segment in bytes, `SHMALL`
  caps all segments in pages, `SHMMNI` caps the number of segments. They live
  in the IPC namespace: every process in the namespace draws on the same
  budget, so the ledger is namespace-wide, not per-UID. A read failure is
  printed as `unknown (<reason>)` and makes the exit status 3 — never as zero.
- **`SHM_DEST` is visible in `perms`.** A segment marked with
  `shmctl(IPC_RMID)` is printed with the `01000` bit folded into the perms
  column (a 0600 segment becomes `1600`), and the kernel rewrites its key to 0
  at the same moment. It stays alive while attachments remain.
- **`/proc/<pid>/maps` names the key, not the shmid** — `/SYSV%08x (deleted)`.
  The `(deleted)` suffix is printed for live segments too.
- **Key 0 cannot be attributed.** It is both `IPC_PRIVATE` and what a removed
  segment's key becomes, so every such segment maps as `/SYSV00000000`. Rows
  with key 0 therefore carry `not attributable`, and a maps entry naming a
  non-zero key that no table row has is reported separately as a
  removed-key mapping (the attachment belongs to a segment whose key the
  table no longer records).
- **A partial table is not a table.** A ragged row, an unknown column name or
  an unparseable number makes the whole table unknown instead of dropping a
  row that holds bytes.
- **Overflow is saturated, not wrapped.** `SHMALL` can be
  `18446744073692774399` pages; multiplying that by 4096 would wrap to a small
  number and claim there is almost no shared memory. The report says
  `saturated at 2^64-1` instead. The same saturating arithmetic is used for
  `/dev/shm` capacity (`blocks × bsize`).
- **Two ledgers, never merged.** System V segment bytes are never part of the
  `/dev/shm` `used` count, and `/dev/shm` bytes are never part of the SysV
  totals. Each number names its single source.
- **`/dev/shm` capacity comes from `statfs`.** `used = (Blocks − Bfree) ×
  Bsize`, `avail = Bavail × Bsize`. A failed `statfs` prints `unknown:
  <reason>` and makes the exit status 3 — never `total 0 bytes` or `0 files`.
- **`size=` is a declared option, not a hard ceiling.** tmpfs is bounded by
  RAM and swap as well. When the declared number differs from the `statfs`
  total the report says `differs` and never `matches`; when the declaration is
  a percentage or anything else that is not a byte count it says it cannot
  compare. A non-tmpfs mount is reported by its real fstype and no tmpfs
  `size=` rule is applied to it.
- **The directory listing is not the whole story.** It counts regular files
  and symlinks (a symlink at its lstat size, never followed). Open files that
  were unlinked do not appear in the listing yet still hold tmpfs pages, so
  every listing prints the disclosure and never claims to be all of `/dev/shm`
  — the `files (inode ledger)` section that follows accounts for them by
  inode, separately from the listing counts.
- **`-want` keeps the two ledgers apart.** A System V request is judged only
  by the three SysV ceilings and table; a `/dev/shm` request only by its
  statfs avail. No verdict adds the two ledgers together, and an unknown
  input is reported as `unknown` (exit 3) rather than optimistically as
  `fits`.
- **The environment section describes this process, not the machine.** It
  compares the IPC namespace with pid 1 (never calling it `initial`), names
  the fstype `mountinfo` really reports with a declared `size=` always
  labelled as declared, and judges the user namespace only from `uid_map`
  text. A line that could not be read is `unknown` with its reason and never
  changes the exit status.
- **`sem` and `msg` are separate books, not more shared memory.** System V
  semaphores and message queues are listed so the System V IPC namespace is
  visible in full, but their sets, semaphores, queues and queued bytes are
  never added to the shm ledger or the `/dev/shm` ledger, and `-want` judges
  only shared-memory segments (never `sem` or `msg`). Their tables follow the
  same rule as the shm table: a partial or unreadable table is `unknown` with
  its reason, never zero, and makes the exit status 3. The omitted `sem` and
  `msg` columns (`otime`, `ctime`, `lspid`, `lrpid`, `stime`, `rtime`) are
  still parsed and validated.
- **`-json` never folds unknown into zero.** The JSON document carries the
  same three states as the text report: `null` inside a wrapper (with a
  non-empty `reason`) or a plain `null` for an unmeasured list/object,
  `{"value": 0, "reason": ""}` for a measured zero, and `[]` for a measured
  empty list. It is encoded from the same report values the text renderer
  prints, keeps a fixed field order, two-space indentation and no volatile
  timestamps, and leaves the exit status unchanged. The contract in
  `internal/jsonschema/contract.json` is checked against the Go document in
  both directions by `make docs-check` (fail closed, wired into `make
  check`); any drift fails the build.
- **`-ndjson` lines are independent and the exit status is the worst line.**
  Each line is a complete compact JSON object with its own severity; the
  process exits with the maximum (`3 > 1 > 0`), never the last line's status.
  Ordered, repeated selectors are preserved, and the same inputs produce the
  same bytes. A write failure is diagnosed on stderr and exits 3; usage
  errors are refused before any line is written (exit 2, empty stdout). No
  new flag and no repeated selector leaves the default text and `-json`
  output byte-for-byte unchanged.
- **`-uid` is a slice, not a quota verdict.** System V limits are per IPC
  namespace, so `UIDView` never answers `fits` or `blocked` and carries no
  `want`/`probe` field; `status` is only 0 or 3. It lists segments and files
  owned by that uid and nothing else; files with an unknown owner are always
  disclosed in `unknown_owner_files` and force status 3. Unknown table/list/
  size state is `null` with a reason, never `0` or `[]`. Its contract
  `internal/jsonschema/uidview_contract.json` is also checked fail-closed by
  `make docs-check`.

## Fuzz and property tests

Every parser that decides what the report may claim is a Go native fuzz
target (`testing.F`, standard library only). Without `-fuzz` they run as
ordinary seed tests inside `go test ./...`; the mutating runs are a separate
command and are not part of `make check` (CI does not spend minutes mutating
inputs):

```
make fuzz               # 5s per core target
make fuzz FUZZTIME=10s  # longer local run
```

| Target | Package | What the invariant asserts |
|---|---|---|
| `FuzzParseShmTable` | `internal/sysvipc` | determinism; an error keeps no rows (no partial ledger); at most one row per input line; perms within `07777`; `HexKey` is 8 lowercase hex digits that round-trip the key |
| `FuzzParseSemTable` | `internal/sysvipc` | determinism; an error is `Known=false` with a reason and no rows; a success is `Known=true` with no reason; bounded rows and perms |
| `FuzzParseMsgTable` | `internal/sysvipc` | same three rules as the sem table |
| `FuzzParseUint` | `internal/limits` | accepted iff the trimmed text is plain ASCII decimal that fits in 64 bits, and the value equals `strconv.ParseUint`; whitespace, signs, hex, underscores, commas and non-ASCII digits are rejected |
| `FuzzParseKernelSem` | `internal/limits` | determinism; a bad group yields the zero `Sem` (no partial accept); an accepted group has 4 fields equal to `ParseUint` and survives a round trip through the kernel's tab-separated shape |
| `FuzzParseNSLink` | `internal/procfs` | determinism; an error yields the zero `NSLink`; an accepted link is `<lowercase kind>:[<decimal inode>]` with a non-zero inode and its canonical form parses back identically |
| `FuzzParseDevShmMaps` | `internal/procfs` | determinism; refs + malformed never exceed the non-empty line count; every ref stays inside the measured directory; the whole-body result equals the sum of the per-line results |
| `FuzzParseMountInfo` | `internal/tmpfs` | determinism; not-found, parsed and rejected are mutually exclusive; a rejected matching line keeps no half-parsed options; a declared size implies `SizeDeclared` |
| `FuzzParseSYSV` | `internal/maps` | determinism; counts stay positive and bounded by the line count; the whole-body result equals the sum of the per-line results |
| `FuzzParseStrictJSON` | `internal/jsonschema` | determinism; a rejected input yields no partial value; every accepted input is valid JSON and its re-encoded form parses back equal; duplicate keys (escaped forms included) and trailing content are errors |
| `FuzzParseUID` | `cmd/shmwhy` | accepted `-uid` values are plain decimal uint32 equal to `strconv.ParseUint`; a rejected value is never a valid plain decimal |

The seeds are the boundary shapes a kernel table can take: empty and
header-only tables, ragged rows, signs, hex, octal, surrounding whitespace,
CRLF, overflows, a good row followed by a bad one, a missing final newline,
NUL bytes, invalid UTF-8 and a one-megabyte single line. A failing input is
written by `go test` under `testdata/fuzz/<Target>/` and committed as a
regression seed.

Property tests are deterministic (fixed `math/rand` seeds, no clock):

- `Shm.TotalBytes()` — unknown pages or a non-positive page size return
  `(0, false, false)`, never a known zero; the saturating multiply is
  compared against a `math/big` oracle at the `MaxUint64/ps` boundary and on
  random inputs; results are monotonic in pages with sticky saturation, a
  saturated result is `MaxUint64` (never a wrapped small number), and an
  unsaturated result satisfies `pages == bytes/ps`.
- `ParseUint` — any ASCII digit string with optional surrounding whitespace
  succeeds with the `strconv.ParseUint` value; non-decimal characters,
  overflow, empty and all-whitespace inputs fail.
- `Segment.HexKey()` / `MapsName()` — every `uint32` key renders as eight
  lowercase hex digits (key 0 is `/SYSV00000000`), and the name placed in a
  maps line is counted by `maps.ParseSYSV` with and without ` (deleted)` and
  in any hex case; a malformed `/SYSV…` name increments `malformed` and never
  lands in `counts`.

## README rehearsal

`make readme` runs `scripts/readme-rehearsal.sh`: it builds `./cmd/shmwhy`
into a temporary directory and runs every command this README shows a user,
asserting the exit status and the sentences that make the answer the answer.
It needs no network and no root. Covered commands: the no-argument report,
`-want` with the exact 64 MiB request and one byte more, `-probe` with a
small and a maximum request, `-json`, `-json -sys /nonexistent`, `-ndjson`
alone, two `-want` targets, two `-uid` slices, a missing/empty `-devshm`
fixture pair, and every documented usage error (exit 2, stdout empty).

Live-kernel cases are written as "the exit status agrees with the body":
the rehearsal derives the expected status from the document it just read
(`3 > 1 > 0`; incomplete or unknown wins), so a non-root runner that
legitimately reports `unknown` with exit 3 passes, while a wrong verdict or
a body/exit disagreement fails. Fixture cases are exact. Every failure
prints the command, expectation, exit status, stdout and stderr; the last
line is `readme-rehearsal: N/N passed` and any failure exits non-zero.

The script self-tests its assertion layer first: six deliberately wrong
expectations must be rejected and the valid ones accepted, so an assertion
mutated to always pass turns the rehearsal red. A Go test in `internal/docs`
runs the whole script, so `go test ./...` also catches a broken expectation.
CI runs it as its own `README rehearsal` step.

## Performance

`make bench` measures the parsers and the proc file scan (default
`BENCHTIME=200ms`, override with e.g. `make bench BENCHTIME=1s`). Benchmarks
are a development measurement, not a gate: they are not part of `make check`
or CI, and no wall-clock threshold is asserted anywhere. Before the timer
starts, every benchmark asserts through a `check*Bench` helper that its
fixture parsed to the documented shape (row counts, first-row fields, found
mount, anchor counts); unit tests pin that each helper rejects a wrong
shape, so a rejected fixture can never be timed as a suspiciously fast
answer.

Measured in the `golang:1.25` container on an 11th Gen Intel Core
i7-11700, `-count=1`, `-benchtime=200ms`:

| Benchmark | Fixture | Time | Bytes/op | Allocs/op |
|---|---|---:|---:|---:|
| `BenchmarkParseShmTable1Row` | 1-row shm table | 1215 ns/op | 960 | 5 |
| `BenchmarkParseShmTable64Rows` | 64-row shm table | 41094 ns/op | 40080 | 74 |
| `BenchmarkParseSemTable` | 64-row sem table | 33739 ns/op | 24544 | 74 |
| `BenchmarkParseMsgTable` | 64-row msg table | 41411 ns/op | 34048 | 74 |
| `BenchmarkParseUint` | max uint64 text | 41.38 ns/op | 0 | 0 |
| `BenchmarkParseMountInfo` | 40 mounts + `/dev/shm` hit | 9788 ns/op | 10448 | 45 |
| `BenchmarkParseSYSV` | 64 maps lines (48 `/SYSV`) | 12540 ns/op | 6536 | 7 |
| `BenchmarkParseStrictJSON` | real `contract.json` | 1053341 ns/op | 356806 | 12779 |
| `BenchmarkScanFiles` | 8-process fixture tree | 237342 ns/op | 21582 | 249 |

The numbers are indicative only; rerun `make bench` on the machine in
question. `BenchmarkScanFiles` uses a real on-disk fixture (numeric process
directories, maps files and fd symlinks to a real file under a temp
directory) so it never reads the live `/proc` and is not perturbed by other
processes.

## Release

`v1.0.0` is the first tagged release (2027-01-02): an annotated tag on the
commit that `dev` and `main` both point at, with the GitHub release at
<https://github.com/atop0914/shmwhy/releases/tag/v1.0.0> and the release notes
in [CHANGELOG.md](CHANGELOG.md). Install the released command with:

```
go install github.com/atop0914/shmwhy/cmd/shmwhy@v1.0.0
```

`make release-check` runs `scripts/release-check.sh`, the release-day gate.
It is not part of `make check` or CI: it needs a pushed tag, a pushed `main`
and network access for `go install`. Before checking anything it runs its
own self-test layer — deliberately wrong fixtures must be rejected and valid
ones accepted, so an assertion mutated to always pass turns the gate red.
The assertions name the ways a release (not the code) can be wrong: a dirty
worktree; a branch other than `dev`; `HEAD` not matching `origin/dev`; no
annotated tag `v1.0.0` at `HEAD`; the remote peeled tag not at `HEAD`;
`origin/main` not at `HEAD`; a `CHANGELOG.md` without the
`## [v1.0.0] - YYYY-MM-DD` heading, without `## [Unreleased]`, or with
entries left under `Unreleased`; a `README.md` status line that does not say
`v1.0.0 released`; a built binary that prints no usage on `-h` or `--help`,
or whose exit status contradicts its own report; and `go install` of
the tag failing or producing a binary that cannot answer. Every assertion
fails closed: an unreachable module proxy is reported as a failure with the
`go` output, never skipped as a pass. Expect it to fail before the tag
exists; a gate that has never been red has not been shown to check anything.

## Development

Zero third-party dependencies. All checks run in `golang:1.25`:

```
make fmt-check vet deps-check docs-check build-check test
golangci-lint run ./...
make readme
make bench BENCHTIME=200ms
make release-check
```

`make docs-check` compares `internal/jsonschema/contract.json` with
`reportjson.Document`, `internal/jsonschema/uidview_contract.json` with
`reportjson.UIDView`, and runs the `internal/docs` gate over this README,
the usage text and `.github/workflows/ci.yml`; it exits non-zero on any
drift in any of the three and is part of `make check`.

`make readme` runs as its own CI step; `make bench`, `make fuzz` and
`make release-check` are local-only entry points outside `make check` and
CI.

Runtime: Linux only. On other systems the binary compiles and exits 3 with an
explicit message instead of printing an empty ledger.
