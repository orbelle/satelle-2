package integration

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var recordAPI = []string{"AttachRecord", "LatestRecords", "ReadRecord", "ReadRecords", "MissingRecordsCause", "StationRecords", "RecordsCause", "ValidRecordName"}

var recordTypes = []string{"Record", "RecordArgs", "RecordBody"}

func TestAC5KernelSourceNamesNoRecord(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..")
	fset := token.NewFileSet()
	var found []string
	named := func(n ast.Node, why string) {
		found = append(found, fset.Position(n.Pos()).String()+": "+why)
	}
	literal := func(e ast.Expr) (string, bool) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(lit.Value)
		return s, err == nil
	}
	nameOf := func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			return x.Sel.Name
		}
		return ""
	}
	recordFiles := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "testdata" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		base := filepath.Base(path)
		recordFile := strings.HasPrefix(base, "record") || base == "attach.go"
		if recordFile {
			recordFiles++
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if s, ok := literal(x); ok && recordFile && slices.Contains([]string{"plan", "risk", "plan-review"}, s) {
					named(x, "names record "+s)
				}
			case *ast.CallExpr:
				if slices.Contains(recordAPI, nameOf(x.Fun)) {
					for _, arg := range x.Args {
						if s, ok := literal(arg); ok {
							named(arg, nameOf(x.Fun)+" given the literal "+strconv.Quote(s))
						}
						if c, ok := arg.(*ast.CompositeLit); ok {
							for _, e := range c.Elts {
								if s, ok := literal(e); ok {
									named(e, nameOf(x.Fun)+" given the literal "+strconv.Quote(s))
								}
							}
						}
					}
				}
			case *ast.KeyValueExpr:
				key := nameOf(x.Key)
				if key == "Reads" {
					if c, ok := x.Value.(*ast.CompositeLit); ok && len(c.Elts) > 0 {
						named(x, "a station's reads set in source")
					}
				}
			case *ast.CompositeLit:
				if slices.Contains(recordTypes, nameOf(x.Type)) {
					for _, e := range x.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok && nameOf(kv.Key) == "Name" {
							if s, ok := literal(kv.Value); ok {
								named(kv, "a record named "+strconv.Quote(s))
							}
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if recordFiles < 4 {
		t.Fatalf("the record source was not searched: %d files", recordFiles)
	}
	if len(found) > 0 {
		t.Fatalf("the kernel gives a record name a meaning:\n%s", strings.Join(found, "\n"))
	}
}
