package main

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Bound struct {
	File   string
	Line   int
	Func   string
	Reason string
}

func (b Bound) String() string {
	return fmt.Sprintf("%s:%d %s %s", b.File, b.Line, b.Func, b.Reason)
}

func BuiltWithoutRace(f *ast.File) bool {
	for _, group := range f.Comments {
		if group.Pos() >= f.Package {
			break
		}
		for _, c := range group.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err == nil && excludesRace(expr) {
				return true
			}
		}
	}
	return false
}

func excludesRace(expr constraint.Expr) bool {
	switch e := expr.(type) {
	case *constraint.NotExpr:
		tag, ok := e.X.(*constraint.TagExpr)
		return ok && tag.Tag == "race"
	case *constraint.AndExpr:
		return excludesRace(e.X) || excludesRace(e.Y)
	}
	return false
}

func Bounds(fset *token.FileSet, f *ast.File) []Bound {
	var out []Bound
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		at := func(n ast.Node, reason string) {
			pos := fset.Position(n.Pos())
			out = append(out, Bound{File: pos.Filename, Line: pos.Line, Func: fn.Name.Name, Reason: reason})
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if name := qualified(sel); name == "runtime.ReadMemStats" || name == "testing.AllocsPerRun" {
					at(n, "measures allocation with "+name)
				}
			}
			return true
		})
		for _, b := range elapsedBounds(fn.Body) {
			at(b, "bounds the elapsed time it measures with time.Since")
		}
	}
	return out
}

func elapsedBounds(body *ast.BlockStmt) []ast.Node {
	elapsed := map[string]bool{}
	returns := map[string][]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		if len(as.Lhs) == len(as.Rhs) {
			for i, rhs := range as.Rhs {
				if lit, ok := rhs.(*ast.FuncLit); ok {
					returns[exprKey(as.Lhs[i])] = elapsedResults(lit)
				} else if measuresElapsed(rhs, elapsed) {
					elapsed[exprKey(as.Lhs[i])] = true
				}
			}
			return true
		}
		if call, ok := as.Rhs[0].(*ast.CallExpr); ok && len(as.Rhs) == 1 {
			results := returns[exprKey(call.Fun)]
			for i, lhs := range as.Lhs {
				if i < len(results) && results[i] {
					elapsed[exprKey(lhs)] = true
				}
			}
		}
		return true
	})
	var out []ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		bin, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		switch bin.Op {
		case token.GTR, token.GEQ:
			if measuresElapsed(bin.X, elapsed) {
				out = append(out, bin)
			}
		case token.LSS, token.LEQ:
			if measuresElapsed(bin.Y, elapsed) {
				out = append(out, bin)
			}
		}
		return true
	})
	return out
}

func elapsedResults(lit *ast.FuncLit) []bool {
	var out []bool
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		if _, nested := n.(*ast.FuncLit); nested {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		for i, r := range ret.Results {
			for len(out) <= i {
				out = append(out, false)
			}
			out[i] = out[i] || measuresElapsed(r, nil)
		}
		return true
	})
	return out
}

func measuresElapsed(e ast.Expr, elapsed map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && qualified(sel) == "time.Since" {
				found = true
			}
		case *ast.FuncLit:
			return false
		case *ast.Ident, *ast.SelectorExpr:
			if elapsed[exprKey(x.(ast.Expr))] {
				found = true
			}
		}
		return !found
	})
	return found
}

func qualified(sel *ast.SelectorExpr) string {
	if id, ok := sel.X.(*ast.Ident); ok {
		return id.Name + "." + sel.Sel.Name
	}
	return ""
}

func exprKey(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		if x.Name == "_" {
			return ""
		}
		return x.Name
	case *ast.SelectorExpr:
		if base := exprKey(x.X); base != "" {
			return base + "." + x.Sel.Name
		}
	}
	return ""
}

func UnconstrainedBounds(root string) ([]Bound, error) {
	var out []Bound
	fset := token.NewFileSet()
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
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, filepath.ToSlash(rel), src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if !BuiltWithoutRace(f) {
			out = append(out, Bounds(fset, f)...)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out, err
}
