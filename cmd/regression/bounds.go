package main

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

type Bound struct {
	File string
	Line int
	What string
}

func isCall(e ast.Expr, pkg, name string) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

type clock struct {
	stamps  map[string]bool
	elapsed map[string]bool
}

func (c clock) stamp(e ast.Expr) bool {
	if isCall(e, "time", "Now") {
		return true
	}
	for {
		switch x := e.(type) {
		case *ast.IndexExpr:
			e = x.X
			continue
		case *ast.SelectorExpr:
			return c.stamps[x.Sel.Name]
		case *ast.Ident:
			return c.stamps[x.Name]
		}
		return false
	}
}

func (c clock) measures(e ast.Expr) bool {
	if isCall(e, "time", "Since") {
		return true
	}
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Sub" && len(call.Args) == 1 && (c.stamp(sel.X) || c.stamp(call.Args[0]))
}

func (c clock) mentions(e ast.Node) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found {
			return false
		}
		switch n := n.(type) {
		case *ast.Ident:
			found = c.elapsed[n.Name]
		case ast.Expr:
			found = c.measures(n)
		}
		return !found
	})
	return found
}

func failsTheTest(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow":
					found = true
				}
			}
		}
		return !found
	})
	return found
}

func (c clock) boundsFromAbove(b *ast.BinaryExpr) bool {
	switch b.Op {
	case token.GTR, token.GEQ:
		return c.mentions(b.X)
	case token.LSS, token.LEQ:
		return c.mentions(b.Y)
	}
	return false
}

func assigned(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.IndexExpr:
			e = x.X
			continue
		case *ast.SelectorExpr:
			return x.Sel.Name
		case *ast.Ident:
			return x.Name
		}
		return ""
	}
}

func clockOf(f *ast.File) clock {
	c := clock{stamps: map[string]bool{}, elapsed: map[string]bool{}}
	for _, into := range []func(ast.Expr) bool{func(rhs ast.Expr) bool { return isCall(rhs, "time", "Now") }, nil} {
		ast.Inspect(f, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != len(as.Rhs) {
				return true
			}
			for i, rhs := range as.Rhs {
				name := assigned(as.Lhs[i])
				switch {
				case name == "" || name == "_":
				case into != nil && into(rhs):
					c.stamps[name] = true
				case into == nil && c.measures(rhs):
					c.elapsed[name] = true
				}
			}
			return true
		})
	}
	return c
}

func polls(loop *ast.ForStmt) bool {
	return loop.Init == nil && loop.Post == nil
}

func boundsIn(fset *token.FileSet, f *ast.File) []Bound {
	var out []Bound
	at := func(n ast.Node, what string) {
		out = append(out, Bound{File: fset.Position(n.Pos()).Filename, Line: fset.Position(n.Pos()).Line, What: what})
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch {
		case isCall(asExpr(n), "runtime", "ReadMemStats"):
			at(n, "measures allocation (runtime.ReadMemStats)")
		case isCall(asExpr(n), "testing", "AllocsPerRun"):
			at(n, "bounds allocation (testing.AllocsPerRun)")
		}
		return true
	})
	clk := clockOf(f)
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		var walk func(n ast.Node, polling bool)
		walk = func(n ast.Node, polling bool) {
			ast.Inspect(n, func(c ast.Node) bool {
				if c == n {
					return true
				}
				switch c := c.(type) {
				case *ast.ForStmt:
					walk(c, polling || polls(c))
					return false
				case *ast.IfStmt:
					if !polling && failsTheTest(c.Body) {
						ast.Inspect(c.Cond, func(e ast.Node) bool {
							if b, ok := e.(*ast.BinaryExpr); ok && clk.boundsFromAbove(b) {
								at(b, "bounds elapsed time")
								return false
							}
							return true
						})
					}
				}
				return true
			})
		}
		walk(fn.Body, false)
	}
	return out
}

func asExpr(n ast.Node) ast.Expr {
	e, _ := n.(ast.Expr)
	return e
}

func LeftOutOfRaceBuilds(f *ast.File) bool {
	for _, group := range f.Comments {
		if group.Pos() >= f.Package {
			break
		}
		for _, c := range group.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			with := expr.Eval(func(string) bool { return true })
			without := expr.Eval(func(tag string) bool { return tag != "race" })
			return !with && without
		}
	}
	return false
}

func UnfencedBounds(root string) ([]Bound, error) {
	var out []Bound
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if LeftOutOfRaceBuilds(f) {
			return nil
		}
		out = append(out, boundsIn(fset, f)...)
		return nil
	})
	slices.SortFunc(out, func(a, b Bound) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	return out, err
}

func bounds(stdout io.Writer) error {
	found, err := UnfencedBounds(".")
	if err != nil {
		return err
	}
	for _, b := range found {
		fmt.Fprintf(stdout, "%s:%d: %s without a !race build constraint\n", b.File, b.Line, b.What)
	}
	if len(found) > 0 {
		return fmt.Errorf("%d bound(s) of time or allocation in test files the race detector builds", len(found))
	}
	return nil
}
