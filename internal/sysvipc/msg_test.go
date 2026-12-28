package sysvipc

import (
	"strings"
	"testing"
)

const testMsgHeader = "       key      msqid perms      cbytes       qnum lspid lrpid   uid   gid  cuid  cgid      stime      rtime      ctime"

// msgFields is one real row captured from /proc/sysvipc/msg: a 0600 queue
// holding one 5-byte message sent by pid 4242.
func msgFields() []string {
	return []string{
		"305419896", "0", "600", "5", "1", "4242", "0",
		"0", "0", "0", "0", "1797942961", "0", "1797942961",
	}
}

func msgTableOf(rows ...string) []byte {
	return []byte(testMsgHeader + "\n" + strings.Join(rows, "\n") + "\n")
}

func TestMsgHeaderMatchesKernelColumnOrder(t *testing.T) {
	want := "key msqid perms cbytes qnum lspid lrpid uid gid cuid cgid stime rtime ctime"
	if got := strings.Join(msgHeader, " "); got != want {
		t.Fatalf("msgHeader = %q, want %q", got, want)
	}
}

func TestParseMsgTableValid(t *testing.T) {
	second := []string{"0", "1", "600", "0", "0", "0", "0", "1000", "1000", "1000", "1000", "0", "0", "1797943000"}
	tbl, err := ParseMsgTable(msgTableOf(strings.Join(msgFields(), "   "), strings.Join(second, "  ")))
	if err != nil {
		t.Fatalf("ParseMsgTable: %v", err)
	}
	if !tbl.Known || tbl.Reason != "" {
		t.Fatalf("valid table reported Known=%v Reason=%q", tbl.Known, tbl.Reason)
	}
	if len(tbl.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(tbl.Rows))
	}
	m := tbl.Rows[0]
	if m.Key != 0x12345678 || m.MsgID != 0 || m.Mode != 0o600 || m.Perms() != 0o600 {
		t.Errorf("first msg = %+v", m)
	}
	if m.CBytes != 5 || m.QNum != 1 || m.LSPid != 4242 || m.LRPid != 0 {
		t.Errorf("first msg counts/pids = %+v", m)
	}
	if m.UID != 0 || m.STime != 1797942961 || m.RTime != 0 || m.CTime != 1797942961 {
		t.Errorf("first msg ids/times = %+v", m)
	}
	m2 := tbl.Rows[1]
	if m2.Key != 0 || m2.MsgID != 1 || m2.UID != 1000 || m2.CTime != 1797943000 {
		t.Errorf("second msg = %+v", m2)
	}
}

func TestParseMsgTableHeaderOnlyIsEmptyNotError(t *testing.T) {
	for _, in := range []string{testMsgHeader + "\n", "\n\n" + testMsgHeader + "\n", testMsgHeader + "\n\n"} {
		tbl, err := ParseMsgTable([]byte(in))
		if err != nil {
			t.Errorf("header-only table returned error: %v", err)
			continue
		}
		if !tbl.Known || len(tbl.Rows) != 0 || tbl.Reason != "" {
			t.Errorf("header-only table = %+v, want known and 0 rows", tbl)
		}
	}
}

func TestParseMsgTableRejectsBadInput(t *testing.T) {
	good := strings.Join(msgFields(), " ")
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", "no header line"},
		{"blank lines only", "\n\n", "no header line"},
		{"short header", "key msqid perms\n", "header has 3 columns, want 14"},
		{"extra header column", testMsgHeader + " extra\n", "header has 15 columns, want 14"},
		{"drifted column name", strings.Replace(testMsgHeader, "cbytes", "bytes", 1) + "\n", `header column 4 is "bytes", want "cbytes"`},
		{"swapped header columns", strings.Replace(testMsgHeader, "lspid lrpid", "lrpid lspid", 1) + "\n", `header column 6 is "lrpid", want "lspid"`},
		{"ragged row too few", testMsgHeader + "\n" + strings.Join(msgFields()[:13], " ") + "\n", "13 fields, want 14"},
		{"row too many", testMsgHeader + "\n" + good + " 99\n", "15 fields, want 14"},
		{"non numeric msqid", testMsgHeader + "\n" + strings.Replace(good, " 0 600 ", " x 600 ", 1) + "\n", "msqid"},
		{"negative cbytes", testMsgHeader + "\n" + strings.Replace(good, " 5 ", " -5 ", 1) + "\n", "cbytes"},
		{"non octal perms", testMsgHeader + "\n" + strings.Replace(good, " 600 ", " 900 ", 1) + "\n", "octal"},
		{"hex qnum", testMsgHeader + "\n" + strings.Replace(good, " 1 4242 ", " 0x1 4242 ", 1) + "\n", "qnum"},
		{"negative lspid", testMsgHeader + "\n" + strings.Replace(good, " 4242 ", " -4242 ", 1) + "\n", "lspid"},
		{"uid overflow", testMsgHeader + "\n" + strings.Join([]string{"1", "0", "600", "1", "1", "2", "0", "4294967296", "0", "0", "0", "1", "0", "1"}, " ") + "\n", "does not fit in 32 bits"},
		{"rtime overflow", testMsgHeader + "\n" + strings.Join([]string{"1", "0", "600", "1", "1", "2", "0", "0", "0", "0", "0", "1", "18446744073709551616", "1"}, " ") + "\n", "does not fit in 64 bits"},
		{"bad row after good row", testMsgHeader + "\n" + good + "\n" + "garbage row here\n", "line 3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, err := ParseMsgTable([]byte(tc.in))
			if err == nil {
				t.Fatalf("ParseMsgTable accepted bad input: %+v", tbl)
			}
			if tbl.Known {
				t.Errorf("bad table reported Known=true: %+v", tbl)
			}
			if tbl.Rows != nil {
				t.Errorf("bad table kept partial rows: %+v", tbl.Rows)
			}
			if tbl.Reason == "" {
				t.Errorf("bad table has empty Reason (err=%v)", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseMsgTableSignedKey(t *testing.T) {
	row := strings.Join([]string{"-1", "7", "600", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0"}, " ")
	tbl, err := ParseMsgTable(msgTableOf(row))
	if err != nil {
		t.Fatalf("ParseMsgTable: %v", err)
	}
	if tbl.Rows[0].Key != 0xffffffff {
		t.Errorf("signed key = %#x, want 0xffffffff", tbl.Rows[0].Key)
	}
}
