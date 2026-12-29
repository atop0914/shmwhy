package reportjson

import (
	"github.com/atop0914/shmwhy/internal/env"
	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/probe"
	"github.com/atop0914/shmwhy/internal/shmfiles"
	"github.com/atop0914/shmwhy/internal/want"
)

// Enumerated types. Every enum field type carries its own complete list of
// values through Allowed(); the embedded contract repeats the same list and
// the docs gate compares the two sets in both directions, so an enum value
// that exists in one place and not the other fails the gate.
//
// The constants are taken from the packages that decide them, so the JSON
// spelling of a state can never drift from the text report's.

// IPCNSState is the state of the IPC namespace statement.
type IPCNSState string

// IPC namespace states.
const (
	IPCNSStateSameAsPID1 IPCNSState = env.SameAsPID1
	IPCNSStateDifferent  IPCNSState = env.Different
	IPCNSStateUnknown    IPCNSState = env.Unknown
)

// Allowed lists every value the field may take.
func (IPCNSState) Allowed() []string {
	return []string{string(IPCNSStateSameAsPID1), string(IPCNSStateDifferent), string(IPCNSStateUnknown)}
}

// DevShmState is the state of the /dev/shm mount statement.
type DevShmState string

// /dev/shm mount states.
const (
	DevShmStateFound    DevShmState = env.MountFound
	DevShmStateNotFound DevShmState = env.MountNotFound
	DevShmStateUnknown  DevShmState = env.Unknown
)

// Allowed lists every value the field may take.
func (DevShmState) Allowed() []string {
	return []string{string(DevShmStateFound), string(DevShmStateNotFound), string(DevShmStateUnknown)}
}

// UserNSState is the state of the user namespace statement.
type UserNSState string

// User namespace states.
const (
	UserNSStateTrivial    UserNSState = env.Trivial
	UserNSStateNonTrivial UserNSState = env.NonTrivial
	UserNSStateUnknown    UserNSState = env.Unknown
)

// Allowed lists every value the field may take.
func (UserNSState) Allowed() []string {
	return []string{string(UserNSStateTrivial), string(UserNSStateNonTrivial), string(UserNSStateUnknown)}
}

// SizeState is the state of the size= comparison machine.
type SizeState string

// size= comparison states, the POSIX ledger's own.
const (
	SizeStateMountUnknown  SizeState = posixshm.SizeMountUnknown
	SizeStateNotTmpfs      SizeState = posixshm.SizeNotTmpfs
	SizeStateNotDeclared   SizeState = posixshm.SizeNotDeclared
	SizeStateUnconvertible SizeState = posixshm.SizeUnconvertible
	SizeStateStatUnknown   SizeState = posixshm.SizeStatUnknown
	SizeStateEqual         SizeState = posixshm.SizeEqual
	SizeStateDiffers       SizeState = posixshm.SizeDiffers
)

// Allowed lists every value the field may take.
func (SizeState) Allowed() []string {
	return []string{
		string(SizeStateMountUnknown), string(SizeStateNotTmpfs), string(SizeStateNotDeclared),
		string(SizeStateUnconvertible), string(SizeStateStatUnknown), string(SizeStateEqual), string(SizeStateDiffers),
	}
}

// SegmentState is a SysV segment's state, in the same words the text report
// prints.
type SegmentState string

// Segment states, taken from the ledger's own state words.
const (
	SegmentStateAttached          SegmentState = ledger.StateAttached
	SegmentStateUnattached        SegmentState = ledger.StateUnattached
	SegmentStateMarkedForDeletion SegmentState = ledger.StateMarkedForDeletion
)

// Allowed lists every value the field may take.
func (SegmentState) Allowed() []string {
	return []string{string(SegmentStateAttached), string(SegmentStateUnattached), string(SegmentStateMarkedForDeletion)}
}

// InstanceKind is how a file instance was observed.
type InstanceKind string

// File instance kinds.
const (
	InstanceKindFD  InstanceKind = shmfiles.SourceFD
	InstanceKindMap InstanceKind = shmfiles.SourceMap
)

// Allowed lists every value the field may take.
func (InstanceKind) Allowed() []string {
	return []string{string(InstanceKindFD), string(InstanceKindMap)}
}

// VerdictState is a -want verdict.
type VerdictState string

// Verdict states.
const (
	VerdictStateFits    VerdictState = want.Fits
	VerdictStateBlocked VerdictState = want.Blocked
	VerdictStateUnknown VerdictState = want.Unknown
)

