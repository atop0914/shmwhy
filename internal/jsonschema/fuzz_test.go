package jsonschema

import (
	"encoding/json"
	"reflect"
	"testing"
)

func FuzzParseStrictJSON(f *testing.F) {
	for _, s := range []string{
		`{}`,
		`[]`,
		`null`,
		`true`,
		`false`,
		`0`,
		`-1`,
		`1.5e10`,
		`1e999`,
		`"x"`,
		`"\u0061"`,
		`"\ud800"`,
		`{"a":1,"b":[1,{"c":null}]}`,
		`{"a":1,"a":2}`,
		`{"a":{"b":1,"b":2}}`,
		`{"a":1,"\u0061":2}`,
		`{} {}`,
		`{}x`,
		`1 2`,
		`{"a":`,
		`[1,]`,
		`{"a":1,}`,
		`{"a" 1}`,
		`01`,
		`+1`,
		`NaN`,
		``,
		` `,
		"\x00",
		"\xff\xfe",
		"{\"a\":\"\xff\"}",
		`{"a":1}` + "\n" + `{"b":2}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := parseStrictJSON(data)
		v2, err2 := parseStrictJSON(data)
		if (err == nil) != (err2 == nil) || (err == nil && !reflect.DeepEqual(v, v2)) {
			t.Fatalf("non-deterministic: (%#v, %v) vs (%#v, %v)", v, err, v2, err2)
		}
		if err != nil {
			// A rejected document must not hand back a partially decoded value.
			if v != nil {
				t.Fatalf("failed parse returned a value: %#v", v)
			}
			return
		}
		// Anything the strict parser accepts must be valid JSON for the
		// standard library as well.
		if !json.Valid(data) {
			t.Fatalf("accepted invalid JSON: %q", data)
		}
		switch v.(type) {
		case map[string]any, []any, string, bool, json.Number, nil:
		default:
			t.Fatalf("accepted value of unexpected type %T", v)
		}
		// Re-encoding the accepted value must yield JSON the strict parser
		// accepts again with an equal value: the parser never produces a
		// value it cannot itself read back.
		enc, merr := json.Marshal(v)
		if merr != nil {
			t.Fatalf("marshal of an accepted value failed: %v", merr)
		}
		back, err := parseStrictJSON(enc)
		if err != nil {
			t.Fatalf("re-parse of %q failed: %v", enc, err)
		}
		if !reflect.DeepEqual(back, v) {
			t.Fatalf("round trip changed the value: %#v vs %#v", back, v)
		}
	})
}

// TestParseStrictJSONRejectsDuplicateKeysAndTrailingData pins the two rules
// the fuzzer cannot reliably generate on its own: a duplicate key at any
// nesting level (escaped forms included) and any trailing content after the
// one JSON value.
func TestParseStrictJSONRejectsDuplicateKeysAndTrailingData(t *testing.T) {
	for _, in := range []string{
		`{"a":1,"a":2}`,
		`{"a":{"b":1,"b":2}}`,
		`[{"x":1,"x":1}]`,
		`{"a":1,"\u0061":2}`,
		`{"\u0061":1,"a":2}`,
		`{} {}`,
		`1 2`,
		`{}x`,
		`[]]`,
		`{"a":1}` + "\n" + `{"b":2}`,
		`null null`,
	} {
		if v, err := parseStrictJSON([]byte(in)); err == nil {
			t.Errorf("parseStrictJSON(%q) = %#v, want an error", in, v)
		}
	}
}

// TestParseStrictJSONAcceptsOneValue: the single-value shapes the contract
// and the UIDView contract are built from.
func TestParseStrictJSONAcceptsOneValue(t *testing.T) {
	for _, in := range []string{
		`{}`, `[]`, `null`, `true`, `false`, `0`, `-1`, `1.5e10`, `"x"`,
		`{"a":1,"b":[1,{"c":null}]}`, `{"a":1,"b":2}` + "\n",
	} {
		v, err := parseStrictJSON([]byte(in))
		if err != nil || v == nil && in != "null" {
			t.Errorf("parseStrictJSON(%q) = (%#v, %v), want a value", in, v, err)
		}
	}
}
