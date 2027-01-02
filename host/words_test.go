package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	wordTable = "[offers]\ntag = \"needs\"\n[offers.scripts]\nkiln = \"has-kiln\"\nscanner = \"has-scanner\"\n"
	hasKiln   = "#!/bin/sh\ntest -e ../kiln || { echo no kiln here; exit 1; }\n"
	noScanner = "#!/bin/sh\necho no scanner here\nexit 1\n"

	wordFlow = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"asked\"]\npass = \"ready\"\n[steps.ready]\nqueue = \"train\"\npass = \"last\"\n[steps.last]\nend = true\n"
	wordTask = "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\ngates = [\"asked\"]\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n"
	wordRule = "[gates.asked]\nask = \"small\"\nanswer = \"small\"\nevery = \"1h\"\nlimit = \"2h\"\n[queues.train]\nworkflow = \"train\"\nstart = \"auto\"\nmin = 2\n" + onlyRule
)

var kiln, scanner = needOfWord("kiln"), needOfWord("scanner")

func withWords(more map[string]string) map[string]string {
	files := map[string]string{"scripts/has-kiln": hasKiln, "scripts/has-scanner": noScanner, "workflows/offers.toml": wordTable}
	for name, text := range more {
		files[name] = text
	}
	return files
}

func (w *trial) hasKiln(is bool) {
	w.t.Helper()
	at := filepath.Join(filepath.Dir(w.Root), "kiln")
	if is {
		write(w.t, at, "")
	} else {
		must(w.t, os.Remove(at))
	}
	w.able.ages(kiln)
}

func (w *trial) lacksWords(words ...string) {
	for _, need := range []string{kiln, scanner} {
		if slices.Contains(words, need) {
			w.able.found[need] = finding{fault: "it is not here", until: time.Now().Add(time.Hour)}
		} else {
			w.holdsAll(need)
		}
	}
	must(w.t, w.noteWords())
}

func wordsOffered(words ...string) offer {
	o := offer{Items: 9, Lacks: map[string]string{}}
	for _, need := range []string{kiln, scanner} {
		if slices.Contains(words, need) {
			o.Has = append(o.Has, need)
		} else {
			o.Lacks[need] = "it is not there"
		}
	}
	return o
}

func newAsked(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	w.put(withWords(map[string]string{"workflows/small.toml": wordFlow, "workflows/train.toml": wordTask, "workflows/rules.toml": wordRule, machinesFile: "max_stories = 9\n"}))
	w.able.items = 9
	return w
}

func (w *trial) tagged(id string, tags ...string) {
	w.t.Helper()
	r := engine.Revision{ID: git(w.t, w.child, "rev-parse", "HEAD")}
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Tags: tags, Revision: r}, ann))
	w.pushes(id, r.ID)
}

func (w *trial) comesTo(id string, kind engine.Kind, gate string) engine.Action {
	w.t.Helper()
	for {
		due, err := w.Book.Due()
		must(w.t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		if i < 0 {
			w.t.Fatalf("nothing of %s is due: %+v", id, due)
		}
		a := due[i]
		if a.Kind == kind && a.Gate == gate {
			return a
		}
		must(w.t, w.Book.Do(a, satelle, worker))
		if a.Works() {
			must(w.t, w.Book.Finish(a.Answer(engine.Passed, ""), satelle))
		}
	}
}

func (w *trial) answered(id string) {
	w.t.Helper()
	must(w.t, w.Book.Finish(w.comesTo(id, engine.KindCheck, "asked").Answer(engine.Passed, ""), satelle))
	w.comesTo(id, engine.KindWait, "")
}

func (w *trial) carriedBy(task string, stories ...string) {
	w.t.Helper()
	for _, id := range stories {
		w.answered(id)
	}
	due, err := w.Book.Due()
	must(w.t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Kind == engine.KindTask })
	if i < 0 {
		w.t.Fatalf("no task is due: %+v", due)
	}
	due[i].Item = task
	must(w.t, w.Book.Do(due[i], satelle, ""))
	r := engine.Revision{ID: git(w.t, w.child, "rev-parse", "HEAD")}
	must(w.t, w.Book.Revise(task, r, satelle))
	w.pushes(task, r.ID)
}

