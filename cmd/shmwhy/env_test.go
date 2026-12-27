package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeNSLink puts a namespace magic link at <proc>/<pid>/ns/ipc. The fixture
// uses a real symlink whose target is the kernel's readlink text.
func writeNSLink(t *testing.T, f fixture, pid, text string) {
	t.Helper()
	dir := filepath.Join(f.proc, pid, "ns")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "ipc")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(text, p); err != nil {
		t.Fatal(err)
	}
}

// addKnownEnvironment gives the fixture a fully readable environment: both
// IPC namespace links point at the same inode, pid 1 is a complete process
// (a maps file and an empty fd directory, so it adds no gap), and uid_map is
// the single full-range mapping.
func addKnownEnvironment(t *testing.T, f fixture) {
	t.Helper()
	writeNSLink(t, f, "self", "ipc:[4026532221]")
	writeNSLink(t, f, "1", "ipc:[4026532221]")
	writeFile(t, filepath.Join(f.proc, "1", "maps"), "")
	if err := os.MkdirAll(filepath.Join(f.proc, "1", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.proc, "self", "uid_map"), "         0          0 4294967295\n")
}

// envSectionLines returns the lines of the environment section (the three
// indented lines under the "environment (" header, up to the next section).
func envSectionLines(out string) []string {
	var lines []string
	in := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "environment (") {
			in = true
			continue
		}
		if !in {
			continue
		}
		if !strings.HasPrefix(line, "  ") {
			break
		}
		lines = append(lines, line)
	}
	return lines
}

func envSection(t *testing.T, out string) string {
	t.Helper()
	lines := envSectionLines(out)
	if len(lines) != 3 {
		t.Fatalf("environment section has %d lines, want 3\n--- output ---\n%s", len(lines), out)
	}
	return strings.Join(lines, "\n")
}

func runEnvFixture(t *testing.T, f fixture, extra ...string) (string, int) {
	t.Helper()
	var out, errBuf bytes.Buffer
	args := append(f.args(), extra...)
	code := run(args, &out, &errBuf)
	return out.String(), code
}

func TestRunEnvironmentUnknownByDefaultIsHonest(t *testing.T) {
	// newFixture has no namespace links and no uid_map: every environment
	// line must be unknown with a reason, and the exit status must stay 0
	// (an unknown environment is a description, not a verdict).
	f := newFixture(t)
	o, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (unknown environment must not change the exit status);\n%s", code, o)
	}
	sec := envSection(t, o)
	for _, want := range []string{
		"  ipc namespace: unknown: this process: readlink ",
		"  devshm (" + f.devshm + "): fstype tmpfs; ",
		"  user namespace: unknown: uid_map: open ",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("environment section missing %q\n--- section ---\n%s", want, sec)
		}
	}
	if !strings.Contains(sec, "  ipc namespace: unknown: this process: readlink ") ||
		!strings.Contains(sec, "pid 1: readlink ") {
		t.Errorf("unreadable links must name both sides\n--- section ---\n%s", sec)
	}
	// Reverse: without a readable pid 1 link the section must not claim the
	// same namespace, and it must never use initial/host wording.
	for _, forbid := range []string{"same", "initial", "host", "trivial"} {
		if strings.Contains(strings.ToLower(sec), forbid) {
			t.Errorf("unknown environment section must not contain %q\n--- section ---\n%s", forbid, sec)
		}
	}
	if strings.Contains(o, "incomplete") {
		t.Errorf("an unknown environment must not make the report incomplete:\n%s", o)
	}
}

func TestRunEnvironmentKnownValues(t *testing.T) {
	f := newFixture(t)
	addKnownEnvironment(t, f)
	o, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0;\n%s", code, o)
	}
	lines := envSectionLines(o)
	if len(lines) != 3 {
		t.Fatalf("environment section has %d lines, want 3\n--- output ---\n%s", len(lines), o)
	}
	for i, want := range []string{
		"  ipc namespace: same as pid 1 (ipc:[4026532221])",
		"  devshm (" + f.devshm + "): fstype tmpfs; no size= is declared in the mount options (no size= default is assumed)",
		"  user namespace: trivial (uid_map is the single full-range mapping 0 0 4294967295)",
	} {
		if lines[i] != want {
			t.Errorf("environment line %d = %q, want %q", i, lines[i], want)
		}
	}
	if strings.Contains(o, "incomplete") {
		t.Errorf("a complete environment must not make the report incomplete:\n%s", o)
	}
}

