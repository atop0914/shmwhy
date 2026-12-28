package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testHeader = "       key      shmid perms                  size  cpid  lpid nattch   uid   gid  cuid  cgid      atime      dtime      ctime                   rss                  swap"

func segRow(key, shmid, perms, size, nattch, uid string) string {
	return strings.Join([]string{key, shmid, perms, size, "10", "11", nattch, uid, uid, uid, uid, "100", "0", "100", "0", "0"}, "  ")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

type fixture struct {
	proc   string
	sys    string
	devshm string
}

// mountLine formats one mountinfo line for a mount point.
func mountLine(mountPoint, fstype, source, super string) string {
	return fmt.Sprintf("100 99 0:51 / %s rw,relatime - %s %s %s", mountPoint, fstype, source, super)
}

// newFixture builds a captured procfs/sysctl tree: three segments (named
// attached, removed attached, private unattached) and two readable processes,
// plus a POSIX devshm directory and a mountinfo line naming it as tmpfs.
func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	devshm := filepath.Join(root, "devshm")
	if err := os.MkdirAll(devshm, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(proc, "self", "mountinfo"), mountLine(devshm, "tmpfs", "shm", "rw")+"\n")

	table := strings.Join([]string{
		testHeader,
		segRow("305419896", "0", "600", "4096", "1", "0"),
		segRow("0", "1", "1600", "4096", "1", "0"),
		segRow("0", "2", "600", "16384", "0", "1000"),
	}, "\n") + "\n"
	writeFile(t, filepath.Join(proc, "sysvipc", "shm"), table)
	// Empty but readable sem and msg tables: a complete report needs every
	// family readable, and an empty table is "really none", not unknown.
	writeFile(t, filepath.Join(proc, "sysvipc", "sem"), testSemHeader+"\n")
	writeFile(t, filepath.Join(proc, "sysvipc", "msg"), testMsgHeader+"\n")

	maps100 := strings.Join([]string{
		"74d1-74d2 rw-s 00000000 00:01 0 /SYSV12345678 (deleted)",
		"55aa-55bb r--p 00000000 08:01 1 /bin/sh",
	}, "\n") + "\n"
	maps200 := strings.Join([]string{
		"74d1-74d2 rw-s 00000000 00:01 0 /SYSV12345678 (deleted)",
		"74d2-74d3 rw-s 00000000 00:01 0 /SYSV00000000 (deleted)",
	}, "\n") + "\n"
	writeFile(t, filepath.Join(proc, "100", "maps"), maps100)
	writeFile(t, filepath.Join(proc, "200", "maps"), maps200)
	if err := os.MkdirAll(filepath.Join(proc, "100", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proc, "200", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(sys, "kernel", "shmmax"), "68719476736\n")
	writeFile(t, filepath.Join(sys, "kernel", "shmall"), "268435456\n")
	writeFile(t, filepath.Join(sys, "kernel", "shmmni"), "4096\n")
	// kernel.sem is one line of four tab-separated numbers; the msg limits
	// are three independent files.
	writeFile(t, filepath.Join(sys, "kernel", "sem"), "32000\t1024000000\t500\t32000\n")
	writeFile(t, filepath.Join(sys, "kernel", "msgmni"), "32000\n")
	writeFile(t, filepath.Join(sys, "kernel", "msgmax"), "8192\n")
	writeFile(t, filepath.Join(sys, "kernel", "msgmnb"), "16384\n")

	return fixture{proc: proc, sys: sys, devshm: devshm}
}

func (f fixture) args() []string {
	return []string{"-proc", f.proc, "-sys", f.sys, "-devshm", f.devshm}
}

func mustMatch(t *testing.T, out, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(out) {
		t.Errorf("output does not match %s\n--- output ---\n%s", pattern, out)
	}
}

func TestRunCompleteReport(t *testing.T) {
	f := newFixture(t)
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	o := out.String()

	for _, want := range []string{
		"sysv shared memory (System V IPC, this IPC namespace)\n",
		"limits\n  shmmax  68719476736 bytes\n  shmall  268435456 pages = 1099511627776 bytes\n  shmmni  4096 segments\n",
		"ledger\n  segments 3, attached 2, marked-for-deletion 1, unattached 1\n",
		"  bytes 24576 total, 8192 attached\n",
		"maps\n  processes: 2 seen, 2 readable, 0 vanished, 0 unreadable\n",
		"  private-key mappings: 1 in pid 200 (all named /SYSV00000000; cannot be tied to one shmid)\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}

	mustMatch(t, o, `(?m)^\s*0\s+0x12345678\s+4096\s+1\s+0600\s+attached\s+pid 100, pid 200$`)
	mustMatch(t, o, `(?m)^\s*1\s+0x00000000\s+4096\s+1\s+1600\s+marked-for-deletion\s+not attributable \(removed, key 0\)$`)
	mustMatch(t, o, `(?m)^\s*2\s+0x00000000\s+16384\s+0\s+0600\s+unattached\s+not attributable \(private, key 0\)$`)
	mustMatch(t, o, `(?m)^\s*1000\s+1\s+0\s+16384\s+0$`)
	mustMatch(t, o, `(?m)^\s*0\s+2\s+2\s+8192\s+8192$`)

	if strings.Contains(o, "incomplete") {
		t.Errorf("complete report must not mention incomplete:\n%s", o)
	}
}

func TestRunFlagOrderDoesNotMatter(t *testing.T) {
	f := newFixture(t)
	var a, b, errA, errB bytes.Buffer
	if code := run([]string{"-proc", f.proc, "-sys", f.sys, "-devshm", f.devshm}, &a, &errA); code != 0 {
		t.Fatalf("proc-first exit = %d: %s", code, errA.String())
	}
	if code := run([]string{"-devshm", f.devshm, "-sys", f.sys, "-proc", f.proc}, &b, &errB); code != 0 {
		t.Fatalf("sys-first exit = %d: %s", code, errB.String())
	}
	if a.String() != b.String() {
		// statfs is a live measurement: the host filesystem can change a few
		// blocks between the two runs, so compare everything but the two
		// dynamic capacity lines and the statfs used input repeated in the
		// unaccounted line (the page upper bound in that line stays exact).
		dyn := regexp.MustCompile(`(?m)^  (total \d+ bytes.*|inodes: .*)$`)
		statfsUsed := regexp.MustCompile(`^(  unaccounted: statfs used )\d+( bytes - page upper bound \d+ bytes = )\d+( bytes.*)$`)
		normalize := func(s string) string {
			s = dyn.ReplaceAllString(s, "")
			lines := strings.Split(s, "\n")
			for i, line := range lines {
				if m := statfsUsed.FindStringSubmatch(line); m != nil {
					lines[i] = m[1] + "N" + m[2] + "N" + m[3]
				}
			}
			return strings.Join(lines, "\n")
		}
		if normalize(a.String()) != normalize(b.String()) {
			t.Errorf("flag order changed the report:\n--- proc-first ---\n%s\n--- sys-first ---\n%s", a.String(), b.String())
		}
	}
}

func TestRunTableUnreadableIsUnknownNotZero(t *testing.T) {
	f := newFixture(t)
	if err := os.RemoveAll(filepath.Join(f.proc, "sysvipc")); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3", code)
	}
	o := out.String()
	for _, want := range []string{
		"ledger\n  unknown: open ",
		"(no segment, byte or holder claim is made)",
		"incomplete\n  - shm table: open ",
		"shmmax  68719476736 bytes",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	// Reverse assertions: an unknown table must not read as an empty one.
	for _, forbid := range []string{
		"segments 0",
		"no System V shared-memory segments",
		"bytes 0 total",
	} {
		if strings.Contains(o, forbid) {
			t.Errorf("unknown table output must not contain %q\n--- output ---\n%s", forbid, o)
		}
	}
	if regexp.MustCompile(`(?m)^\s*shmid\s+key\s`).MatchString(o) {
		t.Errorf("unknown table output must not print a segment table:\n%s", o)
	}
}

func TestRunUnreadableLimitIsUnknownAndIncomplete(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.sys, "kernel", "shmall")); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3", code)
	}
	o := out.String()
	for _, want := range []string{
		"shmall  unknown: open ",
		"incomplete\n  - shm shmall: open ",
		"shmmax  68719476736 bytes",
		"segments 3, attached 2",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	if !strings.Contains(o, "no such file or directory") {
		t.Errorf("reason should name the missing file:\n%s", o)
	}
}

