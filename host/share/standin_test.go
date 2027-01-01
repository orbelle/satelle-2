package share_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestWorkOfAnAgentThatIsNotSignedInGoesOnlyWhereItsFallbackMayDoIt(t *testing.T) {
	testutil.Beside(t)
	agent := func(name, family, more string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = \"%s\"\nfamily = \"%s\"\nlimit = \"1m\"\n%s", name, name, family, more)
	}
	agents := agent("coder", "one", "fallback = \"spare\"\n") + agent("spare", "two", "") + agent("tired", "one", "fallback = \"spent\"\n") + agent("spent", "two", "") + agent("single", "one", "")
	w := hosttest.NewSmall(t)
	w.Allows("first", "")
	w.Put(map[string]string{factory.AgentsFile: agents})
	w.Story("sto_1", "child")
	commit := w.Beside(func() {
		w.Edit(factory.AgentsFile, "fallback = \"spare\"", "fallback = \"other\"\n"+agent("other", "three", ""))
	})
	tried := w.Tried(commit)
	w.Pushed.Store(work.CommitOf(commit)+" for "+tried, commit)
	limit := engine.Limit{Account: engine.Account{Agent: "spent", Program: "claude", Model: "spent"}, Until: time.Now().Add(time.Hour)}
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })

	const out, absent, crashed, unrun = "cannot: Not logged in", "cannot: claude is not installed on this machine", "cannot: it crashed", work.RunsNone + "it was denied"
	coder, spare, tired, spent := factory.AgentOf("coder"), factory.AgentOf("spare"), factory.AgentOf("tired"), factory.AgentOf("spent")
	there := func(lacks map[string]string, has ...string) factory.Offer {
		return factory.Offer{Items: 2, Has: append(has, factory.RepositoryOf("child"), factory.RemoteOf("child"), work.CommitOf(commit)), Lacks: lacks}
	}
	works := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "coder"}
	judges := func(families ...string) engine.Action {
		a := works
		a.Gate, a.OtherFamily, a.Families = "review", true, families
		return a
	}
	exhausted, trying, single := works, works, works
	exhausted.Agent, trying.Item, single.Agent = "tired", tried, "spare"
	runs, reruns, runsAlone := works, judges("two"), works
	runs.Commands, reruns.Commands, runsAlone.Commands = []string{"small"}, []string{"small"}, []string{"small"}
	runsAlone.Agent = "single"
	noCommands := func(names ...string) map[string]string {
		lacks := map[string]string{}
		for _, name := range names {
			lacks[factory.CommandsOf(name)] = unrun
		}
		return lacks
	}
	for name, c := range map[string]struct {
		work   engine.Action
		second factory.Offer
		third  factory.Offer
		at     string
		agent  string
		why    string
		never  bool
	}{
		"the fallback works":                {works, there(map[string]string{coder: out}, spare), factory.Offer{}, "host 2", "spare", "", false},
		"the agent is not installed there":  {works, there(map[string]string{coder: absent}, spare), factory.Offer{}, "host 2", "spare", "", false},
		"the fallback is not signed in":     {works, there(map[string]string{coder: out, spare: out}), factory.Offer{}, "", "", "agent spare: " + out, true},
		"the fallback is not looked at yet": {works, there(map[string]string{coder: out}), factory.Offer{}, "", "", "it has not said that it has agent spare", false},
		"the fallback is at its limit":      {exhausted, there(map[string]string{tired: out}, spent), factory.Offer{}, "", "", "its fallback spent is at its limit until ", false},
		"the fallback did the work":         {judges("two"), there(map[string]string{coder: out}, spare), factory.Offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"another family did the work":       {judges("three"), there(map[string]string{coder: out}, spare), factory.Offer{}, "host 2", "spare", "", false},
		"not installed, the same family":    {judges("two"), there(map[string]string{coder: absent}, spare), factory.Offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"not installed, another family":     {judges("three"), there(map[string]string{coder: absent}, spare), factory.Offer{}, "host 2", "spare", "", false},
		"the agent fails otherwise":         {works, there(map[string]string{coder: crashed}, spare), factory.Offer{}, "host 2", "spare", "", false},
		"it fails and has no fallback":      {single, there(map[string]string{spare: crashed}, coder), factory.Offer{}, "", "", "m2: it has not got agent spare: " + crashed, true},
		"it fails, and its fallback too":    {works, there(map[string]string{coder: crashed, spare: crashed}), factory.Offer{}, "", "", "its fallback does not take over: it has not got agent spare: " + crashed, true},
		"it fails, the same family":         {judges("two"), there(map[string]string{coder: crashed}, spare), factory.Offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"the agent is signed in there":      {works, there(nil, coder, spare), factory.Offer{}, "host 2", "coder", "", false},
		"a third machine uses the fallback": {works, there(nil, coder, spare), there(map[string]string{coder: out}, spare), "host 2", "coder", "", false},
		"a trial has a fallback of its own": {trying, there(map[string]string{work.AgentAtCommit("coder", commit): out}, work.AgentAtCommit("other", commit)), factory.Offer{}, "host 2", "other", "", false},
		"it cannot run commands":            {runs, there(noCommands("coder"), coder, spare), factory.Offer{}, "host 2", "spare", "", false},
		"nor can its fallback":              {runs, there(noCommands("coder", "spare"), coder, spare), factory.Offer{}, "", "", "its fallback does not take over: it has not got commands of agent spare: " + unrun, true},
		"it can on a third machine":         {runsAlone, there(noCommands("single"), factory.AgentOf("single")), there(nil, factory.AgentOf("single")), "host 3", "single", "", false},
		"signed out, its fallback cannot":   {runs, there(map[string]string{coder: absent, factory.CommandsOf("spare"): unrun}, spare), factory.Offer{}, "", "", "it has not got commands of agent spare: " + unrun, true},
		"it cannot, the same family":        {reruns, there(noCommands("coder"), coder, spare), factory.Offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"it cannot, and needs none":         {works, there(noCommands("coder"), coder, spare), factory.Offer{}, "host 2", "coder", "", false},
	} {
		hosts := []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
		for i, o := range []factory.Offer{c.second, c.third} {
			if o.Items == 0 {
				continue
			}
			text, err := hosttest.OfferText(o)
			hosttest.Must(t, err)
			hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: fmt.Sprint("box-", i+2), Serves: true, Offer: text})
		}
		w.Role.Know(hosts)
		for _, need := range []string{factory.RepositoryOf("child"), coder, spare, tired, work.AgentAtCommit("coder", commit), work.AgentAtCommit("other", commit)} {
			w.Able.Found[need] = factory.Found{Until: time.Now().Add(time.Hour), Fault: "cannot: it crashed here"}
		}
		w.CheckPasses()
		who, why, _ := w.Assign(t.Context(), c.work)
		if who != c.at || !strings.Contains(why, c.why) || strings.HasPrefix(why, factory.Nobody) != c.never {
			t.Errorf("%s: it goes to %q: %s", name, who, why)
			continue
		}
		if who == "" {
			if why == "" {
				t.Errorf("%s: it does not say why it waits", name)
			}
			continue
		}
		before, err := w.Author(t.Context(), c.work)
		hosttest.Must(t, err)
		author, err := w.AuthorAt(t.Context(), c.work, who, before)
		hosttest.Must(t, err)
		because := "agent coder is not signed in on m2: " + out
		switch {
		case c.agent == c.work.Agent:
			because = ""
		case c.second.Lacks[coder] == absent:
			because = "agent coder is not installed on m2: " + absent
		case c.second.Lacks[coder] == crashed:
			because = "agent coder is failing on m2: " + crashed
		case c.second.Lacks[factory.CommandsOf("coder")] != "":
			because = "agent coder cannot run a command of a step on m2: it was denied"
		}
		if stands := c.agent != c.work.Agent; author.Agent != c.agent || (author.For == c.work.Agent) != stands || author.Session != before.Session || author.Reason != because {
			t.Errorf("%s: it is done by %+v", name, author)
		}
		if c.third.Items == 0 || who == "host 3" {
			continue
		}
		if author, err = w.AuthorAt(t.Context(), c.work, "host 3", before); err != nil || author.Agent != "spare" || author.Family != "two" || author.For != "coder" {
			t.Errorf("%s: on the third machine it is done by %+v, %v", name, author, err)
		}
	}
}

func TestAMachineAloneKeepsAStepWithCommandsFromAnAgentThatCannotRunThem(t *testing.T) {
	testutil.Beside(t)
	const unrun = work.RunsNone + "it was denied"
	well, cannot := engine.Report{Verdict: engine.Passed}, engine.Report{Verdict: engine.Cannot, Reason: "Not logged in"}
	for name, c := range map[string]struct {
		fallback bool
		coder    engine.Report
		cannot   []string
		agent    string
		missing  []string
	}{
		"without a fallback":                    {false, well, []string{"coder"}, "", []string{factory.CommandsOf("coder")}},
		"its fallback can":                      {true, well, []string{"coder"}, "spare", nil},
		"its fallback cannot either":            {true, well, []string{"coder", "spare"}, "", []string{factory.CommandsOf("coder"), factory.CommandsOf("spare")}},
		"it is signed out, its fallback cannot": {true, cannot, []string{"spare"}, "", []string{factory.AgentOf("coder"), factory.CommandsOf("spare")}},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			agents := hosttest.Coder
			if c.fallback {
				agents += "fallback = \"spare\"\n" + strings.NewReplacer("coder", "spare", "\"one\"", "\"two\"").Replace(hosttest.Coder)
			}
			w.Put(hosttest.AgentWork(factory.AgentsFile, agents, "workflows/small.toml", strings.Replace(hosttest.Works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1)))
			w.Story("sto_1", "child")
			w.Recorded("sto_1")
			for name, r := range map[string]engine.Report{"coder": c.coder, "spare": well} {
				if name == "spare" && !c.fallback {
					continue
				}
				a, err := w.Agent(t.Context(), "", name)
				hosttest.Must(t, err)
				ran := &factory.RanCommand{At: time.Now()}
				if slices.Contains(c.cannot, name) {
					ran.Why = unrun
				}
				hosttest.Must(t, w.KeepResult(name, a, r, nil, ran, time.Now()))
			}
			w.Able.Items = 2
			w.CheckPasses()
			due, err := w.Book.Due()
			hosttest.Must(t, err)
			runs := due[0]
			if len(runs.Commands) == 0 {
				t.Fatalf("this step has no commands: %+v", runs)
			}
			who, before := w.Me(), engine.Author{Agent: "coder"}
			if c.agent != "" {
				w.GoesAs("the step", runs, who, "")
				if author, err := w.AuthorAt(t.Context(), runs, who, before); err != nil || author.Agent != c.agent || author.For != "coder" {
					t.Errorf("it is done by %+v, %v", author, err)
				}
				return
			}
			w.GoesAs("the step", runs, "", factory.Nobody)
			if at, _ := w.Factory.Tried.Load(share.PieceOf(runs)); !slices.Equal(at.(factory.Tried).Missing, c.missing) || !strings.Contains(at.(factory.Tried).Why, unrun) {
				t.Errorf("it waits for %+v", at)
			}
			if author, err := w.AuthorAt(t.Context(), runs, who, before); err == nil {
				t.Errorf("it is done by %+v", author)
			}
			plain := runs
			plain.Commands = nil
			w.GoesAs("a step without commands", plain, who, "")
		})
	}
}

