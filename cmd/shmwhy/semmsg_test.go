package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testSemHeader = "       key      semid perms      nsems   uid   gid  cuid  cgid      otime      ctime"
const testMsgHeader = "       key      msqid perms      cbytes       qnum lspid lrpid   uid   gid  cuid  cgid      stime      rtime      ctime"

func testSemRow(key, semid, perms, nsems, uid string) string {
	return strings.Join([]string{key, semid, perms, nsems, uid, uid, uid, uid, "100", "100"}, "  ")
}

func testMsgRow(key, msqid, perms, cbytes, qnum, uid string) string {
	return strings.Join([]string{key, msqid, perms, cbytes, qnum, "10", "11", uid, uid, uid, uid, "100", "0", "100"}, "  ")
}

func runOut(t *testing.T, f fixture, extra ...string) (string, int) {
	t.Helper()
	var out, errBuf bytes.Buffer
	args := append(f.args(), extra...)
	code := run(args, &out, &errBuf)
	return out.String(), code
}

// byLines returns the four-space indented lines of a section (the by-uid
// header and rows) with runs of whitespace collapsed to one space.
func byLines(section string) []string {
	var out []string
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "    ") {
			out = append(out, strings.Join(strings.Fields(line), " "))
		}
	}
	return out
}

func TestRunEmptySemMsgSectionsArePrintedInPlace(t *testing.T) {
	f := newFixture(t)
	o, code := runOut(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, o)
	}
	for _, want := range []string{
		"segments 3, attached 2",
		"sem (System V semaphores, this IPC namespace; separate from the shm ledger and never judged by -want)\n" +
			"limits (kernel.sem: SEMMSL SEMMNS SEMOPM SEMMNI)\n" +
			"  SEMMSL 32000 (max semaphores per set), SEMMNS 1024000000 (max semaphores in this IPC namespace), SEMOPM 500 (max operations per semop call), SEMMNI 32000 (max semaphore sets)\n" +
			"table\n  no System V semaphore sets in this IPC namespace\n",
		"msg (System V message queues, this IPC namespace; separate from the shm ledger and never judged by -want)\n" +
			"limits\n" +
			"  msgmni 32000 queues (max queues in this IPC namespace)\n" +
			"  msgmax 8192 bytes (max bytes in one message)\n" +
			"  msgmnb 16384 bytes (max bytes in one queue)\n" +
			"table\n  no System V message queues in this IPC namespace\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// Section order is fixed: maps, then sem, then msg, then the POSIX ledger.
	mapsAt := strings.Index(o, "\nmaps\n")
	semAt := strings.Index(o, "\nsem (")
	msgAt := strings.Index(o, "\nmsg (")
	posixAt := strings.Index(o, "\nposix shared memory (")
	if mapsAt < 0 || semAt < 0 || msgAt < 0 || posixAt < 0 {
		t.Fatalf("missing one of the section headers: maps=%d sem=%d msg=%d posix=%d\n%s", mapsAt, semAt, msgAt, posixAt, o)
	}
	if !(mapsAt < semAt && semAt < msgAt && msgAt < posixAt) {
		t.Errorf("section order = maps %d, sem %d, msg %d, posix %d; want maps < sem < msg < posix", mapsAt, semAt, msgAt, posixAt)
	}
	if strings.Contains(o, "incomplete") {
		t.Errorf("complete sem/msg sections must not make the report incomplete:\n%s", o)
	}
	// Reverse: an empty table must not print a table header or a 0 count
	// dressed up as an observed one.
	for _, forbid := range []string{"semid", "msqid", "sets 0", "queues 0", "0 semaphores", "0 queued bytes"} {
		if strings.Contains(o, forbid) {
			t.Errorf("empty sem/msg tables must not print %q\n--- output ---\n%s", forbid, o)
		}
	}
}

