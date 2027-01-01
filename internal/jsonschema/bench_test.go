package jsonschema

import (
	"encoding/json"
	"fmt"
	"testing"
)

// checkStrictJSONBench is the benchmark's premise assertion: the real
// contract must parse to a JSON object with schema_version 1 and a root node.
func checkStrictJSONBench(data []byte) error {
	v, err := parseStrictJSON(data)
	if err != nil {
		return err
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("root is %T, want a JSON object", v)
	}
	n, ok := obj["schema_version"].(json.Number)
	if !ok || n.String() != "1" {
		return fmt.Errorf("schema_version = %v, want 1", obj["schema_version"])
	}
	if _, ok := obj["root"]; !ok {
		return fmt.Errorf("missing root")
	}
	return nil
}

func BenchmarkParseStrictJSON(b *testing.B) {
	data := Embedded()
	if err := checkStrictJSONBench(data); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = parseStrictJSON(data)
	}
}

func TestBenchStrictJSONPremiseRejectsWrongShape(t *testing.T) {
	if err := checkStrictJSONBench(Embedded()); err != nil {
		t.Fatalf("embedded contract rejected: %v", err)
	}
	if err := checkStrictJSONBench([]byte("not json")); err == nil {
		t.Error("checkStrictJSONBench accepted invalid JSON")
	}
	if err := checkStrictJSONBench([]byte(`{"schema_version":2,"root":{}}`)); err == nil {
		t.Error("checkStrictJSONBench accepted schema_version 2")
	}
	if err := checkStrictJSONBench([]byte(`{"schema_version":1}`)); err == nil {
		t.Error("checkStrictJSONBench accepted a document without root")
	}
}
