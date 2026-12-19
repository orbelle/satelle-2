package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

var sharedLists = []string{"help/topics/commands/010-setup/000-group.md", "hub/protocol.go", "hub/blank.go", "hook/claude.go",
	"cmd/satelle/harness.go", "cmd/satelle/doctor.go", "cmd/satelle/doctorchecks.go", "driver/driver.go", "driver/passes.go",
	"frame/frame.go", "frame/sections.go", "hub/ops.go", "hook/env.go", "help/help.go"}

func entriesOf(side string) map[string]string {
	up := strings.ToUpper(side)
	return map[string]string{
		"help/topics/commands/010-setup/250-entry-" + side + ".md": fmt.Sprintf("    satelle entry-%s                                an entry of branch %s\n", side, side),
		"hub/op_entry_" + side + ".go": fmt.Sprintf("package hub\n\nimport \"github.com/orbelle/satelle/v2/factory\"\n\n"+
			"var _ = RegisterOp(Op{Name: \"entry.%s\", Apply: func(c Command, f factory.Factory, actor string) (Result, error) { return ResultData(c.Op) }})\n", side),
		"hook/env_entry_" + side + ".go": fmt.Sprintf("package hook\n\nfunc (e Env) entry%s() string { return e.Var(\"SATELLE_ENTRY_%s\") }\n", up, up),
		"cmd/satelle/doctor_entry_" + side + ".go": fmt.Sprintf("package main\n\nimport \"io\"\n\n"+
			"var _ = registerDoctorCheck(doctorCheck{Name: \"entry-%s\", Run: func(io.Writer, doctorFacts) error { return nil }})\n", side),
		"driver/pass_entry_" + side + ".go": fmt.Sprintf("package driver\n\nimport \"context\"\n\n"+
			"var _ = registerSweepPass(sweepPass{Name: \"entry-%s\", New: func(*Driver) func(context.Context, sweepStep) { return func(context.Context, sweepStep) {} }})\n", side),
		"frame/section_entry_" + side + ".go": fmt.Sprintf("package frame\n\nimport \"github.com/orbelle/satelle/v2/factory\"\n\n"+
			"var _ = RegisterSection(Section{Name: \"entry_%s\", Build: func(*factory.State, Settings) any { return nil }})\n", side),
	}
}

func copyTracked(t *testing.T, from, to string) {
	t.Helper()
	for _, name := range strings.Split(git(t, from, "ls-files", "-z"), "\x00") {
		if name == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(from, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(to, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAC3TwoBranchesThatEachAddAnEntryOfEveryKindMergeToMainWithoutConflict(t *testing.T) {
	t.Parallel()
	repo := filepath.Join(testutil.TempDir(t), "repo")
	copyTracked(t, repoRoot(t), repo)
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "the landed revision")
	before, err := help.Assemble(os.DirFS(repo), "help/topics/commands")
	if err != nil {
		t.Fatal(err)
	}
	for _, side := range []string{"a", "b"} {
		git(t, repo, "checkout", "-q", "-b", side, "main")
		for name, body := range entriesOf(side) {
			if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git(t, repo, "add", "-A")
		git(t, repo, "commit", "-q", "-m", "one entry of every kind on "+side)
	}
	git(t, repo, "checkout", "-q", "main")
	for _, side := range []string{"a", "b"} {
		if out := git(t, repo, "merge", "--no-ff", "--no-edit", side); strings.Contains(out, "CONFLICT") {
			t.Fatalf("AC3: merging %s: %s", side, out)
		}
	}
	if changed := git(t, repo, "diff", "--name-only", "main~2", "main", "--", ".", ":!*entry*"); changed != "" {
		t.Fatalf("AC3: adding entries changed a shared file: %s", changed)
	}
	for _, name := range sharedLists {
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(name))); err != nil {
			t.Fatalf("AC3: %s: %v", name, err)
		}
	}
	after, err := help.Assemble(os.DirFS(repo), "help/topics/commands")
	if err != nil {
		t.Fatal(err)
	}
	last := "    satelle help [TOPIC] [--json]                  these topics\n"
	want := strings.Replace(before, last, last+entriesOf("a")["help/topics/commands/010-setup/250-entry-a.md"]+
		entriesOf("b")["help/topics/commands/010-setup/250-entry-b.md"], 1)
	if !strings.Contains(before, last) || after != want {
		t.Fatalf("AC3: the merged commands topic does not carry both entries after the last of Setup")
	}
	build := toolchainCommand("go", "build", "-trimpath", "./help", "./hub", "./hook", "./frame", "./driver", "./cmd/satelle")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC3: the merged entries do not build: %v\n%s", err, out)
	}
}
