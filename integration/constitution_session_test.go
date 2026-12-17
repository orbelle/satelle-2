package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

func constitutionWorktreeRepo(t *testing.T, c *cli) (repo, root string, ids []string) {
	t.Helper()
	repo, _, root, ids = worktreeRepoWith(t, c, func(project string) {
		writeFile(t, filepath.Join(project, "constitution.md"), "+++\ntitle = \"App\"\nsummary = \"The factory.\"\n+++\n"+testutil.FactoryConstitution+"\n")
		writeFile(t, filepath.Join(project, "members", "docs", "constitution.md"), "# docs\n\n"+testutil.MemberConstitution+"\n")
	})
	return repo, root, ids
}

func sessionStartContext(t *testing.T, out string) string {
	t.Helper()
	var v struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.HookSpecificOutput.HookEventName != "SessionStart" {
		t.Fatalf("not a SessionStart output: %q (%v)", out, err)
	}
	return v.HookSpecificOutput.AdditionalContext
}

func TestAC5ContextInALeasedWorktreePrintsTheComposedConstitutionAsTheDrivenPromptDoes(t *testing.T) {
	c := newCLI(t)
	repo, root, ids := constitutionWorktreeRepo(t, c)
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	p, err := policy.Load(repo, strings.TrimSpace(git(t, repo, "rev-parse", "main")))
	if err != nil {
		t.Fatal(err)
	}
	section := p.ConstitutionPrompt("self")
	if !strings.Contains(section, testutil.FactoryConstitution) {
		t.Fatalf("fixture: %s", section)
	}
	out := c.expect(0, wt, "context")
	for _, want := range []string{"# Satelle: story " + id + " at station code", section, "A person opened this session with satelle open",
		"Situation: printed again by satelle context", "## Station code (workflow delivery)", "## How to finish"} {
		if !strings.Contains(out, want) {
			t.Fatalf("satelle context lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, testutil.MemberConstitution) {
		t.Fatalf("satelle context carries another member's constitution:\n%s", out)
	}
	if out := c.expect(2, repo, "context"); !strings.Contains(out, "story worktree") {
		t.Fatalf("satelle context outside a story worktree: %s", out)
	}
}

func TestAC1AC7HookInAStoryWorktreeOfTheControlRepositoryGivesTheFactorysOnly(t *testing.T) {
	c := newCLI(t)
	repo, root, ids := constitutionWorktreeRepo(t, c)
	c.expect(0, repo, "open", ids[0], "--no-launch")
	text := sessionStartContext(t, runHook(t, c.bin, filepath.Join(root, ids[0]), nil, "sess-w", "SessionStart", "", ""))
	if i, j := strings.Index(text, "Start with: satelle help"), strings.Index(text, testutil.FactoryConstitution); i < 0 || j < i {
		t.Fatalf("Satelle's lines then the factory's constitution:\n%s", text)
	}
	if strings.Contains(text, testutil.MemberConstitution) {
		t.Fatalf("another member's constitution:\n%s", text)
	}
}

func TestAC2HookInAMemberCheckoutGivesTheFactorysThenTheMembersConstitution(t *testing.T) {
	c := newCLI(t)
	repo, _, _ := constitutionWorktreeRepo(t, c)
	docs := filepath.Join(filepath.Dir(repo), "docs")
	if err := os.Mkdir(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, docs, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(docs, "README.md"), "docs\n")
	commit(t, docs, "init")
	if out := runHook(t, c.bin, docs, nil, "sess-m", "SessionStart", "", ""); strings.TrimSpace(out) != "" {
		t.Fatalf("a checkout no member entry names gets nothing: %s", out)
	}
	c.expect(0, repo, "member", "add", "docs", "--checkout", docs, "--worktrees", docs+"-wt")
	text := sessionStartContext(t, runHook(t, c.bin, docs, nil, "sess-m", "SessionStart", "", ""))
	i, j, k := strings.Index(text, "Start with: satelle help"), strings.Index(text, testutil.FactoryConstitution), strings.Index(text, testutil.MemberConstitution)
	if i < 0 || j < i || k < j {
		t.Fatalf("Satelle's lines, the factory's, then member docs' constitution:\n%s", text)
	}
	if !strings.Contains(text, "### .satelle/members/docs/constitution.md") {
		t.Fatalf("the member's file is not named:\n%s", text)
	}
}
