package maps

import (
	"fmt"
	"strings"
	"testing"
)

// benchMapsBody builds a realistic /proc/<pid>/maps body with 64 lines: 48
// /SYSV mappings over 16 keys plus 16 ordinary library mappings.
func benchMapsBody() []byte {
	lines := make([]string, 0, 64)
	for i := 0; i < 64; i++ {
		if i%4 == 3 {
			lines = append(lines, fmt.Sprintf("55a000000000-55a000001000 r--p 00000000 08:01 %d /usr/lib/libbench%d.so", 1000+i, i))
			continue
		}
		key := 0x0bad0000 + i%16
		lines = append(lines, fmt.Sprintf("7f%08x000-7f%08x000 rw-s 00000000 00:01 0 /SYSV%08x (deleted)", i, i+1, key))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// checkSYSVBench is the benchmark's premise assertion: the body must parse
// cleanly to the expected total mappings and per-key count.
func checkSYSVBench(body []byte, wantTotal int, wantKey uint32, wantKeyCount int) error {
	counts, malformed := ParseSYSV(body)
	if malformed != 0 {
		return fmt.Errorf("malformed = %d, want 0", malformed)
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	if total != wantTotal {
		return fmt.Errorf("total mappings = %d, want %d", total, wantTotal)
	}
	if counts[wantKey] != wantKeyCount {
		return fmt.Errorf("key %#x count = %d, want %d", wantKey, counts[wantKey], wantKeyCount)
	}
	return nil
}

func BenchmarkParseSYSV(b *testing.B) {
	body := benchMapsBody()
	if err := checkSYSVBench(body, 48, 0x0bad0000, 4); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ParseSYSV(body)
	}
}

func TestBenchSYSVPremiseRejectsWrongShape(t *testing.T) {
	if err := checkSYSVBench(benchMapsBody(), 48, 0x0bad0000, 4); err != nil {
		t.Fatalf("valid premise rejected: %v", err)
	}
	if err := checkSYSVBench(benchMapsBody(), 47, 0x0bad0000, 4); err == nil {
		t.Error("checkSYSVBench accepted the wrong total")
	}
	if err := checkSYSVBench(benchMapsBody(), 48, 0x0bad0003, 4); err == nil {
		t.Error("checkSYSVBench accepted the wrong per-key count")
	}
	bad := append(benchMapsBody(), []byte("addr rw-s 00000000 00:01 0 /SYSV123 (deleted)\n")...)
	if err := checkSYSVBench(bad, 48, 0x0bad0000, 4); err == nil {
		t.Error("checkSYSVBench accepted a malformed body")
	}
}
