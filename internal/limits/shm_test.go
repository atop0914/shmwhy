package limits

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestParseUint(t *testing.T) {
	ok := []struct {
		in   string
		want uint64
	}{
		{"0", 0},
		{"4096", 4096},
		{"4096\n", 4096},
		{"  18446744073709551615\t\n", math.MaxUint64},
		{"18446744073692774399\n", 18446744073692774399},
	}
	for _, tc := range ok {
		got, err := ParseUint(tc.in)
		if err != nil {
			t.Errorf("ParseUint(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseUint(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	bad := []string{"", "  \n", "+1", "-1", "12a", "1 2", "0x10", "1.5", "18446744073709551616"}
	for _, in := range bad {
		if v, err := ParseUint(in); err == nil {
			t.Errorf("ParseUint(%q) = %d, want error", in, v)
		}
	}
}

func TestFromBytes(t *testing.T) {
	q := FromBytes([]byte("4096\n"), nil)
	if !q.Known || q.Value != 4096 || q.Reason != "" {
		t.Errorf("known value: %+v", q)
	}

	readErr := errors.New("open /proc/sys/kernel/shmmax: permission denied")
	q = FromBytes(nil, readErr)
	if q.Known || q.Value != 0 || !strings.Contains(q.Reason, "permission denied") {
		t.Errorf("read error: %+v", q)
	}

	q = FromBytes([]byte("not a number\n"), nil)
	if q.Known || q.Reason == "" {
		t.Errorf("garbage body: %+v", q)
	}
}

func TestTotalBytesNormal(t *testing.T) {
	l := Shm{TotalPages: Quantity{Known: true, Value: 4096}, PageSize: 4096}
	got, saturated, known := l.TotalBytes()
	if !known || saturated || got != 4096*4096 {
		t.Errorf("TotalBytes = (%d, saturated=%v, known=%v)", got, saturated, known)
	}
}

func TestTotalBytesSaturatesInsteadOfWrapping(t *testing.T) {
	// This is the value a real container reports for kernel.shmall. Multiplying
	// it by 4096 would wrap to a tiny number and claim there is almost no
	// shared memory, which is the opposite of the truth.
	realWorld := uint64(18446744073692774399)
	l := Shm{TotalPages: Quantity{Known: true, Value: realWorld}, PageSize: 4096}
	got, saturated, known := l.TotalBytes()
	if !known || !saturated || got != math.MaxUint64 {
		t.Errorf("TotalBytes = (%d, saturated=%v, known=%v), want (MaxUint64, true, true)", got, saturated, known)
	}

	// The exact boundary: the largest page count whose byte product fits.
	edge := uint64(math.MaxUint64 / 4096)
	l = Shm{TotalPages: Quantity{Known: true, Value: edge}, PageSize: 4096}
	got, saturated, known = l.TotalBytes()
	if !known || saturated || got != edge*4096 {
		t.Errorf("boundary TotalBytes = (%d, saturated=%v, known=%v)", got, saturated, known)
	}

	l = Shm{TotalPages: Quantity{Known: true, Value: edge + 1}, PageSize: 4096}
	got, saturated, known = l.TotalBytes()
	if !known || !saturated || got != math.MaxUint64 {
		t.Errorf("over boundary TotalBytes = (%d, saturated=%v, known=%v)", got, saturated, known)
	}
}

func TestTotalBytesUnknownInputs(t *testing.T) {
	l := Shm{TotalPages: Quantity{Known: false, Reason: "unreadable"}, PageSize: 4096}
	if _, _, known := l.TotalBytes(); known {
		t.Error("unknown pages must give an unknown byte total")
	}

	l = Shm{TotalPages: Quantity{Known: true, Value: 4096}, PageSize: 0}
	if _, _, known := l.TotalBytes(); known {
		t.Error("zero page size must give an unknown byte total")
	}
}
