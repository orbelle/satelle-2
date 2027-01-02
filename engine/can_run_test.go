package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

const roleTable = "[can_run.roles]\nlead = []\nsmith = [\"small\"]\nscribe = [\"small\"]\n"

func TestAWorkflowCanStandInSeveralRoles(t *testing.T) {
	t.Parallel()
	set := withRoles(t, "table", roleFlow+roleTable)
	if notes, err := Check(set); err != nil || len(notes) != 0 {
		t.Fatalf("check says %v, with the notes %q", err, notes)
	}
	applied, _ := newWorld(t, set).fold()
	for workflow, want := range map[string][]string{"small": {"scribe", "smith"}, "gone": nil} {
		if got, _, byWorkflow := applied.RolesWith(workflow, ""); !byWorkflow || !slices.Equal(got, want) {
			t.Errorf("workflow %s is in the roles %q, and not %q: %v", workflow, got, want, byWorkflow)
		}
	}
}

func TestARoleCanListAGateBesideWorkflows(t *testing.T) {
	t.Parallel()
	text := strings.Replace(roleFlow, "[\"other\", \"own\"]", "[\"small\", \"own\"]", 1)
	text = strings.Replace(text, "[gates.other]", "[gates.small]", 1)
	set := withRoles(t, "gates", text+"[can_run.roles]\nsmith = [\"small\"]\ntester = [{ gate = \"small\" }, { gate = \"own\" }]\n")
	if notes, err := Check(set); err != nil || len(notes) != 0 {
		t.Fatalf("check says %v, with the notes %q", err, notes)
	}
	applied, _ := newWorld(t, set).fold()
	for gate, want := range map[string][2]string{"": {"smith", "workflow small"}, "plain": {"smith", "workflow small"}, "small": {"tester", "gate small"}, "own": {"tester", "gate own"}} {
		if roles, of, _ := applied.RolesWith("small", gate); !slices.Equal(roles, want[:1]) || of != want[1] {
			t.Errorf("gate %q goes to the roles %q for %s, and not to %q", gate, roles, of, want)
		}
	}
}

func TestLeadAndOrchestratorAreTheSameRoleOfAMachine(t *testing.T) {
	t.Parallel()
	names, want := []string{"lead", Orchestrator}, []string{"lead"}
	for _, table := range names {
		for _, file := range names {
			for _, start := range names {
				set := withRoles(t, "", roleFlow+"[can_run.roles]\n"+table+" = [\"small\", { gate = \"own\" }]\nsmith = []\n[can_run.about]\n"+start+" = \"It leads.\"\n")
				set.MachinesRun = map[string][]string{"nut": {file}}
				what := fmt.Sprintf("%s in the table, %s in the file and %s at the start", table, file, start)
				if _, err := Check(set); err != nil {
					t.Errorf("%s: check says %v", what, err)
				}
				applied := Applied{Current: "now", Sets: map[string]*Set{"now": set}}
				for machine, said := range map[string][]string{"nut": nil, "box": {start}, "both": names} {
					if roles, unknown := applied.CanRun(machine, said); !slices.Equal(roles, want) || len(unknown) != 0 {
						t.Errorf("%s: %s can run %q, and %q are not known", what, machine, roles, unknown)
					}
				}
				if line := applied.About("lead"); line != "It leads." {
					t.Errorf("%s: the line of lead is %q", what, line)
				}
				for _, gate := range []string{"", "own"} {
					if roles, _, _ := applied.RolesWith("small", gate); !slices.Equal(roles, want) {
						t.Errorf("%s: gate %q of the workflow goes to %q", what, gate, roles)
					}
				}
				if applied.CallsAgents([]string{start}) {
					t.Errorf("%s: a role with only commands calls an agent", what)
				}
			}
		}
	}
}

