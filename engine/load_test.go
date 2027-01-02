package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const factoryDir = "testdata/factory"

func loaded(t *testing.T, dir string) *Set {
	t.Helper()
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func edited(t *testing.T, changes ...string) string {
	t.Helper()
	dir := t.TempDir()
	if len(changes)%3 != 0 {
		t.Fatal("a change is a file, the old text and the new")
	}
	entries, err := os.ReadDir(factoryDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(factoryDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for i := 0; i < len(changes); i += 3 {
			if changes[i] == e.Name() {
				if !strings.Contains(text, changes[i+1]) {
					t.Fatalf("%s does not contain %q", e.Name(), changes[i+1])
				}
				text = strings.Replace(text, changes[i+1], changes[i+2], 1)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadReadsEveryPartOfTheFourWorkflows(t *testing.T) {
	set := loaded(t, factoryDir)
	if len(set.Workflows) != 4 || len(set.Gates) != 15 || len(set.Queues) != 1 || len(set.Groups) != 1 {
		t.Fatalf("%d workflows, %d gates, %d queues, %d groups", len(set.Workflows), len(set.Gates), len(set.Queues), len(set.Groups))
	}
	code := set.Workflows["delivery"].Steps["code"]
	if !reflect.DeepEqual(code.Gates, [][]string{{"scope", "vet"}}) || code.Agent != "coder" || code.Hold.Rounds != 3 || code.Hold.To != "blocked" {
		t.Fatalf("code: %+v", code)
	}
	if got := set.Workflows["delivery"].Steps["approval"].Gates; !reflect.DeepEqual(got, [][]string{{"review"}, {"security"}, {"owner"}}) {
		t.Fatalf("approval: %v", got)
	}
	routes := set.Workflows["delivery"].Routes
	if len(routes) != 3 || !reflect.DeepEqual(routes[2].By, []string{"owner", "orchestrator"}) || !reflect.DeepEqual(routes[2].Gates, [][]string{{"cancel-review"}}) {
		t.Fatalf("routes: %+v", routes)
	}
	if !set.Gates["review"].OtherFamily || set.Gates["legal"].Limit.String() != "120h0m0s" || set.Gates["owner"].When.Tag != "risk:high" {
		t.Fatalf("gates: %+v", set.Gates)
	}
	if q := set.Queues["release"]; q.AtOnce != 1 || q.Max != 5 || q.Wait.String() != "15m0s" {
		t.Fatalf("queue: %+v", q)
	}
	if set.Choose("bug", nil, "") != "delivery" || set.Choose("substrate", nil, "") != "substrate" {
		t.Fatal("the rules do not choose the workflow")
	}
	if set.Rules.Faults != nil {
		t.Fatalf("faults without the key: %q", set.Rules.Faults)
	}
	named := loaded(t, edited(t, "factory.toml", `default = "delivery"`, "default = \"delivery\"\nfaults = [\"bug\", \"outage\"]"))
	if _, err := Check(named); err != nil || !reflect.DeepEqual(named.Rules.Faults, []string{"bug", "outage"}) {
		t.Fatalf("faults: %q, %v", named.Rules.Faults, err)
	}
	if set.Rules.Help != nil {
		t.Fatalf("help without the key: %q", set.Rules.Help)
	}
	helped := loaded(t, edited(t, "factory.toml", `default = "delivery"`, "default = \"delivery\"\nhelp = [\"blocked\"]"))
	if _, err := Check(helped); err != nil || !reflect.DeepEqual(helped.Rules.Help, []string{"blocked"}) {
		t.Fatalf("help: %q, %v", helped.Rules.Help, err)
	}
	if set.Depends.Tag != "after" || !reflect.DeepEqual(set.Depends.MetBy, []string{"done"}) {
		t.Fatalf("depends: %+v", set.Depends)
	}
}

func TestLoadRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, c := range []struct{ file, old, new, want string }{
		{"delivery.toml", "[steps.code]\n", "[steps.code]\ncolour = 1\n", "steps.code.colour"},
		{"factory.toml", "at_once = 1", "at_least = 1", "queues.release.at_least"},
		{"delivery.toml", "rounds = 3, to", "rounds = 3, sound = 1, to", "sound on line 15"},
		{"delivery.toml", `by = ["owner"`, `per = ["owner"`, "route.per"},
		{"delivery.toml", `name = "delivery"`, "", "gives it no name"},
		{"article.toml", `name = "article"`, `name = "delivery"`, "workflow delivery is already written in article.toml"},
		{"factory.toml", `limit = "5d"`, `limit = "soon"`, "not a length of time"},
		{"factory.toml", "[depends]", "[epics]\ntag = \"aim\"\ncolour = 1\n\n[depends]", "epics.colour"},
		{"factory.toml", `default = "delivery"`, `help = "blocked"`, "Rules.Help"},
		{"delivery.toml", `["story-shape"]`, `[7]`, "neither a name nor a list of names"},
		{"factory.toml", "[gates.vet]", "[gates.vet]\napart = \"yes\"", `apart = "yes"`},
		{"factory.toml", "[gates.vet]", "[gates.vet]\napart = 1", "apart = 1"},
	} {
		_, err := Load(edited(t, c.file, c.old, c.new))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), ".toml") {
			t.Errorf("%s with %q: %v, want %q", c.file, c.new, err, c.want)
		}
	}
}

var withoutWords = []string{
	"gate editor: it asks editor and has no question, yes and no: satelle status shows the text of the change instead",
	"gate owner: it asks owner and has no question, yes and no: satelle status shows the text of the change instead",
}

func TestCheckPassesTheFourWorkflowsAndNotesOnlyTheGatesWithoutWords(t *testing.T) {
	notes, err := Check(loaded(t, factoryDir))
	if err != nil || !slices.Equal(notes, withoutWords) {
		t.Fatalf("notes %v, err %v", notes, err)
	}
}

func TestAFactoryNamesTheTagOfItsEpicsAndTheirTitles(t *testing.T) {
	set := loaded(t, edited(t, "factory.toml", "[depends]", "[epics]\ntag = \"aim\"\n\n[epics.titles]\nweb = \"Web pages\"\n\"platform/vault\" = \"The vault\"\n\n[depends]"))
	want := &Epics{Tag: "aim", Titles: map[string]string{"web": "Web pages", "platform/vault": "The vault"}}
	if !reflect.DeepEqual(set.Epics, want) {
		t.Errorf("epics: %+v, want %+v", set.Epics, want)
	}
	if notes, err := Check(set); err != nil || !slices.Equal(notes, withoutWords) {
		t.Errorf("notes %v, err %v", notes, err)
	}
}

func TestAFactoryNamesTheTagOfItsWordsAndTheScriptOfEach(t *testing.T) {
	set := loaded(t, edited(t, "factory.toml", "[depends]", "[offers]\ntag = \"needs\"\n\n[offers.scripts]\nscanner = \"has-scanner\"\nkiln = \"has-kiln\"\n\n[depends]"))
	want := &Offers{Tag: "needs", Scripts: map[string]string{"scanner": "has-scanner", "kiln": "has-kiln"}}
	if !reflect.DeepEqual(set.Offers, want) {
		t.Errorf("offers: %+v, want %+v", set.Offers, want)
	}
	if notes, err := Check(set); err != nil || !slices.Equal(notes, withoutWords) {
		t.Errorf("notes %v, err %v", notes, err)
	}
	if words := set.Words([]string{"needs:scanner", "other:kiln", "needs", "needs:", "needs:kiln", "needs:scanner"}); !slices.Equal(words, []string{"kiln", "scanner"}) {
		t.Errorf("a story needs the words %q", words)
	}
}

func checked(key string) string {
	return "[criteria]\nmatch = \"(AC1)\"\n\n[criteria.check]\n" + key + "\n\n[depends]"
}

func TestCheckRefusesWhatCannotRun(t *testing.T) {
	for _, c := range []struct{ file, old, new, want string }{
		{"delivery.toml", `pass = "plan"`, `pass = "nowhere"`, `names step "nowhere"`},
		{"delivery.toml", `to = "blocked" }`, `to = "nowhere" }`, `names step "nowhere"`},
		{"delivery.toml", `gates = ["unit"]`, `gates = ["units"]`, `names gate "units"`},
		{"delivery.toml", `needs = ["unit", "review"]`, `needs = ["reviews"]`, `names gate "reviews"`},
		{"delivery.toml", `command = "pr"`, "command = \"pr\"\nbefore_push = [\"units\"]", `names gate "units"`},
		{"delivery.toml", `command = "pr"`, "command = \"pr\"\nbefore_push = [\"review\"]", "before_push names gate review, and only a gate with command"},
		{"delivery.toml", "park = true", "park = true\nbefore_push = [\"unit\"]", "it has before_push, and only the work of an agent or a command makes a commit"},
		{"delivery.toml", `queue = "release"`, `queue = "ship"`, `queue "ship" does not exist`},
		{"delivery.toml", `start = "backlog"`, `start = "front"`, `starts at "front"`},
		{"delivery.toml", `from = ["blocked"]`, `from = ["code"]`, "only for a route from a parked step"},
		{"delivery.toml", `from = ["blocked"]`, `from = ["done"]`, "nothing leaves an end"},
		{"delivery.toml", "park = true", "park = true\ngates = [\"unit\"]", "would never run"},
		{"delivery.toml", `command = "pr"`, "command = \"pr\"\nagent = \"coder\"", "more than one of"},
		{"release.toml", "end = true\ncarried = \"queue\"", "end = true", "does not say what becomes of the items carried"},
		{"release.toml", `carried = "queue"`, `carried = "lost"`, `carried is "lost"`},
		{"factory.toml", `workflow = "release"`, `workflow = "ship"`, `workflow "ship" does not exist`},
		{"factory.toml", `agents = ["reviewer"]`, `agents = ["reviewer", "second"]`, "does not say how its agents combine"},
		{"factory.toml", `met_by = ["done"]`, `met_by = ["code"]`, "not an end of any workflow"},
		{"factory.toml", "[depends]", "[epics]\n\n[depends]", `epics: tag is ""`},
		{"factory.toml", "[depends]", "[epics]\ntag = \"aim:\"\n\n[depends]", `epics: tag is "aim:"`},
		{"factory.toml", "[depends]", "[epics]\ntag = \"after\"\n\n[depends]", "which is the tag of depends"},
		{"factory.toml", "[depends]", "[epics]\ntag = \"aim\"\ntitles = { \"platform//vault\" = \"The vault\" }\n\n[depends]", `"platform//vault", which has an empty part`},
		{"factory.toml", "[depends]", "[epics]\ntag = \"aim\"\ntitles = { web = \" \" }\n\n[depends]", `the title of "web" is not one line`},
		{"factory.toml", "[depends]", "[offers]\n\n[depends]", `offers: tag is ""`},
		{"factory.toml", "[depends]", "[offers]\ntag = \"needs:\"\n\n[depends]", `offers: tag is "needs:"`},
		{"factory.toml", "[depends]", "[offers]\ntag = \"after\"\n\n[depends]", `offers: tag is "after", which is the tag of depends`},
		{"factory.toml", "[depends]", "[epics]\ntag = \"aim\"\n\n[offers]\ntag = \"aim\"\n\n[depends]", `offers: tag is "aim", which is the tag of epics`},
		{"factory.toml", "[depends]", "[offers]\ntag = \"needs\"\nscripts = { \"a kiln\" = \"has-kiln\" }\n\n[depends]", `offers: scripts names "a kiln"`},
		{"factory.toml", "[depends]", "[offers]\ntag = \"needs\"\nscripts = { kiln = \"\" }\n\n[depends]", "offers: scripts.kiln names no script"},
		{"delivery.toml", `agent = "planner"`, "agent = \"planner\"\nadds_tags = [\"after:sto_1\"]", `step plan: adds_tags holds "after:sto_1", and depends names it`},
		{"factory.toml", `review = "plan-review"`, "review = \"plan-review\"\nadds_tags = [\"after:sto_1\"]", `gate plan-review: adds_tags holds "after:sto_1", and depends names it`},
		{"factory.toml", `category = "substrate"`, "tag = \"red\"\n[gates.look]\nreview = \"look\"\nagents = [\"reviewer\"]\nadds_tags = [\"red\"]\n[[workflows.rule]]\ncategory = \"substrate\"", `gate look: adds_tags holds "red", and workflows.rule names it`},
		{"factory.toml", `review = "plan-review"`, "review = \"plan-review\"\nadds_tags = [\"urgent\"]\n[waiting]\nmin = 1\nmax = 5\nlast = \"1h\"\nwindow = \"1h\"\ntags = [\"urgent\"]\n[gates.look]\nreview = \"look\"", `gate plan-review: adds_tags holds "urgent", and waiting.tags names it`},
		{"delivery.toml", "agent = \"planner\"", "agent = \"planner\"\nadds_tags = [\"bad\"]\n[[route]]\nfrom = [\"plan\"]\nto = \"cancelled\"\nwhen = { tag = \"bad\" }\n[steps.other]", `step plan: adds_tags holds "bad", and the route to cancelled of workflow delivery names it`},
		{"delivery.toml", `agent = "planner"`, "agent = \"planner\"\nadds_tags = [\"two words\"]", `step plan: adds_tags holds "two words", and a tag is one word`},
		{"delivery.toml", `command = "pr"`, "command = \"pr\"\nadds_tags = [\"big\"]", "step pr: it has adds_tags, and only an agent"},
		{"factory.toml", `command = "vet"`, "command = \"vet\"\nadds_tags = [\"big\"]", "gate vet: it has adds_tags, and only an agent"},
		{"factory.toml", `default = "delivery"`, `default = "none"`, `names workflow "none"`},
		{"factory.toml", `default = "delivery"`, `faults = []`, "faults names no category"},
		{"factory.toml", `default = "delivery"`, `faults = [""]`, `faults names "", and a category is one word`},
		{"factory.toml", `default = "delivery"`, `faults = ["a bug"]`, `faults names "a bug", and a category is one word`},
		{"factory.toml", `default = "delivery"`, `faults = ["bug", "bug"]`, `faults names "bug" twice`},
		{"factory.toml", `default = "delivery"`, `help = []`, "workflows: help names no step"},
		{"factory.toml", `default = "delivery"`, `help = ["blocked", "blocked"]`, `workflows: help names "blocked" twice`},
		{"factory.toml", `default = "delivery"`, `help = ["nowhere"]`, `workflows: help names "nowhere", which is not a step on the way of any workflow`},
		{"factory.toml", `default = "delivery"`, `help = ["backlog"]`, `workflows: help names "backlog", which is not a step on the way of any workflow`},
		{"factory.toml", `default = "delivery"`, `help = ["done"]`, `workflows: help names "done", which is not a step on the way of any workflow`},
		{"factory.toml", `steps = ["code"`, `steps = ["cod"`, `names step "cod"`},
		{"factory.toml", `steps = ["code"`, "at_once = -1\nsteps = [\"code\"", "at_once is -1, which is below 0"},
		{"factory.toml", "start = \"auto\"\n", "", `start is "", not auto, orchestrator or person`},
		{"factory.toml", `start = "auto"`, `start = "orchestrater"`, `start is "orchestrater", not auto, orchestrator or person`},
		{"factory.toml", `start = "auto"`, "start = \"person\"\nby = [\"owner\"]", "only a queue with start = auto is started on demand"},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"wishes\"\n\n[depends]", `requests: workflow "wishes" does not exist`},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\ntalk = { agent = \"a\", turns = 1, talks = 1 }\n\n[depends]", "requests: talk needs both an agent and a skill"},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\ntalk = { skill = \"a\", turns = 1, talks = 1 }\n\n[depends]", "requests: talk needs both an agent and a skill"},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\ntalk = { agent = \"a\", skill = \"b\", talks = 1 }\n\n[depends]", "requests: talk needs turns"},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\ntalk = { agent = \"a\", skill = \"b\", turns = 1 }\n\n[depends]", "requests: talk needs turns"},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"release\"\n\n[depends]", "requests: a queue starts workflow release"},
		{"factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\n\n[schedules.daily]\nworkflow = \"article\"\nevery = \"24h\"\non = \"factory\"\nrepository = \"child\"\n\n[depends]", "requests: a schedule starts workflow article"},
		{"delivery.toml", `start = "backlog"`, "start = \"backlog\"\nmessage = \"nowhere\"", `message names "nowhere", which is not a step to work at`},
		{"delivery.toml", `start = "backlog"`, "start = \"backlog\"\nmessage = \"done\"", `message names "done", which is not a step to work at`},
		{"delivery.toml", `start = "backlog"`, "start = \"backlog\"\nmessage = \"blocked\"", `message names "blocked", which is not a step to work at`},
		{"release.toml", `name = "release"`, "name = \"release\"\nmessage = \"integration\"", "it has message, and a queue starts this workflow"},
		{"factory.toml", "[depends]", "[criteria]\n\n[depends]", `criteria: match is "", and it needs exactly one group`},
		{"factory.toml", "[depends]", "[criteria]\nmatch = \"AC(\"\n\n[depends]", `criteria: match is "AC(", which is not a regular expression`},
		{"factory.toml", "[depends]", "[criteria]\nmatch = \"(AC)([0-9])\"\n\n[depends]", `criteria: match is "(AC)([0-9])", and it needs exactly one group`},
		{"factory.toml", `command = "vet"`, "command = \"vet\"\ncriteria = true", "gate vet: it has criteria, and only a cold reader judges them"},
		{"factory.toml", `command = "vet"`, "command = \"vet\"\nsatelle = true", "gate vet: it has satelle, and only a cold reader runs its commands"},
		{"factory.toml", `command = "vet"`, "command = \"vet\"\nno_tools = true", "gate vet: it has no_tools, and only a cold reader can go without tools"},
		{"factory.toml", `review = "code-review"`, "review = \"code-review\"\nsatelle = true\nno_tools = true", "gate review: it has no_tools and satelle, and a reader without tools runs no command"},
		{"factory.toml", `review = "code-review"`, "review = \"code-review\"\ncriteria = true\nroom = \"1h\"", "gate review: it has criteria and room"},
		{"delivery.toml", `command = "pr"`, "command = \"pr\"\ncriteria = true", "step pr: it has criteria, and only an agent judges them"},
		{"factory.toml", "[gates.owner]\n", "[gates.owner]\ncarry_paths = true\n", "gate owner: it has carry_paths and no when.paths, so there are no files to compare"},
		{"factory.toml", `command = "vet"`, "command = \"vet\"\ncarry_paths = true\nwhen = { paths = [\"a\"] }", "gate vet: it has carry_paths, and no person answers it"},
		{"factory.toml", `review = "code-review"`, "review = \"code-review\"\ncarry_paths = true\nwhen = { paths = [\"a\"] }", "gate review: it has carry_paths, and no person answers it"},
		{"factory.toml", `ask = "legal-ask"`, "ask = \"legal-ask\"\ncarry_paths = true\nwhen = { paths = [\"a\"] }", "gate legal: it has carry_paths, and no person answers it"},
		{"factory.toml", `command = "vet"`, "command = \"vet\"\norchestrator = true", "gate vet: it has orchestrator, and no person answers it"},
		{"factory.toml", "[gates.owner]\n", "[gates.owner]\norchestrator = true\n", "gate owner: it has orchestrator and no question, yes and no, so there is no action that the orchestrator could answer or pass on"},
		{"factory.toml", "[depends]", checked("by = \"review\""), `by is "review", which is not steps.NAME or gates.NAME`},
		{"factory.toml", "[depends]", checked("by = \"gates.\""), `by is "gates.", which is not steps.NAME or gates.NAME`},
		{"factory.toml", "[depends]", checked("by = \"gates.reviews\""), `by names gate "reviews", and there is no such gate with criteria`},
		{"factory.toml", "[depends]", checked("by = \"gates.review\""), `by names gate "review", and there is no such gate with criteria`},
		{"factory.toml", "[depends]", checked("by = \"steps.code\""), `by names step "code", and no workflow has such a step with criteria`},
		{"factory.toml", "[depends]", checked("by = \"gates.second\"\n\n[gates.second]\nreview = \"code-review\"\nagents = [\"reviewer\", \"other\"]\ncombine = \"all\"\ncriteria = true"), `by names gate "second", which has more than one agent`},
		{"factory.toml", "[depends]", checked("of = \"sto_(\""), `of is "sto_(", which is not a regular expression`},
		{"factory.toml", "[depends]", checked("of = \"sto_[0-9]\""), `of is "sto_[0-9]", and it needs exactly one group`},
		{"factory.toml", "[depends]", checked("bug = \"un:met\""), `bug is "un:met", and it needs a word`},
		{"factory.toml", "[depends]", checked("bug = \"un met\""), `bug is "un met", and it needs a word`},
		{"factory.toml", "[depends]", checked("bug = \"after\""), `bug is "after", which is the tag of depends`},
		{"factory.toml", "[depends]", checked("bug = \"aim\"\n\n[epics]\ntag = \"aim\""), `bug is "aim", which is the tag of epics`},
	} {
		_, err := Check(loaded(t, edited(t, c.file, c.old, c.new)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s with %q: %v, want %q", c.file, c.new, err, c.want)
		}
	}
	scheduled := edited(t, "article.toml", `name = "article"`, "name = \"article\"\nmessage = \"draft\"",
		"factory.toml", "[depends]", "[schedules.daily]\nworkflow = \"article\"\nevery = \"24h\"\non = \"factory\"\nrepository = \"child\"\n\n[depends]")
	if _, err := Check(loaded(t, scheduled)); err == nil || !strings.Contains(err.Error(), "it has message, and a schedule starts this workflow") {
		t.Errorf("a message leads the task of a schedule on: %v", err)
	}
	const waiting = "it has stories, and a step that waits for them has no agent"
	for _, c := range []struct{ old, new, want string }{
		{"agent = \"planner\"\nskill = \"sort\"", "person = \"owner\"", "step sort: it has raises, and only an agent or a command gives stories"},
		{"raises = {", "gates = [\"vet\"]\nraises = {", "step sort: it has raises and gates"},
		{`workflows = ["chore"]`, `workflows = []`, "step sort: raises needs workflows, and a most of at least 1"},
		{"most = 3", "most = 0", "step sort: raises needs workflows, and a most of at least 1"},
		{`workflows = ["chore"]`, `workflows = ["chores"]`, `step sort: raises names workflow "chores", which does not exist`},
		{`workflows = ["chore"]`, `workflows = ["article"]`, "step sort: raises names workflow article, and neither the default nor a rule of workflows leads a story there"},
		{`done = ["done"]`, `done = []`, "step processed: stories needs both of its keys, and the step a pass"},
		{`, cancelled = "dropped"`, "", "step processed: stories needs both of its keys, and the step a pass"},
		{"pass = \"closed\"\n", "", "step processed: stories needs both of its keys, and the step a pass"},
		{`done = ["done"]`, `done = ["todo"]`, `step processed: stories names "todo", which is not an end of any workflow`},
		{`cancelled = "dropped"`, `cancelled = "gone"`, `step processed names step "gone", which does not exist`},
		{"stories = {", "command = \"vet\"\nstories = {", "step processed: " + waiting},
		{"stories = {", "raises = { workflows = [\"chore\"], most = 1 }\nstories = {", "step processed: " + waiting},
		{"stories = {", "queue = \"release\"\nstories = {", "step processed: " + waiting},
		{"stories = {", "gates = [\"vet\"]\nstories = {", "step processed: " + waiting},
		{"stories = {", "needs = [\"vet\"]\nstories = {", "step processed: " + waiting},
		{"stories = {", "fail = \"dropped\"\nstories = {", "step processed: " + waiting},
		{"stories = {", "hold = { rounds = 1, to = \"dropped\" }\nstories = {", "step processed: " + waiting},
		{"stories = {", "park = true\nstories = {", "step processed: " + waiting},
		{"raises = { workflows = [\"chore\"], most = 3 }\n", "", "step processed: it has stories, and no step of the workflow has raises"},
	} {
		if _, err := Check(requests(t, "request.toml", c.old, c.new)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("a request with %q: %v, want %q", c.new, err, c.want)
		}
	}
	for _, c := range []struct{ file, old, new, want string }{
		{"factory.toml", "child = [", "moon = [", `requests.branches: repository is "moon", which is not one of this factory`},
		{"factory.toml", "https://forge", "https://ann:word@forge", "requests.branches: child holds the address"},
		{"factory.toml", "https://forge.example/*/child.git", "", "requests.branches: child holds the address \"\""},
		{"delivery.toml", `gates = ["story-shape"]`, `fail = "code"`, "a story of workflow delivery can reach step code, where an agent writes, before a gate or a person has judged it"},
		{"delivery.toml", `start = "backlog"`, "start = \"backlog\"\nmessage = \"code\"", "a story of workflow delivery can reach step code"},
	} {
		if _, err := Check(takesCode(t, c.file, c.old, c.new)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("a factory that takes branches, with %q: %v, want %q", c.new, err, c.want)
		}
	}
	if notes, err := Check(takesCode(t)); err != nil || !slices.Equal(notes, withoutWords) {
		t.Errorf("a factory that takes branches: notes %v, err %v", notes, err)
	}
}

func TestCheckTakesAnInboxThatRaisesStories(t *testing.T) {
	if notes, err := Check(requests(t)); err != nil || !slices.Equal(notes, withoutWords) {
		t.Errorf("notes %v, err %v", notes, err)
	}
}

const boxed = `[inbox]
name = "Wishes"
workflow = "request"

[[inbox.status]]
name = "fresh"
steps = ["sort"]
new = true

[[inbox.status]]
name = "handled"
steps = ["processed", "refused"]

[[inbox.status]]
name = "over"
steps = ["closed", "dropped"]

[depends]`

func TestCheckRefusesAnInboxThatDoesNotFitItsWorkflow(t *testing.T) {
	t.Parallel()
	set := requests(t, "factory.toml", "[depends]", boxed)
	if notes, err := Check(set); err != nil || !slices.Equal(notes, withoutWords) {
		t.Errorf("a sound inbox: notes %v, err %v", notes, err)
	}
	want := &Inbox{Name: "Wishes", Workflow: "request", Status: []InboxStatus{{"fresh", []string{"sort"}, true}, {"handled", []string{"processed", "refused"}, false}, {"over", []string{"closed", "dropped"}, false}}}
	if !reflect.DeepEqual(set.Inbox, want) {
		t.Errorf("it is read as %+v", set.Inbox)
	}
	const classed = "workflow = \"request\"\nclass = "
	set = requests(t, "factory.toml", "[depends]", strings.Replace(boxed, `workflow = "request"`, classed+`"sort"`, 1))
	if notes, err := Check(set); err != nil || !slices.Equal(notes, withoutWords) || set.Inbox.Class != "sort" {
		t.Errorf("an inbox with a class: %+v, notes %v, err %v", set.Inbox, notes, err)
	}
	for _, c := range []struct{ old, new, want string }{
		{`workflow = "request"`, classed + `"lost"`, `inbox: class names step "lost", which workflow request does not have`},
		{`workflow = "request"

[[inbox`, `workflow = "requests"

[[inbox`, `inbox: workflow "requests" does not exist`},
		{`["closed", "dropped"]`, `["closed", "dropped", "lost"]`, `inbox: status "over" names step "lost", which workflow request does not have`},
		{`["closed", "dropped"]`, `["closed", "dropped", "sort"]`, `inbox: status "over" names step sort, which status "fresh" names already`},
		{`["closed", "dropped"]`, `["closed", "dropped", "closed"]`, `inbox: status "over" names step closed, which status "over" names already`},
		{`["closed", "dropped"]`, `["closed"]`, `inbox: step dropped of workflow request is in no status`},
		{`name = "over"`, `name = "fresh"`, `inbox: status "fresh" is given twice`},
		{`name = "over"`, ``, `inbox: status "" needs both a name and steps`},
		{`steps = ["closed", "dropped"]`, "steps = [\"closed\", \"dropped\"]\n\n[[inbox.status]]\nname = \"none\"", `inbox: status "none" needs both a name and steps`},
		{`name = "Wishes"`, `name = " "`, "inbox: the name is not one line of text"},
		{`name = "Wishes"`, `name = "Wishes\nand more"`, "inbox: the name is not one line of text"},
		{"new = true", "", "inbox: 0 statuses have new = true, and exactly one does"},
		{`name = "over"`, "name = \"over\"\nnew = true", "inbox: 2 statuses have new = true, and exactly one does"},
		{"[inbox]", "[requests]\nworkflow = \"chore\"\n\n[inbox]", "inbox: workflow is request, and requests come to workflow chore"},
	} {
		_, err := Check(requests(t, "factory.toml", "[depends]", strings.Replace(boxed, c.old, c.new, 1)))
		if err == nil || err.Error() != c.want {
			t.Errorf("%q: %v, want %q", c.new, err, c.want)
		}
	}
}

func TestCheckReportsMattersOfJudgementAndDoesNotRefuseThem(t *testing.T) {
	for _, c := range []struct{ file, old, new, want string }{
		{"article.toml", "[steps.done]", "[steps.spare]\ncommand = \"publish\"\npass = \"done\"\n\n[steps.done]", "nothing reaches step spare"},
		{"article.toml", "gates = [\"facts\"]\npass = \"sign-off\"", `pass = "done"`, "at step draft reaches done with no gate"},
		{"factory.toml", "[gates.vet]", "[gates.boss]\nperson = \"owner\"\n\n[gates.vet]", "gate boss: it asks owner and has no question, yes and no: satelle status shows the text of the change instead"},
		{"delivery.toml", "[steps.pr]\ncommand = \"pr\"", "[steps.pr]\nperson = \"owner\"", "workflow delivery, step pr: it asks owner and has no question, yes and no: satelle status shows only that the work of the step asks"},
	} {
		notes, err := Check(loaded(t, edited(t, c.file, c.old, c.new)))
		if err != nil || !strings.Contains(strings.Join(notes, "\n"), c.want) {
			t.Errorf("notes %v, err %v, want %q", notes, err, c.want)
		}
	}
}

func TestCheckRefusesWordsThatCannotBeAsked(t *testing.T) {
	const q, y, n = "question = \"May {item} change {files} of {title}?\"\n", "yes = \"It goes on.\"\n", "no = \"It goes back.\"\n"
	const pr, asks, step = "[steps.pr]\ncommand = \"pr\"\n", "[steps.pr]\nperson = \"owner\"\n", "workflow delivery, step pr: "
	for _, c := range []struct{ gate, words, want string }{
		{"owner", q + y + n, ""},
		{"vet", q + y + n, "gate vet: it has question, yes or no, and only a gate with a person asks in words"},
		{"owner", q, "gate owner: question, yes and no are given together or not at all"},
		{"owner", y + n, "gate owner: question, yes and no are given together or not at all"},
		{"owner", "question = \" \"\n" + y + n, "gate owner: question is not one line of text"},
		{"owner", q + "yes = \"It goes on.\\nAnd more.\"\n" + n, "gate owner: yes is not one line of text"},
		{"owner", q + y + "no = \"It goes to {step}.\"\n", "gate owner: no holds {step}, and only {item}, {title} and {files} are filled in"},
	} {
		at, got := "[gates."+c.gate+"]\n", ""
		if _, err := Check(loaded(t, edited(t, "factory.toml", at, at+c.words))); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("gate %s with %q: %q, want %q", c.gate, c.words, got, c.want)
		}
	}
	for _, c := range []struct{ step, want string }{
		{asks + q + y + n, ""},
		{pr + q + y + n, step + "it has question, yes or no, and only a step with a person asks in words"},
		{asks + q, step + "question, yes and no are given together or not at all"},
		{asks + y + n, step + "question, yes and no are given together or not at all"},
		{asks + "question = \" \"\n" + y + n, step + "question is not one line of text"},
		{asks + q + "yes = \"It goes on.\\nAnd more.\"\n" + n, step + "yes is not one line of text"},
		{asks + q + y + "no = \"It goes to {step}.\"\n", step + "no holds {step}, and only {item}, {title} and {files} are filled in"},
	} {
		got := ""
		if _, err := Check(loaded(t, edited(t, "delivery.toml", pr, c.step))); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q: %q, want %q", c.step, got, c.want)
		}
	}
}

