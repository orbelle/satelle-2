package satelle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var repositoryChecks = []string{
	"TestBrowserFlowTestsRunInTheIntegrationStepAC5",
	"TestNoIntegrationTestSetsOriginByHandAC1",
	"TestAC3OnlyTheServicesHoldADatabaseCredential",
	"TestAC3TheEnvironCheckFailsOnACommandBuiltFromOrInheritingTheHostEnvironment",
	"TestAC3NoCommandOfTheIntegrationPackageIsBuiltFromTheHostEnvironment",
	"TestAC1NoIntegrationTestChoosesThePortOfAServer",
	"TestIntegrationHasOneTestForEachPath",
	"TestAPathLooksOnlyWhereAUserDoes",
	"TestNoPathReadsSourceOrHowAProgramIsBuilt",
	"TestNoPathHasATimeLimitOfItsOwn",
	"TestOnlyTheSharedHelpersStartAndEndPrograms",
	"TestEachPathIsParallel",
	"TestNoFlyConfigInRepo",
	"TestVersionFileContract",
	"TestNoImageWorkflow",
	"TestNoLiveHubFlyAppReference",
	"TestPlatformChecksWorkflowContract",
	"TestTheHostingPageHoldsNoCommandOfFlyAndNoImageThatIsGone",
	"TestEverySettingOnTheHostingPageIsOneOfAService",
	"TestAC1TheOldProgramAndItsPackagesAreGone",
	"TestTheSpecificationIsGoneAndThePrinciplesAreThere",
	"TestNoProgramIsBuiltFromAWayInThatIsOnlyForTests",
	"TestAC4EveryPackageIsNeededByAProgramItsTestsOrItsTools",
	"TestAC4APackageThatOnlyUnneededPackagesUseIsFound",
	"TestAC3EveryModuleThatGoModRequiresIsUsed",
	"TestAC4NoScriptOrDocumentNamesWhatIsGone",
	"TestAC4TheCheckFindsWhatIsGoneAndSparesWhatIsThere",
	"TestNoFileCarriesANameThatIsGone",
	"TestTheCheckFindsAnOldReferenceAndSparesOtherText",
	"TestNoFileNamesWhatIsTheOwnersAndNoWorkflowNeedsASecret",
	"TestTheCheckFindsANameOfTheOwnerAndASecretAndSparesOtherText",
	"TestAC1NoTestBuiltWithoutThePerfTagMeasuresWallTimeCPUTimeOrAllocation",
	"TestAC1TheMeasureCheckFlagsAnUntaggedTestAndSparesAPerfTaggedOne",
	"TestAC1NoWorkflowScriptTestHelperOrBuildConstraintUsesTheRaceDetector",
	"TestAC1RaceSettingMatchesEveryFormItIsSearchedFor",
	"TestDotVersionHoldsTheReleaseLineAC1",
	"TestSatelleDevImageContract",
	"TestAC5TheHostingPageNamesARetiredImageOnlyAsRetired",
	"TestTheDocumentsNameTwoServicesAC10",
	"TestAC3NoMarkdownLinkPointsAtAMissingFile",
	"TestAC5NoTextForPeopleUsesAnOldWord",
	"TestAC5TheCheckFindsAnOldWordAndSparesWhatProgramsRead",
	"TestAC1MakeCheckRunsNoRaceDetectorAndFinishesWithinFifteenMinutes",
	"TestNoNameOfAFactoryAndNoCommentIsInTheCode",
	"TestOnlyTheAdaptersNameAnAgentProgram",
}

func testFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil || len(names) == 0 {
		t.Fatalf("%s holds %d test files (%v)", dir, len(names), err)
	}
	files := map[string]*ast.File{}
	for _, name := range names {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = file
	}
	return files
}

func TestTheChecksOfTheRepositoryAreAtTheRootOfTheModule(t *testing.T) {
	t.Parallel()
	declared := func(dir string) map[string]bool {
		found := map[string]bool{}
		for _, file := range testFiles(t, dir) {
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
					found[fn.Name.Name] = true
				}
			}
		}
		return found
	}
	root, integration := declared("."), declared("integration")
	for _, name := range repositoryChecks {
		if !root[name] {
			t.Errorf("AC1: the package at the root of the module lacks %s", name)
		}
		if integration[name] {
			t.Errorf("AC1: %s is in integration, which the unit gate does not run", name)
		}
	}
}

func allowedImport(path string) bool {
	if own, ok := strings.CutPrefix(path, modulePath); ok {
		return own == "internal/testutil" || own == "internal/release" || own == "engine"
	}
	if path == "github.com/pelletier/go-toml/v2" {
		return true
	}
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") && path != "net" && path != "database/sql" && !strings.HasPrefix(path, "net/http")
}

func TestACheckOfTheRepositoryMayImportNothingThatBringsADatabaseDockerOrTheNetwork(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		"strings":                                  true,
		modulePath + "engine":                      true,
		modulePath + "internal/testutil":           true,
		"github.com/pelletier/go-toml/v2":          true,
		"net":                                      false,
		"net/http":                                 false,
		"database/sql":                             false,
		modulePath + "host":                        false,
		modulePath + "host/factory":                false,
		modulePath + "ledger":                      false,
		modulePath + "internal/pgtest":             false,
		"github.com/jackc/pgx/v5":                  false,
		"github.com/pelletier/go-toml/v2/unstable": false,
	} {
		if got := allowedImport(path); got != want {
			t.Errorf("the import of %s is allowed: %v, want %v", path, got, want)
		}
	}
}

func onlyReads(args []ast.Expr) bool {
	var words []string
	for _, arg := range args {
		word := ""
		if lit, ok := arg.(*ast.BasicLit); ok {
			word, _ = strconv.Unquote(lit.Value)
		}
		words = append(words, word)
	}
	if len(words) < 2 {
		return false
	}
	return words[0] == "go" && words[1] == "list" ||
		words[0] == "git" && (words[1] == "ls-files" || len(words) > 3 && words[1] == "-C" && words[3] == "ls-files")
}

func TestTheChecksOfTheRepositoryNeedNoDatabaseDockerOrNetwork(t *testing.T) {
	t.Parallel()
	for name, file := range testFiles(t, ".") {
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if !allowedImport(path) || path == "os/exec" && name != "env_test.go" {
				t.Errorf("AC3: %s imports %s", name, path)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "toolchainCommand" && !onlyReads(call.Args) {
				t.Errorf("AC3: %s runs a command that is neither go list nor git ls-files", name)
			}
			return true
		})
	}
}
