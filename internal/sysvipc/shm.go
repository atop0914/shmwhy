// Package sysvipc parses the kernel's System V IPC tables as the kernel
// prints them under /proc/sysvipc.
//
// Parsing is strict on purpose: a row that is skipped would be bytes missing
// from the ledger, and a ledger that under-counts says "there is room"
// exactly when there may not be.
package sysvipc

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// shmHeader is the exact column sequence /proc/sysvipc/shm prints before its
// rows (ipc/shm.c, shm_show). The order is part of what this parser checks:
// a header that has drifted would mis-assign columns silently, so it is an
// error rather than something to guess around.
var shmHeader = []string{
	"key", "shmid", "perms", "size", "cpid", "lpid", "nattch",
	"uid", "gid", "cuid", "cgid", "atime", "dtime", "ctime", "rss", "swap",
}

const (
	// DestFlag is SHM_DEST as the kernel folds it into the perms column: a
	// 0600 segment marked with shmctl(IPC_RMID) is printed as "1600".
	DestFlag = 0o1000
	// LockedFlag is SHM_LOCKED (an mlock'ed segment), printed as 02000.
	LockedFlag = 0o2000
	// maxMode keeps the perms field to the permission bits plus those flags.
	maxMode = 0o7777
)

// Segment is one row of /proc/sysvipc/shm.
type Segment struct {
	Key    uint32 // IPC key; 0 means IPC_PRIVATE — and also what a removed segment is rewritten to
	ShmID  int
	Mode   uint32 // perms column parsed as octal, flag bits included
	Size   uint64 // bytes
	CPID   int    // creator pid
	LPID   int    // last pid to attach, detach or change the segment
	NAttch int    // current number of attachments
	UID    uint32
	GID    uint32
	CUID   uint32
	CGID   uint32
	ATime  uint64
	DTime  uint64
	CTime  uint64
	RSS    uint64
	Swap   uint64
}

// Dest reports whether the segment was marked for deletion with
// shmctl(IPC_RMID). Such a segment exists only while processes still have it
// attached; at the same moment the kernel rewrites its key to 0.
func (s Segment) Dest() bool { return s.Mode&DestFlag != 0 }

// Locked reports SHM_LOCKED.
func (s Segment) Locked() bool { return s.Mode&LockedFlag != 0 }

// Perms is the traditional permission part without the flag bits.
func (s Segment) Perms() uint32 { return s.Mode & 0o777 }

// HexKey is the eight-digit lowercase hex form the kernel uses in
// /proc/<pid>/maps.
func (s Segment) HexKey() string { return fmt.Sprintf("%08x", s.Key) }

// MapsName is the path /proc/<pid>/maps prints for an attachment to this key.
func (s Segment) MapsName() string { return "/SYSV" + s.HexKey() }

// Identifiable reports whether /proc/<pid>/maps can name this segment by key.
// Key 0 is both the IPC_PRIVATE key and what the kernel rewrites a removed
// segment's key to, so every such segment maps as /SYSV00000000 and cannot be
// tied to a single shmid.
func (s Segment) Identifiable() bool { return s.Key != 0 }

// ParseShmTable parses a complete /proc/sysvipc/shm body: the header line and
// every row. Any ragged row, unknown column name or unparseable number is an
// error that names the line — callers treat the whole table as unknown rather
// than keep a partial ledger.
func ParseShmTable(data []byte) ([]Segment, error) {
	lines := strings.Split(string(data), "\n")
	idx := 0
	for idx < len(lines) && strings.TrimSpace(lines[idx]) == "" {
		idx++
	}
	if idx == len(lines) {
		return nil, fmt.Errorf("empty table: no header line")
	}
	hdr := strings.Fields(lines[idx])
	if len(hdr) != len(shmHeader) {
		return nil, fmt.Errorf("line %d: header has %d columns, want %d (%s)",
			idx+1, len(hdr), len(shmHeader), strings.Join(shmHeader, " "))
	}
	for i, want := range shmHeader {
		if hdr[i] != want {
			return nil, fmt.Errorf("line %d: header column %d is %q, want %q", idx+1, i+1, hdr[i], want)
		}
	}
	var out []Segment
	for j := idx + 1; j < len(lines); j++ {
		line := strings.TrimSpace(lines[j])
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != len(shmHeader) {
			return nil, fmt.Errorf("line %d: %d fields, want %d", j+1, len(fields), len(shmHeader))
		}
		seg, err := parseShmRow(fields)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", j+1, err)
		}
		out = append(out, seg)
	}
	return out, nil
}