func TestAMachineTakesTheWorkflowsAndTheListedGatesOfItsRoles(t *testing.T) {
	t.Parallel()
	applied := func(set *Set) Applied { return Applied{Current: "now", Sets: map[string]*Set{"now": set}} }
	listed := applied(withRoles(t, "", roleFlow+"[can_run.roles]\nlead = []\nsmith = [\"small\"]\nscribe = [\"small\", { gate = \"own\" }]\ntester = [{ gate = \"own\" }, { gate = \"other\" }]\n"))
	for name, c := range map[string]struct {
		applied Applied
		roles   []string
		want    string
	}{
		"no roles":                  {listed, nil, "every workflow"},
		"a role with nothing":       {listed, []string{"lead"}, "no workflow"},
		"a workflow":                {listed, []string{"lead", "smith"}, "workflow small"},
		"gates":                     {listed, []string{"tester"}, "gates other, own"},
		"several roles":             {listed, []string{"smith", "scribe", "tester"}, "workflow small; gates other, own"},
		"a role that is not listed": {listed, []string{"smith", "smth"}, "no workflow"},
		"no table and no roles":     {applied(withRoles(t, "", roleFlow)), nil, "every workflow"},
		"no table and a role":       {applied(withRoles(t, "", roleFlow)), []string{"smith"}, "no workflow"},
	} {
		roles, unknown := c.applied.CanRun("box", c.roles)
		if got := c.applied.Takes(roles, unknown).String(); got != c.want {
			t.Errorf("%s: the machine takes %s, and not %s", name, got, c.want)
		}
	}
}

func TestWhichRolesHaveWorkThatCallsAnAgent(t *testing.T) {
	t.Parallel()
	const (
		table   = "[can_run.roles]\norchestrator = []\nsmith = [\"small\"]\ntester = [{ gate = \"own\" }]\n"
		command = "command = \"look\""
		review  = "review = \"judge\"\nagents = [\"coder\"]"
	)
	reviewed := func(gate string) [2]string {
		return [2]string{"[gates." + gate + "]\n" + command, "[gates." + gate + "]\n" + review}
	}
	smith, tester, both, bare := []string{"smith"}, []string{"tester"}, []string{"smith", "tester"}, []string{Orchestrator}
	for name, c := range map[string]struct {
		change  [2]string
		actions *Actions
		look    string
		talk    bool
		calls   [][]string
		not     [][]string
	}{
		"only commands":                      {calls: [][]string{nil, {"smth"}, {"tester", "smth"}}, not: [][]string{smith, tester, both, bare}},
		"no table":                           {change: [2]string{table, ""}, calls: [][]string{nil, smith}},
		"a step of an agent":                 {change: [2]string{"[steps.second]\ncommand = \"work\"", "[steps.second]\nagent = \"coder\"\nskill = \"do\""}, calls: [][]string{smith, both}, not: [][]string{tester, bare}},
		"a review that a role lists":         {change: reviewed("own"), calls: [][]string{tester, both}, not: [][]string{smith, bare}},
		"a review that no role lists":        {change: reviewed("other"), calls: [][]string{smith, both}, not: [][]string{tester, bare}},
		"a review of a route":                {change: reviewed("routed"), calls: [][]string{smith}, not: [][]string{tester, bare}},
		"a review before the push":           {change: [2]string{"needs = [\"plain\"]", "before_push = [\"judged\"]"}, calls: [][]string{smith}, not: [][]string{tester, bare}},
		"a review when a story waits longer": {look: "judged", calls: [][]string{smith}, not: [][]string{tester, bare}},
		"the talk of a request":              {talk: true, calls: [][]string{smith, both}, not: [][]string{tester, bare}},
		"a review of actions":                {actions: &Actions{Decide: &ActionReview{Agent: "coder", Skill: "judge"}}, calls: [][]string{smith, both}, not: [][]string{tester, bare}},
		"actions that nobody reviews":        {actions: &Actions{First: ForOrchestrator}, not: [][]string{smith, tester, both, bare}},
	} {
		text := roleFlow + "[gates.judged]\n" + review + "\n" + table
		if c.change[0] != "" && !strings.Contains(text, c.change[0]) {
			t.Fatalf("%s: the workflow does not hold %q", name, c.change[0])
		}
		set := withRoles(t, "", strings.Replace(text, c.change[0], c.change[1], 1))
		set.Actions = c.actions
		if c.talk {
			set.Requests = &Requests{Workflow: "small", Talk: &Talk{Agent: "coder"}}
		}
		if c.look != "" {
			w := set.Workflows["small"]
			w.Look = &Look{Gate: c.look}
			set.Workflows["small"] = w
		}
		applied := Applied{Current: "now", Sets: map[string]*Set{"now": set}}
		for want, all := range map[bool][][]string{true: c.calls, false: c.not} {
			for _, roles := range all {
				if got := applied.CallsAgents(roles); got != want {
					t.Errorf("%s: the roles %q have work that calls an agent: %v", name, roles, got)
				}
			}
		}
	}
}