func TestRunSemMsgRowsAndByUID(t *testing.T) {
	f := newFixture(t)
	semTable := strings.Join([]string{
		testSemHeader,
		testSemRow("305419896", "2", "600", "2", "1000"),
		testSemRow("0", "0", "644", "1", "0"),
		testSemRow("0", "1", "600", "4", "0"),
	}, "\n") + "\n"
	msgTable := strings.Join([]string{
		testMsgHeader,
		testMsgRow("305419896", "1", "600", "5", "1", "1000"),
		testMsgRow("0", "0", "600", "100", "2", "0"),
	}, "\n") + "\n"
	writeFile(t, filepath.Join(f.proc, "sysvipc", "sem"), semTable)
	writeFile(t, filepath.Join(f.proc, "sysvipc", "msg"), msgTable)

	o, code := runOut(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, o)
	}
	semSec := between(t, o, "sem (", "msg (")
	msgSec := between(t, o, "msg (", "posix shared memory (")
	for _, want := range []string{
		"  sets 3, semaphores 7\n",
	} {
		if !strings.Contains(semSec, want) {
			t.Errorf("sem section missing %q\n--- section ---\n%s", want, semSec)
		}
	}
	// Rows are printed in semid order with the documented columns.
	mustMatch(t, semSec, `(?m)^\s*semid\s+key\s+perms\s+nsems\s+uid\s+gid$`)
	mustMatch(t, semSec, `(?m)^\s*0\s+0x00000000\s+0644\s+1\s+0\s+0$`)
	mustMatch(t, semSec, `(?m)^\s*1\s+0x00000000\s+0600\s+4\s+0\s+0$`)
	mustMatch(t, semSec, `(?m)^\s*2\s+0x12345678\s+0600\s+2\s+1000\s+1000$`)
	// by uid: sets desc then semaphores desc then uid asc. uid 0 has 2 sets
	// and 5 semaphores; uid 1000 has 1 set and 2 semaphores.
	if got := byLines(semSec); len(got) != 3 || got[0] != "uid sets semaphores" || got[1] != "0 2 5" || got[2] != "1000 1 2" {
		t.Errorf("sem by uid lines = %q, want header/0 2 5/1000 1 2\n--- section ---\n%s", got, semSec)
	}

	for _, want := range []string{
		"  queues 2, queued bytes 105\n",
	} {
		if !strings.Contains(msgSec, want) {
			t.Errorf("msg section missing %q\n--- section ---\n%s", want, msgSec)
		}
	}
	mustMatch(t, msgSec, `(?m)^\s*msqid\s+key\s+perms\s+cbytes\s+qnum\s+uid\s+gid$`)
	mustMatch(t, msgSec, `(?m)^\s*0\s+0x00000000\s+0600\s+100\s+2\s+0\s+0$`)
	mustMatch(t, msgSec, `(?m)^\s*1\s+0x12345678\s+0600\s+5\s+1\s+1000\s+1000$`)
	// by uid: bytes desc, so uid 0 (100 bytes) precedes uid 1000 (5 bytes).
	if got := byLines(msgSec); len(got) != 3 || got[0] != "uid queues cbytes" || got[1] != "0 1 100" || got[2] != "1000 1 5" {
		t.Errorf("msg by uid lines = %q, want header/0 1 100/1000 1 5\n--- section ---\n%s", got, msgSec)
	}
	// Reverse: no shm table row leaked into the sem/msg tables and the sem
	// totals never show up in shm totals.
	if strings.Contains(semSec, "shmid") || strings.Contains(msgSec, "shmid") {
		t.Errorf("sem/msg sections must not print a shm header:\n%s\n%s", semSec, msgSec)
	}
	if !strings.Contains(o, "  bytes 24576 total, 8192 attached\n") {
		t.Errorf("shm totals changed:\n%s", o)
	}
}

// between returns the slice of out from the header that starts with from up
// to (not including) the next section header that starts with to.
func between(t *testing.T, out, from, to string) string {
	t.Helper()
	i := strings.Index(out, "\n"+from)
	if i < 0 {
		t.Fatalf("missing header %q\n--- output ---\n%s", from, out)
	}
	rest := out[i+1+len(from):]
	j := strings.Index(rest, "\n"+to)
	if j < 0 {
		t.Fatalf("missing header %q after %q\n--- output ---\n%s", to, from, out)
	}
	return rest[:j]
}