func TestAMachineOffersAWordWhileItsScriptPasses(t *testing.T) {
	t.Parallel()
	for name, hosts := range map[string][]cloud.Host{
		"it is alone":  nil,
		"it is prime":  {{ID: 1, This: true, Prime: true}, {ID: 2}},
		"it stands by": {{ID: 1, This: true}, {ID: 2, Prime: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := alone(t, withWords(nil))
			m.remote("")
			m.published()
			m.role.know(hosts)
			offers := func(want ...string) {
				t.Helper()
				must(t, m.learn(t.Context()))
				o := m.able.offer(nil)
				if got := wordsOf(o); !slices.Equal(got, want) || !slices.Equal(wordsOf(m.ownWords()), want) || !strings.Contains(o.Lacks[scanner], "no scanner here") {
					t.Errorf("it offers %q and not %q, and lacks %v", got, want, o.Lacks)
				}
				if c := m.checkNow(); c.State != cloud.CheckPassed || slices.ContainsFunc(c.Parts, func(p cloud.Part) bool { return isWord(p.Name) }) || len(m.Factory.lacking()) != 0 {
					t.Errorf("a word that is not offered fails its check: %+v, %+v", c, m.Factory.lacking())
				}
			}
			offers()
			m.hasKiln(true)
			offers("kiln")
			m.hasKiln(false)
			offers()
		})
	}
}

func TestWorkGoesOnlyToAMachineThatOffersTheWordsOfItsStories(t *testing.T) {
	t.Parallel()
	goes := func(w *trial, what string, a engine.Action, words ...string) {
		t.Helper()
		w.lacksWords(kiln, scanner)
		if len(words) == 0 {
			w.joinedBy(map[string]offer{"attic": wordsOffered()})
			if who, why, _ := w.assign(t.Context(), a); who == "" {
				t.Errorf("%s without a word goes nowhere: %s", what, why)
			}
			return
		}
		w.joinedBy(map[string]offer{"attic": wordsOffered(), "barn": wordsOffered(words...)})
		w.goes(what, a, "host 3", "")
		w.joinedBy(map[string]offer{"attic": wordsOffered(), "barn": wordsOffered()})
		w.goes(what+" with no machine for it", a, "", nobody)
		if len(words) == 2 {
			w.joinedBy(map[string]offer{"attic": wordsOffered(words[0]), "barn": wordsOffered(words[1])})
			w.goes(what+" with a machine for each word", a, "", nobody+"m1: it has not got "+words[0])
			if at, ok := w.Factory.tried.Load(pieceOf(a)); !ok || !at.(tried).nowhere || len(at.(tried).missing) != 0 {
				t.Errorf("%s with a machine for each word is marked as %+v", what, at)
			}
		}
		prime := a
		prime.Prime = true
		w.goes(what+" that only the prime does", prime, "host 1", "")
	}
	each := func(w *trial, id string, words ...string) {
		t.Helper()
		goes(w, "a step of "+id, w.comesTo(id, engine.KindCommand, ""), words...)
		goes(w, "a gate of "+id, w.comesTo(id, engine.KindAsk, "asked"), words...)
		look := w.comesTo(id, engine.KindCheck, "asked")
		if len(look.Carries) != 0 {
			t.Fatalf("the look for an answer names what is carried: %+v", look)
		}
		goes(w, "a look for an answer of "+id, look, words...)
	}
	w := newAsked(t)
	w.tagged("sto_kiln", "needs:kiln", "area:web")
	w.tagged("sto_scanner", "needs:scanner")
	w.tagged("sto_both", "needs:scanner", "needs:kiln")
	w.tagged("sto_plain", "area:web")
	each(w, "sto_kiln", kiln)
	each(w, "sto_both", kiln, scanner)
	each(w, "sto_plain")
	w.carriedBy("tsk_1", "sto_kiln", "sto_scanner")
	each(w, "tsk_1", kiln, scanner)

	must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository", Tags: []string{"needs:kiln"}}, ann))
	w.joinedBy(map[string]offer{"attic": wordsOffered(kiln)})
	w.goes("a step without a repository", w.comesTo("sto_bare", engine.KindCommand, ""), "host 1", "")
}

func (m *member) word(name string) (found engine.Trouble) {
	for _, t := range m.openTroubles() {
		if strings.HasPrefix(t.Title, needOfWord(name)) {
			found = t
		}
	}
	return found
}

func (m *member) blockedFor(name string, items ...string) {
	m.t.Helper()
	m.until("one blocker names the word "+name+" and the stories", func() bool {
		found := m.word(name)
		return found.Kind == engine.KindBlocker && found.For == engine.ForOrchestrator && slices.Equal(found.Items, items)
	})
}

