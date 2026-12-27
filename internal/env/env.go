// Package env states what this process can honestly say about the
// environment it measured in: whether its IPC namespace is the same as
// pid 1's, what the /dev/shm mount really is, and whether its user
// namespace is trivial.
//
// It is pure: raw readings in, three-valued statements out. Every value has
// three states and the zero value is unknown, so a missing reading can never
// read as a confident answer. The statements describe what this process
// sees; none of them claims to be the machine's initial namespace or the
// host's view. An unknown environment line does not change the exit status.
package env

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/tmpfs"
)

// Unknown is what any state other than a named one means. It is never
// stored as a claim: Status reports it for the zero value and for anything
// it does not recognise.
const Unknown = "unknown"

// IPC namespace identity relative to pid 1 of the same proc tree.
const (
	SameAsPID1 = "same-as-pid-one"
	Different  = "different"
)

// /dev/shm mount presence in mountinfo.
const (
	MountFound    = "found"
	MountNotFound = "not-found"
)

// User namespace shape derived from /proc/self/uid_map.
const (
	Trivial    = "trivial"
	NonTrivial = "non-trivial"
)

// fullUIDRange is the mapping length the kernel prints for a user namespace
// that maps the whole 32-bit uid space.
const fullUIDRange = 4294967295

// IPCNS compares this process's IPC namespace with pid 1's. It can only say
// "same as pid 1", "different from pid 1" or unknown: inside a container
// pid 1 is the container's init, so being equal to it proves nothing about
// any initial namespace of the machine.
type IPCNS struct {
	State  string // SameAsPID1, Different, or anything else = unknown
	Self   string // raw link text of <proc>/self/ns/ipc
	PID1   string // raw link text of <proc>/1/ns/ipc
	Reason string // why unknown; never printed empty
}

// Status normalises the state: only the two named values are answers.
func (i IPCNS) Status() string {
	switch i.State {
	case SameAsPID1, Different:
		return i.State
	}
	return Unknown
}

// Why explains an unknown state and is never empty for one.
func (i IPCNS) Why() string {
	if i.Reason != "" {
		return i.Reason
	}
	return "no IPC namespace link was read"
}

// Line renders this value as the fixed "ipc namespace" line.
func (i IPCNS) Line() string {
	switch i.Status() {
	case SameAsPID1:
		return "  ipc namespace: same as pid 1 (" + i.Self + ")"
	case Different:
		return "  ipc namespace: different from pid 1 (this process " + i.Self + ", pid 1 " + i.PID1 + ")"
	default:
		return "  ipc namespace: unknown: " + i.Why()
	}
}

// DevShm states what mountinfo says about the /dev/shm mount and carries the
// size= comparison the POSIX ledger already made. It reuses the POSIX
// ledger's states so the two sections can never disagree; a declared value
// is never presented as a measured one, and a non-tmpfs mount never gets a
// tmpfs label or a size= default.
type DevShm struct {
	Path    string
	State   string // MountFound, MountNotFound, or anything else = unknown
	Fstype  string // the fstype mountinfo names, never a default
	Compare posixshm.SizeCompare
	Reason  string // why unknown; never printed empty
}

// Status normalises the state: a found mount needs a real fstype and a
// not-found mount needs a mount point that was really looked up.
func (d DevShm) Status() string {
	switch d.State {
	case MountFound:
		if d.Fstype != "" {
			return MountFound
		}
	case MountNotFound:
		if d.Path != "" {
			return MountNotFound
		}
	}
	return Unknown
}

// Why explains an unknown state and is never empty for one.
func (d DevShm) Why() string {
	if d.Reason != "" {
		return d.Reason
	}
	switch d.State {
	case MountFound:
		return "the mount was found but no fstype was recorded"
	case MountNotFound:
		return "no mount point was looked up"
	}
	return "no /dev/shm mount reading was taken"
}

func (d DevShm) path() string {
	if d.Path == "" {
		return "/dev/shm"
	}
	return d.Path
}