func TestCheckRefusesAnswersThatLeadNowhereOrSayNothing(t *testing.T) {
	t.Parallel()
	answer := func(step, title, follows, to string) string {
		return fmt.Sprintf("[[steps.%s.answers]]\ntitle = %q\nfollows = %q\nto = %q\n", step, title, follows, to)
	}
	const at, faulty = "workflow delivery, step ", "blocked, answer 1: "
	for _, c := range []struct{ old, new, want string }{
		{parks, parks + answer("blocked", "Sail", "It leaves.", "@prior") + answer("blocked", "Stay", "It ends.", "cancelled"), ""},
		{parks, parks + answer("blocked", "Sail", "It leaves.", "code"), at + faulty + `to is "code", and no route leads there from this step`},
		{parks, parks + answer("blocked", "Sail", "It leaves.", ""), at + faulty + `to is "", and no route leads there from this step`},
		{parks, parks + answer("blocked", " ", "It leaves.", "@prior"), at + faulty + "title is not one line of text"},
		{parks, parks + answer("blocked", "Sail", "It leaves.\nToday.", "@prior"), at + faulty + "follows is not one line of text"},
		{parks, parks + answer("blocked", "Sail", "It leaves.", "@prior") + answer("blocked", "Sail", "It ends.", "cancelled"), at + `blocked, answer 2: the title "Sail" is there twice`},
		{parks, parks + "for = \"hold\"\n" + answer("blocked", "Sail", "It leaves.", "@prior"), at + `blocked: it has answers, and for = "hold" asks no person`},
		{"[steps.plan]\n", answer("plan", "Sail", "It leaves.", "blocked") + "[steps.plan]\n", at + "plan: it has answers, and its items do not wait there for a person to move them"},
	} {
		got := ""
		if _, err := Check(loaded(t, edited(t, "delivery.toml", c.old, c.new))); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q: %q, want %q", c.new, got, c.want)
		}
	}
}

