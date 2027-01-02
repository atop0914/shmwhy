//go:build linux

package docs

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// releaseSelfTestRe is the confirmation line scripts/release-check.sh prints
// only when every deliberately wrong fixture was rejected and every valid one
// was accepted.
var releaseSelfTestRe = regexp.MustCompile(`^release-check self-test: ok \([0-9]+ wrong expectations rejected, [0-9]+ valid accepted\)$`)

func releaseCheckScript(t *testing.T) string {
	t.Helper()
	script := filepath.Join(repoRootFromSource(t), "scripts", "release-check.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("scripts/release-check.sh is missing: %v", err)
	}
	return script
}

func runReleaseSelfTest(t *testing.T, script string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", script, "--self-test")
	cmd.Dir = filepath.Dir(script)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestReleaseCheckSelfTestPasses runs the release-check self-test layer end
// to end: every deliberately wrong fixture must be rejected and every valid
// fixture accepted. A check mutated to always pass turns this test red
// because its self-test either accepts a wrong fixture or rejects fewer of
// them than it declares.
func TestReleaseCheckSelfTestPasses(t *testing.T) {
	script := releaseCheckScript(t)
	text, err := runReleaseSelfTest(t, script)
	if err != nil {
		t.Fatalf("release-check.sh --self-test failed: %v\n%s", err, text)
	}
	found := false
	for _, line := range strings.Split(text, "\n") {
		if releaseSelfTestRe.MatchString(line) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("self-test output lacks the confirmation line:\n%s", text)
	}
}

// TestReleaseCheckScriptParses guards the shell syntax of the gate script
// independently of running it, so a broken edit fails with the parser's
// message instead of a confusing fixture failure.
func TestReleaseCheckScriptParses(t *testing.T) {
	script := releaseCheckScript(t)
	out, err := exec.Command("bash", "-n", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -n %s failed: %v\n%s", script, err, out)
	}
}

// TestReleaseCheckSelfTestRejectsAlwaysPassingCheck copies the gate script
// into a scratch tree, neuters one assertion so that it always passes, and
// requires the self-test to fail. The layer that is supposed to catch an
// always-pass assertion must itself be load-bearing: if it silently accepted
// the mutated copy, a check turned into `return 0` would ship green.
func TestReleaseCheckSelfTestRejectsAlwaysPassingCheck(t *testing.T) {
	src, err := os.ReadFile(releaseCheckScript(t))
	if err != nil {
		t.Fatalf("read release-check.sh: %v", err)
	}
	cases := []struct {
		name string
		head string
	}{
		{"worktree clean always passes", "check_worktree_clean() {\n"},
		{"branch dev always passes", "check_branch_dev() {\n"},
		{"changelog check always passes", "check_changelog() {\n"},
		{"README status always passes", "check_readme_status() {\n"},
		{"annotated tag always passes", "check_annotated_tag_at_head() {\n"},
		{"remote tag always passes", "check_remote_peeled_tag() {\n"},
		{"binary report always passes", "check_binary_report() {\n"},
		{"go install always passes", "check_go_install() {\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(string(src), tc.head) != 1 {
				t.Fatalf("expected exactly one %q in scripts/release-check.sh", tc.head)
			}
			mutated := strings.Replace(string(src), tc.head, tc.head+"\treturn 0\n", 1)
			dir := filepath.Join(t.TempDir(), "scripts")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			script := filepath.Join(dir, "release-check.sh")
			if err := os.WriteFile(script, []byte(mutated), 0o755); err != nil {
				t.Fatalf("write mutated script: %v", err)
			}
			text, err := runReleaseSelfTest(t, script)
			if err == nil {
				t.Fatalf("self-test accepted an always-passing %s:\n%s", tc.name, text)
			}
			if strings.Contains(text, "release-check self-test: ok") {
				t.Fatalf("self-test still printed its confirmation line for an always-passing %s:\n%s", tc.name, text)
			}
		})
	}
}