// Allowed lists every value the field may take.
func (VerdictState) Allowed() []string {
	return []string{string(VerdictStateFits), string(VerdictStateBlocked), string(VerdictStateUnknown)}
}

// ReasonCode is the machine-readable code of a -want verdict reason.
type ReasonCode string

// Verdict reason codes, the want and probe packages' own.
const (
	ReasonCodeShmMax          ReasonCode = want.CodeShmMax
	ReasonCodeShmAll          ReasonCode = want.CodeShmAll
	ReasonCodeShmAllSaturated ReasonCode = want.CodeShmAllSaturated
	ReasonCodeShmMni          ReasonCode = want.CodeShmMni
	ReasonCodeShmTable        ReasonCode = want.CodeShmTable
	ReasonCodePageSize        ReasonCode = want.CodePageSize
	ReasonCodeAvail           ReasonCode = want.CodeAvail
	ReasonCodeStatfs          ReasonCode = want.CodeStatfs
	ReasonCodeProbeRefused    ReasonCode = probe.CodeProbeRefused
)

// Allowed lists every value the field may take.
func (ReasonCode) Allowed() []string {
	return []string{
		string(ReasonCodeShmMax), string(ReasonCodeShmAll), string(ReasonCodeShmAllSaturated),
		string(ReasonCodeShmMni), string(ReasonCodeShmTable), string(ReasonCodePageSize),
		string(ReasonCodeAvail), string(ReasonCodeStatfs), string(ReasonCodeProbeRefused),
	}
}

// ProbeEvidence is the evidence value of one probe attempt.
type ProbeEvidence string

// Probe evidence values, never collapsed into each other.
const (
	ProbeEvidenceGranted    ProbeEvidence = probe.Granted
	ProbeEvidenceRefused    ProbeEvidence = probe.Refused
	ProbeEvidenceNoEvidence ProbeEvidence = probe.NoEvidence
)

// Allowed lists every value the field may take.
func (ProbeEvidence) Allowed() []string {
	return []string{string(ProbeEvidenceGranted), string(ProbeEvidenceRefused), string(ProbeEvidenceNoEvidence)}
}

// Document is the whole JSON document: the sections appear in the same order
// the text report prints them.
type Document struct {
	SchemaVersion int                `json:"schema_version"`
	Limits        LimitsSection      `json:"limits"`
	Environment   EnvironmentSection `json:"environment"`
	Ledger        LedgerSection      `json:"ledger"`
	Maps          MapsSection        `json:"maps"`
	Sem           SemSection         `json:"sem"`
	Msg           MsgSection         `json:"msg"`
	Posix         PosixSection       `json:"posix"`
	Files         FilesSection       `json:"files"`
	Want          *WantSection       `json:"want"`       // null when -want was not given
	Incomplete    []string           `json:"incomplete"` // [] when the report is complete
}

// LimitsSection is the three System V shared-memory ceilings of this IPC
// namespace. A ceiling that could not be read is null with its reason, never
// zero.
type LimitsSection struct {
	ShmMaxBytes          NullableUint `json:"shmmax_bytes"`
	ShmAllPages          NullableUint `json:"shmall_pages"`
	ShmAllBytes          NullableUint `json:"shmall_bytes"`
	ShmAllBytesSaturated NullableBool `json:"shmall_bytes_saturated"`
	ShmMaxSegments       NullableUint `json:"shmmni_segments"`
	PageSizeBytes        NullableUint `json:"page_size_bytes"`
}

// EnvironmentSection states what this process sees when it measures.
type EnvironmentSection struct {
	IPCNS  IPCNSEnv  `json:"ipc_namespace"`
	DevShm DevShmEnv `json:"devshm"`
	UserNS UserNSEnv `json:"user_namespace"`
}

// IPCNSEnv compares this process's IPC namespace with pid 1's.
type IPCNSEnv struct {
	State  IPCNSState `json:"state"`
	Self   string     `json:"self"`   // raw link text, "" when not read
	PID1   string     `json:"pid1"`   // raw link text, "" when not read
	Reason string     `json:"reason"` // non-empty exactly when state is unknown
}

// DevShmEnv is the /dev/shm mount statement. The size= comparison itself is
// made once and lives in posix.mount.size_compare.
type DevShmEnv struct {
	Path   string      `json:"path"`
	State  DevShmState `json:"state"`
	Fstype string      `json:"fstype"` // "" unless state is found
	Reason string      `json:"reason"` // non-empty exactly when state is unknown
}

