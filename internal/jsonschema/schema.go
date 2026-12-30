// Package jsonschema is the docs consistency gate for the JSON report.
//
// contract.json is embedded into this binary with //go:embed and is the
// single machine-readable description of the JSON document: every field
// name, type, nullability, enum value set, array item shape and the fields
// explicitly excluded with `json:"-"`. Check reflects over the real Go
// document types in internal/reportjson and compares the two in both
// directions: a field missing from the contract, a field declared in the
// contract but absent from Go, a type/nullability/enum mismatch, a missing
// reason companion on a nullable wrapper, an undeclared or bogus excluded
// field, a duplicate key, an unknown node type or a malformed contract is an
// error. It never skips and never passes on an empty or partial contract.
//
// The only dependencies are encoding/json and reflect.
package jsonschema

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/atop0914/shmwhy/internal/reportjson"
)

//go:embed contract.json
var contractFile []byte

//go:embed uidview_contract.json
var uidviewContractFile []byte

// uidviewContract is the contract bytes the uidview gate really checks. It
// is a variable rather than the embedded slice itself so a test can prove
// that the gate fails on a broken contract (a wrapper that returned nil
// would otherwise pass every test untouched).
var uidviewContract = uidviewContractFile

// Embedded returns a copy of the contract file bytes embedded at build time.
func Embedded() []byte { return append([]byte(nil), contractFile...) }

// UIDViewEmbedded returns a copy of the uidview contract file bytes embedded
// at build time.
func UIDViewEmbedded() []byte { return append([]byte(nil), uidviewContract...) }

// Check parses the contract bytes strictly and verifies that they describe
// exactly the JSON shape of reportjson.Document. Any bad input is an error.
func Check(data []byte) error {
	return checkType(data, reflect.TypeOf(reportjson.Document{}))
}

// CheckEmbedded verifies the embedded contract.json against the Go document.
func CheckEmbedded() error { return Check(contractFile) }

// CheckUIDView parses the uidview contract bytes strictly and verifies that
// they describe exactly the JSON shape of reportjson.UIDView. Any bad input
// is an error: the gate never skips and never passes on a partial contract.
func CheckUIDView(data []byte) error {
	return checkType(data, reflect.TypeOf(reportjson.UIDView{}))
}

// CheckUIDViewEmbedded verifies the embedded uidview_contract.json against
// reportjson.UIDView.
func CheckUIDViewEmbedded() error { return CheckUIDView(uidviewContract) }

func checkType(data []byte, root reflect.Type) error {
	c, err := parseContract(data)
	if err != nil {
		return err
	}
	if c.SchemaVersion != reportjson.SchemaVersion {
		return fmt.Errorf("contract schema_version is %d, want %d (reportjson.SchemaVersion)", c.SchemaVersion, reportjson.SchemaVersion)
	}
	return compareNode("$", c.Root, root)
}

// node is one node of the contract tree. JSON contract keys are mapped
// explicitly by parseNode; unknown keys are rejected there.
type node struct {
	Name     string
	Type     string
	Nullable bool
	Allowed  []string
	Of       string
	Reason   string
	Fields   []node
	Excluded []string
	Items    *node
}

type contract struct {
	SchemaVersion int
	Root          node
}

// parseStrictJSON decodes one JSON value and rejects duplicate keys at every
// nesting level as well as trailing content. encoding/json alone silently
// keeps the last duplicate key, which would let a drifted contract hide.
func parseStrictJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := readJSONValue(dec, "$")
	if err != nil {
		return nil, err
	}
	if tok, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("trailing data after JSON value: %w", err)
		}
		return nil, fmt.Errorf("trailing token %v after JSON value", tok)
	}
	return v, nil
}

func readJSONValue(dec *json.Decoder, path string) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		switch tok.(type) {
		case string, bool, json.Number, nil:
			return tok, nil
		default:
			return nil, fmt.Errorf("%s: unsupported JSON token %T", path, tok)
		}
	}
	switch delim {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			key, ok := keyTok.(string)
			if !ok {
				return nil, fmt.Errorf("%s: object key is not a string", path)
			}
			if _, dup := obj[key]; dup {
				return nil, fmt.Errorf("%s: duplicate key %q", path, key)
			}
			val, err := readJSONValue(dec, path+"."+key)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return obj, nil
	case '[':
		arr := []any{}
		for dec.More() {
			val, err := readJSONValue(dec, fmt.Sprintf("%s[%d]", path, len(arr)))
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("%s: unexpected delimiter %q", path, delim)
	}
}

