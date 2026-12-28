package semmsg

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/limits"
)

const semHeader = "       key      semid perms      nsems   uid   gid  cuid  cgid      otime      ctime"
const msgHeader = "       key      msqid perms      cbytes       qnum lspid lrpid   uid   gid  cuid  cgid      stime      rtime      ctime"

func semRow(key, id, perms, nsems, uid string) string {
	return strings.Join([]string{key, id, perms, nsems, uid, uid, uid, uid, "100", "100"}, "  ")
}

func msgRow(key, id, perms, cbytes, qnum, uid string) string {
	return strings.Join([]string{key, id, perms, cbytes, qnum, "10", "11", uid, uid, uid, uid, "100", "0", "100"}, "  ")
}

func semTable(rows ...string) []byte {
	return []byte(semHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func msgTable(rows ...string) []byte {
	return []byte(msgHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func knownSemLimits() limits.Sem {
	return limits.Sem{Known: true, MaxSemsPerSet: 32000, MaxSems: 1024000000, MaxOpsPerCall: 500, MaxSets: 32000}
}

func knownMsgLimits() limits.Msg {
	return limits.Msg{
		MaxQueues:     limits.Quantity{Known: true, Value: 32000},
		MaxMsgBytes:   limits.Quantity{Known: true, Value: 8192},
		MaxQueueBytes: limits.Quantity{Known: true, Value: 16384},
	}
}

func goodInput() Input {
	return Input{
		Proc:      "/proc",
		SemTable:  semTable(),
		SemLimits: knownSemLimits(),
		MsgTable:  msgTable(),
		MsgLimits: knownMsgLimits(),
	}
}

func TestBuildEmptyTablesAreKnownZeroAndComplete(t *testing.T) {
	rep := Build(goodInput())
	if !rep.Complete() {
		t.Fatalf("empty known tables must be complete, problems=%v", rep.Problems)
	}
	if !rep.Sem.Known || len(rep.Sem.Rows) != 0 || rep.Sem.Sets != 0 || rep.Sem.Sems != 0 || len(rep.Sem.ByUID) != 0 {
		t.Errorf("sem = %+v, want known with 0 sets", rep.Sem)
	}
	if !rep.Msg.Known || len(rep.Msg.Rows) != 0 || rep.Msg.Queues != 0 || rep.Msg.CBytes != 0 || len(rep.Msg.ByUID) != 0 {
		t.Errorf("msg = %+v, want known with 0 queues", rep.Msg)
	}
}

func TestBuildSemRowsTotalsAndByUID(t *testing.T) {
	in := goodInput()
	in.SemTable = semTable(
		semRow("5", "3", "600", "4", "1000"),
		semRow("305419896", "0", "600", "2", "0"),
		semRow("0", "1", "644", "1", "1000"),
		semRow("0", "2", "600", "7", "0"),
	)
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("complete report has problems: %v", rep.Problems)
	}
	s := rep.Sem
	if !s.Known {
		t.Fatalf("sem table should be known: %s", s.Reason)
	}
	if s.Sets != 4 || s.Sems != 14 || s.SemsSat {
		t.Errorf("totals = sets %d sems %d sat %v, want 4/14/false", s.Sets, s.Sems, s.SemsSat)
	}
	// Rows sorted by semid ascending regardless of table order.
	if got := []int{s.Rows[0].SemID, s.Rows[1].SemID, s.Rows[2].SemID, s.Rows[3].SemID}; got[0] != 0 || got[1] != 1 || got[2] != 2 || got[3] != 3 {
		t.Errorf("rows not sorted by semid: %v", got)
	}
	if s.Rows[0].Key != 0x12345678 || s.Rows[0].NSems != 2 || s.Rows[0].UID != 0 {
		t.Errorf("first row = %+v", s.Rows[0])
	}
	// Orders: sets desc, sems desc, uid asc.
	// uid 0: 2 sets, 9 sems; uid 1000: 2 sets, 5 sems.
	if len(s.ByUID) != 2 {
		t.Fatalf("ByUID = %+v", s.ByUID)
	}
	if s.ByUID[0].UID != 0 || s.ByUID[0].Sets != 2 || s.ByUID[0].Sems != 9 {
		t.Errorf("ByUID[0] = %+v, want uid 0 sets 2 sems 9", s.ByUID[0])
	}
	if s.ByUID[1].UID != 1000 || s.ByUID[1].Sets != 2 || s.ByUID[1].Sems != 5 {
		t.Errorf("ByUID[1] = %+v, want uid 1000 sets 2 sems 5", s.ByUID[1])
	}
}

func TestBuildSemByUIDTieBreaksBySetsThenUID(t *testing.T) {
	in := goodInput()
	in.SemTable = semTable(
		semRow("1", "0", "600", "7", "30"), // uid 30: 1 set, 7 sems
		semRow("2", "1", "600", "3", "20"), // uid 20: 1 set, 3 sems
		semRow("3", "2", "600", "3", "10"), // uid 10: 1 set, 3 sems (ties uid 20, lower uid first)
	)
	rep := Build(in)
	got := rep.Sem.ByUID
	if len(got) != 3 {
		t.Fatalf("ByUID = %+v", got)
	}
	// All sets==1: sems desc puts uid 30 first, uid 10 and 20 tie on sems
	// and are ordered by uid ascending.
	if got[0].UID != 30 || got[1].UID != 10 || got[2].UID != 20 {
		t.Errorf("ByUID order = %v, want [30 10 20]", []uint32{got[0].UID, got[1].UID, got[2].UID})
	}
}

func TestBuildMsgRowsTotalsAndByUID(t *testing.T) {
	in := goodInput()
	in.MsgTable = msgTable(
		msgRow("305419896", "2", "600", "5", "1", "1000"),
		msgRow("0", "0", "600", "100", "2", "0"),
		msgRow("0", "1", "640", "100", "1", "0"),
	)
	rep := Build(in)
	if !rep.Complete() {
		t.Fatalf("complete report has problems: %v", rep.Problems)
	}
	m := rep.Msg
	if !m.Known || m.Queues != 3 || m.CBytes != 205 || m.CBytesSat {
		t.Errorf("msg totals = %+v, want known queues 3 bytes 205", m)
	}
	if got := []int{m.Rows[0].MsgID, m.Rows[1].MsgID, m.Rows[2].MsgID}; got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Errorf("rows not sorted by msqid: %v", got)
	}
	if m.Rows[2].Key != 0x12345678 || m.Rows[2].CBytes != 5 || m.Rows[2].QNum != 1 || m.Rows[2].UID != 1000 {
		t.Errorf("last row = %+v", m.Rows[2])
	}
	// bytes desc: uid 0 (200) before uid 1000 (5).
	if len(m.ByUID) != 2 || m.ByUID[0].UID != 0 || m.ByUID[0].Queues != 2 || m.ByUID[0].CBytes != 200 {
		t.Errorf("ByUID[0] = %+v", m.ByUID)
	}
	if m.ByUID[1].UID != 1000 || m.ByUID[1].Queues != 1 || m.ByUID[1].CBytes != 5 {
		t.Errorf("ByUID[1] = %+v", m.ByUID[1])
	}
}

func TestBuildMsgByUIDTieBreaksByQueuesThenUID(t *testing.T) {
	in := goodInput()
	in.MsgTable = msgTable(
		msgRow("1", "0", "600", "10", "1", "30"), // uid 30: 1 queue, 10 bytes
		msgRow("2", "1", "600", "10", "1", "10"), // uid 10: 1 queue, 10 bytes (ties, lower uid first)
		msgRow("3", "2", "600", "10", "1", "20"), // uid 20: 1 queue, 10 bytes
		msgRow("4", "3", "600", "10", "1", "40"), // uid 40: 2 queues, 20 bytes total -> 20 bytes first
		msgRow("5", "4", "600", "10", "1", "40"),
	)
	rep := Build(in)
	got := rep.Msg.ByUID
	want := []uint32{40, 10, 20, 30}
	if len(got) != len(want) {
		t.Fatalf("ByUID = %+v", got)
	}
	for i, w := range want {
		if got[i].UID != w {
			t.Errorf("ByUID[%d].UID = %d, want %d (full=%+v)", i, got[i].UID, w, got)
		}
	}
}

func TestBuildSemTableReadErrorIsUnknownNotZero(t *testing.T) {
	in := goodInput()
	in.SemTable = nil
	in.SemTableErr = errors.New("open /proc/sysvipc/sem: permission denied")
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("unreadable sem table must make the report incomplete")
	}
	if rep.Sem.Known || rep.Sem.Reason != in.SemTableErr.Error() || len(rep.Sem.Rows) != 0 {
		t.Errorf("sem = %+v, want unknown with the read error", rep.Sem)
	}
	want := "sem table: open /proc/sysvipc/sem: permission denied"
	if len(rep.Problems) != 1 || rep.Problems[0] != want {
		t.Errorf("problems = %v, want [%q]", rep.Problems, want)
	}
	// Reverse: an unreadable sem table must not change msg.
	if !rep.Msg.Known || rep.Msg.Queues != 0 {
		t.Errorf("msg was affected by the sem table error: %+v", rep.Msg)
	}
}

func TestBuildSemTableParseErrorNamesSourceAndDropsAllRows(t *testing.T) {
	in := goodInput()
	in.Proc = "/captured/proc"
	in.SemTable = []byte(semHeader + "\n" + semRow("1", "0", "600", "1", "0") + "\n" + "broken row\n")
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("malformed sem table must make the report incomplete")
	}
	if rep.Sem.Known || len(rep.Sem.Rows) != 0 || rep.Sem.Sets != 0 {
		t.Errorf("malformed table must keep no rows: %+v", rep.Sem)
	}
	if !strings.Contains(rep.Sem.Reason, "/captured/proc/sysvipc/sem: line 3:") {
		t.Errorf("reason must name the source and line: %q", rep.Sem.Reason)
	}
	if len(rep.Problems) != 1 || !strings.HasPrefix(rep.Problems[0], "sem table: /captured/proc/sysvipc/sem: line 3:") {
		t.Errorf("problems = %v", rep.Problems)
	}
}

