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
		"host", "host.asked-again", "host.checked", "host.led", "host.not-taken", "host.refused", "host.removed", "host.replaced", "host.seen", "host.set-aside", "host.",
		"hosts INSERT", "hosts SELECT", "hosts UPDATE",
		"hosts.yml",
		"agent-host", "agent-host/sessions/ID", "agent-host/session-leases/ID.lock", "agent-host/session-writers/ID.lock", "agent-host/last-heads/ID.json",
		`(?m)^\[hostStorage\] seeded host-native storage for session (\S+)`,
		"%s %q must be an origin (scheme, host, optional port; no path)",
	}

	otherThings = strings.NewReplacer(
		"reachable from the host. It publishes on a free port it picks below the host's ephemeral range", "",
		`"published port not reachable from the host": the host's`, "",
		"only to the host of `SATELLE_FACTORY_URL`", "",
		"`host`, the only address that the token is for", "",
		"`agent-host`", "",
		"`agent-host/", "`",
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

func oldWordsUnder(root, dir string) (found []string, texts int, err error) {
	err = filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains([]string{"testdata", "cloudtest", "hosttest", "oidctest"}, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		page, program := strings.HasSuffix(path, ".html"), strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go")
		if !page && !program {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		texts++
		name, _ := filepath.Rel(root, path)
		if page {
			found = append(found, oldWordsOf(name, template.ReplaceAllString(string(data), ""))...)
			return nil
		}
		words, err := oldWordsOfGo(name, string(data))
		found = append(found, words...)
		return err
	})
	return found, texts, err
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
	for _, dir := range []string{"cmd/satelle", "cmd/satelle-hub", "cmd/satelle-server", "cloud", "engine", "host", "ledger", "web"} {
		found, texts, err := oldWordsUnder(root, dir)
		for _, f := range found {
			t.Errorf("AC5: %s", f)
		}
		if err != nil || texts == 0 {
			t.Errorf("AC5: %d files of %s were read: %v", texts, dir, err)
		}
	}
	for _, name := range []string{"FACTORY.md", "START.md", "PRINCIPLES.md", "SUBSTRATE.md", "RUN.md", "MACHINES.md", "HOSTING.md"} {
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
	root := t.TempDir()
	for _, below := range []string{"host/work", "host/hosttest"} {
		if err := os.MkdirAll(filepath.Join(root, below), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, below, "say.go"), []byte("package sample\n\nvar says = \"this host is prime\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if found, texts, err := oldWordsUnder(root, "host"); err != nil || texts != 1 || len(found) != 1 || !strings.HasPrefix(found[0], "host/work/say.go:3:") {
		t.Errorf("AC5: a package below has the old words %q in %d texts: %v", found, texts, err)
	}
	for text, want := range map[string]int{"A busy\nhost.": 1, "It stands\nin for it.": 1, "Only to the host of\n`SATELLE_FACTORY_URL`.": 1, "It goes only to the host of\n`SATELLE_FACTORY_URL`.": 0} {
		if found := oldWordsOfDocument("sample.md", text); len(found) != want {
			t.Errorf("AC5: %q has the old words %q", text, found)
		}
	}
}
