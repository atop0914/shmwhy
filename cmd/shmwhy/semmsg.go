package main

import (
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/semmsg"
	"github.com/atop0914/shmwhy/internal/sysvipc"
)

// measureSemMsg reads the two non-shared-memory System V families. Every
// reading keeps its own error so one unreadable table or sysctl never turns
// another into a zero claim.
func measureSemMsg(r procfs.Reader) semmsg.Report {
	semTable, semTableErr := r.SemTable()
	msgTable, msgTableErr := r.MsgTable()
	semData, semErr := r.Sysctl("sem")
	msgmni, msgmniErr := r.Sysctl("msgmni")
	msgmax, msgmaxErr := r.Sysctl("msgmax")
	msgmnb, msgmnbErr := r.Sysctl("msgmnb")
	return semmsg.Build(semmsg.Input{
		Proc:        r.Proc,
		SemTable:    semTable,
		SemTableErr: semTableErr,
		SemLimits:   limits.FromKernelSem(semData, semErr, r.SysctlPath("sem")),
		MsgTable:    msgTable,
		MsgTableErr: msgTableErr,
		MsgLimits: limits.Msg{
			MaxQueues:     limits.FromBytesAt(msgmni, msgmniErr, r.SysctlPath("msgmni")),
			MaxMsgBytes:   limits.FromBytesAt(msgmax, msgmaxErr, r.SysctlPath("msgmax")),
			MaxQueueBytes: limits.FromBytesAt(msgmnb, msgmnbErr, r.SysctlPath("msgmnb")),
		},
	})
}

// renderSemMsg prints the sem section followed by the msg section. Neither is
// part of the shm ledger or of a -want verdict; they sit between maps and the
// POSIX ledger so the System V families stay together.
func renderSemMsg(e *errWriter, r semmsg.Report) {
	renderSem(e, r.Sem)
	renderMsg(e, r.Msg)
}

func renderSem(e *errWriter, r semmsg.SemReport) {
	e.str("sem (System V semaphores, this IPC namespace; separate from the shm ledger and never judged by -want)\n")
	e.str("limits (kernel.sem: SEMMSL SEMMNS SEMOPM SEMMNI)\n")
	if !r.Limits.Known {
		e.printf("  unknown: %s\n", r.Limits.Reason)
	} else {
		l := r.Limits
		e.printf("  SEMMSL %d (max semaphores per set), SEMMNS %d (max semaphores in this IPC namespace), SEMOPM %d (max operations per semop call), SEMMNI %d (max semaphore sets)\n",
			l.MaxSemsPerSet, l.MaxSems, l.MaxOpsPerCall, l.MaxSets)
	}
	if !r.Known {
		e.printf("table\n  unknown: %s\n  (no semaphore set is counted or listed)\n", r.Reason)
		return
	}
	if r.Sets == 0 {
		e.str("table\n  no System V semaphore sets in this IPC namespace\n")
		return
	}
	e.printf("table\n  sets %d, semaphores %d%s\n", r.Sets, r.Sems, satNote(r.SemsSat))
	table, err := renderSemTable(r.Rows)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(table)
	uidTable, err := renderSemUIDTable(r.ByUID)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(uidTable)
}

func renderSemTable(rows []sysvipc.Sem) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	// otime and ctime are parsed and kept on each row but left out of this
	// table; README names what is omitted.
	if _, err := fmt.Fprintln(tw, "  semid\tkey\tperms\tnsems\tuid\tgid"); err != nil {
		return "", err
	}
	for _, s := range rows {
		if _, err := fmt.Fprintf(tw, "  %d\t0x%08x\t%04o\t%d\t%d\t%d\n",
			s.SemID, s.Key, s.Mode, s.NSems, s.UID, s.GID); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func renderSemUIDTable(rows []semmsg.SemUIDRow) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "  by uid"); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintln(tw, "    uid\tsets\tsemaphores"); err != nil {
		return "", err
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(tw, "    %d\t%d\t%s\n", r.UID, r.Sets, satNum(r.Sems, r.SemsSat)); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func renderMsg(e *errWriter, r semmsg.MsgReport) {
	e.str("msg (System V message queues, this IPC namespace; separate from the shm ledger and never judged by -want)\n")
	e.str("limits\n")
	writeQ := func(label, unit string, q limits.Quantity, what string) {
		if !q.Known {
			e.printf("  %s unknown: %s\n", label, q.Reason)
			return
		}
		e.printf("  %s %d %s (%s)\n", label, q.Value, unit, what)
	}
	writeQ("msgmni", "queues", r.Limits.MaxQueues, "max queues in this IPC namespace")
	writeQ("msgmax", "bytes", r.Limits.MaxMsgBytes, "max bytes in one message")
	writeQ("msgmnb", "bytes", r.Limits.MaxQueueBytes, "max bytes in one queue")
	if !r.Known {
		e.printf("table\n  unknown: %s\n  (no message queue is counted or listed)\n", r.Reason)
		return
	}
	if r.Queues == 0 {
		e.str("table\n  no System V message queues in this IPC namespace\n")
		return
	}
	e.printf("table\n  queues %d, queued bytes %d%s\n", r.Queues, r.CBytes, satNote(r.CBytesSat))
	table, err := renderMsgTable(r.Rows)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(table)
	uidTable, err := renderMsgUIDTable(r.ByUID)
	if err != nil {
		if e.err == nil {
			e.err = err
		}
		return
	}
	e.str(uidTable)
}

func renderMsgTable(rows []sysvipc.Msg) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	// lspid, lrpid, stime, rtime and ctime are parsed and kept on each row but
	// left out of this table; README names what is omitted.
	if _, err := fmt.Fprintln(tw, "  msqid\tkey\tperms\tcbytes\tqnum\tuid\tgid"); err != nil {
		return "", err
	}
	for _, m := range rows {
		if _, err := fmt.Fprintf(tw, "  %d\t0x%08x\t%04o\t%d\t%d\t%d\t%d\n",
			m.MsgID, m.Key, m.Mode, m.CBytes, m.QNum, m.UID, m.GID); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func renderMsgUIDTable(rows []semmsg.MsgUIDRow) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "  by uid"); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintln(tw, "    uid\tqueues\tcbytes"); err != nil {
		return "", err
	}
	for _, r := range rows {
		if _, err := fmt.Fprintf(tw, "    %d\t%d\t%s\n", r.UID, r.Queues, satNum(r.CBytes, r.CBytesSat)); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func satNum(v uint64, sat bool) string {
	if sat {
		return strconv.FormatUint(v, 10) + " (saturated at 2^64-1)"
	}
	return strconv.FormatUint(v, 10)
}
