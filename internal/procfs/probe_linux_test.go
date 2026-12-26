//go:build linux

package procfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// SysV probing is exercised end-to-end against the live kernel through the
// CLI real tests (cmd/shmwhy/real_probe_linux_test.go) so the System V table
// assertions there never race with a second package creating and removing a
// real segment at the same time. Here only the /dev/shm probe is driven
// directly, inside a private directory.

func TestProbePosixWritesOnePageAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	a := ProbePosix(dir)
	if !a.Supported {
		t.Fatalf("Supported = false, want true on Linux: %+v", a)
	}
	if !a.Allocated || a.Err != nil || a.Problem != "" {
		t.Fatalf("attempt = %+v, want a verified allocation without error or problem", a)
	}
	page := os.Getpagesize()
	re := regexp.MustCompile(`^wrote one page \(` + strconv.Itoa(page) + ` bytes\) to (.+) and unlinked it$`)
	m := re.FindStringSubmatch(a.Action)
	if m == nil {
		t.Fatalf("Action = %q, want the one-page write-and-unlink wording", a.Action)
	}
	path := m[1]
	if filepath.Dir(path) != dir {
		t.Errorf("probe path %q is not inside %q", path, dir)
	}
	if !strings.HasPrefix(filepath.Base(path), ".shmwhy-probe-") {
		t.Errorf("probe file %q does not carry the .shmwhy-probe- prefix", path)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("probe path %q still exists after the attempt (lstat err = %v)", path, err)
	}
	if want := "the probe path " + path + " does not exist afterwards"; a.Detail != want {
		t.Errorf("Detail = %q, want %q", a.Detail, want)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read probe dir: %v", err)
	}
	if len(ents) != 0 {
		t.Errorf("probe left %d entries in %s", len(ents), dir)
	}
}

func TestProbePosixMissingDirIsReportedWithoutProblem(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	a := ProbePosix(missing)
	if !a.Supported || a.Allocated {
		t.Fatalf("attempt = %+v, want a supported non-allocation", a)
	}
	if !errors.Is(a.Err, fs.ErrNotExist) {
		t.Errorf("Err = %v, want ENOENT for a missing devshm directory", a.Err)
	}
	if a.Problem != "" {
		t.Errorf("Problem = %q, want empty: nothing was created, so cleanup is trivially verified", a.Problem)
	}
	if !strings.HasPrefix(a.Action, "write one page (") || !strings.Contains(a.Action, missing) {
		t.Errorf("Action = %q, want the one-page write wording naming %s", a.Action, missing)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a failed probe created %s", missing)
	}
}
