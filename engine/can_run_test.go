package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	roleList = "[can_run]\nroles = [\"orchestrator\", \"worker\", \"tester\", \"builder\"]\ndefault = \"worker\"\n"
	roleFlow = `name = "small"
start = "first"

[steps.first]
command = "work"
role = "builder"
needs = ["plain"]
gates = [["other", "own"], ["asked"]]
pass = "second"

[steps.second]
command = "work"
gates = ["plain"]
pass = "last"

[steps.last]
end = true

[[route]]
from = ["first"]
to = "second"
gates = ["routed"]

[gates.plain]
command = "look"

[gates.other]
command = "look"

[gates.own]
command = "look"
role = "tester"

[gates.asked]
ask = "send"
answer = "reply"
role = "tester"

[gates.routed]
command = "look"

[workflows]
default = "small"

`
)

func rolesIn(t *testing.T, text string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "small.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func withRoles(t *testing.T, source, text string) *Set {
	t.Helper()
	set := loaded(t, rolesIn(t, text))
	set.Source = source
	return set
}

func TestAGateThatNamesNoRoleNeedsThatOfItsStepAndOtherWorkThatOfTheList(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withRoles(t, "listed", roleFlow+roleList))
	finds := func(id, what string, want ...string) (due []Action) {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		var got []string
		for _, a := range all {
			if a.Item == id {
				due = append(due, a)
				got = append(got, fmt.Sprintf("%s %s: %s", a.Kind, a.Gate, a.ForRole))
			}
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Fatalf("%s: %q is due, and not %q", what, got, want)
		}
		return due
	}
	passes := func(due []Action) {
		t.Helper()
		for _, a := range due {
			w.must(w.book.Do(a, satelle, "host-1"))
			if a.Kind != KindMove {
				w.must(w.book.Finish(a.Answer(Passed, "so"), satelle))
			}
		}
	}
	begins := func(id string) {
		t.Helper()
		w.create(id, Created{})
		w.must(w.book.Revise(id, Revision{ID: "one"}, satelle))
	}
	begins("sto_1")
	begins("sto_2")
	passes(finds("sto_1", "a gate before the work", "command plain: builder"))
	passes(finds("sto_1", "the work", "command : builder"))
	passes(finds("sto_1", "two gates", "command other: builder", "command own: tester"))
	passes(finds("sto_1", "a question", "ask asked: tester"))
	due := finds("sto_1", "its answer", "check asked: tester")
	w.must(w.book.Finish(due[0].Answer(Passed, "so"), satelle))
	passes(finds("sto_1", "the move", "move : "))
	finds("sto_1", "a step without a role", "command : worker")
	w.must(w.book.Move("sto_2", "second", "", "go on", owner))
	finds("sto_2", "the gate of a route", "command routed: builder")

	before := withRoles(t, "before", strings.NewReplacer("role = \"builder\"\n", "", "role = \"tester\"\n", "").Replace(roleFlow))
	w = newWorld(t, before)
	begins("sto_1")
	passes(finds("sto_1", "a gate without a list", "command plain: "))
	passes(finds("sto_1", "work without a list", "command : "))
	w.applies(withRoles(t, "listed", roleFlow+roleList))
	finds("sto_1", "a story from before the list", "command other: worker", "command own: worker")

	w = newWorld(t, withRoles(t, "listed", roleFlow+roleList))
	begins("sto_1")
	passes(finds("sto_1", "a gate before the work", "command plain: builder"))
	passes(finds("sto_1", "the work", "command : builder"))
	w.applies(withRoles(t, "less", strings.ReplaceAll(roleFlow, "\"builder\"", "\"worker\"")+strings.Replace(roleList, ", \"builder\"", "", 1)))
	finds("sto_1", "a story whose role was taken out of the list", "command other: worker", "command own: tester")
}

