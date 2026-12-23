// Package tmpfs reads the facts about one tmpfs mount out of
// /proc/self/mountinfo and turns the size= option text into bytes.
//
// It is pure: bytes in, values out. It never touches /proc itself; the caller
// reads the file.
package tmpfs

import (
	"fmt"
	"strings"
)

// Mount is what mountinfo says about one mount point.
//
// Found=false means no line named the mount point: that is a state, not an
// error. A matching line whose fields do not have the kernel's shape is
// Found=true with Reason set — it must not be silently treated as "not
// mounted", because the mount is listed.
type Mount struct {
	Found        bool
	Fstype       string
	Source       string
	MountPoint   string
	MountOptions []string
	Options      []string // super options, after fstype and source
	SizeDeclared bool     // a size= option is present (its value may be empty)
	DeclaredSize string   // raw text after size=, "" when absent or empty
	Reason       string   // non-empty when a matching line could not be parsed
}

// ParseMountInfo finds the mount at mountPoint in a mountinfo body. When the
// same mount point appears more than once (stacked mounts) the last line is
// the visible one and wins. The four kernel escapes are decoded in the mount
// point field before comparing.
func ParseMountInfo(data []byte, mountPoint string) Mount {
	var out Mount
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if unescape(fields[4]) != mountPoint {
			continue
		}
		out = parseLine(fields, mountPoint)
	}
	return out
}

func parseLine(fields []string, mountPoint string) Mount {
	m := Mount{Found: true, MountPoint: mountPoint}
	sep := -1
	for i := 5; i < len(fields); i++ {
		if fields[i] == "-" {
			sep = i
			break
		}
	}
	if sep < 0 {
		m.Reason = fmt.Sprintf("mountinfo line for %s has no %q separator", mountPoint, " - ")
		return m
	}
	if sep < 6 {
		m.Reason = fmt.Sprintf("mountinfo line for %s has %d fields before %q, want at least 6", mountPoint, sep, " - ")
		return m
	}
	rest := fields[sep+1:]
	if len(rest) < 3 {
		m.Reason = fmt.Sprintf("mountinfo line for %s has %d fields after %q, want 3 (fstype, source, super options)", mountPoint, len(rest), " - ")
		return m
	}
	m.MountOptions = splitOptions(fields[5])
	m.Fstype = rest[0]
	m.Source = unescape(rest[1])
	m.Options = splitOptions(rest[2])
	if v, ok := findOption(m.Options, "size"); ok {
		m.SizeDeclared = true
		m.DeclaredSize = v
	} else if v, ok := findOption(m.MountOptions, "size"); ok {
		m.SizeDeclared = true
		m.DeclaredSize = v
	}
	return m
}

func splitOptions(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func findOption(opts []string, key string) (string, bool) {
	prefix := key + "="
	for _, o := range opts {
		if strings.HasPrefix(o, prefix) {
			return o[len(prefix):], true
		}
	}
	return "", false
}

// unescape decodes the four escapes the kernel uses in mountinfo fields:
// space (\040), tab (\011), newline (\012) and backslash (\134). Any other
// character is kept as printed.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			switch s[i+1 : i+4] {
			case "040":
				b.WriteByte(' ')
				i += 3
				continue
			case "011":
				b.WriteByte('\t')
				i += 3
				continue
			case "012":
				b.WriteByte('\n')
				i += 3
				continue
			case "134":
				b.WriteByte('\\')
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
