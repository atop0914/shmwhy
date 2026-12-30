package reportjson

import (
	"fmt"

	"github.com/atop0914/shmwhy/internal/env"
	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/probe"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/semmsg"
	"github.com/atop0914/shmwhy/internal/shmfiles"
	"github.com/atop0914/shmwhy/internal/want"
)

// Reasons the measurement layer does not carry as a text field. They are
// fixed here so an unknown value never leaves this package without a reason.
const (
	reasonPageSize      = "page size is not known (0 bytes), so page upper bounds cannot be computed"
	reasonShmallConvert = "page size is not known (0 bytes), so shmall pages cannot be converted to bytes"
	reasonMapsOnly      = "the file was seen only in maps, which records neither owner, size nor link count"
	reasonNoFD          = "a mapping is not a descriptor, so there is no fd number"
	reasonNoShortfall   = "this reason carries no shortfall number"
)

// Input is everything the JSON document is built from. The report values are
// the very ones the text renderer prints: nothing is re-measured and no
// verdict, count or comparison is recomputed here.
type Input struct {
	Ledger ledger.Report
	Posix  posixshm.Report
	Files  shmfiles.Report
	Env    env.Report
	SemMsg semmsg.Report
	Want   *want.Result  // nil when -want was not given
	Probe  *probe.Result // nil when -probe was not given
}

// Build maps the report values onto the JSON document.
//
// The three-state rule is applied everywhere: a value that could not be
// measured is null with a non-empty reason, a value that was measured and is
// zero is 0, a list that could not be measured is null and a list that was
// measured and is empty is []. The incomplete list is assembled from the same
// problems, in the same order, that the text report prints.
func Build(in Input) Document {
	doc := Document{
		SchemaVersion: SchemaVersion,
		Limits:        limitsSection(in.Ledger.Limits),
		Environment:   environmentSection(in.Env),
		Ledger:        ledgerSection(in.Ledger),
		Maps:          mapsSection(in.Ledger.Maps),
		Sem:           semSection(in.SemMsg.Sem),
		Msg:           msgSection(in.SemMsg.Msg),
		Posix:         posixSection(in.Posix),
		Files:         filesSection(in.Files),
		Incomplete:    incomplete(in),
	}
	if in.Want != nil {
		w := wantSection(*in.Want)
		if in.Probe != nil {
			w.Probe = probeSection(*in.Probe)
		}
		doc.Want = &w
	}
	return doc
}

func incomplete(in Input) []string {
	out := make([]string, 0)
	out = append(out, in.Ledger.Problems...)
	out = append(out, in.SemMsg.Problems...)
	out = append(out, in.Posix.Problems...)
	out = append(out, in.Files.Problems...)
	if in.Probe != nil {
		out = append(out, in.Probe.Problems()...)
	}
	return out
}

func reasonOr(reason, fallback string) string {
	if reason == "" {
		return fallback
	}
	return reason
}

func copyInts(s []int) []int {
	out := make([]int, len(s))
	copy(out, s)
	return out
}

func nullableUint(q limits.Quantity) NullableUint {
	if q.Known {
		return KnownUint(q.Value)
	}
	return UnknownUint(q.Reason)
}

func limitsSection(lim limits.Shm) LimitsSection {
	sec := LimitsSection{
		ShmMaxBytes:    nullableUint(lim.MaxBytes),
		ShmAllPages:    nullableUint(lim.TotalPages),
		ShmMaxSegments: nullableUint(lim.MaxSegments),
	}
	total, saturated, known := lim.TotalBytes()
	if known {
		sec.ShmAllBytes = KnownUint(total)
		sec.ShmAllBytesSaturated = KnownBool(saturated)
	} else {
		reason := reasonShmallConvert
		if !lim.TotalPages.Known {
			reason = reasonOr(lim.TotalPages.Reason, noReason)
		}
		sec.ShmAllBytes = UnknownUint(reason)
		sec.ShmAllBytesSaturated = UnknownBool(reason)
	}
	if lim.PageSize > 0 {
		sec.PageSizeBytes = KnownUint(uint64(lim.PageSize))
	} else {
		sec.PageSizeBytes = UnknownUint("page size is not known (0 bytes)")
	}
	return sec
}

