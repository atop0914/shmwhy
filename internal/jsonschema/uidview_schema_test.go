package jsonschema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/reportjson"
)

func uidContractMap(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(UIDViewEmbedded(), &m); err != nil {
		t.Fatalf("embedded uidview contract is not JSON: %v", err)
	}
	return m
}

func contractField(t *testing.T, obj map[string]any, name string) map[string]any {
	t.Helper()
	fields, ok := obj["fields"].([]any)
	if !ok {
		t.Fatalf("node has no fields array: %v", obj)
	}
	for _, f := range fields {
		fm, ok := f.(map[string]any)
		if !ok {
			t.Fatalf("field entry is not an object: %v", f)
		}
		if fm["name"] == name {
			return fm
		}
	}
	t.Fatalf("node has no field %q", name)
	return nil
}

func rootObj(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	r, ok := m["root"].(map[string]any)
	if !ok {
		t.Fatal("contract has no root object")
	}
	return r
}

func marshalMutated(t *testing.T, m map[string]any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("mutated contract cannot be encoded: %v", err)
	}
	return data
}

func TestCheckUIDViewEmbeddedPasses(t *testing.T) {
	if err := CheckUIDViewEmbedded(); err != nil {
		t.Fatalf("embedded uidview contract does not match reportjson.UIDView: %v", err)
	}
	if err := CheckUIDView(UIDViewEmbedded()); err != nil {
		t.Fatalf("CheckUIDView on the embedded bytes: %v", err)
	}
}

// TestCheckUIDViewEmbeddedRejectsBrokenContract pins the gate wrapper itself:
// the bytes CheckUIDViewEmbedded checks are swapped for a broken contract and
// the wrapper must return an error. Without this a wrapper that returned nil
// (or checked nothing) would pass every other test in this file.
func TestCheckUIDViewEmbeddedRejectsBrokenContract(t *testing.T) {
	saved := uidviewContract
	t.Cleanup(func() { uidviewContract = saved })

	broken := []byte(`{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"only","type":"int"}]}}`)
	uidviewContract = broken
	err := CheckUIDViewEmbedded()
	if err == nil {
		t.Fatal("CheckUIDViewEmbedded accepted a broken contract; the docs gate would pass on drift")
	}
	if !strings.Contains(err.Error(), "status") && !strings.Contains(err.Error(), "UIDView") {
		t.Errorf("error %q does not say which field or type drifted", err.Error())
	}

	uidviewContract = []byte("")
	if err := CheckUIDViewEmbedded(); err == nil {
		t.Error("CheckUIDViewEmbedded accepted an empty contract")
	}

	uidviewContract = saved
	if err := CheckUIDViewEmbedded(); err != nil {
		t.Errorf("restoring the embedded contract did not restore a passing gate: %v", err)
	}
}

func TestUIDViewEmbeddedReturnsACopy(t *testing.T) {
	a := UIDViewEmbedded()
	if len(a) == 0 {
		t.Fatal("UIDViewEmbedded returned no bytes")
	}
	a[0] = 'X'
	b := UIDViewEmbedded()
	if b[0] == 'X' {
		t.Error("mutating the bytes returned by UIDViewEmbedded changed the embedded contract")
	}
}

// TestCheckUIDViewRejectsMalformedContract covers malformed inputs that must
// never pass silently: empty, truncated, wrong JSON or wrong schema_version.
func TestCheckUIDViewRejectsMalformedContract(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", []byte("")},
		{"whitespace", []byte("  \n\t ")},
		{"null", []byte("null")},
		{"array", []byte("[]")},
		{"empty object", []byte("{}")},
		{"missing root", []byte(`{"schema_version":1}`)},
		{"root not object", []byte(`{"schema_version":1,"root":{"type":"string"}}`)},
		{"non-integer schema_version", []byte(`{"schema_version":"1","root":{}}`)},
		{"zero schema_version", []byte(`{"schema_version":0,"root":{"type":"object","nullable":false,"fields":[{"name":"a","type":"int"}]}}`)},
		{"trailing content", append(UIDViewEmbedded(), []byte("{}")...)},
		{"duplicate top key", []byte(`{"schema_version":1,"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"a","type":"int"}]}}`)},
		{"unknown schema_version", uidMutate(t, func(m map[string]any) { m["schema_version"] = 2 })},
		{"unknown top-level key", uidMutate(t, func(m map[string]any) { m["bogus"] = true })},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckUIDView(tc.data); err == nil {
				t.Errorf("CheckUIDView accepted %s; the gate must fail closed", tc.name)
			}
		})
	}
}

func uidMutate(t *testing.T, fn func(m map[string]any)) []byte {
	t.Helper()
	m := uidContractMap(t)
	fn(m)
	return marshalMutated(t, m)
}

