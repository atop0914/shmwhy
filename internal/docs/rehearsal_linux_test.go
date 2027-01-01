//go:build linux

package docs

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// repoRootFromSource locates the repository root from this source file's
// compiled-in path. The docs gate and the rehearsal need the real tree (the
// script builds and runs the binary); a missing root fails the test rather
// than skipping it.
func repoRootFromSource(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed; cannot locate the repository root")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	if _, err := os.Stat(filepath.Join(root, "scripts", "readme-rehearsal.sh")); err == nil {
		return root
	}
	// Fallback: walk up from the working directory (e.g. when the test
	// binary was built with -trimpath).
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "scripts", "readme-rehearsal.sh")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("repository root not found from source path %q or working directory", file)
		}
		dir = parent
	}
}

var rehearsalSummaryRe = regexp.MustCompile(`(?m)^readme-rehearsal: (\d+)/(\d+) passed$`)

// TestReadmeRehearsalPasses runs scripts/readme-rehearsal.sh end to end and
// requires the whole script (self-test included) to exit 0 with every
// expectation passing. Because this runs under go test, a mutation that
// breaks an expectation or makes an assertion always pass turns this test
// red with a --- FAIL line.
func TestReadmeRehearsalPasses(t *testing.T) {
	root := repoRootFromSource(t)
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "readme-rehearsal.sh"))
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		t.Fatalf("readme-rehearsal.sh failed: %v\n%s", err, text)
	}
	if !strings.Contains(text, "readme-rehearsal self-test: ok") {
		t.Fatalf("rehearsal output lacks the self-test confirmation:\n%s", text)
	}
	m := rehearsalSummaryRe.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("rehearsal output lacks 'readme-rehearsal: N/N passed':\n%s", text)
	}
	passed, total := m[1], m[2]
	if passed != total {
		t.Fatalf("rehearsal summary %s/%s: every expectation must pass", passed, total)
	}
	if passed == "0" {
		t.Fatal("rehearsal ran zero expectations")
	}
}
