package host

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestNoNameOfAFactoryAndNoCommentIsInTheCode(t *testing.T) {
	set, err := engine.Load("../engine/testdata/factory")
	must(t, err)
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
	var agents struct{ Agents map[string]Agent }
	must(t, decode(stage+"/factory/agents.toml", &agents))
	for name, a := range agents.Agents {
		names[name] = true
		names[a.Family] = true
	}
	for _, own := range []string{"", "apply", "claude", "grok", "release"} {
		delete(names, own)
	}
	word := regexp.MustCompile(`[A-Za-z0-9_:-]+`)
	read := 0
	for _, dir := range []string{".", "../cmd/satelle"} {
		files, err := filepath.Glob(dir + "/*.go")
		must(t, err)
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			read++
			tree, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
			must(t, err)
			if len(tree.Comments) != 0 {
				t.Errorf("%s has comments", file)
			}
			ast.Inspect(tree, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				text, err := strconv.Unquote(lit.Value)
				must(t, err)
				for _, w := range word.FindAllString(text, -1) {
					if names[w] && (file != "agy.go" || !slices.Contains([]string{"plan", "gemini"}, w)) && (file != "weight.go" || w != "scope") && (file != "../cmd/satelle/main.go" || w != engine.ReplyDone) {
						t.Errorf("%s holds %q, a name of the factory's, in %q", file, w, text)
					}
				}
				return true
			})
		}
	}
	if read < 15 || len(names) < 40 {
		t.Fatalf("%d files were read against %d names", read, len(names))
	}
}

func TestOnlyTheAdaptersNameAnAgentProgram(t *testing.T) {
	word := regexp.MustCompile(`(?i)claude|grok|\bagy\b|gemini|\bpi\b`)
	for _, dir := range []string{".", "../cmd/satelle", "../engine"} {
		files, err := filepath.Glob(dir + "/*.go")
		must(t, err)
		for _, file := range files {
			base := filepath.Base(file)
			if strings.HasSuffix(file, "_test.go") || base == "claude.go" || base == "grok.go" || base == "agy.go" || base == "pi.go" {
				continue
			}
			for i, line := range strings.Split(read(t, ".", file), "\n") {
				if word.MatchString(line) && !strings.HasPrefix(line, "var adapters = ") {
					t.Errorf("%s:%d names an agent program: %s", file, i+1, line)
				}
			}
		}
	}
}