// UserNSEnv is the user namespace statement, judged from uid_map text only.
type UserNSEnv struct {
	State  UserNSState `json:"state"`
	Detail string      `json:"detail"` // "" when trivial; why otherwise
}

// LedgerSection is the System V shared-memory ledger. table_known=false means
// totals, rows and by_uid are null: an unknown table is never an empty one.
type LedgerSection struct {
	TableKnown  bool           `json:"table_known"`
	TableReason string         `json:"table_reason"`
	Totals      *LedgerTotals  `json:"totals"` // null when the table is unknown
	Rows        []SegmentRow   `json:"rows"`   // null when the table is unknown, [] when known and empty
	ByUID       []LedgerUIDRow `json:"by_uid"` // same rule as rows
}

// LedgerTotals is the byte and segment tally of a known table.
type LedgerTotals struct {
	Segments          int    `json:"segments"`
	Attached          int    `json:"attached"`
	MarkedForDeletion int    `json:"marked_for_deletion"`
	Unattached        int    `json:"unattached"`
	Impossible        int    `json:"impossible"` // marked-for-deletion rows with zero attachments
	Bytes             uint64 `json:"bytes"`
	AttachedBytes     uint64 `json:"attached_bytes"`
}

// SegmentRow is one table row plus what the maps scan could tie to it.
type SegmentRow struct {
	ShmID      int          `json:"shmid"`
	Key        uint32       `json:"key"`
	SizeBytes  uint64       `json:"size_bytes"`
	NAttch     int          `json:"nattch"`
	Perms      string       `json:"perms"` // octal text of the perms column, flags included (for example "1600")
	State      SegmentState `json:"state"`
	Dest       bool         `json:"dest"`   // SHM_DEST, also folded into perms
	Locked     bool         `json:"locked"` // SHM_LOCKED, also folded into perms
	UID        uint32       `json:"uid"`
	GID        uint32       `json:"gid"`
	CUID       uint32       `json:"cuid"`
	CGID       uint32       `json:"cgid"`
	CPID       int          `json:"cpid"`
	LPID       int          `json:"lpid"`
	Attributed bool         `json:"attributed"` // false when key 0 cannot name one row
	Holders    []int        `json:"holders"`    // null when not attributed, [] when attributed and none seen
	Note       string       `json:"note"`       // why not attributed; "" when attributed
	// Volatile kernel timestamps: carried from the row, never emitted, so the
	// same table always encodes to the same bytes.
	ATime uint64 `json:"-"`
	DTime uint64 `json:"-"`
	CTime uint64 `json:"-"`
}

// LedgerUIDRow is the ledger grouped by the table's owner uid.
type LedgerUIDRow struct {
	UID           uint32 `json:"uid"`
	Segments      int    `json:"segments"`
	Attached      int    `json:"attached"`
	Bytes         uint64 `json:"bytes"`
	AttachedBytes uint64 `json:"attached_bytes"`
}

// MapsSection is what the maps scan saw. When the process list itself could
// not be read, list_reason is set and every count is null, never zero.
type MapsSection struct {
	ListReason      string           `json:"list_reason"`
	Processes       *MapsProcesses   `json:"processes"`            // null when the process list is unknown
	PrivateMappings NullableUint     `json:"private_mappings"`     // key-0 mappings: cannot be tied to one shmid
	PrivateHolders  []int            `json:"private_holders"`      // null when the process list is unknown
	RemovedRefs     []RemovedRefJSON `json:"removed_key_mappings"` // null when the process list is unknown
	MalformedNames  NullableUint     `json:"malformed_names"`
}

// MapsProcesses counts the processes the maps scan saw.
type MapsProcesses struct {
	Seen       int `json:"seen"`
	Read       int `json:"read"`
	Vanished   int `json:"vanished"`
	Unreadable int `json:"unreadable"`
}

// RemovedRefJSON is a non-zero key that maps name but no table row has.
type RemovedRefJSON struct {
	Key      uint32 `json:"key"`
	Mappings int    `json:"mappings"`
	PIDs     []int  `json:"pids"`
}

