package reportjson

import (
	"fmt"
	"math"
	"strings"

	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/shmfiles"
)

// ScopeKind names what a UIDView is scoped to. Only one value exists today
// and the contract repeats it, so a new scope cannot slip in unnoticed.
type ScopeKind string

// ScopeKindUID is a slice for one uid in one measured directory.
const ScopeKindUID ScopeKind = "uid"

// Allowed lists every value the field may take.
func (ScopeKind) Allowed() []string { return []string{string(ScopeKindUID)} }

// UIDView is a self-contained, per-UID slice of the shared-memory picture:
// the System V shm segments owned by one uid and the files in one measured
// directory whose owner is that uid, each with the facts already used
// elsewhere in the document.
//
// It is a slice, not a ledger total and not a budget: System V ceilings are
// namespace-wide, so this view never answers fits or blocked for a uid and
// carries no want, probe or verdict field at all.
//
// unknown is never zero: a segment list that could not be read is null with
// a reason, a file list that could not be read is null with a reason, and a
// file nobody owns is counted in unknown_owner_files rather than dropped.
type UIDView struct {
	SchemaVersion int         `json:"schema_version"`
	Scope         UIDScope    `json:"scope"`
	Status        int         `json:"status"` // 0 or 3, never 1: a slice never judges a verdict
	Segments      UIDSegments `json:"segments"`
	Files         UIDFiles    `json:"files"`
	Incomplete    []string    `json:"incomplete"` // [] when the slice and the report under it are complete
}

// UIDScope names the uid and the measured directory this view speaks about.
type UIDScope struct {
	Kind   ScopeKind `json:"kind"`
	UID    uint32    `json:"uid"`
	DevShm string    `json:"devshm"`
}

// UIDSegments is the System V slice: the ledger rows whose uid column is
// this uid plus their tally. When the shm table is unknown the rows are null
// and every number is null with the table's reason — never [] and never 0.
type UIDSegments struct {
	TableKnown    bool         `json:"table_known"`
	TableReason   string       `json:"table_reason"`
	Segments      NullableUint `json:"segments"` // null when table_known is false
	Attached      NullableUint `json:"attached"`
	Bytes         NullableUint `json:"bytes"`
	AttachedBytes NullableUint `json:"attached_bytes"`
	Rows          []SegmentRow `json:"rows"` // null when table_known is false, [] when known and none for this uid
}

// UIDFiles is the POSIX file slice: the files in one measured directory
// whose owner uid is this uid, plus their tally. Known is false when the
// directory listing or the process scan was not complete enough to claim a
// list; Files and every tally are then null with Reason. UnknownOwnerFiles
// counts files whose owner could not be determined at all: they cannot be
// attributed to any uid, could belong to this one, and are always disclosed
// here rather than dropped.
type UIDFiles struct {
	DevShm            string       `json:"devshm"`
	Known             bool         `json:"known"`
	Reason            string       `json:"reason"` // non-empty exactly when known is false
	EntriesKnown      bool         `json:"entries_known"`
	EntriesReason     string       `json:"entries_reason"`
	ScanIncomplete    bool         `json:"scan_incomplete"`
	UnknownOwnerFiles int          `json:"unknown_owner_files"` // could belong to this uid; never attributed
	Files             []FileJSON   `json:"files"`               // null when known is false, [] when known and none for this uid
	FilesCount        NullableUint `json:"files_count"`
	Named             NullableUint `json:"named_files"`
	Unlinked          NullableUint `json:"unlinked_files"`
	Bytes             NullableUint `json:"bytes"`
	BytesSat          NullableBool `json:"bytes_saturated"`
	PageUpperBound    NullableUint `json:"page_upper_bound_bytes"`
	PageUpperBoundSat NullableBool `json:"page_upper_bound_saturated"`
}

const (
	reasonUIDFileSize = "a file owned by this uid has an unknown size, so the bytes of this uid cannot be summed"
	reasonUIDFilePage = "a file owned by this uid has no page upper bound"
)

