// Package reportjson renders the whole shmwhy report as one JSON document
// with a fixed shape, built from the very report values the text renderer
// prints: no verdict, count or comparison is recomputed here, so the JSON
// document and the text output of the same measurement always agree.
//
// # Three states
//
// The JSON document never folds "could not be measured" into zero or into an
// empty list:
//
//   - a count that could not be measured is null with a non-empty reason;
//   - a count that was measured and is zero is the number 0;
//   - a list that could not be measured is null;
//   - a list that was measured and is empty is [].
//
// Scalars that may be unknown (uint and boolean) are always encoded as the
// wrapper object {"value": <value|null>, "reason": "<text>"}. reason is
// non-empty exactly when value is null. A measured zero is
// {"value": 0, "reason": ""}, which is a different document from
// {"value": null, "reason": "..."}: there is no way to confuse the two.
// Objects and lists that may be missing are plain JSON null; the contract
// names the sibling field whose text explains the null (for example
// ledger.table_reason for ledger.rows).
//
// # Fixed shape
//
// Field names and order are the struct order below, indentation is two
// spaces and the document ends with a newline. Volatile kernel timestamps
// (segment atime/dtime/ctime, sem otime/ctime, msg stime/rtime/ctime) are
// carried on the types but excluded with `json:"-"`, so the same measurement
// always produces the same bytes.
package reportjson

import (
	"encoding/json"
	"errors"
	"fmt"
)

// SchemaVersion is the version of the JSON document shape. It is written in
// the document's schema_version field and declared in the contract file.
const SchemaVersion = 1

// noReason replaces an empty reason on an unknown value: a null never leaves
// this package without a reason.
const noReason = "reason not recorded"

// Wire shapes written by MarshalJSON: value first, then reason.
type uintWire struct {
	Value  *uint64 `json:"value"`
	Reason string  `json:"reason"`
}

type boolWire struct {
	Value  *bool  `json:"value"`
	Reason string `json:"reason"`
}

// NullableUint is a count that may be unknown. In JSON it is always
// {"value": <number|null>, "reason": "<text>"}.
type NullableUint struct {
	known  bool
	value  uint64
	reason string
}

// KnownUint is a count that was measured: {"value": n, "reason": ""}.
func KnownUint(v uint64) NullableUint {
	return NullableUint{known: true, value: v}
}

// UnknownUint is a count that could not be measured: {"value": null,
// "reason": reason}. An empty reason is replaced by a fixed placeholder so
// the wrapper can never claim an unknown without saying why.
func UnknownUint(reason string) NullableUint {
	if reason == "" {
		reason = noReason
	}
	return NullableUint{reason: reason}
}

// Known reports whether the count was measured.
func (n NullableUint) Known() bool { return n.known }

// Value returns the count and whether it is known.
func (n NullableUint) Value() (uint64, bool) { return n.value, n.known }

// Reason returns why the count is unknown; empty when it is known.
func (n NullableUint) Reason() string { return n.reason }

// MarshalJSON writes {"value": <number|null>, "reason": "<text>"}.
func (n NullableUint) MarshalJSON() ([]byte, error) {
	reason := n.reason
	if !n.known && reason == "" {
		// Even the zero value must not encode an unknown without a reason.
		reason = noReason
	}
	w := uintWire{Reason: reason}
	if n.known {
		v := n.value
		w.Value = &v
	}
	return json.Marshal(w)
}

// UnmarshalJSON reads the wrapper strictly: it must be a JSON object with
// exactly the two keys value and reason, consistent with each other (null
// value with a non-empty reason, or a number with an empty reason).
func (n *NullableUint) UnmarshalJSON(data []byte) error {
	fields, err := wrapperFields(data)
	if err != nil {
		return fmt.Errorf("nullable uint: %w", err)
	}
	var value *uint64
	if err := json.Unmarshal(fields["value"], &value); err != nil {
		return fmt.Errorf("nullable uint value: %w", err)
	}
	var reason *string
	if err := json.Unmarshal(fields["reason"], &reason); err != nil {
		return fmt.Errorf("nullable uint reason: %w", err)
	}
	if reason == nil {
		return errors.New("nullable uint: reason must be a string")
	}
	switch {
	case value == nil && *reason == "":
		return errors.New("nullable uint: value is null but reason is empty")
	case value != nil && *reason != "":
		return errors.New("nullable uint: a known value must carry an empty reason")
	case value == nil:
		*n = NullableUint{reason: *reason}
	default:
		*n = KnownUint(*value)
	}
	return nil
}

// wrapperFields checks the wrapper's exact key set. It rejects non-objects,
// missing keys and any extra key.
func wrapperFields(data []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("not a JSON object")
	}
	if len(fields) != 2 {
		return nil, fmt.Errorf("has %d keys, want exactly value and reason", len(fields))
	}
	for _, k := range []string{"value", "reason"} {
		if _, ok := fields[k]; !ok {
			return nil, fmt.Errorf("missing key %q", k)
		}
	}
	return fields, nil
}

// NullableBool is a flag that may be unknown, encoded exactly like
// NullableUint with a boolean value.
type NullableBool struct {
	known  bool
	value  bool
	reason string
}

// KnownBool is a flag that was measured: {"value": b, "reason": ""}.
func KnownBool(v bool) NullableBool {
	return NullableBool{known: true, value: v}
}

// UnknownBool is a flag that could not be measured: {"value": null,
// "reason": reason}.
func UnknownBool(reason string) NullableBool {
	if reason == "" {
		reason = noReason
	}
	return NullableBool{reason: reason}
}

// Known reports whether the flag was measured.
func (b NullableBool) Known() bool { return b.known }

// Value returns the flag and whether it is known.
func (b NullableBool) Value() (bool, bool) { return b.value, b.known }

// Reason returns why the flag is unknown; empty when it is known.
func (b NullableBool) Reason() string { return b.reason }

// MarshalJSON writes {"value": <bool|null>, "reason": "<text>"}.
func (b NullableBool) MarshalJSON() ([]byte, error) {
	reason := b.reason
	if !b.known && reason == "" {
		reason = noReason
	}
	w := boolWire{Reason: reason}
	if b.known {
		v := b.value
		w.Value = &v
	}
	return json.Marshal(w)
}

// UnmarshalJSON reads the wrapper strictly, like NullableUint.
func (b *NullableBool) UnmarshalJSON(data []byte) error {
	fields, err := wrapperFields(data)
	if err != nil {
		return fmt.Errorf("nullable bool: %w", err)
	}
	var value *bool
	if err := json.Unmarshal(fields["value"], &value); err != nil {
		return fmt.Errorf("nullable bool value: %w", err)
	}
	var reason *string
	if err := json.Unmarshal(fields["reason"], &reason); err != nil {
		return fmt.Errorf("nullable bool reason: %w", err)
	}
	if reason == nil {
		return errors.New("nullable bool: reason must be a string")
	}
	switch {
	case value == nil && *reason == "":
		return errors.New("nullable bool: value is null but reason is empty")
	case value != nil && *reason != "":
		return errors.New("nullable bool: a known value must carry an empty reason")
	case value == nil:
		*b = NullableBool{reason: *reason}
	default:
		*b = KnownBool(*value)
	}
	return nil
}
