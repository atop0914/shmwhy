# Changelog

All notable changes to `shmwhy` are recorded in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the versions
follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [v1.0.0] - 2027-01-02

First release: a reader that explains why shared memory is full — which
ceiling, whose memory, who holds it, and what could not be read — built over
twelve days and gated by the checks it ships with.

### Added

- **System V shared-memory ledger** — strict parsing of `/proc/sysvipc/shm`
  (a wrong header, a ragged row or a non-numeric field makes the whole table
  unknown instead of dropping rows), the three limits `kernel.shmmax`,
  `kernel.shmall` and `kernel.shmni` as three-state values, and
  `shmall × page size` saturating at `2^64-1` instead of wrapping.
- **Mapping attribution** — `/proc/<pid>/maps` names are `/SYSV%08x` keys, not
  shmids, and live segments also carry ` (deleted)`; they are tied to table
  rows by non-zero key only. Key `0` is reported as not attributable, and a
  non-zero key missing from the table is reported as a removed-key mapping
  instead of being attached to any segment.
- **POSIX `/dev/shm` ledger** — `statfs` total/used/available bytes with
  saturation; the `size=` mount option compared as a declared value (never a
  hard ceiling, and a saturated total never equals it); the directory listing
  with the fixed disclosure that unlinked-but-open files are not in it.
- **File-level inode ledger** (`files`) — identity by `(device, inode)`,
  named and unlinked-but-open files kept apart, page upper bound
  `ceil(size/pageSize)*pageSize`, `unaccounted = statfs used − page bound`,
  per-UID totals and the top ten files; gaps, unknown owners and budget hits
  are reported as incomplete instead of as zero.
- **`-want N` verdicts** — each ledger judged separately as `fits`,
  `blocked` (with the exact shortfall) or `unknown`; an unknown input never
  becomes `fits`, and exit `1` is reserved for a certain `blocked`.
- **`-probe`** — with `-want N`, really attempts one allocation per ledger (a
  System V segment removed at once, one page written to `/dev/shm` and
  unlinked) and reports `granted`, `refused` or `no-evidence`. A probe can
  only make a verdict more conservative, and a failed cleanup forces exit 3.
- **`environment` section** — this process's IPC namespace compared with
  pid 1 (never called initial), the `/dev/shm` mount type with its declared
  `size=`, and whether the user namespace is trivial; an unknown environment
  line never changes the exit status.
- **`sem` and `msg` families** — `/proc/sysvipc/sem` and `/proc/sysvipc/msg`
  parsed under the same strict rules, with `kernel.sem` (four numbers),
  `msgmni`, `msgmax` and `msgmnb`; they stay separate from the shm ledger and
  `-want` never judges them.
- **`-json`** — the whole report as one fixed-shape JSON document
  (`schema_version: 1`) where `null` means "not measured" and `0` or `[]`
  mean "measured and empty", with a fixed key order and no HTML escaping.
- **`-ndjson`, `-uid U`, `-devshm DIR`** — batch mode: one self-contained
  `Document` line per `(devshm, want)` pair, or one `UIDView` slice per
  `(devshm, uid)` pair; the process exits with the most severe line
  (`3 > 1 > 0`), never the last one, and every usage error is decided before
  the first line is written (exit 2, stdout empty).
- **Documentation and build gates** — `make docs-check` (both JSON contracts
  compared with the Go types in both directions, plus README paths, flags,
  links and CI steps), `make readme` (62 README commands rehearsed against
  the real binary), `make bench`, `make fuzz`, `make build-check` across five
  platforms, zero third-party dependencies, and `make release-check` for the
  release-day assertions.

### Changed

- `-probe` is valid only together with `-want N`, `-json` and `-ndjson` are
  mutually exclusive, and `-uid` is valid only with `-ndjson`.
- On non-Linux systems the binary still compiles but exits 3 with an explicit
  message instead of printing an empty ledger.
- The usage text lives in one place (`internal/usage`) so the CLI and the
  documentation gate read the same bytes; the output is unchanged.

### Fixed

- The `environment` IPC namespace line no longer prints the `readlink` path
  twice when pid 1's namespace link cannot be read.
- An unknown JSON scalar with an empty reason now always carries
  `"reason not recorded"` instead of an empty reason.
