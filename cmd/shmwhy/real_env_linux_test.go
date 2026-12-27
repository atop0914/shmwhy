//go:build linux

package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/tmpfs"
)

// TestRealEnvironmentAgreesWithDirectReadings checks the three environment
// lines against what this process can read directly. It never hardcodes the
// container's values: the expected state is derived from the same readings
// the tool uses, and an unreadable link or uid_map is a legal outcome that
// must be printed as unknown (a CI runner may not be able to read pid 1's
// link).
func TestRealEnvironmentAgreesWithDirectReadings(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run(nil, &out, &errBuf)
	if code != 0 && code != 3 {
		t.Fatalf("exit = %d, want 0 or 3; stderr=%s\n%s", code, errBuf.String(), out.String())
	}
	o := out.String()
	lines := envSectionLines(o)
	if len(lines) != 3 {
		t.Fatalf("environment section has %d lines, want 3\n--- output ---\n%s", len(lines), o)
	}

	// IPC namespace: compare with the raw links.
	self, selfErr := procfs.ReadNSLink("/proc/self/ns/ipc")
	pid1, pid1Err := procfs.ReadNSLink("/proc/1/ns/ipc")
	ipc := lines[0]
	switch {
	case selfErr == nil && pid1Err == nil && self.Inode == pid1.Inode:
		if !strings.Contains(ipc, "same as pid 1 ("+self.Text+")") {
			t.Errorf("raw links are equal (%s) but the line is %q", self.Text, ipc)
		}
	case selfErr == nil && pid1Err == nil && self.Inode != pid1.Inode:
		if !strings.Contains(ipc, "different from pid 1 (this process "+self.Text+", pid 1 "+pid1.Text+")") {
			t.Errorf("raw links differ (%s vs %s) but the line is %q", self.Text, pid1.Text, ipc)
		}
	default:
		if !strings.Contains(ipc, "ipc namespace: unknown: ") {
			t.Errorf("a link could not be read (self=%v pid1=%v) but the line is %q", selfErr, pid1Err, ipc)
		}
	}
	for _, forbid := range []string{"initial", "host"} {
		if strings.Contains(strings.ToLower(ipc), forbid) {
			t.Errorf("ipc line %q must not contain %q", ipc, forbid)
		}
	}

	// /dev/shm mount: compare with mountinfo parsed directly.
	mi, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		if !strings.Contains(lines[1], "devshm (/dev/shm): unknown: mountinfo could not be read: ") {
			t.Errorf("mountinfo unreadable (%v) but the line is %q", err, lines[1])
		}
	} else {
		m := tmpfs.ParseMountInfo(mi, "/dev/shm")
		switch {
		case !m.Found:
			if !strings.Contains(lines[1], "devshm (/dev/shm): not listed in mountinfo") {
				t.Errorf("/dev/shm is not in mountinfo but the line is %q", lines[1])
			}
		case m.Reason != "":
			if !strings.Contains(lines[1], "unknown: ") {
				t.Errorf("the /dev/shm mountinfo line is malformed (%s) but the line is %q", m.Reason, lines[1])
			}
		default:
			if !strings.Contains(lines[1], "fstype "+m.Fstype+"; ") {
				t.Errorf("mountinfo says fstype %s but the line is %q", m.Fstype, lines[1])
			}
		}
	}

	// user namespace: compare with the raw uid_map text.
	uidMap, uidErr := os.ReadFile("/proc/self/uid_map")
	user := lines[2]
	if uidErr != nil {
		if !strings.Contains(user, "user namespace: unknown: ") {
			t.Errorf("uid_map unreadable (%v) but the line is %q", uidErr, user)
		}
		return
	}
	raw := strings.TrimSpace(string(uidMap))
	fields := strings.Fields(raw)
	trivial := !strings.Contains(raw, "\n") && len(fields) == 3 &&
		fields[0] == "0" && fields[1] == "0" && fields[2] == "4294967295"
	if trivial && !strings.Contains(user, "user namespace: trivial ") {
		t.Errorf("raw uid_map is the full-range mapping but the line is %q", user)
	}
	if !trivial && strings.Contains(user, "user namespace: trivial ") {
		t.Errorf("raw uid_map is not the full-range mapping but the line is %q", user)
	}
}
