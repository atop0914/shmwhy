//go:build !linux

package procfs

// ProbeSysV is only implemented on Linux: the probe is a real shmget on the
// running kernel. Other systems report no evidence explicitly instead of
// pretending a grant or a refusal.
func ProbeSysV(_ Reader, _ uint64) ProbeAttempt {
	return ProbeAttempt{
		Action: "System V probe",
		Why:    "probing the kernel is only implemented on Linux",
	}
}

// ProbePosix is only implemented on Linux for the same reason; it reports no
// evidence explicitly rather than an empty success.
func ProbePosix(_ string) ProbeAttempt {
	return ProbeAttempt{
		Action: "/dev/shm probe",
		Why:    "probing the kernel is only implemented on Linux",
	}
}
