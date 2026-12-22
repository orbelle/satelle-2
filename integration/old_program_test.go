package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var oldProgram = []string{"cmd/perf", "driver", "gate", "judge", "hook", "tui", "migrate", "agentcheck", "replica", "worktree", "gitx"}

func TestAC1TheOldProgramAndItsPackagesAreGone(t *testing.T) {
	t.Parallel()
	for _, dir := range oldProgram {
		if _, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(dir))); !os.IsNotExist(err) {
			t.Errorf("AC1: %s is still there (%v)", dir, err)
		}
	}
}

func TestAC1EveryPackageIsNeededByAProgramOrATest(t *testing.T) {
	t.Parallel()
	list := toolchainCommand("go", "list", "-tags", "perf serverload", "-f",
		`{{.ImportPath}} {{.Name}}{{range .Imports}} {{.}}{{end}}{{range .TestImports}} {{.}}{{end}}{{range .XTestImports}} {{.}}{{end}}`, "./...")
	list.Dir = repoRoot(t)
	out, err := list.Output()
	if err != nil {
		t.Fatalf("AC1: go list: %v", err)
	}
	needed := map[string]bool{}
	var libraries []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if name := fields[1]; name != "main" && name != "integration" && name != "acceptance" {
			libraries = append(libraries, fields[0])
		}
		for _, path := range fields[2:] {
			if path != fields[0] {
				needed[path] = true
			}
		}
	}
	for _, path := range libraries {
		if !needed[path] {
			t.Errorf("AC1: no program and no other package's test needs %s", path)
		}
	}
}

var (
	repoPath   = regexp.MustCompile(`(?:^|[^\w./<-])(?:\./)?((?:cmd|scripts|integration|acceptance|internal|server|hub|help|site|web|docs|factory|frame|driver|gate|judge|hook|tui|migrate|agentcheck|replica|worktree|gitx)/[\w./-]*\w)`)
	oldCommand = regexp.MustCompile(`\bsatelle(?:-2)? (?:-dir|abandon|attach|candidate|commit|factory|hub|install --harness|login|logout|member|migrate|migrate-1x|open|park|policy|principal|pull|resume|service|sync|tui|unpark|update|validate|whoami)\b`)
)

func namesWhatIsGone(root, text string) []string {
	found := oldCommand.FindAllString(text, -1)
	for _, m := range repoPath.FindAllStringSubmatch(text, -1) {
		if strings.Contains(m[1], "/NNN-") || m[1] == "scripts/release-deploy.sh" {
			continue
		}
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
	for _, pattern := range []string{"Makefile", "*Dockerfile", "*.md", "docs/*.md", "acceptance/*.md", "scripts/*", "scripts/release/*", ".github/workflows/*"} {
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
	for _, text := range []string{"go run ./cmd/perf load", "sh scripts/perf.sh BASE", "a file in `driver/driver.go`", "run `satelle tui`"} {
		if len(namesWhatIsGone(root, text)) == 0 {
			t.Errorf("AC4: the check passes %q", text)
		}
	}
	for _, text := range []string{"go build ./cmd/satelle\n", "go build ./cmd/satelle-hub", "satelle-hub serve", "`hub/login.go`", "satelle init", "run `satelle serve`"} {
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