// BuildUIDView slices the same report values the Document is built from.
// Nothing is re-measured; the ledger, sem/msg, posix and files inputs are
// the ones the full report of the same target already carries. Want and
// Probe are deliberately ignored: a uid view never judges a verdict.
func BuildUIDView(in Input, uid uint32) UIDView {
	devshm := in.Posix.DevShm
	if devshm == "" {
		devshm = in.Files.DevShm
	}
	v := UIDView{
		SchemaVersion: SchemaVersion,
		Scope:         UIDScope{Kind: ScopeKindUID, UID: uid, DevShm: devshm},
		Segments:      uidSegments(in.Ledger, uid),
		Files:         uidFiles(in.Files, uid),
		Incomplete:    make([]string, 0),
	}

	// The problems under the slice are copied in the same order the
	// Document.incomplete list uses, so the two reports never disagree.
	for _, p := range in.Ledger.Problems {
		v.Incomplete = append(v.Incomplete, p)
	}
	for _, p := range in.SemMsg.Problems {
		v.Incomplete = append(v.Incomplete, p)
	}
	for _, p := range in.Posix.Problems {
		v.Incomplete = append(v.Incomplete, p)
	}
	for _, p := range in.Files.Problems {
		v.Incomplete = append(v.Incomplete, p)
	}

	// Unknowns the slice itself introduces are appended after them, each
	// naming the uid so one line explains another.
	var viewUnknowns []string
	if !v.Segments.TableKnown {
		viewUnknowns = append(viewUnknowns, fmt.Sprintf(
			"uid view: the System V shm table is unknown, so the segments of uid %d are unknown: %s",
			uid, reasonOr(v.Segments.TableReason, noReason)))
	}
	if !v.Files.Known {
		viewUnknowns = append(viewUnknowns, fmt.Sprintf(
			"uid view: the file list of uid %d in %s is unknown: %s",
			uid, v.Files.DevShm, reasonOr(v.Files.Reason, noReason)))
	}
	if len(in.Files.Problems) > 0 {
		viewUnknowns = append(viewUnknowns, fmt.Sprintf(
			"uid view: the file ledger reported problems that may hide files owned by uid %d: %s",
			uid, strings.Join(in.Files.Problems, "; ")))
	}
	if v.Files.UnknownOwnerFiles > 0 {
		viewUnknowns = append(viewUnknowns, fmt.Sprintf(
			"uid view: %d file(s) have an unknown owner and cannot be attributed to uid %d or any other uid; they could belong to any uid",
			v.Files.UnknownOwnerFiles, uid))
	}
	if v.Files.Known {
		viewUnknowns = append(viewUnknowns, uidTallyUnknowns(v.Files, uid)...)
	}
	v.Incomplete = append(v.Incomplete, viewUnknowns...)

	complete := in.Ledger.Complete() && in.SemMsg.Complete() && in.Posix.Complete() && in.Files.Complete()
	if complete && len(viewUnknowns) == 0 {
		v.Status = 0
	} else {
		v.Status = 3
	}
	return v
}

// uidTallyUnknowns names every tally the file slice could not compute even
// though the list itself is known: a null number must say why.
func uidTallyUnknowns(f UIDFiles, uid uint32) []string {
	var out []string
	if _, ok := f.Bytes.Value(); !ok {
		out = append(out, fmt.Sprintf("uid view: the bytes of uid %d are unknown: %s", uid, reasonOr(f.Bytes.Reason(), noReason)))
	}
	if _, ok := f.PageUpperBound.Value(); !ok {
		out = append(out, fmt.Sprintf("uid view: the page upper bound of uid %d is unknown: %s", uid, reasonOr(f.PageUpperBound.Reason(), noReason)))
	}
	return out
}

func uidSegments(r ledger.Report, uid uint32) UIDSegments {
	sec := UIDSegments{TableKnown: r.TableKnown}
	if !r.TableKnown {
		reason := reasonOr(r.TableReason, noReason)
		sec.TableReason = reason
		sec.Segments = UnknownUint(reason)
		sec.Attached = UnknownUint(reason)
		sec.Bytes = UnknownUint(reason)
		sec.AttachedBytes = UnknownUint(reason)
		return sec
	}
	sec.Segments = KnownUint(0)
	sec.Attached = KnownUint(0)
	sec.Bytes = KnownUint(0)
	sec.AttachedBytes = KnownUint(0)
	for _, u := range r.ByUID {
		if u.UID != uid {
			continue
		}
		sec.Segments = KnownUint(uint64(u.Segments))
		sec.Attached = KnownUint(uint64(u.Attached))
		sec.Bytes = KnownUint(u.Bytes)
		sec.AttachedBytes = KnownUint(u.AttachedBytes)
		break
	}
	sec.Rows = make([]SegmentRow, 0)
	for _, row := range r.Rows {
		if row.Segment.UID != uid {
			continue
		}
		sec.Rows = append(sec.Rows, segmentRowJSON(row))
	}
	return sec
}

