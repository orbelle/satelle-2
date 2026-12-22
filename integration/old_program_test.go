package integration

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
	"cmd/check-goals", "cmd/regression", "internal/flowfixture", "internal/hostfs", "internal/perf", "internal/reqtrace", "internal/serverload", "internal/v1x"}

func TestAC1TheOldProgramAndItsPackagesAreGone(t *testing.T) {
	t.Parallel()
	for _, dir := range oldProgram {
		if _, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(dir))); !os.IsNotExist(err) {
			t.Errorf("AC1: %s is still there (%v)", dir, err)
		}
	}
}

var (
	programs = []string{"cmd/satelle", "cmd/satelle-server", "cmd/satelle-hub", "cmd/satelle-site"}
	tools    = []string{"cmd/dist", "cmd/testregistry", "cmd/validate-release", "cmd/with-postgres"}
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
	oldCommand = regexp.MustCompile(`\bsatelle(?:-2)? (?:-dir|abandon|attach|candidate|commit|factory|hub|install --harness|member|migrate|migrate-1x|open|park|policy|principal|pull|resume|service|sync|tui|unpark|update|validate|whoami)\b`)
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
	for _, pattern := range []string{"Makefile", "*Dockerfile", "*.md", "docs/*.md", "scripts/*", "scripts/release/*", ".github/workflows/*"} {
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
		if info.IsDir() || rel == "docs/SPEC.md" || rel == "CLAUDE.md" || rel == "AGENTS.md" {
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
	for _, text := range []string{"go build ./cmd/satelle\n", "go build ./cmd/satelle-hub", "satelle-hub serve", "`host/serve.go`", "satelle init", "run `satelle serve`"} {
		if found := namesWhatIsGone(root, text); len(found) != 0 {
			t.Errorf("AC4: the check finds %q in %q", found, text)
		}
	}
}

func TestAC3NoFileNamesTheProgramByItsFormerName(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	former := "satelle-" + "next"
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
		if strings.Contains(name, former) || strings.Contains(string(data), former) {
			t.Errorf("AC3: %s names %s", name, former)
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