// SemSection is the System V semaphore family: its own books, never judged
// by -want and never added to the shm ledger.
type SemSection struct {
	Limits        *SemLimits   `json:"limits"` // null when kernel.sem is unknown
	LimitsReason  string       `json:"limits_reason"`
	TableKnown    bool         `json:"table_known"`
	TableReason   string       `json:"table_reason"`
	Sets          NullableUint `json:"sets"`
	Semaphores    NullableUint `json:"semaphores"`
	SemaphoresSat NullableBool `json:"semaphores_saturated"`
	Rows          []SemRow     `json:"rows"`   // null when the table is unknown, [] when known and empty
	ByUID         []SemUIDRow  `json:"by_uid"` // same rule as rows
}

// SemLimits is the kernel.sem group: four numbers in one line.
type SemLimits struct {
	MaxSemsPerSet uint64 `json:"semmsl"`
	MaxSems       uint64 `json:"semmns"`
	MaxOpsPerCall uint64 `json:"semopm"`
	MaxSets       uint64 `json:"semmni"`
}

// SemRow is one /proc/sysvipc/sem row.
type SemRow struct {
	SemID int    `json:"semid"`
	Key   uint32 `json:"key"`
	Perms string `json:"perms"`
	NSems int    `json:"nsems"`
	UID   uint32 `json:"uid"`
	GID   uint32 `json:"gid"`
	CUID  uint32 `json:"cuid"`
	CGID  uint32 `json:"cgid"`
	// Volatile kernel timestamps: parsed and validated, never emitted.
	OTime uint64 `json:"-"`
	CTime uint64 `json:"-"`
}

// SemUIDRow is the semaphore table grouped by owner uid.
type SemUIDRow struct {
	UID           uint32 `json:"uid"`
	Sets          int    `json:"sets"`
	Semaphores    uint64 `json:"semaphores"`
	SemaphoresSat bool   `json:"semaphores_saturated"`
}

// MsgSection is the System V message-queue family: its own books.
type MsgSection struct {
	Limits         MsgLimits    `json:"limits"`
	TableKnown     bool         `json:"table_known"`
	TableReason    string       `json:"table_reason"`
	Queues         NullableUint `json:"queues"`
	QueuedBytes    NullableUint `json:"queued_bytes"`
	QueuedBytesSat NullableBool `json:"queued_bytes_saturated"`
	Rows           []MsgRow     `json:"rows"`   // null when the table is unknown, [] when known and empty
	ByUID          []MsgUIDRow  `json:"by_uid"` // same rule as rows
}

// MsgLimits is the three independent message-queue sysctls.
type MsgLimits struct {
	MaxQueues     NullableUint `json:"msgmni"`
	MaxMsgBytes   NullableUint `json:"msgmax"`
	MaxQueueBytes NullableUint `json:"msgmnb"`
}

// MsgRow is one /proc/sysvipc/msg row.
type MsgRow struct {
	MsgID  int    `json:"msqid"`
	Key    uint32 `json:"key"`
	Perms  string `json:"perms"`
	CBytes uint64 `json:"cbytes"`
	QNum   int    `json:"qnum"`
	LSPid  int    `json:"lspid"`
	LRPid  int    `json:"lrpid"`
	UID    uint32 `json:"uid"`
	GID    uint32 `json:"gid"`
	CUID   uint32 `json:"cuid"`
	CGID   uint32 `json:"cgid"`
	// Volatile kernel timestamps: parsed and validated, never emitted.
	STime uint64 `json:"-"`
	RTime uint64 `json:"-"`
	CTime uint64 `json:"-"`
}

// MsgUIDRow is the message-queue table grouped by owner uid.
type MsgUIDRow struct {
	UID       uint32 `json:"uid"`
	Queues    int    `json:"queues"`
	CBytes    uint64 `json:"cbytes"`
	CBytesSat bool   `json:"cbytes_saturated"`
}

// PosixSection is the /dev/shm ledger: a separate book from System V.
type PosixSection struct {
	DevShm    string         `json:"devshm"`
	Mount     PosixMount     `json:"mount"`
	Capacity  PosixCapacity  `json:"capacity"`
	Directory PosixDirectory `json:"directory"`
}

// PosixMount is the mountinfo reading for the measured directory.
type PosixMount struct {
	MountInfoKnown bool        `json:"mountinfo_known"`
	Reason         string      `json:"reason"` // mountinfo read error, or why the matching line could not be parsed
	Found          bool        `json:"found"`
	MountPoint     string      `json:"mount_point"`
	Fstype         string      `json:"fstype"` // the fstype mountinfo really names, never a default
	Source         string      `json:"source"`
	SizeCompare    SizeCompare `json:"size_compare"`
}