func parseContract(data []byte) (contract, error) {
	var c contract
	if len(bytes.TrimSpace(data)) == 0 {
		return c, errors.New("contract is empty")
	}
	v, err := parseStrictJSON(data)
	if err != nil {
		return c, err
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return c, errors.New("contract: top level must be a JSON object")
	}
	if err := onlyKeys("contract", obj, "schema_version", "root"); err != nil {
		return c, err
	}
	svRaw, ok := obj["schema_version"]
	if !ok {
		return c, errors.New("contract: missing schema_version")
	}
	svNum, ok := svRaw.(json.Number)
	if !ok {
		return c, errors.New("contract.schema_version: must be an integer")
	}
	sv, err := strconv.ParseInt(svNum.String(), 10, 64)
	if err != nil {
		return c, fmt.Errorf("contract.schema_version: %q is not an integer", svNum.String())
	}
	if sv <= 0 {
		return c, fmt.Errorf("contract.schema_version: %d must be positive", sv)
	}
	rootRaw, ok := obj["root"]
	if !ok {
		return c, errors.New("contract: missing root")
	}
	root, err := parseNode("root", rootRaw, false)
	if err != nil {
		return c, err
	}
	if root.Type != "object" {
		return c, fmt.Errorf("contract.root: type is %q, want object", root.Type)
	}
	c.SchemaVersion = int(sv)
	c.Root = root
	return c, nil
}

func onlyKeys(path string, obj map[string]any, keys ...string) error {
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	var unknown []string
	for k := range obj {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("%s: unknown key %q", path, unknown[0])
	}
	return nil
}