func TestRunEnvironmentDifferentIPCNamespace(t *testing.T) {
	f := newFixture(t)
	addKnownEnvironment(t, f)
	writeNSLink(t, f, "1", "ipc:[4026531839]")
	o, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (a different namespace is an answer, not an error);\n%s", code, o)
	}
	sec := envSection(t, o)
	want := "  ipc namespace: different from pid 1 (this process ipc:[4026532221], pid 1 ipc:[4026531839])"
	if !strings.Contains(sec, want) {
		t.Errorf("environment section missing %q\n--- section ---\n%s", want, sec)
	}
	if strings.Contains(sec, "same as pid 1") {
		t.Errorf("different namespaces must not be reported as same\n--- section ---\n%s", sec)
	}
}

func TestRunEnvironmentPid1UnreadableStaysUnknown(t *testing.T) {
	f := newFixture(t)
	writeNSLink(t, f, "self", "ipc:[4026532221]")
	writeFile(t, filepath.Join(f.proc, "self", "uid_map"), "         0          0 4294967295\n")
	o, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0;\n%s", code, o)
	}
	sec := envSection(t, o)
	if !strings.Contains(sec, "  ipc namespace: unknown: pid 1: readlink ") {
		t.Errorf("unreadable pid 1 link must be unknown with the readlink reason\n--- section ---\n%s", sec)
	}
	for _, forbid := range []string{"same", "initial", "host"} {
		if strings.Contains(strings.ToLower(sec), forbid) {
			t.Errorf("unreadable pid 1 link must not contain %q\n--- section ---\n%s", forbid, sec)
		}
	}
	// The other two lines are still known: one failed reading must not drag
	// the others down.
	if !strings.Contains(sec, "user namespace: trivial") {
		t.Errorf("a failed ipc link turned the user namespace line unknown\n--- section ---\n%s", sec)
	}
}

func TestRunEnvironmentMalformedNSLinkAndWrongKind(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		parts []string
	}{
		{"malformed", "not-a-ns-link", []string{"ipc namespace: unknown: this process: ", "not of the form <kind>:[<inode>]"}},
		{"zero inode", "ipc:[0]", []string{"ipc namespace: unknown: this process: ", "inode 0"}},
		{"wrong kind", "net:[4026532221]", []string{`ipc namespace: unknown: this process: link names "net", not an ipc namespace`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeNSLink(t, f, "self", tc.text)
			writeNSLink(t, f, "1", "ipc:[4026532221]")
			writeFile(t, filepath.Join(f.proc, "self", "uid_map"), "         0          0 4294967295\n")
			o, code := runEnvFixture(t, f)
			if code != 0 {
				t.Fatalf("exit = %d, want 0;\n%s", code, o)
			}
			sec := envSection(t, o)
			for _, p := range tc.parts {
				if !strings.Contains(sec, p) {
					t.Errorf("environment section missing %q\n--- section ---\n%s", p, sec)
				}
			}
			if strings.Contains(sec, "same as pid 1") || strings.Contains(sec, "different from pid 1") {
				t.Errorf("a malformed link must not produce a comparison\n--- section ---\n%s", sec)
			}
		})
	}
}

func TestRunEnvironmentNonTmpfsMount(t *testing.T) {
	f := newFixture(t)
	addKnownEnvironment(t, f)
	writeMountInfoLine(t, f, mountLine(f.devshm, "ext4", "/dev/sda1", "rw,size=64m"))
	o, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0;\n%s", code, o)
	}
	sec := envSection(t, o)
	want := "  devshm (" + f.devshm + "): fstype ext4; not tmpfs: no size= default is assumed and no tmpfs capacity is claimed"
	if !strings.Contains(sec, want) {
		t.Errorf("environment section missing %q\n--- section ---\n%s", want, sec)
	}
	for _, forbid := range []string{"fstype tmpfs", "matches the statfs total", "size=64m =", "65536"} {
		if strings.Contains(sec, forbid) {
			t.Errorf("non-tmpfs mount environment must not contain %q\n--- section ---\n%s", forbid, sec)
		}
	}
}

