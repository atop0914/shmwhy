// Package shmfiles builds the file-level ledger of a POSIX shared-memory
// directory (normally /dev/shm): which regular files hold pages, by UID and
// by size, deduplicated by inode, including files that were unlinked while
// still open or mapped.
//
// The package is pure: it takes directory entries, a raw process scan and
// statfs numbers, and never touches the operating system. It is a separate
// ledger from System V shared memory — SysV bytes are never part of these
// numbers and these bytes are never part of the SysV totals.
package shmfiles

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/atop0914/shmwhy/internal/procfs"
)

// Instance sources.
const (
	SourceFD  = "fd"
	SourceMap = "map"
)

// Instance is one observed reference to a file: an open descriptor of a
// process, or a mapping line in its maps file. Two fds of the same process
// are two instances; many mapping lines of one process are one map instance.
type Instance struct {
	PID  int
	Kind string // SourceFD or SourceMap
	FD   int    // descriptor number when Kind is SourceFD
}

// Source renders the instance origin, e.g. "fd 4" or "map".
func (i Instance) Source() string {
	if i.Kind == SourceFD {
		return "fd " + strconv.Itoa(i.FD)
	}
	return i.Kind
}

// File is one inode in the ledger. Identity is (Dev, Ino); a file opened or
// mapped by several processes appears once with several instances/holders.
type File struct {
	Dev uint64
	Ino uint64

	// Named is true when the inode appears in the directory listing.
	// Otherwise it is unlinked-but-open: absent from the listing and only
	// visible through an open fd or a mapping.
	Named bool
	Path  string

	UID      uint32
	UIDKnown bool

	Size      uint64
	SizeKnown bool

	Nlink      uint64
	NlinkKnown bool
	// Hardlink is true when Nlink > 1 or two listed names share the inode.
	Hardlink bool

	// PageUpper is ceil(size/pageSize)*pageSize: tmpfs allocates whole
	// pages, so this is the page-granular footprint implied by st_size (a
	// lower bound on tmpfs pages for a non-sparse file; sparse files can
	// allocate less). Zero-sized files count as 0 pages.
	PageUpper uint64
	PageSat   bool
	PageKnown bool

	Instances []Instance
	Holders   []int // distinct pids, ascending
}

// Tally aggregates count, apparent file bytes and page upper bound.
type Tally struct {
	Count    int
	Bytes    uint64
	BytesSat bool
	Pages    uint64
	PagesSat bool
}

// UIDRow is one UID's aggregate. Bytes and Pages include only files with a
// known size (unknown-size unlinked files are reported separately).
type UIDRow struct {
	UID      uint32
	Files    int
	Named    int
	Unlinked int
	Bytes    uint64
	BytesSat bool
	Pages    uint64
	PagesSat bool
}

// Input is everything the ledger is built from. EntriesErr and the scan gaps
// are kept as failures, never collapsed into zero-sized empty results.
type Input struct {
	DevShm        string
	Entries       []procfs.DirEntry
	EntriesErr    error
	Scan          procfs.FileScan
	StatUsed      uint64
	StatUsedSat   bool
	StatUsedKnown bool
	PageSize      uint64
}

// Report is the file-level ledger.
type Report struct {
	DevShm        string
	PageSize      uint64
	PagesKnown    bool
	EntriesKnown  bool
	EntriesReason string

	Files []File // sorted: size descending (unknown last), then inode, dev, path

	Named    Tally
	Unlinked Tally
	Total    Tally

	UIDRows          []UIDRow
	UnknownUIDCount  int // files whose owner is unknown (no stat-backed fd)
	UnknownSizeCount int // unlinked files seen only in maps

	Scan           procfs.FileScan
	ScanIncomplete bool

	StatUsed      uint64
	StatUsedSat   bool
	StatUsedKnown bool

	// Accounted is the total page upper bound of all known-size files.
	Accounted    uint64
	AccountedSat bool

	// Unaccounted is statfs used minus Accounted when both are known and
	// neither saturates. Exceeds is the contradiction branch: Accounted is
	// larger than statfs used.
	UnaccountedKnown bool
	Unaccounted      uint64
	Exceeds          bool
	ExceedsBy        uint64
	UnaccountedNote  string

	Problems []string
}

// Complete reports whether every input was readable and consistent enough
// to make the printed ledger non-partial.
func (r Report) Complete() bool { return r.EntriesKnown && len(r.Problems) == 0 }