func TestCheckNamesAStepThatWaitsForAPersonAndHasNoAnswers(t *testing.T) {
	t.Parallel()
	const says = "workflow delivery, step blocked: its items wait for a person and it has no answers: nobody can answer them on their page, and satelle move decides"
	const back = "from = [\"blocked\"]\nto = \"@prior\""
	for _, c := range []struct {
		name    string
		changes []string
		named   bool
	}{
		{"open to the orchestrator", nil, false},
		{"for a person", []string{parks, parks + "for = \"person\"\n"}, true},
		{"for a person, with answers", []string{parks, parks + "for = \"person\"\n" + theWords}, false},
		{"for the orchestrator", []string{parks, parks + "for = \"orchestrator\"\n"}, false},
		{"on hold", []string{parks, parks + "for = \"hold\"\n"}, false},
		{"with a way onward for a person alone", []string{back, onlyAPerson}, true},
	} {
		var changes []string
		for i := 0; i < len(c.changes); i += 2 {
			changes = append(changes, "delivery.toml", c.changes[i], c.changes[i+1])
		}
		notes, err := Check(loaded(t, edited(t, changes...)))
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(notes, says) != c.named {
			t.Errorf("%s: %q", c.name, notes)
		}
	}
}

func TestAC1AgentWaitIsRefusedWhereNoAgentIsAwaited(t *testing.T) {
	const missing = `workflow delivery, step unit-tests names gate "units", which does not exist`
	for _, c := range []struct{ file, old, new, want string }{
		{"factory.toml", "[gates.vet]", "[gates.vet]\nagent_wait = \"1h\"", "gate vet: it has agent_wait, and it has no agents to wait for"},
		{"delivery.toml", "[steps.unit-tests]", "[steps.unit-tests]\nagent_wait = \"1h\"", "workflow delivery, step unit-tests: it has agent_wait, and neither its work nor its gates have an agent to wait for"},
		{"delivery.toml", "[steps.unit-tests]\ngates = [\"unit\"]", "[steps.unit-tests]\nagent_wait = \"1h\"\ngates = [\"units\"]", missing},
		{"delivery.toml", "[steps.approved]", "[steps.approved]\nagent_wait = \"1h\"", ""},
		{"delivery.toml", "[steps.approval]", "[steps.approval]\nagent_wait = \"1h\"", ""},
		{"factory.toml", "[gates.review]", "[gates.review]\nagent_wait = \"1h\"", ""},
	} {
		got := ""
		if _, err := Check(loaded(t, edited(t, c.file, c.old, c.new))); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q: %q, want %q", c.new, got, c.want)
		}
	}
}

