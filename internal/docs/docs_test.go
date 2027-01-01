package docs

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

// validSources is a minimal internally-consistent set of inputs: every check
// passes on it, and each negative test changes exactly one thing.
func validSources() Sources {
	repo := fstest.MapFS{
		"internal/demo/file.go": &fstest.MapFile{Data: []byte("package demo\n")},
		"other.md":              &fstest.MapFile{Data: []byte("# Other\n\n## Target section\n")},
		"Makefile":              &fstest.MapFile{Data: []byte("check:\n\t@true\n")},
	}
	readme := strings.Join([]string{
		"# Demo",
		"",
		"## Use it",
		"",
		"Run `tool -json` on `internal/demo/file.go`, then `make check`.",
		"See [the use](#use-it) and [other](other.md#target-section).",
		"Template: `testdata/fuzz/<Target>/`.",
		"",
	}, "\n")
	usageText := "usage: tool [-json]\n\n  -json  write JSON\n"
	return Sources{
		Readme:   []byte(readme),
		Usage:    usageText,
		Makefile: []byte("check:\n\t@true\n"),
		CI:       []byte(ciDocForTest()),
		Repo:     repo,
	}
}

// ciDocForTest keeps every required CI line so a rule only fails when a test
// deliberately removes it.
func ciDocForTest() string {
	var b strings.Builder
	b.WriteString("name: CI\nsteps:\n")
	for _, rule := range ciRules {
		fmt.Fprintf(&b, "  - run: %s\n", rule.want)
	}
	return b.String()
}

func withReadme(s Sources, extra string) Sources {
	s.Readme = append(append([]byte(nil), s.Readme...), []byte(extra)...)
	return s
}

func TestCheckAcceptsValidSources(t *testing.T) {
	if err := Check(validSources()); err != nil {
		t.Fatalf("valid sources rejected: %v", err)
	}
}

func TestCheckAcceptsExternalLinksAndFlags(t *testing.T) {
	s := withReadme(validSources(), "\nSee [web](https://example.com/nope) and [mail](mailto:a@b.c).\n\nRun `go test -fuzz` for the fuzzers.\n")
	if err := Check(s); err != nil {
		t.Fatalf("external link or whitelisted external flag rejected: %v", err)
	}
}

func TestCheckAcceptsGoRunAndPlaceholderPaths(t *testing.T) {
	s := withReadme(validSources(), "\nRun `go run ./internal/demo` on a directory and ignore `testdata/fuzz/<Target>/`.\n")
	if err := Check(s); err != nil {
		t.Fatalf("valid go run or placeholder path rejected: %v", err)
	}
}