// SizeCompare is the declared size= option compared with the statfs total.
// declared_bytes is known only when a byte count was really declared and
// converted; measured_total_bytes only when a comparison was really made.
type SizeCompare struct {
	State             SizeState    `json:"state"`
	Fstype            string       `json:"fstype"`
	DeclaredText      string       `json:"declared_text"`
	DeclaredBytes     NullableUint `json:"declared_bytes"`
	MeasuredTotal     NullableUint `json:"measured_total_bytes"`
	MeasuredSaturated NullableBool `json:"measured_total_saturated"`
}

// PosixCapacity is the statfs capacity. Every number is null when known is
// false: a failed statfs is never reported as zero capacity.
type PosixCapacity struct {
	Known          bool         `json:"known"`
	Reason         string       `json:"reason"`
	BlockSizeBytes NullableUint `json:"block_size_bytes"`
	TotalBytes     NullableUint `json:"total_bytes"`
	TotalSat       NullableBool `json:"total_saturated"`
	UsedBytes      NullableUint `json:"used_bytes"`
	UsedSat        NullableBool `json:"used_saturated"`
	AvailBytes     NullableUint `json:"avail_bytes"`
	AvailSat       NullableBool `json:"avail_saturated"`
	InodesUsed     NullableUint `json:"inodes_used"`
	InodesFree     NullableUint `json:"inodes_free"`
	InodesTotal    NullableUint `json:"inodes_total"`
}

// PosixDirectory is the directory listing summary. Its disclosure sentence
// is always present: the listing never includes unlinked-but-open files.
type PosixDirectory struct {
	Known      bool         `json:"known"`
	Reason     string       `json:"reason"`
	Files      NullableUint `json:"files"`
	Symlinks   NullableUint `json:"symlinks"`
	Dirs       NullableUint `json:"directories"`
	Other      NullableUint `json:"other"`
	Bytes      NullableUint `json:"bytes"`
	BytesSat   NullableBool `json:"bytes_saturated"`
	Disclosure string       `json:"disclosure"`
}

// FilesSection is the file-level inode ledger of the measured directory.
type FilesSection struct {
	DevShm             string          `json:"devshm"`
	PageSizeBytes      NullableUint    `json:"page_size_bytes"`
	PagesKnown         bool            `json:"pages_known"`
	EntriesKnown       bool            `json:"entries_known"`
	EntriesReason      string          `json:"entries_reason"`
	ScanIncomplete     bool            `json:"scan_incomplete"`
	Scan               FileScanJSON    `json:"scan"`
	Named              *FileTally      `json:"named"` // null when the directory listing is unknown
	Unlinked           FileTally       `json:"unlinked"`
	UnlinkedLowerBound bool            `json:"unlinked_lower_bound"` // true when scan_incomplete
	Total              *FileTally      `json:"total"`                // null when the directory listing is unknown
	Files              []FileJSON      `json:"files"`                // every observed file, in report order (>= the text top 10)
	UnknownUIDCount    int             `json:"unknown_uid_count"`
	UnknownSizeCount   int             `json:"unknown_size_count"`
	ByUID              []FilesUIDRow   `json:"by_uid"`
	Unaccounted        UnaccountedJSON `json:"unaccounted"`
}

// FileScanJSON is the raw fd/maps scan tally.
type FileScanJSON struct {
	ProcessesScanned int           `json:"processes_scanned"`
	ProcessesSeen    int           `json:"processes_seen"`
	FDsExamined      int           `json:"fds_examined"`
	DevShmFDLinks    int           `json:"devshm_fd_links"`
	DevShmMappings   int           `json:"devshm_mappings"`
	Gaps             []FileScanGap `json:"gaps"`
	VanishedChurn    int           `json:"vanished_churn"`
	BudgetHit        string        `json:"budget_hit"`
}

// FileScanGap is one read failure during the file scan.
type FileScanGap struct {
	PID    int    `json:"pid"`
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
}

// FileTally aggregates count, apparent file bytes and page upper bound.
type FileTally struct {
	Files             int          `json:"files"`
	Bytes             uint64       `json:"bytes"`
	BytesSat          bool         `json:"bytes_saturated"`
	PageUpperBound    NullableUint `json:"page_upper_bound_bytes"`
	PageUpperBoundSat NullableBool `json:"page_upper_bound_saturated"`
}