func TestIssueAfterIsTakenOnEveryStepButAnEnd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ file, at, want string }{
		{"delivery.toml", "[steps.blocked]", ""},
		{"delivery.toml", "[steps.approved]", ""},
		{"delivery.toml", "[steps.done]", "workflow delivery, step done: it has issue_after, and nothing waits at an end"},
		{"factory.toml", "[queues.release]", ""},
	} {
		got := ""
		if _, err := Check(loaded(t, edited(t, c.file, c.at, c.at+"\nissue_after = \"1d\""))); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.at, got, c.want)
		}
	}
	const all = "[items]\nissue_after = \"2d\"\n\n"
	set := loaded(t, edited(t, "factory.toml", "[depends]", all+"[depends]"))
	if _, err := Check(set); err != nil || set.forAll() != Duration(48*time.Hour) {
		t.Errorf("the time for all items is %s: %v", set.forAll(), err)
	}
	if _, err := Load(edited(t, "factory.toml", "[depends]", all+"[depends]", "release.toml", "[steps.merge]", all+"[steps.merge]")); err == nil || !strings.Contains(err.Error(), "table items is already written in factory.toml") {
		t.Errorf("a second time for all items gives %v", err)
	}
}

func TestOnlyWorkOfACommandOrAnAgentCanGoWithoutAPlace(t *testing.T) {
	const fault = ": it has no_place, and only a step with an agent or a command can go without a place"
	for _, c := range []struct{ step, want string }{
		{"pr", ""},
		{"code", ""},
		{"unit-tests", fault},
		{"done", fault},
		{"blocked", fault},
	} {
		at := "[steps." + c.step + "]"
		set := loaded(t, edited(t, "delivery.toml", at, at+"\nno_place = true"))
		if !set.Workflows["delivery"].Steps[c.step].NoPlace {
			t.Errorf("%s: the key is not read", c.step)
		}
		got, want := "", c.want
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if want != "" {
			want = "workflow delivery, step " + c.step + want
		}
		if got != want {
			t.Errorf("%s: %q, want %q", c.step, got, want)
		}
	}
	if _, err := Check(loaded(t, edited(t, "delivery.toml", "command = \"pr\"", "person = \"reader\"\nno_place = true"))); err == nil || !strings.Contains(err.Error(), "step pr"+fault) {
		t.Errorf("the work of a person: %v", err)
	}
	const doer = "it has no_place, and only a gate with a command or a cold reader can go without a place"
	for _, c := range []struct{ gate, more, want string }{
		{"vet", "", ""},
		{"review", "", ""},
		{"legal", "", "gate legal: " + doer},
		{"owner", "", "gate owner: " + doer},
		{"vet", "\napart = true", "gate vet: it has no_place and apart, and a gate that needs no place is not marked to run apart"},
	} {
		at := "[gates." + c.gate + "]"
		set, got := loaded(t, edited(t, "factory.toml", at, at+"\nno_place = true"+c.more)), ""
		if !set.Gates[c.gate].NoPlace {
			t.Errorf("gate %s: the key is not read", c.gate)
		}
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("gate %s%s: %q, want %q", c.gate, c.more, got, c.want)
		}
	}
}

