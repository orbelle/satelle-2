package satelle

import (
	"go/ast"
	"strconv"
	"strings"
	"testing"
)

func TestAC1NoIntegrationTestChoosesThePortOfAServer(t *testing.T) {
	t.Parallel()
	text := func(e ast.Expr) string {
		lit, ok := e.(*ast.BasicLit)
		if !ok {
			return ""
		}
		s, _ := strconv.Unquote(lit.Value)
		return s
	}
	free := map[ast.Expr]bool{}
	for name, file := range testFiles(t, "integration") {
		ast.Inspect(file, func(n ast.Node) bool {
			var list []ast.Expr
			switch n := n.(type) {
			case *ast.CallExpr:
				list = n.Args
			case *ast.CompositeLit:
				list = n.Elts
			case *ast.BasicLit:
				if flag := text(n); (strings.HasPrefix(flag, "--addr") || strings.HasPrefix(flag, "--metrics-addr")) && !free[n] {
					t.Errorf("AC1: %s gives a server %s with an address that is not the literal 127.0.0.1:0", name, flag)
				}
			}
			for k := 1; k < len(list); k++ {
				if flag := text(list[k-1]); (flag == "--addr" || flag == "--metrics-addr") && text(list[k]) == "127.0.0.1:0" {
					free[list[k-1]] = true
				}
			}
			return true
		})
	}
	if len(free) == 0 {
		t.Error("AC1: no integration test starts a server")
	}
}
