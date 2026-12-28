package integration

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (m *machine) keyOf(name string, more ...string) (private string) {
	m.w.t.Helper()
	vault := filepath.Join(m.home, "vault")
	made := m.command(append([]string{"key", "new", name, "--factory", "trial", "--to", `umask 077; cat > "$VAULT"`}, more...)...)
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
		"workflows/roles.toml":  "[can_run.roles]\norchestrator = []\nworker = [\"small\", \"papers\"]\n",
		"workflows/papers.toml": "name = \"papers\"\nstart = \"write\"\n[steps.write]\ncommand = \"write\"\ngates = [\"liked\"]\npass = \"read\"\n[steps.read]\ncommand = \"read\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml":  strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\nworkflow = \"papers\"\ncategory = \"paper\"\n[[workflows.rule]]", 1),
		"scripts/write":         "#!/bin/sh\necho \"of $SATELLE_ITEM\" > paper\n",
		"scripts/read":          "#!/bin/sh\ntest \"$(cat paper)\" = \"of $SATELLE_ITEM\"\n"})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("containers", "--work")
	const leads = "SATELLE_CAN_RUN=orchestrator,worker"

	lost := w.container("lost", key, leads)
	w.await("the container that leads is prime", func() bool { return lost.status().prime() })
	other := w.container("other", key, leads)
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
	if view := w.opened("machines", other.shownAs()); !strings.Contains(view, "Signed in by the factory trial (key for work)") || !strings.Contains(view, "it is the orchestrator now") {
		t.Errorf("the view of the container that leads:\n%s", view)
	}
	if now := other.entries(); len(now) < len(sent) || !slices.Equal(now[:len(sent)], sent) {
		t.Errorf("the server had\n%s\nand the other container holds\n%s", strings.Join(sent, "\n"), strings.Join(now, "\n"))
	}
}