func TestOnlyAnAgentOnThePrimeOfAFactoryThatHearsSessionsOrchestrates(t *testing.T) {
	t.Parallel()
	const at = "workflow delivery, step "
	whole := StandIn{GoneAfter: Duration(time.Minute), YieldsAfter: Duration(time.Minute)}
	for _, c := range []struct {
		step, keys string
		in         *StandIn
		want       string
	}{
		{"code", "prime = true", &whole, ""},
		{"pr", "prime = true", &whole, at + "pr: it has orchestrates, and only an agent can act as the orchestrator"},
		{"code", "", &whole, at + "code: it has orchestrates, and only the prime records what the orchestrator does, so it needs prime = true"},
		{"code", "prime = true", &StandIn{YieldsAfter: whole.YieldsAfter}, at + "code: it has orchestrates, and without session.gone_after nobody knows whether a session is there"},
		{"code", "prime = true", &StandIn{GoneAfter: whole.GoneAfter}, at + "code: it has orchestrates, and without session.yields_after nothing says how long what waits is left to a session"},
	} {
		head := "[steps." + c.step + "]"
		set := loaded(t, edited(t, "delivery.toml", head, head+"\norchestrates = true\n"+c.keys))
		set.StandIn = c.in
		got := ""
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s with %q and %+v: %q, want %q", c.step, c.keys, c.in, got, c.want)
		}
	}
}

