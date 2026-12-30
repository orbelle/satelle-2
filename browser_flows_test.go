package satelle

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var browserFlowTests = map[string][]string{
	"attachments_test.go": {"TestAPictureThatIsPastedIntoAnAnswerReachesTheWorkThatGoesOn"},
	"client_test.go":      {"TestAnAIClientRaisesAStoryAndReadsHowItGoes"},
	"smoke_test.go":       {"TestAnOperatorTestsTheServicesWithOneCommandAndReadsWhatEachPageTook"},
	"web_test.go":         {"TestAPersonSignsInJoinsRaisesAStoryAndSeesItReleasedOnTheWeb", "TestAnOperatorChangesHowMuchAMachineTakesAtATerminalAndReadsItOnTheWeb", "TestAnOperatorDecidesOnTheWebAndTheStoryGoesOn"},
}

func TestBrowserFlowTestsRunInTheIntegrationStepAC5(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	for file, tests := range browserFlowTests {
		f, err := parser.ParseFile(fset, filepath.Join("integration", file), nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name.Name != "integration" {
			t.Errorf("AC5: %s is package %s, outside go test ./integration", file, f.Name.Name)
		}
		for _, g := range f.Comments {
			for _, c := range g.List {
				if constraint.IsGoBuild(c.Text) || constraint.IsPlusBuild(c.Text) {
					t.Errorf("AC5: %s has a build constraint %q", file, c.Text)
				}
			}
		}
		declared := map[string]*ast.FuncDecl{}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
				declared[fn.Name.Name] = fn
			}
		}
		for _, name := range tests {
			fn, ok := declared[name]
			if !ok {
				t.Errorf("AC5: %s declares no %s", file, name)
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Skip" || sel.Sel.Name == "Skipf" || sel.Sel.Name == "SkipNow" || sel.Sel.Name == "Short") {
					t.Errorf("AC5: %s may skip itself (%s) at %s", name, sel.Sel.Name, fset.Position(sel.Pos()))
				}
				return true
			})
		}
	}
}

func TestNoIntegrationTestSetsOriginByHandAC1(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join("integration", "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list the tests: %v", err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			key, lit := call.Args[0].(*ast.BasicLit)
			if ok && lit && (sel.Sel.Name == "Set" || sel.Sel.Name == "Add") && strings.EqualFold(strings.Trim(key.Value, "`\""), "origin") {
				t.Errorf("AC1: %s sets Origin by hand; a browser flow posts with browsertest, which derives it", fset.Position(call.Pos()))
			}
			return true
		})
	}
}
