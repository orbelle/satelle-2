package satelle

import (
	"cmp"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const startsAContainer = "dockerRun"

var paths = []string{
	"TestAMachineTakesANewReleaseWhileAnAgentWorks",
	"TestAMachineWithNobodyPresentBecomesAWorkerDoesAStoryAndLeaves",
	"TestAPersonInstallsSatelleReplacesAnOlderOneAndUpdatesIt",
	"TestAPersonSignsInJoinsRaisesAStoryAndSeesItReleasedOnTheWeb",
	"TestARemoteThatAFactoryStartsSignsInWithItsPassDoesAStoryAndIsShutOut",
	"TestAnAIClientRaisesAStoryAndReadsHowItGoes",
	"TestSeveralMachinesShareTheStoriesAndOneIsKilled",
	"TestTheServerIsAwayAndComesBackAndNoWorkIsLost",
	"TestTheServiceWorksForTheFactoriesOfAMachine",
}

var leftIntegration = map[string][]string{
	"cloud/client": {"TestLogoutWithTheServerAwayStaysSignedIn"},
	"cmd/dist": {
		"TestAC1ReleaseBuildStampsThePassedVersionWhenTheBuildContextHasNoReadableHistory",
		"TestAC2AC9AReleaseIsBuiltInOneDirectoryAndInstalledIntoANewHome",
		"TestAC2TheReleaseIsSatelleForLinuxAndMacOS",
		"TestAC3HubAndServerBuiltByTheirDockerfileStepsFromOneCommitReportTheSameReleaseVersionAndCommit",
		"TestAC3ServerBuiltWithoutReleaseInformationReportsADevVersionNamingTheCommit",
		"TestAC4ServerOffMainReportsTheSameDevVersionAsTheSatelleCLI",
		"TestAC5TheGitTokenGoesOnlyToTheHostOfTheFactoryOverHttps",
		"TestInstallLeavesSatelle1AloneAndPutsSatelle2BesideIt",
		"TestInstallThatFailsItsCheckChangesNothing",
		"TestTheProgramIsBuiltFromSourceAsThePageSaysAC2",
	},
	"cmd/satelle": {
		"TestAC1AC8OneCommandMakesARemoteMachineAWorker",
		"TestAC1AnUpdateThatFailsItsCheckChangesNothing",
		"TestAC2JoinLeavesASoundServiceAsItIs",
		"TestAC2TheSignInIsADeviceAndNoSecretPassesThroughSsh",
		"TestAC3EachAgentIsCheckedAsTheServiceRunsIt",
		"TestAC3JoinWithoutTheServiceOnlyJoins",
		"TestAC4AC8AWrongKeyIsNamed",
		"TestAC4JoinSucceedsWhereNoServiceCanBeInstalled",
		"TestAC4TrustIsSetOnlyAfterAYesOrWithTheFlag",
		"TestAC5RunAgainItMendsOnlyWhatIsWrong",
		"TestAC6AFailedStepIsNamedAndTheNextRunGoesOn",
		"TestAC7StatusShowsTheWorkerWithItsAgents",
		"TestAStoryThatWaitedForItsTurnIsWorkedOnByTheWorkflowInForce",
		"TestEachCommandOfTheInstallPageWorksAC2",
		"TestLoginWithAKeySignsInAndSaysNoKey",
	},
	"cmd/satelle-server": {"TestAC3SatelleServerTakesTheDatabaseURLOnlyFromItsEnvironment"},
	"host": {
		"TestAC4AC8AWrongKeyOfAnAgentIsNamedAndOnlyItsWorkWaits",
		"TestDoctorNamesAServiceThatDoesNotAnswerAndWhatMendsIt",
	},
	"internal/testutil": {
		"TestAC1AC2TheAddressOfAServerIsHeldFromBeforeItsStartUntilTheTestEnds",
		"TestAC3AServerThatEndsAtItsStartFailsTheTestAtOnceWithWhatItSaid",
		"TestAC4AServerStartsAlthoughThePortItWouldHaveGotIsTaken",
		"TestAServerThatEndsAtItsStart",
	},
}

func functions(files map[string]*ast.File) (all []*ast.FuncDecl) {
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				all = append(all, fn)
			}
		}
	}
	return all
}

func testsIn(t *testing.T, dir string) (names []string) {
	t.Helper()
	for _, fn := range functions(testFiles(t, dir)) {
		if fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
			names = append(names, fn.Name.Name)
		}
	}
	slices.Sort(names)
	return names
}

func eachOf[N ast.Node](t *testing.T, look func(file string, n N)) {
	t.Helper()
	for name, file := range testFiles(t, "integration") {
		ast.Inspect(file, func(n ast.Node) bool {
			if n, ok := n.(N); ok {
				look(name, n)
			}
			return true
		})
	}
}

func of(e ast.Expr) string {
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if x, ok := sel.X.(*ast.Ident); ok {
			return x.Name + "." + sel.Sel.Name
		}
	}
	return ""
}

func TestIntegrationHasOneTestForEachPath(t *testing.T) {
	t.Parallel()
	if got := testsIn(t, "integration"); !slices.Equal(got, paths) {
		t.Errorf("AC1: ./integration holds the tests\n%s\nand its paths are\n%s", strings.Join(got, "\n"), strings.Join(paths, "\n"))
	}
}