func TestAC5PrimeIsOnlyForTheWorkOfAStep(t *testing.T) {
	const fault = ": it has prime, and only the work of an agent or a command is given to a machine"
	for _, c := range []struct{ step, want string }{
		{"pr", ""},
		{"code", ""},
		{"unit-tests", fault},
		{"done", fault},
		{"blocked", fault},
	} {
		at := "[steps." + c.step + "]"
		set := loaded(t, edited(t, "delivery.toml", at, at+"\nprime = true"))
		if !set.Workflows["delivery"].Steps[c.step].Prime {
			t.Errorf("%s: the key is not read", c.step)
		}
		got := ""
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		want := c.want
		if want != "" {
			want = "workflow delivery, step " + c.step + want
		}
		if got != want {
			t.Errorf("%s: %q, want %q", c.step, got, want)
		}
	}
	_, err := Check(loaded(t, edited(t, "delivery.toml", "command = \"pr\"", "person = \"reader\"\nprime = true")))
	if err == nil || !strings.Contains(err.Error(), "step pr"+fault) {
		t.Errorf("a step of a person: %v", err)
	}
	if _, err := Load(edited(t, "factory.toml", "[gates.vet]", "[gates.vet]\nprime = true")); err == nil || !strings.Contains(err.Error(), "gates.vet.prime") {
		t.Errorf("a gate: %v", err)
	}
}

