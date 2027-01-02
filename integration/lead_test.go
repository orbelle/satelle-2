package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (m *machine) keyOf(factory, name string, more ...string) (private string) {
	m.w.t.Helper()
	vault := filepath.Join(m.home, "vault")
	made := m.command(append([]string{"key", "new", name, "--factory", factory, "--to", `umask 077; cat > "$VAULT"`}, more...)...)
	made.Env = append(slices.Clone(made.Env), "VAULT="+vault)
	m.w.confirmed(made)
	return strings.TrimSpace(readIf(m.w.t, vault))
}

func (w *world) container(name, key string, more ...string) *machine {
	w.t.Helper()
	m := w.machine(name, w.newer)
	cloned := filepath.Join(m.home, "trial")
	starts := m.command("worker", "--start")
	starts.Env = append(append(slices.Clone(starts.Env), "SATELLE_SERVER="+w.server, "SATELLE_AGENT_SIGNIN_KEY="+key,
		"SATELLE_FACTORY_URL="+filepath.Join(w.remotes, "trial.git"), "SATELLE_FACTORY="+cloned), more...)
	m.serving = w.run(starts)
	w.await(name+" has joined", func() bool { return strings.Contains(m.serving.Said(), "start: join: ready") })
	m.factory = cloned
	return m
}

func (m *machine) entries() (all []string) {
	m.w.t.Helper()
	var raw []json.RawMessage
	m.reads(&raw, "log")
	for _, e := range raw {
		all = append(all, string(e))
	}
	return all
}

func TestAFactoryInContainersGoesOnWhenTheOneThatLeadsIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	person.makeFactory("trial", map[string]string{"satelle.toml": settings("trial", "items = 1\nwork_grace = \"0s\""),
		"workflows/roles.toml":  "[can_run.roles]\nlead = []\nworker = [\"small\", \"papers\"]\n",
		"workflows/papers.toml": "name = \"papers\"\nstart = \"write\"\n[steps.write]\ncommand = \"write\"\ngates = [\"liked\"]\npass = \"read\"\n[steps.read]\ncommand = \"read\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml":  strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\nworkflow = \"papers\"\ncategory = \"paper\"\n[[workflows.rule]]", 1),
		"scripts/write":         "#!/bin/sh\necho \"of $SATELLE_ITEM\" > paper\n",
		"scripts/read":          "#!/bin/sh\ntest \"$(cat paper)\" = \"of $SATELLE_ITEM\"\n"})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("trial", "containers", "--work")
	const serves = "SATELLE_MACHINE_TYPE=server"

	lost := w.container("lost", key, "SATELLE_CAN_RUN=lead,worker", serves)
	w.await("the container that leads is prime", func() bool { return lost.status().prime() })
	other := w.container("other", key, "SATELLE_CAN_RUN=orchestrator,worker", serves)
	w.await("the one that leads knows the other as a server", func() bool { return lost.status().otherIs("server", "server") })
	client := w.client()
	raises := func(name string) string {
		return client.raises(map[string]any{"key": name, "title": name, "text": "Do it\nmake " + name + " made | changed", "repository": "trial"})
	}
	ids := []string{raises("one")}
	w.await("the first story ends", func() bool { return lost.ended(ids...) })
	paper := client.raises(map[string]any{"key": "paper", "title": "paper", "text": "Write it", "category": "paper"})
	var asked told
	w.await("the person is asked about the paper", func() bool { asked = client.reads(paper); return len(asked.Asks) == 1 })
	goOn := w.pauses("first")
	ids = append(ids, raises("two"), raises("three"))
	var sent []string
	w.await("each container works on a story, and the server has every event", func() bool {
		sent = lost.entries()
		now := lost.status()
		return now.prime() && now.workers() == 2 && now.Joined.Unsent == 0
	})

	story := filepath.Join(other.home, "story.toml")
	writeFile(t, story, "title = \"four\"\ntext = \"Do it\\nmake four made | changed\"\nrepository = \"trial\"\n")
	if said, err := other.satelle("story", "new", story); err == nil || !strings.Contains(said, "is prime for this factory, so run it there") {
		t.Errorf("a story is raised on the container that stands by: %v\n%s", err, said)
	}

	w.kill(lost.serving)
	testutil.KillUnder(t, lost.home, w.said)
	lost.factory = ""
	if err := os.RemoveAll(lost.home); err != nil {
		t.Fatal(err)
	}
	w.await("the other container is prime", func() bool { return other.status().prime() })
	goOn()
	var raised string
	w.await("a command there raises a story", func() bool {
		said, err := other.satelle("story", "new", story)
		if err == nil {
			raised = strings.Fields(said)[0]
		}
		return err == nil
	})
	by := func(name string) bool {
		return strings.Contains(w.open("/f/trial/stories/"+raised), `<td data-label="By">`+name+`</td>`)
	}
	w.await("the page of the story says that the orchestrator raised it", func() bool { return by("orchestrator") })
	proposed := client.asksFor("answer", map[string]any{"key": "answer", "story": paper, "for": asked.Asks[0].For, "answer": "yes", "reason": "it reads well"})
	w.carriedOut(w.browser.Submit(w.browser.Open(proposed.Page), strings.TrimPrefix(proposed.Page, w.server), url.Values{"answer": {"yes"}, "reason": {"it reads well"}}))
	ids = append(ids, paper, raised)
	w.await("the four stories and the paper end", func() bool { return other.ended(ids...) })
	log := other.log()
	w.endedOnce(log, ids...)
	if !slices.ContainsFunc(log, func(e entry) bool { return e.Item == raised && e.Did == "created" && e.Actor == "orchestrator" }) {
		t.Errorf("the log does not say that the orchestrator raised %s: %+v", raised, log)
	}
	w.await("the page of the story shows its end", func() bool { return w.pageShows(raised, "last") })
	if by("ann") {
		t.Errorf("the page of %s names who made the key for what the machine did", raised)
	}
	if view := w.opened("machines", other.shownAs()); !strings.Contains(view, "Signed in by the factory trial (key for work)") || !strings.Contains(view, "it leads now") {
		t.Errorf("the view of the container that leads:\n%s", view)
	}
	if now := other.entries(); len(now) < len(sent) || !slices.Equal(now[:len(sent)], sent) {
		t.Errorf("the server had\n%s\nand the other container holds\n%s", strings.Join(sent, "\n"), strings.Join(now, "\n"))
	}
}