func TestAPathLooksOnlyWhereAUserDoes(t *testing.T) {
	t.Parallel()
	own := []string{"internal/testutil", "internal/pgtest", "internal/browsertest", "cloud/cloudtest", "cloud/oidctest"}
	eachOf(t, func(file string, imp *ast.ImportSpec) {
		path, _ := strconv.Unquote(imp.Path.Value)
		if at, ok := strings.CutPrefix(path, modulePath); ok && !slices.Contains(own, at) {
			t.Errorf("AC2: %s imports %s, which no user has", file, path)
		}
	})
	eachOf(t, func(file string, lit *ast.BasicLit) {
		for _, hidden := range []string{"/events", "ledger.db", "runtime/"} {
			if lit.Kind == token.STRING && strings.Contains(strings.ReplaceAll(lit.Value, `/runtime/\n`, ""), hidden) {
				t.Errorf("AC2: %s names %s, where no user looks", file, hidden)
			}
		}
	})
}

func TestTheTestsThatLeftIntegrationAreInTheirPackage(t *testing.T) {
	t.Parallel()
	for dir, names := range leftIntegration {
		there := testsIn(t, dir)
		for _, name := range names {
			if !slices.Contains(there, name) {
				t.Errorf("AC3: %s lacks %s", dir, name)
			}
		}
	}
}

func TestNoPathReadsSourceOrHowAProgramIsBuilt(t *testing.T) {
	t.Parallel()
	eachOf(t, func(file string, imp *ast.ImportSpec) {
		path, _ := strconv.Unquote(imp.Path.Value)
		if strings.HasPrefix(path, "go/") || strings.HasPrefix(path, "debug/") || path == modulePath+"internal/release" {
			t.Errorf("AC4: %s imports %s", file, path)
		}
	})
	eachOf(t, func(file string, call *ast.CallExpr) {
		if !slices.Contains([]string{"os.ReadFile", "os.Open", "os.OpenFile", "os.ReadDir", "os.Stat", "os.Lstat", "os.DirFS"}, of(call.Fun)) {
			return
		}
		for _, arg := range call.Args {
			ast.Inspect(arg, func(n ast.Node) bool {
				id, named := n.(*ast.Ident)
				lit, written := n.(*ast.BasicLit)
				if named && id.Name == "repoRoot" || written && strings.HasPrefix(strings.Trim(lit.Value, "`\""), "..") {
					t.Errorf("AC4: %s reads a file of the repository", file)
				}
				return true
			})
		}
	})
}

func TestNoPathHasATimeLimitOfItsOwn(t *testing.T) {
	t.Parallel()
	eachOf(t, func(file string, sel *ast.SelectorExpr) {
		name := of(sel)
		if slices.Contains([]string{"testutil.Until", "testutil.Patience", "context.WithTimeout", "context.WithTimeoutCause", "context.WithDeadline", "context.WithDeadlineCause",
			"time.After", "time.AfterFunc", "time.NewTimer", "time.NewTicker", "time.Tick", "time.Sleep"}, name) || sel.Sel.Name == "Timeout" {
			t.Errorf("AC5: %s uses %s, which ends before the run does", file, cmp.Or(name, sel.Sel.Name))
		}
	})
	eachOf(t, func(file string, kv *ast.KeyValueExpr) {
		if id, ok := kv.Key.(*ast.Ident); ok && strings.HasSuffix(id.Name, "Timeout") {
			t.Errorf("AC5: %s sets %s", file, id.Name)
		}
	})
}

func TestOnlyTheSharedHelpersStartAndEndPrograms(t *testing.T) {
	t.Parallel()
	eachOf(t, func(file string, call *ast.CallExpr) {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Start" && len(call.Args) == 0 || of(sel) == "syscall.Kill") {
			t.Errorf("AC6: %s starts or ends a program without the helpers of internal/testutil", file)
		}
	})
	eachOf(t, func(file string, sel *ast.SelectorExpr) {
		if sel.Sel.Name == "Process" {
			t.Errorf("AC6: %s takes hold of a process without the helpers of internal/testutil", file)
		}
	})
}

func TestEachPathIsParallelAndAtMostTwoStartContainers(t *testing.T) {
	t.Parallel()
	uses := map[string][]string{}
	all := functions(testFiles(t, "integration"))
	for _, fn := range all {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				uses[fn.Name.Name] = append(uses[fn.Name.Name], id.Name)
			}
			return true
		})
	}
	if uses[startsAContainer] == nil {
		t.Fatalf("AC7: ./integration has no helper %s", startsAContainer)
	}
	reaches := func(from string) bool {
		seen, left := map[string]bool{}, []string{from}
		for len(left) != 0 {
			name := left[0]
			if left = left[1:]; !seen[name] {
				seen[name] = true
				left = append(left, uses[name]...)
			}
		}
		return seen[startsAContainer]
	}
	var contained []string
	for _, fn := range all {
		if fn.Recv != nil || !slices.Contains(paths, fn.Name.Name) {
			continue
		}
		first, ok := fn.Body.List[0].(*ast.ExprStmt)
		if ok {
			call, is := first.X.(*ast.CallExpr)
			ok = is && of(call.Fun) == "t.Parallel"
		}
		if !ok {
			t.Errorf("AC7: %s does not begin with t.Parallel", fn.Name.Name)
		}
		if reaches(fn.Name.Name) {
			contained = append(contained, fn.Name.Name)
		}
	}
	if len(contained) == 0 || len(contained) > 2 {
		t.Errorf("AC7: these paths start containers: %q", contained)
	}
}