func TestBuildMsgTableParseErrorIsUnknownNotZero(t *testing.T) {
	in := goodInput()
	in.Proc = "/captured/proc"
	// One valid row followed by a row with a non-numeric cbytes: the valid
	// row must not survive as a partial ledger.
	in.MsgTable = []byte(msgHeader + "\n" + msgRow("1", "0", "600", "10", "1", "0") + "\n" +
		strings.Join([]string{"2", "1", "600", "x", "1", "2", "0", "0", "0", "0", "0", "1", "0", "1"}, " ") + "\n")
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("malformed msg table must make the report incomplete")
	}
	if rep.Msg.Known || len(rep.Msg.Rows) != 0 || rep.Msg.Queues != 0 || rep.Msg.CBytes != 0 {
		t.Errorf("malformed msg table must keep no rows: %+v", rep.Msg)
	}
	if len(rep.Problems) != 1 || !strings.HasPrefix(rep.Problems[0], "msg table: /captured/proc/sysvipc/msg: line 3: cbytes") {
		t.Errorf("problems = %v (reason=%q)", rep.Problems, rep.Msg.Reason)
	}
	if !rep.Sem.Known {
		t.Errorf("sem was affected by the msg table error: %+v", rep.Sem)
	}
}

func TestBuildLimitsProblemsAndOrder(t *testing.T) {
	in := goodInput()
	in.SemLimits = limits.Sem{Reason: "kernel.sem: 3 numbers, want 4 (SEMMSL SEMMNS SEMOPM SEMMNI)"}
	in.MsgLimits = limits.Msg{
		MaxQueues:     limits.Quantity{Reason: "open /proc/sys/kernel/msgmni: permission denied"},
		MaxMsgBytes:   limits.Quantity{Reason: "/proc/sys/kernel/msgmax: \"x\" is not a decimal number"},
		MaxQueueBytes: limits.Quantity{Known: true, Value: 16384},
	}
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("unknown limits must make the report incomplete")
	}
	want := []string{
		"sem limits (kernel.sem): kernel.sem: 3 numbers, want 4 (SEMMSL SEMMNS SEMOPM SEMMNI)",
		"msg msgmni: open /proc/sys/kernel/msgmni: permission denied",
		"msg msgmax: /proc/sys/kernel/msgmax: \"x\" is not a decimal number",
	}
	if len(rep.Problems) != len(want) {
		t.Fatalf("problems = %v, want %d entries", rep.Problems, len(want))
	}
	for i := range want {
		if rep.Problems[i] != want[i] {
			t.Errorf("problem %d = %q, want %q", i, rep.Problems[i], want[i])
		}
	}
	// Reverse: unknown limits never damage the tables themselves.
	if !rep.Sem.Known || !rep.Msg.Known {
		t.Errorf("tables should stay known when only limits are unknown: sem=%+v msg=%+v", rep.Sem, rep.Msg)
	}
	if rep.Msg.Limits.MaxQueueBytes.Known != true || rep.Msg.Limits.MaxQueues.Known {
		t.Errorf("one unknown msg sysctl must not touch the others: %+v", rep.Msg.Limits)
	}
}

