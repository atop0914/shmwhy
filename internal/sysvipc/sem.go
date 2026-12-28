package sysvipc

import (
	"fmt"
	"strings"
)

// semHeader is the exact column sequence /proc/sysvipc/sem prints before its
// rows (ipc/sem.c, sem_proc_show). Like the shm header it is checked column
// by column: a drifted header would silently mis-assign fields, so the whole
// table is rejected instead of guessed around.
var semHeader = []string{
	"key", "semid", "perms", "nsems", "uid", "gid", "cuid", "cgid", "otime", "ctime",
}

// Sem is one row of /proc/sysvipc/sem.
type Sem struct {
	Key   uint32 // IPC key; 0 means IPC_PRIVATE
	SemID int
	Mode  uint32 // perms column parsed as octal
	NSems int    // semaphores in this set
	UID   uint32
	GID   uint32
	CUID  uint32
	CGID  uint32
	OTime uint64 // last semop time
	CTime uint64 // creation time
}

// Perms is the permission part of the perms column.
func (s Sem) Perms() uint32 { return s.Mode & 0o777 }

// SemTable is the parsed semaphore table. Known=false means unreadable or
// malformed: the rows are not trustworthy and no count may be claimed.
type SemTable struct {
	Known  bool
	Reason string
	Rows   []Sem
}

// ParseSemTable parses a complete /proc/sysvipc/sem body: the header line and
// every row. Any ragged row, unknown column name or unparseable number fails
// the whole table — a row dropped here would be a set missing from the
// ledger, and a ledger that under-counts claims room that may not exist.
func ParseSemTable(data []byte) (SemTable, error) {
	lines := strings.Split(string(data), "\n")
	idx := 0
	for idx < len(lines) && strings.TrimSpace(lines[idx]) == "" {
		idx++
	}
	if idx == len(lines) {
		err := fmt.Errorf("empty table: no header line")
		return SemTable{Reason: err.Error()}, err
	}
	hdr := strings.Fields(lines[idx])
	if len(hdr) != len(semHeader) {
		err := fmt.Errorf("line %d: header has %d columns, want %d (%s)",
			idx+1, len(hdr), len(semHeader), strings.Join(semHeader, " "))
		return SemTable{Reason: err.Error()}, err
	}
	for i, want := range semHeader {
		if hdr[i] != want {
			err := fmt.Errorf("line %d: header column %d is %q, want %q", idx+1, i+1, hdr[i], want)
			return SemTable{Reason: err.Error()}, err
		}
	}
	var rows []Sem
	for j := idx + 1; j < len(lines); j++ {
		line := strings.TrimSpace(lines[j])
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != len(semHeader) {
			err := fmt.Errorf("line %d: %d fields, want %d", j+1, len(fields), len(semHeader))
			return SemTable{Reason: err.Error()}, err
		}
		sem, err := parseSemRow(fields)
		if err != nil {
			err = fmt.Errorf("line %d: %w", j+1, err)
			return SemTable{Reason: err.Error()}, err
		}
		rows = append(rows, sem)
	}
	return SemTable{Known: true, Rows: rows}, nil
}

// parseSemRow reads one row by the column positions ParseSemTable has already
// checked against semHeader.
func parseSemRow(f []string) (Sem, error) {
	var s Sem
	var err error
	if s.Key, err = parseKeyField(f[0]); err != nil {
		return s, err
	}
	if s.SemID, err = parseNonNegInt(f[1], "semid"); err != nil {
		return s, err
	}
	if s.Mode, err = parsePermsField(f[2]); err != nil {
		return s, err
	}
	if s.NSems, err = parseNonNegInt(f[3], "nsems"); err != nil {
		return s, err
	}
	if s.UID, err = parseUint32Field(f[4], "uid"); err != nil {
		return s, err
	}
	if s.GID, err = parseUint32Field(f[5], "gid"); err != nil {
		return s, err
	}
	if s.CUID, err = parseUint32Field(f[6], "cuid"); err != nil {
		return s, err
	}
	if s.CGID, err = parseUint32Field(f[7], "cgid"); err != nil {
		return s, err
	}
	if s.OTime, err = parseUintField(f[8], "otime"); err != nil {
		return s, err
	}
	if s.CTime, err = parseUintField(f[9], "ctime"); err != nil {
		return s, err
	}
	return s, nil
}
