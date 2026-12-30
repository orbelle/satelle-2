package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func TestWorkOfAnAgentThatIsNotSignedInGoesOnlyWhereItsFallbackMayDoIt(t *testing.T) {
	t.Parallel()
	agent := func(name, family, more string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = \"%s\"\nfamily = \"%s\"\nlimit = \"1m\"\n%s", name, name, family, more)
	}
	agents := agent("coder", "one", "fallback = \"spare\"\n") + agent("spare", "two", "") + agent("tired", "one", "fallback = \"spent\"\n") + agent("spent", "two", "")
	w := newSmall(t)
	w.allows("first", "")
	w.put(map[string]string{agentsFile: agents})
	w.story("sto_1", "child")
	commit := w.beside(func() {
		w.edit(agentsFile, "fallback = \"spare\"", "fallback = \"other\"\n"+agent("other", "three", ""))
	})
	tried := w.tried(commit)
	w.pushed.Store(commitOf(commit)+" for "+tried, commit)
	limit := engine.Limit{Account: engine.Account{Agent: "spent", Program: "claude", Model: "spent"}, Until: time.Now().Add(time.Hour)}
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })

	const out, absent, crashed = "cannot: Not logged in", "cannot: claude is not installed on this machine", "cannot: it crashed"
	coder, spare, tired, spent := agentOf("coder"), agentOf("spare"), agentOf("tired"), agentOf("spent")
	there := func(lacks map[string]string, has ...string) offer {
		return offer{Items: 2, Has: append(has, repositoryOf("child"), remoteOf("child"), commitOf(commit)), Lacks: lacks}
	}
	works := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "coder"}
	judges := func(families ...string) engine.Action {
		a := works
		a.Gate, a.OtherFamily, a.Families = "review", true, families
		return a
	}
	exhausted, trying, single := works, works, works
	exhausted.Agent, trying.Item, single.Agent = "tired", tried, "spare"
	for name, c := range map[string]struct {
		work   engine.Action
		second offer
		third  offer
		at     string
		agent  string
		why    string
		never  bool
	}{
		"the fallback works":                {works, there(map[string]string{coder: out}, spare), offer{}, "host 2", "spare", "", false},
		"the agent is not installed there":  {works, there(map[string]string{coder: absent}, spare), offer{}, "host 2", "spare", "", false},
		"the fallback is not signed in":     {works, there(map[string]string{coder: out, spare: out}), offer{}, "", "", "agent spare: " + out, true},
		"the fallback is not looked at yet": {works, there(map[string]string{coder: out}), offer{}, "", "", "it has not said that it has agent spare", false},
		"the fallback is at its limit":      {exhausted, there(map[string]string{tired: out}, spent), offer{}, "", "", "its fallback spent is at its limit until ", false},
		"the fallback did the work":         {judges("two"), there(map[string]string{coder: out}, spare), offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"another family did the work":       {judges("three"), there(map[string]string{coder: out}, spare), offer{}, "host 2", "spare", "", false},
		"not installed, the same family":    {judges("two"), there(map[string]string{coder: absent}, spare), offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"not installed, another family":     {judges("three"), there(map[string]string{coder: absent}, spare), offer{}, "host 2", "spare", "", false},
		"the agent fails otherwise":         {works, there(map[string]string{coder: crashed}, spare), offer{}, "host 2", "spare", "", false},
		"it fails and has no fallback":      {single, there(map[string]string{spare: crashed}, coder), offer{}, "", "", "m2: it has not got agent spare: " + crashed, true},
		"it fails, and its fallback too":    {works, there(map[string]string{coder: crashed, spare: crashed}), offer{}, "", "", "its fallback does not take over: it has not got agent spare: " + crashed, true},
		"it fails, the same family":         {judges("two"), there(map[string]string{coder: crashed}, spare), offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"the agent is signed in there":      {works, there(nil, coder, spare), offer{}, "host 2", "coder", "", false},
		"a third machine uses the fallback": {works, there(nil, coder, spare), there(map[string]string{coder: out}, spare), "host 2", "coder", "", false},
		"a trial has a fallback of its own": {trying, there(map[string]string{agentAt("coder", commit): out}, agentAt("other", commit)), offer{}, "host 2", "other", "", false},
	} {
		hosts := []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
		for i, o := range []offer{c.second, c.third} {
			if o.Items == 0 {
				continue
			}
			text, err := offerText(o)
			must(t, err)
			hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: fmt.Sprint("box-", i+2), Serves: true, Offer: text})
		}
		w.role.know(hosts)
		for _, need := range []string{repositoryOf("child"), coder, spare, tired, agentAt("coder", commit), agentAt("other", commit)} {
			w.able.found[need] = finding{until: time.Now().Add(time.Hour), fault: "cannot: it crashed here"}
		}
		w.checkPasses()
		who, why, _ := w.assign(t.Context(), c.work)
		if who != c.at || !strings.Contains(why, c.why) || strings.HasPrefix(why, nobody) != c.never {
			t.Errorf("%s: it goes to %q: %s", name, who, why)
			continue
		}
		if who == "" {
			if why == "" {
				t.Errorf("%s: it does not say why it waits", name)
			}
			continue
		}
		before, err := w.author(t.Context(), c.work)
		must(t, err)
		author, err := w.authorAt(t.Context(), c.work, who, before)
		must(t, err)
		reason := map[string]string{absent: "agent coder is not installed on m2: " + absent, crashed: "agent coder is failing on m2: " + crashed}[c.second.Lacks[coder]]
		if reason == "" {
			reason = "agent coder is not signed in on m2: " + out
		}
		if stands := c.agent != c.work.Agent; author.Agent != c.agent || (author.For == c.work.Agent) != stands || author.Session != before.Session ||
			strings.Contains(author.Reason, reason) != stands {
			t.Errorf("%s: it is done by %+v", name, author)
		}
		if c.third.Items == 0 {
			continue
		}
		if author, err = w.authorAt(t.Context(), c.work, "host 3", before); err != nil || author.Agent != "spare" || author.Family != "two" || author.For != "coder" {
			t.Errorf("%s: on the third machine it is done by %+v, %v", name, author, err)
		}
	}
}

