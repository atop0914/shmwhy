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
