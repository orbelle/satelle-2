package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC7ThePageNamesEveryKeyOfAWorkflowFile(t *testing.T) {
	keys := testutil.Keys(file{})
	for _, known := range []string{"name", "steps.NAME.hold.rounds", "steps.NAME.gates", "steps.NAME.agent_wait", "steps.NAME.prime", "steps.NAME.labels", "steps.NAME.label_wait", "gates.NAME.labels", "gates.NAME.label_wait", "gates.NAME.agent_wait", "route.when.repository", "gates.NAME.every", "workflows.rule.repository", "queues.NAME.at_once", "groups.over", "groups.at_once", "waiting.window", "look.gate", "look.to.NAME"} {
		if !slices.Contains(keys, known) {
			t.Errorf("%s is not among the keys that were found: %v", known, keys)
		}
	}
	page := testutil.SubstratePage(t)
	if missing := testutil.Undocumented(page, keys); len(missing) != 0 {
		t.Errorf("the page does not name %v", missing)
	}
	if gone := testutil.Without(testutil.Documented(page, "The workflow files"), keys); len(gone) != 0 {
		t.Errorf("the page names %v, which a workflow file does not have", gone)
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

func TestAC1TheRoomOfThePageWorksAsThePageSays(t *testing.T) {
	t.Parallel()
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n#### A gate that judges the room\n")
	_, example, _ := strings.Cut(section, "```toml\n")
	example, rest, _ := strings.Cut(example, "```")
	_, script, _ := strings.Cut(rest, "```sh\n")
	script, _, _ = strings.Cut(script, "```")
	dir := t.TempDir()
	for name, text := range map[string]string{"delivery.toml": example, "room": script, "story-shape": "#!/bin/sh\n", "plan": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	set := loaded(t, dir)
	if notes, err := Check(set); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}
	w := newWorld(t, set)
	w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
		env := []string{"SATELLE_CATEGORY=" + w.item(a.Item).Category}
		return Commands{Scripts: func(string) string { return dir }, Work: w.work, Env: env}.Run(ctx, a)
	})
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Step == "inbox", false })
	for i, category := range []string{"", "", "", "", "bug"} {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, Created{Category: category})
		w.approve(id)
		w.settle()
	}
	w.at("sto_2", "backlog")
	w.at("sto_3", "inbox")
	w.at("sto_4", "backlog")
	applied, state := w.fold()
	n := WhatNext(applied, state, w.now())
	if n.Full == nil || n.Full.Reason != "4 wait and the limit is 3" || len(n.Above) != 1 || n.Above[0].Reason != "a bug is let in: 3 wait and the limit is 3" {
		t.Fatalf("%+v", n)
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

func TestTheQuestionOfThePageCanBeApplied(t *testing.T) {
	t.Parallel()
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n### The question of a gate\n")
	_, example, _ := strings.Cut(section, "```toml\n")
	example, _, _ = strings.Cut(example, "```")
	dir := t.TempDir()
	const flow = "name = \"delivery\"\nstart = \"read\"\n[steps.read]\ngates = [\"must-hold\"]\npass = \"done\"\n[steps.done]\nend = true\n[workflows]\ndefault = \"delivery\"\n"
	if err := os.WriteFile(filepath.Join(dir, "delivery.toml"), []byte(flow+example), 0o644); err != nil {
		t.Fatal(err)
	}
	set := loaded(t, dir)
	if notes, err := Check(set); err != nil || len(notes) != 0 || set.Gates["must-hold"].Question == "" {
		t.Fatalf("%v %v", notes, err)
	}
}

func TestAC7TheExamplesOfTheBranchOfAStoryCanBeApplied(t *testing.T) {
	t.Parallel()
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n### The branch of a story\n")
	section, _, _ = strings.Cut(section, "\n### ")
	examples := strings.Split(section, "```toml\n")[1:]
	if len(examples) != 2 {
		t.Fatalf("the page has %d examples", len(examples))
	}
	for i, want := range [][]string{nil, {"release/*"}} {
		example, _, _ := strings.Cut(examples[i], "```")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "delivery.toml"), []byte(example), 0o644); err != nil {
			t.Fatal(err)
		}
		set := loaded(t, dir)
		if notes, err := Check(set); err != nil || len(notes) != 0 {
			t.Errorf("%v %v", notes, err)
		}
		if got := set.Workflows["delivery"].Steps["plan"].Branches; !slices.Equal(got, want) {
			t.Errorf("example %d lets the agent choose from %v and not from %v", i+1, got, want)
		}
	}
}
