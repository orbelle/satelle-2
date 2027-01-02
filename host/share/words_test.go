package share_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	wordTable = "[offers]\ntag = \"needs\"\n[offers.scripts]\nkiln = \"has-kiln\"\nscanner = \"has-scanner\"\n"
	hasKiln   = "#!/bin/sh\ntest -e ../kiln || { echo no kiln here; exit 1; }\n"
	noScanner = "#!/bin/sh\necho no scanner here\nexit 1\n"

	wordFlow = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"asked\"]\npass = \"ready\"\n[steps.ready]\nqueue = \"train\"\npass = \"last\"\n[steps.last]\nend = true\n"
	wordTask = "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\ngates = [\"asked\"]\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n"
	wordRule = "[gates.asked]\nask = \"small\"\nanswer = \"small\"\nevery = \"1h\"\nlimit = \"2h\"\n[queues.train]\nworkflow = \"train\"\nstart = \"auto\"\nmin = 2\n" + hosttest.OnlyRule
)

func withWords(more map[string]string) map[string]string {
	files := map[string]string{"scripts/has-kiln": hasKiln, "scripts/has-scanner": noScanner, "workflows/offers.toml": wordTable}
	for name, text := range more {
		files[name] = text
	}
	return files
}

func wordsOffered(words ...string) factory.Offer {
	o := factory.Offer{Items: 9, Lacks: map[string]string{}}
	for _, need := range []string{hosttest.Kiln, hosttest.Scanner} {
		if slices.Contains(words, need) {
			o.Has = append(o.Has, need)
		} else {
			o.Lacks[need] = "it is not there"
		}
	}
	return o
}

func newAsked(t *testing.T) *hosttest.Trial {
	t.Helper()
	w := hosttest.NewSmall(t)
	w.Put(withWords(map[string]string{"workflows/small.toml": wordFlow, "workflows/train.toml": wordTask, "workflows/rules.toml": wordRule, factory.MachinesFile: "max_stories = 9\n"}))
	w.Able.Items = 9
	return w
}

func TestAMachineOffersAWordWhileItsScriptPasses(t *testing.T) {
	testutil.Beside(t)
	for name, hosts := range map[string][]cloud.Host{
		"it is alone":  nil,
		"it is prime":  {{ID: 1, This: true, Prime: true}, {ID: 2}},
		"it stands by": {{ID: 1, This: true}, {ID: 2, Prime: true}},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			m := hosttest.Alone(t, withWords(nil))
			m.Remote("")
			m.Published()
			m.Role.Know(hosts)
			offers := func(want ...string) {
				t.Helper()
				hosttest.Must(t, m.Learn(t.Context()))
				o := m.Able.Offer(nil)
				if got := factory.WordsOf(o); !slices.Equal(got, want) || !slices.Equal(factory.WordsOf(m.OwnWords()), want) || !strings.Contains(o.Lacks[hosttest.Scanner], "no scanner here") {
					t.Errorf("it offers %q and not %q, and lacks %v", got, want, o.Lacks)
				}
				if c := m.CheckNow(); c.State != cloud.CheckPassed || slices.ContainsFunc(c.Parts, func(p cloud.Part) bool { return share.IsWord(p.Name) }) || len(m.Factory.Lacking()) != 0 {
					t.Errorf("a word that is not offered fails its check: %+v, %+v", c, m.Factory.Lacking())
				}
			}
			offers()
			m.HasKiln(true)
			offers("kiln")
			m.HasKiln(false)
			offers()
		})
	}
}