// PageUpperBound returns ceil(size/pageSize)*pageSize with saturation. A
// zero size yields zero. A zero page size is unknown, not zero.
func PageUpperBound(size, pageSize uint64) (uint64, bool) {
	if pageSize == 0 {
		return 0, false
	}
	if size == 0 {
		return 0, false
	}
	q := size / pageSize
	if size%pageSize != 0 {
		if q == math.MaxUint64 {
			return math.MaxUint64, true
		}
		q++
	}
	if q > math.MaxUint64/pageSize {
		return math.MaxUint64, true
	}
	return q * pageSize, false
}

func addSat(a, b uint64) (uint64, bool) {
	if a > math.MaxUint64-b {
		return math.MaxUint64, true
	}
	return a + b, false
}

func joinPath(dir, name string) string {
	dir = strings.TrimRight(dir, "/")
	if dir == "" {
		return "/" + name
	}
	return dir + "/" + name
}

func deletedPath(raw string) string {
	return strings.TrimSuffix(raw, " (deleted)") + " (deleted)"
}

func pidsText(pids []int) string {
	if len(pids) == 0 {
		return "none"
	}
	parts := make([]string, len(pids))
	for i, pid := range pids {
		parts[i] = "pid " + strconv.Itoa(pid)
	}
	return strings.Join(parts, ", ")
}

type fileKey struct {
	dev uint64
	ino uint64
}