func TestWhichRolesHaveWorkThatPushes(t *testing.T) {
	t.Parallel()
	const (
		reads = "\nonly_reads = true"
		table = "[can_run.roles]\norchestrator = []\nsmith = [\"small\"]\ntester = [{ gate = \"own\" }]\n"
		child = "\nwhen = { repository = \"child\" }"
	)
	text := strings.NewReplacer("command = \"look\"", "command = \"look\""+reads, "command = \"work\"", "command = \"work\""+reads, "answer = \"reply\"", "answer = \"reply\""+reads).Replace(roleFlow) +
		"[gates.judged]\nreview = \"judge\"\nagents = [\"coder\"]\n[gates.scan]\ncommand = \"look\"\n" + table
	second := "[steps.second]\ncommand = \"work\"" + reads
	gate := func(name string) string { return "[gates." + name + "]\ncommand = \"look\"" }
	asked := "[gates.asked]\nask = \"send\"\nanswer = \"reply\""
	smith, tester, both, bare, unknown := []string{"smith"}, []string{"tester"}, []string{"smith", "tester"}, []string{Orchestrator}, []string{"smth"}
	all := [][]string{nil, smith, tester, both, bare, unknown}
	for name, c := range map[string]struct {
		change [2]string
		of     Action
		only   string
		pushes [][]string
	}{
		"scripts that only read":            {of: Action{Step: "second"}},
		"a review":                          {change: [2]string{"needs = [\"plain\"]", "needs = [\"judged\"]"}, of: Action{Step: "first", Gate: "judged"}},
		"the review of an action":           {of: Action{Step: "first", Gate: ReviewGate}},
		"an agent that writes nothing":      {change: [2]string{second, "[steps.second]\nagent = \"coder\"\nskill = \"do\""}, of: Action{Step: "second"}},
		"an agent that writes":              {change: [2]string{second, "[steps.second]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]"}, of: Action{Step: "second"}, pushes: [][]string{nil, smith, both, unknown}},
		"a script without the key":          {change: [2]string{second, "[steps.second]\ncommand = \"work\""}, of: Action{Step: "second"}, pushes: [][]string{nil, smith, both, unknown}},
		"a gate without the key":            {change: [2]string{gate("other") + reads, gate("other")}, of: Action{Step: "first", Gate: "other"}, pushes: [][]string{nil, smith, both, unknown}},
		"a gate of a route without the key": {change: [2]string{gate("routed") + reads, gate("routed")}, of: Action{Step: "first", Gate: "routed"}, pushes: [][]string{nil, smith, both, unknown}},
		"an ask without the key":            {change: [2]string{asked + reads, asked}, of: Action{Step: "first", Gate: "asked"}, pushes: [][]string{nil, smith, both, unknown}},
		"a gate that another role lists":    {change: [2]string{gate("own") + reads, gate("own")}, of: Action{Step: "first", Gate: "own"}, pushes: [][]string{nil, tester, both, unknown}},
		"a gate before the push":            {change: [2]string{second, second + "\nbefore_push = [\"scan\"]"}, of: Action{Step: "second"}, pushes: [][]string{nil, smith, both, unknown}},
		"a step of one repository":          {change: [2]string{second, "[steps.second]\ncommand = \"work\"" + child}, of: Action{Step: "second"}, only: "child", pushes: [][]string{nil, smith, both, unknown}},
		"a gate of one repository":          {change: [2]string{gate("plain") + reads, gate("plain") + child}, of: Action{Step: "second", Gate: "plain"}, only: "child", pushes: [][]string{nil, smith, both, unknown}},
	} {
		if c.change[0] != "" && !strings.Contains(text, c.change[0]) {
			t.Fatalf("%s: the workflow does not hold %q", name, c.change[0])
		}
		set, before := withRoles(t, "", strings.Replace(text, c.change[0], c.change[1], 1)), withRoles(t, "", text)
		if _, err := Check(set); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		applied := Applied{Current: "now", Sets: map[string]*Set{"now": set, "before": before}}
		c.of.Workflow, c.of.Version = "small", "now"
		if got := applied.WorkPushes(c.of); got != (c.pushes != nil) {
			t.Errorf("%s pushes: %v", name, got)
		}
		for _, roles := range all {
			want := slices.ContainsFunc(c.pushes, func(is []string) bool { return slices.Equal(is, roles) })
			for repository, want := range map[string]bool{"child": want, "moon": want && c.only == ""} {
				if got := applied.Pushes("now", roles, repository); got != want {
					t.Errorf("%s: the roles %q have work that pushes to %s: %v", name, roles, repository, got)
				}
			}
			if applied.Pushes("before", roles, "child") {
				t.Errorf("%s: the roles %q have work that pushes in the version before", name, roles)
			}
		}
	}
	set := withRoles(t, "", strings.Replace(text, table, "", 1))
	delete(set.Gates, "scan")
	applied := Applied{Current: "now", Sets: map[string]*Set{"now": set}}
	if applied.Pushes("now", smith, "child") {
		t.Error("without a table and without a script that pushes a role has work that pushes")
	}
	set.Workflows["small"].Steps["first"] = Step{Command: "work"}
	if !applied.Pushes("now", tester, "child") {
		t.Error("without a table a role has not all work")
	}
	if !applied.WorkPushes(Action{Workflow: "small", Version: "gone", Step: "second"}) || !applied.Pushes("gone", bare, "child") {
		t.Error("work of a version that is not known does not count as work that pushes")
	}
}

