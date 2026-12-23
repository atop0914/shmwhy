package tmpfs

import (
	"math"
	"strconv"
	"strings"
)

// DeclaredSizeBytes converts a tmpfs size= option value into bytes.
// Accepted: a plain decimal count of bytes, optionally followed by k/K
// (1024), m/M (1024^2) or g/G (1024^3). Anything else — a percentage, a
// sign, a fraction, an unknown suffix, an overflow — is not converted:
// returning a guessed number would let the report claim a match that is not
// there.
func DeclaredSizeBytes(text string) (uint64, bool) {
	s := strings.TrimSpace(text)
	if s == "" {
		return 0, false
	}
	var mult uint64 = 1
	switch s[len(s)-1] {
	case 'k', 'K':
		mult = 1 << 10
		s = s[:len(s)-1]
	case 'm', 'M':
		mult = 1 << 20
		s = s[:len(s)-1]
	case 'g', 'G':
		mult = 1 << 30
		s = s[:len(s)-1]
	}
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	if mult != 1 && v > math.MaxUint64/mult {
		return 0, false
	}
	return v * mult, true
}