// Build assembles the file ledger. Named files come from the directory
// listing; fd links and maps supply holders and unlinked-but-open files.
func Build(in Input) Report {
	rep := Report{
		DevShm:        in.DevShm,
		PageSize:      in.PageSize,
		PagesKnown:    in.PageSize > 0,
		EntriesKnown:  in.EntriesErr == nil,
		StatUsed:      in.StatUsed,
		StatUsedSat:   in.StatUsedSat,
		StatUsedKnown: in.StatUsedKnown,
	}
	if in.EntriesErr != nil {
		rep.EntriesReason = in.EntriesErr.Error()
	}
	if !rep.PagesKnown {
		rep.Problems = append(rep.Problems, "page size is unknown (0 bytes): page upper bounds cannot be computed")
	}

	for _, g := range in.Scan.Gaps {
		if g.PID == 0 {
			rep.Problems = append(rep.Problems, fmt.Sprintf("file scan %s: %s", g.Stage, g.Reason))
		} else {
			rep.Problems = append(rep.Problems, fmt.Sprintf("file scan %s pid %d: %s", g.Stage, g.PID, g.Reason))
		}
	}
	if in.Scan.BudgetHit != "" {
		rep.Problems = append(rep.Problems, "file scan: "+in.Scan.BudgetHit)
	}
	if in.Scan.MapsMalformed > 0 {
		rep.Problems = append(rep.Problems, fmt.Sprintf("file scan maps: %d /dev/shm mapping line(s) could not be parsed (device or inode column)", in.Scan.MapsMalformed))
	}
	rep.ScanIncomplete = len(in.Scan.Gaps) > 0 || in.Scan.BudgetHit != "" || in.Scan.MapsMalformed > 0
	rep.Scan = in.Scan

	files := make([]File, 0, len(in.Entries)+len(in.Scan.FDs)+len(in.Scan.Maps))
	byKey := make(map[fileKey]int, len(in.Entries))

	// 1. Named files from the directory listing. Regular files only:
	// symlinks stay in the directory section and are not counted here.
	if in.EntriesErr == nil {
		entries := append([]procfs.DirEntry(nil), in.Entries...)
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
		for _, d := range entries {
			if d.Kind != procfs.KindRegular {
				continue
			}
			p := joinPath(in.DevShm, d.Name)
			if d.Ino == 0 {
				rep.Problems = append(rep.Problems, fmt.Sprintf("named file %s: inode 0 is not a file identity", p))
				continue
			}
			k := fileKey{d.Dev, d.Ino}
			if idx, ok := byKey[k]; ok {
				// Two names for one inode: a hard link inside the directory.
				files[idx].Hardlink = true
				if d.Nlink > files[idx].Nlink {
					files[idx].Nlink = d.Nlink
				}
				continue
			}
			byKey[k] = len(files)
			files = append(files, File{
				Dev: d.Dev, Ino: d.Ino, Named: true, Path: p,
				UID: d.UID, UIDKnown: true,
				Size: d.Size, SizeKnown: true,
				Nlink: d.Nlink, NlinkKnown: true, Hardlink: d.Nlink > 1,
			})
		}
	}

	// 2. Open descriptors. stat(2) through the magic link supplies metadata
	// even after unlink; the fd also proves a holder for a named file.
	fds := append([]procfs.FDLink(nil), in.Scan.FDs...)
	sort.Slice(fds, func(i, j int) bool {
		if fds[i].PID != fds[j].PID {
			return fds[i].PID < fds[j].PID
		}
		if fds[i].FD != fds[j].FD {
			return fds[i].FD < fds[j].FD
		}
		return fds[i].Target < fds[j].Target
	})
	for _, fd := range fds {
		if fd.Kind != procfs.KindRegular {
			continue
		}
		if fd.Ino == 0 {
			rep.Problems = append(rep.Problems, fmt.Sprintf("fd link pid %d fd %d (%s): inode 0 is not a file identity", fd.PID, fd.FD, fd.Target))
			continue
		}
		k := fileKey{fd.Dev, fd.Ino}
		idx, ok := byKey[k]
		if !ok {
			idx = len(files)
			byKey[k] = idx
			files = append(files, File{
				Dev: fd.Dev, Ino: fd.Ino, Named: false, Path: deletedPath(fd.Target),
				UID: fd.UID, UIDKnown: true,
				Size: fd.Size, SizeKnown: true,
				Nlink: fd.Nlink, NlinkKnown: true, Hardlink: fd.Nlink > 1,
			})
		} else if !files[idx].Named && !files[idx].SizeKnown {
			f := &files[idx]
			f.UID, f.UIDKnown = fd.UID, true
			f.Size, f.SizeKnown = fd.Size, true
			f.Nlink, f.NlinkKnown = fd.Nlink, true
			f.Hardlink = fd.Nlink > 1
		}
		addInstance(&files[idx], Instance{PID: fd.PID, Kind: SourceFD, FD: fd.FD})
	}

	// 3. Mapping lines. A mapping ties a pid to an inode, but maps records
	// neither size nor owner; without an fd those stay unknown.
	maps := append([]procfs.MapRef(nil), in.Scan.Maps...)
	sort.Slice(maps, func(i, j int) bool {
		if maps[i].PID != maps[j].PID {
			return maps[i].PID < maps[j].PID
		}
		if maps[i].Path != maps[j].Path {
			return maps[i].Path < maps[j].Path
		}
		if maps[i].Dev != maps[j].Dev {
			return maps[i].Dev < maps[j].Dev
		}
		return maps[i].Ino < maps[j].Ino
	})
	for _, mr := range maps {
		if mr.Ino == 0 {
			rep.Problems = append(rep.Problems, fmt.Sprintf("maps pid %d (%s): inode 0 is not a file identity", mr.PID, mr.Path))
			continue
		}
		k := fileKey{mr.Dev, mr.Ino}
		idx, ok := byKey[k]
		if !ok {
			idx = len(files)
			byKey[k] = idx
			files = append(files, File{
				Dev: mr.Dev, Ino: mr.Ino, Named: false, Path: deletedPath(mr.Path),
			})
		}
		addInstance(&files[idx], Instance{PID: mr.PID, Kind: SourceMap})
	}

	// 4. Per-file completion: page bound, instances/holders, unknown size.
	for i := range files {
		f := &files[i]
		if f.SizeKnown && rep.PagesKnown {
			f.PageUpper, f.PageSat = PageUpperBound(f.Size, in.PageSize)
			f.PageKnown = true
		}
		sortInstances(f.Instances)
		f.Holders = holdersOf(f.Instances)
		if !f.Named && !f.SizeKnown {
			rep.UnknownSizeCount++
			rep.Problems = append(rep.Problems, fmt.Sprintf(
				"unlinked file ino %d dev %d (mapped by %s): size and owner unknown: no open fd refers to it and /proc/<pid>/maps records neither",
				f.Ino, f.Dev, pidsText(f.Holders)))
		}
	}

	// 5. Deterministic order: size descending (unknown size last), inode
	// ascending for ties, then dev and path.
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if a.SizeKnown != b.SizeKnown {
			return a.SizeKnown
		}
		if a.SizeKnown && a.Size != b.Size {
			return a.Size > b.Size
		}
		if a.Ino != b.Ino {
			return a.Ino < b.Ino
		}
		if a.Dev != b.Dev {
			return a.Dev < b.Dev
		}
		return a.Path < b.Path
	})
	rep.Files = files

	// 6. Tallies and UID rows.
	byUID := map[uint32]*UIDRow{}
	for i := range files {
		f := files[i]
		if f.Named {
			addTally(&rep.Named, f)
		} else {
			addTally(&rep.Unlinked, f)
		}
		if !f.UIDKnown {
			rep.UnknownUIDCount++
			continue
		}
		row := byUID[f.UID]
		if row == nil {
			row = &UIDRow{UID: f.UID}
			byUID[f.UID] = row
		}
		row.Files++
		if f.Named {
			row.Named++
		} else {
			row.Unlinked++
		}
		if f.SizeKnown {
			var s bool
			row.Bytes, s = addSat(row.Bytes, f.Size)
			row.BytesSat = row.BytesSat || s
		}
		if f.PageKnown {
			var s bool
			row.Pages, s = addSat(row.Pages, f.PageUpper)
			row.PagesSat = row.PagesSat || s
		}
	}
	rep.Total = combineTally(rep.Named, rep.Unlinked)
	rows := make([]UIDRow, 0, len(byUID))
	for _, r := range byUID {
		rows = append(rows, *r)
	}
	// Bytes descending, then file count descending, then uid ascending.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Bytes != rows[j].Bytes {
			return rows[i].Bytes > rows[j].Bytes
		}
		if rows[i].Files != rows[j].Files {
			return rows[i].Files > rows[j].Files
		}
		return rows[i].UID < rows[j].UID
	})
	rep.UIDRows = rows

	// 7. The difference against statfs used. The file ledger never claims
	// its bytes equal used: directories, metadata and kernel overhead are
	// not files, and an incomplete scan leaves files out.
	rep.Accounted, rep.AccountedSat = rep.Total.Pages, rep.Total.PagesSat
	switch {
	case !rep.EntriesKnown:
		rep.UnaccountedNote = "the directory listing is unknown, so the file ledger is incomplete"
	case !rep.PagesKnown:
		rep.UnaccountedNote = "page size is unknown, so page upper bounds cannot be computed"
	case !in.StatUsedKnown:
		rep.UnaccountedNote = "statfs used is unknown"
	case in.StatUsedSat || rep.AccountedSat:
		rep.UnaccountedNote = "statfs used or the page upper bound is saturated at 2^64-1, so the difference cannot be computed"
	default:
		rep.UnaccountedKnown = true
		if in.StatUsed >= rep.Accounted {
			rep.Unaccounted = in.StatUsed - rep.Accounted
		} else {
			rep.Exceeds = true
			rep.ExceedsBy = rep.Accounted - in.StatUsed
		}
	}
	return rep
}