func TestAPersonMovesTheLeadToAContainerAndItMovesItBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	person.makeFactory("trial", map[string]string{"workflows/roles.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\n"})
	person.works()
	w.await("the machine of the person is prime", func() bool { return person.status().prime() })
	box := w.container("box", person.keyOf("trial", "containers", "--work"), "SATELLE_CAN_RUN=orchestrator,worker", "SATELLE_MACHINE_TYPE=dedicated")
	var desk, there string
	w.await("both machines serve", func() bool {
		hosts := box.status().Joined.Hosts
		for _, h := range hosts {
			if h.This {
				there = fmt.Sprintf("machine %d", h.ID)
			} else {
				desk = fmt.Sprintf("machine %d", h.ID)
			}
		}
		return len(hosts) == 2 && hosts[0].Serves && hosts[1].Serves
	})
	w.await("the machine of the person knows the container, which says dedicated, as a server", func() bool { return person.status().otherIs("server", "dedicated") })
	if n := strings.Count(box.serving.Said(), "dedicated is now called server"); n != 1 {
		t.Errorf("the container says %d times that its type has a new name:\n%s", n, box.serving.Said())
	}
	if said, err := box.satelle("lead", there); err == nil || !strings.Contains(said, "lead is refused here: ") || !strings.Contains(said, "("+desk+") is prime for this factory, so run it there") {
		t.Errorf("the container that stands by takes the role: %v\n%s", err, said)
	}

	if said := person.ok("lead", there); !strings.HasSuffix(said, "("+there+") is prime") {
		t.Errorf("the command says %q", said)
	}
	story := filepath.Join(box.home, "story.toml")
	writeFile(t, story, "title = \"one\"\ntext = \"Do it\\nmake one made | changed\"\nrepository = \"trial\"\n")
	var raised string
	w.await("a command in the container raises a story", func() bool {
		said, err := box.satelle("story", "new", story)
		if err == nil {
			raised = strings.Fields(said)[0]
		}
		return err == nil
	})
	w.await("the story ends", func() bool { return box.ended(raised) })
	person.ok("setting", "max_stories=1", "the lamp is mended")
	if set := slices.IndexFunc(box.log(), func(e entry) bool {
		return e.Did == "running.set" && e.Kind == "person" && e.Evidence.SignedIn == "ann"
	}); set < 0 {
		t.Error("the container that leads has no entry of what the person set from their machine")
	}
	box.ok("lead", desk)
	w.await("the machine of the person is prime again", func() bool { return person.status().prime() })

	for _, m := range []*machine{person, box} {
		var led record
		w.await(m.name+" has both moves in its log", func() bool {
			led = slices.DeleteFunc(m.log(), func(e entry) bool { return e.Did != "host.led" })
			return len(led) == 2
		})
		for i, way := range [][2]string{{desk, there}, {there, desk}} {
			from, to := led[i].Evidence.From, led[i].Evidence.To
			if !strings.HasSuffix(from, "("+way[0]+")") || !strings.HasSuffix(to, "("+way[1]+")") || (led[i].Actor == "orchestrator") != (i == 1) || led[i].Actor == "" {
				t.Errorf("on %s move %d is by %q from %q to %q", m.name, i+1, led[i].Actor, from, to)
			}
		}
	}
}