const signedOut = "cannot: Not logged in"

func (w *trial) reviewedByCoder(machines string) {
	w.t.Helper()
	files := apartFlow(`"left", "right", "usual"`)
	files["workflows/gates.toml"] = ""
	for _, name := range []string{"left", "right", "usual"} {
		files["workflows/gates.toml"] += fmt.Sprintf("[gates.%s]\nreview = \"do\"\nagents = [\"coder\"]\napart = %t\n", name, name != "usual")
	}
	files["skills/do.md"] = "Do it.\n"
	files[agentsFile] = coder + "fallback = \"spare\"\nat_once = 2\n[agents.spare]\nprogram = \"claude\"\nmodel = \"spare\"\nfamily = \"two\"\nlimit = \"5m\"\n"
	files[machinesFile] = "max_stories = 9\n" + machines
	w.put(files)
}

func TestWorkOfAnAgentGoesFirstWhereTheAgentItselfWorks(t *testing.T) {
	t.Parallel()
	itself := func(o offer) offer {
		o.Has = []string{agentOf("coder"), agentOf("spare")}
		return o
	}
	without := func(fault string, o offer) offer {
		o.Has, o.Lacks = []string{agentOf("spare")}, map[string]string{agentOf("coder"): fault}
		return o
	}
	instead := func(o offer) offer { return without(signedOut, o) }
	two, dedicated := offer{Items: 2}, offer{Items: 2, Type: engine.Dedicated}
	none := func(*trial) {}
	for name, c := range map[string]struct {
		attic, barn offer
		machines    string
		gate        string
		before      func(*trial)
		want        string
	}{
		"beside an equal machine":                  {instead(two), itself(two), "", "usual", none, "host 3"},
		"beside one where it is not installed":     {without("cannot: claude is not installed on this machine", two), itself(two), "", "usual", none, "host 3"},
		"beside one where it fails otherwise":      {without("cannot: it crashed", two), itself(two), "", "usual", none, "host 3"},
		"that is full, beside one where it fails":  {itself(offer{Items: 2, Full: "the load is past its limit"}), without("cannot: it crashed", two), "", "usual", none, "host 3"},
		"beside a dedicated machine":               {itself(two), instead(dedicated), "", "usual", none, "host 2"},
		"beside a machine with more free places":   {itself(two), instead(offer{Items: 9}), "", "usual", none, "host 2"},
		"beside the machine that holds the item":   {itself(two), instead(two), "", "usual", func(w *trial) { w.beginGate("sto_1", "left", "host 3") }, "host 2"},
		"beside one without another marked gate":   {itself(two), instead(two), "", "right", func(w *trial) { w.beginGate("sto_1", "left", "host 2") }, "host 2"},
		"with the agent's machine at its number":   {itself(offer{Items: 1}), instead(two), "", "usual", func(w *trial) { w.beginGate("sto_2", "left", "host 2") }, "host 3"},
		"with the agent's machine past its load":   {itself(offer{Items: 2, Full: "the load is past its limit"}), instead(two), "", "usual", none, "host 3"},
		"with all sessions of the agent open":      {itself(offer{Items: 9}), instead(two), "", "usual", func(w *trial) { w.beginGate("sto_2", "left", "host 2"); w.beginGate("sto_2", "right", "host 2") }, "host 3"},
		"with the agent's machine leaving it":      {itself(two), instead(two), "[machines.attic]\nleaves = { small = \"1h\" }\n", "usual", none, "host 3"},
		"with the agent on a dedicated one too":    {itself(two), itself(dedicated), "", "usual", none, "host 3"},
		"with the agent where there is more room":  {itself(two), itself(offer{Items: 9}), "", "usual", none, "host 3"},
		"with only the fallback, one is dedicated": {instead(two), instead(dedicated), "", "usual", none, "host 3"},
		"with only the fallback, one has room":     {instead(two), instead(offer{Items: 9}), "", "usual", none, "host 3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.reviewedByCoder(c.machines)
			w.able.found[agentOf("coder")] = finding{until: time.Now().Add(time.Hour), fault: "cannot: it crashed here"}
			w.withRevision("sto_1")
			w.withRevision("sto_2")
			w.joinedBy(map[string]offer{"attic": c.attic, "barn": c.barn})
			c.before(w)
			w.goes("a gate", w.gate("sto_1", c.gate), c.want, "")
			if c.gate == "usual" {
				step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindAgent, Agent: "coder", Revision: engine.Revision{ID: "r1"}}
				w.goes("a step", step, c.want, "")
			}
		})
	}
	t.Run("with the agent at its limit", func(t *testing.T) {
		t.Parallel()
		w := newSmall(t)
		w.reviewedByCoder("")
		w.able.found[agentOf("spare")] = finding{until: time.Now().Add(time.Hour), fault: "cannot: it crashed here"}
		w.withRevision("sto_1")
		w.joinedBy(map[string]offer{"attic": itself(two), "barn": instead(dedicated)})
		a := w.gate("sto_1", "usual")
		w.goes("before the limit it", a, "host 2", "")
		limit := engine.Limit{Account: engine.Account{Agent: "coder", Program: "claude", Model: "coder"}, Until: time.Now().Add(time.Hour)}
		w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
		who, err := w.author(t.Context(), a)
		must(t, err)
		a.Agent = who.Agent
		w.goes("at the limit it", a, "host 3", "")
	})
}