func TestRunEnvironmentUserNSNonTrivialAndUnknown(t *testing.T) {
	cases := []struct {
		name    string
		uidMap  string
		line    string
		forbids []string
	}{
		{"two lines", "0 0 1\n1 1 4294967294\n", "  user namespace: non-trivial (uid_map has 2 mapping lines)", nil},
		{"partial single", "0 0 65536\n", "  user namespace: non-trivial (uid_map has one mapping 0 0 65536", nil},
		{"empty", "", "  user namespace: unknown: uid_map is empty", []string{"trivial"}},
		{"malformed", "0 0\n", "  user namespace: unknown: uid_map line 1 has 2 fields, want 3", []string{"trivial"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			addKnownEnvironment(t, f)
			writeFile(t, filepath.Join(f.proc, "self", "uid_map"), tc.uidMap)
			o, code := runEnvFixture(t, f)
			if code != 0 {
				t.Fatalf("exit = %d, want 0;\n%s", code, o)
			}
			sec := envSection(t, o)
			if !strings.Contains(sec, tc.line) {
				t.Errorf("environment section missing %q\n--- section ---\n%s", tc.line, sec)
			}
			for _, forbid := range tc.forbids {
				if strings.Contains(sec, forbid) {
					t.Errorf("environment section must not contain %q\n--- section ---\n%s", forbid, sec)
				}
			}
		})
	}
}

func TestRunEnvironmentSectionOrderAndWant(t *testing.T) {
	f := newFixture(t)
	addKnownEnvironment(t, f)
	hugeSysV(t, f)
	plain, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("plain exit = %d, want 0;\n%s", code, plain)
	}
	limitsAt := strings.Index(plain, "limits\n")
	envAt := strings.Index(plain, "environment (")
	ledgerAt := strings.Index(plain, "\nledger\n")
	posixAt := strings.Index(plain, "posix shared memory (")
	if limitsAt < 0 || envAt < 0 || ledgerAt < 0 || posixAt < 0 {
		t.Fatalf("missing sections: limits=%d env=%d ledger=%d posix=%d\n%s", limitsAt, envAt, ledgerAt, posixAt, plain)
	}
	if !(limitsAt < envAt && envAt < ledgerAt && ledgerAt < posixAt) {
		t.Errorf("section order wrong: limits=%d env=%d ledger=%d posix=%d\n%s", limitsAt, envAt, ledgerAt, posixAt, plain)
	}

	withWant, code := runEnvFixture(t, f, "-want", "1000")
	if code != 0 {
		t.Fatalf("-want exit = %d, want 0;\n%s", code, withWant)
	}
	// The environment section is the same with and without -want, and it
	// sits before the want section; the ledger numbers are unchanged.
	if got, want := envSection(t, withWant), envSection(t, plain); got != want {
		t.Errorf("-want changed the environment section:\nwithout:\n%s\nwith:\n%s", want, got)
	}
	if envAt >= strings.Index(withWant, "\nwant 1000 bytes") {
		t.Errorf("environment section must come before the want section:\n%s", withWant)
	}
	for _, want := range []string{
		"segments 3, attached 2, marked-for-deletion 1, unattached 1",
		"bytes 24576 total, 8192 attached",
	} {
		if !strings.Contains(withWant, want) {
			t.Errorf("-want report missing ledger number %q\n%s", want, withWant)
		}
	}
}

func TestRunEnvironmentUnknownDoesNotChangeExitCode(t *testing.T) {
	// A complete report with an unknown environment stays exit 0.
	f := newFixture(t)
	o, code := runEnvFixture(t, f)
	if code != 0 {
		t.Fatalf("complete report with unknown environment: exit = %d, want 0;\n%s", code, o)
	}
	if !strings.Contains(envSection(t, o), "unknown: ") {
		t.Fatalf("fixture was expected to have an unknown environment:\n%s", o)
	}

	// An incomplete report with a fully known environment stays exit 3.
	f2 := newFixture(t)
	addKnownEnvironment(t, f2)
	if err := os.RemoveAll(filepath.Join(f2.proc, "sysvipc")); err != nil {
		t.Fatal(err)
	}
	o2, code2 := runEnvFixture(t, f2)
	if code2 != 3 {
		t.Fatalf("incomplete report with known environment: exit = %d, want 3;\n%s", code2, o2)
	}
	sec := envSection(t, o2)
	if strings.Contains(sec, "unknown: ") {
		t.Errorf("the environment was fully readable and must not print unknown:\n%s", sec)
	}
}