const signedOut = "cannot: Not logged in"

func TestWorkOfAnAgentGoesFirstWhereTheAgentItselfWorks(t *testing.T) {
	testutil.Beside(t)
	itself := func(o factory.Offer) factory.Offer {
		o.Has = []string{factory.AgentOf("coder"), factory.AgentOf("spare")}
		return o
	}
	without := func(fault string, o factory.Offer) factory.Offer {
		o.Has, o.Lacks = []string{factory.AgentOf("spare")}, map[string]string{factory.AgentOf("coder"): fault}
		return o
	}
	instead := func(o factory.Offer) factory.Offer { return without(signedOut, o) }
	two, dedicated := factory.Offer{Items: 2}, factory.Offer{Items: 2, Type: engine.Dedicated}
	none := func(*hosttest.Trial) {}
	for name, c := range map[string]struct {
		attic, barn factory.Offer
		machines    string
		gate        string
		before      func(*hosttest.Trial)
		want        string
	}{
		"beside an equal machine":                 {instead(two), itself(two), "", "usual", none, "host 3"},
		"beside one where it is not installed":    {without("cannot: claude is not installed on this machine", two), itself(two), "", "usual", none, "host 3"},
		"beside one where it fails otherwise":     {without("cannot: it crashed", two), itself(two), "", "usual", none, "host 3"},
		"that is full, beside one where it fails": {itself(factory.Offer{Items: 2, Full: "the load is past its limit"}), without("cannot: it crashed", two), "", "usual", none, "host 3"},
		"beside a dedicated machine":              {itself(two), instead(dedicated), "", "usual", none, "host 2"},
		"beside a machine with more free places":  {itself(two), instead(factory.Offer{Items: 9}), "", "usual", none, "host 2"},
		"beside the machine that holds the item":  {itself(two), instead(two), "", "usual", func(w *hosttest.Trial) { w.BeginGate("sto_1", "left", "host 3") }, "host 2"},
		"beside one without another marked gate":  {itself(two), instead(two), "", "right", func(w *hosttest.Trial) { w.BeginGate("sto_1", "left", "host 2") }, "host 2"},
		"with the agent's machine at its number":  {itself(factory.Offer{Items: 1}), instead(two), "", "usual", func(w *hosttest.Trial) { w.BeginGate("sto_2", "left", "host 2") }, "host 3"},
		"with the agent's machine past its load":  {itself(factory.Offer{Items: 2, Full: "the load is past its limit"}), instead(two), "", "usual", none, "host 3"},
		"with all sessions of the agent open": {itself(factory.Offer{Items: 9}), instead(two), "", "usual", func(w *hosttest.Trial) {
			w.BeginGate("sto_2", "left", "host 2")
			w.BeginGate("sto_2", "right", "host 2")
		}, "host 3"},
		"with the agent's machine leaving it":      {itself(two), instead(two), "[machines.attic]\nleaves = { small = \"1h\" }\n", "usual", none, "host 3"},
		"with the agent on a dedicated one too":    {itself(two), itself(dedicated), "", "usual", none, "host 3"},
		"with the agent where there is more room":  {itself(two), itself(factory.Offer{Items: 9}), "", "usual", none, "host 3"},
		"with only the fallback, one is dedicated": {instead(two), instead(dedicated), "", "usual", none, "host 3"},
		"with only the fallback, one has room":     {instead(two), instead(factory.Offer{Items: 9}), "", "usual", none, "host 3"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ReviewedByCoder(c.machines)
			w.Able.Found[factory.AgentOf("coder")] = factory.Found{Until: time.Now().Add(time.Hour), Fault: "cannot: it crashed here"}
			w.WithRevision("sto_1")
			w.WithRevision("sto_2")
			w.JoinedBy(map[string]factory.Offer{"attic": c.attic, "barn": c.barn})
			c.before(w)
			w.GoesAs("a gate", w.Gate("sto_1", c.gate), c.want, "")
			if c.gate == "usual" {
				step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindAgent, Agent: "coder", Revision: engine.Revision{ID: "r1"}}
				w.GoesAs("a step", step, c.want, "")
			}
		})
	}
	t.Run("with the agent at its limit", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.ReviewedByCoder("")
		w.Able.Found[factory.AgentOf("spare")] = factory.Found{Until: time.Now().Add(time.Hour), Fault: "cannot: it crashed here"}
		w.WithRevision("sto_1")
		w.JoinedBy(map[string]factory.Offer{"attic": itself(two), "barn": instead(dedicated)})
		a := w.Gate("sto_1", "usual")
		w.GoesAs("before the limit it", a, "host 2", "")
		limit := engine.Limit{Account: engine.Account{Agent: "coder", Program: "claude", Model: "coder"}, Until: time.Now().Add(time.Hour)}
		w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
		who, err := w.Author(t.Context(), a)
		hosttest.Must(t, err)
		a.Agent = who.Agent
		w.GoesAs("at the limit it", a, "host 3", "")
	})
}

