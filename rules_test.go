package satelle

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/engine"
)

var (
	nameWord     = regexp.MustCompile(`[A-Za-z0-9_:-]+`)
	agentProgram = regexp.MustCompile(`(?i)claude|grok|\bagy\b|gemini|\bpi\b`)

	ownNames = map[string][]string{
		"host/factory/agy.go":    {"plan", "gemini"},
		"host/factory/weight.go": {"scope"},
		"cmd/satelle/main.go":    {engine.ReplyDone},
	}
)

func factoryNamesIn(file, source string, names map[string]bool) ([]string, error) {
	tree, err := parser.ParseFile(token.NewFileSet(), file, source, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var found []string
	if len(tree.Comments) != 0 {
		found = append(found, file+" has comments")
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, _ := strconv.Unquote(lit.Value)
		for _, w := range nameWord.FindAllString(text, -1) {
			if names[w] && !slices.Contains(ownNames[file], w) {
				found = append(found, fmt.Sprintf("%s holds %q, a name of the factory's, in %q", file, w, text))
			}
		}
		return true
	})
	return found, nil
}

func agentProgramsIn(file, source string) []string {
	if slices.Contains([]string{"claude.go", "grok.go", "agy.go", "pi.go"}, filepath.Base(file)) {
		return nil
	}
	var found []string
	for i, line := range strings.Split(source, "\n") {
		if agentProgram.MatchString(line) && !strings.HasPrefix(line, "var Adapters = ") {
			found = append(found, fmt.Sprintf("%s:%d names an agent program: %s", file, i+1, line))
		}
	}
	return found
}

func programSources(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	sources := map[string]string{}
	for _, dir := range dirs {
		before := len(sources)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && slices.Contains([]string{"testdata", "hosttest"}, d.Name()):
				return filepath.SkipDir
			case !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go"):
				sources[filepath.ToSlash(path)] = mustRead(t, path)
			}
			return nil
		})
		if err != nil || len(sources) == before {
			t.Fatalf("%s holds no Go file of a program: %v", dir, err)
		}
	}
	return sources
}

func TestNoNameOfAFactoryAndNoCommentIsInTheCode(t *testing.T) {
	t.Parallel()
	set, err := engine.Load("engine/testdata/factory")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	when := func(w engine.When) {
		names[w.Category] = true
		names[w.Tag] = true
	}
	for flow, f := range set.Workflows {
		names[flow] = true
		for _, r := range f.Routes {
			when(r.When)
		}
		for step, s := range f.Steps {
			names[step] = true
			when(s.When)
			for _, name := range append([]string{s.Skill, s.Agent}, s.Commands...) {
				names[name] = true
			}
		}
	}
	for name, g := range set.Gates {
		names[name] = true
		when(g.When)
	}
	for name := range set.Queues {
		names[name] = true
	}
	for _, r := range set.Rules.Rule {
		names[r.Category] = true
		names[r.Tag] = true
	}
	names[set.Depends.Tag] = true
	var agents struct {
		Agents map[string]struct{ Family string }
	}
	if err := toml.Unmarshal(readBytes(t, "cmd/satelle/testdata/factory/agents.toml"), &agents); err != nil {
		t.Fatal(err)
	}
	for name, a := range agents.Agents {
		names[name] = true
		names[a.Family] = true
	}
	for _, own := range []string{"", "apply", "claude", "grok", "release"} {
		delete(names, own)
	}
	sources := programSources(t, "host", "cmd/satelle")
	for file, source := range sources {
		found, err := factoryNamesIn(file, source, names)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			t.Error(f)
		}
	}
	if len(sources) < 15 || len(names) < 40 {
		t.Fatalf("%d files were read against %d names", len(sources), len(names))
	}
}

func TestANameOfTheFactoryIsFoundOutsideOfTheFileThatMayHoldIt(t *testing.T) {
	t.Parallel()
	names := map[string]bool{engine.ReplyDone: true, "plan": true, "gemini": true, "scope": true}
	for _, c := range []struct {
		file, code string
		want       int
	}{
		{"cmd/satelle/main.go", `var help = "reply ACTION done"`, 0},
		{"cmd/satelle/helps.go", `var help = "reply ACTION done"`, 1},
		{"host/main.go", `var help = "reply ACTION done"`, 1},
		{"host/factory/agy.go", `var args = "plan gemini"`, 0},
		{"host/factory/claude.go", `var args = "plan gemini"`, 2},
		{"host/factory/weight.go", `var unit = "scope"`, 0},
		{"host/start.go", `var unit = "scope"`, 1},
		{"host/work/runner.go", `var unit = "scope"`, 1},
		{"host/share/share.go", `var unit = "scope"`, 1},
		{"host/lead/lead.go", `var unit = "scope"`, 1},
		{"host/start.go", `var done = "abandoned"`, 0},
		{"host/start.go", "// A comment.\nvar a = 1", 1},
	} {
		found, err := factoryNamesIn(c.file, "package sample\n\n"+c.code+"\n", names)
		if err != nil || len(found) != c.want {
			t.Errorf("%s with %s has %d findings and not %d: %q %v", c.file, c.code, len(found), c.want, found, err)
		}
		for _, f := range found {
			if !strings.HasPrefix(f, c.file+" ") {
				t.Errorf("%q does not begin with %s", f, c.file)
			}
		}
	}
}

func TestAForbiddenNameInAPackageBelowIsFound(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, below := range []string{"factory", "hosttest"} {
		if err := os.Mkdir(filepath.Join(dir, below), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, below, "start.go"), []byte("package sample\n\nvar asks = \"plan with Grok\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var found []string
	for file, source := range programSources(t, dir) {
		names, err := factoryNamesIn(file, source, map[string]bool{"plan": true})
		if err != nil {
			t.Fatal(err)
		}
		found = slices.Concat(found, names, agentProgramsIn(file, source))
	}
	at := filepath.ToSlash(filepath.Join(dir, "factory", "start.go"))
	if len(found) != 2 || !strings.HasPrefix(found[0], at+" holds ") || !strings.HasPrefix(found[1], at+":3 names ") {
		t.Errorf("the findings in a package below are %q", found)
	}
}

func TestOnlyTheAdaptersNameAnAgentProgram(t *testing.T) {
	t.Parallel()
	for file, source := range programSources(t, "host", "cmd/satelle", "engine") {
		for _, f := range agentProgramsIn(file, source) {
			t.Error(f)
		}
	}
}

func TestTheNameOfAnAgentProgramIsFoundOutsideOfItsAdapter(t *testing.T) {
	t.Parallel()
	named := "package sample\n\nvar program = \"Grok\"\n"
	if found := agentProgramsIn("engine/call.go", named); len(found) != 1 || !strings.HasPrefix(found[0], "engine/call.go:3 ") {
		t.Errorf("the findings in engine/call.go are %q", found)
	}
	for file, source := range map[string]string{
		"host/factory/grok.go":    named,
		"host/factory/adapter.go": "package sample\n\nvar Adapters = map[string]adapter{\"grok\": grok{}}\n",
		"engine/call.go":          "package sample\n\nvar strategy = \"strategy\"\n",
	} {
		if found := agentProgramsIn(file, source); len(found) != 0 {
			t.Errorf("%s has the findings %q", file, found)
		}
	}
}
