package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

type area struct {
	name string
	dirs []string
}

var areas = []area{
	{"Workflows and stories", []string{"engine", "staff"}},
	{"Machines and agents", []string{"host", "host/factory", "host/work", "host/share", "host/lead", "host/placing", "cloud/offers"}},
	{"Commands and the screen", []string{"cmd/satelle", "cloud/query"}},
	{"The public site", []string{"cloud/blog", "cloud/web/public_test.go", "web/assets"}},
	{"Pages and AI clients", []string{"cloud/pages", "cloud/web"}},
	{"Server, hub and sign-in", []string{"cloud", "cloud/blob", "cloud/client", "cloud/github", "cloud/machine", "cloud/post", "cloud/service", "cloud/slack", "cloud/store", "cmd/satelle-server", "cmd/satelle-hub"}},
	{"The ledger", []string{"ledger"}},
	{"Whole paths, from the first command to the result", []string{"integration"}},
	{"Releases", []string{"cmd/dist", "cmd/images", "cmd/smoke", "cmd/validate-release"}},
}

var apart = []string{".", "internal", "cloud/cloudtest", "cloud/oidctest", "cmd/with-postgres", "cmd/behaviours", "cmd/overlap", "integration/env_test.go"}

var helpers = []string{"TestMain", "TestARunThatIsToBeKilled"}

var (
	mark    = regexp.MustCompile(`AC\d+`)
	bounds  = []*regexp.Regexp{regexp.MustCompile(`([A-Z])([A-Z][a-z])`), regexp.MustCompile(`([a-z0-9])([A-Z])`), regexp.MustCompile(`([a-z])(\d)`)}
	initial = regexp.MustCompile(`^[A-Z][A-Z0-9]+$`)
	proper  = []string{"Satelle", "Git", "Postgres"}
)

func main() {
	if err := list(os.Stdout, os.DirFS(".")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func within(name string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		return name == dir || path.Dir(name) == dir || strings.HasPrefix(name, dir+"/") && dir == "internal"
	})
}

func inWords(test string) string {
	name := mark.ReplaceAllString(strings.TrimPrefix(test, "Test"), "")
	for _, bound := range bounds {
		name = bound.ReplaceAllString(name, "$1 $2")
	}
	words := strings.Fields(name)
	for i, word := range words {
		if i > 0 && !initial.MatchString(word) && !slices.Contains(proper, word) {
			words[i] = strings.ToLower(word)
		}
	}
	return strings.Join(words, " ")
}

func behaviours(tree fs.FS) (map[string][]string, error) {
	found := map[string][]string{}
	err := fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, "_test.go") || within(name, apart) {
			return nil
		}
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, data, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(areas, func(a area) bool { return within(name, a.dirs) })
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || slices.Contains(helpers, fn.Name.Name) {
				continue
			}
			if at < 0 {
				return fmt.Errorf("%s shows a behaviour and is in no area: name its package in cmd/behaviours", name)
			}
			found[areas[at].name] = append(found[areas[at].name], inWords(fn.Name.Name))
		}
		return nil
	})
	return found, err
}

func list(out io.Writer, tree fs.FS) error {
	found, err := behaviours(tree)
	if err != nil {
		return err
	}
	for i, a := range areas {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, a.name)
		slices.Sort(found[a.name])
		for _, said := range found[a.name] {
			fmt.Fprintln(out, "  "+said)
		}
	}
	return nil
}