func TestAStepOfThePrimeNamesOnlyWordsThatHaveAScript(t *testing.T) {
	const table = "[offers]\ntag = \"needs\"\n\n[offers.scripts]\nkiln = \"has-kiln\"\n\n[depends]"
	for _, c := range []struct{ step, keys, table, want string }{
		{"pr", "prime = true\nprime_offers = [\"kiln\"]", table, ""},
		{"code", "prime = true\nprime_offers = [\"kiln\"]", table, ""},
		{"pr", "prime_offers = [\"kiln\"]", table, "it has prime_offers, and only a step with prime = true waits for what the prime offers"},
		{"pr", "prime = true\nprime_offers = [\"kiln\", \"klin\"]", table, "prime_offers names \"klin\", and offers.scripts names no script for it"},
		{"pr", "prime = true\nprime_offers = [\"kiln\"]", "[depends]", "prime_offers names \"kiln\", and offers.scripts names no script for it"},
	} {
		at := "[steps." + c.step + "]"
		dir := edited(t, "delivery.toml", at, at+"\n"+c.keys)
		text, err := os.ReadFile(filepath.Join(dir, "factory.toml"))
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "factory.toml"), []byte(strings.Replace(string(text), "[depends]", c.table, 1)), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		set := loaded(t, dir)
		if words := set.Workflows["delivery"].Steps[c.step].PrimeOffers; len(words) == 0 || words[0] != "kiln" {
			t.Errorf("%s: the key is read as %q", c.step, words)
		}
		got, want := "", c.want
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if want != "" {
			want = "workflow delivery, step " + c.step + ": " + want
		}
		if got != want {
			t.Errorf("%s with %q: %q, want %q", c.step, c.keys, got, want)
		}
	}
}

func TestOnlyAGateThatIsGivenToAMachineCanBeMarkedToRunApart(t *testing.T) {
	for gate, want := range map[string]string{
		"vet":          "",
		"review":       "",
		"legal":        "",
		"owner":        "gate owner: it has apart = true, and a person is no machine",
		"still-wanted": "workflow delivery, look: gate still-wanted has apart = true, and a waiting story is looked at on the prime",
	} {
		at := "[gates." + gate + "]"
		set := loaded(t, lookedAt(t, "factory.toml", at, at+"\napart = true"))
		if !set.Gates[gate].Apart {
			t.Errorf("%s: the key is not read", gate)
		}
		got := ""
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %q, want %q", gate, got, want)
		}
	}
}

func TestOnlyAGateWithACommandIsMarkedHeavy(t *testing.T) {
	const only = ": it has heavy = true, and only a gate with command is counted as heavy"
	for _, c := range []struct{ gate, before, want string }{
		{"vet", "", ""},
		{"review", "", "gate review" + only},
		{"owner", "", "gate owner" + only},
		{"unit", "command = \"pr\"\nbefore_push = [\"unit\"]", "before_push names gate unit, and only a gate with command, and without room, apart and heavy, is judged before the push"},
	} {
		at := "[gates." + c.gate + "]"
		files := []string{"factory.toml", at, at + "\nheavy = true"}
		if c.before != "" {
			files = append(files, "delivery.toml", `command = "pr"`, c.before)
		}
		set := loaded(t, edited(t, files...))
		if !set.Gates[c.gate].Heavy {
			t.Errorf("%s: the key is not read", c.gate)
		}
		got := ""
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if got != c.want && (c.before == "" || !strings.Contains(got, c.want)) {
			t.Errorf("%s: %q, want %q", c.gate, got, c.want)
		}
	}
}