func TestAPersonMovesTheLeadWhileAStepRaisesATrialAndTheStoryGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	desk := w.machine("desk", w.newer)
	trial := filepath.Join(w.stage, "trial.toml")
	writeFile(t, trial, "title = \"try it\"\ntext = \"Try it\"\ncategory = \"tried\"\nrepository = \"trial\"\n")
	desk.makeFactory("trial", map[string]string{
		"satelle.toml":          settings("trial", "") + "[trial]\nends = [\"runs\"]\n",
		"workflows/change.toml": "name = \"change\"\nstart = \"makes\"\n[steps.makes]\ncommand = \"makes\"\npass = \"tries\"\n[steps.tries]\ncommand = \"tries\"\nprime = true\ntrials = 1\npass = \"last\"\nstuck = \"parked\"\n[steps.last]\nend = true\n[steps.parked]\npark = true\n[[route]]\nfrom = [\"*\"]\nto = \"parked\"\n",
		"workflows/tried.toml":  "name = \"tried\"\nstart = \"runs\"\n[steps.runs]\ncommand = \"look\"\npass = \"over\"\n[steps.over]\nend = true\n",
		"workflows/rules.toml":  strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\nworkflow = \"change\"\ncategory = \"change\"\n[[workflows.rule]]\nworkflow = \"tried\"\ncategory = \"tried\"\n[[workflows.rule]]", 1),
		"scripts/makes":         "#!/bin/sh\nset -eu\necho 'Do it well.' >> .satelle/skills/do.md\ngit commit -q -a -m 'Change how it is done'\n",
		"scripts/tries":         "#!/bin/sh\nset -eu\nwhile [ -e \"$STAGE/pause-tries\" ]; do sleep 0.1; done\n\"$SATELLE\" story new \"$STAGE/trial.toml\" --commit \"$SATELLE_REVISION\" || exit 75\n",
	})
	desk.works()
	w.await("the first machine is prime", func() bool { return desk.status().prime() })
	shelf := w.machine("shelf", w.newer)
	shelf.clones("trial")
	shelf.works()
	there := ""
	w.await("both machines serve", func() bool {
		hosts := shelf.status().Joined.Hosts
		for _, h := range hosts {
			if h.This {
				there = fmt.Sprintf("machine %d", h.ID)
			}
		}
		return len(hosts) == 2 && hosts[0].Serves && hosts[1].Serves
	})

	goOn := w.pauses("tries")
	id := desk.raise("change it", "Change how it is done", "category = \"change\"")
	w.await("the step that raises the trial runs", func() bool {
		return slices.ContainsFunc(desk.status().Runs, func(r struct{ Item, Step, Worker string }) bool { return r.Item == id && r.Step == "tries" })
	})
	desk.ok("lead", there)
	goOn()
	w.await("the story ends", func() bool { return shelf.ended(id) })

	log := shelf.log()
	w.endedOnce(log, id)
	var began, lapsed []string
	for _, e := range log {
		switch {
		case e.Item != id:
		case e.Did == "started" && e.Step == "tries":
			began = append(began, e.Evidence.Worker)
		case e.Did == "lapsed":
			lapsed = append(lapsed, e.Evidence.Reason)
		case e.Did == "moved" && e.Evidence.To == "parked":
			t.Errorf("the story was parked: %+v", e)
		}
	}
	if len(began) != 2 || began[0] == began[1] || !strings.HasSuffix(began[1], strings.TrimPrefix(there, "machine ")) {
		t.Errorf("the step was started on %q, and the lead went to %s", began, there)
	}
	if len(lapsed) != 1 || !strings.Contains(lapsed[0], "the lead moved away from") {
		t.Errorf("the log says of the first attempt %q", lapsed)
	}
	if said := shelf.ok("log", id); !strings.Contains(said, "the lead moved away from") {
		t.Errorf("satelle log says\n%s", said)
	}
	if tried := slices.DeleteFunc(shelf.stories(), func(s story) bool { return s.Workflow != "tried" }); len(tried) != 1 {
		t.Errorf("the trials are %+v", tried)
	}
}