func TestWorkGoesOnlyToAMachineThatOffersTheWordsOfItsStories(t *testing.T) {
	testutil.Beside(t)
	goes := func(w *hosttest.Trial, what string, a engine.Action, words ...string) {
		t.Helper()
		w.LacksWords(hosttest.Kiln, hosttest.Scanner)
		if len(words) == 0 {
			w.JoinedBy(map[string]factory.Offer{"attic": wordsOffered()})
			if who, why, _ := w.Assign(t.Context(), a); who == "" {
				t.Errorf("%s without a word goes nowhere: %s", what, why)
			}
			return
		}
		w.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(), "barn": wordsOffered(words...)})
		w.GoesAs(what, a, "host 3", "")
		w.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(), "barn": wordsOffered()})
		w.GoesAs(what+" with no machine for it", a, "", factory.Nobody)
		if len(words) == 2 {
			w.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(words[0]), "barn": wordsOffered(words[1])})
			w.GoesAs(what+" with a machine for each word", a, "", factory.Nobody+"m1: it has not got "+words[0])
			if at, ok := w.Factory.Tried.Load(work.PieceOf(a)); !ok || !at.(factory.Tried).Nowhere || len(at.(factory.Tried).Missing) != 0 {
				t.Errorf("%s with a machine for each word is marked as %+v", what, at)
			}
		}
		prime := a
		prime.Prime = true
		w.GoesAs(what+" that only the prime does", prime, "host 1", "")
	}
	each := func(w *hosttest.Trial, id string, words ...string) {
		t.Helper()
		goes(w, "a step of "+id, w.ComesTo(id, engine.KindCommand, ""), words...)
		goes(w, "a gate of "+id, w.ComesTo(id, engine.KindAsk, "asked"), words...)
		look := w.ComesTo(id, engine.KindCheck, "asked")
		if len(look.Carries) != 0 {
			t.Fatalf("the look for an answer names what is carried: %+v", look)
		}
		goes(w, "a look for an answer of "+id, look, words...)
	}
	w := newAsked(t)
	w.Tagged("sto_kiln", "needs:kiln", "area:web")
	w.Tagged("sto_scanner", "needs:scanner")
	w.Tagged("sto_both", "needs:scanner", "needs:kiln")
	w.Tagged("sto_plain", "area:web")
	each(w, "sto_kiln", hosttest.Kiln)
	each(w, "sto_both", hosttest.Kiln, hosttest.Scanner)
	each(w, "sto_plain")
	w.CarriedBy("tsk_1", "sto_kiln", "sto_scanner")
	each(w, "tsk_1", hosttest.Kiln, hosttest.Scanner)

	hosttest.Must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository", Tags: []string{"needs:kiln"}}, hosttest.Ann))
	w.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(hosttest.Kiln)})
	w.GoesAs("a step without a repository", w.ComesTo("sto_bare", engine.KindCommand, ""), "host 1", "")
}

func TestAStoryWaitsWhereItIsUntilAMachineOffersItsWord(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen, "offers.toml": wordTable},
		map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n", "has-kiln": strings.TrimPrefix(hasKiln, "#!/bin/sh\n"), "has-scanner": "echo no scanner here\nexit 1\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	tag := func(add, remove []string) {
		t.Helper()
		_, err := a.Tag([]string{"sto_2"}, add, remove, "", engine.Client("ann", "ann"))
		hosttest.Must(t, err)
	}
	hosttest.Must(t, a.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Tags: []string{"needs:kiln"}}, hosttest.Ann))
	a.RaiseAt("sto_2")
	a.Until("the second story is worked on", a.Started("sto_2"))
	tag([]string{"needs:scanner"}, nil)
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	a.BlockedFor("kiln", "sto_1")
	a.Waits("sto_1", "no machine can do it: sto_1 needs the word kiln: ", "m1: it has not got it: ", "m2: it has not got it: ", "no kiln here")
	a.BlockedFor("scanner", "sto_2")
	if starts := a.Did("sto_1", engine.OpStarted); len(starts) != 0 || len(a.OpenTroubles()) != 2 {
		t.Errorf("without a machine for it %+v began, and the open ones are %+v", starts, a.OpenTroubles())
	}
	it, err := a.Item("sto_2")
	if hosttest.Must(t, err); it.Step != "second" || len(a.Did("sto_2", engine.OpStarted)) != 1 {
		t.Errorf("the story is at %s, and this began: %+v", it.Step, a.Did("sto_2", engine.OpStarted))
	}

	b.HasKiln(true)
	tag(nil, []string{"needs:scanner"})
	a.Until("status names the word at the second machine", func() bool {
		now, err := a.Status(t.Context())
		hosttest.Must(t, err)
		return len(now.Joined.Offers) == 1 && slices.Equal(now.Joined.Offers[2], []string{"kiln"})
	})
	a.Until("both stories end and no blocker is left", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") && len(a.OpenTroubles()) == 0 })
	for _, start := range a.Did("sto_1", engine.OpStarted) {
		if start.Worker != "host 2" {
			t.Errorf("%s %s ran at %s, which does not offer the word", start.Step, start.Gate, start.Worker)
		}
	}
	if moved := a.Did("sto_2", engine.OpMoved); len(moved) != 2 {
		t.Errorf("without the tag it did not go on from where it was: %+v", moved)
	}
}