func TestAStoryWaitsWhereItIsUntilAMachineOffersItsWord(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen, "offers.toml": wordTable},
			map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n", "has-kiln": strings.TrimPrefix(hasKiln, "#!/bin/sh\n"), "has-scanner": "echo no scanner here\nexit 1\n"})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		tag := func(add, remove []string) {
			t.Helper()
			_, err := a.Tag([]string{"sto_2"}, add, remove, "", engine.Client("ann", "ann"))
			must(t, err)
		}
		must(t, a.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Tags: []string{"needs:kiln"}}, ann))
		a.raise("sto_2")
		a.until("the second story is worked on", a.started("sto_2"))
		tag([]string{"needs:scanner"}, nil)
		for _, id := range []string{"sto_1", "sto_2"} {
			write(t, filepath.Join(fl.stage, "open-"+id), "")
		}
		a.blockedFor("kiln", "sto_1")
		a.waits("sto_1", "no machine can do it: sto_1 needs the word kiln: ", "m1: it has not got it: ", "m2: it has not got it: ", "no kiln here")
		a.blockedFor("scanner", "sto_2")
		if starts := a.did("sto_1", engine.OpStarted); len(starts) != 0 || len(a.openTroubles()) != 2 {
			t.Errorf("without a machine for it %+v began, and the open ones are %+v", starts, a.openTroubles())
		}
		it, err := a.item("sto_2")
		if must(t, err); it.Step != "second" || len(a.did("sto_2", engine.OpStarted)) != 1 {
			t.Errorf("the story is at %s, and this began: %+v", it.Step, a.did("sto_2", engine.OpStarted))
		}

		b.hasKiln(true)
		tag(nil, []string{"needs:scanner"})
		a.until("status names the word at the second machine", func() bool {
			now, err := a.Status(t.Context())
			must(t, err)
			return len(now.Joined.Offers) == 1 && slices.Equal(now.Joined.Offers[2], []string{"kiln"})
		})
		a.until("both stories end and no blocker is left", func() bool { return a.ended("sto_1") && a.ended("sto_2") && len(a.openTroubles()) == 0 })
		for _, start := range a.did("sto_1", engine.OpStarted) {
			if start.Worker != "host 2" {
				t.Errorf("%s %s ran at %s, which does not offer the word", start.Step, start.Gate, start.Worker)
			}
		}
		if moved := a.did("sto_2", engine.OpMoved); len(moved) != 2 {
			t.Errorf("without the tag it did not go on from where it was: %+v", moved)
		}
	})
}

func askedForWords(t *testing.T, name string) (m *member, id string, items []string, looks func() []engine.Trouble) {
	t.Helper()
	w := newAsked(t)
	w.able.looked = true
	id, items = "sto_1", []string{"sto_1"}
	tags := []string{"needs:kiln"}
	if name == "a task that carries a story" {
		w.tagged("sto_1", tags...)
		w.tagged("sto_2")
		w.carriedBy("tsk_1", "sto_1", "sto_2")
		id, items = "tsk_1", []string{"sto_1", "tsk_1"}
	} else {
		w.tagged("sto_1", tags...)
	}
	w.comesTo(id, engine.KindCheck, "asked")
	w.lacksWords(kiln, scanner)
	return &member{trial: w, stop: func() {}}, id, items, func() []engine.Trouble {
		t.Helper()
		w.troubles.last = time.Time{}
		must(t, w.noteTroubles(t.Context(), w.role.known()))
		return w.openTroubles()
	}
}

func (w *trial) rest(items []string) bool {
	return !slices.ContainsFunc(items, func(id string) bool {
		it, err := w.item(id)
		return err != nil || !it.Rests
	})
}

func TestAGateThatAskedIsHeldAsSoonAsItsWordIsGone(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a story", "a task that carries a story"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				m, id, items, looks := askedForWords(t, name)
				m.joinedBy(map[string]offer{"attic": wordsOffered(kiln)})
				look := m.comesTo(id, engine.KindCheck, "asked")
				m.goes("while a machine offers it a look", look, "host 2", "")
				if open := looks(); len(open) != 0 {
					t.Fatalf("while a machine offers it the open ones are %+v", open)
				}
				m.joinedBy(map[string]offer{"attic": wordsOffered()})
				must(t, m.setJoined(func(*joined) *joined {
					return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: m.role.known()}
				}))
				if open := looks(); len(open) != 1 || open[0].Kind != engine.KindBlocker || !slices.Equal(open[0].Items, items) || !strings.Contains(open[0].Title, "the word kiln") || !m.rest(items) {
					t.Errorf("once the word is gone the open ones are %+v", open)
				}
				m.goes("once the word is gone a look", look, "", nobody+"sto_1 needs the word kiln: ")
				m.waits(id, "nobody looks for it: "+nobody+"sto_1 needs the word kiln: ")
			})
		})
	}
}

