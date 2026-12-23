package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

const applyTable = "\n[apply]\nworkflow = \"substrate\"\nby = [\"owner\"]\n"

func newRuledWorld(t *testing.T, changes ...string) *world {
	t.Helper()
	w := newWorld(t, changes...)
	w.edit("satelle.toml", "\n[people]", applyTable+"\n[people]")
	w.commit(w.factory, "Name the workflow that applies")
	w.ok("apply")
	return w
}

func (w *world) substrate(title, orders string) string {
	w.t.Helper()
	return w.story(title, orders, `repository = "factory"`, `category = "substrate"`)
}

func (w *world) head() string { return w.git(w.factory, "rev-parse", "HEAD") }

type appliedAs struct {
	Set     struct{ Source string }
	Brought struct{ Item, As, Reason, Cannot string }
}

func (w *world) lastApplied() (e entry, said appliedAs) {
	w.t.Helper()
	all := w.entries("", "applied")
	e = all[len(all)-1]
	w.must(json.Unmarshal(e.Evidence, &said))
	return e, said
}

func TestAC2OnlyAStepOfAStoryInTheNamedWorkflowApplies(t *testing.T) {
	t.Parallel()
	w := newRuledWorld(t, "scripts/pr", "point pr-before", `"$SATELLE" apply >> "$STAGE/tried" 2>&1 || true`)
	before := w.lastSource()
	const want = "only a step of a story in workflow substrate applies a commit of the factory: raise a story that workflow substrate takes"
	w.refused(want, "apply")
	w.serve()
	other := w.story("Part one", part("one", "2", "2"))
	w.at("done", other)
	if said := w.read("tried"); !strings.Contains(said, other+" is in workflow delivery, and only workflow substrate applies") {
		t.Errorf("AC2: a step of another workflow applies: %s", said)
	}
	id := w.substrate("Change the plan", "make .satelle/skills/plan.md none | Plan it well.")
	w.at("done", id)
	e, said := w.lastApplied()
	if said.Set.Source != w.head() || said.Set.Source == before || said.Brought.Item != id || e.Kind != "satelle" {
		t.Errorf("AC2: %+v by %s", said, e.Actor)
	}
	w.edit("skills/plan.md", "Plan it well.", "Plan nothing.")
	w.commit(w.factory, "By hand")
	was := w.env
	for _, mark := range []string{"NOTHING=1", "SATELLE_ITEM=" + id, "CLAUDECODE=1"} {
		w.env = append(slices.Clone(was), mark)
		w.refused(want, "apply")
	}
	w.env = was
	if got := w.lastSource(); got != said.Set.Source {
		t.Errorf("AC2: %s was applied by hand", got)
	}
	w.stop()
}

func (w *world) lastSource() string {
	w.t.Helper()
	_, said := w.lastApplied()
	return said.Set.Source
}

func TestAC3TheAppliedSettingCounts(t *testing.T) {
	t.Parallel()
	w := newRuledWorld(t)
	start := w.head()
	const want = "only a step of a story in workflow substrate applies"
	for _, to := range []string{"", strings.Replace(applyTable, `"substrate"`, `"delivery"`, 1)} {
		w.edit("satelle.toml", applyTable, to)
		w.commit(w.factory, "Change the setting by hand")
		w.refused(want, "apply")
		w.git(w.factory, "reset", "--quiet", "--hard", start)
	}
	data := w.git(w.factory, "show", "HEAD:.satelle/satelle.toml") + "\n"
	w.write(filepath.Join(w.stage, "free.toml"), strings.Replace(data, applyTable, "", 1))
	w.serve()
	id := w.substrate("Take the setting away", "copy .satelle/satelle.toml free.toml")
	w.at("done", id)
	if got := w.lastSource(); got == start {
		t.Fatal("AC3: the story applied nothing")
	}
	w.stop()
	w.edit("satelle.toml", "items = 4", "items = 3")
	w.commit(w.factory, "Fewer items")
	w.ok("apply")
	if got := w.lastSource(); got != w.head() {
		t.Errorf("AC3: %s is applied", got)
	}
}

