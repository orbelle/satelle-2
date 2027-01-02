package placing

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type facts map[Rule]Answer

func (f facts) knows(r Rule, a engine.Action) Answer {
	got := f[r]
	if got.Why == "" {
		got.Agent = a.Agent
	}
	return got
}

type scene struct {
	t       *testing.T
	work    Work
	ofWork  facts
	first   *Machine
	second  *Machine
	ofFirst facts
	of      facts
}

func says(t *testing.T, o offers.Offer) offers.Received {
	t.Helper()
	said, err := offers.Write(o)
	if err != nil {
		t.Fatal(err)
	}
	return said
}

func newScene(t *testing.T, kind engine.Kind, agent string) *scene {
	s := &scene{t: t, ofWork: facts{}, ofFirst: facts{}, of: facts{}}
	s.work = Work{Action: engine.Action{Item: "sto_1", Kind: kind, Agent: agent}, Repository: "child", Knows: s.ofWork.knows}
	machine := func(h cloud.Host, name string, f facts) *Machine {
		return &Machine{Host: h, Name: name, Worker: h.Worker(), Said: true, Offer: offers.Offer{Items: 1, Lacks: map[string]string{}, Check: &offers.Check{State: offers.CheckPassed}},
			Knows: f.knows, Needs: func(engine.Action) Needed { return Needed{} }, Missing: func() []string { return []string{"a part"} }}
	}
	s.first = machine(cloud.Host{ID: 1, This: true, Prime: true, Serves: true}, "m1", s.ofFirst)
	s.second = machine(cloud.Host{ID: 2, Serves: true}, "m2", s.of)
	return s
}

func (s *scene) among(several bool, machines ...*Machine) Decision {
	w := s.work
	w.Several = several
	var all []Machine
	for _, m := range machines {
		all, w.Hosts, w.Workers = append(all, *m), append(w.Hosts, m.Host), append(w.Workers, m.Worker)
	}
	d, _ := Decide(w, func() []Machine { return all })
	return d
}

type row struct {
	rule    Rule
	why     string
	kind    engine.Kind
	other   bool
	nobody  bool
	holds   bool
	work    func(*scene)
	machine func(*scene, *Machine, facts)
}

func known(r Rule, why string, is Refusing) func(*scene, *Machine, facts) {
	return func(_ *scene, _ *Machine, f facts) { f[r] = Answer{Why: why, Is: is} }
}

func knownOfWork(r Rule, why string) func(*scene) {
	return func(s *scene) { s.ofWork[r] = Answer{Why: why} }
}

