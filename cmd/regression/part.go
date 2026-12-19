package main

import (
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const integrationDir = "integration"

func isTest(fn *ast.FuncDecl) bool {
	name := fn.Name.Name
	if fn.Recv != nil || !strings.HasPrefix(name, "Test") {
		return false
	}
	if rest := name[len("Test"):]; rest != "" {
		if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLower(r) {
			return false
		}
	}
	params := fn.Type.Params.List
	if len(params) != 1 || len(params[0].Names) > 1 || fn.Type.Results != nil {
		return false
	}
	star, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "T"
}

func IntegrationTests(root string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(root, integrationDir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && isTest(fn) {
				seen[fn.Name.Name] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("no test in %s", filepath.Join(root, integrationDir))
	}
	return names, nil
}

func Packages(root string) ([]string, error) {
	out, err := commandIn(root, "go", "list", "-f", "{{.ImportPath}} {{.Dir}}", "./...")
	if err != nil {
		return nil, err
	}
	integration, err := filepath.Abs(filepath.Join(root, integrationDir))
	if err != nil {
		return nil, err
	}
	var pkgs []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		path, dir, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if dir != integration {
			pkgs = append(pkgs, path)
		}
	}
	if len(pkgs) == 0 {
		return nil, errors.New("go list found no package")
	}
	return pkgs, nil
}

func PartArgs(root string, part, of int) ([]string, error) {
	if of < 2 || part < 1 || part > of {
		return nil, fmt.Errorf("part %d of %d: want 1 <= part <= of and of >= 2", part, of)
	}
	if part == 1 {
		return Packages(root)
	}
	tests, err := IntegrationTests(root)
	if err != nil {
		return nil, err
	}
	var mine []string
	for i, name := range tests {
		if i%(of-1) == part-2 {
			mine = append(mine, name)
		}
	}
	if len(mine) == 0 {
		return nil, fmt.Errorf("part %d of %d holds no integration test", part, of)
	}
	return []string{"-run", "^(" + strings.Join(mine, "|") + ")$", "./" + integrationDir}, nil
}

func partCommand(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("part", flag.ContinueOnError)
	part := fs.Int("part", 0, "the part to print, from 1")
	of := fs.Int("of", 0, "the number of parts")
	root := fs.String("root", ".", "the module's root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	out, err := PartArgs(*root, *part, *of)
	if err != nil {
		return err
	}
	for _, arg := range out {
		fmt.Fprintln(stdout, arg)
	}
	return nil
}