func environmentSection(e env.Report) EnvironmentSection {
	ipcState := e.IPCNS.Status()
	ipcReason := ""
	if ipcState == env.Unknown {
		ipcReason = e.IPCNS.Why()
	}

	devState := e.DevShm.Status()
	devReason := ""
	fstype := ""
	switch devState {
	case env.Unknown:
		devReason = e.DevShm.Why()
	case env.MountFound:
		fstype = e.DevShm.Fstype
	}

	userState := e.UserNS.Status()
	detail := ""
	switch userState {
	case env.NonTrivial:
		detail = reasonOr(e.UserNS.Detail, "uid_map is not the single full-range mapping")
	case env.Unknown:
		detail = reasonOr(e.UserNS.Detail, "no uid_map reading was taken")
	}

	return EnvironmentSection{
		IPCNS: IPCNSEnv{
			State:  IPCNSState(ipcState),
			Self:   e.IPCNS.Self,
			PID1:   e.IPCNS.PID1,
			Reason: ipcReason,
		},
		DevShm: DevShmEnv{
			Path:   e.DevShm.Path,
			State:  DevShmState(devState),
			Fstype: fstype,
			Reason: devReason,
		},
		UserNS: UserNSEnv{
			State:  UserNSState(userState),
			Detail: detail,
		},
	}
}

func ledgerSection(r ledger.Report) LedgerSection {
	sec := LedgerSection{TableKnown: r.TableKnown}
	if !r.TableKnown {
		sec.TableReason = reasonOr(r.TableReason, noReason)
		return sec
	}
	t := r.Totals
	sec.Totals = &LedgerTotals{
		Segments:          t.Segments,
		Attached:          t.Attached,
		MarkedForDeletion: t.MarkedForDeletion,
		Unattached:        t.Unattached,
		Impossible:        t.Impossible,
		Bytes:             t.Bytes,
		AttachedBytes:     t.AttachedBytes,
	}
	sec.Rows = make([]SegmentRow, 0, len(r.Rows))
	for _, row := range r.Rows {
		sec.Rows = append(sec.Rows, segmentRowJSON(row))
	}
	sec.ByUID = make([]LedgerUIDRow, 0, len(r.ByUID))
	for _, u := range r.ByUID {
		sec.ByUID = append(sec.ByUID, LedgerUIDRow{
			UID:           u.UID,
			Segments:      u.Segments,
			Attached:      u.Attached,
			Bytes:         u.Bytes,
			AttachedBytes: u.AttachedBytes,
		})
	}
	return sec
}

// segmentRowJSON maps one ledger row onto its fixed JSON shape. Both the
// full document and the per-uid slice use it, so a row can never be spelled
// two different ways in the two outputs.
func segmentRowJSON(row ledger.SegmentRow) SegmentRow {
	s := row.Segment
	jr := SegmentRow{
		ShmID:      s.ShmID,
		Key:        s.Key,
		SizeBytes:  s.Size,
		NAttch:     s.NAttch,
		Perms:      fmt.Sprintf("%04o", s.Mode),
		State:      SegmentState(row.State()),
		Dest:       s.Dest(),
		Locked:     s.Locked(),
		UID:        s.UID,
		GID:        s.GID,
		CUID:       s.CUID,
		CGID:       s.CGID,
		CPID:       s.CPID,
		LPID:       s.LPID,
		Attributed: row.Attributed,
		Note:       row.Note,
		ATime:      s.ATime,
		DTime:      s.DTime,
		CTime:      s.CTime,
	}
	if row.Attributed {
		jr.Holders = copyInts(row.Holders)
	}
	return jr
}

