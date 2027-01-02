package host

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

var weaving = map[string]string{
	"workflows/weave.toml": `name = "weave"
start = "spin"
[steps.spin]
agent = "spinner"
skill = "spin"
principles = ["even"]
commands = ["comb"]
writes = ["**"]
gates = ["knot"]
pass = "pier"
fail = "spin"
[steps.pier]
queue = "barge"
pass = "worn"
fail = "spin"
[steps.worn]
end = true
[steps.torn]
end = true
[[route]]
from = ["*"]
to = "torn"
by = ["orchestrator"]
gates = ["rip"]
`,
	"workflows/haul.toml": "name = \"haul\"\nstart = \"tow\"\n[steps.tow]\ncommand = \"small\"\npass = \"moored\"\n[steps.moored]\nend = true\ncarried = \"pass\"\n",
	"workflows/rules.toml": `[workflows]
default = "weave"
[principles.even]
text = "Keep the thread even."
[gates.knot]
review = "knot"
agents = ["judge"]
[gates.rip]
review = "rip"
agents = ["judge"]
[queues.barge]
workflow = "haul"
start = "auto"
min = 1
max = 1
`,
	"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n",
	"skills/spin.md":       "Spin it.\n",
	"skills/knot.md":       "Is the knot tight?\n",
	"skills/rip.md":        "Is it to be torn?\n",
	"scripts/comb":         "#!/bin/sh\necho combed\n",
	agentsFile: "[agents.spinner]\nprogram = \"claude\"\nmodel = \"wool\"\nfamily = \"one\"\nlimit = \"5m\"\n" +
		"[agents.judge]\nprogram = \"claude\"\nmodel = \"judge\"\nfamily = \"two\"\nlimit = \"5m\"\n",
}

func (m *member) inPart(do func(f *Factory)) {
	m.t.Helper()
	aside := m.t.TempDir()
	files, err := filepath.Glob(m.runtime("*.db*"))
	must(m.t, err)
	for _, file := range files {
		must(m.t, os.Rename(file, filepath.Join(aside, filepath.Base(file))))
	}
	f, err := ToServe(m.Root, &Opener{Form: "mine", Ends: m.t.Context()})
	must(m.t, err)
	do(f)
	must(m.t, f.Close())
	made, err := filepath.Glob(m.runtime("ledger.db*"))
	must(m.t, err)
	for _, file := range append(made, m.runtime(stockFile)) {
		must(m.t, os.RemoveAll(file))
	}
	for _, file := range files {
		must(m.t, os.Rename(filepath.Join(aside, filepath.Base(file)), file))
	}
}

func (w *trial) drives(over func() bool) {
	w.t.Helper()
	for range 50 {
		if over() {
			return
		}
		due, err := w.Book.Due()
		must(w.t, err)
		due = slices.DeleteFunc(due, func(a engine.Action) bool { return a.Kind == engine.KindWait })
		if len(due) == 0 {
			w.t.Fatal("nothing is due")
		}
		a := due[0]
		if a.Kind != engine.KindTask {
			w.recorded(a.Item)
			a = w.nextOf(a.Item)
		} else {
			a.Item = "tsk_" + strings.ReplaceAll(newUUID(), "-", "")
		}
		must(w.t, w.Book.Do(a, satelle, worker))
		if a.Works() || a.Kind == engine.KindCold || a.Kind == engine.KindCheck {
			result := a.Answer(engine.Passed, "fine")
			result.Session = newUUID()
			must(w.t, w.Book.Finish(result, satelle))
		}
	}
	w.t.Fatal("it is not over after 50 acts")
}

func (m *member) pullsIts(f *Factory, a engine.Action) engine.Action {
	m.t.Helper()
	at, err := client.SignedIn(m.server)
	must(m.t, err)
	l := cloud.Lease{Event: a.Event(), Turn: attempted}
	must(m.t, f.forLease(m.t.Context(), f.stock.Load(), at, l))
	begun := f.Book.Begun(func(a engine.Action) bool { return carriedBy(a, l) })
	if len(begun) != 1 {
		m.t.Fatalf("of event %d this is under way: %+v", a.Event(), begun)
	}
	return begun[0]
}

