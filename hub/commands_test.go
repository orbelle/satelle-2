package hub

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"
)

func parsed(t *testing.T, path string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func appliedOperations(t *testing.T) []string {
	t.Helper()
	var ops []string
	for _, d := range parsed(t, "protocol.go").Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Apply" || fn.Recv == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			sw, ok := stmt.(*ast.SwitchStmt)
			if !ok || types.ExprString(sw.Tag) != "c.Op" {
				continue
			}
			for _, clause := range sw.Body.List {
				for _, e := range clause.(*ast.CaseClause).List {
					ops = append(ops, types.ExprString(e))
				}
			}
		}
	}
	return ops
}

func listedCommands(t *testing.T) []string {
	t.Helper()
	var listed []string
	ast.Inspect(parsed(t, "blank.go"), func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || spec.Names[0].Name != "Commands" {
			return true
		}
		for _, e := range spec.Values[0].(*ast.CompositeLit).Elts {
			listed = append(listed, types.ExprString(e))
		}
		return false
	})
	return listed
}

func TestAC1CommandsListsEveryOperationTheHubServes(t *testing.T) {
	ops, listed := appliedOperations(t), listedCommands(t)
	if len(ops) == 0 || len(listed) == 0 {
		t.Fatalf("AC1: found %d applied operations and %d listed commands", len(ops), len(listed))
	}
	for _, op := range ops {
		if !slices.Contains(listed, op) {
			t.Errorf("AC1: Command.Apply serves %s but GET %s does not list it", op, InfoPath)
		}
	}
}
