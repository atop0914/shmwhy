package limits

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestParseKernelSem(t *testing.T) {
	s, err := ParseKernelSem("32000\t1024000000\t500\t32000\n")
	if err != nil {
		t.Fatalf("ParseKernelSem: %v", err)
	}
	if !s.Known || s.Reason != "" {
		t.Fatalf("Known=%v Reason=%q", s.Known, s.Reason)
	}
	if s.MaxSemsPerSet != 32000 || s.MaxSems != 1024000000 || s.MaxOpsPerCall != 500 || s.MaxSets != 32000 {
		t.Errorf("kernel.sem = %+v", s)
	}

	// Spaces, leading/trailing whitespace and the maximum uint64 are fine.
	s, err = ParseKernelSem("  1   2 3   18446744073709551615  ")
	if err != nil {
		t.Fatalf("ParseKernelSem spaced: %v", err)
	}
	if s.MaxSemsPerSet != 1 || s.MaxSems != 2 || s.MaxOpsPerCall != 3 || s.MaxSets != math.MaxUint64 {
		t.Errorf("spaced kernel.sem = %+v", s)
	}
}

func TestParseKernelSemRejectsWholeGroup(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", "0 numbers, want 4"},
		{"three numbers", "32000 1024000000 500\n", "3 numbers, want 4"},
		{"five numbers", "1 2 3 4 5\n", "5 numbers, want 4"},
		{"negative", "32000 -1 500 32000\n", "SEMMNS"},
		{"non numeric", "32000 1024000000 abc 32000\n", "SEMOPM"},
		{"hex", "0x10 2 3 4\n", "SEMMSL"},
		{"unit suffix", "32000k 2 3 4\n", "SEMMSL"},
		{"overflow", "1 2 3 18446744073709551616\n", "SEMMNI"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := ParseKernelSem(tc.in)
			if err == nil {
				t.Fatalf("ParseKernelSem(%q) accepted %+v", tc.in, s)
			}
			if s.Known || s.MaxSemsPerSet != 0 || s.MaxSems != 0 || s.MaxOpsPerCall != 0 || s.MaxSets != 0 {
				t.Errorf("rejected group kept values: %+v", s)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestFromKernelSem(t *testing.T) {
	ok := FromKernelSem([]byte("10 20 30 40\n"), nil, "/proc/sys/kernel/sem")
	if !ok.Known || ok.MaxSemsPerSet != 10 || ok.MaxSems != 20 || ok.MaxOpsPerCall != 30 || ok.MaxSets != 40 || ok.Reason != "" {
		t.Errorf("known kernel.sem = %+v", ok)
	}

	readErr := errors.New("open /proc/sys/kernel/sem: permission denied")
	bad := FromKernelSem(nil, readErr, "/proc/sys/kernel/sem")
	if bad.Known || bad.Reason != readErr.Error() {
		t.Errorf("read error: %+v", bad)
	}

	bad = FromKernelSem([]byte("10 20\n"), nil, "/proc/sys/kernel/sem")
	if bad.Known || !strings.Contains(bad.Reason, "/proc/sys/kernel/sem: ") || !strings.Contains(bad.Reason, "2 numbers, want 4") {
		t.Errorf("parse error must name the source and the problem: %+v", bad)
	}
	bad = FromKernelSem([]byte("10 20\n"), nil, "")
	if bad.Known || !strings.Contains(bad.Reason, "kernel.sem") {
		t.Errorf("parse error without source: %+v", bad)
	}
}

func TestFromBytesAtNamesSourceOnlyForParseErrors(t *testing.T) {
	q := FromBytesAt([]byte("17\n"), nil, "/proc/sys/kernel/msgmni")
	if !q.Known || q.Value != 17 || q.Reason != "" {
		t.Errorf("known value: %+v", q)
	}

	q = FromBytesAt([]byte("abc\n"), nil, "/proc/sys/kernel/msgmni")
	if q.Known || !strings.HasPrefix(q.Reason, "/proc/sys/kernel/msgmni: ") {
		t.Errorf("parse error must name the source once: %+v", q)
	}

	readErr := errors.New("open /proc/sys/kernel/msgmax: permission denied")
	q = FromBytesAt(nil, readErr, "/proc/sys/kernel/msgmax")
	if q.Known || q.Reason != readErr.Error() {
		t.Errorf("read error must stay the OS error: %+v", q)
	}
	if strings.Count(q.Reason, "/proc/sys/kernel/msgmax") != 1 {
		t.Errorf("path printed %d times: %q", strings.Count(q.Reason, "/proc/sys/kernel/msgmax"), q.Reason)
	}
}

func TestMsgIsThreeIndependentQuantities(t *testing.T) {
	// A zero Msg is three unknowns, never three zero limits.
	var m Msg
	for name, q := range map[string]Quantity{
		"msgmni": m.MaxQueues, "msgmax": m.MaxMsgBytes, "msgmnb": m.MaxQueueBytes,
	} {
		if q.Known || q.Value != 0 {
			t.Errorf("zero Msg.%s = %+v, want unknown", name, q)
		}
	}

	m = Msg{
		MaxQueues:     FromBytes([]byte("32000\n"), nil),
		MaxMsgBytes:   FromBytes(nil, errors.New("open /proc/sys/kernel/msgmax: no such file")),
		MaxQueueBytes: FromBytes([]byte("16384\n"), nil),
	}
	if !m.MaxQueues.Known || m.MaxQueues.Value != 32000 {
		t.Errorf("msgmni = %+v", m.MaxQueues)
	}
	if m.MaxMsgBytes.Known || !strings.Contains(m.MaxMsgBytes.Reason, "msgmax") {
		t.Errorf("unreadable msgmax must stay unknown: %+v", m.MaxMsgBytes)
	}
	if !m.MaxQueueBytes.Known || m.MaxQueueBytes.Value != 16384 {
		t.Errorf("msgmnb must not be affected by msgmax: %+v", m.MaxQueueBytes)
	}
}