func parseNode(path string, raw any, allowName bool) (node, error) {
	var n node
	obj, ok := raw.(map[string]any)
	if !ok {
		return n, fmt.Errorf("%s: node must be a JSON object", path)
	}
	if v, ok := obj["name"]; ok {
		if !allowName {
			return n, fmt.Errorf("%s: a name is not allowed on this node", path)
		}
		s, ok := v.(string)
		if !ok || s == "" {
			return n, fmt.Errorf("%s.name: must be a non-empty string", path)
		}
		n.Name = s
	} else if allowName {
		return n, fmt.Errorf("%s: field node has no name", path)
	}

	typeRaw, ok := obj["type"]
	if !ok {
		return n, fmt.Errorf("%s: missing type", path)
	}
	typ, ok := typeRaw.(string)
	if !ok || typ == "" {
		return n, fmt.Errorf("%s.type: must be a non-empty string", path)
	}
	n.Type = typ

	nullableRaw, hasNullable := obj["nullable"]
	if hasNullable {
		b, ok := nullableRaw.(bool)
		if !ok {
			return n, fmt.Errorf("%s.nullable: must be true or false", path)
		}
		n.Nullable = b
	}

	switch typ {
	case "int", "uint64", "uint32", "string", "bool":
		if hasNullable {
			return n, fmt.Errorf("%s: type %q can never be null and must not declare nullable", path, typ)
		}
		if err := onlyKeys(path, obj, "name", "type"); err != nil {
			return n, err
		}
	case "enum":
		if hasNullable {
			return n, fmt.Errorf("%s: an enum value is never null and must not declare nullable", path)
		}
		if err := onlyKeys(path, obj, "name", "type", "allowed"); err != nil {
			return n, err
		}
		allowedRaw, ok := obj["allowed"]
		if !ok {
			return n, fmt.Errorf("%s: enum node must declare allowed", path)
		}
		arr, ok := allowedRaw.([]any)
		if !ok || len(arr) == 0 {
			return n, fmt.Errorf("%s.allowed: must be a non-empty array of strings", path)
		}
		seen := map[string]bool{}
		for i, item := range arr {
			s, ok := item.(string)
			if !ok || s == "" {
				return n, fmt.Errorf("%s.allowed[%d]: must be a non-empty string", path, i)
			}
			if seen[s] {
				return n, fmt.Errorf("%s.allowed: duplicate enum value %q", path, s)
			}
			seen[s] = true
			n.Allowed = append(n.Allowed, s)
		}
	case "nullable":
		if hasNullable {
			return n, fmt.Errorf("%s: a nullable wrapper object is never null itself; nullable belongs to the wrapper's value field", path)
		}
		if err := onlyKeys(path, obj, "name", "type", "of", "reason"); err != nil {
			return n, err
		}
		ofRaw, ok := obj["of"]
		if !ok {
			return n, fmt.Errorf("%s: nullable node must declare of (uint or bool)", path)
		}
		of, ok := ofRaw.(string)
		if !ok || (of != "uint" && of != "bool") {
			return n, fmt.Errorf("%s.of: got %v, want uint or bool", path, ofRaw)
		}
		n.Of = of
		reasonRaw, ok := obj["reason"]
		if !ok {
			return n, fmt.Errorf("%s: a nullable node must declare its reason companion (\"reason\": \"string\")", path)
		}
		reason, ok := reasonRaw.(string)
		if !ok || reason != "string" {
			return n, fmt.Errorf("%s.reason: got %v, want the string companion declaration \"string\"", path, reasonRaw)
		}
		n.Reason = reason
	case "object":
		if !hasNullable {
			return n, fmt.Errorf("%s: object node must declare nullable explicitly", path)
		}
		if err := onlyKeys(path, obj, "name", "type", "nullable", "fields", "excluded"); err != nil {
			return n, err
		}
		fieldsRaw, ok := obj["fields"]
		if !ok {
			return n, fmt.Errorf("%s: object node must declare fields", path)
		}
		arr, ok := fieldsRaw.([]any)
		if !ok || len(arr) == 0 {
			return n, fmt.Errorf("%s.fields: must be a non-empty array of field nodes", path)
		}
		seen := map[string]bool{}
		for i, item := range arr {
			child, err := parseNode(fmt.Sprintf("%s.fields[%d]", path, i), item, true)
			if err != nil {
				return n, err
			}
			if seen[child.Name] {
				return n, fmt.Errorf("%s.fields: duplicate field name %q", path, child.Name)
			}
			seen[child.Name] = true
			n.Fields = append(n.Fields, child)
		}
		if exclRaw, ok := obj["excluded"]; ok {
			exclArr, ok := exclRaw.([]any)
			if !ok {
				return n, fmt.Errorf("%s.excluded: must be an array of Go field names", path)
			}
			seenExcl := map[string]bool{}
			for i, item := range exclArr {
				s, ok := item.(string)
				if !ok || s == "" {
					return n, fmt.Errorf("%s.excluded[%d]: must be a non-empty string", path, i)
				}
				if seenExcl[s] {
					return n, fmt.Errorf("%s.excluded: duplicate excluded field %q", path, s)
				}
				seenExcl[s] = true
				n.Excluded = append(n.Excluded, s)
			}
		}
	case "array":
		if !hasNullable {
			return n, fmt.Errorf("%s: array node must declare nullable explicitly", path)
		}
		if err := onlyKeys(path, obj, "name", "type", "nullable", "items"); err != nil {
			return n, err
		}
		itemsRaw, ok := obj["items"]
		if !ok {
			return n, fmt.Errorf("%s: array node must declare items", path)
		}
		item, err := parseNode(path+"[]", itemsRaw, false)
		if err != nil {
			return n, err
		}
		n.Items = &item
	default:
		return n, fmt.Errorf("%s: unknown type %q", path, typ)
	}
	return n, nil
}

var (
	typeInt          = reflect.TypeOf(int(0))
	typeUint64       = reflect.TypeOf(uint64(0))
	typeUint32       = reflect.TypeOf(uint32(0))
	typeString       = reflect.TypeOf("")
	typeBool         = reflect.TypeOf(false)
	typeNullableUint = reflect.TypeOf(reportjson.NullableUint{})
	typeNullableBool = reflect.TypeOf(reportjson.NullableBool{})
)

type allowedProvider interface {
	Allowed() []string
}

