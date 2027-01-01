package satelle

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var oldProgram = []string{"cmd/perf", "driver", "gate", "judge", "hook", "tui", "migrate", "agentcheck", "replica", "worktree", "gitx",
	"acceptance", "blobstore", "factory", "frame", "help", "hub", "intake", "kernel", "observe", "policy", "pool", "server",
	"cmd/check-goals", "cmd/regression", "internal/flowfixture", "internal/hostfs", "internal/perf", "internal/reqtrace", "internal/serverload", "internal/v1x", "site", "cmd/satelle-" + "site"}

func TestAC1TheOldProgramAndItsPackagesAreGone(t *testing.T) {
	t.Parallel()
	for _, dir := range oldProgram {
		if _, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(dir))); !os.IsNotExist(err) {
			t.Errorf("AC1: %s is still there (%v)", dir, err)
		}
	}
}

func TestTheSpecificationIsGoneAndThePrinciplesAreThere(t *testing.T) {
	t.Parallel()
	docs := filepath.Join(repoRoot(t), "docs")
	if _, err := os.Stat(filepath.Join(docs, "SPEC"+".md")); !os.IsNotExist(err) {
		t.Errorf("AC1: the specification is still there (%v)", err)
	}
	page := mustRead(t, filepath.Join(docs, "PRINCIPLES.md"))
	if !strings.HasPrefix(page, "# What Satelle is\n") {
		t.Error("AC1: docs/PRINCIPLES.md does not say what it is")
	}
	var numbers []string
	for _, m := range regexp.MustCompile(`(?m)^(\d+)\. [A-Z]`).FindAllStringSubmatch(page, -1) {
		numbers = append(numbers, m[1])
	}
	if want := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}; !slices.Equal(numbers, want) {
		t.Errorf("AC1: docs/PRINCIPLES.md holds the principles %v", numbers)
	}
}

func TestNoProgramIsBuiltFromAWayInThatIsOnlyForTests(t *testing.T) {
	t.Parallel()
	for _, program := range programs {
		used := deps(t, repoRoot(t), "./"+program)
		if !slices.Contains(used, modulePath+program) {
			t.Errorf("AC2: the packages of %s are not found", program)
		}
		for _, only := range []string{"cloud/blobtest", "cloud/oidctest", "cloud/cloudtest", "cloud/posttest", "host/hosttest", "internal/browsertest", "internal/imagetest", "internal/pgtest", "internal/testutil"} {
			if slices.Contains(used, modulePath+only) {
				t.Errorf("AC2: %s is built from %s, which is only for tests", program, only)
			}
		}
		if slices.Contains(used, "github.com/mxschmitt/playwright-go") {
			t.Errorf("%s is built from Playwright, which is only for tests", program)
		}
	}
}

var (
	programs = []string{"cmd/satelle", "cmd/satelle-server", "cmd/satelle-hub"}
	tools    = []string{"cmd/dist", "cmd/images", "cmd/validate-release", "cmd/with-postgres", "cmd/behaviours", "cmd/overlap", "cmd/smoke"}
)

func unneeded(listed string) (found []string) {
	uses := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(listed), "\n") {
		fields := strings.Fields(line)
		uses[fields[0]] = fields[1:]
	}
	needed := map[string]bool{}
	var need func(path string)
	need = func(path string) {
		if needed[path] {
			return
		}
		needed[path] = true
		for _, used := range uses[path] {
			need(used)
		}
	}
	for _, root := range slices.Concat(programs, tools, []string{"integration"}) {
		need(modulePath + root)
	}
	need(strings.TrimSuffix(modulePath, "/"))
	for path := range uses {
		if !needed[path] {
			found = append(found, path)
		}
	}
	slices.Sort(found)
	return found
}

func TestAC4EveryPackageIsNeededByAProgramItsTestsOrItsTools(t *testing.T) {
	t.Parallel()
	list := toolchainCommand("go", "list", "-tags", "perf", "-f",
		`{{.ImportPath}}{{range .Imports}} {{.}}{{end}}{{range .TestImports}} {{.}}{{end}}{{range .XTestImports}} {{.}}{{end}}`, "./...")
	list.Dir = repoRoot(t)
	out, err := list.Output()
	if err != nil {
		t.Fatalf("AC4: go list: %v", err)
	}
	for _, path := range unneeded(string(out)) {
		t.Errorf("AC4: no program, no test of one and no tool needs %s", path)
	}
}

func TestAC4APackageThatOnlyUnneededPackagesUseIsFound(t *testing.T) {
	t.Parallel()
	var listed strings.Builder
	for _, line := range []string{"cmd/satelle host", "host ledger hosttest", "hosttest host", "ledger", "integration", "cmd/other ledger", "old oldtest", "oldtest old ledger"} {
		for _, name := range strings.Fields(line) {
			listed.WriteString(modulePath + name + " ")
		}
		listed.WriteString("\n")
	}
	want := []string{modulePath + "cmd/other", modulePath + "old", modulePath + "oldtest"}
	if got := unneeded(listed.String()); !slices.Equal(got, want) {
		t.Errorf("AC4: the check finds %q, not %q", got, want)
	}
}

