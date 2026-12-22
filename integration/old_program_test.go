package integration

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestAC1NoTestHereBuildsTheOldSatelle(t *testing.T) {
	t.Parallel()
	program := "cmd/" + "satelle"
	builds := []string{"./" + program, "../" + program, "-" + "release"}
	fset := token.NewFileSet()
	for _, dir := range []string{"integration", "acceptance"} {
		files, err := filepath.Glob(filepath.Join(repoRoot(t), dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("AC1: %s: %d files, %v", dir, len(files), err)
		}
		for _, name := range files {
			file, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if text, _ := strconv.Unquote(lit.Value); slices.Contains(builds, text) {
						t.Errorf("AC1: %s builds the old satelle with %q", fset.Position(lit.Pos()), text)
					}
				}
				return true
			})
		}
	}
}

func TestAC4TheRegistryListsExactlyTheTestsThereAre(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	src := filepath.Join(t.TempDir(), "src")
	if err := copyRepoTree(root, src); err != nil {
		t.Fatal(err)
	}
	generate := toolchainCommand("go", "run", "./cmd/testregistry", "-root", src)
	generate.Dir = root
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("AC4: testregistry: %v\n%s", err, out)
	}
	if mustRead(t, filepath.Join(src, "testregistry.tsv")) != mustRead(t, filepath.Join(root, "testregistry.tsv")) {
		t.Error("AC4: testregistry.tsv does not list exactly the tests there are: run go run ./cmd/testregistry")
	}
}
