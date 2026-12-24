// Package want answers one question for each shared-memory ledger
// separately: would a new allocation of N bytes still fit?
//
// System V segments and POSIX /dev/shm files draw on different budgets, so
// the two ledgers are judged independently and their bytes are never added
// together: "a new N-byte System V segment" and "a new N-byte file in
// /dev/shm" are two questions with two answers. Each answer is one of three
// values:
//
//   - fits: every input needed for the conclusion was read, and every ceiling
//     has room for N bytes;
//   - blocked: a known ceiling is certainly too small (or the segment table
//     has no free shmmni slot), with the exact shortfall;
//   - unknown: an input needed for a "fits" conclusion could not be read,
//     converted, or multiplied without saturating.
//
// A certain blocked verdict on one ceiling wins over an unknown input on
// another: a ceiling known to be too small blocks regardless of what could
// not be read elsewhere. An unknown input can only make a verdict more
// conservative; it never turns into fits.
//
// The package is pure: it reads only the already-built ledger reports.
package want

import (
	"fmt"
	"strings"

	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/posixshm"
)

// Verdict states.
const (
	Fits    = "fits"
	Blocked = "blocked"
	Unknown = "unknown"
)

// Reason codes. Blocked reasons name the ceiling that was certainly exceeded;
// unknown reasons name the input that could not be read or converted.
const (
	CodeShmMax          = "shmmax"
	CodeShmAll          = "shmall"
	CodeShmAllSaturated = "shmall-saturated"
	CodeShmMni          = "shmmni"
	CodeShmTable        = "shm-table"
	CodePageSize        = "page-size"
	CodeAvail           = "avail"
	CodeStatfs          = "statfs"
)

// Reason is one fact behind a blocked or unknown verdict. Shortfall is in
// bytes for shmmax, shmall and avail, and in segment slots for shmmni; it is
// zero for unknown reasons.
type Reason struct {
	Code      string
	Shortfall uint64
	Text      string
}

// Verdict is one ledger's answer about the requested byte count. Note is a
// POSIX-only explanation of the declared size= option; it never changes
// State.
type Verdict struct {
	State   string
	Reasons []Reason
	Summary string // factual sentence when State is Fits
	Note    string
}

// Describe renders the verdict as one line of text without a trailing
// newline.
func (v Verdict) Describe() string {
	switch v.State {
	case Blocked, Unknown:
		parts := make([]string, len(v.Reasons))
		for i, r := range v.Reasons {
			parts[i] = r.Text
		}
		return v.State + ": " + strings.Join(parts, "; ")
	case Fits:
		return "fits: " + v.Summary
	default:
		return v.State
	}
}

// Result holds both ledgers' verdicts for the same requested byte count. The
// two verdicts are printed side by side and never merged into one number.
type Result struct {
	Bytes uint64
	SysV  Verdict
	Posix Verdict
}

// Judge answers whether N bytes would fit in each ledger. N must be positive;
// the CLI rejects zero before calling Judge.
func Judge(n uint64, rep ledger.Report, pos posixshm.Report) Result {
	return Result{Bytes: n, SysV: judgeSysV(n, rep), Posix: judgePosix(n, pos)}
}

// ExitCode merges the two verdicts: 3 if either ledger is unknown, else 1 if
// either is blocked, else 0 when both fit.
func (r Result) ExitCode() int {
	if r.SysV.State == Unknown || r.Posix.State == Unknown {
		return 3
	}
	if r.SysV.State == Blocked || r.Posix.State == Blocked {
		return 1
	}
	return 0
}