func TestOnlyAScriptCanSayThatItOnlyReads(t *testing.T) {
	const (
		step   = ": it has only_reads, and only of a command is that said: an agent without writes only reads"
		commit = ": it has only_reads and writes, and a command that only reads leaves no commit"
		gate   = ": it has only_reads, and only of a gate with a command or an ask is that said: every other gate only reads"
	)
	for _, c := range []struct{ file, at, more, want string }{
		{"delivery.toml", "steps.pr", "", ""},
		{"delivery.toml", "steps.pr", "\nwrites = [\"docs\"]", "workflow delivery, step pr" + commit},
		{"delivery.toml", "steps.code", "", "workflow delivery, step code" + step},
		{"factory.toml", "gates.vet", "", ""},
		{"factory.toml", "gates.legal", "", ""},
		{"factory.toml", "gates.review", "", "gate review" + gate},
		{"factory.toml", "gates.owner", "", "gate owner" + gate},
	} {
		at := "[" + c.at + "]"
		set, got := loaded(t, edited(t, c.file, at, at+"\nonly_reads = true"+c.more)), ""
		kind, name, _ := strings.Cut(c.at, ".")
		if kind == "steps" && !set.Workflows["delivery"].Steps[name].OnlyReads || kind == "gates" && !set.Gates[name].OnlyReads {
			t.Errorf("%s: the key is not read", c.at)
		}
		if _, err := Check(set); err != nil {
			got = err.Error()
		}
		if !strings.HasPrefix(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%s: %q, want %q", c.at, got, c.want)
		}
	}
}

func TestCheckRefusesEvidenceThatAReviewCannotBeGiven(t *testing.T) {
	const (
		form   = "gate plan-review: evidence holds %q, which is not steps.NAME or gates.NAME"
		absent = "gate %s: evidence names %s, which workflow %s does not have"
		kind   = "gate %s: it has evidence, and only a cold reader is given results"
	)
	for _, c := range []struct{ gate, list, want string }{
		{"plan-review", `["steps.plan", "gates.story-shape", "gates.plan-review", "gates.cancel-review"]`, ""},
		{"plan-review", `[]`, ""},
		{"plan-review", `["steps.plans"]`, fmt.Sprintf(absent, "plan-review", "steps.plans", "delivery")},
		{"plan-review", `["gates.shape"]`, fmt.Sprintf(absent, "plan-review", "gates.shape", "delivery")},
		{"plan-review", `["gates.validate"]`, fmt.Sprintf(absent, "plan-review", "gates.validate", "delivery")},
		{"plan-review", `["plan"]`, fmt.Sprintf(form, "plan")},
		{"plan-review", `["steps."]`, fmt.Sprintf(form, "steps.")},
		{"plan-review", `["queues.release"]`, fmt.Sprintf(form, "queues.release")},
		{"review", `["steps.plan"]`, fmt.Sprintf(absent, "review", "steps.plan", "substrate")},
		{"vet", `["steps.plan"]`, fmt.Sprintf(kind, "vet")},
		{"vet", `[]`, fmt.Sprintf(kind, "vet")},
		{"owner", `[]`, fmt.Sprintf(kind, "owner")},
	} {
		at, got := "[gates."+c.gate+"]\n", ""
		if _, err := Check(loaded(t, edited(t, "factory.toml", at, at+"evidence = "+c.list+"\n"))); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("gate %s with %s: %q, want %q", c.gate, c.list, got, c.want)
		}
	}
}

func TestCheckRefusesAPrincipleThatIsNotDefinedAndNotesOneThatNothingLists(t *testing.T) {
	const (
		simple = "[principles.simple]\ntext = \"Keep it simple.\"\n"
		honest = "[principles.honest]\ntext = \"Say what is so.\"\n"
		kind   = ": it lists principles, and only an agent is given them"
		absent = ` names principle "simpel", which does not exist`
	)
	for _, c := range []struct{ name, defined, step, stepLists, gate, gateLists, fault, note string }{
		{"a step and a gate list them", simple + honest, "plan", `["simple", "honest"]`, "plan-review", `["honest"]`, "", ""},
		{"only a gate lists it", simple, "plan", `[]`, "plan-review", `["simple"]`, "", ""},
		{"nothing lists it", simple, "plan", `[]`, "plan-review", `[]`, "", "principle simple: no step or gate lists it"},
		{"a step lists an unknown one", simple, "plan", `["simple", "simpel"]`, "plan-review", `[]`, "workflow delivery, step plan" + absent, ""},
		{"a gate lists an unknown one", simple, "plan", `["simple"]`, "plan-review", `["simpel"]`, "gate plan-review" + absent, ""},
		{"a step without an agent lists it", simple, "pr", `["simple"]`, "plan-review", `[]`, "workflow delivery, step pr" + kind, ""},
		{"a gate of a command lists it", simple, "plan", `[]`, "vet", `["simple"]`, "gate vet" + kind, ""},
		{"it is blank", "[principles.simple]\ntext = \" \"\n", "plan", `["simple"]`, "plan-review", `[]`, "principle simple: it has no text", ""},
	} {
		step, gate := "[steps."+c.step+"]\n", "[gates."+c.gate+"]\n"
		notes, err := Check(loaded(t, edited(t, "delivery.toml", step, step+"principles = "+c.stepLists+"\n",
			"factory.toml", gate, c.defined+gate+"principles = "+c.gateLists+"\n")))
		fault := ""
		if err != nil {
			fault = err.Error()
		}
		if note := strings.TrimPrefix(strings.Join(notes[len(withoutWords):], "\n"), "\n"); !slices.Equal(notes[:len(withoutWords)], withoutWords) || fault != c.fault || note != c.note {
			t.Errorf("%s: refused with %q and noted %q, want %q and %q", c.name, fault, note, c.fault, c.note)
		}
	}
	_, err := Load(edited(t, "delivery.toml", "[steps.plan]\n", simple+"[steps.plan]\n", "factory.toml", "[gates.vet]\n", simple+"[gates.vet]\n"))
	if err == nil || !strings.Contains(err.Error(), "principle simple is already written in delivery.toml") {
		t.Errorf("a principle that two files define: %v", err)
	}
}

func TestTrialsAreAllowedOnlyToACommandOnThePrimeOfAFactoryThatHasTrials(t *testing.T) {
	const only = "it has trials, and only a command with prime = true raises them"
	for name, c := range map[string]struct {
		step, keys string
		without    bool
		trials     int
		want       string
	}{
		"a command on the prime":     {"pr", "prime = true\ntrials = 2", false, 2, ""},
		"a command on any machine":   {"pr", "trials = 2", false, 2, only},
		"an agent":                   {"code", "prime = true\ntrials = 2", false, 2, only},
		"a step without work":        {"unit-tests", "trials = 2", false, 2, only},
		"a number below 0":           {"pr", "prime = true\ntrials = -1", false, -1, "trials is -1"},
		"a factory that tries none":  {"pr", "prime = true\ntrials = 2", true, 2, "without the table trial each of them is refused"},
		"a step that does not allow": {"pr", "prime = true", false, 0, ""},
	} {
		at := "[steps." + c.step + "]"
		set := loaded(t, edited(t, "delivery.toml", at, at+"\n"+c.keys))
		if !c.without {
			allows(set, "aaa", "approval")
		}
		if got := set.Workflows["delivery"].Steps[c.step].Trials; got != c.trials {
			t.Errorf("%s: the key is read as %d", name, got)
		}
		_, err := Check(set)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), "step "+c.step+": ") || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