func TestASessionIsToldTheSameWithoutTheWholeLedger(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.edit(configFile, "[machine]\n", "[machine]\n[people]\nann = []\n[actions]\nfirst = \"orchestrator\"\ndealt = 2\n[actions.do]\nagent = \"judge\"\nskill = \"knot\"\nrefusals = 2\n")
	w.put(weaving)
	m := s.member(w, false)
	_, err := m.Join(t.Context(), m.server, staff.Lead)
	must(t, err)
	which := func(id string) engine.Call {
		return engine.Call{Kind: "decide", Title: "Which for " + id, Reason: "it costs money", Options: []engine.Option{{Title: "red", Follows: "it is dear"}, {Title: "blue", Follows: "it is slow", Recommended: true}}}
	}
	for _, id := range []string{"sto_ashore", "sto_afloat"} {
		w.story(id, "child")
		n, err := w.Book.Ask(id, which(id), conductor)
		must(t, err)
		must(t, w.Reply(n, "2", "for "+id, ann))
		if id == "sto_afloat" {
			break
		}
		w.drives(func() bool { return w.itemNow(id).Ended })
	}
	w.drives(func() bool { return w.itemNow("sto_afloat").Task != "" })
	w.story("sto_1", "child")
	_, err = w.Tell("sto_1", "Mind the margin", lead)
	must(t, err)
	tells := func(name string, a engine.Action, holds ...string) {
		t.Helper()
		must(t, m.send(t.Context()))
		i := slices.IndexFunc(w.Book.Begun(func(engine.Action) bool { return true }), func(b engine.Action) bool { return b.Item == a.Item })
		if i < 0 {
			t.Fatalf("%s is not under way", name)
		}
		a = w.Book.Begun(func(b engine.Action) bool { return b.Item == a.Item })[0]
		session := newUUID()
		told := func(f *Factory, a engine.Action) string {
			t.Helper()
			a.Session = session
			if a.Kind == engine.KindAgent {
				a.Family = "one"
			}
			_, _, made, err := f.session(t.Context(), a)
			must(t, err)
			must(t, os.RemoveAll(f.sessionDir(session)))
			must(t, os.RemoveAll(made.attached))
			return made.prompt
		}
		with := told(m.Factory, a)
		for _, part := range holds {
			if !strings.Contains(with, part) {
				t.Errorf("%s is told without %q:\n%s", name, part, with)
			}
		}
		m.inPart(func(f *Factory) {
			if without := told(f, m.pullsIts(f, a)); without != with {
				t.Errorf("%s is told something else without the whole ledger: %s", name, differs(with, without))
			}
		})
	}
	begins := func(id string) engine.Action {
		t.Helper()
		w.recorded(id)
		return w.begin(id, worker)
	}
	ends := func(a engine.Action, r engine.Report) {
		t.Helper()
		result := a.Answer("", "")
		result.Report, result.Session = r, newUUID()
		must(t, w.Book.Finish(result, satelle))
	}
	a := begins("sto_1")
	tells("the agent of a step", a, "Spin it.", "Keep the thread even.", "Mind the margin", "comb")
	ends(a, engine.Report{Reason: "the thread needs a yes", Call: &engine.Call{Kind: "do", Title: "Approve it", Reason: "only a person may", Steps: []string{"Open the link"}}})
	a = begins("sto_1")
	tells("the reviewer of an action", a, "Approve it", "Which for sto_ashore", "Which for sto_afloat")
	ends(a, engine.Report{Verdict: engine.Failed, Reason: "the author may do it"})
	a = begins("sto_1")
	ends(a, engine.Report{Verdict: engine.Passed, Reason: "the thread is spun"})
	a = begins("sto_1")
	tells("the reviewer of a gate", a, "Is the knot tight?", "the thread is spun")
	ends(a, engine.Report{Verdict: engine.Failed, Reason: "it is loose"})
	must(t, w.Move("sto_1", "torn", "", "sto_ashore did it, and sto_afloat comes", lead))
	a = begins("sto_1")
	tells("the reviewer of a move", a, "Is it to be torn?", "sto_ashore, a story; at step worn; carried by tsk_", "sto_afloat, a story; at step pier; carried by tsk_")
}

type callsMade struct {
	mu    sync.Mutex
	paths map[string]int
	bytes int
}