// judgeSysV answers "would a new N-byte System V segment fit?". The question
// is about one new segment, so it draws on all three ceilings: shmmax caps
// the single segment, shmall caps the total bytes in the table, and shmmni
// caps the number of rows.
func judgeSysV(n uint64, rep ledger.Report) Verdict {
	lim := rep.Limits
	var blocked []Reason

	if lim.MaxBytes.Known && lim.MaxBytes.Value < n {
		short := n - lim.MaxBytes.Value
		blocked = append(blocked, Reason{
			Code:      CodeShmMax,
			Shortfall: short,
			Text: fmt.Sprintf("shmmax is %s, less than the requested %s (short by %s)",
				byteWord(lim.MaxBytes.Value), byteWord(n), byteWord(short)),
		})
	}

	totalBytes, totalSat, totalKnown := lim.TotalBytes()
	var room uint64
	if totalKnown && !totalSat && rep.TableKnown {
		if rep.Totals.Bytes < totalBytes {
			room = totalBytes - rep.Totals.Bytes
		}
		if room < n {
			short := n - room
			text := fmt.Sprintf("room left under shmall is %s (total %s minus %s in the table), less than the requested %s (short by %s)",
				byteWord(room), byteWord(totalBytes), byteWord(rep.Totals.Bytes), byteWord(n), byteWord(short))
			if rep.Totals.Bytes >= totalBytes {
				text = fmt.Sprintf("room left under shmall is 0 bytes (the table holds %s, at or above the shmall total %s), less than the requested %s (short by %s)",
					byteWord(rep.Totals.Bytes), byteWord(totalBytes), byteWord(n), byteWord(short))
			}
			blocked = append(blocked, Reason{Code: CodeShmAll, Shortfall: short, Text: text})
		}
	}

	if lim.MaxSegments.Known && rep.TableKnown && uint64(rep.Totals.Segments) >= lim.MaxSegments.Value {
		short := uint64(rep.Totals.Segments) + 1 - lim.MaxSegments.Value
		blocked = append(blocked, Reason{
			Code:      CodeShmMni,
			Shortfall: short,
			Text: fmt.Sprintf("the table already holds %d segments and shmmni is %d, so a new segment has no free slot (short by %s)",
				rep.Totals.Segments, lim.MaxSegments.Value, segmentWord(short)),
		})
	}

	if len(blocked) > 0 {
		return Verdict{State: Blocked, Reasons: blocked}
	}

	var unknown []Reason
	if !lim.MaxBytes.Known {
		unknown = append(unknown, Reason{Code: CodeShmMax, Text: "shmmax is unknown: " + lim.MaxBytes.Reason})
	}
	switch {
	case !lim.TotalPages.Known:
		unknown = append(unknown, Reason{Code: CodeShmAll, Text: "shmall is unknown: " + lim.TotalPages.Reason})
	case lim.PageSize <= 0:
		unknown = append(unknown, Reason{
			Code: CodePageSize,
			Text: fmt.Sprintf("page size is not known (%d bytes), so shmall pages cannot be converted to bytes", lim.PageSize),
		})
	case totalSat:
		unknown = append(unknown, Reason{
			Code: CodeShmAllSaturated,
			Text: fmt.Sprintf("shmall %d pages of %d bytes saturate at 2^64-1 bytes, so the room left under it cannot be computed",
				lim.TotalPages.Value, lim.PageSize),
		})
	}
	if !lim.MaxSegments.Known {
		unknown = append(unknown, Reason{Code: CodeShmMni, Text: "shmmni is unknown: " + lim.MaxSegments.Reason})
	}
	if !rep.TableKnown {
		unknown = append(unknown, Reason{Code: CodeShmTable, Text: "the shm table is unknown: " + rep.TableReason})
	}
	if len(unknown) > 0 {
		return Verdict{State: Unknown, Reasons: unknown}
	}

	return Verdict{
		State: Fits,
		Summary: fmt.Sprintf("shmmax %s, shmall room %s, segments %d of %d used",
			byteWord(lim.MaxBytes.Value), byteWord(room), rep.Totals.Segments, lim.MaxSegments.Value),
	}
}

// judgePosix answers "would a new N-byte file in /dev/shm fit?". Only the
// measured statfs avail decides; the declared size= option is a note, not a
// ceiling.
func judgePosix(n uint64, pos posixshm.Report) Verdict {
	st := pos.Stat
	note := sizeNote(n, pos.Compare)
	if !st.Known {
		return Verdict{
			State:   Unknown,
			Reasons: []Reason{{Code: CodeStatfs, Text: "statfs is unknown: " + st.Reason}},
			Note:    note,
		}
	}
	switch {
	case st.AvailSat:
		return Verdict{
			State:   Fits,
			Summary: fmt.Sprintf("statfs avail is saturated at 2^64-1 bytes, a lower bound above the requested %s", byteWord(n)),
			Note:    note,
		}
	case st.Avail >= n:
		return Verdict{
			State: Fits,
			Summary: fmt.Sprintf("statfs avail %s >= the requested %s",
				byteWord(st.Avail), byteWord(n)),
			Note: note,
		}
	default:
		short := n - st.Avail
		return Verdict{
			State: Blocked,
			Reasons: []Reason{{
				Code:      CodeAvail,
				Shortfall: short,
				Text: fmt.Sprintf("statfs avail is %s, less than the requested %s (short by %s)",
					byteWord(st.Avail), byteWord(n), byteWord(short)),
			}},
			Note: note,
		}
	}
}

// sizeNote turns the declared size= comparison into an explanation. It is
// deliberately only a note: a declared size= value is not a hard ceiling, so
// it never changes the verdict in either direction.
func sizeNote(n uint64, c posixshm.SizeCompare) string {
	const tail = "size= is a declared value, not a hard ceiling, and does not change this verdict"
	switch c.State {
	case posixshm.SizeEqual:
		return fmt.Sprintf("the mount declares size=%s = %s; %s", c.DeclaredText, byteWord(c.DeclaredBytes), tail)
	case posixshm.SizeDiffers:
		if c.DeclaredBytes < n {
			return fmt.Sprintf("the mount declares size=%s = %s, which is below the requested %s; %s",
				c.DeclaredText, byteWord(c.DeclaredBytes), byteWord(n), tail)
		}
		return fmt.Sprintf("the mount declares size=%s = %s; %s", c.DeclaredText, byteWord(c.DeclaredBytes), tail)
	case posixshm.SizeUnconvertible:
		return fmt.Sprintf("the mount declares size=%s, which is not a byte count; %s", c.DeclaredText, tail)
	default:
		return ""
	}
}

func byteWord(n uint64) string {
	if n == 1 {
		return "1 byte"
	}
	return fmt.Sprintf("%d bytes", n)
}

func segmentWord(n uint64) string {
	if n == 1 {
		return "1 segment"
	}
	return fmt.Sprintf("%d segments", n)
}