func mapsSection(m ledger.MapSummary) MapsSection {
	if m.ListReason != "" {
		reason := m.ListReason
		return MapsSection{
			ListReason:      reason,
			PrivateMappings: UnknownUint(reason),
			MalformedNames:  UnknownUint(reason),
		}
	}
	sec := MapsSection{
		Processes: &MapsProcesses{
			Seen:       m.ProcsSeen,
			Read:       m.ProcsRead,
			Vanished:   m.ProcsVanished,
			Unreadable: m.ProcsUnreadable,
		},
		PrivateMappings: KnownUint(uint64(m.PrivateMappings)),
		PrivateHolders:  copyInts(m.PrivateHolders),
		RemovedRefs:     make([]RemovedRefJSON, 0, len(m.RemovedRefs)),
		MalformedNames:  KnownUint(uint64(m.Malformed)),
	}
	for _, ref := range m.RemovedRefs {
		sec.RemovedRefs = append(sec.RemovedRefs, RemovedRefJSON{
			Key:      ref.Key,
			Mappings: ref.Mappings,
			PIDs:     copyInts(ref.PIDs),
		})
	}
	return sec
}

func semSection(r semmsg.SemReport) SemSection {
	sec := SemSection{TableKnown: r.Known}
	if r.Limits.Known {
		sec.Limits = &SemLimits{
			MaxSemsPerSet: r.Limits.MaxSemsPerSet,
			MaxSems:       r.Limits.MaxSems,
			MaxOpsPerCall: r.Limits.MaxOpsPerCall,
			MaxSets:       r.Limits.MaxSets,
		}
	} else {
		sec.LimitsReason = reasonOr(r.Limits.Reason, noReason)
	}
	if !r.Known {
		reason := reasonOr(r.Reason, noReason)
		sec.TableReason = reason
		sec.Sets = UnknownUint(reason)
		sec.Semaphores = UnknownUint(reason)
		sec.SemaphoresSat = UnknownBool(reason)
		return sec
	}
	sec.Sets = KnownUint(uint64(r.Sets))
	sec.Semaphores = KnownUint(r.Sems)
	sec.SemaphoresSat = KnownBool(r.SemsSat)
	sec.Rows = make([]SemRow, 0, len(r.Rows))
	for _, s := range r.Rows {
		sec.Rows = append(sec.Rows, SemRow{
			SemID: s.SemID,
			Key:   s.Key,
			Perms: fmt.Sprintf("%04o", s.Mode),
			NSems: s.NSems,
			UID:   s.UID,
			GID:   s.GID,
			CUID:  s.CUID,
			CGID:  s.CGID,
			OTime: s.OTime,
			CTime: s.CTime,
		})
	}
	sec.ByUID = make([]SemUIDRow, 0, len(r.ByUID))
	for _, u := range r.ByUID {
		sec.ByUID = append(sec.ByUID, SemUIDRow{
			UID:           u.UID,
			Sets:          u.Sets,
			Semaphores:    u.Sems,
			SemaphoresSat: u.SemsSat,
		})
	}
	return sec
}

