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

const roleFlow = `name = "small"
start = "first"

[steps.first]
command = "work"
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

[gates.asked]
ask = "send"
answer = "reply"

[gates.routed]
command = "look"

[workflows]
default = "small"

`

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

const roleTable = "[can_run.roles]\norchestrator = []\nsmith = [\"small\"]\nscribe = [\"small\"]\n"

func TestAWorkflowCanStandInSeveralRoles(t *testing.T) {
	t.Parallel()
	set := withRoles(t, "table", roleFlow+roleTable)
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
	const unlisted = ", which is not in the list can_run.roles of the workflows"
	for name, c := range map[string]struct {
		text     string
		machines map[string][]string
		want     string
	}{
		"a workflow that is not there": {roleFlow + roleTable + "judge = [\"smal\"]\n", nil, "can_run: role judge lists workflow \"smal\", which is not there"},
		"a workflow in no role":        {roleFlow + "[can_run.roles]\nsmith = []\n", nil, "workflow small is in no role of can_run.roles"},
		"a machine":                    {roleFlow + roleTable, map[string][]string{"nuc": {"smith", "smth"}}, "machines.nuc.can_run names \"smth\"" + unlisted},
		"a machine and no table":       {roleFlow, map[string][]string{"nuc": {"smith"}}, "machines.nuc.can_run names \"smith\"" + unlisted},
		"the one that hands work out":  {roleFlow, map[string][]string{"nuc": {Orchestrator}}, "machines.nuc.can_run names \"orchestrator\"" + unlisted},
		"no roles":                     {roleFlow + "[can_run]\n", nil, "can_run: roles names no role\nworkflow small is in no role of can_run.roles"},
		"a role without a name":        {roleFlow + roleTable + "\"\" = []\n", nil, "can_run: roles names \"\", and a role is one word without a comma"},
		"a role with a comma":          {roleFlow + roleTable + "\"a,b\" = []\n", nil, "can_run: roles names \"a,b\", and a role is one word without a comma"},
		"no role":                      {roleFlow + "[can_run.roles]\n", nil, "can_run: roles names no role\nworkflow small is in no role of can_run.roles"},
		"a role of two words":          {roleFlow + roleTable + "\"a b\" = []\n", nil, "can_run: roles names \"a b\", and a role is one word without a comma"},
	} {
		set := withRoles(t, "", c.text)
		set.MachinesRun = c.machines
		if _, err := Check(set); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, and not %q", name, err, c.want)
		}
	}
	for roles, want := range map[string]string{
		"roles = \"smith\"":               "can_run.roles is not a table that gives each role its workflows",
		"roles = {smith = \"small\"}":     "can_run.roles.smith is not a list of workflows",
		"roles = {smith = [[\"small\"]]}": "can_run.roles.smith is not a list of workflows",
	} {
		if _, err := Load(rolesIn(t, roleFlow+"[can_run]\n"+roles+"\n")); err == nil || err.Error() != "small.toml: "+want {
			t.Errorf("%s: %v, and not %q", roles, err, want)
		}
	}
	dir := rolesIn(t, roleFlow+roleTable)
	if err := os.WriteFile(filepath.Join(dir, "twice.toml"), []byte(roleTable), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || err.Error() != "twice.toml: table can_run is already written in small.toml" {
		t.Errorf("two tables: %v", err)
	}
}

func TestLoadNamesWhatTakesThePlaceOfAKeyThatIsNotReadAnyMore(t *testing.T) {
	t.Parallel()
	const (
		own     = "\n[gates.own]\n"
		instead = " is not read any more, and can_run.roles takes its place: "
		aList   = "can_run.roles as a list of names" + instead
	)
	for _, c := range []struct{ at, key, value string }{
		{"[steps.first]\n", "steps.first.labels", "[\"heavy\"]"},
		{"[steps.first]\n", "steps.first.labels", "[]"},
		{"[steps.first]\n", "steps.first.label_wait", "\"1h\""},
		{"[steps.first]\n", "steps.first.label_wait", "\"0s\""},
		{own, "gates.own.labels", "[\"heavy\"]"},
		{own, "gates.own.labels", "[]"},
		{own, "gates.own.label_wait", "\"1h\""},
		{own, "gates.own.label_wait", "\"0s\""},
		{"[steps.first]\n", "steps.first.role", "\"smith\""},
		{own, "gates.own.role", "\"\""},
	} {
		before, after, _ := strings.Cut(plainFlow, c.at)
		name := c.key[strings.LastIndex(c.key, ".")+1:]
		_, err := Load(rolesIn(t, "colour = 1\n"+before+c.at+name+" = "+c.value+"\n"+after))
		line := strings.Count("colour = 1\n"+before+c.at, "\n") + 1
		want := fmt.Sprintf("small.toml: %s on line %d%s", c.key, line, instead)
		if !errors.As(err, new(Replaced)) || !strings.HasPrefix(err.Error(), want) || strings.Contains(err.Error(), "colour") {
			t.Errorf("%s = %s: %v, and not %q", c.key, c.value, err, want)
		}
	}
	for text, want := range map[string][]string{
		"[can_run]\ndefault = \"smith\"\n":                                  {"can_run.default on line 2" + instead},
		"[can_run]\ndefault = \"smith\"\n" + roleTable:                      {"can_run.default on line 2" + instead},
		"[can_run]\nroles = [\"smith\"]\n":                                  {aList},
		"[can_run]\nroles = []\n":                                           {aList},
		"[can_run]\nroles = [\"smith\", 1]\n":                               {aList},
		"[can_run]\nroles = [\"smith\"]\ndefault = \"smith\"\ncolour = 1\n": {"can_run.default on line 3" + instead, aList},
	} {
		_, err := Load(rolesIn(t, text))
		if !errors.As(err, new(Replaced)) || strings.Contains(err.Error(), "colour") || strings.Count(err.Error(), instead) != len(want) ||
			slices.ContainsFunc(want, func(line string) bool { return !strings.Contains(err.Error(), line) }) {
			t.Errorf("%s: %v, and not %q", text, err, want)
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
	set.CanRun, set.MachinesRun = &CanRun{Roles: []string{"worker"}, Workflows: map[string][]string{"worker": {"small"}}}, map[string][]string{"nuc": {"worker"}}
	if text, err := json.Marshal(set.CanRun); err != nil || string(text) != `{"Roles":["worker"],"Workflows":{"worker":["small"]}}` {
		t.Errorf("a table of roles makes the version of %s: %v", text, err)
	}
	for name, g := range set.Gates {
		g.Role = "worker"
		set.Gates[name] = g
	}
	if got := holds(); len(got) != 3 || set.Version() == was {
		t.Errorf("with roles the version is made of %v, and is another: %v", got, set.Version() != was)
	}
}