func TestCheckRejectsEmptyOrNilInputs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Sources)
		want   string
	}{
		{"empty README", func(s *Sources) { s.Readme = nil }, "README.md is empty"},
		{"whitespace README", func(s *Sources) { s.Readme = []byte(" \n\t\n") }, "README.md is empty"},
		{"empty usage", func(s *Sources) { s.Usage = "  \n" }, "usage text is empty"},
		{"empty Makefile", func(s *Sources) { s.Makefile = nil }, "Makefile is empty"},
		{"empty CI", func(s *Sources) { s.CI = []byte("\n") }, "ci.yml is empty"},
		{"nil repo", func(s *Sources) { s.Repo = nil }, "repository filesystem is nil"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := validSources()
			tc.mutate(&s)
			err := Check(s)
			if err == nil {
				t.Fatalf("%s accepted", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestCheckRejectsBrokenReadmeReferences(t *testing.T) {
	cases := []struct {
		name   string
		extra  string
		mutate func(*Sources)
		want   string
	}{
		{
			name:  "missing repository path",
			extra: "\nRead `internal/missing/file.go`.\n",
			want:  `README references "internal/missing/file.go"`,
		},
		{
			name:  "missing root file",
			extra: "\nRead `CHANGELOG.md`.\n",
			want:  `README references "CHANGELOG.md"`,
		},
		{
			name:  "missing make target",
			extra: "\nRun `make nonexistent`.\n",
			want:  `Makefile has no target "nonexistent"`,
		},
		{
			name:  "missing go run path",
			extra: "\nRun `go run ./internal/nope`.\n",
			want:  `"internal/nope" does not exist`,
		},
		{
			name:  "unknown README flag",
			extra: "\nPass `-bogus`.\n",
			want:  `README mentions flag "-bogus"`,
		},
		{
			name:  "missing anchor",
			extra: "\nSee [gone](#no-such-heading).\n",
			want:  "missing anchor #no-such-heading",
		},
		{
			name:  "missing linked file",
			extra: "\nSee [gone](missing.md).\n",
			want:  `missing file "missing.md"`,
		},
		{
			name:  "missing anchor in linked file",
			extra: "\nSee [gone](other.md#no-such-heading).\n",
			want:  "missing anchor #no-such-heading",
		},
		{
			name:  "anchor on non-markdown file",
			extra: "\nSee [gone](internal/demo/file.go#section).\n",
			want:  `anchor #section on non-markdown file`,
		},
		{
			name:  "empty link target",
			extra: "\nSee [nothing]().\n",
			want:  "empty target",
		},
		{
			name:   "usage flag absent from README",
			mutate: func(s *Sources) { s.Usage += "  -verbose  more output\n" },
			want:   `usage flag "-verbose" is not mentioned in README.md`,
		},
		{
			name:   "usage defines no flags",
			mutate: func(s *Sources) { s.Usage = "usage: tool\n" },
			want:   "usage text defines no flags",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := validSources()
			if tc.extra != "" {
				s = withReadme(s, tc.extra)
			}
			if tc.mutate != nil {
				tc.mutate(&s)
			}
			err := Check(s)
			if err == nil {
				t.Fatalf("%s accepted", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestCheckRejectsRemovedCISteps(t *testing.T) {
	for _, rule := range ciRules {
		t.Run(rule.label, func(t *testing.T) {
			s := validSources()
			ci := strings.Replace(ciDocForTest(), rule.want, "", 1)
			s.CI = []byte(ci)
			err := Check(s)
			if err == nil {
				t.Fatalf("CI without %q accepted", rule.want)
			}
			if !strings.Contains(err.Error(), "ci.yml does not run "+rule.label) {
				t.Fatalf("error = %q, want missing-step message for %q", err, rule.label)
			}
		})
	}
}

func TestCheckEmbeddedAcceptsRepository(t *testing.T) {
	if err := CheckEmbedded(); err != nil {
		t.Fatalf("repository documentation gate failed: %v", err)
	}
}

func TestCheckEmbeddedRejectsBrokenInput(t *testing.T) {
	old := loadEmbedded
	defer func() { loadEmbedded = old }()
	loadEmbedded = func() (Sources, error) {
		s := validSources()
		s = withReadme(s, "\nRead `internal/definitely-missing.ts`.\n")
		return s, nil
	}
	err := CheckEmbedded()
	if err == nil {
		t.Fatal("broken embedded README accepted")
	}
	if !strings.Contains(err.Error(), "definitely-missing.ts") {
		t.Fatalf("error = %q, want the missing path named", err)
	}

	loadEmbedded = func() (Sources, error) { return Sources{}, errors.New("embedded files unreadable") }
	if err := CheckEmbedded(); err == nil || !strings.Contains(err.Error(), "embedded files unreadable") {
		t.Fatalf("embedded load error = %v, want it surfaced", err)
	}
}

func TestSlug(t *testing.T) {
	cases := []struct {
		heading string
		want    string
	}{
		{"Usage", "usage"},
		{"Fuzz and property tests", "fuzz-and-property-tests"},
		{"`-want N`: would another N bytes fit?", "-want-n-would-another-n-bytes-fit"},
		{"The sem and msg families (`sem`, `msg`)", "the-sem-and-msg-families-sem-msg"},
		{"Three states: null is not zero, `[]` is not null", "three-states-null-is-not-zero--is-not-null"},
		{"Mixed   CASE  Heading ", "mixed---case--heading"},
		{"为什么满？ 🚀 详解", "为什么满--详解"},
		{"A_B-c 1.2", "a_b-c-12"},
	}
	for _, tc := range cases {
		if got := slug(tc.heading); got != tc.want {
			t.Errorf("slug(%q) = %q, want %q", tc.heading, got, tc.want)
		}
	}
}

func TestAnchorsNumberRepeatedHeadings(t *testing.T) {
	got := anchors("# A\n\n## A\n\n### A\n\n```\n# not a heading\n```\n\n#### Other\n")
	for _, want := range []string{"a", "a-1", "a-2", "other"} {
		if !got[want] {
			t.Errorf("anchor %q missing from %v", want, got)
		}
	}
	if got["not-a-heading"] {
		t.Errorf("a heading inside a fenced block was counted: %v", got)
	}
	if len(got) != 4 {
		t.Errorf("anchors = %v, want exactly 4", got)
	}
}

func TestParseReadmeSpansAcrossLinesAndWhitespace(t *testing.T) {
	doc := parseReadme("Intro\n\nRun `make\ncheck`  and `internal/demo/file.go`.\n\n# Heading\n")
	foundMake, foundPath := false, false
	for _, span := range doc.inline {
		if span == "make check" {
			foundMake = true
		}
		if span == "internal/demo/file.go" {
			foundPath = true
		}
	}
	if !foundMake || !foundPath {
		t.Fatalf("inline spans = %q, want normalised `make check` and the path", doc.inline)
	}
	s := withReadme(validSources(), "\nRun `make\ncheck` on `internal/demo/file.go`.\n")
	if err := Check(s); err != nil {
		t.Fatalf("valid multi-line span rejected: %v", err)
	}
}

func TestMakeTargets(t *testing.T) {
	mk := []byte(".PHONY: all check\nall: check\ncheck:\n\t@true\n%.o: %.c\n\t@true\nVERSION := 1\n")
	got := makeTargets(mk)
	if !got["all"] || !got["check"] {
		t.Fatalf("targets = %v, want all and check", got)
	}
	if got[".PHONY"] || got["VERSION"] {
		t.Fatalf("targets = %v, must not include .PHONY or a variable", got)
	}
	if len(got) != 2 {
		t.Fatalf("targets = %v, want exactly all and check", got)
	}
}