// TestCheckUIDViewRejectsDrift mutates one thing at a time in the valid
// contract; every mutation must make CheckUIDView fail.
func TestCheckUIDViewRejectsDrift(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, m map[string]any)
		hint   string
	}{
		{"field type changed", func(t *testing.T, m map[string]any) {
			contractField(t, rootObj(t, m), "status")["type"] = "string"
		}, "status"},
		{"uint32 widened to uint64", func(t *testing.T, m map[string]any) {
			contractField(t, contractField(t, rootObj(t, m), "scope"), "uid")["type"] = "uint64"
		}, "uid"},
		{"field added to contract", func(t *testing.T, m map[string]any) {
			r := rootObj(t, m)
			r["fields"] = append(r["fields"].([]any), map[string]any{"name": "extra", "type": "string"})
		}, "extra"},
		{"field removed from contract", func(t *testing.T, m map[string]any) {
			r := rootObj(t, m)
			var kept []any
			for _, f := range r["fields"].([]any) {
				if f.(map[string]any)["name"] != "status" {
					kept = append(kept, f)
				}
			}
			r["fields"] = kept
		}, "status"},
		{"fields reordered", func(t *testing.T, m map[string]any) {
			r := rootObj(t, m)
			fs := r["fields"].([]any)
			fs[1], fs[2] = fs[2], fs[1]
		}, "order"},
		{"nested field removed", func(t *testing.T, m map[string]any) {
			scope := contractField(t, rootObj(t, m), "scope")
			var kept []any
			for _, f := range scope["fields"].([]any) {
				if f.(map[string]any)["name"] != "devshm" {
					kept = append(kept, f)
				}
			}
			scope["fields"] = kept
		}, "devshm"},
		{"nullable object flipped to true", func(t *testing.T, m map[string]any) {
			contractField(t, rootObj(t, m), "files")["nullable"] = true
		}, "nullable"},
		{"nullable flag removed", func(t *testing.T, m map[string]any) {
			delete(contractField(t, rootObj(t, m), "segments"), "nullable")
		}, "nullable"},
		{"enum value added", func(t *testing.T, m map[string]any) {
			contractField(t, contractField(t, rootObj(t, m), "scope"), "kind")["allowed"] = []any{"uid", "gid"}
		}, "gid"},
		{"enum value removed", func(t *testing.T, m map[string]any) {
			contractField(t, contractField(t, rootObj(t, m), "scope"), "kind")["allowed"] = []any{"user"}
		}, "missing from the contract"},
		{"wrapper of changed", func(t *testing.T, m map[string]any) {
			contractField(t, contractField(t, rootObj(t, m), "segments"), "bytes")["of"] = "bool"
		}, "bytes"},
		{"wrapper reason dropped", func(t *testing.T, m map[string]any) {
			delete(contractField(t, contractField(t, rootObj(t, m), "segments"), "bytes"), "reason")
		}, "reason"},
		{"unknown key on a node", func(t *testing.T, m map[string]any) {
			contractField(t, contractField(t, rootObj(t, m), "segments"), "bytes")["bogus"] = true
		}, "bogus"},
		{"excluded entry dropped", func(t *testing.T, m map[string]any) {
			rows := contractField(t, contractField(t, rootObj(t, m), "segments"), "rows")
			items := rows["items"].(map[string]any)
			var kept []any
			for _, e := range items["excluded"].([]any) {
				if e != "ATime" {
					kept = append(kept, e)
				}
			}
			items["excluded"] = kept
		}, "ATime"},
		{"bogus excluded entry", func(t *testing.T, m map[string]any) {
			rows := contractField(t, contractField(t, rootObj(t, m), "segments"), "rows")
			items := rows["items"].(map[string]any)
			items["excluded"] = append(items["excluded"].([]any), "Bogus")
		}, "Bogus"},
		{"array items type changed", func(t *testing.T, m map[string]any) {
			files := contractField(t, contractField(t, rootObj(t, m), "files"), "files")
			files["items"] = map[string]any{"type": "string"}
		}, "files"},
		{"array items object made nullable", func(t *testing.T, m map[string]any) {
			files := contractField(t, contractField(t, rootObj(t, m), "files"), "files")
			items := files["items"].(map[string]any)
			items["nullable"] = true
		}, "files"},
		{"array node nullable removed", func(t *testing.T, m map[string]any) {
			delete(contractField(t, contractField(t, rootObj(t, m), "segments"), "rows"), "nullable")
		}, "nullable"},
		{"root not nullable declared", func(t *testing.T, m map[string]any) {
			delete(rootObj(t, m), "nullable")
		}, "nullable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := uidMutate(t, func(m map[string]any) { tc.mutate(t, m) })
			err := CheckUIDView(data)
			if err == nil {
				t.Fatalf("CheckUIDView accepted drifted contract (%s); the gate must fail closed", tc.name)
			}
			if tc.hint != "" && !strings.Contains(err.Error(), tc.hint) {
				t.Errorf("error %q does not name %q", err.Error(), tc.hint)
			}
		})
	}
}

// TestCheckUIDViewRejectsWrongGoType proves the comparison is two-sided for
// the uidview contract too: a contract matching the Document must not pass
// against UIDView, and vice versa.
func TestCheckUIDViewRejectsWrongGoType(t *testing.T) {
	if err := CheckUIDView(Embedded()); err == nil {
		t.Error("CheckUIDView accepted the Document contract")
	}
	if err := Check(UIDViewEmbedded()); err == nil {
		t.Error("Check accepted the UIDView contract as the Document contract")
	}
	if err := checkType(UIDViewEmbedded(), reflect.TypeOf(reportjson.Document{})); err == nil {
		t.Error("checkType matched the UIDView contract against reportjson.Document")
	}
	if err := checkType(UIDViewEmbedded(), reflect.TypeOf(struct{}{})); err == nil {
		t.Error("checkType matched the UIDView contract against an empty struct")
	}
}