func askedForWords(t *testing.T, name string) (m *hosttest.Member, id string, items []string, looks func() []engine.Trouble) {
	t.Helper()
	w := newAsked(t)
	w.Able.Looked = true
	id, items = "sto_1", []string{"sto_1"}
	tags := []string{"needs:kiln"}
	if name == "a task that carries a story" {
		w.Tagged("sto_1", tags...)
		w.Tagged("sto_2")
		w.CarriedBy("tsk_1", "sto_1", "sto_2")
		id, items = "tsk_1", []string{"sto_1", "tsk_1"}
	} else {
		w.Tagged("sto_1", tags...)
	}
	w.ComesTo(id, engine.KindCheck, "asked")
	w.LacksWords(hosttest.Kiln, hosttest.Scanner)
	return &hosttest.Member{Trial: w, Stop: func() {}}, id, items, func() []engine.Trouble {
		t.Helper()
		w.Troubles.Last = time.Time{}
		hosttest.Must(t, w.NoteTroubles(t.Context(), w.Role.Known()))
		return w.OpenTroubles()
	}
}

func TestAGateThatAskedIsHeldAsSoonAsItsWordIsGone(t *testing.T) {
	testutil.Beside(t)
	for _, name := range []string{"a story", "a task that carries a story"} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			m, id, items, looks := askedForWords(t, name)
			m.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(hosttest.Kiln)})
			look := m.ComesTo(id, engine.KindCheck, "asked")
			m.GoesAs("while a machine offers it a look", look, "host 2", "")
			if open := looks(); len(open) != 0 {
				t.Fatalf("while a machine offers it the open ones are %+v", open)
			}
			m.JoinedBy(map[string]factory.Offer{"attic": wordsOffered()})
			hosttest.Must(t, m.SetJoined(func(*factory.Membership) *factory.Membership {
				return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: m.Role.Known()}
			}))
			if open := looks(); len(open) != 1 || open[0].Kind != engine.KindBlocker || !slices.Equal(open[0].Items, items) || !strings.Contains(open[0].Title, "the word kiln") || !m.Rest(items) {
				t.Errorf("once the word is gone the open ones are %+v", open)
			}
			m.GoesAs("once the word is gone a look", look, "", factory.Nobody+"sto_1 needs the word kiln: ")
			m.Waits(id, "nobody looks for it: "+factory.Nobody+"sto_1 needs the word kiln: ")
		})
	}
}

func TestABlockerOfAWordStaysWhileANewMachineHasNotSaidWhatItOffers(t *testing.T) {
	testutil.Beside(t)
	for _, name := range []string{"a story", "a task that carries a story"} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			m, _, items, looks := askedForWords(t, name)
			m.JoinedBy(map[string]factory.Offer{"attic": wordsOffered()})
			first := looks()
			if len(first) != 1 {
				t.Fatalf("the open ones are %+v", first)
			}
			for what, barn := range map[string]factory.Offer{"has not said yet": {Items: 9}, "lacks it": wordsOffered(hosttest.Scanner)} {
				m.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(), "barn": barn})
				if open := looks(); len(open) != 1 || open[0].ID != first[0].ID || !slices.Equal(open[0].Items, items) || !m.Rest(items) {
					t.Errorf("while a new machine %s the open ones are %+v", what, open)
				}
			}
			m.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(), "barn": wordsOffered(hosttest.Kiln)})
			if open := looks(); len(open) != 0 {
				t.Errorf("once the new machine offers it the open ones are %+v", open)
			}
		})
	}
}