func rows() []row {
	check, command := engine.KindCheck, engine.KindCommand
	var unread offers.Received
	unread.UnmarshalJSON([]byte(`{"items":"many"}`))
	return []row{
		{rule: Lacks, why: "the commit is not there", work: knownOfWork(Lacks, "the commit is not there")},
		{rule: Overran, why: "the ledger is not read", work: knownOfWork(Overran, "the ledger is not read")},
		{rule: Drains, kind: check, why: "m2 still works on it", work: knownOfWork(Drains, "m2 still works on it")},
		{rule: Replaced, why: "a key is not read", work: knownOfWork(Replaced, "a key is not read")},
		{rule: Words, why: "a word is not offered", work: knownOfWork(Words, "a word is not offered")},
		{rule: Limit, why: "the agent is at its limit", work: knownOfWork(Limit, "the agent is at its limit")},
		{rule: Settings, why: "the settings are not read", work: knownOfWork(Settings, "the settings are not read")},
		{rule: UnknownRun, why: "the server does not know it", work: knownOfWork(UnknownRun, "the server does not know it")},
		{rule: Pace, why: "the factory works on 2 of 2 items", work: knownOfWork(Pace, "the factory works on 2 of 2 items")},
		{rule: Files, why: "the files are not there", work: knownOfWork(Files, "the files are not there")},

		{rule: Rests, why: "it takes nothing new", machine: known(Rests, "it takes nothing new", Perhaps)},
		{rule: Role, why: "it has another role", machine: known(Role, "it has another role", Perhaps)},
		{rule: PrimeOnly, other: true, why: OnlyPrime, work: func(s *scene) { s.work.Action.Prime = true }, machine: func(*scene, *Machine, facts) {}},
		{rule: KeptAway, nobody: true, why: "it lacked it before", machine: known(KeptAway, "it lacked it before", Perhaps)},
		{rule: Duty, nobody: true, why: "it may not judge it", machine: known(Duty, "it may not judge it", Perhaps)},
		{rule: Bound, why: "it is the task of m3", machine: known(Bound, "it is the task of m3", Perhaps)},
		{rule: Cannot, other: true, why: "its state is broken", machine: func(s *scene, m *Machine, _ facts) {
			m.Host.Offer = says(s.t, offers.Offer{Cannot: "its state is broken"})
		}},
		{rule: Serves, other: true, why: "its serve does not run", machine: func(_ *scene, m *Machine, _ facts) { m.Host.Serves = false }},
		{rule: Program, why: "it runs satelle 2.1.0, which cannot read a key, and the lead runs satelle 2.1.0", machine: func(s *scene, m *Machine, _ facts) {
			m.Host.Offer = says(s.t, offers.Offer{Runs: &offers.Program{Version: "2.1.0", Unread: "a key"}})
		}},
		{rule: OfferUnread, other: true, why: "what it offers cannot be read: " + unread.Unsure()[0].Error(), machine: func(_ *scene, m *Machine, _ facts) { m.Host.Offer = unread }},
		{rule: Check, nobody: true, why: "its machine check has not passed: a tool: it is gone", machine: func(_ *scene, m *Machine, _ facts) {
			m.Offer.Check = &offers.Check{State: offers.CheckFailed, Parts: []offers.Part{{Name: "a tool", Why: "it is gone"}}}
		}},
		{rule: AppliesOnLead, other: true, why: "what applies commits of the factory runs on the lead", work: func(s *scene) { s.work.Applies = true }, machine: func(*scene, *Machine, facts) {}},
		{rule: LooksOnLead, other: true, why: "a waiting story is looked at on the lead", work: func(s *scene) { s.work.Action.Look = &engine.Looking{} }, machine: func(*scene, *Machine, facts) {}},
		{rule: Unsaid, other: true, why: "it does not say what it can do, nor which satelle it runs, and no machine leads now", machine: func(_ *scene, m *Machine, _ facts) { m.Said, m.Offer.Check = false, nil }},
		{rule: Ends, other: true, why: "it starts nothing new until it has changed its program", machine: func(_ *scene, m *Machine, _ facts) { m.Offer.Ends = true }},
		{rule: NoRepository, other: true, why: "the files of an item with no repository stay on the lead", work: func(s *scene) { s.work.Repository = "" }, machine: func(*scene, *Machine, facts) {}},
		{rule: WithoutAgents, nobody: true, why: "its agents are not checked", machine: known(WithoutAgents, "its agents are not checked", Perhaps)},
		{rule: Agent, nobody: true, why: "it has not got the agent", machine: known(Agent, "it has not got the agent", Wanting)},
		{rule: Needs, nobody: true, why: "it has not got a secret: it is not read", machine: func(_ *scene, m *Machine, _ facts) {
			m.Needs = func(engine.Action) Needed { return Needed{There: []string{"a secret"}} }
			m.Offer.Lacks["a secret"] = "it is not read"
		}},
		{rule: Leaves, why: "it leaves it to others", machine: known(Leaves, "it leaves it to others", Perhaps)},
		{rule: PassedOver, why: "it is passed over for now: no answer", machine: known(PassedOver, "no answer", Perhaps)},
		{rule: Turn, why: "it waits for its turn", machine: known(Turn, "it waits for its turn", Perhaps)},
		{rule: Unsent, other: true, why: "its commit is not at the remote", machine: known(Unsent, "its commit is not at the remote", Perhaps)},
		{rule: KeptBack, why: "it is short of memory", machine: known(KeptBack, "it is short of memory", Perhaps)},
		{rule: Room, why: "it works on 1 of 1 items", machine: known(Room, "it works on 1 of 1 items", Crowded)},

		{rule: Drains, kind: command, holds: true, work: knownOfWork(Drains, "m2 still works on it")},
		{rule: Pace, kind: check, holds: true, work: knownOfWork(Pace, "the factory works on 2 of 2 items")},
		{rule: Room, kind: check, holds: true, machine: known(Room, "it works on 1 of 1 items", Crowded)},
	}
}

func (r row) scene(t *testing.T) *scene {
	kind, agent := r.kind, ""
	if kind == "" {
		kind = engine.KindAgent
	}
	if kind == engine.KindAgent {
		agent = "maker"
	}
	s := newScene(t, kind, agent)
	if r.work != nil {
		r.work(s)
	}
	return s
}

