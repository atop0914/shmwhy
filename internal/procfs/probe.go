package procfs

// ProbeAttempt is the raw observation of one opt-in probe attempt, produced
// by the OS layer (probe_linux.go / probe_other.go). It records what was
// really attempted and what the kernel or filesystem answered; whether that
// is granted / refused / no-evidence, and whether a verdict may change, is
// decided by the pure package internal/probe.
type ProbeAttempt struct {
	// Supported is false where probing is not implemented on this platform.
	// Why then explains that; no syscall was attempted and Allocated stays
	// false.
	Supported bool
	Why       string
	// Allocated reports that the temporary object was really allocated (and,
	// when Problem is empty and Err is nil, cleaned up and verified).
	Allocated bool
	// Err is the allocation, creation or write error when Allocated is false.
	Err error
	// Action describes what was attempted or, on a verified allocation,
	// what was really done (e.g. "created and removed a System V segment of
	// 4096 bytes (shmid 5)").
	Action string
	// Detail is the extra observation of a verified allocation (for example
	// that the probe object is not listed after cleanup).
	Detail string
	// Problem is a cleanup or verification failure; empty when cleanup was
	// verified. A non-empty Problem makes the whole probe no-evidence in
	// internal/probe and becomes an incomplete-report problem (exit 3).
	Problem string
}