func TestAStoryWhoseWordNoMachineOffersWaitsForNoAgent(t *testing.T) {
	testutil.Beside(t)
	hosttest.RunsAs(t, "tired-for-words", `cat > /dev/null
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'
exit 1
`)
	m := hosttest.Alone(t, withWords(map[string]string{"workflows/small.toml": strings.Replace(hosttest.Works, "skill", "agent_wait = \"1h\"\nskill", 1), "skills/do.md": "Do it.\n",
		factory.AgentsFile: strings.Replace(hosttest.Coder, "model = \"coder\"", "model = \"tired-for-words\"", 1) + "again = \"1h\"\n"}))
	m.ServeNow()
	m.RaiseAt("sto_plain")
	m.Waits("sto_plain", "agent coder is at its limit until ")
	hosttest.Must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Tags: []string{"needs:kiln"}}, hosttest.Ann))
	hosttest.Must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Tags: []string{"needs:lamp"}}, hosttest.Ann))
	m.Waits("sto_1", "no machine can do it: sto_1 needs the word kiln: this machine: it has not got it: no kiln here")
	m.Waits("sto_2", "no machine can do it: sto_2 needs the word lamp, and offers.scripts names no script for it")
	m.BlockedFor("kiln", "sto_1")
	m.BlockedFor("lamp", "sto_2")
	if it, err := m.Item("sto_1"); err != nil || len(it.Waiting) != 0 {
		t.Errorf("it waits for an agent: %+v, %v", it.Waiting, err)
	}
	m.HasKiln(true)
	m.Waits("sto_1", "agent coder is at its limit until ")
}

func TestAWordThatCannotBeHadIsNamedAtOnce(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[parallel]\nlimit = 1\n[machine]\n")
	w.Put(withWords(map[string]string{factory.MachinesFile: "max_stories = 9\n", "workflows/roles.toml": "[can_run.roles]\norchestrator = []\nsmith = [\"small\"]\n"}))
	w.Tagged("sto_1", "needs:kiln")
	w.Tagged("sto_lamp", "needs:lamp")
	w.LacksWords(hosttest.Kiln, hosttest.Scanner)
	step := func(id string) engine.Action { return w.ComesTo(id, engine.KindCommand, "") }
	with := func(o factory.Offer, roles ...string) map[string]factory.Offer {
		o.CanRun = roles
		return map[string]factory.Offer{"attic": o}
	}
	w.JoinedBy(with(factory.Offer{Items: 9}))
	if _, why, _ := w.Assign(t.Context(), step("sto_1")); strings.HasPrefix(why, factory.Nobody) || !strings.Contains(why, "it has not said that it has the word kiln") {
		t.Errorf("before the other machine has said what it offers: %s", why)
	}
	const lacks = factory.Nobody + "sto_1 needs the word kiln: m1: it has not got it: it is not here; m2: it has not got it: it is not there"
	const unknown = factory.Nobody + "sto_lamp needs the word lamp, and offers.scripts names no script for it"
	named := func(when string) {
		t.Helper()
		w.GoesAs(when, step("sto_1"), "", lacks)
		w.GoesAs(when+" one without a script", step("sto_lamp"), "", unknown)
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.Role.Known()}
		}))
		m := &hosttest.Member{Trial: w}
		m.Waits("sto_1", factory.Nobody+"sto_1 needs the word kiln: ", "m2: it has not got it: it is not there")
		m.Waits("sto_lamp", unknown)
	}
	w.JoinedBy(with(wordsOffered()))
	named("beside a machine that lacks it")
	w.Begun.CanRun = []string{"orchestrator"}
	w.JoinedBy(with(wordsOffered(), "orchestrator"))
	named("where no machine can run the workflow")
	w.Begun.CanRun = nil
	w.JoinedBy(with(wordsOffered()))
	w.Tagged("sto_busy")
	w.Begin("sto_busy", factory.Worker)
	named("while the factory runs as many as it may")
}

func TestAWordWhoseScriptIsNotThereIsRefused(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "offers.toml"), "[offers]\ntag = \"needs\"\nscripts = { kiln = \"has-kiln\" }\n")
	refused := func(want string) {
		t.Helper()
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, want)
	}
	refused(`offers.toml: offers.scripts.kiln names script "has-kiln", and scripts/ does not hold it`)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "has-kiln"), hasKiln)
	refused(`offers.toml: offers.scripts.kiln names script "has-kiln", which is not executable`)
}

