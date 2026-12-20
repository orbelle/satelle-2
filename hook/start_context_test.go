package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

var startContextNoise = []string{"Host check", "host check", "Ledger:", "sessions recorded", "stories,", "workflows:", "stations)", "Update:", "latest release"}

var imperativeVerbs = map[string]bool{
	"start": true, "read": true, "run": true, "commit": true, "push": true, "present": true, "claim": true,
	"update": true, "stop": true, "change": true, "use": true, "check": true, "see": true, "do": true,
	"don't": true, "never": true, "always": true, "write": true, "open": true, "call": true, "repair": true,
	"fix": true, "follow": true, "keep": true, "make": true, "go": true, "ask": true, "avoid": true,
}

func satelleLines(text string) string {
	for _, own := range []string{"\n## Constitution", "\n## Kernel principle"} {
		if i := strings.Index(text, own); i >= 0 {
			text = text[:i]
		}
	}
	return text
}

func instructions(text string) []string {
	var found []string
	for _, l := range strings.Split(satelleLines(text), "\n") {
		for _, sep := range []string{". ", "; ", ": "} {
			l = strings.ReplaceAll(l, sep, "\n")
		}
		for _, clause := range strings.Split(l, "\n") {
			words := strings.Fields(strings.TrimLeft(clause, "( "))
			if len(words) > 0 && imperativeVerbs[strings.ToLower(strings.Trim(words[0], ",.():"))] {
				found = append(found, clause)
			}
		}
	}
	return found
}

func TestAC1StoryWorktreeStartContextNamesStoryMemberStationPolicyAndConstitutionsOnly(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	l := r.memberLease("satelle-2")
	text := context(t, r.runIn(l.Worktree, "SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	assertOrder(t, text, "applied policy revision "+r.rev[:12], "bound to story "+l.Item+" of member satelle-2", "station code",
		"### .satelle/constitution.md", testutil.FactoryConstitution, "### .satelle/members/satelle-2/constitution.md", testutil.MemberConstitution)
	assertAbsent(t, text, startContextNoise...)
	assertAbsent(t, text, "delivery (")
}

func TestAC2UnboundCheckoutStartContextNamesFactoryPolicyAndConstitutionOnly(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	r.lease()
	text := context(t, r.run("SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	assertOrder(t, text, "Satelle governs this repository (demo) under applied policy revision "+r.rev[:12], "bound to no story",
		"### .satelle/constitution.md", testutil.FactoryConstitution)
	assertAbsent(t, text, startContextNoise...)
	assertAbsent(t, text, testutil.MemberConstitution)
}

func TestAC3NoStartContextHoldsASentenceThatInstructsTheAgent(t *testing.T) {
	contexts := map[string]string{}

	blank := newRepo(t)
	contexts["blank install"] = context(t, blank.run("SessionStart", "s1", nil), "SessionStart")
	contexts["first prompt"] = context(t, blank.run("UserPromptSubmit", "s2", map[string]any{"prompt": "go"}), "UserPromptSubmit")

	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	contexts["control checkout"] = context(t, r.run("SessionStart", "s1", nil), "SessionStart")
	l := r.memberLease("satelle-2")
	contexts["bound worktree"] = context(t, r.runIn(l.Worktree, "SessionStart", "s2", nil), "SessionStart")
	contexts["mismatched launch"] = context(t, r.runLaunched(l.Worktree, Launch{l.Item, l.Epoch + 1}, "SessionStart", "s3", nil), "SessionStart")
	contexts["another session's lease"] = context(t, r.runIn(l.Worktree, "SessionStart", "s4", nil), "SessionStart")
	r.now = r.now.Add(time.Hour)
	contexts["lapsed lease"] = context(t, r.runIn(l.Worktree, "SessionStart", "s5", nil), "SessionStart")

	p := newRepo(t)
	p.apply()
	p.run("SessionStart", "s1", nil)
	w := p.lease()
	contexts["story change at a prompt"] = context(t, p.runIn(w.Worktree, "UserPromptSubmit", "s1", map[string]any{"prompt": "go"}), "UserPromptSubmit")

	over := newRepo(t)
	over.applyConstitution(3000, testutil.FactoryConstitution+"\n"+strings.Repeat("A standing rule, said once. ", 120))
	contexts["constitution index"] = context(t, over.run("SessionStart", "s1", nil), "SessionStart")

	for _, want := range []struct{ name, line string }{
		{"bound worktree", "bound to story " + l.Item},
		{"mismatched launch", "launched for " + l.Item},
		{"another session's lease", "bound to another session"},
		{"lapsed lease", "has lapsed or been fenced"},
		{"constitution index", "satelle constitution prints it"},
	} {
		if !strings.Contains(contexts[want.name], want.line) {
			t.Fatalf("%s: the case is not reached, %q is missing:\n%s", want.name, want.line, contexts[want.name])
		}
	}
	for name, text := range contexts {
		if found := instructions(text); len(found) != 0 {
			t.Errorf("%s: the start context instructs the agent: %q\n%s", name, found, text)
		}
		assertAbsent(t, text, "Start with", "Read it now", "claim the story again", "should not write", "update with")
		assertAbsent(t, text, startContextNoise...)
	}
}

func TestAC3InstructionsAreFoundWhereTheyAre(t *testing.T) {
	for _, text := range []string{
		"Start with: satelle help, satelle validate.",
		"Repository: branch main.\nCommit with satelle commit -m MSG.",
		"The lease has lapsed; claim the story again before writing.",
		"Constitution index follows.\nPolicy: read it now.",
	} {
		if len(instructions(text)) == 0 {
			t.Errorf("no instruction found in %q", text)
		}
	}
}

func TestAC3UnopenedLedgerGivesNoStartContext(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	ledger := filepath.Join(r.project, "runtime", "ledger.db")
	for _, suffix := range []string{"-wal", "-shm"} {
		os.Remove(ledger + suffix)
	}
	if err := os.WriteFile(ledger, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := Handle(r.env, "SessionStart", r.in("SessionStart", "s1", nil))
	if err == nil {
		t.Fatal("an unopened ledger is not reported as the hook's error")
	}
	if len(out) != 0 {
		t.Fatalf("an unopened ledger gives a start context: %s", out)
	}
}