func msgSection(r semmsg.MsgReport) MsgSection {
	sec := MsgSection{
		Limits: MsgLimits{
			MaxQueues:     nullableUint(r.Limits.MaxQueues),
			MaxMsgBytes:   nullableUint(r.Limits.MaxMsgBytes),
			MaxQueueBytes: nullableUint(r.Limits.MaxQueueBytes),
		},
		TableKnown: r.Known,
	}
	if !r.Known {
		reason := reasonOr(r.Reason, noReason)
		sec.TableReason = reason
		sec.Queues = UnknownUint(reason)
		sec.QueuedBytes = UnknownUint(reason)
		sec.QueuedBytesSat = UnknownBool(reason)
		return sec
	}
	sec.Queues = KnownUint(uint64(r.Queues))
	sec.QueuedBytes = KnownUint(r.CBytes)
	sec.QueuedBytesSat = KnownBool(r.CBytesSat)
	sec.Rows = make([]MsgRow, 0, len(r.Rows))
	for _, m := range r.Rows {
		sec.Rows = append(sec.Rows, MsgRow{
			MsgID:  m.MsgID,
			Key:    m.Key,
			Perms:  fmt.Sprintf("%04o", m.Mode),
			CBytes: m.CBytes,
			QNum:   m.QNum,
			LSPid:  m.LSPid,
			LRPid:  m.LRPid,
			UID:    m.UID,
			GID:    m.GID,
			CUID:   m.CUID,
			CGID:   m.CGID,
			STime:  m.STime,
			RTime:  m.RTime,
			CTime:  m.CTime,
		})
	}
	sec.ByUID = make([]MsgUIDRow, 0, len(r.ByUID))
	for _, u := range r.ByUID {
		sec.ByUID = append(sec.ByUID, MsgUIDRow{
			UID:       u.UID,
			Queues:    u.Queues,
			CBytes:    u.CBytes,
			CBytesSat: u.CBytesSat,
		})
	}
	return sec
}

func posixSection(p posixshm.Report) PosixSection {
	return PosixSection{
		DevShm:    p.DevShm,
		Mount:     posixMount(p),
		Capacity:  posixCapacity(p.Stat),
		Directory: posixDirectory(p.Entries),
	}
}

func posixMount(p posixshm.Report) PosixMount {
	m := PosixMount{
		MountInfoKnown: p.MountErr == "",
		Reason:         p.MountErr,
		SizeCompare:    sizeCompare(p.Compare),
	}
	if m.MountInfoKnown && p.Mount.Reason != "" {
		m.Reason = p.Mount.Reason
	}
	if m.MountInfoKnown && p.Mount.Found && p.Mount.Reason == "" {
		m.Found = true
		m.MountPoint = p.Mount.MountPoint
		m.Fstype = p.Mount.Fstype
		m.Source = p.Mount.Source
	}
	return m
}

func sizeCompare(c posixshm.SizeCompare) SizeCompare {
	out := SizeCompare{
		State:        SizeState(c.State),
		Fstype:       c.Fstype,
		DeclaredText: c.DeclaredText,
	}
	notCompared := compareUnknownReason(c.State)
	switch c.State {
	case posixshm.SizeEqual, posixshm.SizeDiffers:
		// A comparison really was made: both numbers are measured.
		out.DeclaredBytes = KnownUint(c.DeclaredBytes)
		out.MeasuredTotal = KnownUint(c.MeasuredTotal)
		out.MeasuredSaturated = KnownBool(c.MeasuredSat)
	case posixshm.SizeStatUnknown:
		// The declared value was converted, but there was no statfs total to
		// compare it with.
		out.DeclaredBytes = KnownUint(c.DeclaredBytes)
		out.MeasuredTotal = UnknownUint(notCompared)
		out.MeasuredSaturated = UnknownBool(notCompared)
	default:
		out.DeclaredBytes = UnknownUint(declaredUnknownReason(c))
		out.MeasuredTotal = UnknownUint(notCompared)
		out.MeasuredSaturated = UnknownBool(notCompared)
	}
	return out
}

func declaredUnknownReason(c posixshm.SizeCompare) string {
	switch c.State {
	case posixshm.SizeMountUnknown:
		return "the mount is unknown, so no size= option was read"
	case posixshm.SizeNotTmpfs:
		return "the mount is not tmpfs, so no size= option was compared"
	case posixshm.SizeNotDeclared:
		return "no size= is declared in the mount options"
	case posixshm.SizeUnconvertible:
		return "size=" + c.DeclaredText + " is declared but is not a byte count"
	default:
		return "the size= comparison was not made"
	}
}

