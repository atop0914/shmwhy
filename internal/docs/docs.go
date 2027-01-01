// Package docs is the consistency gate between the documentation and the
// program: repository paths, flags, links and anchors in README.md, the
// usage text and the CI workflow. It fails closed — empty inputs or a rule
// that cannot run are errors, never a skip.
package docs

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"unicode"

	root "github.com/atop0914/shmwhy"
	"github.com/atop0914/shmwhy/internal/usage"
)

// Sources is everything Check compares. Tests supply synthetic documents;
// CheckEmbedded reads the repository snapshot embedded in the binary.
type Sources struct {
	Readme   []byte
	Usage    string
	Makefile []byte
	CI       []byte
	Repo     fs.FS
}

// loadEmbedded is a variable so tests can replace the embedded inputs with
// broken ones and prove the gate rejects them.
var loadEmbedded = func() (Sources, error) {
	readme, err := root.ReadFile("README.md")
	if err != nil {
		return Sources{}, fmt.Errorf("read README.md: %w", err)
	}
	mk, err := root.ReadFile("Makefile")
	if err != nil {
		return Sources{}, fmt.Errorf("read Makefile: %w", err)
	}
	ci, err := root.ReadFile(".github/workflows/ci.yml")
	if err != nil {
		return Sources{}, fmt.Errorf("read .github/workflows/ci.yml: %w", err)
	}
	return Sources{Readme: readme, Usage: usage.Text, Makefile: mk, CI: ci, Repo: root.Repo()}, nil
}

// CheckEmbedded runs the gate against the embedded repository snapshot.
func CheckEmbedded() error {
	s, err := loadEmbedded()
	if err != nil {
		return err
	}
	return Check(s)
}

// Check runs every documentation rule over the supplied sources.
func Check(s Sources) error {
	if len(strings.TrimSpace(string(s.Readme))) == 0 {
		return errors.New("readme gate: README.md is empty")
	}
	if strings.TrimSpace(s.Usage) == "" {
		return errors.New("readme gate: usage text is empty")
	}
	if len(strings.TrimSpace(string(s.Makefile))) == 0 {
		return errors.New("readme gate: Makefile is empty")
	}
	if len(strings.TrimSpace(string(s.CI))) == 0 {
		return errors.New("readme gate: ci.yml is empty")
	}
	if s.Repo == nil {
		return errors.New("readme gate: repository filesystem is nil")
	}

	doc := parseReadme(string(s.Readme))
	var problems []string
	problems = append(problems, checkRepoPaths(doc, s.Makefile, s.Repo)...)
	problems = append(problems, checkFlags(doc, s.Usage)...)
	problems = append(problems, checkLinks(doc, s.Repo)...)
	problems = append(problems, checkCI(string(s.CI))...)
	if len(problems) > 0 {
		return fmt.Errorf("readme gate: %d problem(s): %s", len(problems), strings.Join(problems, "; "))
	}
	return nil
}

type link struct {
	text   string
	target string
}

type readmeDoc struct {
	allText  string
	prose    string
	inline   []string
	headings []string
	links    []link
}

var (
	inlineCodeRe = regexp.MustCompile("(?s)`([^`]+)`")
	linkRe       = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]*)\)`)
)

// parseReadme splits README.md into prose (fenced blocks removed), inline
// code spans (whitespace normalised), headings and links. Fenced blocks are
// excluded from path/link extraction but the whole raw text is kept for the
// flag scan so example commands are checked too.
func parseReadme(src string) readmeDoc {
	doc := readmeDoc{allText: src}
	var proseLines []string
	fenced := false
	for _, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			proseLines = append(proseLines, "")
			continue
		}
		if fenced {
			proseLines = append(proseLines, "")
			continue
		}
		proseLines = append(proseLines, line)
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "#") {
			level := 0
			for level < len(trimmed) && trimmed[level] == '#' {
				level++
			}
			if level >= 1 && level <= 6 && level < len(trimmed) && trimmed[level] == ' ' {
				doc.headings = append(doc.headings, strings.TrimSpace(trimmed[level+1:]))
			}
		}
	}
	doc.prose = strings.Join(proseLines, "\n")
	for _, m := range inlineCodeRe.FindAllStringSubmatch(doc.prose, -1) {
		doc.inline = append(doc.inline, strings.Join(strings.Fields(m[1]), " "))
	}
	for _, idx := range linkRe.FindAllStringSubmatchIndex(doc.prose, -1) {
		if idx[0] > 0 && doc.prose[idx[0]-1] == '!' {
			continue // an image, not a link
		}
		doc.links = append(doc.links, link{
			text:   doc.prose[idx[2]:idx[3]],
			target: doc.prose[idx[4]:idx[5]],
		})
	}
	return doc
}

var makeTargetRe = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./-]*):`)