func TestWorkOfAnAgentWaitsForItsCommitBeforeAFallbackDoesIt(t *testing.T) {
	t.Parallel()
	begin := func(t *testing.T, places int) (w *trial, bare string) {
		w = newSmall(t)
		w.reviewedByCoder("")
		bare = filepath.Join(t.TempDir(), "child.git")
		git(t, w.child, "clone", "--quiet", "--bare", w.child, bare)
		git(t, w.child, "remote", "add", "origin", bare)
		w.story("sto_1", "child")
		must(t, w.Book.Revise("sto_1", w.revision("sto_1"), ann))
		w.holdsAll(agentOf("spare"))
		w.able.found[agentOf("coder")] = finding{until: time.Now().Add(time.Hour), fault: signedOut}
		w.joinedBy(map[string]offer{"attic": {Items: places, Has: []string{agentOf("coder")}}})
		return w, bare
	}
	share := func(w *trial) { w.shareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
	const way = "is not at the git remote yet"
	t.Run("sent", func(t *testing.T) {
		t.Parallel()
		w, _ := begin(t, 1)
		w.goes("before the push it", w.gate("sto_1", "usual"), "", way)
		share(w)
		w.goes("after the push it", w.gate("sto_1", "usual"), "host 2", "")
	})
	t.Run("not sent", func(t *testing.T) {
		t.Parallel()
		w, bare := begin(t, 1)
		must(t, os.Rename(bare, bare+".gone"))
		w.goes("before the push it", w.gate("sto_1", "usual"), "", way)
		share(w)
		w.goes("after the push has failed it", w.gate("sto_1", "usual"), "host 1", "")
	})
	t.Run("beside another marked gate", func(t *testing.T) {
		t.Parallel()
		w, _ := begin(t, 2)
		w.beginGate("sto_1", "left", "host 2")
		w.goes("before the push it", w.gate("sto_1", "right"), "", way)
		share(w)
		w.goes("after the push it", w.gate("sto_1", "right"), "host 2", "")
	})
	t.Run("no free place", func(t *testing.T) {
		t.Parallel()
		w, _ := begin(t, 1)
		w.withRevision("sto_2")
		w.beginGate("sto_2", "left", "host 2")
		w.goes("with the other machine full it", w.gate("sto_1", "usual"), "host 1", "")
	})
}
