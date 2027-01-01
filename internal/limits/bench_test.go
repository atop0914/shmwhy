package limits

import (
	"fmt"
	"math"
	"testing"
)

// checkParseUintBench is the benchmark's premise assertion: the input must
// parse to the expected value, or the benchmark fails before timing starts.
func checkParseUintBench(text string, want uint64) error {
	got, err := ParseUint(text)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("ParseUint(%q) = %d, want %d", text, got, want)
	}
	return nil
}

func BenchmarkParseUint(b *testing.B) {
	const text = "18446744073709551615"
	if err := checkParseUintBench(text, math.MaxUint64); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ParseUint(text)
	}
}

func TestBenchParseUintPremiseRejectsWrongValue(t *testing.T) {
	if err := checkParseUintBench("4096", 4096); err != nil {
		t.Fatalf("valid premise rejected: %v", err)
	}
	if err := checkParseUintBench("4096", 4097); err == nil {
		t.Error("checkParseUintBench accepted the wrong value")
	}
	if err := checkParseUintBench("not-a-number", 0); err == nil {
		t.Error("checkParseUintBench accepted an unparseable value")
	}
}
