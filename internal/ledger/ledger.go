// Package ledger builds the SysV shared-memory picture from three inputs: the
// kernel's shm table, the three limits, and the maps bodies of the processes
// that could be read. It is pure — bytes in, structured report out — so the
// attribution rules are testable against captured fixtures.
package ledger

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/maps"
	"github.com/atop0914/shmwhy/internal/sysvipc"
)

// Gap is a piece of the process scan that could not be read. A process that
// exited mid-scan is counted in Scan.Vanished instead: it is normal churn, not
// a gap. PID 0 means the process list itself could not be read.
type Gap struct {
	PID    int
	Reason string
}

// Subject names what could not be read.
func (g Gap) Subject() string {
	if g.PID == 0 {
		return "process list"
	}
	return "pid " + strconv.Itoa(g.PID)
}

// Scan is the raw maps input. Maps holds only the bodies that were readable.
type Scan struct {
	ProcsSeen int
	Maps      map[int][]byte
	Gaps      []Gap
	Vanished  int
}

// Segment state words, shared by the text and JSON reports so the two can
// never name the same row differently.
const (
	StateAttached          = "attached"
	StateUnattached        = "unattached"
	StateMarkedForDeletion = "marked-for-deletion"
)

// State names the row's state: marked-for-deletion wins over attached and
// attached wins over unattached.
func (r SegmentRow) State() string {
	switch {
	case r.Segment.Dest():
		return StateMarkedForDeletion
	case r.Segment.NAttch > 0:
		return StateAttached
	default:
		return StateUnattached
	}
}

// SegmentRow is one table row plus what the maps files could say about its
// holders. Attributed is false when the key cannot name a single segment
// (key 0: private, or removed by IPC_RMID); such rows carry a Note instead of
// a holder list.
type SegmentRow struct {
	Segment    sysvipc.Segment
	Attributed bool
	Holders    []int
	Note       string
}

// RemovedRef is a non-zero key that appears in some process's maps but in no
// table row. That is what a segment marked with IPC_RMID leaves behind: the
// kernel rewrites its key to 0 in the table while attached processes keep
// mapping the old name.
type RemovedRef struct {
	Key      uint32
	PIDs     []int
	Mappings int
}

// Totals is the byte and segment ledger.
type Totals struct {
	Segments          int
	Attached          int
	MarkedForDeletion int
	Unattached        int
	Impossible        int
	Bytes             uint64
	AttachedBytes     uint64
}

// UIDRow is the ledger grouped by the owner uid recorded in the table.
type UIDRow struct {
	UID           uint32
	Segments      int
	Attached      int
	Bytes         uint64
	AttachedBytes uint64
}

// MapSummary is what the maps scan saw, independent of the table. That way a
// failed table read still says how many process maps could be read.
type MapSummary struct {
	ProcsSeen       int
	ProcsRead       int
	ProcsVanished   int
	ProcsUnreadable int
	ListReason      string // non-empty when the process list itself could not be read
	PrivateMappings int
	PrivateHolders  []int
	RemovedRefs     []RemovedRef
	Malformed       int
}

// Report is the complete result. Complete() is false whenever something that
// the report would otherwise claim was not readable — the CLI turns that into
// its own exit code and prints the Problems list.
type Report struct {
	Limits      limits.Shm
	TableKnown  bool
	TableReason string
	Rows        []SegmentRow
	Totals      Totals
	ByUID       []UIDRow
	Maps        MapSummary
	Problems    []string
}

// Complete reports whether every input the report relies on was read.
func (r Report) Complete() bool { return len(r.Problems) == 0 }

type mapIndex struct {
	summary MapSummary
	keyPIDs map[uint32]map[int]struct{}
	keyMaps map[uint32]int
}

// Build assembles the report. The shm table is parsed strictly: a read or
// parse failure makes the table unknown — never an empty ledger.
func Build(lim limits.Shm, tableData []byte, tableErr error, scan Scan) Report {
	rep := Report{Limits: lim}
	ix := indexMaps(scan)
	rep.Maps = ix.summary

	if tableErr != nil {
		rep.TableReason = tableErr.Error()
	} else if segs, err := sysvipc.ParseShmTable(tableData); err != nil {
		rep.TableReason = err.Error()
	} else {
		rep.TableKnown = true
		rep.Rows, rep.Totals, rep.ByUID = buildTable(segs, ix)
		rep.Maps.RemovedRefs = removedRefs(segs, ix)
	}
	rep.Problems = collectProblems(lim, rep, scan.Gaps)
	return rep
}

