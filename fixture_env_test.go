package satelle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

var hostEnvironUnchanged = map[string]bool{"env_test.go TestMain": true}

var commandBuilders = map[string]bool{"env_test.go fixtureCommand": true, "env_test.go toolchainCommand": true}

func isCommandCall(n ast.Node, execNames map[string]bool) (*ast.CallExpr, bool) {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext") {
		return nil, false
	}
	id, ok := sel.X.(*ast.Ident)
	return call, ok && execNames[id.Name]
}

func withinOneFunction(body ast.Node, visit func(ast.Node)) {
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		visit(n)
		_, nested := n.(*ast.FuncLit)
		return !nested || n == body
	})
}

func commandsWithoutEnv(fset *token.FileSet, body ast.Node, execNames map[string]bool) []string {
	withEnv := map[string]bool{}
	withinOneFunction(body, func(n ast.Node) {
		if as, ok := n.(*ast.AssignStmt); ok {
			for _, lhs := range as.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Env" {
					if id, ok := sel.X.(*ast.Ident); ok {
						withEnv[id.Name] = true
					}
				}
			}
		}
	})
	var bare []string
	assigned := map[*ast.CallExpr]bool{}
	withinOneFunction(body, func(n ast.Node) {
		if lit, ok := n.(*ast.FuncLit); ok && lit != body {
			bare = append(bare, commandsWithoutEnv(fset, lit.Body, execNames)...)
			return
		}
		if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 {
			if call, ok := isCommandCall(as.Rhs[0], execNames); ok {
				assigned[call] = true
				if id, ok := as.Lhs[0].(*ast.Ident); ok && withEnv[id.Name] {
					return
				}
				bare = append(bare, position(fset, call.Pos()))
			}
		}
		if call, ok := isCommandCall(n, execNames); ok && !assigned[call] {
			bare = append(bare, position(fset, call.Pos()))
		}
	})
	return bare
}

func position(fset *token.FileSet, pos token.Pos) string {
	p := fset.Position(pos)
	return filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line)
}

func hostEnvironUses(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var uses []string
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		packages := map[string]bool{}
		execNames := map[string]bool{}
		for _, imp := range file.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p != "os" && p != "syscall" && p != "os/exec" {
				continue
			}
			local := path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			if p == "os/exec" {
				execNames[local] = true
			} else {
				packages[local] = true
			}
		}
		for _, decl := range file.Decls {
			fn, isFunc := decl.(*ast.FuncDecl)
			if isFunc && fn.Body != nil && !(fn.Recv == nil && commandBuilders[filepath.Base(name)+" "+fn.Name.Name]) {
				uses = append(uses, commandsWithoutEnv(fset, fn.Body, execNames)...)
			}
			if isFunc && fn.Recv == nil && hostEnvironUnchanged[filepath.Base(name)+" "+fn.Name.Name] {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Environ" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && packages[id.Name] {
					uses = append(uses, position(fset, sel.Pos()))
				}
				return true
			})
		}
	}
	return uses
}

func TestAC3TheEnvironCheckFailsOnACommandBuiltFromOrInheritingTheHostEnvironment(t *testing.T) {
	t.Parallel()
	dir := testutil.TempDir(t)
	writeFile(t, filepath.Join(dir, "run_test.go"), `package integration

import (
	"context"
	"os"
	run "os/exec"
	sys "syscall"
)

func start(bin string) {
	cmd := run.Command(bin)
	cmd.Env = append(os.Environ(), "HOME=/x")
	other := run.Command(bin)
	other.Env = sys.Environ()
	_, _ = cmd, other
}

func TestMain() {
	_ = os.Environ
}

func inherits(bin string) {
	bare := run.Command(bin)
	_ = bare.Run()
	_ = run.CommandContext(context.Background(), bin).Run()
	built := run.Command(bin)
	built.Env = []string{"HOME=/x"}
	go func() {
		_ = run.Command(bin).Run()
		bare := run.Command(bin)
		_ = bare.Run()
	}()
	_ = built.Run()
}
`)
	writeFile(t, filepath.Join(dir, "env_test.go"), `package integration

import (
	"os"
	"os/exec"
)

func TestMain() {
	for range os.Environ() {
	}
}

func fixtureCommand(name string) *exec.Cmd {
	return exec.Command(name)
}
`)
	want := []string{"run_test.go:12", "run_test.go:14", "run_test.go:19", "run_test.go:23", "run_test.go:25", "run_test.go:29", "run_test.go:30"}
	if got := hostEnvironUses(t, dir); !slices.Equal(got, want) {
		t.Fatalf("the check found %v, want %v", got, want)
	}
}

func TestAC3NoCommandOfTheIntegrationPackageIsBuiltFromTheHostEnvironment(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"integration", "."} {
		if uses := hostEnvironUses(t, dir); len(uses) != 0 {
			t.Errorf("a command is built from or inherits the host environment in %s at %v: build it with fixtureCommand or commandEnv, or toolchainCommand for the Go toolchain", dir, uses)
		}
	}
}