const plainOnPrime = "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nprime = true\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAStepOfThePrimeWaitsUntilThePrimeOffersItsWords(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(withWords(map[string]string{
		"workflows/small.toml": strings.NewReplacer("\"plain\"", "\"small\"", "prime = true\n", "prime = true\nprime_offers = [\"kiln\", \"scanner\"]\nneeds = [\"before\"]\ngates = [\"after\"]\n").Replace(plainOnPrime),
		"workflows/plain.toml": plainOnPrime,
		"workflows/any.toml":   strings.NewReplacer("\"plain\"", "\"any\"", "prime = true\n", "").Replace(plainOnPrime),
		"workflows/rules.toml": "[gates.before]\ncommand = \"small\"\n[gates.after]\ncommand = \"small\"\n" + hosttest.OnlyRule,
		factory.MachinesFile:   "max_stories = 9\n",
	}))
	w.Able.Items, w.Able.Looked = 5, true
	w.Tagged("sto_1")
	begun := engine.Revision{ID: hosttest.Git(t, w.Child, "rev-parse", "HEAD")}
	for _, workflow := range []string{"plain", "any"} {
		id := "sto_" + workflow
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow, Revision: begun}, hosttest.Ann))
		w.Pushes(id, begun.ID)
	}
	beside := func(words ...string) {
		t.Helper()
		w.JoinedBy(map[string]factory.Offer{"attic": wordsOffered(words...)})
	}
	troubles := func() []engine.Trouble {
		t.Helper()
		w.Troubles.Last = time.Time{}
		hosttest.Must(t, w.NoteTroubles(t.Context(), w.Role.Known()))
		return w.OpenTroubles()
	}
	held := func(what string, a engine.Action) {
		t.Helper()
		beside(hosttest.Kiln, hosttest.Scanner)
		delete(w.Able.Found, hosttest.Kiln)
		delete(w.Able.Found, hosttest.Scanner)
		if who, why, _ := w.Assign(t.Context(), a); who != "" || strings.HasPrefix(why, factory.Nobody) || !strings.Contains(why, "m1: it has not said that it has the word kiln") {
			t.Errorf("before the prime has said what it offers %s goes to %q: %s", what, who, why)
		}
		if open := troubles(); len(open) != 0 {
			t.Errorf("before the prime has said what it offers the open ones are %+v", open)
		}
		w.LacksWords(hosttest.Kiln, hosttest.Scanner)
		w.GoesAs(what, a, "", factory.Nobody+"sto_1 needs the word kiln on the prime: m1: it has not got the word kiln: it is not here; and sto_1 needs the word scanner on the prime: m1: ")
		if open := troubles(); len(open) != 2 || open[0].Kind != engine.KindBlocker || !slices.Equal(open[0].Items, []string{"sto_1"}) || !slices.Equal(open[1].Items, []string{"sto_1"}) || !w.Rest([]string{"sto_1"}) {
			t.Errorf("while the prime lacks both words the open ones are %+v", open)
		}
		w.GoesAs("a step of the prime without the key", w.ComesTo("sto_plain", engine.KindCommand, ""), "host 1", "")
		w.GoesAs("a step for any machine", w.ComesTo("sto_any", engine.KindCommand, ""), "host 2", "")
		w.LacksWords(hosttest.Scanner)
		w.GoesAs(what+" with one word of two", a, "", factory.Nobody+"sto_1 needs the word scanner on the prime: ")
		w.Role.Know(nil)
		w.GoesAs(what+" on a machine that is alone", a, "", factory.Nobody+"sto_1 needs the word scanner on the prime: this machine: ")
		w.LacksWords()
		beside()
		if open := troubles(); len(open) != 0 || w.Rest([]string{"sto_1"}) {
			t.Errorf("once the prime offers both words the open ones are %+v", open)
		}
	}
	before := w.ComesTo("sto_1", engine.KindCommand, "before")
	held("a gate of needs", before)
	w.GoesAs("a gate of needs once the prime offers both", before, "host 2", "")
	work := w.ComesTo("sto_1", engine.KindCommand, "")
	held("the work", work)
	w.GoesAs("the work once the prime offers both", work, "host 1", "")
	after := w.ComesTo("sto_1", engine.KindCommand, "after")
	w.LacksWords(hosttest.Kiln, hosttest.Scanner)
	if who, why, _ := w.Assign(t.Context(), after); who == "" {
		t.Errorf("a gate of gates waits for the words: %s", why)
	}
}

