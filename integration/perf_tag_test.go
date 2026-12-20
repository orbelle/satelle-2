package integration

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var measures = regexp.MustCompile(strings.Join([]string{`time\.Since\(`, `time\.Now\(\)\.Sub\(`, `runtime\.ReadMem` + `Stats`, `Get` + `rusage`,
	`testing\.AllocsPerRun`, `testing\.Benchmark\(`, `"github\.com/orbelle/satelle/v2/internal/` + `perf"`}, "|"))

func untaggedMeasures(dir, name string, src []byte) ([]string, error) {
	ok, err := build.Default.MatchFile(dir, name)
	if err != nil || !ok {
		return nil, err
	}
	var found []string
	for i, line := range strings.Split(string(src), "\n") {
		if m := measures.FindString(line); m != "" {
			found = append(found, name+":"+strconv.Itoa(i+1)+": "+m)
		}
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
			for _, at := range clockSubtractions(fn.Body) {
				found = append(found, name+":"+strconv.Itoa(fset.Position(at).Line)+": Sub of a time.Now() reading")
			}
		}
	}
	return found, nil
}

func clockSubtractions(body *ast.BlockStmt) []token.Pos {
	read := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, rhs := range n.Rhs {
					if fromTheClock(rhs) {
						read[nameOf(n.Lhs[i])] = true
					}
				}
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, v := range n.Values {
					if fromTheClock(v) {
						read[n.Names[i].Name] = true
					}
				}
			}
		case *ast.KeyValueExpr:
			if fromTheClock(n.Value) {
				read[nameOf(n.Key)] = true
			}
		}
		return true
	})
	delete(read, "")
	var at []token.Pos
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Sub" {
			return true
		}
		if read[nameOf(sel.X)] || read[nameOf(call.Args[0])] || fromTheClock(sel.X) || fromTheClock(call.Args[0]) {
			at = append(at, call.Pos())
		}
		return true
	})
	return at
}

func fromTheClock(e ast.Expr) bool {
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "time" && sel.Sel.Name == "Now" {
			return true
		}
		e = sel.X
	}
}

func nameOf(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.IndexExpr:
		return nameOf(e.X)
	case *ast.ParenExpr:
		return nameOf(e.X)
	case *ast.StarExpr:
		return nameOf(e.X)
	}
	return ""
}

func TestAC1NoTestBuiltWithoutThePerfTagMeasuresWallTimeCPUTimeOrAllocation(t *testing.T) {
	t.Parallel()
	root := ".."
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines, err := untaggedMeasures(filepath.Dir(path), d.Name(), src)
		for _, l := range lines {
			found = append(found, filepath.Join(filepath.Dir(path), l))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("AC1: %s measures in a test go test runs without the perf tag; move it behind //go:build perf and report it with internal/perf", f)
	}
}

func TestAC1TheMeasureCheckFlagsAnUntaggedTestAndSparesAPerfTaggedOne(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	body := "\nimport \"time\"\n\nfunc TestX(t *testing.T) {\n\tstart := time.Now()\n\t_ = time." + "Since(start)\n}\n"
	for _, c := range []struct {
		name, src string
		flagged   bool
	}{
		{"cost_test.go", "package x\n" + body, true},
		{"cost_linux_test.go", "package x\n" + body, true},
		{"cost_perf_test.go", "//go:build perf\n\npackage x\n" + body, false},
		{"cost_linux_perf_test.go", "//go:build linux && perf\n\npackage x\n" + body, false},
		{"alloc_test.go", "package x\n\nfunc f() { runtime.ReadMem" + "Stats(&ms) }\n", true},
		{"report_test.go", "package x\n\nimport \"github.com/orbelle/satelle/v2/internal/" + "perf\"\n", true},
		{"clock_test.go", "package x\n\nfunc f() { at = at.Add(time.Second) }\n", false},
		{"elapsed_test.go", "package x\n\nfunc f() {\n\tcommitted := time.Now()\n\tif late := finished[0].Sub(committed); late > time.Second {\n\t}\n}\n", true},
		{"field_test.go", "package x\n\nfunc f() {\n\tgo func() { out <- polled{at: time.Now()} }()\n\tp := <-out\n\t_ = p.at.Sub(began)\n}\n", true},
		{"slot_test.go", "package x\n\nfunc f() {\n\tvar began = time.Now().UTC()\n\tfinished[i] = time.Now()\n\t_ = end.Sub(began)\n}\n", true},
		{"window_test.go", "package x\n\nfunc f(from, to time.Time) bool { return to.Sub(from) == time.Hour }\n", false},
		{"expiry_test.go", "package x\n\nfunc f() { _ = g.Expires.Sub(g.Created); _, _ = fs.Sub(packs, \"p\") }\n", false},
		{"elapsed_perf_test.go", "//go:build perf\n\npackage x\n\nfunc f() {\n\tcommitted := time.Now()\n\t_ = finished.Sub(committed)\n}\n", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, c.name), []byte(c.src), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := untaggedMeasures(dir, c.name, []byte(c.src))
		if err != nil {
			t.Fatal(err)
		}
		if (len(got) > 0) != c.flagged {
			t.Errorf("AC1: %s flagged %v, want %v", c.name, got, c.flagged)
		}
	}
}
