package procfs

import (
	"fmt"
	"strconv"
	"strings"
)

// NSLink is one namespace magic link, parsed from the text readlink prints
// for a /proc/<pid>/ns/<kind> link, for example "ipc:[4026532221]".
type NSLink struct {
	Text  string // the raw readlink text
	Kind  string // the namespace kind before the colon, e.g. "ipc"
	Inode uint64 // the namespace inode between the brackets; never 0
}

// ParseNSLink parses the readlink text of a namespace link. The kernel
// prints "<kind>:[<inode>]"; anything else is an error. An inode of 0 is
// rejected too: it is not a namespace inode, and two failures must never
// compare equal and be mistaken for the same namespace.
func ParseNSLink(text string) (NSLink, error) {
	open := strings.Index(text, ":[")
	if open <= 0 || !strings.HasSuffix(text, "]") {
		return NSLink{}, fmt.Errorf("namespace link %q is not of the form <kind>:[<inode>]", text)
	}
	kind := text[:open]
	for i := 0; i < len(kind); i++ {
		c := kind[i]
		if (c < 'a' || c > 'z') && c != '_' {
			return NSLink{}, fmt.Errorf("namespace link %q has kind %q, which is not a plain lowercase name", text, kind)
		}
	}
	digits := text[open+2 : len(text)-1]
	if digits == "" {
		return NSLink{}, fmt.Errorf("namespace link %q has no inode number", text)
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return NSLink{}, fmt.Errorf("namespace link %q has inode %q, which is not a decimal number", text, digits)
		}
	}
	ino, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return NSLink{}, fmt.Errorf("namespace link %q: inode %q does not fit in 64 bits", text, digits)
	}
	if ino == 0 {
		return NSLink{}, fmt.Errorf("namespace link %q reports inode 0, which is not a namespace inode", text)
	}
	return NSLink{Text: text, Kind: kind, Inode: ino}, nil
}