func TestEachRuleKeepsWorkFromAMachineAloneAndFromOneOfSeveral(t *testing.T) {
	t.Parallel()
	shown := map[Rule]bool{SecondTry: true}
	expects := func(t *testing.T, when string, d Decision, who, why string) {
		t.Helper()
		if d.Who != who || d.Why != why {
			t.Errorf("%s it goes to %q because %q, and not to %q because %q", when, d.Who, d.Why, who, why)
		}
	}
	for _, r := range rows() {
		shown[r.rule] = true
		t.Run(string(r.rule)+" "+string(r.kind), func(t *testing.T) {
			s, nobody := r.scene(t), ""
			if r.nobody {
				nobody = query.Nobody
			}
			if r.machine == nil {
				who, others := "", ""
				if r.holds {
					who, others = "host 1", "host 1"
				}
				expects(t, "alone", s.among(false, s.first), who, r.why)
				expects(t, "beside another", s.among(true, s.first, s.second), others, r.why)
				return
			}
			if r.other {
				r.machine(s, s.second, s.of)
				expects(t, "alone", s.among(false, s.first), "host 1", "")
				s.second.Offer.Items = 9
				expects(t, "beside one that it holds of", s.among(true, s.first, s.second), "host 1", "")
				expects(t, "with only such a one", s.among(true, s.second), "", "m2: "+r.why)
				return
			}
			s.first.Offer.Items = 9
			free := "host 1"
			if r.kind != engine.KindCheck {
				expects(t, "before the rule holds", s.among(true, s.first, s.second), free, "")
			}
			r.machine(s, s.first, s.ofFirst)
			if r.holds {
				expects(t, "alone", s.among(false, s.first), free, "")
				expects(t, "beside another", s.among(true, s.first, s.second), free, "")
				return
			}
			expects(t, "alone", s.among(false, s.first), "", nobody+r.why)
			expects(t, "beside one that is free", s.among(true, s.first, s.second), "host 2", "")
			r.machine(s, s.second, s.of)
			expects(t, "on both", s.among(true, s.first, s.second), "", nobody+"m1: "+r.why+"; m2: "+r.why)
		})
	}
	for _, r := range slices.Concat(ofWork, ofMachine) {
		if !shown[r] {
			t.Errorf("no row shows the rule: %s", r)
		}
	}
	t.Run(string(SecondTry), func(t *testing.T) {
		s := newScene(t, engine.KindCommand, "")
		s.first.Offer.Items = 9
		s.second.First = true
		s.work.Action.Second = &engine.Spoiled{Overran: true, At: time.Now()}
		expects(t, "alone", s.among(false, s.first), "host 1", "")
		expects(t, "beside the machine of the first try", s.among(true, s.first, s.second), "host 2", "")
		s.of[Turn] = Answer{Why: "it waits for its turn"}
		expects(t, "while that one waits", s.among(true, s.first, s.second), "", "m1: the time of its first try ran out on m2, and it is tried once more there; m2: it waits for its turn")
		s.of[Role], s.second.Ended = Answer{Why: "it has another role"}, true
		expects(t, "once that one cannot do it", s.among(true, s.first, s.second), "host 1", "")
	})
	t.Run("a machine that gave a look back", func(t *testing.T) {
		s := newScene(t, engine.KindCheck, "")
		s.ofFirst[PassedOver] = Answer{Why: "no answer"}
		expects(t, "alone", s.among(false, s.first), "host 1", "")
		expects(t, "beside another", s.among(true, s.first, s.second), "host 2", "")
	})
}

func TestAMachineAloneIsDecidedInTheOrderOfAListOfOne(t *testing.T) {
	t.Parallel()
	here := slices.DeleteFunc(rows(), func(r row) bool { return r.other || r.holds || r.kind != "" })
	runs := row{rule: Check, why: "its machine check has not ended", machine: func(_ *scene, m *Machine, _ facts) { m.Offer.Check = &offers.Check{State: offers.CheckRuns} }}
	by := map[Rule]row{}
	for _, r := range here {
		by[r.rule] = r
	}
	pairs := map[string][3]row{"a check that runs, and work left to others": {runs, by[Leaves], by[Leaves]}, "a check that failed, and work left to others": {by[Check], by[Leaves], by[Check]}}
	for i := range here[1:] {
		pairs[string(here[i].rule)+", and "+string(here[i+1].rule)] = [3]row{here[i], here[i+1], here[i]}
	}
	for _, name := range slices.Sorted(maps.Keys(pairs)) {
		both := pairs[name]
		s := newScene(t, engine.KindAgent, "maker")
		for _, r := range both[:2] {
			if r.work != nil {
				r.work(s)
			} else {
				r.machine(s, s.first, s.ofFirst)
			}
		}
		alone, one := s.among(false, s.first), s.among(true, s.first)
		if said := strings.TrimPrefix(alone.Why, query.Nobody); alone.Who != "" || said != both[2].why {
			t.Errorf("neither holds of %s: a machine alone says %q, and not %q", name, alone.Why, both[2].why)
		}
		if strings.Replace(one.Why, "m1: ", "", 1) != alone.Why || one.Who != "" || !slices.Equal(one.Full, alone.Full) || one.Turn != alone.Turn || one.Nowhere != alone.Nowhere {
			t.Errorf("neither holds of %s: a list of one says %+v, and a machine alone %+v", name, one, alone)
		}
	}

	s := newScene(t, engine.KindCommand, "")
	s.work.Action.Heavy = true
	s.ofWork[Pace], s.ofFirst[Turn] = Answer{Why: "the factory works on 2 of 2 items"}, Answer{Why: "it waits for its turn"}
	for name, d := range map[string]Decision{"alone": s.among(false, s.first), "in a list of one": s.among(true, s.first)} {
		if !d.Turn || len(d.Full) != 0 || !strings.HasSuffix(d.Why, "it waits for its turn") {
			t.Errorf("%s a heavy gate at the number of its machine gets %+v", name, d)
		}
	}
}