func compareUnknownReason(state string) string {
	switch state {
	case posixshm.SizeMountUnknown:
		return "the mount is unknown, so no size= option was compared with the statfs total"
	case posixshm.SizeNotTmpfs:
		return "the mount is not tmpfs, so no size= option was compared with the statfs total"
	case posixshm.SizeNotDeclared:
		return "no size= is declared, so nothing was compared with the statfs total"
	case posixshm.SizeUnconvertible:
		return "the declared size= is not a byte count, so it was not compared with the statfs total"
	case posixshm.SizeStatUnknown:
		return "the statfs total is unknown, so the size= option was not compared with it"
	default:
		return "the size= comparison was not made"
	}
}

func posixCapacity(st posixshm.FSStat) PosixCapacity {
	if !st.Known {
		r := reasonOr(st.Reason, noReason)
		return PosixCapacity{
			Reason:         r,
			BlockSizeBytes: UnknownUint(r),
			TotalBytes:     UnknownUint(r),
			TotalSat:       UnknownBool(r),
			UsedBytes:      UnknownUint(r),
			UsedSat:        UnknownBool(r),
			AvailBytes:     UnknownUint(r),
			AvailSat:       UnknownBool(r),
			InodesUsed:     UnknownUint(r),
			InodesFree:     UnknownUint(r),
			InodesTotal:    UnknownUint(r),
		}
	}
	return PosixCapacity{
		Known:          true,
		BlockSizeBytes: KnownUint(st.Bsize),
		TotalBytes:     KnownUint(st.Total),
		TotalSat:       KnownBool(st.TotalSat),
		UsedBytes:      KnownUint(st.Used),
		UsedSat:        KnownBool(st.UsedSat),
		AvailBytes:     KnownUint(st.Avail),
		AvailSat:       KnownBool(st.AvailSat),
		InodesUsed:     KnownUint(st.InodesUsed),
		InodesFree:     KnownUint(st.InodesFree),
		InodesTotal:    KnownUint(st.InodesTotal),
	}
}

func posixDirectory(en posixshm.Entries) PosixDirectory {
	out := PosixDirectory{Known: en.Known, Disclosure: posixshm.EntriesDisclosure}
	if !en.Known {
		r := reasonOr(en.Reason, noReason)
		out.Reason = r
		out.Files = UnknownUint(r)
		out.Symlinks = UnknownUint(r)
		out.Dirs = UnknownUint(r)
		out.Other = UnknownUint(r)
		out.Bytes = UnknownUint(r)
		out.BytesSat = UnknownBool(r)
		return out
	}
	out.Files = KnownUint(uint64(en.Files))
	out.Symlinks = KnownUint(uint64(en.Symlinks))
	out.Dirs = KnownUint(uint64(en.Dirs))
	out.Other = KnownUint(uint64(en.Other))
	out.Bytes = KnownUint(en.Bytes)
	out.BytesSat = KnownBool(en.BytesSat)
	return out
}

func filesSection(r shmfiles.Report) FilesSection {
	sec := FilesSection{
		DevShm:             r.DevShm,
		PagesKnown:         r.PagesKnown,
		EntriesKnown:       r.EntriesKnown,
		EntriesReason:      r.EntriesReason,
		ScanIncomplete:     r.ScanIncomplete,
		Scan:               fileScan(r.Scan),
		Unlinked:           fileTally(r.Unlinked, r.PagesKnown),
		UnlinkedLowerBound: r.ScanIncomplete,
		Files:              make([]FileJSON, 0, len(r.Files)),
		UnknownUIDCount:    r.UnknownUIDCount,
		UnknownSizeCount:   r.UnknownSizeCount,
		ByUID:              make([]FilesUIDRow, 0, len(r.UIDRows)),
		Unaccounted:        unaccounted(r),
	}
	if r.PagesKnown {
		sec.PageSizeBytes = KnownUint(r.PageSize)
	} else {
		sec.PageSizeBytes = UnknownUint(reasonPageSize)
	}
	if r.EntriesKnown {
		named := fileTally(r.Named, r.PagesKnown)
		total := fileTally(r.Total, r.PagesKnown)
		sec.Named = &named
		sec.Total = &total
	}
	for _, f := range r.Files {
		sec.Files = append(sec.Files, fileJSON(f, r.PagesKnown))
	}
	for _, u := range r.UIDRows {
		row := FilesUIDRow{
			UID:      u.UID,
			Files:    u.Files,
			Named:    u.Named,
			Unlinked: u.Unlinked,
			Bytes:    u.Bytes,
			BytesSat: u.BytesSat,
		}
		if r.PagesKnown {
			row.PageUpperBound = KnownUint(u.Pages)
			row.PageUpperBoundSat = KnownBool(u.PagesSat)
		} else {
			row.PageUpperBound = UnknownUint(reasonPageSize)
			row.PageUpperBoundSat = UnknownBool(reasonPageSize)
		}
		sec.ByUID = append(sec.ByUID, row)
	}
	return sec
}

