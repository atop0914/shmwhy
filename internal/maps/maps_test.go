package maps

import (
	"strings"
	"testing"
)

func TestParseSYSVCountsKeysAndMappings(t *testing.T) {
	body := strings.Join([]string{
		"74d117c06000-74d117c08000 rw-s 00000000 00:01 1                          /SYSV0badc0de (deleted)",
		"74d117c08000-74d117c09000 rw-s 00000000 00:01 0                          /SYSV12345678 (deleted)",
		"7f0000000000-7f0000001000 rw-s 00000000 00:01 0                          /SYSV12345678 (deleted)",
		"7f0000001000-7f0000002000 rw-s 00000000 00:01 0                          /SYSV00000000 (deleted)",
		"55a000000000-55a000001000 r--p 00000000 08:01 123                        /usr/bin/foo",
		"7ffc00000000-7ffc00001000 rw-p 00000000 00:00 0",
		"",
	}, "\n")
	counts, malformed := ParseSYSV([]byte(body))
	if malformed != 0 {
		t.Errorf("malformed = %d, want 0", malformed)
	}
	want := map[uint32]int{0x0badc0de: 1, 0x12345678: 2, 0: 1}
	if len(counts) != len(want) {
		t.Fatalf("counts = %v, want %v", counts, want)
	}
	for k, n := range want {
		if counts[k] != n {
			t.Errorf("key 0x%08x: got %d mappings, want %d", k, counts[k], n)
		}
	}
}

func TestParseSYSVAcceptsHexCaseAndMissingDeletedSuffix(t *testing.T) {
	body := strings.Join([]string{
		"addr-range rw-s 00000000 00:01 0 /SYSV0BADC0DE (deleted)",
		"addr-range rw-s 00000000 00:01 0 /SYSV0badc0de",
	}, "\n")
	counts, malformed := ParseSYSV([]byte(body))
	if malformed != 0 {
		t.Errorf("malformed = %d, want 0", malformed)
	}
	if counts[0x0badc0de] != 2 {
		t.Errorf("counts = %v, want two mappings for 0x0badc0de", counts)
	}
}

func TestParseSYSVMalformedNamesAreReportedNotDropped(t *testing.T) {
	bad := []string{
		"/SYSV123 (deleted)",
		"/SYSV123456789 (deleted)",
		"/SYSVxyz12345 (deleted)",
		"/SYSV1234567g (deleted)",
		"/SYSV",
	}
	var lines []string
	for _, p := range bad {
		lines = append(lines, "addr-range rw-s 00000000 00:01 0 "+p)
	}
	counts, malformed := ParseSYSV([]byte(strings.Join(lines, "\n")))
	if malformed != len(bad) {
		t.Errorf("malformed = %d, want %d", malformed, len(bad))
	}
	if len(counts) != 0 {
		t.Errorf("counts = %v, want none", counts)
	}
}

func TestParseSYSVIgnoresNonSysvAndShortLines(t *testing.T) {
	body := strings.Join([]string{
		"",
		"garbage",
		"addr-range rw-s",
		"7f00-7f01 rw-s 00000000 00:01 0 /memfd:shm (deleted)",
		"7f00-7f01 rw-s 00000000 00:01 0 /tmp/SYSV12345678",
		"7f00-7f01 rw-s 00000000 00:01 0 /dev/shm/foo (deleted)",
		"7f00-7f01 rw-s 00000000 00:01 0 /SYSV12345678/extra",
	}, "\n")
	counts, malformed := ParseSYSV([]byte(body))
	if len(counts) != 0 {
		t.Errorf("counts = %v, want none", counts)
	}
	// "/SYSV12345678/extra" starts with /SYSV but is not the kernel's name.
	if malformed != 1 {
		t.Errorf("malformed = %d, want 1", malformed)
	}
}

func TestParseSYSVCountsMultipleMappingsInOneProcess(t *testing.T) {
	body := "a-b rw-s 0 00:01 0 /SYSV0000002a (deleted)\nc-d rw-s 0 00:01 0 /SYSV0000002a (deleted)\n"
	counts, malformed := ParseSYSV([]byte(body))
	if malformed != 0 || counts[0x2a] != 2 {
		t.Errorf("counts=%v malformed=%d, want key 42 twice", counts, malformed)
	}
}
