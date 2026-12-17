package integration

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAC3OnlySatelleDevHoldsTheDatabaseCredential(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, p := range deps(t, root, "./cmd/satelle") {
		if strings.HasPrefix(p, "github.com/jackc/") || p == modulePath+"server/ledgerpg" {
			t.Errorf("AC3: cmd/satelle links a database client: %s", p)
		}
	}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel == "server" || rel == filepath.Join("cmd", "satelle-dev") || strings.HasPrefix(d.Name(), ".") && rel != "." || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.Contains(lit.Value, "DATABASE_URL") {
				t.Errorf("AC3: %s reads a database URL outside satelle-dev: %s", rel, lit.Value)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAC3SatelleDevTakesTheDatabaseURLOnlyFromItsEnvironment(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, flag := range []string{"--database-url", "--database", "--db"} {
		cmd := exec.Command("go", "run", "./cmd/satelle-dev", "serve", flag, "postgres://satelle:fixture-secret@127.0.0.1:1/satelle")
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "usage") || strings.Contains(string(out), "fixture-secret") {
			t.Errorf("AC3: satelle-dev serve %s: %v\n%s", flag, err, out)
		}
	}
}