func TestAC6LogStatusAndDoctorNameTheStoryOrSayThatThereIsNone(t *testing.T) {
	t.Parallel()
	w := newRuledWorld(t)
	w.install()
	note := func() (notes []string) {
		var found []host.Finding
		w.json(&found, "doctor")
		for _, f := range found {
			if !f.Works {
				t.Errorf("AC6: doctor finds a fault: %+v", f)
			}
			if f.What == "applied commit" || f.What == "apply" {
				notes = append(notes, f.Note)
			}
		}
		return notes
	}
	if got := w.ok("status"); !strings.Contains(got, "\nthe applied commit was brought by no story\n") {
		t.Errorf("AC6: status says %s", got)
	}
	if s := w.status(); s.Brought.Item != "" || s.Applies != "substrate" {
		t.Errorf("AC6: %+v and %s", s.Brought, s.Applies)
	}
	if got := note(); !slices.Equal(got, []string{"brought by no story"}) {
		t.Errorf("AC6: doctor notes %q", got)
	}
	w.serve()
	id := w.substrate("Change the plan", "make .satelle/skills/plan.md none | Plan it well.")
	w.at("done", id)
	if got := w.ok("status"); !strings.Contains(got, "\nthe applied commit was brought by "+id+"\n") || w.status().Brought.Item != id {
		t.Errorf("AC6: status says %s", got)
	}
	if got := note(); len(got) != 0 {
		t.Errorf("AC6: doctor notes %q", got)
	}
	if got := w.ok("log"); !strings.Contains(got, "applied commit "+w.head()+", brought by "+id) {
		t.Errorf("AC6: the log says %s", got)
	}
	w.stop()
	w.edit("satelle.toml", "items = 4", "items = 3")
	w.commit(w.factory, "Fewer items")
	if got := w.ok("status"); !strings.Contains(got, "waits: a story of workflow substrate applies it") {
		t.Errorf("AC6: status says %s", got)
	}
}

func TestAC7WithoutTheSettingApplyWorksByHandAndSaysSo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	const none = "no workflow is named that applies commits of the factory"
	w.edit("satelle.toml", "items = 4", "items = 3")
	w.commit(w.factory, "Fewer items")
	if got := w.ok("status"); !strings.Contains(got, "waits: satelle apply\n") || !strings.Contains(got, "\nthe applied commit was brought by no story, and "+none+"\n") {
		t.Errorf("AC7: status says %s", got)
	}
	w.ok("apply")
	if got := w.lastSource(); got != w.head() {
		t.Errorf("AC7: %s is applied", got)
	}
	if got := w.ok("doctor"); !strings.Contains(got, "ok     apply: "+none) {
		t.Errorf("AC7: doctor says %s", got)
	}
	for _, args := range [][]string{{"apply", "now"}, {"apply", "--first"}, {"apply", "--repair"}, {"apply", "--story", "sto_1"}, {"apply", "--first", "x", "--story", "sto_1"}} {
		w.refused("satelle COMMAND", args...)
	}
}

func TestAC8TheExampleOfThePageIsNotInTheProgram(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile("../../docs/SUBSTRATE.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(page), "\n## Only a story applies the substrate\n")
	section, _, _ = strings.Cut(section, "\n## ")
	blocks := regexp.MustCompile("(?s)```[a-z]+\n(.*?)```").FindAllStringSubmatch(section, -1)
	if len(blocks) != 5 {
		t.Fatalf("AC8: the example has %d parts", len(blocks))
	}
	binary, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range blocks {
		for _, line := range strings.Split(block[1], "\n") {
			if len(line) > 24 && bytes.Contains(binary, []byte(line)) {
				t.Errorf("AC8: the program holds %q of the example", line)
			}
		}
	}
}