func TestABlockerOfAWordStaysWhileANewMachineHasNotSaidWhatItOffers(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a story", "a task that carries a story"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, _, items, looks := askedForWords(t, name)
			m.joinedBy(map[string]offer{"attic": wordsOffered()})
			first := looks()
			if len(first) != 1 {
				t.Fatalf("the open ones are %+v", first)
			}
			for what, barn := range map[string]offer{"has not said yet": {Items: 9}, "lacks it": wordsOffered(scanner)} {
				m.joinedBy(map[string]offer{"attic": wordsOffered(), "barn": barn})
				if open := looks(); len(open) != 1 || open[0].ID != first[0].ID || !slices.Equal(open[0].Items, items) || !m.rest(items) {
					t.Errorf("while a new machine %s the open ones are %+v", what, open)
				}
			}
			m.joinedBy(map[string]offer{"attic": wordsOffered(), "barn": wordsOffered(kiln)})
			if open := looks(); len(open) != 0 {
				t.Errorf("once the new machine offers it the open ones are %+v", open)
			}
		})
	}
}

func TestAStoryWhoseWordNoMachineOffersWaitsForNoAgent(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		runsAs(t, "tired-for-words", `cat > /dev/null
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'
exit 1
`)
		m := alone(t, withWords(map[string]string{"workflows/small.toml": strings.Replace(works, "skill", "agent_wait = \"1h\"\nskill", 1), "skills/do.md": "Do it.\n",
			agentsFile: strings.Replace(coder, "model = \"coder\"", "model = \"tired-for-words\"", 1) + "again = \"1h\"\n"}))
		m.serve()
		m.raise("sto_plain")
		m.waits("sto_plain", "agent coder is at its limit until ")
		must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Tags: []string{"needs:kiln"}}, ann))
		must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Tags: []string{"needs:lamp"}}, ann))
		m.waits("sto_1", "no machine can do it: sto_1 needs the word kiln: this machine: it has not got it: no kiln here")
		m.waits("sto_2", "no machine can do it: sto_2 needs the word lamp, and offers.scripts names no script for it")
		m.blockedFor("kiln", "sto_1")
		m.blockedFor("lamp", "sto_2")
		if it, err := m.item("sto_1"); err != nil || len(it.Waiting) != 0 {
			t.Errorf("it waits for an agent: %+v, %v", it.Waiting, err)
		}
		m.hasKiln(true)
		m.waits("sto_1", "agent coder is at its limit until ")
	})
}

func TestAWordThatCannotBeHadIsNamedAtOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newSmall(t)
		w.edit(configFile, "[machine]\n", "[parallel]\nlimit = 1\n[machine]\n")
		w.put(withWords(map[string]string{machinesFile: "max_stories = 9\n", "workflows/roles.toml": "[can_run.roles]\norchestrator = []\nsmith = [\"small\"]\n"}))
		w.tagged("sto_1", "needs:kiln")
		w.tagged("sto_lamp", "needs:lamp")
		w.lacksWords(kiln, scanner)
		step := func(id string) engine.Action { return w.comesTo(id, engine.KindCommand, "") }
		with := func(o offer, roles ...string) map[string]offer {
			o.CanRun = roles
			return map[string]offer{"attic": o}
		}
		w.joinedBy(with(offer{Items: 9}))
		if _, why, _ := w.assign(t.Context(), step("sto_1")); strings.HasPrefix(why, nobody) || !strings.Contains(why, "it has not said that it has the word kiln") {
			t.Errorf("before the other machine has said what it offers: %s", why)
		}
		const lacks = nobody + "sto_1 needs the word kiln: m1: it has not got it: it is not here; m2: it has not got it: it is not there"
		const unknown = nobody + "sto_lamp needs the word lamp, and offers.scripts names no script for it"
		named := func(when string) {
			t.Helper()
			w.goes(when, step("sto_1"), "", lacks)
			w.goes(when+" one without a script", step("sto_lamp"), "", unknown)
			must(t, w.setJoined(func(*joined) *joined {
				return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.role.known()}
			}))
			m := &member{trial: w}
			m.waits("sto_1", nobody+"sto_1 needs the word kiln: ", "m2: it has not got it: it is not there")
			m.waits("sto_lamp", unknown)
		}
		w.joinedBy(with(wordsOffered()))
		named("beside a machine that lacks it")
		w.begun.CanRun = []string{"orchestrator"}
		w.joinedBy(with(wordsOffered(), "orchestrator"))
		named("where no machine can run the workflow")
		w.begun.CanRun = nil
		w.joinedBy(with(wordsOffered()))
		w.tagged("sto_busy")
		w.begin("sto_busy", worker)
		named("while the factory runs as many as it may")
	})
}