func TestAFactoryGoesOnUnderAnotherMachineWhenItsLeadStartsNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	first := w.leads(w.newer, "items = 1\nstandstill_after = \"10s\"")
	goOn := w.pauses("first")
	running := first.raise("running", "Do it\nmake running made | changed")
	w.await("the story runs on the machine that leads", func() bool { return first.status().workers() == 1 })
	second := w.joins("two", w.newer)
	w.await("both machines serve", func() bool {
		hosts := first.status().Joined.Hosts
		return len(hosts) == 2 && hosts[0].Serves && hosts[1].Serves
	})

	git(t, first.factory, "config", "remote.origin.pushurl", filepath.Join(w.remotes, "gone.git"))
	waiting := first.raise("waiting", "Do it\nmake waiting made | changed")
	stands := func(m *machine) bool {
		return slices.ContainsFunc(m.status().Troubles, func(t struct{ Title string }) bool { return strings.HasPrefix(t.Title, "nothing starts: ") })
	}
	w.await("status says that nothing starts", func() bool { return stands(first) })
	w.await("the other machine leads", func() bool { return second.status().prime() })
	w.await("the story that waited runs there, and the action is over", func() bool {
		s := second.status()
		return slices.ContainsFunc(s.Runs, func(r struct{ Item, Step, Worker string }) bool { return r.Item == waiting }) && !stands(second)
	})
	git(t, first.factory, "config", "--unset", "remote.origin.pushurl")
	goOn()
	w.await("both stories end", func() bool { return second.ended(running, waiting) })

	log := second.log()
	w.endedOnce(log, running, waiting)
	for _, e := range log {
		if e.Item == running && e.Step == "first" && e.Evidence.Gate == "" && (e.Did == "started" && e.Evidence.Worker != "host 1" || e.Did == "lapsed" && e.Evidence.Reason != "the result of host 1 for it is there") {
			t.Errorf("the step that ran when the lead moved did not go on to its end: %+v", e)
		}
	}
	led := slices.DeleteFunc(log, func(e entry) bool { return e.Did != "host.led" })
	if len(led) != 1 || led[0].Actor != "satelle" || !strings.HasSuffix(led[0].Evidence.From, "(machine 1)") || !strings.HasSuffix(led[0].Evidence.To, "(machine 2)") || !strings.Contains(led[0].Evidence.Reason, "nothing was started since ") {
		t.Errorf("the moves of the lead are %+v", led)
	}
	if said := second.ok("log"); !strings.Contains(said, "machine.led from ") {
		t.Errorf("satelle log does not say that the lead moved:\n%s", said)
	}
}