func TestRunSemTableMalformedIsUnknownNotZero(t *testing.T) {
	f := newFixture(t)
	// A header that drifted: every column would land in the wrong field.
	writeFile(t, filepath.Join(f.proc, "sysvipc", "sem"),
		strings.Replace(testSemHeader, "nsems", "sems", 1)+"\n"+testSemRow("1", "0", "600", "1", "0")+"\n")
	writeFile(t, filepath.Join(f.proc, "sysvipc", "msg"), testMsgHeader+"\n"+testMsgRow("2", "0", "600", "10", "1", "0")+"\n")

	o, code := runOut(t, f)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 (unknown sem table);\n%s", code, o)
	}
	semSec := between(t, o, "sem (", "msg (")
	for _, want := range []string{
		"table\n  unknown: ",
		filepath.Join(f.proc, "sysvipc", "sem") + ": line 1:",
		`header column 4 is "sems", want "nsems"`,
		"(no semaphore set is counted or listed)",
	} {
		if !strings.Contains(semSec, want) {
			t.Errorf("sem section missing %q\n--- section ---\n%s", want, semSec)
		}
	}
	if !strings.Contains(o, "incomplete\n  - sem table: "+filepath.Join(f.proc, "sysvipc", "sem")+": line 1:") {
		t.Errorf("problem must name the sem table source:\n%s", o)
	}
	// Reverse assertions: an unknown sem table is never printed as an empty
	// one, and never prints a table.
	for _, forbid := range []string{"no System V semaphore sets", "sets 0", "semid", "shmid"} {
		if strings.Contains(semSec, forbid) {
			t.Errorf("unknown sem table output must not contain %q\n--- section ---\n%s", forbid, semSec)
		}
	}
	// The readable msg family must still be shown in full.
	msgSec := between(t, o, "msg (", "posix shared memory (")
	if !strings.Contains(msgSec, "  queues 1, queued bytes 10\n") {
		t.Errorf("msg section should stay known when sem is unknown:\n%s", msgSec)
	}
	if strings.Contains(o, "msg table:") {
		t.Errorf("sem failure must not add a msg table problem:\n%s", o)
	}
}

func TestRunMsgTableMalformedIsUnknownNotZero(t *testing.T) {
	f := newFixture(t)
	semTable := testSemHeader + "\n" + testSemRow("1", "0", "600", "1", "0") + "\n"
	writeFile(t, filepath.Join(f.proc, "sysvipc", "sem"), semTable)
	// One good row followed by a ragged row: the whole table is unknown, and
	// the good row must not be shown as if the table were complete.
	writeFile(t, filepath.Join(f.proc, "sysvipc", "msg"),
		testMsgHeader+"\n"+testMsgRow("2", "0", "600", "10", "1", "0")+"\n"+"2 1 600 10\n")

	o, code := runOut(t, f)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 (unknown msg table);\n%s", code, o)
	}
	msgSec := between(t, o, "msg (", "posix shared memory (")
	for _, want := range []string{
		"table\n  unknown: ",
		filepath.Join(f.proc, "sysvipc", "msg") + ": line 3: 4 fields, want 14",
		"(no message queue is counted or listed)",
	} {
		if !strings.Contains(msgSec, want) {
			t.Errorf("msg section missing %q\n--- section ---\n%s", want, msgSec)
		}
	}
	if !strings.Contains(o, "incomplete\n  - msg table: "+filepath.Join(f.proc, "sysvipc", "msg")+": line 3:") {
		t.Errorf("problem must name the msg table source:\n%s", o)
	}
	for _, forbid := range []string{"no System V message queues", "queues 0", "msqid", "0x00000000"} {
		if strings.Contains(msgSec, forbid) {
			t.Errorf("unknown msg table output must not contain %q\n--- section ---\n%s", forbid, msgSec)
		}
	}
	if !strings.Contains(between(t, o, "sem (", "msg ("), "  sets 1, semaphores 1\n") {
		t.Errorf("sem section should stay known when msg is unknown:\n%s", o)
	}
}

func TestRunSemUnreadableTableIsUnknownNotZero(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.proc, "sysvipc", "sem")); err != nil {
		t.Fatal(err)
	}
	o, code := runOut(t, f)
	if code != 3 {
		t.Fatalf("exit = %d, want 3;\n%s", code, o)
	}
	semSec := between(t, o, "sem (", "msg (")
	if !strings.Contains(semSec, "table\n  unknown: open "+filepath.Join(f.proc, "sysvipc", "sem")) {
		t.Errorf("unreadable sem table must print unknown with the path:\n%s", semSec)
	}
	for _, forbid := range []string{"no System V semaphore sets", "sets 0", "semid"} {
		if strings.Contains(semSec, forbid) {
			t.Errorf("unreadable sem table must not claim %q\n--- section ---\n%s", forbid, semSec)
		}
	}
	if !strings.Contains(o, "  - sem table: open "+filepath.Join(f.proc, "sysvipc", "sem")) {
		t.Errorf("problem must name the unreadable sem table:\n%s", o)
	}
}