// makeTargets returns the explicit targets defined in the Makefile.
func makeTargets(data []byte) map[string]bool {
	targets := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		m := makeTargetRe.FindStringSubmatch(line)
		if m == nil || strings.Contains(m[1], "%") || strings.Contains(m[1], "$") {
			continue
		}
		targets[m[1]] = true
	}
	return targets
}

func repoPathCandidate(tok string) bool {
	for _, prefix := range []string{"internal/", "cmd/", "scripts/", "docs/", "testdata/"} {
		if strings.HasPrefix(tok, prefix) {
			return true
		}
	}
	switch tok {
	case "Makefile", "README.md", "go.mod", "CHANGELOG.md":
		return true
	}
	return false
}

func fileExists(repo fs.FS, name string) bool {
	_, err := fs.Stat(repo, name)
	return err == nil
}

// checkRepoPaths verifies every repository-looking inline code token names a
// path that exists in the tree, every `make <target>` names a real target and
// every `go run ./path` names an existing package directory. Template tokens
// with <...> or * placeholders are not literal paths and are skipped.
func checkRepoPaths(doc readmeDoc, makefile []byte, repo fs.FS) []string {
	var problems []string
	targets := makeTargets(makefile)
	for _, span := range doc.inline {
		fields := strings.Fields(span)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "make":
			for _, tok := range fields[1:] {
				if strings.HasPrefix(tok, "-") || strings.Contains(tok, "=") || strings.ContainsAny(tok, "<>*") {
					continue
				}
				if !targets[tok] {
					problems = append(problems, fmt.Sprintf("README runs `make %s` but Makefile has no target %q", tok, tok))
				}
			}
			continue
		case "go":
			if len(fields) >= 3 && fields[1] == "run" {
				for _, tok := range fields[2:] {
					if strings.HasPrefix(tok, "-") {
						continue
					}
					path := strings.TrimPrefix(tok, "./")
					if repoPathCandidate(path) && !fileExists(repo, path) {
						problems = append(problems, fmt.Sprintf("README runs `go run %s` but %q does not exist", tok, path))
					}
				}
			}
			continue
		}
		if len(fields) != 1 {
			continue
		}
		tok := strings.TrimRight(strings.TrimPrefix(strings.TrimSpace(span), "./"), ",.;:")
		if strings.ContainsAny(tok, "<>*") {
			continue // template path, not a literal repository path
		}
		if repoPathCandidate(tok) && !fileExists(repo, tok) {
			problems = append(problems, fmt.Sprintf("README references %q but it does not exist in the repository", tok))
		}
	}
	return problems
}

var usageFlagRe = regexp.MustCompile(`(?m)^  (-[a-z][a-z0-9-]*)\s`)

// externalFlags are dash-words README legitimately mentions that belong to
// another tool, not to shmwhy.
var externalFlags = map[string]bool{
	"-fuzz":      true, // `go test -fuzz` in the fuzzing section
	"-count":     true, // `go test -count=1` when describing benchmark runs
	"-benchtime": true, // `go test -benchtime=200ms` when describing benchmarks
}

func usageFlags(usageText string) map[string]bool {
	flags := map[string]bool{}
	for _, m := range usageFlagRe.FindAllStringSubmatch(usageText, -1) {
		flags[m[1]] = true
	}
	return flags
}

var readmeFlagRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./-])(-[a-z][a-z0-9-]+)`)

// checkFlags keeps README.md and the usage text in step in both directions:
// every README flag is defined in usage, and every usage flag is mentioned
// in README at least once. Non-shmwhy flags are an explicit whitelist.
func checkFlags(doc readmeDoc, usageText string) []string {
	var problems []string
	defined := usageFlags(usageText)
	if len(defined) == 0 {
		return []string{"usage text defines no flags (cannot check README flags)"}
	}
	mentioned := map[string]bool{}
	for _, m := range readmeFlagRe.FindAllStringSubmatch(doc.allText, -1) {
		mentioned[m[1]] = true
	}
	for flag := range mentioned {
		if externalFlags[flag] {
			continue
		}
		if !defined[flag] {
			problems = append(problems, fmt.Sprintf("README mentions flag %q which usage text does not define", flag))
		}
	}
	for flag := range defined {
		if !mentioned[flag] {
			problems = append(problems, fmt.Sprintf("usage flag %q is not mentioned in README.md", flag))
		}
	}
	return problems
}

// slug mirrors GitHub's heading anchor rule: lowercase, drop punctuation and
// symbols (emoji and full-width punctuation included), turn each space into
// one hyphen without collapsing runs, keep letters, digits, '-' and '_'.
func slug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}
	return b.String()
}

// anchors maps every heading of a markdown document to its GitHub anchor,
// adding -1, -2, ... to repeated headings in order of appearance.
func anchors(markdown string) map[string]bool {
	out := map[string]bool{}
	seen := map[string]int{}
	fenced := false
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		trimmed := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		level := 0
		for level < len(trimmed) && trimmed[level] == '#' {
			level++
		}
		if level < 1 || level > 6 || level >= len(trimmed) || trimmed[level] != ' ' {
			continue
		}
		base := slug(strings.TrimSpace(trimmed[level+1:]))
		if n := seen[base]; n > 0 {
			seen[base] = n + 1
			out[fmt.Sprintf("%s-%d", base, n)] = true
			continue
		}
		seen[base] = 1
		out[base] = true
	}
	return out
}

func isExternalTarget(target string) bool {
	return strings.HasPrefix(target, "http://") ||
		strings.HasPrefix(target, "https://") ||
		strings.HasPrefix(target, "mailto:")
}

// checkLinks verifies every relative link and #anchor in README resolves to
// an existing repository file or a heading anchor (in README or in the
// linked markdown file).
func checkLinks(doc readmeDoc, repo fs.FS) []string {
	var problems []string
	readmeAnchors := anchors(doc.prose)
	for _, l := range doc.links {
		target := l.target
		if target == "" {
			problems = append(problems, fmt.Sprintf("README link %q has an empty target", l.text))
			continue
		}
		if isExternalTarget(target) {
			continue
		}
		if strings.HasPrefix(target, "#") {
			anchor := target[1:]
			if !readmeAnchors[anchor] {
				problems = append(problems, fmt.Sprintf("README link %q points to missing anchor #%s", l.text, anchor))
			}
			continue
		}
		path, fragment, _ := strings.Cut(target, "#")
		if !fileExists(repo, path) {
			problems = append(problems, fmt.Sprintf("README link %q points to missing file %q", l.text, path))
			continue
		}
		if fragment == "" {
			continue
		}
		if !strings.HasSuffix(path, ".md") {
			problems = append(problems, fmt.Sprintf("README link %q has anchor #%s on non-markdown file %q", l.text, fragment, path))
			continue
		}
		data, err := fs.ReadFile(repo, path)
		if err != nil {
			problems = append(problems, fmt.Sprintf("README link %q: read %q: %v", l.text, path, err))
			continue
		}
		if !anchors(string(data))[fragment] {
			problems = append(problems, fmt.Sprintf("README link %q points to missing anchor #%s in %q", l.text, fragment, path))
		}
	}
	return problems
}

// ciRules are the steps the CI workflow must really run. A gate that is only
// described in prose can silently disappear from ci.yml; these assertions
// make removing one fail the docs gate.
var ciRules = []struct {
	label string
	want  string
}{
	{"formatting", "make fmt-check"},
	{"golangci-lint action", "golangci/golangci-lint-action@v7"},
	{"golangci-lint version", "v2.12.2"},
	{"vet and tests", "go vet ./..."},
	{"verbose tests", "go test -count=1 -v ./..."},
	{"no skipped tests", "--- SKIP"},
	{"skip gate", `test "$n" = "0"`},
	{"race", "go test -count=1 -race ./..."},
	{"deps-check", "make deps-check"},
	{"build-check", "make build-check"},
	{"docs-check", "make docs-check"},
	{"readme rehearsal", "make readme"},
}

func checkCI(ci string) []string {
	var problems []string
	for _, rule := range ciRules {
		if !strings.Contains(ci, rule.want) {
			problems = append(problems, fmt.Sprintf("ci.yml does not run %s (%q missing)", rule.label, rule.want))
		}
	}
	return problems
}
