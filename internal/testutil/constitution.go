package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Markers of the constitution fixture's texts, for tests asserting what a
// prompt carries and what it never does.
const (
	FactoryConstitution = "FACTORY-CONSTITUTION: Satelle is the kernel; workflows, gates and skills are substrate."
	MemberConstitution  = "MEMBER-SATELLE-2-CONSTITUTION: this repository builds the binary, never the factory's process."
	InfraConstitution   = "MEMBER-INFRA-CONSTITUTION: this repository holds the hosting, never Go code."
	UnappliedEdit       = "UNAPPLIED-EDIT"
)

// ConstitutionRepo is a control repository of a factory with members
// satelle-2 and satelle-2-infra, each with a constitution of its own, and
// the factory's. It returns the repository and the revision to treat as
// applied. After that revision, a process item's branch (process/sto_edit,
// checked out) commits an edit of every constitution, and the working tree
// edits them again: neither is applied, so no prompt may carry either. With
// factory false the factory has no constitution; with members false neither
// member has one. Skill coder names principle small-steps (SKILL-TEXT,
// PRINCIPLE-TEXT), for tests of where the constitution stands.
func ConstitutionRepo(t *testing.T, factory, members bool) (repo, applied string) {
	t.Helper()
	repo = TempDir(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com",
			"GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(repo, ".satelle", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("satelle.toml", `name = "press"
mode = "observe"

[members.satelle-2]
origin = "git@example.com:satelle-2.git"

[members.satelle-2-infra]
origin = "git@example.com:satelle-2-infra.git"
`)
	write("skills/coder.md", "+++\nprinciples = [\"small-steps\"]\n+++\nSKILL-TEXT: write the test first.\n")
	write("principles/small-steps.md", "PRINCIPLE-TEXT: one behaviour per commit.\n")
	texts := map[string]string{}
	if factory {
		texts["constitution.md"] = "+++\ntitle = \"Press\"\nsummary = \"The factory.\"\n+++\n" + FactoryConstitution + "\n"
	}
	if members {
		texts["members/satelle-2/constitution.md"] = "# satelle-2\n\n" + MemberConstitution + "\n"
		texts["members/satelle-2-infra/constitution.md"] = "# satelle-2-infra\n\n" + InfraConstitution + "\n"
	}
	for name, text := range texts {
		write(name, text)
	}
	git("add", ".")
	git("commit", "-q", "-m", "policy")
	applied = git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "process/sto_edit")
	for _, name := range []string{"constitution.md", "members/satelle-2/constitution.md", "members/satelle-2-infra/constitution.md"} {
		write(name, "# Edited\n\n"+UnappliedEdit+" committed on a process branch.\n")
	}
	git("add", ".")
	git("commit", "-q", "-m", "edit the constitutions")
	for _, name := range []string{"constitution.md", "members/satelle-2/constitution.md", "members/satelle-2-infra/constitution.md"} {
		write(name, "# Edited\n\n"+UnappliedEdit+" in the working tree.\n")
	}
	return repo, applied
}
