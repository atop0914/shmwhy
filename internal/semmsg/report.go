// Package semmsg builds the two System V IPC families that are not shared
// memory: semaphore sets and message queues. It follows the same rules as the
// shm ledger — strict parsing, unknown is not zero, an unreadable table makes
// the report incomplete — while staying deliberately separate from it: these
// counts never enter the shm totals and the -want verdict never judges them.
package semmsg

import (
	"math"
	"path/filepath"
	"sort"

	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/sysvipc"
)

// SemUIDRow is the semaphore table grouped by the owner uid in the table.
type SemUIDRow struct {
	UID     uint32
	Sets    int
	Sems    uint64
	SemsSat bool
}

// MsgUIDRow is the message-queue table grouped by the owner uid.
type MsgUIDRow struct {
	UID       uint32
	Queues    int
	CBytes    uint64
	CBytesSat bool
}

// SemReport is the semaphore family: the kernel.sem group, the parsed table
// and the per-uid tally. Known=false means the table could not be read or
// parsed; Reason then says why and no count may be claimed.
type SemReport struct {
	Limits  limits.Sem
	Known   bool
	Reason  string
	Rows    []sysvipc.Sem
	Sets    int
	Sems    uint64
	SemsSat bool
	ByUID   []SemUIDRow
}

// MsgReport is the message-queue family. Known=false is the same "table
// unknown" state as SemReport.
type MsgReport struct {
	Limits    limits.Msg
	Known     bool
	Reason    string
	Rows      []sysvipc.Msg
	Queues    int
	CBytes    uint64
	CBytesSat bool
	ByUID     []MsgUIDRow
}

// Report is the two families plus the problems that make the overall report
// incomplete. Complete() is false whenever a table or limit could not be read
// or parsed: unknown is never zero.
type Report struct {
	Sem      SemReport
	Msg      MsgReport
	Problems []string
}

// Complete reports whether every input these sections rely on was read.
func (r Report) Complete() bool { return len(r.Problems) == 0 }

// Input is the raw material: both table bodies with their read errors, both
// limit groups, and the proc root used to name a table that failed to parse.
type Input struct {
	Proc string

	SemTable    []byte
	SemTableErr error
	SemLimits   limits.Sem

	MsgTable    []byte
	MsgTableErr error
	MsgLimits   limits.Msg
}

// Build assembles the two families. A read or parse failure leaves the table
// unknown (never a partial or empty one) and adds a problem naming the family
// and the source path.
func Build(in Input) Report {
	sem := buildSem(in)
	msg := buildMsg(in)
	var problems []string
	if !in.SemLimits.Known {
		problems = append(problems, "sem limits (kernel.sem): "+orUnknown(in.SemLimits.Reason))
	}
	if sem.Reason != "" {
		problems = append(problems, "sem table: "+sem.Reason)
	}
	for _, q := range []struct {
		name string
		q    limits.Quantity
	}{
		{"msgmni", in.MsgLimits.MaxQueues},
		{"msgmax", in.MsgLimits.MaxMsgBytes},
		{"msgmnb", in.MsgLimits.MaxQueueBytes},
	} {
		if !q.q.Known {
			problems = append(problems, "msg "+q.name+": "+orUnknown(q.q.Reason))
		}
	}
	if msg.Reason != "" {
		problems = append(problems, "msg table: "+msg.Reason)
	}
	return Report{Sem: sem, Msg: msg, Problems: problems}
}

func orUnknown(reason string) string {
	if reason == "" {
		return "reason not recorded"
	}
	return reason
}

func buildSem(in Input) SemReport {
	rep := SemReport{Limits: in.SemLimits}
	switch {
	case in.SemTableErr != nil:
		rep.Reason = in.SemTableErr.Error()
		return rep
	default:
		tbl, err := sysvipc.ParseSemTable(in.SemTable)
		if err != nil {
			rep.Reason = filepath.Join(in.Proc, "sysvipc", "sem") + ": " + err.Error()
			return rep
		}
		rep.Known = true
		rep.Rows = make([]sysvipc.Sem, len(tbl.Rows))
		copy(rep.Rows, tbl.Rows)
	}
	sort.Slice(rep.Rows, func(i, j int) bool { return rep.Rows[i].SemID < rep.Rows[j].SemID })

	byUID := map[uint32]*SemUIDRow{}
	for _, s := range rep.Rows {
		rep.Sets++
		rep.Sems, rep.SemsSat = satAdd(rep.Sems, uint64(s.NSems), rep.SemsSat)
		row := byUID[s.UID]
		if row == nil {
			row = &SemUIDRow{UID: s.UID}
			byUID[s.UID] = row
		}
		row.Sets++
		row.Sems, row.SemsSat = satAdd(row.Sems, uint64(s.NSems), row.SemsSat)
	}
	rep.ByUID = make([]SemUIDRow, 0, len(byUID))
	for _, row := range byUID {
		rep.ByUID = append(rep.ByUID, *row)
	}
	// Fixed order: sets descending, then semaphores descending, then uid
	// ascending. Ties on the first two keys never depend on map iteration.
	sort.Slice(rep.ByUID, func(i, j int) bool {
		a, b := rep.ByUID[i], rep.ByUID[j]
		if a.Sets != b.Sets {
			return a.Sets > b.Sets
		}
		if a.Sems != b.Sems {
			return a.Sems > b.Sems
		}
		return a.UID < b.UID
	})
	return rep
}

func buildMsg(in Input) MsgReport {
	rep := MsgReport{Limits: in.MsgLimits}
	switch {
	case in.MsgTableErr != nil:
		rep.Reason = in.MsgTableErr.Error()
		return rep
	default:
		tbl, err := sysvipc.ParseMsgTable(in.MsgTable)
		if err != nil {
			rep.Reason = filepath.Join(in.Proc, "sysvipc", "msg") + ": " + err.Error()
			return rep
		}
		rep.Known = true
		rep.Rows = make([]sysvipc.Msg, len(tbl.Rows))
		copy(rep.Rows, tbl.Rows)
	}
	sort.Slice(rep.Rows, func(i, j int) bool { return rep.Rows[i].MsgID < rep.Rows[j].MsgID })

	byUID := map[uint32]*MsgUIDRow{}
	for _, m := range rep.Rows {
		rep.Queues++
		rep.CBytes, rep.CBytesSat = satAdd(rep.CBytes, m.CBytes, rep.CBytesSat)
		row := byUID[m.UID]
		if row == nil {
			row = &MsgUIDRow{UID: m.UID}
			byUID[m.UID] = row
		}
		row.Queues++
		row.CBytes, row.CBytesSat = satAdd(row.CBytes, m.CBytes, row.CBytesSat)
	}
	rep.ByUID = make([]MsgUIDRow, 0, len(byUID))
	for _, row := range byUID {
		rep.ByUID = append(rep.ByUID, *row)
	}
	// Fixed order: queued bytes descending, then queue count descending, then
	// uid ascending.
	sort.Slice(rep.ByUID, func(i, j int) bool {
		a, b := rep.ByUID[i], rep.ByUID[j]
		if a.CBytes != b.CBytes {
			return a.CBytes > b.CBytes
		}
		if a.Queues != b.Queues {
			return a.Queues > b.Queues
		}
		return a.UID < b.UID
	})
	return rep
}

// satAdd adds b to a without wrapping. once reports whether the total was
// already saturated, in which case the result stays at 2^64-1.
func satAdd(a, b uint64, once bool) (uint64, bool) {
	if once || a > math.MaxUint64-b {
		return math.MaxUint64, true
	}
	return a + b, false
}