// FileJSON is one inode in the ledger: identity is (dev, inode).
type FileJSON struct {
	Dev               uint64         `json:"dev"`
	Inode             uint64         `json:"inode"`
	Named             bool           `json:"named"` // false = unlinked-but-open
	Path              string         `json:"path"`
	UID               NullableUint   `json:"uid"`
	SizeBytes         NullableUint   `json:"size_bytes"`
	Nlink             NullableUint   `json:"nlink"`
	Hardlink          bool           `json:"hardlink"`
	PageUpperBound    NullableUint   `json:"page_upper_bound_bytes"`
	PageUpperBoundSat NullableBool   `json:"page_upper_bound_saturated"`
	Instances         []FileInstance `json:"instances"`
	Holders           []int          `json:"holders"` // distinct pids, ascending
}

// FileInstance is one observed reference to a file: an open descriptor or a
// mapping. FD is null for a mapping, which is not a descriptor.
type FileInstance struct {
	PID  int          `json:"pid"`
	Kind InstanceKind `json:"kind"`
	FD   NullableUint `json:"fd"`
}

// FilesUIDRow is the file ledger grouped by owner uid.
type FilesUIDRow struct {
	UID               uint32       `json:"uid"`
	Files             int          `json:"files"`
	Named             int          `json:"named"`
	Unlinked          int          `json:"unlinked"`
	Bytes             uint64       `json:"bytes"`
	BytesSat          bool         `json:"bytes_saturated"`
	PageUpperBound    NullableUint `json:"page_upper_bound_bytes"`
	PageUpperBoundSat NullableBool `json:"page_upper_bound_saturated"`
}

// UnaccountedJSON is statfs used minus the page upper bound: directories,
// metadata and kernel overhead are not in the file ledger, and an
// "exceeds" contradiction is reported, not hidden.
type UnaccountedJSON struct {
	Known               bool         `json:"known"`
	Reason              string       `json:"reason"`
	StatFSUsedBytes     NullableUint `json:"statfs_used_bytes"`
	StatFSUsedSat       NullableBool `json:"statfs_used_saturated"`
	PageUpperBoundBytes NullableUint `json:"page_upper_bound_bytes"`
	PageUpperBoundSat   NullableBool `json:"page_upper_bound_saturated"`
	UnaccountedBytes    NullableUint `json:"unaccounted_bytes"`
	Exceeds             NullableBool `json:"exceeds"`
	ExceedsByBytes      NullableUint `json:"exceeds_by_bytes"`
}

// WantSection is the -want answer for both ledgers, kept apart. The whole
// field is null when -want was not given.
type WantSection struct {
	Bytes uint64      `json:"bytes"`
	SysV  VerdictJSON `json:"sysv"`
	Posix VerdictJSON `json:"posix"`
	Probe *ProbeJSON  `json:"probe"` // null when -probe was not given
}

// VerdictJSON is one ledger's verdict: state plus the reasons behind it.
// Summary is non-empty only when the state is fits; Reasons is [] when fits
// and non-empty when blocked or unknown.
type VerdictJSON struct {
	State   VerdictState `json:"state"`
	Summary string       `json:"summary"`
	Note    string       `json:"note"`
	Reasons []ReasonJSON `json:"reasons"`
}

// ReasonJSON is one fact behind a blocked or unknown verdict. shortfall is
// null when the reason carries no shortfall (an unknown reason, or a refusal
// that reports no number).
type ReasonJSON struct {
	Code      ReasonCode   `json:"code"`
	Shortfall NullableUint `json:"shortfall"`
	Text      string       `json:"text"`
}

// ProbeJSON is the -probe evidence for both ledgers.
type ProbeJSON struct {
	SysV  ProbeOutcomeJSON `json:"sysv"`
	Posix ProbeOutcomeJSON `json:"posix"`
}

// ProbeOutcomeJSON is one probe attempt: the evidence value, what the
// verdict was before the probe, and what the attempt did and changed.
type ProbeOutcomeJSON struct {
	Evidence      ProbeEvidence `json:"evidence"`
	VerdictBefore VerdictState  `json:"verdict_before"`
	Action        string        `json:"action"`
	Detail        string        `json:"detail"`
	Effect        string        `json:"effect"`
	Problem       string        `json:"problem"` // "" when cleanup and verification were clean
}
