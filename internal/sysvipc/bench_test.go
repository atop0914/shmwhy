package sysvipc

import (
	"fmt"
	"strconv"
	"testing"
)

// benchShmTable builds a table shaped exactly like /proc/sysvipc/shm with n
// rows: every row is a distinct segment with a distinct shmid.
func benchShmTable(n int) []byte {
	rows := make([]string, 0, n)
	for i := 0; i < n; i++ {
		f := namedFields()
		f[0] = strconv.Itoa(0x12340000 + i)
		f[1] = strconv.Itoa(i)
		rows = append(rows, rowOf(f))
	}
	return tableOf(rows...)
}

// benchSemTable builds a /proc/sysvipc/sem table with n rows.
func benchSemTable(n int) []byte {
	rows := make([]string, 0, n)
	for i := 0; i < n; i++ {
		f := semFields()
		f[0] = strconv.Itoa(0x12340000 + i)
		f[1] = strconv.Itoa(i)
		rows = append(rows, rowOf(f))
	}
	return semTableOf(rows...)
}

// benchMsgTable builds a /proc/sysvipc/msg table with n rows.
func benchMsgTable(n int) []byte {
	rows := make([]string, 0, n)
	for i := 0; i < n; i++ {
		f := msgFields()
		f[0] = strconv.Itoa(0x12340000 + i)
		f[1] = strconv.Itoa(i)
		rows = append(rows, rowOf(f))
	}
	return msgTableOf(rows...)
}

// The check helpers below are the benchmarks' premise assertions: a fixture
// that no longer parses to the expected shape must fail the benchmark before
// the timer starts, never be timed as a suspiciously fast rejection. They
// return errors (instead of calling b.Fatal) so tests can pin that a wrong
// shape is actually rejected.

func checkShmBench(data []byte, wantRows int) error {
	rows, err := ParseShmTable(data)
	if err != nil {
		return err
	}
	if len(rows) != wantRows {
		return fmt.Errorf("parsed %d rows, want %d", len(rows), wantRows)
	}
	if wantRows == 0 {
		return nil
	}
	if rows[0].ShmID != 0 || rows[0].Size != 4096 || rows[0].Perms() != 0o600 {
		return fmt.Errorf("row 0 = shmid %d size %d perms %o, want 0/4096/0600", rows[0].ShmID, rows[0].Size, rows[0].Perms())
	}
	if last := rows[len(rows)-1]; last.ShmID != wantRows-1 || last.Key != uint32(0x12340000+wantRows-1) {
		return fmt.Errorf("last row = shmid %d key %#x, want %d/%#x", last.ShmID, last.Key, wantRows-1, 0x12340000+wantRows-1)
	}
	return nil
}

func checkSemBench(data []byte, wantRows int) error {
	tbl, err := ParseSemTable(data)
	if err != nil {
		return err
	}
	if !tbl.Known || tbl.Reason != "" {
		return fmt.Errorf("known=%v reason=%q, want known with no reason", tbl.Known, tbl.Reason)
	}
	if len(tbl.Rows) != wantRows {
		return fmt.Errorf("parsed %d rows, want %d", len(tbl.Rows), wantRows)
	}
	if wantRows > 0 && (tbl.Rows[0].SemID != 0 || tbl.Rows[0].NSems != 1 || tbl.Rows[0].Perms() != 0o600) {
		return fmt.Errorf("row 0 = semid %d nsems %d perms %o, want 0/1/0600", tbl.Rows[0].SemID, tbl.Rows[0].NSems, tbl.Rows[0].Perms())
	}
	return nil
}

func checkMsgBench(data []byte, wantRows int) error {
	tbl, err := ParseMsgTable(data)
	if err != nil {
		return err
	}
	if !tbl.Known || tbl.Reason != "" {
		return fmt.Errorf("known=%v reason=%q, want known with no reason", tbl.Known, tbl.Reason)
	}
	if len(tbl.Rows) != wantRows {
		return fmt.Errorf("parsed %d rows, want %d", len(tbl.Rows), wantRows)
	}
	if wantRows > 0 && (tbl.Rows[0].MsgID != 0 || tbl.Rows[0].CBytes != 5 || tbl.Rows[0].QNum != 1) {
		return fmt.Errorf("row 0 = msqid %d cbytes %d qnum %d, want 0/5/1", tbl.Rows[0].MsgID, tbl.Rows[0].CBytes, tbl.Rows[0].QNum)
	}
	return nil
}

func BenchmarkParseShmTable1Row(b *testing.B) {
	data := benchShmTable(1)
	if err := checkShmBench(data, 1); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ParseShmTable(data)
	}
}

func BenchmarkParseShmTable64Rows(b *testing.B) {
	data := benchShmTable(64)
	if err := checkShmBench(data, 64); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ParseShmTable(data)
	}
}

func BenchmarkParseSemTable(b *testing.B) {
	data := benchSemTable(64)
	if err := checkSemBench(data, 64); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ParseSemTable(data)
	}
}

func BenchmarkParseMsgTable(b *testing.B) {
	data := benchMsgTable(64)
	if err := checkMsgBench(data, 64); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ParseMsgTable(data)
	}
}

func TestBenchPremisesRejectWrongShape(t *testing.T) {
	// Each premise check must accept the real fixture and reject a shape
	// that differs from what the benchmark claims to be timing.
	if err := checkShmBench(benchShmTable(64), 64); err != nil {
		t.Fatalf("64-row shm fixture rejected: %v", err)
	}
	if err := checkShmBench(benchShmTable(64), 63); err == nil {
		t.Error("checkShmBench accepted the wrong row count")
	}
	// A row that parses and has the right shmid/key/perms but a different
	// size: only the first-row size premise can reject it.
	f := namedFields()
	f[0] = strconv.FormatUint(0x12340000, 10)
	f[3] = "8192"
	if err := checkShmBench(tableOf(rowOf(f)), 1); err == nil {
		t.Error("checkShmBench accepted a row with size 8192")
	}
	if err := checkShmBench([]byte("not a table\n"), 1); err == nil {
		t.Error("checkShmBench accepted unparseable input")
	}
	if err := checkSemBench(benchSemTable(64), 64); err != nil {
		t.Fatalf("64-row sem fixture rejected: %v", err)
	}
	if err := checkSemBench(benchSemTable(64), 63); err == nil {
		t.Error("checkSemBench accepted the wrong row count")
	}
	if err := checkSemBench([]byte("garbage\n"), 0); err == nil {
		t.Error("checkSemBench accepted unparseable input")
	}
	if err := checkMsgBench(benchMsgTable(64), 64); err != nil {
		t.Fatalf("64-row msg fixture rejected: %v", err)
	}
	if err := checkMsgBench(benchMsgTable(64), 63); err == nil {
		t.Error("checkMsgBench accepted the wrong row count")
	}
	if err := checkMsgBench([]byte("garbage\n"), 0); err == nil {
		t.Error("checkMsgBench accepted unparseable input")
	}
}