func TestRunSemLimitsUnreadableIsUnknownAndIncomplete(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.sys, "kernel", "sem")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.proc, "sysvipc", "sem"), testSemHeader+"\n"+testSemRow("1", "0", "600", "2", "7")+"\n")
	o, code := runOut(t, f)
	if code != 3 {
		t.Fatalf("exit = %d, want 3;\n%s", code, o)
	}
	semSec := between(t, o, "sem (", "msg (")
	if !strings.Contains(semSec, "limits (kernel.sem: SEMMSL SEMMNS SEMOPM SEMMNI)\n  unknown: open "+filepath.Join(f.sys, "kernel", "sem")) {
		t.Errorf("unreadable kernel.sem must print unknown with the path:\n%s", semSec)
	}
	// Reverse: unknown limits must not print zero limits, and must not invent
	// any of the four numbers; the table below stays intact.
	for _, forbid := range []string{"SEMMSL 0", "SEMMNS 0", "SEMOPM 0", "SEMMNI 0"} {
		if strings.Contains(semSec, forbid) {
			t.Errorf("unknown kernel.sem must not print %q\n--- section ---\n%s", forbid, semSec)
		}
	}
	if !strings.Contains(semSec, "  sets 1, semaphores 2\n") {
		t.Errorf("readable sem table must survive unknown limits:\n%s", semSec)
	}
	if !strings.Contains(o, "incomplete\n  - sem limits (kernel.sem): open "+filepath.Join(f.sys, "kernel", "sem")) {
		t.Errorf("problem must name kernel.sem:\n%s", o)
	}
}

func TestRunSemLimitsMalformedIsUnknownWholeGroup(t *testing.T) {
	f := newFixture(t)
	// Three numbers, not four: the whole group is unknown, not the first
	// three accepted and the last defaulted.
	writeFile(t, filepath.Join(f.sys, "kernel", "sem"), "32000\t1024000000\t500\n")
	o, code := runOut(t, f)
	if code != 3 {
		t.Fatalf("exit = %d, want 3;\n%s", code, o)
	}
	semSec := between(t, o, "sem (", "msg (")
	if !strings.Contains(semSec, "  unknown: "+filepath.Join(f.sys, "kernel", "sem")+": kernel.sem: 3 numbers, want 4") {
		t.Errorf("malformed kernel.sem must print unknown with source and count:\n%s", semSec)
	}
	if regexp.MustCompile(`(?m)^  SEMMSL `).MatchString(semSec) {
		t.Errorf("malformed kernel.sem must not print any of the four limits:\n%s", semSec)
	}
	if !strings.Contains(o, "  - sem limits (kernel.sem): "+filepath.Join(f.sys, "kernel", "sem")) {
		t.Errorf("problem must name the malformed kernel.sem:\n%s", o)
	}
}

func TestRunMsgLimitsAreIndependent(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.sys, "kernel", "msgmax")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.sys, "kernel", "msgmnb"), "not-a-number\n")
	o, code := runOut(t, f)
	if code != 3 {
		t.Fatalf("exit = %d, want 3;\n%s", code, o)
	}
	msgSec := between(t, o, "msg (", "posix shared memory (")
	for _, want := range []string{
		"  msgmni 32000 queues (max queues in this IPC namespace)\n",
		"  msgmax unknown: open " + filepath.Join(f.sys, "kernel", "msgmax"),
		"  msgmnb unknown: " + filepath.Join(f.sys, "kernel", "msgmnb") + ": \"not-a-number\" is not a decimal number\n",
	} {
		if !strings.Contains(msgSec, want) {
			t.Errorf("msg limits missing %q\n--- section ---\n%s", want, msgSec)
		}
	}
	// Reverse: an unreadable msgmax must not zero msgmnb or msgmni, and the
	// problem list names each failing sysctl separately, in fixed order.
	for _, forbid := range []string{"msgmax 0", "msgmnb 0", "msgmni 0"} {
		if strings.Contains(msgSec, forbid) {
			t.Errorf("unknown msg limit must not print %q\n--- section ---\n%s", forbid, msgSec)
		}
	}
	inc := o[strings.Index(o, "incomplete\n"):]
	msgmni := strings.Index(inc, "  - msg msgmni: ")
	msgmax := strings.Index(inc, "  - msg msgmax: ")
	msgmnb := strings.Index(inc, "  - msg msgmnb: ")
	if msgmni >= 0 || msgmax < 0 || msgmnb < 0 || msgmax > msgmnb {
		t.Errorf("incomplete list wrong (msgmni=%d msgmax=%d msgmnb=%d):\n%s", msgmni, msgmax, msgmnb, inc)
	}
	// Reverse: empty msg table is still reported as an empty known table.
	if !strings.Contains(msgSec, "  no System V message queues in this IPC namespace") {
		t.Errorf("msg table should stay known:\n%s", msgSec)
	}
}

