package limits

import (
	"fmt"
	"strings"
)

// Sem is the kernel.sem group: four numbers in one sysctl file,
// "SEMMSL SEMMNS SEMOPM SEMMNI". It is a group because the kernel prints all
// four in one line: a line that is short or holds a non-number makes all four
// unknown, never "the first few are fine".
type Sem struct {
	Known         bool
	MaxSemsPerSet uint64 // SEMMSL — max semaphores in one set
	MaxSems       uint64 // SEMMNS — max semaphores in this IPC namespace
	MaxOpsPerCall uint64 // SEMOPM — max operations in one semop call
	MaxSets       uint64 // SEMMNI — max semaphore sets in this IPC namespace
	Reason        string // why unknown; never empty when Known is false
}

// ParseKernelSem parses the body of /proc/sys/kernel/sem: exactly four plain
// decimal numbers separated by whitespace (the kernel uses tabs). Any other
// count, a sign, a unit or an overflow fails the whole group.
func ParseKernelSem(text string) (Sem, error) {
	fields := strings.Fields(text)
	if len(fields) != 4 {
		return Sem{}, fmt.Errorf("kernel.sem: %d numbers, want 4 (SEMMSL SEMMNS SEMOPM SEMMNI)", len(fields))
	}
	names := [4]string{"SEMMSL", "SEMMNS", "SEMOPM", "SEMMNI"}
	var v [4]uint64
	for i, f := range fields {
		n, err := ParseUint(f)
		if err != nil {
			return Sem{}, fmt.Errorf("kernel.sem %s: %v", names[i], err)
		}
		v[i] = n
	}
	return Sem{Known: true, MaxSemsPerSet: v[0], MaxSems: v[1], MaxOpsPerCall: v[2], MaxSets: v[3]}, nil
}

// FromKernelSem turns the result of reading the kernel.sem file into a Sem.
// A read error keeps the OS error text (which names the path); a parse error
// is prefixed with source when one is given.
func FromKernelSem(data []byte, readErr error, source string) Sem {
	if readErr != nil {
		return Sem{Reason: readErr.Error()}
	}
	s, err := ParseKernelSem(string(data))
	if err != nil {
		reason := err.Error()
		if source != "" {
			reason = source + ": " + reason
		}
		return Sem{Reason: reason}
	}
	return s
}

// Msg holds the three independent message-queue sysctls. Each is its own
// Quantity: an unreadable msgmni must not turn msgmax or msgmnb into zero.
type Msg struct {
	MaxQueues     Quantity // kernel.msgmni — max queues in this IPC namespace
	MaxMsgBytes   Quantity // kernel.msgmax — max bytes in one message
	MaxQueueBytes Quantity // kernel.msgmnb — max bytes in one queue
}
