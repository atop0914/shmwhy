// Package limits turns the kernel's shared-memory sysctl values into
// quantities that can say "unknown" without pretending to be zero.
//
// The package is pure: the bytes come from internal/procfs, the page size
// comes from the caller. That keeps the overflow arithmetic testable without
// a kernel.
package limits

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Quantity is a sysctl value that may be unreadable. Known=false is
// "unknown", never zero: a limit nobody could read must not read as "no room"
// or "no limit".
type Quantity struct {
	Known  bool
	Value  uint64
	Reason string
}

// Shm holds the three per-IPC-namespace limits that govern System V shared
// memory. They are per namespace, not per UID: every process in the namespace
// draws on the same budget.
type Shm struct {
	MaxBytes    Quantity // /proc/sys/kernel/shmmax — largest single segment, bytes
	TotalPages  Quantity // /proc/sys/kernel/shmall — total pages across segments
	MaxSegments Quantity // /proc/sys/kernel/shmmni — number of segments
	PageSize    int
}

// ParseUint parses a sysctl body: optional surrounding whitespace around a
// plain decimal number. Anything else (empty, sign, garbage, overflow) is an
// error, because a value that is not a number is not a limit.
func ParseUint(text string) (uint64, error) {
	s := strings.TrimSpace(text)
	if s == "" {
		return 0, errors.New("empty value")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%q is not a decimal number", s)
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q does not fit in 64 bits", s)
	}
	return v, nil
}

// FromBytes turns the result of reading one sysctl file into a Quantity.
func FromBytes(data []byte, readErr error) Quantity {
	return FromBytesAt(data, readErr, "")
}

// FromBytesAt is FromBytes with a source label prefixed to parse errors. A
// read error is left as the OS returned it, because a *PathError already
// names the path and prefixing it would print the path twice.
func FromBytesAt(data []byte, readErr error, source string) Quantity {
	if readErr != nil {
		return Quantity{Reason: readErr.Error()}
	}
	v, err := ParseUint(string(data))
	if err != nil {
		reason := err.Error()
		if source != "" {
			reason = source + ": " + reason
		}
		return Quantity{Reason: reason}
	}
	return Quantity{Known: true, Value: v}
}

// TotalBytes converts SHMALL (pages) into bytes. On a real machine SHMALL can
// be 18446744073692774399 pages, which does not fit in bytes: multiplying
// blindly would wrap to a small number and claim there is almost no shared
// memory when the truth is the opposite. saturated=true means "more than any
// representable byte count", not "2^64-1 bytes".
func (l Shm) TotalBytes() (bytes uint64, saturated, known bool) {
	if !l.TotalPages.Known || l.PageSize <= 0 {
		return 0, false, false
	}
	ps := uint64(l.PageSize)
	if l.TotalPages.Value > math.MaxUint64/ps {
		return math.MaxUint64, true, true
	}
	return l.TotalPages.Value * ps, false, true
}