// shmPrefix returns everything before the sem section: the shm limits,
// environment, ledger and maps blocks.
func shmPrefix(out string) string {
	i := strings.Index(out, "\nsem (")
	if i < 0 {
		return out
	}
	return out[:i]
}

func TestRunSemMsgFailuresNeverChangeShmOrWantVerdict(t *testing.T) {
	// One fixture, measured twice: first all-readable with huge SysV ceilings
	// and a known environment (so -want gives a fits verdict, exit 0), then
	// with sem/msg broken in four ways. Using the same tree keeps every path
	// in the shm blocks identical, so any difference is a real dependency.
	f := newFixture(t)
	hugeSysV(t, f)
	addKnownEnvironment(t, f)
	baseOut, baseCode := runWant(t, f, 1000)
	if baseCode != 0 {
		t.Fatalf("baseline exit = %d, want 0\n%s", baseCode, baseOut)
	}

	writeFile(t, filepath.Join(f.sys, "kernel", "sem"), "1 2 3\n")
	if err := os.Remove(filepath.Join(f.sys, "kernel", "msgmax")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.proc, "sysvipc", "sem"), "garbage\n")
	writeFile(t, filepath.Join(f.proc, "sysvipc", "msg"), testMsgHeader+"\nnot a row\n")
	brokenOut, brokenCode := runWant(t, f, 1000)
	if brokenCode != 3 {
		t.Fatalf("broken sem/msg exit = %d, want 3 (incomplete)\n%s", brokenCode, brokenOut)
	}

	if got, want := shmPrefix(brokenOut), shmPrefix(baseOut); got != want {
		t.Errorf("sem/msg failures changed the shm blocks\n--- base ---\n%s\n--- broken ---\n%s", want, got)
	}
	sysvBase := lineByPrefix(t, baseOut, "  sysv: ")
	sysvBroken := lineByPrefix(t, brokenOut, "  sysv: ")
	if sysvBroken != sysvBase {
		t.Errorf("sem/msg failures changed the sysv verdict line:\nbase:   %q\nbroken: %q", sysvBase, sysvBroken)
	}
	if !strings.HasPrefix(sysvBroken, "  sysv: fits: ") {
		t.Errorf("broken sem/msg must not change sysv out of fits: %q", sysvBroken)
	}
	if strings.Contains(brokenOut, "sem probe") || strings.Contains(brokenOut, "msg probe") {
		t.Errorf("sem/msg must not grow evidence lines:\n%s", brokenOut)
	}
}

func TestRunSemMsgNoEvidenceLinesWithoutFlag(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.proc, "sysvipc", "sem"), testSemHeader+"\n"+testSemRow("1", "0", "600", "1", "0")+"\n")
	writeFile(t, filepath.Join(f.proc, "sysvipc", "msg"), testMsgHeader+"\n"+testMsgRow("2", "0", "600", "10", "1", "0")+"\n")
	o, code := runOut(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, o)
	}
	// Evidence lines belong to -probe and must not appear when the flag is
	// absent. (The fixture path contains the test name, so only the report
	// body is checked for the bare word.)
	if i := strings.Index(o, "environment ("); i > 0 && strings.Contains(strings.ToLower(o[:i]), "probe") {
		t.Errorf("report header must not mention probe:\n%s", o)
	}
	for _, forbidden := range []string{" probe:", "sem probe", "msg probe"} {
		if strings.Contains(o, forbidden) {
			t.Errorf("report without -probe must not contain %q:\n%s", forbidden, o)
		}
	}
	if strings.Contains(o, "want ") {
		t.Errorf("report without -want must not contain a want section:\n%s", o)
	}
}