func TestAWordWhoseScriptIsNotThereIsRefused(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	write(t, filepath.Join(w.Root, folder, "workflows", "offers.toml"), "[offers]\ntag = \"needs\"\nscripts = { kiln = \"has-kiln\" }\n")
	refused := func(want string) {
		t.Helper()
		_, err := Check(w.Root)
		holds(t, err, want)
	}
	refused(`offers.toml: offers.scripts.kiln names script "has-kiln", and scripts/ does not hold it`)
	write(t, filepath.Join(w.Root, folder, "scripts", "has-kiln"), hasKiln)
	refused(`offers.toml: offers.scripts.kiln names script "has-kiln", which is not executable`)
}

const plainOnPrime = "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nprime = true\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAStepOfThePrimeWaitsUntilThePrimeOffersItsWords(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(withWords(map[string]string{
		"workflows/small.toml": strings.NewReplacer("\"plain\"", "\"small\"", "prime = true\n", "prime = true\nprime_offers = [\"kiln\", \"scanner\"]\nneeds = [\"before\"]\ngates = [\"after\"]\n").Replace(plainOnPrime),
		"workflows/plain.toml": plainOnPrime,
		"workflows/any.toml":   strings.NewReplacer("\"plain\"", "\"any\"", "prime = true\n", "").Replace(plainOnPrime),
		"workflows/rules.toml": "[gates.before]\ncommand = \"small\"\n[gates.after]\ncommand = \"small\"\n" + onlyRule,
		machinesFile:           "max_stories = 9\n",
	}))
	w.able.items, w.able.looked = 5, true
	w.tagged("sto_1")
	begun := engine.Revision{ID: git(t, w.child, "rev-parse", "HEAD")}
	for _, workflow := range []string{"plain", "any"} {
		id := "sto_" + workflow
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow, Revision: begun}, ann))
		w.pushes(id, begun.ID)
	}
	beside := func(words ...string) {
		t.Helper()
		w.joinedBy(map[string]offer{"attic": wordsOffered(words...)})
	}
	troubles := func() []engine.Trouble {
		t.Helper()
		w.troubles.last = time.Time{}
		must(t, w.noteTroubles(t.Context(), w.role.known()))
		return w.openTroubles()
	}
	held := func(what string, a engine.Action) {
		t.Helper()
		beside(kiln, scanner)
		delete(w.able.found, kiln)
		delete(w.able.found, scanner)
		if who, why, _ := w.assign(t.Context(), a); who != "" || strings.HasPrefix(why, nobody) || !strings.Contains(why, "m1: it has not said that it has the word kiln") {
			t.Errorf("before the prime has said what it offers %s goes to %q: %s", what, who, why)
		}
		if open := troubles(); len(open) != 0 {
			t.Errorf("before the prime has said what it offers the open ones are %+v", open)
		}
		w.lacksWords(kiln, scanner)
		w.goes(what, a, "", nobody+"sto_1 needs the word kiln on the prime: m1: it has not got the word kiln: it is not here; and sto_1 needs the word scanner on the prime: m1: ")
		if open := troubles(); len(open) != 2 || open[0].Kind != engine.KindBlocker || !slices.Equal(open[0].Items, []string{"sto_1"}) || !slices.Equal(open[1].Items, []string{"sto_1"}) || !w.rest([]string{"sto_1"}) {
			t.Errorf("while the prime lacks both words the open ones are %+v", open)
		}
		w.goes("a step of the prime without the key", w.comesTo("sto_plain", engine.KindCommand, ""), "host 1", "")
		w.goes("a step for any machine", w.comesTo("sto_any", engine.KindCommand, ""), "host 2", "")
		w.lacksWords(scanner)
		w.goes(what+" with one word of two", a, "", nobody+"sto_1 needs the word scanner on the prime: ")
		w.role.know(nil)
		w.goes(what+" on a machine that is alone", a, "", nobody+"sto_1 needs the word scanner on the prime: this machine: ")
		w.lacksWords()
		beside()
		if open := troubles(); len(open) != 0 || w.rest([]string{"sto_1"}) {
			t.Errorf("once the prime offers both words the open ones are %+v", open)
		}
	}
	before := w.comesTo("sto_1", engine.KindCommand, "before")
	held("a gate of needs", before)
	w.goes("a gate of needs once the prime offers both", before, "host 2", "")
	work := w.comesTo("sto_1", engine.KindCommand, "")
	held("the work", work)
	w.goes("the work once the prime offers both", work, "host 1", "")
	after := w.comesTo("sto_1", engine.KindCommand, "after")
	w.lacksWords(kiln, scanner)
	if who, why, _ := w.assign(t.Context(), after); who == "" {
		t.Errorf("a gate of gates waits for the words: %s", why)
	}
}

