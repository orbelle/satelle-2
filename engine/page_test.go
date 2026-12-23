package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC7ThePageNamesEveryKeyOfAWorkflowFile(t *testing.T) {
	keys := testutil.Keys(file{})
	for _, known := range []string{"name", "steps.NAME.hold.rounds", "steps.NAME.gates", "steps.NAME.agent_wait", "steps.NAME.prime", "gates.NAME.agent_wait", "route.when.repository", "gates.NAME.every", "workflows.rule.repository", "queues.NAME.at_once", "groups.over", "groups.at_once", "waiting.window", "look.gate", "look.to.NAME"} {
		if !slices.Contains(keys, known) {
			t.Errorf("%s is not among the keys that were found: %v", known, keys)
		}
	}
	page := testutil.SubstratePage(t)
	if missing := testutil.Undocumented(page, keys); len(missing) != 0 {
		t.Errorf("the page does not name %v", missing)
	}
	if got := testutil.Undocumented(page, []string{"gates.NAME.colour"}); len(got) != 1 {
		t.Error("a key that the page does not name is not reported")
	}
}

func TestAC6TheInboxOfThePageCanBeApplied(t *testing.T) {
	t.Parallel()
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n### An inbox before the backlog\n")
	_, example, _ := strings.Cut(section, "```toml\n")
	example, _, _ = strings.Cut(example, "```")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "delivery.toml"), []byte(example), 0o644); err != nil {
		t.Fatal(err)
	}
	set := loaded(t, dir)
	if notes, err := Check(set); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}
	w := newWorld(t, set)
	w.create("sto_1", Created{})
	w.settle()
	w.at("sto_1", "inbox")
	w.refused(w.book.Move("sto_1", "backlog", "", "", bystander), "is for owner")
	w.must(w.book.Move("sto_1", "returned", "", "say more", owner))
	w.must(w.book.Move("sto_1", "inbox", "", "said", bystander))
	w.approve("sto_1")
	w.settle()
	if got := w.path("sto_1"); !strings.HasPrefix(got, "inbox request returned request inbox request backlog") {
		t.Fatal(got)
	}
}

func TestAC1TheLookOfThePageCanBeApplied(t *testing.T) {
	t.Parallel()
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n### Waiting stories are looked at again\n")
	_, example, _ := strings.Cut(section, "```toml\n")
	example, _, _ = strings.Cut(example, "```")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "delivery.toml"), []byte(example), 0o644); err != nil {
		t.Fatal(err)
	}
	set := loaded(t, dir)
	if notes, err := Check(set); err != nil || len(notes) != 0 || set.Workflows["delivery"].Look == nil {
		t.Fatalf("%v %v", notes, err)
	}
}