func (m *member) countsCalls() *callsMade {
	c := &callsMade{paths: map[string]int{}}
	m.changes.Store(&changing{sees: func(path string, sent, got int) {
		if path == cloud.PrimePath {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.paths[path]++
		c.bytes += sent + got
	}})
	return c
}

func (c *callsMade) sofar() (calls, bytes int, paths map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, n := range c.paths {
		calls += n
	}
	return calls, c.bytes, maps.Clone(c.paths)
}

var carding = map[string]string{
	"card.toml":  "name = \"card\"\nstart = \"tease\"\n[steps.tease]\ncommand = \"hold\"\ngates = [\"fine\"]\npass = \"rolled\"\nfail = \"tease\"\n[steps.rolled]\nend = true\n[steps.lost]\nend = true\n[[route]]\nfrom = [\"*\"]\nto = \"lost\"\n",
	"rules.toml": "[workflows]\ndefault = \"card\"\n[gates.fine]\ncommand = \"look\"\n",
}

func (s *site) carders(past int) (fl *fleet, b *member) {
	s.t.Helper()
	fl = s.fleet(1, "", carding, map[string]string{"hold": hold, "look": "true\n"})
	a := fl.hosts[0]
	for i := range past {
		gone, kept := fmt.Sprintf("sto_gone%d", i), fmt.Sprintf("sto_kept%d", i)
		a.raise(gone)
		must(s.t, a.Book.Move(gone, "lost", "", "it is not needed", ann))
		a.raise(kept)
		must(s.t, a.Hold(kept, "", time.Time{}, "it waits", conductor))
	}
	a.raise("sto_first")
	a.until("the lead is busy", a.started("sto_first"))
	a.sentAll()
	w := a.clone()
	git(s.t, w.child, "remote", "set-url", "origin", fl.bare)
	return fl, s.member(w, false)
}

func (fl *fleet) doesIts(b *member, id string) {
	fl.t.Helper()
	a := fl.hosts[0]
	a.raise(id)
	a.until("the other machine is given the step", func() bool { return a.runs(id) == b.me() })
	write(fl.t, filepath.Join(fl.stage, "open-"+id), "")
	a.until("the step counts", func() bool { return a.ended(id) })
}

func TestAMachineWithoutTheLedgerDoesAStepWithWhatItsDefinitionNames(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, b := s.carders(1)
	c := b.countsCalls()
	j, err := b.Join(t.Context(), b.server, staff.Work)
	must(t, err)
	if j.Whole {
		t.Error("it says that it holds the whole ledger")
	}
	b.serve()
	fl.doesIts(b, "sto_1")
	if _, _, paths := c.sofar(); paths[cloud.EventsPath] != 0 || paths[cloud.QueryPath] == 0 {
		t.Errorf("it called the hub like this: %v", paths)
	}
	if held := b.events0(); len(held) != 0 {
		t.Errorf("its ledger holds %d events", len(held))
	}
	b.Book.View(func(applied engine.Applied, state engine.State) {
		if applied.Sets[applied.Current] == nil || state.Items["sto_gone0"] != nil || state.Items["sto_kept0"] != nil {
			t.Errorf("it holds of other stories %+v", state.Order)
		}
	})
}

func TestAStepCostsTheSameInAFactoryWithALongPast(t *testing.T) {
	t.Parallel()
	type cost struct{ calls, bytes int }
	joins, steps := map[int]cost{}, map[int]cost{}
	var mu sync.Mutex
	t.Run("past", func(t *testing.T) {
		for _, past := range []int{6, 60} {
			t.Run(fmt.Sprint(past), func(t *testing.T) {
				t.Parallel()
				s := newSite(t, cloudtest.Migrated(t))
				fl, b := s.carders(past)
				c := b.countsCalls()
				_, err := b.Join(t.Context(), b.server, staff.Work)
				must(t, err)
				var join, both cost
				join.calls, join.bytes, _ = c.sofar()
				b.stale = time.Hour
				b.serve()
				fl.doesIts(b, "sto_1")
				both.calls, both.bytes, _ = c.sofar()
				mu.Lock()
				defer mu.Unlock()
				joins[past], steps[past] = join, cost{both.calls - join.calls, both.bytes - join.bytes}
				t.Logf("with %d ended and %d waiting stories a join takes %+v and a step %+v", past, past, joins[past], steps[past])
			})
		}
	})
	for what, of := range map[string]map[int]cost{"a join": joins, "a step": steps} {
		if of[6].calls != of[60].calls || of[60].bytes > of[6].bytes+of[6].bytes/10 {
			t.Errorf("%s takes %+v, and with ten times the past %+v", what, of[6], of[60])
		}
	}
}

func (b *member) keepsAResult() bool {
	b.share.mu.Lock()
	defer b.share.mu.Unlock()
	for _, t := range b.share.tasks {
		if t.result != "" {
			return true
		}
	}
	return false
}

func TestAStepGoesOnWithWhatWasPulledWhileTheHubIsAway(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, b := s.carders(0)
	a := fl.hosts[0]
	_, err := b.Join(t.Context(), b.server, staff.Work)
	must(t, err)
	b.serve()
	a.raise("sto_1")
	a.until("the other machine is given the step", func() bool { return a.runs("sto_1") == b.me() })
	b.until("the step has begun", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	b.cut.Store(true)
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	b.until("the step ends without the hub", b.keepsAResult)
	b.cut.Store(false)
	a.until("its result counts", func() bool { return a.ended("sto_1") })
	if results := a.finished("sto_1", "tease"); len(results) == 0 || results[0].Verdict != engine.Passed {
		t.Errorf("the step ended with %+v", results)
	}
}

func TestAMachineGoesOnWithWhatItPulledWhenItStartsAgainWithoutTheHub(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, b := s.carders(0)
	a := fl.hosts[0]
	_, err := b.Join(t.Context(), b.server, staff.Work)
	must(t, err)
	b.serve()
	a.raise("sto_1")
	a.until("the other machine is given the step", func() bool { return a.runs("sto_1") == b.me() })
	b.until("the step has begun", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	b.stop()
	b.cut.Store(true)
	must(t, b.Close())
	b.Factory, err = ToServe(b.Root, &Opener{Form: "mine", Ends: t.Context()})
	must(t, err)
	if it, err := b.item("sto_1"); err != nil || it.Workflow != "card" || len(b.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_1" })) != 1 {
		t.Errorf("of the story it knows %+v, %v", it, err)
	}
	if c, err := b.Config(t.Context()); err != nil || c.Name != "trial" {
		t.Errorf("its settings are %+v, %v", c, err)
	}
	b.cut.Store(false)
}