func TestAnAgentOfThePrimeStartsOnceItsMachineOffersTheWords(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		runsAs(t, "at-the-kiln", `cat > /dev/null
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
		m := alone(t, withWords(map[string]string{
			"workflows/small.toml": strings.Replace(works, "skill", "prime = true\nprime_offers = [\"kiln\"]\nskill", 1),
			"workflows/plain.toml": plainOnPrime,
			"skills/do.md":         "Do it.\n",
			agentsFile:             strings.Replace(coder, "model = \"coder\"", "model = \"at-the-kiln\"", 1),
		}))
		m.serve()
		m.raise("sto_1")
		m.waits("sto_1", nobody+"sto_1 needs the word kiln on the prime: this machine: it has not got the word kiln: no kiln here")
		m.blockedFor("kiln", "sto_1")
		m.raiseAs("sto_plain", "child", "plain")
		m.until("a story without the word ends", func() bool { return m.ended("sto_plain") })
		if began := m.did("sto_1", engine.OpStarted); len(began) != 0 || m.stands("sto_1") != "first" {
			t.Errorf("without the word it is at %s, and this began: %+v", m.stands("sto_1"), began)
		}
		m.hasKiln(true)
		m.until("the story ends and no blocker is left", func() bool { return m.ended("sto_1") && len(m.openTroubles()) == 0 })
	})
}

func TestAStepWaitsWhileAPrimeWithoutItsWordLeadsAndGoesOnWithTheNext(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "", map[string]string{
			"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\nprime = true\nprime_offers = [\"kiln\"]\npass = \"last\"\n[steps.last]\nend = true\n",
			"plain.toml": plainOnPrime, "rules.toml": onlyRule, "offers.toml": wordTable,
		}, map[string]string{"has-kiln": strings.TrimPrefix(hasKiln, "#!/bin/sh\n"), "has-scanner": "exit 1\n"})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		a.hasKiln(true)
		a.sentAll()
		a.stop()
		leads := func() bool {
			prime, found := cloud.PrimeOf(b.role.known())
			return found && prime.This
		}
		b.says("this machine is prime under number")
		b.raise("sto_1")
		const lacks = nobody + "sto_1 needs the word kiln on the prime: m2: it has not got the word kiln: no kiln here"
		b.waits("sto_1", lacks)
		b.blockedFor("kiln", "sto_1")
		b.raiseAs("sto_2", "child", "plain")
		b.until("a story without the word ends", func() bool { return b.ended("sto_2") })
		if b.starts("sto_1", "second") != 0 || b.stands("sto_1") != "second" || !leads() {
			t.Errorf("without the word it is at %s, and this began: %+v", b.stands("sto_1"), b.did("sto_1", engine.OpStarted))
		}
		b.sentAll()
		a.serve()
		b.until("the first machine is back and offers the word", func() bool {
			return slices.ContainsFunc(b.role.known(), func(h cloud.Host) bool {
				o, _ := offered(h)
				return !h.This && h.Serves && slices.Contains(o.Has, kiln)
			})
		})
		a.waits("sto_1", lacks)
		if b.starts("sto_1", "second") != 0 {
			t.Error("the step began on a machine that does not lead")
		}
		must(t, b.moves("machine 1", time.Minute))
		a.until("the story ends and no blocker is left", func() bool { return a.ended("sto_1") && len(a.openTroubles()) == 0 })
		for _, start := range a.did("sto_1", engine.OpStarted) {
			if start.Step == "second" && start.Worker != "host 1" {
				t.Errorf("the step ran at %s", start.Worker)
			}
		}
		if n := a.starts("sto_1", "second"); n != 1 {
			t.Errorf("the step was started %d times", n)
		}
	})
}