func TestRunEmptyTable(t *testing.T) {
	f := newFixture(t)
	// A machine with no segments: the table has only its header and no
	// process maps a /SYSV name.
	writeFile(t, filepath.Join(f.proc, "sysvipc", "shm"), testHeader+"\n")
	writeFile(t, filepath.Join(f.proc, "100", "maps"), "55aa-55bb r--p 00000000 08:01 1 /bin/sh\n")
	writeFile(t, filepath.Join(f.proc, "200", "maps"), "74d1-74d2 rw-p 00000000 00:00 0\n")
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	o := out.String()
	for _, want := range []string{
		"ledger\n  no System V shared-memory segments in this IPC namespace\n",
		"private-key mappings: none",
		"processes: 2 seen, 2 readable, 0 vanished, 0 unreadable",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
	if strings.Contains(o, "shmid") {
		t.Errorf("an empty table must not print a table header:\n%s", o)
	}
}

func TestRunVanishedProcessIsNotAGap(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.proc, "300"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (a process that vanished mid-scan is churn); %s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	if !strings.Contains(o, "processes: 3 seen, 2 readable, 1 vanished, 0 unreadable") {
		t.Errorf("output missing vanished accounting:\n%s", o)
	}
	if strings.Contains(o, "incomplete") {
		t.Errorf("a vanished process must not make the report incomplete:\n%s", o)
	}
}

func TestRunUnreadableMapsIsAGap(t *testing.T) {
	f := newFixture(t)
	// A directory where a file is expected fails with EISDIR, which is a real
	// read failure rather than the ENOENT of a process that exited.
	if err := os.MkdirAll(filepath.Join(f.proc, "300", "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3", code)
	}
	o := out.String()
	for _, want := range []string{
		"processes: 3 seen, 2 readable, 0 vanished, 1 unreadable",
		"incomplete\n  - pid 300: ",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
}

func TestRunUnreadableProcRoot(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "missing-proc")
	sys := filepath.Join(root, "sys")
	writeFile(t, filepath.Join(sys, "kernel", "shmmax"), "4096\n")
	writeFile(t, filepath.Join(sys, "kernel", "shmall"), "1\n")
	writeFile(t, filepath.Join(sys, "kernel", "shmmni"), "16\n")
	var out, errBuf bytes.Buffer
	code := run([]string{"-proc", proc, "-sys", sys}, &out, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3", code)
	}
	o := out.String()
	for _, want := range []string{
		"maps\n  processes: unknown: open ",
		"incomplete\n",
		"  - shm table: open ",
		"  - process list: open ",
		"ledger\n  unknown: open ",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, o)
		}
	}
}

