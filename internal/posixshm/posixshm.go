// Package posixshm assembles the POSIX (/dev/shm) half of the report: the
// capacity statfs reports, the size= option the mount declares, and the
// directory listing. It is a ledger separate from System V shared memory:
// SysV segment bytes are never part of these numbers and these bytes are
// never part of the SysV totals.
//
// The package is pure — raw measurements, mountinfo bytes and a directory
// listing in, a structured report out — so every rule can be tested without
// a kernel.
package posixshm

import (
	"fmt"
	"math"

	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/tmpfs"
)

// EntriesDisclosure must be printed with every directory listing: a plain
// directory listing cannot see open files that were unlinked, so it must
// never be read as "everything /dev/shm holds".
const EntriesDisclosure = "unlinked-but-open files are not in this directory listing and are not counted here"

// States of the comparison between the declared size= option and the statfs
// total. Only SizeEqual may be printed as "matches".
const (
	SizeMountUnknown  = "mount-unknown"
	SizeNotTmpfs      = "not-tmpfs"
	SizeNotDeclared   = "not-declared"
	SizeUnconvertible = "unconvertible"
	SizeStatUnknown   = "stat-unknown"
	SizeEqual         = "equal"
	SizeDiffers       = "differs"
)

// FSStat is the capacity derived from statfs. Every multiplication saturates
// at 2^64-1 and says so instead of wrapping.
type FSStat struct {
	Known       bool
	Reason      string
	Bsize       uint64
	Total       uint64
	TotalSat    bool
	Used        uint64
	UsedSat     bool
	Avail       uint64
	AvailSat    bool
	InodesTotal uint64
	InodesFree  uint64
	InodesUsed  uint64
}

// Entries summarises a directory listing. Symlinks are counted at their
// lstat size (the length of the link text) and never followed. Directories
// and other entry kinds are not counted as files or bytes.
type Entries struct {
	Known    bool
	Reason   string
	Files    int
	Symlinks int
	Dirs     int
	Other    int
	Bytes    uint64
	BytesSat bool
}

// SizeCompare holds the verdict on the mount's declared size= option.
type SizeCompare struct {
	State         string
	DeclaredText  string
	DeclaredBytes uint64
	MeasuredTotal uint64
	MeasuredSat   bool
	Fstype        string
}

// Report is the POSIX ledger section.
type Report struct {
	DevShm   string
	Stat     FSStat
	Mount    tmpfs.Mount
	MountErr string // mountinfo read error text; empty when the read succeeded
	Compare  SizeCompare
	Entries  Entries
	Problems []string
}

// Complete reports whether every input the report relies on was read.
func (r Report) Complete() bool { return len(r.Problems) == 0 }

// Input is everything the report is built from. Each read has its own error
// so a failure in one piece never turns another into a zero claim.
type Input struct {
	DevShm       string
	FS           procfs.FSStat
	StatErr      error
	MountInfo    []byte
	MountInfoErr error
	Entries      []procfs.DirEntry
	EntriesErr   error
}

// Build assembles the report. Any piece that could not be read becomes its
// own problem entry; an unreadable capacity or listing is never printed as
// zero.
func Build(in Input) Report {
	rep := Report{DevShm: in.DevShm}
	rep.Stat = capacity(in.FS, in.StatErr)
	if !rep.Stat.Known {
		rep.Problems = append(rep.Problems, "statfs "+in.DevShm+": "+rep.Stat.Reason)
	}
	if in.MountInfoErr != nil {
		rep.MountErr = in.MountInfoErr.Error()
		rep.Problems = append(rep.Problems, "mountinfo: "+rep.MountErr)
	} else {
		rep.Mount = tmpfs.ParseMountInfo(in.MountInfo, in.DevShm)
		if rep.Mount.Found && rep.Mount.Reason != "" {
			rep.Problems = append(rep.Problems, "mountinfo "+in.DevShm+": "+rep.Mount.Reason)
		}
	}
	rep.Compare = compareSize(rep.Mount, rep.MountErr, rep.Stat)
	rep.Entries = entries(in.Entries, in.EntriesErr)
	if !rep.Entries.Known {
		rep.Problems = append(rep.Problems, "entries "+in.DevShm+": "+rep.Entries.Reason)
	}
	return rep
}

func capacity(raw procfs.FSStat, err error) FSStat {
	if err != nil {
		return FSStat{Reason: err.Error()}
	}
	if raw.Bsize == 0 {
		return FSStat{Reason: "statfs reported a block size of 0"}
	}
	if raw.Bfree > raw.Blocks {
		return FSStat{Reason: fmt.Sprintf("statfs reports bfree %d > blocks %d", raw.Bfree, raw.Blocks)}
	}
	if raw.Ffree > raw.Files {
		return FSStat{Reason: fmt.Sprintf("statfs reports ffree %d > files %d", raw.Ffree, raw.Files)}
	}
	st := FSStat{Known: true, Bsize: raw.Bsize}
	st.Total, st.TotalSat = mulSat(raw.Blocks, raw.Bsize)
	st.Used, st.UsedSat = mulSat(raw.Blocks-raw.Bfree, raw.Bsize)
	st.Avail, st.AvailSat = mulSat(raw.Bavail, raw.Bsize)
	st.InodesTotal = raw.Files
	st.InodesFree = raw.Ffree
	st.InodesUsed = raw.Files - raw.Ffree
	return st
}

func mulSat(a, b uint64) (uint64, bool) {
	if a != 0 && b > math.MaxUint64/a {
		return math.MaxUint64, true
	}
	return a * b, false
}

func addSat(a, b uint64) (uint64, bool) {
	if a > math.MaxUint64-b {
		return math.MaxUint64, true
	}
	return a + b, false
}

func compareSize(m tmpfs.Mount, mountErr string, st FSStat) SizeCompare {
	if mountErr != "" || !m.Found || m.Reason != "" {
		return SizeCompare{State: SizeMountUnknown}
	}
	if m.Fstype != "tmpfs" {
		return SizeCompare{State: SizeNotTmpfs, Fstype: m.Fstype}
	}
	if !m.SizeDeclared {
		return SizeCompare{State: SizeNotDeclared}
	}
	c := SizeCompare{DeclaredText: m.DeclaredSize, Fstype: m.Fstype}
	n, ok := tmpfs.DeclaredSizeBytes(m.DeclaredSize)
	if !ok {
		c.State = SizeUnconvertible
		return c
	}
	c.DeclaredBytes = n
	if !st.Known {
		c.State = SizeStatUnknown
		return c
	}
	c.MeasuredTotal = st.Total
	c.MeasuredSat = st.TotalSat
	// A saturated total means the real byte count is above 2^64-1, so no
	// declared value (which fits in uint64) can equal it.
	if st.TotalSat || n != st.Total {
		c.State = SizeDiffers
	} else {
		c.State = SizeEqual
	}
	return c
}

func entries(list []procfs.DirEntry, err error) Entries {
	if err != nil {
		return Entries{Reason: err.Error()}
	}
	e := Entries{Known: true}
	var total uint64
	var sat bool
	for _, d := range list {
		switch d.Kind {
		case procfs.KindRegular:
			e.Files++
		case procfs.KindSymlink:
			e.Symlinks++
		case procfs.KindDir:
			e.Dirs++
			continue
		default:
			e.Other++
			continue
		}
		var s bool
		total, s = addSat(total, d.Size)
		sat = sat || s
	}
	e.Bytes, e.BytesSat = total, sat
	return e
}
