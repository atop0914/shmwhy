# shmwhy

Explain why shared memory is full: which ceiling, whose memory, who holds it,
and what leaked.

`shmwhy` reads the Linux kernel's text interfaces — `/proc/sysvipc/shm`,
`/proc/sys/kernel/{shmmax,shmall,shmmni}`, `/proc/<pid>/maps` — and prints one
ledger instead of a pile of tables.

Status: **Day 1 of 12**. Today covers System V shared memory only; POSIX
`/dev/shm`, `-want`, `-probe`, JSON and the semaphore/message-queue tables
arrive in the next days. What is printed below is what the binary does today.

## Usage

```
shmwhy [-proc DIR] [-sys DIR]
```

- `-proc DIR` — procfs root to read (default `/proc`)
- `-sys DIR` — sysctl root to read (default `/proc/sys`)

Exit status: `0` complete, `2` usage error, `3` something could not be read.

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
  `saturated at 2^64-1` instead.

## Development

Zero third-party dependencies. All checks run in `golang:1.25`:

```
make fmt-check vet deps-check build-check test
golangci-lint run ./...
```

Runtime: Linux only. On other systems the binary compiles and exits 3 with an
explicit message instead of printing an empty ledger.
