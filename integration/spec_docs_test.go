package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const approvedSpecSHA256 = "452b5ae39252666f1a46cdd9896392181b9ddea829eec669317ef3f5f5b48039"

var specSections = []string{"Kernel", "BDD", "Jidoka", "Kaizen", "Kaikaku", "Delivery", "Durable workers", "Hosting", "How Satelle is written", "Improving on v1"}

var operatorGuides = []string{"COMMISSION.md", "GOALS.md", "HOSTING.md", "PLATFORMS.md", "RUN.md", "SERVER.md"}

func TestAC1SpecIsTheApprovedBehaviourText(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "SPEC.md"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != approvedSpecSHA256 {
		t.Errorf("AC1: docs/SPEC.md has sha256 %s, the approved text has %s", got, approvedSpecSHA256)
	}
	text := string(raw)
	if !strings.HasPrefix(text, "# Satelle\n\n") {
		t.Error("AC1: docs/SPEC.md does not open with the title Satelle")
	}
	var sections []string
	for _, line := range strings.Split(text, "\n") {
		if name, ok := strings.CutPrefix(line, "## "); ok {
			sections = append(sections, name)
			continue
		}
		if strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "- Given ") {
			t.Errorf("AC1: statement is not in Given form: %s", line)
		}
	}
	if !slices.Equal(sections, specSections) {
		t.Errorf("AC1: docs/SPEC.md sections are %q, want %q", sections, specSections)
	}
}

func TestAC2DocsHoldOnlyTheSpecificationAndOperatorGuides(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(filepath.Join(repoRoot(t), "docs"))
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"SPEC.md", "SPEC-tests.md", "spec_test.go"}, operatorGuides...)
	slices.Sort(want)
	var got []string
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("AC2: docs/%s is a folder; docs holds only the specification and operator guides", e.Name())
			continue
		}
		got = append(got, e.Name())
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("AC2: docs/ holds %q, want %q", got, want)
	}
	for _, gone := range []string{"SPEC-APPENDIX.md", "stories-cutover", "stories-forge", "stories-inbox", "stories-integrations", "stories-ledger", "stories-login", "stories-postland", "stories-self-hosting", "stories-web"} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), "docs", gone)); err == nil {
			t.Errorf("AC2: docs/%s is still present", gone)
		}
	}
}

var markdownLink = regexp.MustCompile(`\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

func TestAC3NoMarkdownLinkPointsAtAMissingFile(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".md" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, m := range markdownLink.FindAllStringSubmatch(stripCodeBlocks(string(raw)), -1) {
			target := m[1]
			if u, err := url.Parse(target); err != nil || u.Scheme != "" || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "//") {
				continue
			}
			file, _, _ := strings.Cut(target, "#")
			file, _, _ = strings.Cut(file, "?")
			if file == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(path), filepath.FromSlash(file))
			if strings.HasPrefix(file, "/") {
				resolved = filepath.Join(root, filepath.FromSlash(file))
			}
			checked++
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("AC3: %s links to %s, which does not exist", rel, target)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("AC3: no relative Markdown link was found to check")
	}
}

func stripCodeBlocks(text string) string {
	var b strings.Builder
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") || strings.HasPrefix(strings.TrimSpace(line), "~~~") {
			fenced = !fenced
			continue
		}
		if !fenced {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