func TestAContainerThatLeadsOnlyDispatchesWhileAnotherRunsEveryAgent(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	person.makeFactory("trial", map[string]string{
		"satelle.toml": strings.Replace(settings("trial", "work_grace = \"0s\"\n[session]\ngone_after = \"1h\"\nyields_after = \"1h\""), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
			"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\n", u.Username), 1),
		"skills/advise.md":    "Help them to say what they want.\n",
		"workflows/idle.toml": "name = \"idle\"\nstart = \"wait\"\n[steps.wait]\n[steps.gone]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"gone\"\n",
		"workflows/wish.toml": "name = \"wish\"\nstart = \"note\"\n[steps.note]\ncommand = \"note\"\npass = \"weigh\"\n[steps.weigh]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\norchestrates = true\npass = \"read\"\n" +
			"[steps.read]\ncommand = \"read\"\npass = \"over\"\n[steps.over]\nend = true\n",
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"idle\"\nworkflow = \"idle\"\n[[workflows.rule]]", 1) +
			"[requests]\nworkflow = \"wish\"\ntalk = { agent = \"coder\", skill = \"advise\", turns = 2, talks = 1 }\n[can_run.roles]\norchestrator = []\nworker = [\"small\", \"idle\", \"wish\"]\n",
		"scripts/note": "#!/bin/sh\necho noted > paper\n",
		"scripts/read": "#!/bin/sh\ntest \"$(cat paper)\" = \"$(printf 'noted\\nweighed')\"\n"})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("trial", "containers", "--work")

	own, called := t.TempDir(), filepath.Join(t.TempDir(), "called")
	writeFile(t, filepath.Join(own, "claude"), "#!/bin/sh\necho \"$@\" >> "+called+"\nexit 1\n")
	if err := os.Chmod(filepath.Join(own, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	lead := w.container("lead", key, "SATELLE_CAN_RUN=orchestrator", "PATH="+own+":"+filepath.Join(repoRoot(t), "cmd", "satelle", "testdata", "bin")+":"+os.Getenv("PATH"))
	w.await("the container that leads is prime", func() bool { return lead.status().prime() })
	client := w.client()
	idle := client.raises(map[string]any{"key": "idle", "title": "idle", "text": "Wait", "category": "idle", "repository": "trial"})
	writeFile(t, filepath.Join(w.stage, "does-weigh"), "echo weighed >> paper\n\"$SATELLE\" hold "+idle+" it can wait > \"$STAGE/held\" 2>&1 || true\n")
	goOn := w.pauses("weigh")
	request := client.sends("request", map[string]any{"key": "one", "text": "I want a bell at the door"})
	const waits = "waits for a machine that can run worker: the work of the step"
	w.await("the agent waits for a machine that may run it", func() bool { return strings.Contains(lead.ok("status"), waits) })

	other := w.container("other", key, "SATELLE_CAN_RUN=worker")
	at := "/f/trial/stories/" + request
	form := regexp.MustCompile(`method="post" action="([^"]+)"><input type="hidden" name="form" value="[^"]*"><input type="hidden" name="what" value="talk">`)
	var page *browsertest.Page
	var action []string
	w.await("the page takes a word", func() bool {
		page = w.browser.Open(w.server + at)
		action = form.FindStringSubmatch(page.Body)
		return action != nil
	})
	if sent := w.browser.Submit(page, action[1], url.Values{"reason": {"What do you need?\nanswer How loud should it be?"}}); sent.Status != http.StatusSeeOther {
		t.Fatalf("a word is answered with %d:\n%s", sent.Status, sent.Body)
	}
	w.await("the page shows the answer", func() bool {
		return strings.Contains(shown(w.open(at)), "How loud should it be?") && strings.Contains(shown(w.open(at)), "coder")
	})
	goOn()
	w.await("the request ends", func() bool { return lead.ended(request) })

	leads, works := lead.worker(), other.worker()
	if did, want := lead.doers(request), []string{"note on " + leads, "weigh on " + works, "read on " + leads}; !slices.Equal(did, want) {
		t.Errorf("of the request these were started: %q, and not %q", did, want)
	}
	log := lead.log()
	if !slices.ContainsFunc(log, func(e entry) bool { return e.Item == request && e.Did == "talk.begun" && e.Evidence.Worker == works }) {
		t.Errorf("the log does not say that %s answered: %+v", works, log)
	}
	if !slices.ContainsFunc(log, func(e entry) bool { return e.Item == idle && e.Actor == "coder" }) || !strings.Contains(lead.ok("log", idle), "coder as orchestrator for "+request) {
		t.Errorf("the agent did not put the story on hold, and was told %s", readIf(t, filepath.Join(w.stage, "held")))
	}
	if said := readIf(t, called); said != "" || !lead.status().prime() {
		t.Errorf("the container that leads started an agent: %s", said)
	}
}
