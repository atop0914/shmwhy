# shmwhy

Explain why shared memory is full: which ceiling, whose memory, who holds it,
and what leaked.

`shmwhy` reads the Linux kernel's text interfaces — `/proc/sysvipc/shm`,
`/proc/sys/kernel/{shmmax,shmall,shmmni}`, `/proc/<pid>/maps`,
`/proc/self/mountinfo`, `statfs(2)` and the `/dev/shm` directory listing —
and prints two separate ledgers instead of a pile of tables.

Status: **Day 4 of 12**. Day 3 added `-want N`; Day 4 adds the file-level inode
ledger of `/dev/shm` printed after the directory listing: which files hold
pages, by UID and by size, including unlinked-but-open files, deduplicated by
`(device, inode)`. `-probe` and JSON arrive in the next days. What is printed
below is what the binary does today.

## Usage

```
shmwhy [-proc DIR] [-sys DIR] [-devshm DIR] [-want N]
```

- `-proc DIR` — procfs root to read (default `/proc`)
- `-sys DIR` — sysctl root to read (default `/proc/sys`)
- `-devshm DIR` — POSIX shared-memory directory to measure (default `/dev/shm`)
- `-want N` — judge whether a new N-byte System V segment and a new N-byte
  `/dev/shm` file would fit, each ledger separately. N is a plain positive
  decimal byte count (anything else is a usage error).

Exit status without `-want`: `0` complete, `2` usage error, `3` something
could not be read.

Exit status with `-want`: `0` both ledgers fit, `1` a ledger is certainly
blocked (and neither is unknown), `2` usage error, `3` a ledger verdict is
unknown or the report itself is incomplete. `unknown` outranks `blocked`
(`3 > 1 > 0`); a report that could not be read keeps exit 3 even when a
known ceiling already says blocked.

The POSIX section is printed after the System V sections (limits, ledger,
maps) because the capacity is the second ledger, not a column of the first.
A complete POSIX section inside a container looks like this:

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

## Development

Zero third-party dependencies. All checks run in `golang:1.25`:

```
make fmt-check vet deps-check build-check test
golangci-lint run ./...
```

Runtime: Linux only. On other systems the binary compiles and exits 3 with an
explicit message instead of printing an empty ledger.
