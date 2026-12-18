package help

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/kernel"
)

var (
	agentHeader  = regexp.MustCompile(`^\s*\[agents\.([^\].]+)\]`)
	harnessLine  = regexp.MustCompile(`^\s*harness\s*=\s*"([^"]*)"`)
	launchLine   = regexp.MustCompile(`^\s*launch\s*=\s*(\[[^\]]*\])`)
	shippedFlags = []string{"--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"}
)

type launchExample struct {
	where, agent string
	argv         []string
}

func claudeLaunches(t *testing.T, where, body string) []launchExample {
	t.Helper()
	var out []launchExample
	agent, harness := "", ""
	for i, line := range strings.Split(body, "\n") {
		if m := agentHeader.FindStringSubmatch(line); m != nil {
			agent, harness = m[1], ""
			continue
		}
		if m := harnessLine.FindStringSubmatch(line); m != nil && agent != "" {
			harness = m[1]
			continue
		}
		m := launchLine.FindStringSubmatch(line)
		if m == nil || harness != "claude" {
			continue
		}
		var doc struct{ Launch []string }
		if err := toml.Unmarshal([]byte("launch = "+m[1]), &doc); err != nil {
			t.Fatalf("%s:%d: %v", where, i+1, err)
		}
		out = append(out, launchExample{where: where + ":" + strings.TrimSpace(line), agent: agent, argv: doc.Launch})
	}
	return out
}

func TestAC4EveryClaudeLaunchExampleInHelpAndDocsCanRunCommands(t *testing.T) {
	var examples []launchExample
	for _, topic := range Topics() {
		examples = append(examples, claudeLaunches(t, "help "+topic.Name, topic.Body)...)
	}
	docs := filepath.Join("..", "docs")
	err := filepath.WalkDir(docs, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		examples = append(examples, claudeLaunches(t, path, string(body))...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	shipped := map[string]int{}
	for _, e := range examples {
		if d := kernel.HeadlessPermissionDiagnostic(e.agent, kernel.Agent{Harness: "claude", Launch: e.argv}); d != nil {
			t.Errorf("AC4: %s: %s", e.where, d)
		}
		for _, source := range []string{"help start", filepath.Join(docs, "SPEC-APPENDIX.md")} {
			if strings.HasPrefix(e.where, source+":") {
				shipped[source]++
				if !containsRun(e.argv, shippedFlags[:2]) || !containsRun(e.argv, shippedFlags[2:5]) || !containsRun(e.argv, shippedFlags[5:]) {
					t.Errorf("AC4: %s lacks %q", e.where, shippedFlags)
				}
			}
		}
	}
	if len(examples) < 4 || shipped["help start"] == 0 || shipped[filepath.Join(docs, "SPEC-APPENDIX.md")] == 0 {
		t.Fatalf("AC4: claude launch examples not found: %d (%v)", len(examples), shipped)
	}
}

func containsRun(argv, run []string) bool {
	for i := range argv {
		if i+len(run) <= len(argv) && slices.Equal(argv[i:i+len(run)], run) {
			return true
		}
	}
	return false
}