func TestBuildMissingReasonsAreNeverEmpty(t *testing.T) {
	in := Input{Proc: "/proc"} // zero limits with empty reasons, missing tables
	rep := Build(in)
	if rep.Complete() {
		t.Fatal("zero input must be incomplete")
	}
	for _, p := range rep.Problems {
		if strings.HasSuffix(p, ": ") || strings.Contains(p, "  ") {
			t.Errorf("problem has an empty reason: %q", p)
		}
	}
	if len(rep.Problems) != 6 {
		t.Errorf("problems = %v, want 6 (sem limits, sem table, msgmni, msgmax, msgmnb, msg table)", rep.Problems)
	}
}

func TestBuildSaturatesSemaphoreCount(t *testing.T) {
	in := goodInput()
	// Each nsems equals MaxInt (the largest parseNonNegInt accepts); three of
	// them exceed 2^64-1 while any two still fit.
	big := "9223372036854775807"
	in.SemTable = semTable(
		semRow("1", "0", "600", big, "1"),
		semRow("2", "1", "600", big, "1"),
		semRow("3", "2", "600", big, "1"),
	)
	rep := Build(in)
	if !rep.Sem.Known {
		t.Fatalf("sem table should be known: %s", rep.Sem.Reason)
	}
	if rep.Sem.Sems != math.MaxUint64 || !rep.Sem.SemsSat {
		t.Errorf("sem totals = %d sat=%v, want MaxUint64 saturated", rep.Sem.Sems, rep.Sem.SemsSat)
	}
	if len(rep.Sem.ByUID) != 1 || rep.Sem.ByUID[0].Sems != math.MaxUint64 || !rep.Sem.ByUID[0].SemsSat {
		t.Errorf("by uid = %+v, want saturated at MaxUint64", rep.Sem.ByUID)
	}
}

func TestBuildSaturatesMessageBytes(t *testing.T) {
	in := goodInput()
	in.MsgTable = msgTable(
		msgRow("1", "0", "600", "18446744073709551615", "1", "7"),
		msgRow("2", "1", "600", "5", "1", "7"),
	)
	rep := Build(in)
	if !rep.Msg.Known {
		t.Fatalf("msg table should be known: %s", rep.Msg.Reason)
	}
	if rep.Msg.CBytes != math.MaxUint64 || !rep.Msg.CBytesSat {
		t.Errorf("msg bytes = %d sat=%v, want MaxUint64 saturated", rep.Msg.CBytes, rep.Msg.CBytesSat)
	}
}