func TestCheckRefusesRolesThatDoNotFitTheWorkflows(t *testing.T) {
	t.Parallel()
	const (
		unlisted = ", which is not in the list can_run.roles of the workflows"
		notAList = "can_run.roles.smith is not a list of workflows and gates, where a gate is written { gate = \"NAME\" }"
	)
	for name, c := range map[string]struct {
		text     string
		machines map[string][]string
		want     string
	}{
		"a workflow that is not there":          {roleFlow + roleTable + "judge = [\"smal\"]\n", nil, "can_run: role judge lists workflow \"smal\", which is not there"},
		"a workflow in no role":                 {roleFlow + "[can_run.roles]\nsmith = []\n", nil, "workflow small is in no role of can_run.roles"},
		"a gate that is not there":              {roleFlow + roleTable + "judge = [{ gate = \"small\" }]\n", nil, "can_run: role judge lists gate \"small\", which is not there"},
		"a workflow with only a gate in a role": {roleFlow + "[can_run.roles]\nsmith = [{ gate = \"own\" }]\n", nil, "workflow small is in no role of can_run.roles"},
		"a gate before the push": {strings.Replace(roleFlow, "needs = [\"plain\"]\n", "before_push = [\"plain\"]\n", 1) + roleTable + "judge = [{ gate = \"plain\" }]\n", nil,
			"can_run: role judge lists gate plain, which is in before_push of step first of workflow small, and that runs where the step runs"},
		"a machine":                   {roleFlow + roleTable, map[string][]string{"nut": {"smith", "smth"}}, "machines.nut.can_run names \"smth\"" + unlisted},
		"a machine and no table":      {roleFlow, map[string][]string{"nut": {"smith"}}, "machines.nut.can_run names \"smith\"" + unlisted},
		"the one that hands work out": {roleFlow, map[string][]string{"nut": {Orchestrator}}, "machines.nut.can_run names \"lead\"" + unlisted},
		"both names of the lead":      {roleFlow + roleTable + "orchestrator = []\n", nil, "can_run: roles lists both lead and orchestrator, and they are the same role: keep lead"},
		"no roles":                    {roleFlow + "[can_run]\n", nil, "can_run: roles names no role\nworkflow small is in no role of can_run.roles"},
		"a line for no role":          {roleFlow + roleTable + "[can_run.about]\nsmth = \"It hammers.\"\n", nil, "can_run: about has a line for role \"smth\", which is not in the list can_run.roles"},
		"two lines for a role":        {roleFlow + roleTable + "[can_run.about]\nsmith = \"It hammers.\\nIt sings.\"\n", nil, "can_run: about.smith is longer than one line"},
		"both names in about":         {roleFlow + roleTable + "[can_run.about]\nlead = \"One.\"\norchestrator = \"Two.\"\n", nil, "can_run: about lists both lead and orchestrator, and they are the same role: keep lead"},
		"a role without a name":       {roleFlow + roleTable + "\"\" = []\n", nil, "can_run: roles names \"\", and a role is one word without a comma"},
		"a role with a comma":         {roleFlow + roleTable + "\"a,b\" = []\n", nil, "can_run: roles names \"a,b\", and a role is one word without a comma"},
		"no role":                     {roleFlow + "[can_run.roles]\n", nil, "can_run: roles names no role\nworkflow small is in no role of can_run.roles"},
		"a role of two words":         {roleFlow + roleTable + "\"a b\" = []\n", nil, "can_run: roles names \"a b\", and a role is one word without a comma"},
	} {
		set := withRoles(t, "", c.text)
		set.MachinesRun = c.machines
		if _, err := Check(set); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, and not %q", name, err, c.want)
		}
	}
	for roles, want := range map[string]string{
		"roles = \"smith\"":                                          "can_run.roles is not a table that gives each role its workflows",
		"roles = {smith = \"small\"}":                                notAList,
		"roles = {smith = [[\"small\"]]}":                            notAList,
		"roles = {smith = [{gate = 1}]}":                             notAList,
		"roles = {smith = [{gate = \"\"}]}":                          notAList,
		"roles = {smith = [{step = \"first\"}]}":                     notAList,
		"roles = {smith = [{gate = \"own\", workflow = \"small\"}]}": notAList,
	} {
		if _, err := Load(rolesIn(t, roleFlow+"[can_run]\n"+roles+"\n")); err == nil || err.Error() != "small.toml: "+want {
			t.Errorf("%s: %v, and not %q", roles, err, want)
		}
	}
	looked := loaded(t, lookedAt(t))
	looked.CanRun = &CanRun{Roles: []string{"smith"}, Workflows: map[string][]string{"smith": slices.Sorted(maps.Keys(looked.Workflows))}, Gates: map[string][]string{"smith": {"still-wanted"}}}
	if _, err := Check(looked); err != nil {
		t.Errorf("the gate of look that is a review: %v", err)
	}
	gate := looked.Gates["still-wanted"]
	gate.Command, gate.Review, gate.Agents = "vet", "", nil
	looked.Gates["still-wanted"] = gate
	const looks = "can_run: role smith lists gate still-wanted, which is a command and the gate of look of workflow delivery, and only the prime does that"
	if _, err := Check(looked); err == nil || err.Error() != looks {
		t.Errorf("the gate of look that is a command: %v, and not %q", err, looks)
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
		for _, name := range []string{"CanRun", "MachinesRun", "Role", "OnlyReads"} {
			if strings.Contains(string(text), "\""+name+"\":") {
				names = append(names, name)
			}
		}
		return names
	}
	if got := holds(); len(got) != 0 {
		t.Errorf("without roles and scripts that only read the version is made of %v too", got)
	}
	was := set.Version()
	set.CanRun, set.MachinesRun = &CanRun{Roles: []string{"worker"}, Workflows: map[string][]string{"worker": {"small"}}}, map[string][]string{"nut": {"worker"}}
	if text, err := json.Marshal(set.CanRun); err != nil || string(text) != `{"Roles":["worker"],"Workflows":{"worker":["small"]}}` {
		t.Errorf("a table of roles makes the version of %s: %v", text, err)
	}
	for name, g := range set.Gates {
		g.Role, g.OnlyReads = "worker", true
		set.Gates[name] = g
	}
	if got := holds(); len(got) != 4 || set.Version() == was {
		t.Errorf("with roles the version is made of %v, and is another: %v", got, set.Version() != was)
	}
}
