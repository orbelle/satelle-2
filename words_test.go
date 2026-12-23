package satelle

import (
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
)

var (
	oldWord  = regexp.MustCompile(`\b[Hh]osts?\b|\b([Ss]tand(s|ing)?|[Ss]tood)[ -]in\b`)
	query    = regexp.MustCompile(`^\s*(ALTER TABLE|CREATE|FROM|INSERT INTO|SELECT|UPDATE|WITH \w+ AS) `)
	template = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

	forPrograms = []string{
		"/v1/hosts", "host %d", "%s (host %d)", `^(?:(.+) \(host (\d+)\)|host (\d+))$`,
		"host.checked", "host.not-taken", "host.refused", "host.replaced", "host.seen", "host.set-aside", "host.",
		"hosts INSERT", "hosts SELECT", "hosts UPDATE",
		"%s %q must be an origin (scheme, host, optional port; no path)",
	}

	otherThings = strings.NewReplacer(
		"reachable from the host. It publishes on a free port it picks below the host's ephemeral range", "",
		`"published port not reachable from the host": the host's`, "",
		"A Git host stores code", "",
		"only to the host of `SATELLE_FACTORY_URL`", "",
		"a stand-in for the sign-in service", "",
	)
)

func oldWordsOfGo(name, source string) ([]string, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.Field:
			n.Tag = nil
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return false
			}
			text, _ := strconv.Unquote(n.Value)
			if !slices.Contains(forPrograms, text) && !query.MatchString(text) {
				found = append(found, oldWordsOf(files.Position(n.Pos()).String(), text)...)
			}
		}
		return true
	})
	return found, nil
}

func oldWordsOf(where, text string) (found []string) {
	for _, at := range oldWord.FindAllStringIndex(text, -1) {
		found = append(found, where+": "+strconv.Quote(text[max(0, at[0]-40):min(len(text), at[1]+40)]))
	}
	return found
}

func oldWordsOfDocument(where, text string) []string {
	return oldWordsOf(where, otherThings.Replace(strings.Join(strings.Fields(text), " ")))
}

func TestAC5NoTextForPeopleUsesAnOldWord(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, dir := range []string{"cmd/satelle", "cmd/satelle-hub", "cmd/satelle-server", "cmd/satelle-site", "cloud", "engine", "host", "ledger", "site", "web"} {
		texts := 0
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if slices.Contains([]string{"testdata", "cloudtest", "oidctest"}, d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			name, _ := filepath.Rel(root, path)
			var found []string
			switch {
			case strings.HasSuffix(path, ".html"):
				found = oldWordsOf(name, template.ReplaceAllString(read(path), ""))
			case strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go"):
				found, err = oldWordsOfGo(name, read(path))
			default:
				return nil
			}
			texts++
			for _, f := range found {
				t.Errorf("AC5: %s", f)
			}
			return err
		})
		if err != nil || texts == 0 {
			t.Errorf("AC5: %d files of %s were read: %v", texts, dir, err)
		}
	}
	for _, name := range []string{"SPEC.md", "SUBSTRATE.md", "RUN.md", "HOSTING.md"} {
		for _, f := range oldWordsOfDocument(name, read(filepath.Join(root, "docs", name))) {
			t.Errorf("AC3 AC5: %s", f)
		}
	}
}

func TestAC5TheCheckFindsAnOldWordAndSparesWhatProgramsRead(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]int{
		`"this host is prime"`:                    1,
		`"%d hosts"`:                              1,
		`"\nhosts"`:                               1,
		"`Hosts\nand a host`":                     2,
		`"it stands in for coder"`:                1,
		`"a stand-in"`:                            1,
		`"who stood in"`:                          1,
		`"read cloud.hosts: a host is gone"`:      2,
		`"host.checked"`:                          0,
		`"SELECT host FROM cloud.hosts"`:          0,
		`"this machine stands by, the localhost"`: 0,
		`"it takes over"`:                         0,
	} {
		found, err := oldWordsOfGo("sample.go", "package sample\nimport \"host\"\ntype t struct { H int `json:\"host\"` }\nvar host = "+text+"\n")
		if err != nil || len(found) != want {
			t.Errorf("AC5: %s has %d old words and not %d: %q %v", text, len(found), want, found, err)
		}
	}
	for text, want := range map[string]int{"A busy\nhost.": 1, "It stands\nin for it.": 1, "A Git host stores code and\nfiles.": 0} {
		if found := oldWordsOfDocument("sample.md", text); len(found) != want {
			t.Errorf("AC5: %q has the old words %q", text, found)
		}
	}
}

func TestAC3SpecNamesMachineAndFallbackOnce(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "SPEC.md"))
	if err != nil {
		t.Fatal(err)
	}
	spec := string(data)
	terms, _, found := strings.Cut(spec, "\n## Who owns what\n")
	if !found {
		t.Fatal("AC3: SPEC has no section on who owns what")
	}
	for _, want := range []string{
		"A machine is a computer that works for a factory.",
		"A fallback is the agent that takes over from another one while that one is at its limit.",
	} {
		if strings.Count(terms, want) != 1 || strings.Count(spec, want) != 1 {
			t.Errorf("AC3: SPEC does not say once, where it defines terms: %s", want)
		}
	}
}