func compareNode(path string, n node, t reflect.Type) error {
	switch n.Type {
	case "int":
		if t != typeInt {
			return typeMismatch(path, n.Type, t)
		}
	case "uint64":
		if t != typeUint64 {
			return typeMismatch(path, n.Type, t)
		}
	case "uint32":
		if t != typeUint32 {
			return typeMismatch(path, n.Type, t)
		}
	case "string":
		if t != typeString {
			return typeMismatch(path, n.Type, t)
		}
	case "bool":
		if t != typeBool {
			return typeMismatch(path, n.Type, t)
		}
	case "enum":
		if t.Kind() != reflect.String || t == typeString {
			return fmt.Errorf("%s: contract declares an enum, but Go type %s is not a named string type", path, t)
		}
		p, ok := reflect.Zero(t).Interface().(allowedProvider)
		if !ok {
			return fmt.Errorf("%s: contract declares an enum, but Go type %s does not implement Allowed() []string", path, t)
		}
		if err := compareEnum(path, n.Allowed, p.Allowed()); err != nil {
			return err
		}
	case "nullable":
		want := typeNullableUint
		if n.Of == "bool" {
			want = typeNullableBool
		}
		if t != want {
			return fmt.Errorf("%s: contract declares a nullable %s wrapper, Go type is %s (want %s)", path, n.Of, t, want)
		}
		if err := checkWrapperWire(path, n.Of); err != nil {
			return err
		}
	case "object":
		return compareObject(path, n, t)
	case "array":
		if t.Kind() != reflect.Slice {
			return fmt.Errorf("%s: contract declares an array, Go type is %s (want a slice)", path, t)
		}
		if n.Items == nil {
			return fmt.Errorf("%s: array node has no items", path)
		}
		return compareNode(path+"[]", *n.Items, t.Elem())
	default:
		return fmt.Errorf("%s: unknown contract type %q", path, n.Type)
	}
	return nil
}

func typeMismatch(path, want string, t reflect.Type) error {
	return fmt.Errorf("%s: contract type is %q, Go type is %s", path, want, t)
}

func compareEnum(path string, contractVals, goVals []string) error {
	if len(goVals) == 0 {
		return fmt.Errorf("%s: Go Allowed() returns no values", path)
	}
	contractSet := make(map[string]bool, len(contractVals))
	for _, v := range contractVals {
		contractSet[v] = true
	}
	goSet := make(map[string]bool, len(goVals))
	for _, v := range goVals {
		if goSet[v] {
			return fmt.Errorf("%s: Go Allowed() repeats %q", path, v)
		}
		goSet[v] = true
		if !contractSet[v] {
			return fmt.Errorf("%s: enum value %q is allowed by Go but missing from the contract", path, v)
		}
	}
	for _, v := range contractVals {
		if !goSet[v] {
			return fmt.Errorf("%s: contract declares enum value %q that Go does not allow", path, v)
		}
	}
	return nil
}