// Line renders this value as the fixed "devshm" line.
func (d DevShm) Line() string {
	switch d.Status() {
	case MountFound:
		return "  devshm (" + d.path() + "): fstype " + d.Fstype + "; " + sizeStatement(d.Compare)
	case MountNotFound:
		return "  devshm (" + d.path() + "): not listed in mountinfo (no fstype or size= claim is made)"
	default:
		return "  devshm (" + d.path() + "): unknown: " + d.Why()
	}
}

// sizeStatement turns the POSIX ledger's size= comparison into the
// environment line's clause. The states are the POSIX ledger's own, so both
// sections say the same thing; a declared value is always named as declared.
func sizeStatement(c posixshm.SizeCompare) string {
	switch c.State {
	case posixshm.SizeEqual:
		return fmt.Sprintf("size=%s = %d bytes is declared in the mount options and matches the statfs total %d (a declared value, not a measured capacity)",
			c.DeclaredText, c.DeclaredBytes, c.MeasuredTotal)
	case posixshm.SizeDiffers:
		return fmt.Sprintf("size=%s = %d bytes is declared in the mount options and differs from the statfs total %d%s (a declared value, not a measured capacity)",
			c.DeclaredText, c.DeclaredBytes, c.MeasuredTotal, satNote(c.MeasuredSat))
	case posixshm.SizeNotDeclared:
		return "no size= is declared in the mount options (no size= default is assumed)"
	case posixshm.SizeUnconvertible:
		return fmt.Sprintf("size=%s is declared but is not a byte count (cannot compare with the statfs total)", c.DeclaredText)
	case posixshm.SizeStatUnknown:
		return fmt.Sprintf("size=%s is declared but the statfs total is unknown (cannot compare)", c.DeclaredText)
	case posixshm.SizeNotTmpfs:
		return "not tmpfs: no size= default is assumed and no tmpfs capacity is claimed"
	default:
		return "size= comparison unknown"
	}
}

func satNote(saturated bool) string {
	if saturated {
		return " (saturated at 2^64-1)"
	}
	return ""
}

// UserNS states whether this process's user namespace is trivial, judged
// only from the text of <proc>/self/uid_map: trivial means exactly one
// mapping covering the whole uid space (0 0 4294967295). An empty or
// unparseable uid_map is unknown, never trivial.
type UserNS struct {
	State  string // Trivial, NonTrivial, or anything else = unknown
	Detail string // why non-trivial, or why unknown
}

// Status normalises the state: only the two named values are answers.
func (u UserNS) Status() string {
	switch u.State {
	case Trivial, NonTrivial:
		return u.State
	}
	return Unknown
}

func (u UserNS) detail(fallback string) string {
	if u.Detail != "" {
		return u.Detail
	}
	return fallback
}

// Line renders this value as the fixed "user namespace" line.
func (u UserNS) Line() string {
	switch u.Status() {
	case Trivial:
		return "  user namespace: trivial (uid_map is the single full-range mapping 0 0 4294967295)"
	case NonTrivial:
		return "  user namespace: non-trivial (" + u.detail("uid_map is not the single full-range mapping") + ")"
	default:
		return "  user namespace: unknown: " + u.detail("no uid_map reading was taken")
	}
}

// Report is the environment section: three statements in a fixed order.
type Report struct {
	IPCNS  IPCNS
	DevShm DevShm
	UserNS UserNS
}

// Lines returns the three fixed lines in the fixed order ipc namespace,
// /dev/shm mount, user namespace. An unknown value keeps its line.
func (r Report) Lines() []string {
	return []string{r.IPCNS.Line(), r.DevShm.Line(), r.UserNS.Line()}
}

// Input is everything the environment statements are built from: the two
// namespace links, the uid_map text, and the /dev/shm mount facts the POSIX
// ledger already read. Each read keeps its own error so one unreadable
// piece never turns another into a confident claim.
type Input struct {
	DevShm   string
	Mount    tmpfs.Mount
	MountErr string
	Compare  posixshm.SizeCompare

	SelfLink procfs.NSLink
	SelfErr  error
	PID1Link procfs.NSLink
	PID1Err  error

	UIDMap    []byte
	UIDMapErr error
}