func fileScan(s procfs.FileScan) FileScanJSON {
	out := FileScanJSON{
		ProcessesScanned: s.ProcsScanned,
		ProcessesSeen:    s.ProcsSeen,
		FDsExamined:      s.FDsSeen,
		DevShmFDLinks:    len(s.FDs),
		DevShmMappings:   len(s.Maps),
		Gaps:             make([]FileScanGap, 0, len(s.Gaps)),
		VanishedChurn:    s.ProcsVanished + s.FDDirsGone + s.FDsVanished,
		BudgetHit:        s.BudgetHit,
	}
	for _, g := range s.Gaps {
		out.Gaps = append(out.Gaps, FileScanGap{PID: g.PID, Stage: g.Stage, Reason: g.Reason})
	}
	return out
}

func fileTally(t shmfiles.Tally, pagesKnown bool) FileTally {
	out := FileTally{Files: t.Count, Bytes: t.Bytes, BytesSat: t.BytesSat}
	if pagesKnown {
		out.PageUpperBound = KnownUint(t.Pages)
		out.PageUpperBoundSat = KnownBool(t.PagesSat)
	} else {
		out.PageUpperBound = UnknownUint(reasonPageSize)
		out.PageUpperBoundSat = UnknownBool(reasonPageSize)
	}
	return out
}

func fileJSON(f shmfiles.File, pagesKnown bool) FileJSON {
	out := FileJSON{
		Dev:       f.Dev,
		Inode:     f.Ino,
		Named:     f.Named,
		Path:      f.Path,
		Hardlink:  f.Hardlink,
		Instances: make([]FileInstance, 0, len(f.Instances)),
		Holders:   copyInts(f.Holders),
	}
	if f.UIDKnown {
		out.UID = KnownUint(uint64(f.UID))
	} else {
		out.UID = UnknownUint(reasonMapsOnly)
	}
	if f.SizeKnown {
		out.SizeBytes = KnownUint(f.Size)
	} else {
		out.SizeBytes = UnknownUint(reasonMapsOnly)
	}
	if f.NlinkKnown {
		out.Nlink = KnownUint(f.Nlink)
	} else {
		out.Nlink = UnknownUint(reasonMapsOnly)
	}
	if f.PageKnown {
		out.PageUpperBound = KnownUint(f.PageUpper)
		out.PageUpperBoundSat = KnownBool(f.PageSat)
	} else if !f.SizeKnown {
		out.PageUpperBound = UnknownUint(reasonMapsOnly)
		out.PageUpperBoundSat = UnknownBool(reasonMapsOnly)
	} else {
		out.PageUpperBound = UnknownUint(reasonPageSize)
		out.PageUpperBoundSat = UnknownBool(reasonPageSize)
	}
	for _, inst := range f.Instances {
		ji := FileInstance{PID: inst.PID, Kind: InstanceKind(inst.Kind)}
		if inst.Kind == shmfiles.SourceFD {
			ji.FD = KnownUint(uint64(inst.FD))
		} else {
			ji.FD = UnknownUint(reasonNoFD)
		}
		out.Instances = append(out.Instances, ji)
	}
	return out
}

