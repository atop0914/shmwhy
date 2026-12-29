package jsonschema

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/reportjson"
)

func TestEmbeddedContractMatchesDocument(t *testing.T) {
	if err := CheckEmbedded(); err != nil {
		t.Fatalf("CheckEmbedded: %v", err)
	}
	data, err := os.ReadFile("contract.json")
	if err != nil {
		t.Fatalf("read contract.json: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("contract.json is empty")
	}
	if !bytes.Equal(data, Embedded()) {
		t.Error("embedded contract bytes differ from contract.json on disk")
	}
	if err := Check(data); err != nil {
		t.Errorf("Check(contract.json) = %v", err)
	}
	// Embedded returns a copy, so a caller cannot corrupt the package state.
	first := Embedded()
	first[0] = 'X'
	if bytes.Equal(first, Embedded()) {
		t.Error("Embedded returned a slice aliasing the embedded bytes")
	}
}

func contractWith(t *testing.T, mutate func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(Embedded()))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode embedded contract: %v", err)
	}
	mutate(m)
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("encode mutated contract: %v", err)
	}
	return out
}

func rootNode(m map[string]any) map[string]any {
	return m["root"].(map[string]any)
}

func fieldNode(t *testing.T, obj map[string]any, name string) map[string]any {
	t.Helper()
	fields, ok := obj["fields"].([]any)
	if !ok {
		t.Fatalf("node has no fields array: %v", obj)
	}
	for _, raw := range fields {
		f, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if f["name"] == name {
			return f
		}
	}
	t.Fatalf("contract node has no field %q", name)
	return nil
}

func nodeAt(t *testing.T, m map[string]any, names ...string) map[string]any {
	t.Helper()
	cur := rootNode(m)
	for _, name := range names {
		if name == "[]" {
			items, ok := cur["items"].(map[string]any)
			if !ok {
				t.Fatalf("node has no items node: %v", cur)
			}
			cur = items
			continue
		}
		cur = fieldNode(t, cur, name)
	}
	return cur
}

func removeField(t *testing.T, obj map[string]any, name string) {
	t.Helper()
	fields := obj["fields"].([]any)
	for i, raw := range fields {
		f := raw.(map[string]any)
		if f["name"] == name {
			obj["fields"] = append(fields[:i], fields[i+1:]...)
			return
		}
	}
	t.Fatalf("removeField: no field %q", name)
}

func addField(t *testing.T, obj map[string]any, f map[string]any) {
	t.Helper()
	fields, ok := obj["fields"].([]any)
	if !ok {
		t.Fatalf("addField: node has no fields array")
	}
	obj["fields"] = append(fields, f)
}