// Build assembles the environment report. Anything that could not be read
// or parsed becomes an unknown value with a reason, never a confident word.
func Build(in Input) Report {
	return Report{
		IPCNS:  ipcns(in.SelfLink, in.SelfErr, in.PID1Link, in.PID1Err),
		DevShm: devshm(in),
		UserNS: userns(in.UIDMap, in.UIDMapErr),
	}
}

func ipcns(self procfs.NSLink, selfErr error, pid1 procfs.NSLink, pid1Err error) IPCNS {
	var reasons []string
	if selfErr != nil {
		reasons = append(reasons, "this process: "+selfErr.Error())
	} else if self.Inode == 0 {
		reasons = append(reasons, "this process: link reports inode 0")
	} else if self.Kind != "ipc" {
		reasons = append(reasons, fmt.Sprintf("this process: link names %q, not an ipc namespace", self.Kind))
	}
	if pid1Err != nil {
		reasons = append(reasons, "pid 1: "+pid1Err.Error())
	} else if pid1.Inode == 0 {
		reasons = append(reasons, "pid 1: link reports inode 0")
	} else if pid1.Kind != "ipc" {
		reasons = append(reasons, fmt.Sprintf("pid 1: link names %q, not an ipc namespace", pid1.Kind))
	}
	if len(reasons) > 0 {
		return IPCNS{Reason: strings.Join(reasons, "; ")}
	}
	if self.Inode == pid1.Inode {
		return IPCNS{State: SameAsPID1, Self: self.Text, PID1: pid1.Text}
	}
	return IPCNS{State: Different, Self: self.Text, PID1: pid1.Text}
}

func devshm(in Input) DevShm {
	d := DevShm{Path: in.DevShm, Compare: in.Compare}
	switch {
	case in.MountErr != "":
		d.Reason = "mountinfo could not be read: " + in.MountErr
	case !in.Mount.Found:
		if in.DevShm == "" {
			d.Reason = "no /dev/shm mount reading was taken"
		} else {
			d.State = MountNotFound
		}
	case in.Mount.Reason != "":
		d.Reason = "the mountinfo line for " + in.DevShm + " could not be parsed: " + in.Mount.Reason
	case in.Mount.Fstype == "":
		d.Reason = "the mountinfo line for " + in.DevShm + " names no fstype"
	default:
		d.State = MountFound
		d.Fstype = in.Mount.Fstype
	}
	return d
}

type uidMapLine struct {
	inside  uint64
	outside uint64
	length  uint64
}

func userns(data []byte, err error) UserNS {
	if err != nil {
		return UserNS{Detail: "uid_map: " + err.Error()}
	}
	lines, perr := parseUIDMap(data)
	if perr != nil {
		return UserNS{Detail: perr.Error()}
	}
	if len(lines) == 0 {
		return UserNS{Detail: "uid_map is empty"}
	}
	if len(lines) == 1 && lines[0] == (uidMapLine{inside: 0, outside: 0, length: fullUIDRange}) {
		return UserNS{State: Trivial}
	}
	if len(lines) == 1 {
		l := lines[0]
		return UserNS{
			State:  NonTrivial,
			Detail: fmt.Sprintf("uid_map has one mapping %d %d %d, not the single full-range mapping 0 0 %d", l.inside, l.outside, l.length, fullUIDRange),
		}
	}
	return UserNS{State: NonTrivial, Detail: fmt.Sprintf("uid_map has %d mapping lines", len(lines))}
}

// parseUIDMap parses the kernel's uid_map text: one "<inside> <outside>
// <length>" mapping per line. A ragged, non-numeric or zero-length line is
// an error: a partially understood map must not be judged at all.
func parseUIDMap(data []byte) ([]uidMapLine, error) {
	var out []uidMapLine
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, fmt.Errorf("uid_map line %d has %d fields, want 3 (inside outside length)", i+1, len(fields))
		}
		var v [3]uint64
		for j, f := range fields {
			n, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("uid_map line %d field %d %q is not a decimal number", i+1, j+1, f)
			}
			v[j] = n
		}
		if v[2] == 0 {
			return nil, fmt.Errorf("uid_map line %d maps a zero-length range", i+1)
		}
		out = append(out, uidMapLine{inside: v[0], outside: v[1], length: v[2]})
	}
	return out, nil
}