func TestRunSaturatedShmallIsNotWrapped(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.sys, "kernel", "shmall"), "18446744073692774399\n")
	var out, errBuf bytes.Buffer
	code := run(f.args(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	o := out.String()
	if !strings.Contains(o, "shmall  18446744073692774399 pages = 18446744073709551615 bytes (saturated at 2^64-1: the page count does not fit in bytes)") {
		t.Errorf("saturated shmall not disclosed:\n%s", o)
	}
}

func TestRunUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"-bogus"}, "flag provided but not defined"},
		{"positional argument", []string{"extra"}, `unexpected argument "extra"`},
		{"flag after positional argument", []string{"extra", "-proc", "/proc"}, `unexpected argument "extra"`},
		{"missing flag value", []string{"-proc"}, "flag needs an argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if code := run(tc.args, &out, &errBuf); code != 2 {
				t.Errorf("exit = %d, want 2", code)
			}
			if out.Len() != 0 {
				t.Errorf("usage error wrote to stdout: %q", out.String())
			}
			if !strings.Contains(errBuf.String(), tc.want) {
				t.Errorf("stderr = %q, want substring %q", errBuf.String(), tc.want)
			}
		})
	}
}

func TestRunHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"-h"}, &out, &errBuf); code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
	if !strings.Contains(errBuf.String(), "usage: shmwhy") {
		t.Errorf("stderr = %q, want usage text", errBuf.String())
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestRunWriteFailureIsNotExitZero(t *testing.T) {
	f := newFixture(t)
	var errBuf bytes.Buffer
	code := run(f.args(), failWriter{}, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 on write failure", code)
	}
	if !strings.Contains(errBuf.String(), "shmwhy: write report: ") {
		t.Errorf("stderr = %q, want write report message", errBuf.String())
	}
}
