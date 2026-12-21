package integration

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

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
