package reportjson

import (
	"encoding/json"
	"io"
)

// Encode writes the document as JSON indented with two spaces and terminated
// by a newline. Field order is the struct order, HTML escaping is off, and
// no timestamp or other volatile value is emitted, so the same report always
// produces the same bytes.
func Encode(w io.Writer, doc Document) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// EncodeLine writes v as one compact JSON line: no indentation, HTML
// escaping off, terminated by a single newline. It is the NDJSON line
// encoder: a newline inside a string is escaped by encoding/json, so one
// Encode call always produces exactly one line that can be decoded alone.
func EncodeLine(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