func TestWorkOfAnAgentWaitsForItsCommitBeforeAFallbackDoesIt(t *testing.T) {
	testutil.Beside(t)
	begin := func(t *testing.T, places int) (w *hosttest.Trial, bare string) {
		w = hosttest.NewSmall(t)
		w.ReviewedByCoder("")
		bare = filepath.Join(t.TempDir(), "child.git")
		hosttest.Git(t, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
		hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
		w.Story("sto_1", "child")
		hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
		w.HoldsAll(factory.AgentOf("spare"))
		w.Able.Found[factory.AgentOf("coder")] = factory.Found{Until: time.Now().Add(time.Hour), Fault: signedOut}
		w.JoinedBy(map[string]factory.Offer{"attic": {Items: places, Has: []string{factory.AgentOf("coder")}}})
		return w, bare
	}
	share := func(w *hosttest.Trial) { w.ShareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
	const way = "is not at the git remote yet"
	t.Run("sent", func(t *testing.T) {
		testutil.Beside(t)
		w, _ := begin(t, 1)
		w.GoesAs("before the push it", w.Gate("sto_1", "usual"), "", way)
		share(w)
		w.GoesAs("after the push it", w.Gate("sto_1", "usual"), "host 2", "")
	})
	t.Run("not sent", func(t *testing.T) {
		testutil.Beside(t)
		w, bare := begin(t, 1)
		hosttest.Must(t, os.Rename(bare, bare+".gone"))
		w.GoesAs("before the push it", w.Gate("sto_1", "usual"), "", way)
		share(w)
		w.GoesAs("after the push has failed it", w.Gate("sto_1", "usual"), "host 1", "")
	})
	t.Run("beside another marked gate", func(t *testing.T) {
		testutil.Beside(t)
		w, _ := begin(t, 2)
		w.BeginGate("sto_1", "left", "host 2")
		w.GoesAs("before the push it", w.Gate("sto_1", "right"), "", way)
		share(w)
		w.GoesAs("after the push it", w.Gate("sto_1", "right"), "host 2", "")
	})
	t.Run("no free place", func(t *testing.T) {
		testutil.Beside(t)
		w, _ := begin(t, 1)
		w.WithRevision("sto_2")
		w.BeginGate("sto_2", "left", "host 2")
		w.GoesAs("with the other machine full it", w.Gate("sto_1", "usual"), "host 1", "")
	})
}

func TestWhereTheSecondTryGoes(t *testing.T) {
	testutil.Beside(t)
	itself := func(items int) factory.Offer {
		return factory.Offer{Items: items, Has: []string{factory.AgentOf("coder"), factory.AgentOf("spare")}}
	}
	instead := factory.Offer{Items: 2, Has: []string{factory.AgentOf("spare")}, Lacks: map[string]string{factory.AgentOf("coder"): signedOut}}
	unable := factory.Offer{Items: 2, Lacks: map[string]string{factory.AgentOf("coder"): signedOut, factory.AgentOf("spare"): signedOut}}
	full, runsIt := itself(9), itself(9)
	full.Full, runsIt.Does = "the load is past its limit", []factory.Doing{{Event: 7}}
	short, shortRunsIt := itself(9), runsIt
	short.Load, shortRunsIt.Load = hosttest.ShortOf("it is so"), hosttest.ShortOf("it is so")
	all := func(*cloud.Host) {}
	leftAt := func(h *cloud.Host) { h.Serves = false }
	const once = "the time of its first try ran out on "
	for name, c := range map[string]struct {
		attic, barn factory.Offer
		overran     bool
		rests       bool
		attics      func(*cloud.Host)
		want, why   string
	}{
		"not started, another has a place":               {itself(9), itself(1), false, false, all, "host 3", ""},
		"not started, another has only the fallback":     {itself(9), instead, false, false, all, "host 3", ""},
		"not started, the other is full":                 {itself(2), full, false, false, all, "host 2", ""},
		"not started, the other cannot do it":            {itself(2), unable, false, false, all, "host 2", ""},
		"ran out, another has more room":                 {itself(1), itself(9), true, false, all, "host 2", ""},
		"ran out, the first is full":                     {full, itself(9), true, false, all, "", once},
		"ran out, the first does not serve":              {itself(2), itself(2), true, false, leftAt, "host 3", ""},
		"ran out, the first may never do it":             {unable, itself(2), true, false, all, "host 3", ""},
		"ran out, the first takes nothing new":           {itself(2), itself(2), true, true, all, "host 3", ""},
		"ran out, the first runs it and takes no other":  {runsIt, itself(2), true, true, all, "", once},
		"ran out, the first is short of memory":          {short, itself(2), true, false, all, "host 3", ""},
		"ran out, the first is short and still runs it":  {shortRunsIt, itself(2), true, false, all, "", once},
		"ran out, the first was not heard since the end": {unable, itself(2), true, false, func(h *cloud.Host) { h.Seen = h.Seen.Add(-time.Hour) }, "", once},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ReviewedByCoder("[machines.attic]\nalias = \"a\"\n")
			w.Able.Found[factory.AgentOf("coder")] = factory.Found{Until: time.Now().Add(time.Hour), Fault: "cannot: it crashed here"}
			w.Able.Found[factory.AgentOf("spare")] = factory.Found{Until: time.Now().Add(time.Hour), Fault: "cannot: it crashed here"}
			w.WithRevision("sto_1")
			w.JoinedBy(map[string]factory.Offer{"attic": c.attic, "barn": c.barn})
			hosts := slices.Clone(w.Role.Known())
			for i := range hosts {
				hosts[i].Seen = time.Now()
				if hosts[i].Machine == "attic" {
					c.attics(&hosts[i])
				}
			}
			w.Role.Know(hosts)
			if c.rests {
				w.Sets("attic", "max_stories=0")
			}
			a := w.Gate("sto_1", "usual")
			a.Second = &engine.Spoiled{Event: 7, At: time.Now().Add(-time.Minute), Worker: "host 2", Machine: "attic", Overran: c.overran, Unstarted: !c.overran}
			w.GoesAs("the second try", a, c.want, c.why)
		})
	}
	t.Run("not started, one machine only", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.ReviewedByCoder("")
		w.Story("sto_1", "child")
		hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
		w.JoinedBy(map[string]factory.Offer{"attic": unable})
		w.HoldsAll(factory.RepositoryOf("child"), factory.RemoteOf("child"), factory.AgentOf("coder"), factory.AgentOf("spare"))
		a := w.Gate("sto_1", "usual")
		a.Second = &engine.Spoiled{Worker: w.Me(), Machine: "nut", Unstarted: true}
		w.GoesAs("the second try", a, w.Me(), "")
	})
}
