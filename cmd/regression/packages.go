package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

const modulePath = "github.com/orbelle/satelle/v2"

var ConcurrentRoots = []string{"driver", "hub", "server", "gate", "replica", "factory"}

var UnracedRoots = []string{"integration", "acceptance"}

type Split struct {
	Race  []string
	Plain []string
}

func under(rel string, roots []string) bool {
	for _, root := range roots {
		if rel == root || strings.HasPrefix(rel, root+"/") {
			return true
		}
	}
	return false
}

func StartsGoroutines(dir string, files []string) (bool, error) {
	fset := token.NewFileSet()
	for _, name := range files {
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return false, err
		}
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			if _, ok := n.(*ast.GoStmt); ok {
				found = true
			}
			return !found
		})
		if found {
			return true, nil
		}
	}
	return false, nil
}

func SplitPackages(root string) (Split, error) {
	out, err := commandIn(root, "go", "list", "-e", "-f", "{{.ImportPath}}\t{{.Dir}}\t{{join .GoFiles \" \"}}", "./...")
	if err != nil {
		return Split{}, err
	}
	var s Split
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) != 3 {
			return Split{}, fmt.Errorf("go list: unexpected line %q", scanner.Text())
		}
		path, dir := fields[0], fields[1]
		rel := strings.TrimPrefix(strings.TrimPrefix(path, modulePath), "/")
		concurrent := false
		switch {
		case under(rel, UnracedRoots):
		case under(rel, ConcurrentRoots):
			concurrent = true
		default:
			if concurrent, err = StartsGoroutines(dir, strings.Fields(fields[2])); err != nil {
				return Split{}, err
			}
		}
		if concurrent {
			s.Race = append(s.Race, path)
		} else {
			s.Plain = append(s.Plain, path)
		}
	}
	slices.Sort(s.Race)
	slices.Sort(s.Plain)
	return s, scanner.Err()
}

func packages(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("packages", flag.ContinueOnError)
	race := fs.Bool("race", false, "list the packages the race detector runs over")
	plain := fs.Bool("plain", false, "list the packages that run without the race detector")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *race == *plain {
		return fmt.Errorf("packages needs one of -race and -plain")
	}
	s, err := SplitPackages(".")
	if err != nil {
		return err
	}
	list := s.Plain
	if *race {
		list = s.Race
	}
	for _, p := range list {
		fmt.Fprintln(stdout, p)
	}
	return nil
}