func TestAnAgentOfThePrimeStartsOnceItsMachineOffersTheWords(t *testing.T) {
	testutil.Beside(t)
	hosttest.RunsAs(t, "at-the-kiln", `cat > /dev/null
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
	m := hosttest.Alone(t, withWords(map[string]string{
		"workflows/small.toml": strings.Replace(hosttest.Works, "skill", "prime = true\nprime_offers = [\"kiln\"]\nskill", 1),
		"workflows/plain.toml": plainOnPrime,
		"skills/do.md":         "Do it.\n",
		factory.AgentsFile:     strings.Replace(hosttest.Coder, "model = \"coder\"", "model = \"at-the-kiln\"", 1),
	}))
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Waits("sto_1", factory.Nobody+"sto_1 needs the word kiln on the prime: this machine: it has not got the word kiln: no kiln here")
	m.BlockedFor("kiln", "sto_1")
	m.RaiseAs("sto_plain", "child", "plain")
	m.Until("a story without the word ends", func() bool { return m.Ended("sto_plain") })
	if began := m.Did("sto_1", engine.OpStarted); len(began) != 0 || m.Stands("sto_1") != "first" {
		t.Errorf("without the word it is at %s, and this began: %+v", m.Stands("sto_1"), began)
	}
	m.HasKiln(true)
	m.Until("the story ends and no blocker is left", func() bool { return m.Ended("sto_1") && len(m.OpenTroubles()) == 0 })
}

func TestAStepWaitsWhileAPrimeWithoutItsWordLeadsAndGoesOnWithTheNext(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\nprime = true\nprime_offers = [\"kiln\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"plain.toml": plainOnPrime, "rules.toml": hosttest.OnlyRule, "offers.toml": wordTable,
	}, map[string]string{"has-kiln": strings.TrimPrefix(hasKiln, "#!/bin/sh\n"), "has-scanner": "exit 1\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.HasKiln(true)
	a.SentAll()
	a.Stop()
	leads := func() bool {
		prime, found := cloud.PrimeOf(b.Role.Known())
		return found && prime.This
	}
	b.Says("this machine is prime under number")
	b.RaiseAt("sto_1")
	const lacks = factory.Nobody + "sto_1 needs the word kiln on the prime: m2: it has not got the word kiln: no kiln here"
	b.Waits("sto_1", lacks)
	b.BlockedFor("kiln", "sto_1")
	b.RaiseAs("sto_2", "child", "plain")
	b.Until("a story without the word ends", func() bool { return b.Ended("sto_2") })
	if b.Starts("sto_1", "second") != 0 || b.Stands("sto_1") != "second" || !leads() {
		t.Errorf("without the word it is at %s, and this began: %+v", b.Stands("sto_1"), b.Did("sto_1", engine.OpStarted))
	}
	b.SentAll()
	a.ServeNow()
	b.Until("the first machine is back and offers the word", func() bool {
		return slices.ContainsFunc(b.Role.Known(), func(h cloud.Host) bool {
			o, _ := factory.Offered(h)
			return !h.This && h.Serves && slices.Contains(o.Has, hosttest.Kiln)
		})
	})
	a.Waits("sto_1", lacks)
	if b.Starts("sto_1", "second") != 0 {
		t.Error("the step began on a machine that does not lead")
	}
	hosttest.Must(t, b.Moves("machine 1", time.Minute))
	a.Until("the story ends and no blocker is left", func() bool { return a.Ended("sto_1") && len(a.OpenTroubles()) == 0 })
	for _, start := range a.Did("sto_1", engine.OpStarted) {
		if start.Step == "second" && start.Worker != "host 1" {
			t.Errorf("the step ran at %s", start.Worker)
		}
	}
	if n := a.Starts("sto_1", "second"); n != 1 {
		t.Errorf("the step was started %d times", n)
	}
}
