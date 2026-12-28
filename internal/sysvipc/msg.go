package sysvipc

import (
	"fmt"
	"strings"
)

// msgHeader is the exact column sequence /proc/sysvipc/msg prints before its
// rows (ipc/msg.c, msg_proc_show). It is checked column by column for the
// same reason as semHeader.
var msgHeader = []string{
	"key", "msqid", "perms", "cbytes", "qnum", "lspid", "lrpid",
	"uid", "gid", "cuid", "cgid", "stime", "rtime", "ctime",
}

// Msg is one row of /proc/sysvipc/msg.
type Msg struct {
	Key    uint32 // IPC key; 0 means IPC_PRIVATE
	MsgID  int
	Mode   uint32 // perms column parsed as octal
	CBytes uint64 // bytes currently in the queue
	QNum   int    // messages currently in the queue
	LSPid  int    // pid of the last msgsnd
	LRPid  int    // pid of the last msgrcv
	UID    uint32
	GID    uint32
	CUID   uint32
	CGID   uint32
	STime  uint64 // last msgsnd time
	RTime  uint64 // last msgrcv time
	CTime  uint64 // creation time
}

// Perms is the permission part of the perms column.
func (m Msg) Perms() uint32 { return m.Mode & 0o777 }

// MsgTable is the parsed message-queue table. Known=false means unreadable
// or malformed: no queue count or byte total may be claimed from it.
type MsgTable struct {
	Known  bool
	Reason string
	Rows   []Msg
}

// ParseMsgTable parses a complete /proc/sysvipc/msg body: the header line and
// every row. Strictness matches the shm table: any malformed row fails the
// whole table instead of being skipped.
func ParseMsgTable(data []byte) (MsgTable, error) {
	lines := strings.Split(string(data), "\n")
	idx := 0
	for idx < len(lines) && strings.TrimSpace(lines[idx]) == "" {
		idx++
	}
	if idx == len(lines) {
		err := fmt.Errorf("empty table: no header line")
		return MsgTable{Reason: err.Error()}, err
	}
	hdr := strings.Fields(lines[idx])
	if len(hdr) != len(msgHeader) {
		err := fmt.Errorf("line %d: header has %d columns, want %d (%s)",
			idx+1, len(hdr), len(msgHeader), strings.Join(msgHeader, " "))
		return MsgTable{Reason: err.Error()}, err
	}
	for i, want := range msgHeader {
		if hdr[i] != want {
			err := fmt.Errorf("line %d: header column %d is %q, want %q", idx+1, i+1, hdr[i], want)
			return MsgTable{Reason: err.Error()}, err
		}
	}
	var rows []Msg
	for j := idx + 1; j < len(lines); j++ {
		line := strings.TrimSpace(lines[j])
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != len(msgHeader) {
			err := fmt.Errorf("line %d: %d fields, want %d", j+1, len(fields), len(msgHeader))
			return MsgTable{Reason: err.Error()}, err
		}
		msg, err := parseMsgRow(fields)
		if err != nil {
			err = fmt.Errorf("line %d: %w", j+1, err)
			return MsgTable{Reason: err.Error()}, err
		}
		rows = append(rows, msg)
	}
	return MsgTable{Known: true, Rows: rows}, nil
}

// parseMsgRow reads one row by the column positions ParseMsgTable has already
// checked against msgHeader.
func parseMsgRow(f []string) (Msg, error) {
	var m Msg
	var err error
	if m.Key, err = parseKeyField(f[0]); err != nil {
		return m, err
	}
	if m.MsgID, err = parseNonNegInt(f[1], "msqid"); err != nil {
		return m, err
	}
	if m.Mode, err = parsePermsField(f[2]); err != nil {
		return m, err
	}
	if m.CBytes, err = parseUintField(f[3], "cbytes"); err != nil {
		return m, err
	}
	if m.QNum, err = parseNonNegInt(f[4], "qnum"); err != nil {
		return m, err
	}
	if m.LSPid, err = parseNonNegInt(f[5], "lspid"); err != nil {
		return m, err
	}
	if m.LRPid, err = parseNonNegInt(f[6], "lrpid"); err != nil {
		return m, err
	}
	if m.UID, err = parseUint32Field(f[7], "uid"); err != nil {
		return m, err
	}
	if m.GID, err = parseUint32Field(f[8], "gid"); err != nil {
		return m, err
	}
	if m.CUID, err = parseUint32Field(f[9], "cuid"); err != nil {
		return m, err
	}
	if m.CGID, err = parseUint32Field(f[10], "cgid"); err != nil {
		return m, err
	}
	if m.STime, err = parseUintField(f[11], "stime"); err != nil {
		return m, err
	}
	if m.RTime, err = parseUintField(f[12], "rtime"); err != nil {
		return m, err
	}
	if m.CTime, err = parseUintField(f[13], "ctime"); err != nil {
		return m, err
	}
	return m, nil
}