func addInstance(f *File, inst Instance) {
	for _, x := range f.Instances {
		if x == inst {
			return
		}
	}
	f.Instances = append(f.Instances, inst)
}

func sortInstances(s []Instance) {
	sort.Slice(s, func(i, j int) bool {
		if s[i].PID != s[j].PID {
			return s[i].PID < s[j].PID
		}
		if s[i].Kind != s[j].Kind {
			return s[i].Kind < s[j].Kind
		}
		return s[i].FD < s[j].FD
	})
}

func holdersOf(insts []Instance) []int {
	if len(insts) == 0 {
		return nil
	}
	pids := make([]int, 0, len(insts))
	for _, in := range insts {
		if len(pids) == 0 || pids[len(pids)-1] != in.PID {
			pids = append(pids, in.PID)
		}
	}
	return pids
}

func addTally(t *Tally, f File) {
	t.Count++
	if f.SizeKnown {
		var s bool
		t.Bytes, s = addSat(t.Bytes, f.Size)
		t.BytesSat = t.BytesSat || s
	}
	if f.PageKnown {
		var s bool
		t.Pages, s = addSat(t.Pages, f.PageUpper)
		t.PagesSat = t.PagesSat || s
	}
}

func combineTally(a, b Tally) Tally {
	out := Tally{Count: a.Count + b.Count}
	var s bool
	out.Bytes, s = addSat(a.Bytes, b.Bytes)
	out.BytesSat = a.BytesSat || b.BytesSat || s
	out.Pages, s = addSat(a.Pages, b.Pages)
	out.PagesSat = a.PagesSat || b.PagesSat || s
	return out
}