func TestContractDriftFailsClosed(t *testing.T) {
	raw := Embedded()
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "empty contract",
			data: []byte(""),
			want: "empty",
		},
		{
			name: "whitespace-only contract",
			data: []byte(" \n\t "),
			want: "empty",
		},
		{
			name: "bad JSON",
			data: []byte("{"),
			want: "EOF",
		},
		{
			name: "top level not an object",
			data: []byte("[]"),
			want: "top level must be a JSON object",
		},
		{
			name: "trailing content",
			data: append(append([]byte{}, raw...), []byte(`{"x":1}`)...),
			want: "trailing",
		},
		{
			name: "duplicate top-level key",
			data: bytes.Replace(append([]byte{}, raw...), []byte(`"schema_version": 1`), []byte(`"schema_version": 1, "schema_version": 1`), 1),
			want: `duplicate key "schema_version"`,
		},
		{
			name: "duplicate nested key",
			data: bytes.Replace(append([]byte{}, raw...), []byte(`"type": "object"`), []byte(`"type": "object", "type": "object"`), 1),
			want: `duplicate key "type"`,
		},
		{
			name: "missing schema_version",
			data: contractWith(t, func(m map[string]any) { delete(m, "schema_version") }),
			want: "missing schema_version",
		},
		{
			name: "schema_version not an integer",
			data: contractWith(t, func(m map[string]any) { m["schema_version"] = "1" }),
			want: "must be an integer",
		},
		{
			name: "schema_version fractional",
			data: contractWith(t, func(m map[string]any) { m["schema_version"] = json.Number("1.5") }),
			want: "not an integer",
		},
		{
			name: "schema_version mismatch",
			data: contractWith(t, func(m map[string]any) { m["schema_version"] = json.Number("2") }),
			want: "schema_version is 2, want 1",
		},
		{
			name: "missing root",
			data: contractWith(t, func(m map[string]any) { delete(m, "root") }),
			want: "missing root",
		},
		{
			name: "root not an object type",
			data: contractWith(t, func(m map[string]any) { m["root"] = map[string]any{"type": "string"} }),
			want: "want object",
		},
		{
			name: "unknown top-level key",
			data: contractWith(t, func(m map[string]any) { m["extra"] = true }),
			want: `unknown key "extra"`,
		},
		{
			name: "contract extra root field",
			data: contractWith(t, func(m map[string]any) {
				addField(t, rootNode(m), map[string]any{"name": "phantom", "type": "string"})
			}),
			want: `contract declares field "phantom"`,
		},
		{
			name: "contract missing root field",
			data: contractWith(t, func(m map[string]any) {
				removeField(t, rootNode(m), "incomplete")
			}),
			want: `contract does not declare it`,
		},
		{
			name: "contract extra nested field",
			data: contractWith(t, func(m map[string]any) {
				addField(t, nodeAt(t, m, "limits"), map[string]any{"name": "phantom", "type": "int"})
			}),
			want: `contract declares field "phantom"`,
		},
		{
			name: "contract missing nested field",
			data: contractWith(t, func(m map[string]any) {
				removeField(t, nodeAt(t, m, "limits"), "shmmax_bytes")
			}),
			want: `contract does not declare it`,
		},
		{
			name: "field order differs",
			data: contractWith(t, func(m map[string]any) {
				fields := nodeAt(t, m, "limits")["fields"].([]any)
				fields[0], fields[1] = fields[1], fields[0]
			}),
			want: "field order differs at index 0",
		},
		{
			name: "duplicate field name in fields",
			data: contractWith(t, func(m map[string]any) {
				lim := nodeAt(t, m, "limits")
				fields := lim["fields"].([]any)
				lim["fields"] = append(fields, fields[0])
			}),
			want: `duplicate field name "shmmax_bytes"`,
		},
		{
			name: "field node without name",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "limits", "shmmax_bytes"), "name")
			}),
			want: "field node has no name",
		},
		{
			name: "field type mismatch",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "ledger", "table_known")["type"] = "int"
			}),
			want: `contract type is "int", Go type is bool`,
		},
		{
			name: "unknown field type",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "ledger", "table_known")["type"] = "float"
			}),
			want: `unknown type "float"`,
		},
		{
			name: "unknown node key",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits", "shmmax_bytes")["whatever"] = true
			}),
			want: `unknown key "whatever"`,
		},
		{
			name: "nullable wrapper declares nullable",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits", "shmmax_bytes")["nullable"] = true
			}),
			want: "never null itself",
		},
		{
			name: "nullable wrapper missing reason companion",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "limits", "shmall_pages"), "reason")
			}),
			want: "reason companion",
		},
		{
			name: "nullable wrapper wrong reason type",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits", "shmall_bytes")["reason"] = "int"
			}),
			want: `want the string companion declaration`,
		},
		{
			name: "nullable wrapper bad of",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits", "shmmni_segments")["of"] = "float"
			}),
			want: "want uint or bool",
		},
		{
			name: "nullable wrapper of mismatches Go wrapper",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits", "shmmax_bytes")["of"] = "bool"
			}),
			want: "contract declares a nullable bool wrapper",
		},
		{
			name: "nullable wrapper for plain Go bool",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "files", "pages_known")
				n["type"] = "nullable"
				n["of"] = "bool"
				n["reason"] = "string"
			}),
			want: "contract declares a nullable bool wrapper, Go type is bool",
		},
		{
			name: "object missing explicit nullable",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "limits"), "nullable")
			}),
			want: "must declare nullable explicitly",
		},
		{
			name: "array missing explicit nullable",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "ledger", "rows"), "nullable")
			}),
			want: "must declare nullable explicitly",
		},
		{
			name: "object missing fields",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "limits"), "fields")
			}),
			want: "must declare fields",
		},
		{
			name: "object with empty fields",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits")["fields"] = []any{}
			}),
			want: "non-empty array of field nodes",
		},
		{
			name: "array missing items",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "ledger", "rows"), "items")
			}),
			want: "must declare items",
		},
		{
			name: "array items with a name",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "ledger", "rows", "[]")["name"] = "row"
			}),
			want: "name is not allowed on this node",
		},
		{
			name: "array items type mismatch",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "ledger", "rows")["items"] = map[string]any{"type": "string"}
			}),
			want: `contract type is "string"`,
		},
		{
			name: "scalar declares nullable",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "ledger", "table_known")["nullable"] = true
			}),
			want: "can never be null",
		},
		{
			name: "enum missing allowed",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "environment", "ipc_namespace", "state"), "allowed")
			}),
			want: "must declare allowed",
		},
		{
			name: "enum empty allowed",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "environment", "ipc_namespace", "state")["allowed"] = []any{}
			}),
			want: "non-empty array of strings",
		},
		{
			name: "enum duplicate allowed",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "environment", "ipc_namespace", "state")
				n["allowed"] = append(n["allowed"].([]any), "unknown")
			}),
			want: `duplicate enum value "unknown"`,
		},
		{
			name: "enum extra allowed value",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "environment", "ipc_namespace", "state")
				n["allowed"] = append(n["allowed"].([]any), "maybe")
			}),
			want: `contract declares enum value "maybe" that Go does not allow`,
		},
		{
			name: "enum missing allowed value",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "environment", "devshm", "state")
				arr := n["allowed"].([]any)
				for i, v := range arr {
					if v == "unknown" {
						n["allowed"] = append(arr[:i], arr[i+1:]...)
						break
					}
				}
			}),
			want: `enum value "unknown" is allowed by Go but missing from the contract`,
		},
		{
			name: "pointer object declared non-nullable",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "want")["nullable"] = false
			}),
			want: "Go type *WantSection can be null",
		},
		{
			name: "struct value declared nullable",
			data: contractWith(t, func(m map[string]any) {
				nodeAt(t, m, "limits")["nullable"] = true
			}),
			want: "struct value that cannot be null",
		},
		{
			name: "excluded list missing",
			data: contractWith(t, func(m map[string]any) {
				delete(nodeAt(t, m, "ledger", "rows", "[]"), "excluded")
			}),
			want: `excluded with json:"-" but the contract's excluded list does not declare it`,
		},
		{
			name: "excluded bogus field",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "ledger", "rows", "[]")
				n["excluded"] = append(n["excluded"].([]any), "Zzz")
			}),
			want: `contract lists excluded field "Zzz"`,
		},
		{
			name: "excluded lists an included field",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "ledger", "rows", "[]")
				n["excluded"] = append(n["excluded"].([]any), "note")
			}),
			want: `contract lists excluded field "note"`,
		},
		{
			name: "duplicate excluded field",
			data: contractWith(t, func(m map[string]any) {
				n := nodeAt(t, m, "sem", "rows", "[]")
				n["excluded"] = append(n["excluded"].([]any), "OTime")
			}),
			want: `duplicate excluded field "OTime"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Check(tc.data)
			if err == nil {
				t.Fatalf("Check accepted a bad contract (%s)", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

// The Go-side comparator is exercised on small self-contained contracts and
// mirror structs, so a struct with an extra field or a wrong tag cannot slip
// through.
const smallOK = `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"a","type":"int"}]}}`

type smallDoc struct {
	A int `json:"a"`
}

type smallExtra struct {
	A int    `json:"a"`
	B string `json:"b"`
}

type smallNoTag struct {
	A int
}

type smallOmitEmpty struct {
	A int `json:"a,omitempty"`
}

// smallDupName builds a struct with two fields sharing one json tag at run
// time: a duplicate tag written literally would be rejected by go vet before
// the comparison code ever gets a chance to reject it.
func smallDupName() reflect.Type {
	return reflect.StructOf([]reflect.StructField{
		{Name: "A", Type: reflect.TypeOf(0), Tag: reflect.StructTag(`json:"a"`)},
		{Name: "B", Type: reflect.TypeOf(0), Tag: reflect.StructTag(`json:"a"`)},
	})
}

type smallHidden struct {
	A      int `json:"a"`
	hidden int
}

// The unexported field exists so the test can prove the gate ignores it;
// reference it once so the linter does not call it dead.
var _ = smallHidden{hidden: 0}

type smallEmbedBase struct {
	A int `json:"a"`
}

type smallEmbedded struct {
	smallEmbedBase
}

type smallPtrInt struct {
	A *int `json:"a"`
}

func TestCheckTypeGoSideDrift(t *testing.T) {
	if err := checkType([]byte(smallOK), reflect.TypeOf(smallDoc{})); err != nil {
		t.Fatalf("small matching type failed: %v", err)
	}
	if err := checkType([]byte(smallOK), reflect.TypeOf(smallHidden{})); err != nil {
		t.Errorf("unexported field must be ignored: %v", err)
	}

	cases := []struct {
		name string
		data string
		typ  reflect.Type
		want string
	}{
		{
			name: "Go struct has an extra field",
			data: smallOK,
			typ:  reflect.TypeOf(smallExtra{}),
			want: `Go field smallExtra.B is serialized as "b" but the contract does not declare it`,
		},
		{
			name: "Go field has no json tag",
			data: smallOK,
			typ:  reflect.TypeOf(smallNoTag{}),
			want: "has no json tag",
		},
		{
			name: "Go field uses omitempty",
			data: smallOK,
			typ:  reflect.TypeOf(smallOmitEmpty{}),
			want: "forbids omitempty",
		},
		{
			name: "Go struct repeats a json name",
			data: smallOK,
			typ:  smallDupName(),
			want: `uses json name "a" for both`,
		},
		{
			name: "Go struct embeds a type",
			data: smallOK,
			typ:  reflect.TypeOf(smallEmbedded{}),
			want: "embedded fields are not supported",
		},
		{
			name: "Go pointer field where contract says int",
			data: smallOK,
			typ:  reflect.TypeOf(smallPtrInt{}),
			want: `contract type is "int", Go type is *int`,
		},
		{
			name: "contract declares extra field",
			data: `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"a","type":"int"},{"name":"b","type":"string"}]}}`,
			typ:  reflect.TypeOf(smallDoc{}),
			want: `contract declares field "b"`,
		},
		{
			name: "contract has fields in wrong order",
			data: `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"b","type":"string"},{"name":"a","type":"int"}]}}`,
			typ: reflect.TypeOf(struct {
				A int    `json:"a"`
				B string `json:"b"`
			}{}),
			want: "field order differs at index 0",
		},
		{
			name: "root is not a struct",
			data: smallOK,
			typ:  reflect.TypeOf(3),
			want: "want struct",
		},
		{
			name: "schema_version drift",
			data: strings.Replace(smallOK, `"schema_version":1`, `"schema_version":2`, 1),
			typ:  reflect.TypeOf(smallDoc{}),
			want: "schema_version is 2, want 1",
		},
		{
			name: "Go struct has an excluded field the contract omits",
			data: smallOK,
			typ: reflect.TypeOf(struct {
				A int `json:"a"`
				B int `json:"-"`
			}{}),
			want: "excluded with json:\"-\" but the contract's excluded list does not declare it",
		},
		{
			name: "contract lists a bogus excluded field",
			data: `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"a","type":"int"}],"excluded":["B"]}}`,
			typ:  reflect.TypeOf(smallDoc{}),
			want: `contract lists excluded field "B"`,
		},
		{
			name: "contract excluded field matches json:\"-\"",
			data: `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"a","type":"int"}],"excluded":["B"]}}`,
			typ: reflect.TypeOf(struct {
				A int `json:"a"`
				B int `json:"-"`
			}{}),
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkType([]byte(tc.data), tc.typ)
			if tc.want == "" {
				if err != nil {
					t.Errorf("expected pass, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("checkType accepted Go-side drift (%s)", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

type leafDoc struct {
	X int `json:"x"`
}

type leafPtrHolder struct {
	Leaf *leafDoc `json:"leaf"`
}

type leafValueHolder struct {
	Leaf leafDoc `json:"leaf"`
}

type leafArray struct {
	Items []leafDoc `json:"items"`
}

type leafNotArray struct {
	Items leafDoc `json:"items"`
}

type color string

func (color) Allowed() []string { return []string{"red", "green"} }

type shade string

type enumDoc struct {
	C color `json:"c"`
}

type plainStringEnum struct {
	C string `json:"c"`
}

type shadeEnum struct {
	C shade `json:"c"`
}

type wrapperDoc struct {
	N reportjson.NullableUint `json:"n"`
	B reportjson.NullableBool `json:"b"`
}

func TestCheckTypeNestedShapes(t *testing.T) {
	leafObjectBody := func(nullable bool) string {
		n := "false"
		if nullable {
			n = "true"
		}
		return `"type":"object","nullable":` + n + `,"fields":[{"name":"x","type":"int"}]`
	}
	leafObject := func(nullable bool) string {
		return `{` + leafObjectBody(nullable) + `}`
	}
	leafHolder := func(nullable bool) string {
		return `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"leaf",` + leafObjectBody(nullable) + `}]}}`
	}
	if err := checkType([]byte(leafHolder(true)), reflect.TypeOf(leafPtrHolder{})); err != nil {
		t.Errorf("pointer leaf should match nullable true: %v", err)
	}
	if err := checkType([]byte(leafHolder(false)), reflect.TypeOf(leafValueHolder{})); err != nil {
		t.Errorf("value leaf should match nullable false: %v", err)
	}
	if err := checkType([]byte(leafHolder(false)), reflect.TypeOf(leafPtrHolder{})); err == nil || !strings.Contains(err.Error(), "can be null") {
		t.Errorf("pointer leaf with nullable false: got %v, want nullability error", err)
	}
	if err := checkType([]byte(leafHolder(true)), reflect.TypeOf(leafValueHolder{})); err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Errorf("value leaf with nullable true: got %v, want nullability error", err)
	}

	arrayDoc := `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"items","type":"array","nullable":true,"items":` + leafObject(false) + `}]}}`
	if err := checkType([]byte(arrayDoc), reflect.TypeOf(leafArray{})); err != nil {
		t.Errorf("array of leaf should match: %v", err)
	}
	if err := checkType([]byte(arrayDoc), reflect.TypeOf(leafNotArray{})); err == nil || !strings.Contains(err.Error(), "want a slice") {
		t.Errorf("non-slice field with array contract: got %v", err)
	}
	badItem := `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"items","type":"array","nullable":true,"items":{"type":"string"}}]}}`
	if err := checkType([]byte(badItem), reflect.TypeOf(leafArray{})); err == nil || !strings.Contains(err.Error(), `contract type is "string"`) {
		t.Errorf("array item type mismatch: got %v", err)
	}

	enumContract := func(allowed string) string {
		return `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"c","type":"enum","allowed":` + allowed + `}]}}`
	}
	if err := checkType([]byte(enumContract(`["red","green"]`)), reflect.TypeOf(enumDoc{})); err != nil {
		t.Errorf("matching enum should pass: %v", err)
	}
	if err := checkType([]byte(enumContract(`["green","red"]`)), reflect.TypeOf(enumDoc{})); err != nil {
		t.Errorf("enum order is not significant: %v", err)
	}
	if err := checkType([]byte(enumContract(`["red","blue"]`)), reflect.TypeOf(enumDoc{})); err == nil || !strings.Contains(err.Error(), `enum value "green" is allowed by Go but missing`) {
		t.Errorf("enum missing Go value: got %v", err)
	}
	if err := checkType([]byte(enumContract(`["red","green","blue"]`)), reflect.TypeOf(enumDoc{})); err == nil || !strings.Contains(err.Error(), `contract declares enum value "blue"`) {
		t.Errorf("enum extra contract value: got %v", err)
	}
	if err := checkType([]byte(enumContract(`["red","green"]`)), reflect.TypeOf(plainStringEnum{})); err == nil || !strings.Contains(err.Error(), "not a named string type") {
		t.Errorf("plain string as enum: got %v", err)
	}
	if err := checkType([]byte(enumContract(`["red","green"]`)), reflect.TypeOf(shadeEnum{})); err == nil || !strings.Contains(err.Error(), "does not implement Allowed") {
		t.Errorf("named string without Allowed as enum: got %v", err)
	}
	stringContract := `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"c","type":"string"}]}}`
	if err := checkType([]byte(stringContract), reflect.TypeOf(enumDoc{})); err == nil || !strings.Contains(err.Error(), `contract type is "string"`) {
		t.Errorf("enum field declared plain string: got %v", err)
	}

	wrapperContract := `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"n","type":"nullable","of":"uint","reason":"string"},{"name":"b","type":"nullable","of":"bool","reason":"string"}]}}`
	if err := checkType([]byte(wrapperContract), reflect.TypeOf(wrapperDoc{})); err != nil {
		t.Errorf("matching nullable wrappers should pass: %v", err)
	}
	swapped := `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"n","type":"nullable","of":"bool","reason":"string"},{"name":"b","type":"nullable","of":"bool","reason":"string"}]}}`
	if err := checkType([]byte(swapped), reflect.TypeOf(wrapperDoc{})); err == nil || !strings.Contains(err.Error(), "nullable bool wrapper, Go type is reportjson.NullableUint") {
		t.Errorf("swapped nullable wrapper kind: got %v", err)
	}
	notWrapper := `{"schema_version":1,"root":{"type":"object","nullable":false,"fields":[{"name":"n","type":"uint64"},{"name":"b","type":"bool"}]}}`
	if err := checkType([]byte(notWrapper), reflect.TypeOf(wrapperDoc{})); err == nil || !strings.Contains(err.Error(), "Go type is reportjson.NullableUint") {
		t.Errorf("wrapper declared as scalar: got %v", err)
	}
}