func TestAC3EveryModuleThatGoModRequiresIsUsed(t *testing.T) {
	t.Parallel()
	list := toolchainCommand("go", "list", "-deps", "-test", "-tags", "perf", "-f", "{{with .Module}}{{.Path}}{{end}}", "./...")
	list.Dir = repoRoot(t)
	out, err := list.Output()
	if err != nil {
		t.Fatalf("AC3: go list: %v", err)
	}
	used := strings.Fields(string(out))
	required := regexp.MustCompile(`(?m)^\t(\S+) v\S+$`).FindAllStringSubmatch(mustRead(t, filepath.Join(repoRoot(t), "go.mod")), -1)
	if len(required) == 0 {
		t.Fatal("AC3: go.mod requires nothing")
	}
	for _, m := range required {
		if !slices.Contains(used, m[1]) {
			t.Errorf("AC3: go.mod requires %s, which nothing uses", m[1])
		}
	}
}

var (
	repoPath = regexp.MustCompile(`(?:^|[^\w./<-])(?:\./)?((?:cmd|scripts|integration|internal|site|web|docs|cloud|engine|host|ledger|` +
		`acceptance|blobstore|factory|frame|help|hub|intake|kernel|observe|policy|pool|server|driver|gate|judge|hook|tui|migrate|agentcheck|replica|worktree|gitx)/[\w./-]*\w)`)
	oldCommand = regexp.MustCompile(`\bsatelle(?:-2)? (?:-dir|abandon|attach|candidate|commit|factory|hub|install --harness|member|migrate|migrate-1x|open|park|policy|principal|pull|resume|sync|tui|unpark|validate|whoami)\b`)
)

func namesWhatIsGone(root, text string) []string {
	found := oldCommand.FindAllString(text, -1)
	for _, m := range repoPath.FindAllStringSubmatch(text, -1) {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(m[1]))); err != nil {
			found = append(found, m[1])
		}
	}
	return found
}

func TestAC4NoScriptOrDocumentNamesWhatIsGone(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := []string{".version"}
	for _, pattern := range []string{"Makefile", "images.toml", "*.md", "docs/*.md", "scripts/*", "scripts/release/*", ".github/workflows/*"} {
		matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if err != nil || len(matches) == 0 {
			t.Fatalf("AC4: %s matches %d files, %v", pattern, len(matches), err)
		}
		for _, path := range matches {
			rel, _ := filepath.Rel(root, path)
			files = append(files, filepath.ToSlash(rel))
		}
	}
	for _, rel := range files {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() || rel == "CLAUDE.md" || rel == "AGENTS.md" {
			continue
		}
		for _, name := range namesWhatIsGone(root, mustRead(t, filepath.Join(root, filepath.FromSlash(rel)))) {
			t.Errorf("AC4: %s names %q, which is gone", rel, name)
		}
	}
}

func TestAC4TheCheckFindsWhatIsGoneAndSparesWhatIsThere(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, text := range []string{"go run ./cmd/perf load", "sh scripts/perf.sh BASE", "a file in `driver/driver.go`", "`hub/login.go`", "run `satelle tui`"} {
		if len(namesWhatIsGone(root, text)) == 0 {
			t.Errorf("AC4: the check passes %q", text)
		}
	}
	for _, text := range []string{"go build ./cmd/satelle\n", "go build ./cmd/satelle-hub", "satelle-hub serve", "`host/serve.go`", "satelle init", "run `satelle serve`", "run `satelle service install`"} {
		if found := namesWhatIsGone(root, text); len(found) != 0 {
			t.Errorf("AC4: the check finds %q in %q", found, text)
		}
	}
}

var oldName = regexp.MustCompile(`satelle-` + `next|satelle-(?:2-)?` + `site|test` + `registry|(?i:\bspec` + `\.md\b)|\(SP` + `EC\b|(?i:\bappen` + `dix\s+[a-z]\b)|(?i:\bdeci` + `sion\s+\d)`)

func oldNames(text string) []string { return oldName.FindAllString(text, -1) }

func TestNoFileCarriesANameThatIsGone(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files, err := toolchainCommand("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Split(strings.TrimRight(string(files), "\x00"), "\x00") {
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, former := range oldNames(name + "\n" + string(data)) {
			t.Errorf("%s names %q, which is gone", name, former)
		}
	}
}

func TestTheCheckFindsAnOldReferenceAndSparesOtherText(t *testing.T) {
	t.Parallel()
	spec, appendix, decision, site := "SP"+"EC", "append"+"ix", "deci"+"sion", "si"+"te"
	for _, text := range []string{"docs/" + spec + ".md", "docs/" + strings.ToLower(spec) + ".md", "the site (" + spec + " 17.1)", "a kind (" + spec + "\n3.1)", "the form " + appendix + " D fixes", "tags, " + strings.ToUpper(appendix) + " J", decision + " 17", "cmd/satelle-" + site, "satelle-2-" + site + ".example"} {
		if len(oldNames(text)) == 0 {
			t.Errorf("AC6: the check passes %q", text)
		}
	}
	for _, text := range []string{"provided in the " + appendix + " below", "a " + decision + " that a person makes", "case *ast.ValueSpec:", "--pathspec-from-file=-", "an inspection"} {
		if found := oldNames(text); len(found) != 0 {
			t.Errorf("AC6: the check finds %q in %q", found, text)
		}
	}
}