func TestCheckRefusesARoleThatTheListDoesNotHold(t *testing.T) {
	t.Parallel()
	const unlisted = ", which is not in the list can_run.roles of the workflows"
	list := func(text string) string { return "[can_run]\n" + text + "\n" }
	plain := strings.NewReplacer("role = \"builder\"\n", "", "role = \"tester\"\n", "").Replace(roleFlow)
	for name, c := range map[string]struct {
		text     string
		machines map[string][]string
		want     string
	}{
		"roles that no machine has":   {roleFlow + roleList, nil, ""},
		"roles of a machine":          {roleFlow + roleList, map[string][]string{"nut": {"tester", "worker"}}, ""},
		"no list and no role":         {plain, nil, ""},
		"no roles":                    {plain + list("default = \"worker\""), nil, "can_run: roles names no role\ncan_run: default is \"worker\", which is not one of its roles, and work that names no role belongs to it"},
		"a role twice":                {plain + list("roles = [\"a\", \"b\", \"a\"]\ndefault = \"b\""), nil, "can_run: roles names \"a\" twice"},
		"a role without a name":       {plain + list("roles = [\"a\", \"\"]\ndefault = \"a\""), nil, "can_run: roles names \"\", and a role is one word without a comma"},
		"a role with a comma":         {plain + list("roles = [\"a,b\"]\ndefault = \"a,b\""), nil, "can_run: roles names \"a,b\", and a role is one word without a comma"},
		"a role of two words":         {plain + list("roles = [\"a b\"]\ndefault = \"a b\""), nil, "can_run: roles names \"a b\", and a role is one word without a comma"},
		"no default":                  {plain + list("roles = [\"a\"]"), nil, "can_run: default is \"\", which is not one of its roles, and work that names no role belongs to it"},
		"a step":                      {strings.Replace(roleFlow, "\"builder\"", "\"bilder\"", 1) + roleList, nil, "workflow small, step first: role names \"bilder\"" + unlisted},
		"a gate":                      {strings.Replace(roleFlow, "\"tester\"", "\"testr\"", 1) + roleList, nil, "gate own: role names \"testr\"" + unlisted},
		"a machine":                   {roleFlow + roleList, map[string][]string{"nut": {"worker", "testr"}}, "machines.nut.can_run names \"testr\"" + unlisted},
		"a machine and no list":       {plain, map[string][]string{"nut": {"tester"}}, "machines.nut.can_run names \"tester\"" + unlisted},
		"a step and no list":          {strings.Replace(plain, "command = \"work\"\n", "command = \"work\"\nrole = \"tester\"\n", 1), nil, "workflow small, step first: role names \"tester\"" + unlisted},
		"the one that hands work out": {plain, map[string][]string{"nut": {Orchestrator}}, "machines.nut.can_run names \"orchestrator\"" + unlisted},
	} {
		set := withRoles(t, "", c.text)
		set.MachinesRun = c.machines
		got := ""
		notes, err := Check(set)
		if err != nil {
			got = err.Error()
		}
		if got != c.want || len(notes) != 0 {
			t.Errorf("%s: %q, want %q, with the notes %q", name, got, c.want, notes)
		}
	}

	dir := t.TempDir()
	for name, text := range map[string]string{"small.toml": roleFlow + roleList, "twice.toml": roleList} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Load(dir); err == nil || err.Error() != "twice.toml: table can_run is already written in small.toml" {
		t.Errorf("two lists: %v", err)
	}
}

const roleTable = "[can_run.roles]\norchestrator = []\nsmith = [\"small\"]\nscribe = [\"small\"]\n"

var plainRoles = strings.NewReplacer("role = \"builder\"\n", "", "role = \"tester\"\n", "").Replace(roleFlow)

func TestAWorkflowCanStandInSeveralRoles(t *testing.T) {
	t.Parallel()
	set := withRoles(t, "table", plainRoles+roleTable)
	if notes, err := Check(set); err != nil || len(notes) != 0 {
		t.Fatalf("check says %v, with the notes %q", err, notes)
	}
	applied, _ := newWorld(t, set).fold()
	for workflow, want := range map[string][]string{"small": {"scribe", "smith"}, "gone": nil} {
		if got, byWorkflow := applied.RolesWith(workflow); !byWorkflow || !slices.Equal(got, want) {
			t.Errorf("workflow %s is in the roles %q, and not %q: %v", workflow, got, want, byWorkflow)
		}
	}
}

func TestCheckRefusesRolesThatDoNotFitTheWorkflows(t *testing.T) {
	t.Parallel()
	const beside = " stands beside roles that list workflows: take it out"
	for name, c := range map[string]struct {
		text     string
		machines map[string][]string
		want     string
	}{
		"a workflow that is not there": {plainRoles + roleTable + "judge = [\"smal\"]\n", nil, "can_run: role judge lists workflow \"smal\", which is not there"},
		"a workflow in no role":        {plainRoles + "[can_run.roles]\nsmith = []\n", nil, "workflow small is in no role of can_run.roles"},
		"a default":                    {plainRoles + "[can_run]\ndefault = \"smith\"\n" + roleTable, nil, "can_run: default" + beside},
		"a role at a step":             {strings.Replace(plainRoles, "command = \"work\"\n", "command = \"work\"\nrole = \"smith\"\n", 1) + roleTable, nil, "workflow small, step first: role" + beside},
		"a role at a gate":             {strings.Replace(plainRoles, "[gates.own]\n", "[gates.own]\nrole = \"judge\"\n", 1) + roleTable, nil, "gate own: role" + beside},
		"a machine":                    {plainRoles + roleTable, map[string][]string{"nut": {"smith", "smth"}}, "machines.nut.can_run names \"smth\", which is not in the list can_run.roles of the workflows"},
		"no role":                      {plainRoles + "[can_run.roles]\n", nil, "can_run: roles names no role\nworkflow small is in no role of can_run.roles"},
		"a role of two words":          {plainRoles + roleTable + "\"a b\" = []\n", nil, "can_run: roles names \"a b\", and a role is one word without a comma"},
	} {
		set := withRoles(t, "", c.text)
		set.MachinesRun = c.machines
		if _, err := Check(set); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, and not %q", name, err, c.want)
		}
	}
	const neither = "can_run: roles is neither a list of names nor a table that gives each role its workflows"
	for roles, want := range map[string]string{
		"roles = \"smith\"":               neither,
		"roles = [\"smith\", 1]":          neither,
		"roles = {smith = \"small\"}":     "can_run.roles.smith is not a list of workflows",
		"roles = {smith = [[\"small\"]]}": "can_run.roles.smith is not a list of workflows",
	} {
		if _, err := Load(rolesIn(t, plainRoles+"[can_run]\n"+roles+"\n")); err == nil || err.Error() != "small.toml: "+want {
			t.Errorf("%s: %v, and not %q", roles, err, want)
		}
	}
}