func uidFiles(r shmfiles.Report, uid uint32) UIDFiles {
	sec := UIDFiles{
		DevShm:            r.DevShm,
		EntriesKnown:      r.EntriesKnown,
		EntriesReason:     r.EntriesReason,
		ScanIncomplete:    r.ScanIncomplete,
		UnknownOwnerFiles: r.UnknownUIDCount,
	}
	if reason := uidFilesUnknownReason(r); reason != "" {
		sec.Reason = reason
		sec.FilesCount = UnknownUint(reason)
		sec.Named = UnknownUint(reason)
		sec.Unlinked = UnknownUint(reason)
		sec.Bytes = UnknownUint(reason)
		sec.BytesSat = UnknownBool(reason)
		sec.PageUpperBound = UnknownUint(reason)
		sec.PageUpperBoundSat = UnknownBool(reason)
		return sec
	}
	sec.Known = true
	sec.Files = make([]FileJSON, 0)
	named, unlinked := 0, 0
	bytesUnknown := ""
	pageUnknown := ""
	if !r.PagesKnown {
		pageUnknown = reasonPageSize
	}
	var totalBytes, totalPages uint64
	var bytesSat, pagesSat bool
	for _, f := range r.Files {
		if !f.UIDKnown || f.UID != uid {
			continue
		}
		if f.Named {
			named++
		} else {
			unlinked++
		}
		sec.Files = append(sec.Files, fileJSON(f, r.PagesKnown))
		if !f.SizeKnown && bytesUnknown == "" {
			bytesUnknown = reasonUIDFileSize
		}
		if f.SizeKnown {
			var s bool
			totalBytes, s = addSatUint(totalBytes, f.Size)
			bytesSat = bytesSat || s
		}
		if !f.PageKnown && pageUnknown == "" {
			pageUnknown = reasonUIDFilePage
		}
		if f.PageKnown {
			var s bool
			totalPages, s = addSatUint(totalPages, f.PageUpper)
			pagesSat = pagesSat || s
		}
	}
	sec.FilesCount = KnownUint(uint64(len(sec.Files)))
	sec.Named = KnownUint(uint64(named))
	sec.Unlinked = KnownUint(uint64(unlinked))
	if bytesUnknown != "" {
		sec.Bytes = UnknownUint(bytesUnknown)
		sec.BytesSat = UnknownBool(bytesUnknown)
	} else {
		sec.Bytes = KnownUint(totalBytes)
		sec.BytesSat = KnownBool(bytesSat)
	}
	if pageUnknown != "" {
		sec.PageUpperBound = UnknownUint(pageUnknown)
		sec.PageUpperBoundSat = UnknownBool(pageUnknown)
	} else {
		sec.PageUpperBound = KnownUint(totalPages)
		sec.PageUpperBoundSat = KnownBool(pagesSat)
	}
	return sec
}

// uidFilesUnknownReason says why the per-uid file list cannot be claimed: an
// unreadable directory listing or an incomplete process scan can hide files
// of any uid. Problems that do not hide the list itself (a file of unknown
// owner, for example) are disclosed separately and still force status 3.
func uidFilesUnknownReason(r shmfiles.Report) string {
	var parts []string
	if !r.EntriesKnown {
		parts = append(parts, "the directory listing is unknown: "+reasonOr(r.EntriesReason, noReason))
	}
	if r.ScanIncomplete {
		parts = append(parts, "the process and fd scan is incomplete: unlinked files owned by any uid may be missing")
	}
	return strings.Join(parts, "; ")
}

func addSatUint(a, b uint64) (uint64, bool) {
	if math.MaxUint64-a < b {
		return math.MaxUint64, true
	}
	return a + b, false
}
