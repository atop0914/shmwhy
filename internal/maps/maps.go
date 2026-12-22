// Package maps reads the System V shared-memory names out of
// /proc/<pid>/maps.
//
// Every SysV attachment appears as a mapping whose path is
// "/SYSV%08x (deleted)" — the kernel prints the segment *key* in hex, not the
// shmid. The "(deleted)" suffix is printed for live segments too, because the
// kernel's shm dentry is unhashed; it is not evidence that the segment was
// removed.
package maps

import (
	"strconv"
	"strings"
)

const sysvPrefix = "/SYSV"

// ParseSYSV counts, per key, how many mapping lines in one maps body name a
// System V segment. A process can attach the same segment more than once, so
// the count is mappings, not segments.
//
// malformed counts lines whose path starts with /SYSV but does not have the
// kernel's exact eight-hex-digit shape. They are reported rather than ignored:
// silently dropping one would hide an attachment.
func ParseSYSV(data []byte) (counts map[uint32]int, malformed int) {
	counts = map[uint32]int{}
	for _, line := range strings.Split(string(data), "\n") {
		path, ok := pathField(line)
		if !ok || !strings.HasPrefix(path, sysvPrefix) {
			continue
		}
		key, ok := parseName(path)
		if !ok {
			malformed++
			continue
		}
		counts[key]++
	}
	return counts, malformed
}

// pathField returns the sixth column of a maps line (the path). It is taken as
// the rest of the line because a path may contain spaces.
func pathField(line string) (string, bool) {
	rest := strings.TrimLeft(line, " \t")
	for i := 0; i < 5; i++ {
		j := strings.IndexAny(rest, " \t")
		if j < 0 {
			return "", false
		}
		rest = strings.TrimLeft(rest[j:], " \t")
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

func parseName(path string) (uint32, bool) {
	name := strings.TrimSuffix(path, " (deleted)")
	if len(name) != len(sysvPrefix)+8 || !strings.HasPrefix(name, sysvPrefix) {
		return 0, false
	}
	hex := name[len(sysvPrefix):]
	for i := 0; i < len(hex); i++ {
		c := hex[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}