func TestLoadNamesCanRunForAKeyThatItTakesThePlaceOf(t *testing.T) {
	t.Parallel()
	const own = "\n[gates.own]\n"
	for _, c := range []struct{ at, key, value string }{
		{"[steps.first]\n", "steps.first.labels", "[\"heavy\"]"},
		{"[steps.first]\n", "steps.first.labels", "[]"},
		{"[steps.first]\n", "steps.first.label_wait", "\"1h\""},
		{"[steps.first]\n", "steps.first.label_wait", "\"0s\""},
		{own, "gates.own.labels", "[\"heavy\"]"},
		{own, "gates.own.labels", "[]"},
		{own, "gates.own.label_wait", "\"1h\""},
		{own, "gates.own.label_wait", "\"0s\""},
	} {
		before, after, _ := strings.Cut(plainFlow, c.at)
		name := c.key[strings.LastIndex(c.key, ".")+1:]
		_, err := Load(rolesIn(t, "colour = 1\n"+before+c.at+name+" = "+c.value+"\n"+after))
		line := strings.Count("colour = 1\n"+before+c.at, "\n") + 1
		want := fmt.Sprintf("small.toml: %s on line %d is not read any more, and can_run takes its place: ", c.key, line)
		if !errors.As(err, new(Replaced)) || !strings.HasPrefix(err.Error(), want) || strings.Contains(err.Error(), "colour") {
			t.Errorf("%s = %s: %v, and not %q", c.key, c.value, err, want)
		}
	}
	_, err := Load(rolesIn(t, strings.Replace(plainFlow, "[steps.first]\n", "[steps.first]\nlabel_wait = \"1h\"\nlabels = [\"heavy\"]\n", 1)))
	if err == nil || !strings.Contains(err.Error(), "steps.first.label_wait on line 5 ") || !strings.Contains(err.Error(), "steps.first.labels on line 6 ") {
		t.Errorf("both keys: %v", err)
	}
	_, err = Load(rolesIn(t, strings.Replace(plainFlow, "[steps.first]\n", "[steps.first]\ncolour = 1\n", 1)))
	if !errors.As(err, new(UnknownKey)) || err.Error() != "small.toml: unknown key steps.first.colour on line 5" {
		t.Errorf("another key that is not known: %v", err)
	}
}

func TestAFactoryWithoutRolesKeepsItsVersion(t *testing.T) {
	t.Parallel()
	set := loaded(t, edited(t))
	holds := func() (names []string) {
		t.Helper()
		text, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"CanRun", "MachinesRun", "Role"} {
			if strings.Contains(string(text), "\""+name+"\":") {
				names = append(names, name)
			}
		}
		return names
	}
	if got := holds(); len(got) != 0 {
		t.Errorf("without roles the version is made of %v too", got)
	}
	was := set.Version()
	set.CanRun, set.MachinesRun = &CanRun{Roles: []string{"worker"}, Default: "worker"}, map[string][]string{"nut": {"worker"}}
	if text, err := json.Marshal(set.CanRun); err != nil || string(text) != `{"Roles":["worker"],"Default":"worker"}` {
		t.Errorf("a list of names makes the version of %s: %v", text, err)
	}
	for name, g := range set.Gates {
		g.Role = "worker"
		set.Gates[name] = g
	}
	if got := holds(); len(got) != 3 || set.Version() == was {
		t.Errorf("with roles the version is made of %v, and is another: %v", got, set.Version() != was)
	}
}

func TestAScheduleForMachinesNeedsTheRolesOfAllItsWork(t *testing.T) {
	t.Parallel()
	const upkeepOf = "[schedules.tidy]\nworkflow = \"small\"\nevery = \"1h\"\nrepository = \"child\"\non = "
	for on, want := range map[string][]string{OnMachine: {"builder", "tester", "worker"}, OnFactory: nil} {
		w := newWorld(t, withRoles(t, "listed", roleFlow+roleList+upkeepOf+"\""+on+"\"\n"))
		applied, _ := w.fold()
		if got := applied.RolesOf("tidy"); !slices.Equal(got, want) {
			t.Errorf("a schedule on = %s needs %v, and not %v", on, got, want)
		}
	}
}