// checkWrapperWire proves that the wrapper's reason companion declared in
// the contract really is the `reason` key of the encoded wrapper.
func checkWrapperWire(path, of string) error {
	var known, unknown any
	if of == "uint" {
		known, unknown = reportjson.KnownUint(0), reportjson.UnknownUint("x")
	} else {
		known, unknown = reportjson.KnownBool(false), reportjson.UnknownBool("x")
	}
	cases := []struct {
		name string
		v    any
		null bool
		why  string
	}{
		{"known", known, false, ""},
		{"unknown", unknown, true, "x"},
	}
	for _, tc := range cases {
		data, err := json.Marshal(tc.v)
		if err != nil {
			return fmt.Errorf("%s: %s wrapper cannot be encoded: %v", path, tc.name, err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return fmt.Errorf("%s: %s wrapper is not a JSON object: %v", path, tc.name, err)
		}
		if len(fields) != 2 {
			return fmt.Errorf("%s: %s wrapper encodes %d keys, want exactly value and reason", path, tc.name, len(fields))
		}
		valRaw, ok := fields["value"]
		if !ok {
			return fmt.Errorf("%s: %s wrapper has no value key", path, tc.name)
		}
		reasonRaw, ok := fields["reason"]
		if !ok {
			return fmt.Errorf("%s: %s wrapper has no reason key, but the contract declares one", path, tc.name)
		}
		var reason string
		if err := json.Unmarshal(reasonRaw, &reason); err != nil {
			return fmt.Errorf("%s: %s wrapper reason is not a string: %v", path, tc.name, err)
		}
		isNull := string(bytes.TrimSpace(valRaw)) == "null"
		if isNull != tc.null {
			return fmt.Errorf("%s: %s wrapper value null=%v, want null=%v", path, tc.name, isNull, tc.null)
		}
		if tc.null {
			if reason != tc.why {
				return fmt.Errorf("%s: unknown wrapper reason = %q, want %q", path, reason, tc.why)
			}
		} else if reason != "" {
			return fmt.Errorf("%s: known wrapper reason = %q, want empty", path, reason)
		}
	}
	return nil
}

type goField struct {
	jsonName string
	goName   string
	typ      reflect.Type
}

func compareObject(path string, n node, t reflect.Type) error {
	isPtr := false
	if t.Kind() == reflect.Pointer {
		isPtr = true
		t = t.Elem()
		if t.Kind() != reflect.Struct {
			return fmt.Errorf("%s: contract declares an object, Go type points to %s (want pointer to struct)", path, t)
		}
	}
	if t.Kind() != reflect.Struct {
		return fmt.Errorf("%s: contract declares an object, Go type is %s (want struct)", path, t)
	}
	if n.Nullable != isPtr {
		if isPtr {
			return fmt.Errorf("%s: Go type *%s can be null, but the contract declares nullable=false", path, t.Name())
		}
		return fmt.Errorf("%s: contract declares nullable=true, but Go type %s is a struct value that cannot be null", path, t.Name())
	}

	var goFields []goField
	var goExcluded []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			return fmt.Errorf("%s: Go struct %s embeds %s; embedded fields are not supported", path, t.Name(), f.Name)
		}
		if f.PkgPath != "" {
			continue // unexported field: encoding/json ignores it
		}
		tag, ok := f.Tag.Lookup("json")
		if !ok {
			return fmt.Errorf("%s: exported Go field %s.%s has no json tag (every field must be declared or excluded)", path, t.Name(), f.Name)
		}
		name, opts, _ := strings.Cut(tag, ",")
		if opts != "" {
			return fmt.Errorf("%s: Go field %s.%s has json tag options %q; fixed shape forbids omitempty and other options", path, t.Name(), f.Name, opts)
		}
		if name == "-" {
			goExcluded = append(goExcluded, f.Name)
			continue
		}
		if name == "" {
			return fmt.Errorf("%s: Go field %s.%s has an empty json name", path, t.Name(), f.Name)
		}
		for _, prev := range goFields {
			if prev.jsonName == name {
				return fmt.Errorf("%s: Go struct %s uses json name %q for both %s and %s", path, t.Name(), name, prev.goName, f.Name)
			}
		}
		goFields = append(goFields, goField{jsonName: name, goName: f.Name, typ: f.Type})
	}

	contractExcluded := make(map[string]bool, len(n.Excluded))
	for _, name := range n.Excluded {
		contractExcluded[name] = true
	}
	goExcludedSet := make(map[string]bool, len(goExcluded))
	for _, name := range goExcluded {
		goExcludedSet[name] = true
		if !contractExcluded[name] {
			return fmt.Errorf("%s: Go field %s.%s is excluded with json:\"-\" but the contract's excluded list does not declare it", path, t.Name(), name)
		}
	}
	for _, name := range n.Excluded {
		if !goExcludedSet[name] {
			return fmt.Errorf("%s: contract lists excluded field %q, but %s has no exported json:\"-\" field with that Go name", path, name, t.Name())
		}
	}

	contractNames := make(map[string]bool, len(n.Fields))
	for _, f := range n.Fields {
		contractNames[f.Name] = true
	}
	goNames := make(map[string]bool, len(goFields))
	for _, f := range goFields {
		goNames[f.jsonName] = true
	}
	for _, f := range goFields {
		if !contractNames[f.jsonName] {
			return fmt.Errorf("%s.%s: Go field %s.%s is serialized as %q but the contract does not declare it", path, f.jsonName, t.Name(), f.goName, f.jsonName)
		}
	}
	for _, f := range n.Fields {
		if !goNames[f.Name] {
			return fmt.Errorf("%s.%s: contract declares field %q, but Go struct %s has no such exported json field", path, f.Name, f.Name, t.Name())
		}
	}
	if len(n.Fields) != len(goFields) {
		return fmt.Errorf("%s: contract declares %d fields, Go struct %s has %d", path, len(n.Fields), t.Name(), len(goFields))
	}
	for i := range n.Fields {
		if n.Fields[i].Name != goFields[i].jsonName {
			return fmt.Errorf("%s: field order differs at index %d: contract has %q, Go struct %s has %q", path, i, n.Fields[i].Name, t.Name(), goFields[i].jsonName)
		}
		if err := compareNode(path+"."+n.Fields[i].Name, n.Fields[i], goFields[i].typ); err != nil {
			return err
		}
	}
	return nil
}