func unaccounted(r shmfiles.Report) UnaccountedJSON {
	out := UnaccountedJSON{Known: r.UnaccountedKnown}
	note := reasonOr(r.UnaccountedNote, noReason)
	if !r.UnaccountedKnown {
		out.Reason = note
	}

	if r.StatUsedKnown {
		out.StatFSUsedBytes = KnownUint(r.StatUsed)
		out.StatFSUsedSat = KnownBool(r.StatUsedSat)
	} else {
		const why = "statfs used is unknown"
		out.StatFSUsedBytes = UnknownUint(why)
		out.StatFSUsedSat = UnknownBool(why)
	}

	switch {
	case !r.EntriesKnown:
		const why = "the directory listing is unknown, so the page upper bound is incomplete"
		out.PageUpperBoundBytes = UnknownUint(why)
		out.PageUpperBoundSat = UnknownBool(why)
	case !r.PagesKnown:
		out.PageUpperBoundBytes = UnknownUint(reasonPageSize)
		out.PageUpperBoundSat = UnknownBool(reasonPageSize)
	default:
		out.PageUpperBoundBytes = KnownUint(r.Accounted)
		out.PageUpperBoundSat = KnownBool(r.AccountedSat)
	}

	switch {
	case !r.UnaccountedKnown:
		out.UnaccountedBytes = UnknownUint(note)
		out.Exceeds = UnknownBool(note)
		out.ExceedsByBytes = UnknownUint(note)
	case r.Exceeds:
		out.UnaccountedBytes = UnknownUint("the page upper bound exceeds statfs used, so there is no unaccounted difference; see exceeds_by_bytes")
		out.Exceeds = KnownBool(true)
		out.ExceedsByBytes = KnownUint(r.ExceedsBy)
	default:
		out.UnaccountedBytes = KnownUint(r.Unaccounted)
		out.Exceeds = KnownBool(false)
		out.ExceedsByBytes = UnknownUint("the page upper bound does not exceed statfs used")
	}
	return out
}

func wantSection(r want.Result) WantSection {
	return WantSection{
		Bytes: r.Bytes,
		SysV:  verdictJSON(r.SysV),
		Posix: verdictJSON(r.Posix),
	}
}

func verdictJSON(v want.Verdict) VerdictJSON {
	out := VerdictJSON{
		State:   VerdictState(v.State),
		Summary: v.Summary,
		Note:    v.Note,
		Reasons: make([]ReasonJSON, 0, len(v.Reasons)),
	}
	for _, r := range v.Reasons {
		jr := ReasonJSON{Code: ReasonCode(r.Code), Text: r.Text}
		// Blocked reasons always carry a positive shortfall; unknown reasons
		// and a probe refusal carry none. Zero therefore means "no number was
		// reported", never "a shortfall of zero".
		if r.Shortfall > 0 {
			jr.Shortfall = KnownUint(r.Shortfall)
		} else {
			jr.Shortfall = UnknownUint(reasonNoShortfall)
		}
		out.Reasons = append(out.Reasons, jr)
	}
	return out
}

func probeSection(r probe.Result) *ProbeJSON {
	return &ProbeJSON{
		SysV:  outcomeJSON(r.SysV, r.Before.SysV),
		Posix: outcomeJSON(r.Posix, r.Before.Posix),
	}
}

func outcomeJSON(o probe.Outcome, before want.Verdict) ProbeOutcomeJSON {
	return ProbeOutcomeJSON{
		Evidence:      ProbeEvidence(o.Evidence),
		VerdictBefore: VerdictState(before.State),
		Action:        o.Action,
		Detail:        o.Detail,
		Effect:        o.Effect,
		Problem:       o.Problem,
	}
}
