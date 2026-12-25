package procfs

import (
	"path"
	"strconv"
	"strings"
)

// FileScanBudget caps how many processes and descriptors one file scan
// reads. A zero (or negative) field selects the package default. Reaching a
// cap is reported in FileScan.BudgetHit; it is never a silent truncation.
type FileScanBudget struct {
	MaxProcs int
	MaxFDs   int
}

const (
	DefaultMaxProcs = 8192
	DefaultMaxFDs   = 131072
)

func (b FileScanBudget) limits() (procs, fds int) {
	procs, fds = b.MaxProcs, b.MaxFDs
	if procs <= 0 {
		procs = DefaultMaxProcs
	}
	if fds <= 0 {
		fds = DefaultMaxFDs
	}
	return procs, fds
}

// ScanGap is a read failure during a file scan. It costs coverage and is
// never turned into a zero claim. PID 0 marks a whole-scan failure (the
// process list itself could not be read).
type ScanGap struct {
	PID    int
	Stage  string // "process list", "maps", "fd directory", "fd link", "fd stat"
	Reason string
}

// FDLink is one open descriptor whose readlink target lies inside the
// measured directory. Target is the link text verbatim, including the
// kernel's " (deleted)" suffix for an unlinked file. The metadata fields
// come from stat(2) through /proc/<pid>/fd/<n> (the magic link is followed),
// which is still available after the file was unlinked and has nlink 0.
type FDLink struct {
	PID    int
	FD     int
	Target string
	Kind   EntryKind
	Dev    uint64
	Ino    uint64
	UID    uint32
	Nlink  uint64
	Size   uint64
}

// MapRef is one /proc/<pid>/maps line whose path lies inside the measured
// directory. Path keeps the " (deleted)" suffix verbatim. Dev is decoded
// from the maps "MAJOR:MINOR" hex column into the same encoding stat(2)
// reports in Stat_t.Dev, so it can be matched against FDLink identities.
type MapRef struct {
	PID  int
	Path string
	Dev  uint64
	Ino  uint64
}

// FileScan is the raw result of walking <proc>/<pid>/maps and
// <proc>/<pid>/fd for one measured directory. It is data only; the pure
// shmfiles package turns it into the ledger.
type FileScan struct {
	FDs  []FDLink
	Maps []MapRef

	ProcsSeen     int // numeric entries listed in <proc>
	ProcsScanned  int // processes actually examined
	ProcsVanished int // processes whose maps vanished (ENOENT churn)
	FDDirsGone    int // processes whose fd directory vanished (ENOENT churn)
	FDsSeen       int // fd entries examined (counts against MaxFDs)
	FDsVanished   int // fd links that vanished mid-scan (ENOENT churn)
	MapsMalformed int // devshm mapping lines with unreadable dev/inode
	Gaps          []ScanGap
	BudgetHit     string
}

// DecodeMapDev decodes the "MAJOR:MINOR" hex column of /proc/<pid>/maps into
// the device encoding stat(2) reports in Stat_t.Dev (Linux new_encode_dev).
func DecodeMapDev(col string) (uint64, bool) {
	majS, minS, ok := strings.Cut(col, ":")
	if !ok || majS == "" || minS == "" || strings.Contains(minS, ":") {
		return 0, false
	}
	major, err := strconv.ParseUint(majS, 16, 64)
	if err != nil {
		return 0, false
	}
	minor, err := strconv.ParseUint(minS, 16, 64)
	if err != nil {
		return 0, false
	}
	// Linux dev_t: 12 bits major, 20 bits minor. Anything larger is not a
	// device number; refusing it keeps a malformed line from aliasing
	// another device through truncation.
	if major > 0xfff || minor > 0xfffff {
		return 0, false
	}
	return (minor & 0xff) | (major << 8) | ((minor & ^uint64(0xff)) << 12), true
}

// StripDeleted removes the kernel's trailing " (deleted)" marker from a maps
// path or /proc/<pid>/fd target.
func StripDeleted(p string) string {
	return strings.TrimSuffix(p, " (deleted)")
}

// UnderDir reports whether p names an entry strictly inside dir (not dir
// itself and not a sibling sharing its string prefix). A trailing
// " (deleted)" marker on p is ignored for the comparison.
func UnderDir(p, dir string) bool {
	raw := path.Clean(StripDeleted(p))
	base := path.Clean(dir)
	if base == "/" {
		return strings.HasPrefix(raw, "/") && raw != "/"
	}
	return strings.HasPrefix(raw, base+"/") && len(raw) > len(base)+1
}

// ParseDevShmMaps extracts the mapping lines of one process whose path lies
// inside devshm. A maps line without a path column (five fields) is not a
// file mapping and is ignored. A line whose path is under devshm but whose
// device or inode column cannot be decoded is counted as malformed rather
// than dropped.
func ParseDevShmMaps(pid int, data []byte, devshm string) (refs []MapRef, malformed int) {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cols, p, ok := splitMapLine(line)
		if !ok || !UnderDir(p, devshm) {
			continue
		}
		dev, ok := DecodeMapDev(cols[3])
		if !ok {
			malformed++
			continue
		}
		ino, err := strconv.ParseUint(cols[4], 10, 64)
		if err != nil {
			malformed++
			continue
		}
		refs = append(refs, MapRef{PID: pid, Path: p, Dev: dev, Ino: ino})
	}
	return refs, malformed
}

// splitMapLine splits a /proc/<pid>/maps line into its first five
// whitespace-separated columns and the path (the rest of the line, since a
// path may contain spaces).
func splitMapLine(line string) (cols [5]string, p string, ok bool) {
	rest := strings.TrimLeft(line, " \t")
	for i := 0; i < 5; i++ {
		j := strings.IndexAny(rest, " \t")
		if j < 0 {
			return cols, "", false
		}
		cols[i] = rest[:j]
		rest = strings.TrimLeft(rest[j:], " \t")
	}
	if rest == "" {
		return cols, "", false
	}
	return cols, rest, true
}