func indexMaps(scan Scan) mapIndex {
	ix := mapIndex{keyPIDs: map[uint32]map[int]struct{}{}, keyMaps: map[uint32]int{}}
	ix.summary.ProcsSeen = scan.ProcsSeen
	ix.summary.ProcsVanished = scan.Vanished
	for _, g := range scan.Gaps {
		if g.PID == 0 {
			ix.summary.ListReason = g.Reason
			continue
		}
		ix.summary.ProcsUnreadable++
	}

	priv := map[int]struct{}{}
	for pid, data := range scan.Maps {
		ix.summary.ProcsRead++
		keyCounts, malformed := maps.ParseSYSV(data)
		ix.summary.Malformed += malformed
		for key, n := range keyCounts {
			ix.keyMaps[key] += n
			if ix.keyPIDs[key] == nil {
				ix.keyPIDs[key] = map[int]struct{}{}
			}
			ix.keyPIDs[key][pid] = struct{}{}
			if key == 0 {
				priv[pid] = struct{}{}
			}
		}
	}
	ix.summary.PrivateMappings = ix.keyMaps[0]
	ix.summary.PrivateHolders = sortedPIDs(priv)
	return ix
}

func buildTable(segs []sysvipc.Segment, ix mapIndex) ([]SegmentRow, Totals, []UIDRow) {
	rows := make([]SegmentRow, 0, len(segs))
	var totals Totals
	byUID := map[uint32]*UIDRow{}

	for _, seg := range segs {
		row := SegmentRow{Segment: seg}
		switch {
		case seg.Identifiable():
			row.Attributed = true
			row.Holders = sortedPIDs(ix.keyPIDs[seg.Key])
		case seg.Dest():
			row.Note = "not attributable (removed, key 0)"
		default:
			row.Note = "not attributable (private, key 0)"
		}
		rows = append(rows, row)

		totals.Segments++
		totals.Bytes += seg.Size
		if seg.NAttch > 0 {
			totals.Attached++
			totals.AttachedBytes += seg.Size
		}
		if seg.Dest() {
			totals.MarkedForDeletion++
			if seg.NAttch == 0 {
				// The kernel frees a segment at IPC_RMID when nothing is
				// attached, so this combination should not be observable.
				totals.Impossible++
			}
		}
		if seg.NAttch == 0 && !seg.Dest() {
			totals.Unattached++
		}

		uid := byUID[seg.UID]
		if uid == nil {
			uid = &UIDRow{UID: seg.UID}
			byUID[seg.UID] = uid
		}
		uid.Segments++
		uid.Bytes += seg.Size
		if seg.NAttch > 0 {
			uid.Attached++
			uid.AttachedBytes += seg.Size
		}
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i].Segment.ShmID < rows[j].Segment.ShmID })

	uids := make([]UIDRow, 0, len(byUID))
	for _, u := range byUID {
		uids = append(uids, *u)
	}
	sort.Slice(uids, func(i, j int) bool {
		if uids[i].Bytes != uids[j].Bytes {
			return uids[i].Bytes > uids[j].Bytes
		}
		if uids[i].Segments != uids[j].Segments {
			return uids[i].Segments > uids[j].Segments
		}
		return uids[i].UID < uids[j].UID
	})
	return rows, totals, uids
}

// removedRefs finds non-zero keys that maps names but the table does not
// list. Key 0 is excluded: /SYSV00000000 is the private-key name and can
// never be matched to a specific row.
func removedRefs(segs []sysvipc.Segment, ix mapIndex) []RemovedRef {
	known := map[uint32]struct{}{}
	for _, s := range segs {
		if s.Identifiable() {
			known[s.Key] = struct{}{}
		}
	}
	var out []RemovedRef
	for key, n := range ix.keyMaps {
		if key == 0 {
			continue
		}
		if _, ok := known[key]; ok {
			continue
		}
		out = append(out, RemovedRef{Key: key, PIDs: sortedPIDs(ix.keyPIDs[key]), Mappings: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func collectProblems(lim limits.Shm, rep Report, gaps []Gap) []string {
	var out []string
	for _, q := range []struct {
		name string
		q    limits.Quantity
	}{
		{"shmmax", lim.MaxBytes}, {"shmall", lim.TotalPages}, {"shmmni", lim.MaxSegments},
	} {
		if !q.q.Known {
			out = append(out, "shm "+q.name+": "+q.q.Reason)
		}
	}
	if !rep.TableKnown {
		out = append(out, "shm table: "+rep.TableReason)
	}
	for _, g := range gaps {
		out = append(out, g.Subject()+": "+g.Reason)
	}
	if rep.Maps.Malformed > 0 {
		out = append(out, fmt.Sprintf("%d /SYSV map name(s) do not have the kernel's /SYSV%%08x shape", rep.Maps.Malformed))
	}
	if rep.TableKnown && rep.Totals.Impossible > 0 {
		out = append(out, fmt.Sprintf("%d row(s) are marked for deletion with 0 attachments; the kernel frees such a segment at IPC_RMID, so the table changed while it was read or is not what it claims", rep.Totals.Impossible))
	}
	return out
}

func sortedPIDs(set map[int]struct{}) []int {
	out := make([]int, 0, len(set))
	for pid := range set {
		out = append(out, pid)
	}
	sort.Ints(out)
	return out
}