// parseShmRow reads one row by the column positions ParseShmTable has already
// checked against shmHeader. The indices below are that header's order.
func parseShmRow(f []string) (Segment, error) {
	var s Segment
	var err error
	if s.Key, err = parseKeyField(f[0]); err != nil {
		return s, err
	}
	if s.ShmID, err = parseNonNegInt(f[1], "shmid"); err != nil {
		return s, err
	}
	if s.Mode, err = parsePermsField(f[2]); err != nil {
		return s, err
	}
	if s.Size, err = parseUintField(f[3], "size"); err != nil {
		return s, err
	}
	if s.CPID, err = parseNonNegInt(f[4], "cpid"); err != nil {
		return s, err
	}
	if s.LPID, err = parseNonNegInt(f[5], "lpid"); err != nil {
		return s, err
	}
	if s.NAttch, err = parseNonNegInt(f[6], "nattch"); err != nil {
		return s, err
	}
	if s.UID, err = parseUint32Field(f[7], "uid"); err != nil {
		return s, err
	}
	if s.GID, err = parseUint32Field(f[8], "gid"); err != nil {
		return s, err
	}
	if s.CUID, err = parseUint32Field(f[9], "cuid"); err != nil {
		return s, err
	}
	if s.CGID, err = parseUint32Field(f[10], "cgid"); err != nil {
		return s, err
	}
	if s.ATime, err = parseUintField(f[11], "atime"); err != nil {
		return s, err
	}
	if s.DTime, err = parseUintField(f[12], "dtime"); err != nil {
		return s, err
	}
	if s.CTime, err = parseUintField(f[13], "ctime"); err != nil {
		return s, err
	}
	if s.RSS, err = parseUintField(f[14], "rss"); err != nil {
		return s, err
	}
	if s.Swap, err = parseUintField(f[15], "swap"); err != nil {
		return s, err
	}
	return s, nil
}

func parseUint32Field(s, name string) (uint32, error) {
	v, err := parseUintField(s, name)
	if err != nil {
		return 0, err
	}
	if v > math.MaxUint32 {
		return 0, fmt.Errorf("%s: %d does not fit in 32 bits", name, v)
	}
	return uint32(v), nil
}

func parseUintField(s, name string) (uint64, error) {
	if s == "" {
		return 0, fmt.Errorf("%s: empty", name)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%s: %q is not a decimal number", name, s)
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %q does not fit in 64 bits", name, s)
	}
	return v, nil
}

func parseNonNegInt(s, name string) (int, error) {
	v, err := parseUintField(s, name)
	if err != nil {
		return 0, err
	}
	if v > math.MaxInt {
		return 0, fmt.Errorf("%s: %d does not fit in an int", name, v)
	}
	return int(v), nil
}

// parseKeyField accepts both forms a key can take in procfs: the signed
// decimal the kernel's "%d" prints (so a key with the top bit set arrives as
// a negative number) and the plain unsigned decimal.
func parseKeyField(s string) (uint32, error) {
	if strings.HasPrefix(s, "-") {
		u, err := parseUintField(s[1:], "key")
		if err != nil || u > 1<<31 {
			return 0, fmt.Errorf("key: %q is outside the 32-bit key range", s)
		}
		return uint32(-int64(u)), nil
	}
	u, err := parseUintField(s, "key")
	if err != nil {
		return 0, err
	}
	if u > math.MaxUint32 {
		return 0, fmt.Errorf("key: %q is outside the 32-bit key range", s)
	}
	return uint32(u), nil
}

func parsePermsField(s string) (uint32, error) {
	if s == "" {
		return 0, fmt.Errorf("perms: empty")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '7' {
			return 0, fmt.Errorf("perms: %q is not an octal number", s)
		}
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v > maxMode {
		return 0, fmt.Errorf("perms: %q is outside 0..7777 octal", s)
	}
	return uint32(v), nil
}
