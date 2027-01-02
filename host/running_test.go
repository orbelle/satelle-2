package host

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var lead = engine.Actor{Name: "claude", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}

func (w *trial) changesTo(by engine.Actor, machine string, pairs ...string) error {
	w.t.Helper()
	var changes []engine.RunningChange
	for _, pair := range pairs {
		key, value, _ := strings.Cut(pair, "=")
		changes = append(changes, engine.RunningChange{Key: key, To: value})
	}
	return w.Set(w.t.Context(), changes, machine, "it is so", by)
}

func (w *trial) sets(machine string, pairs ...string) {
	w.t.Helper()
	must(w.t, w.changesTo(ann, machine, pairs...))
}

func (w *trial) on(machine string) Config {
	w.t.Helper()
	was := w.role.known()
	defer w.role.know(was)
	w.role.know([]cloud.Host{{ID: 1, Machine: machine, This: true}})
	c, err := w.Config(w.t.Context())
	must(w.t, err)
	return c
}

func TestASettingThatCannotBeIsRefusedWithTheReason(t *testing.T) {
	w := newTrial(t)
	w.put(map[string]string{configFile: read(t, w.Root, filepath.Join(folder, configFile)) + "[people]\nann = []\n",
		machinesFile: "[machines.nut-one]\nalias = \"nut\"\n"})
	refused := func(want, machine string, pairs ...string) {
		t.Helper()
		before, _ := w.Book.Head()
		for _, by := range []engine.Actor{ann, lead} {
			holds(t, w.changesTo(by, machine, pairs...), want)
		}
		if after, _ := w.Book.Head(); after != before {
			t.Errorf("%v is refused, and the ledger has a new event", pairs)
		}
	}
	must(t, w.takeSettings(t.Context()))
	for _, c := range []struct{ value, want string }{
		{"parallel.limit=1.5", "a whole number of at least 1"},
		{"machine.colour=1", `"machine.colour" is no running setting: they are max_stories`},
	} {
		refused(c.want, "", c.value)
	}
	refused(`max_stories cannot be "0": it is -1 or a whole number of at least 1`, "", "max_stories=0")
	for machine, says := range map[string]string{"": "-1 or a whole number of at least 1", "nut": "-1, 0 for nothing new, or a whole number of at least 1"} {
		for _, value := range []string{"-2", "1.5", "many"} {
			refused(`max_stories cannot be "`+value+`": it is `+says, machine, "max_stories="+value)
		}
		for _, value := range []string{"off", "fast", "Dedicated"} {
			refused(`machine_type cannot be "`+value+`": it is server or balanced`, machine, "machine_type="+value)
		}
	}
	for _, machine := range []string{"", "nut"} {
		for _, value := range []string{"0", "-1", "1.5"} {
			refused(`heavy_gates cannot be "`+value+`": it is a whole number of at least 1`, machine, "heavy_gates="+value)
		}
	}
	refused(`"moon" is no machine of this factory`, "moon", "max_stories=1")
	refused("parallel.limit is a setting of the factory", "nut", "parallel.limit=2")
	for _, value := range []string{"a", ""} {
		refused("machine_tags is a setting of one machine: name it with --machine", "", "machine_tags="+value)
	}
	for _, value := range []string{"a b", " a", "a, b", ",", "a,", "a,,b", " "} {
		refused(`machine_tags cannot be "`+value+`": it is one or more tags with commas between them, each one word without white space or a comma`, "nut", "machine_tags="+value)
	}

	w.sets("", "machine_type=balanced")
	w.sets("nut", "machine_type=dedicated")
	if m := w.on("nut-one").Machine; m.Type != engine.Server || m.Limits != limitsOf(engine.Server) {
		t.Errorf("the machine that is named by its short name is %+v", m)
	}
	if m := w.on("another").Machine; m.Type != engine.Balanced || m.Limits != limitsOf(engine.Balanced) {
		t.Errorf("another machine is %+v", m)
	}
}

func TestTheOrchestratorSetsAndTakesBackEachRunningSettingWithAndWithoutRoles(t *testing.T) {
	values := map[string][]string{engine.RunningStories.Says: {"-1", "6", "1"}, engine.RunningCount.Says: {"4", "6", "3"}, engine.RunningTypes.Says: {"server", "dedicated", "balanced"},
		engine.RunningTagged.Says: {"machine:container", "a,b"}}
	for _, people := range []string{"[people]\nann = []\n", roster} {
		w := newTrial(t)
		w.put(map[string]string{configFile: read(t, w.Root, filepath.Join(folder, configFile)) + people,
			machinesFile: "[machines.nut-one]\nalias = \"nut\"\n"})
		must(t, w.takeSettings(t.Context()))
		own := func(key, machine string) (value string) {
			w.Book.View(func(applied engine.Applied, _ engine.State) {
				v, _ := applied.Running.Own(key, machine)
				value = v.Value
			})
			return value
		}
		changes := func(machine, key, to string) {
			t.Helper()
			must(t, w.changesTo(lead, machine, key+"="+to))
			full := ""
			if machine != "" {
				full = "nut-one"
			}
			if got := own(key, full); got != to {
				t.Errorf("%s on %q is %q, and not %q", key, machine, got, to)
			}
		}
		for _, k := range engine.RunningKeys {
			for _, machine := range []string{"", "nut"} {
				if machine != "" && !k.OfMachine() || machine == "" && k.Name == engine.RunningTags {
					continue
				}
				for _, to := range append(values[k.Kind.Says], "") {
					changes(machine, k.Name, to)
				}
			}
		}
	}
}

func TestTheValuesOfTheFilesAreTakenOverOnce(t *testing.T) {
	name, err := os.Hostname()
	must(t, err)
	w := newTrial(t)
	base := read(t, w.Root, filepath.Join(folder, configFile)) + "[people]\nann = []\n"
	machine := "items = 3\n[machine.load]\ncpu = 80\npressure = { io = 20 }\ndown = \"1m\"\nup = \"3m\"\n[parallel]\nlimit = 5\nhistory = \"2d\"\n"
	puts := func(machine, dynamic string) {
		t.Helper()
		w.put(map[string]string{configFile: strings.Replace(base, "[machine]\n", "[machine]\n"+machine, 1), machinesFile: "[machines.\"" + name + "\"]\nalias = \"desk\"\n" + dynamic})
	}
	puts(machine, "dynamic = false\n")
	type held struct {
		Here, There Machine
		Parallel    engine.Parallel
		Alias       string
	}
	now := func() held {
		t.Helper()
		here, there := w.on(name), w.on("another")
		for _, m := range []*Machine{&here.Machine, &there.Machine} {
			m.Items, m.Load = nil, nil
		}
		return held{here.Machine, there.Machine, *here.Parallel, here.Machines[name]}
	}
	was := now()
	same := func(when string) {
		t.Helper()
		if got := now(); !reflect.DeepEqual(got, was) {
			t.Errorf("%s they are\n%+v, and not\n%+v", when, got, was)
		}
	}
	if was.Here.Limits != limitsOf(engine.Balanced) || was.Here.Most != 5 || !was.Here.Dynamic || was.Parallel.Limit != 5 {
		t.Fatalf("the files give %+v", was)
	}
	must(t, w.takeSettings(t.Context()))
	same("after they are taken over")

	puts(strings.NewReplacer("items = 3", "items = 1", "cpu = 80", "cpu = 10", "limit = 5", "limit = 1").Replace(machine), "dynamic = true\n")
	must(t, w.takeSettings(t.Context()))
	same("after an apply of other values")

	puts("[parallel]\nhistory = \"2d\"\n", "")
	same("after an apply without the keys")

	taken := 0
	events, err := w.Log("")
	must(t, err)
	for _, e := range events {
		if e.Operation == engine.OpRunningTaken {
			taken++
			if e.Actor != satelle.Name || !strings.Contains(e.Evidence, "taken over from satelle.toml") || strings.Contains(e.Evidence, "machine.") {
				t.Errorf("the ledger holds %+v", e)
			}
		}
	}
	if taken != 1 {
		t.Errorf("they were taken over %d times", taken)
	}
}

func TestAFactoryWithoutSettingsHasTheUsualValues(t *testing.T) {
	w := newTrial(t)
	w.put(map[string]string{configFile: strings.Replace(read(t, w.Root, filepath.Join(folder, configFile)), "[machine]\n", "", 1) + "[people]\nann = []\n", machinesFile: ""})
	for _, when := range []string{"before", "after"} {
		c, err := w.Config(t.Context())
		must(t, err)
		if !c.Machine.Dynamic || c.Machine.Most != 0 || c.Machine.Limits != limitsOf(engine.Balanced) || c.Parallel != nil {
			t.Errorf("%s the first run: %+v %+v", when, c.Machine, c.Parallel)
		}
		must(t, w.Book.TakeRunning([]engine.RunningChange{{Key: "machine.load.cpu", To: "1"}, {Key: "machine.pressure.cpu", To: "1"}}, "taken over from satelle.toml", satelle))
	}
}

func TestALowerNumberInTheFileCountsFromItsApply(t *testing.T) {
	w := newTrial(t)
	writes := func(n int) {
		w.stories(n)
		git(t, w.Root, "commit", "--quiet", "--all", "-m", "Set another number")
	}
	takes := func(when string, most int, says string) {
		t.Helper()
		if got := w.settings().Machine.Most; got != most {
			t.Errorf("%s the machine takes %d, and not %d", when, got, most)
		}
		all, err := w.Settings(t.Context(), hostname())
		must(t, err)
		if s := all[0]; s.Key != engine.RunningMax || s.Value != strconv.Itoa(most) || s.Reason != says {
			t.Errorf("%s the setting is %+v, and not %d: %s", when, s, most, says)
		}
	}
	writes(6)
	w.apply()
	w.sets("", "max_stories=5")
	takes("with a setting below the number", 5, "it is so")
	writes(3)
	takes("before the apply", 5, "it is so")
	w.apply()
	takes("after the apply", 3, "written in machines.toml")
	writes(6)
	w.apply()
	takes("with the first number again", 6, "written in machines.toml")

	w.sets(hostname(), "max_stories=5")
	writes(3)
	w.apply()
	takes("with a setting of the machine that stays", 3, "written in machines.toml, and the running setting 5 is above it")
}

func (w *trial) set() (all []string) {
	w.t.Helper()
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		for _, v := range applied.Running.All() {
			all = append(all, strings.TrimSpace(v.Machine+" "+v.Key+"="+v.Value))
		}
	})
	return all
}

func TestAMachineThatIsHeldBackStaysSoWhenTheCommitChangesSomethingElse(t *testing.T) {
	const (
		all    = "max_stories = 6\n"
		nut    = "[machines.nut-one]\nalias = \"nut\"\n"
		ofAll  = "max_stories=4"
		ofNut  = "nut-one max_stories=0"
		unread = true
	)
	for name, c := range map[string]struct {
		file   string
		unread bool
		ends   string
	}{
		"can_run is added": {all + nut + "can_run = [\"scribe\"]\n", false, ""},
		"can_run is added after a commit that cannot be read": {all + nut + "can_run = [\"scribe\"]\n", unread, ""},
		"another alias":          {all + "[machines.nut-one]\nalias = \"box\"\n", false, ""},
		"leaves is added":        {all + nut + "leaves = { small = \"20m\" }\n", false, ""},
		"another number for all": {"max_stories = 5\n" + nut, false, ofAll},
		"another number for all after a commit that cannot be read": {"max_stories = 5\n" + nut, unread, ofAll},
		"a number for the machine":                                  {all + nut + "max_stories = 6\n", false, ofNut},
		"the file is taken out":                                     {"", false, ofAll},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.put(map[string]string{"workflows/rules.toml": "[can_run.roles]\nscribe = [\"small\"]\n" + onlyRule, machinesFile: all + nut})
			must(t, w.takeSettings(t.Context()))
			w.sets("", ofAll, "machine_type=server", "heavy_gates=2", "parallel.limit=9")
			w.sets("nut", "max_stories=0", "machine_type=server", "heavy_gates=3", "machine_tags=b")
			if c.unread {
				set, _, err := w.load(t.Context(), git(t, w.Root, "rev-parse", "HEAD"))
				must(t, err)
				set.Source = strings.Repeat("0", 40)
				_, err = w.Book.Apply(set, ann)
				must(t, err)
			}
			want := slices.DeleteFunc(w.set(), func(v string) bool { return v == c.ends })
			before, err := w.Log("")
			must(t, err)
			if c.file == "" {
				must(t, os.Remove(filepath.Join(w.Root, folder, machinesFile)))
				w.put(nil)
			} else {
				w.put(map[string]string{machinesFile: c.file})
			}
			if got := w.set(); !slices.Equal(got, want) {
				t.Errorf("these are set: %q, and not %q", got, want)
			}
			after, err := w.Log("")
			must(t, err)
			var did []string
			for _, e := range after[len(before):] {
				did = append(did, e.Operation)
			}
			events := []string{engine.OpApplied}
			if c.ends != "" {
				events = append(events, engine.OpRunningSet)
			}
			if !slices.Equal(did, events) {
				t.Errorf("the ledger has %q, and not %q", did, events)
			}
		})
	}
}

func TestSettingSaysWhereTheTypeOfAMachineComesFrom(t *testing.T) {
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "machine_type = \"dedicated\"\n[machines.desk]\nmachine_type = \"off\"\n"})
	w.role.know(nil)
	box := cloud.Host{ID: 2, Machine: "box", Offer: offertest.Of(`{"type":"dedicated"}`)}
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: hostname(), This: true}, box, {ID: 3, Machine: "desk"}}}
	}))
	says := func(machine string, want ...string) {
		t.Helper()
		all, err := w.Settings(t.Context(), machine)
		must(t, err)
		var got []string
		for _, s := range all {
			if s.Key == engine.RunningType {
				got = append(got, strings.TrimSpace(s.Machine+" "+s.Value+" "+s.Reason))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("of %q it says %q, and not %q", machine, got, want)
		}
	}
	says("", "server written in machines.toml", "desk balanced written in machines.toml")
	w.sets("desk", "machine_type=dedicated")
	says("", "server written in machines.toml", "desk server it is so")
	says("box", "server written in machines.toml")
	w.put(map[string]string{machinesFile: "max_stories = 2\n"})
	says("", "balanced", "box server said by the machine when it joined")
	says("box", "box server said by the machine when it joined")
}

func TestSettingSaysWhichTagsAMachineHasAndWhereTheyComeFrom(t *testing.T) {
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 2\n"})
	w.role.know(nil)
	w.begun.Tags = []string{"here"}
	box := cloud.Host{ID: 2, Machine: "box", Offer: offertest.Of(`{"tags":["machine:container","b"]}`)}
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: "a-" + hostname(), This: true}, box, {ID: 3, Machine: "desk"}}}
	}))
	says := func(machine string, want ...string) {
		t.Helper()
		all, err := w.Settings(t.Context(), machine)
		must(t, err)
		var got []string
		for _, s := range all {
			if s.Key == engine.RunningTags {
				got = append(got, strings.TrimSpace(s.Machine+" "+s.Value+" "+s.Reason))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("of %q it says %q, and not %q", machine, got, want)
		}
	}
	here := hostname() + " here said by the machine when it joined"
	const said = "box machine:container,b said by the machine when it joined"
	one := func(want ...string) []string {
		all := append([]string{here}, want...)
		slices.Sort(all)
		return all
	}
	says("", one(said)...)
	says("box", said)
	says("desk", "desk")
	w.sets("box", "machine_tags=c")
	w.sets("desk", "machine_tags=d,e")
	says("", one("box c it is so", "desk d,e it is so")...)
	says("box", "box c it is so")
	w.sets("box", "machine_tags=")
	w.sets("desk", "machine_tags=")
	says("", one(said)...)
	says("desk", "desk")
}

func TestSettingSaysWhereTheMaxStoriesOfAMachineComeFrom(t *testing.T) {
	w := newSmall(t)
	file := func(text string) {
		t.Helper()
		w.put(map[string]string{machinesFile: text})
	}
	file("[machines.desk]\nalias = \"nut\"\n")
	w.role.know(nil)
	box := cloud.Host{ID: 2, Machine: "box", Offer: offertest.Of(`{"max_stories":1}`)}
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: hostname(), This: true}, box, {ID: 3, Machine: "desk"}}}
	}))
	says := func(machine string, want ...string) {
		t.Helper()
		all, err := w.Settings(t.Context(), machine)
		must(t, err)
		var got []string
		for _, s := range all {
			if s.Key == engine.RunningMax {
				got = append(got, strings.TrimSpace(s.Machine+" "+s.Value+" "+s.Reason))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("of %q it says %q, and not %q", machine, got, want)
		}
	}
	const said = "box 1 said by the machine when it joined"
	says("", "-1", said)
	says("box", said)
	says("desk", "-1")
	must(t, w.takeSettings(t.Context()))
	w.sets("", "max_stories=3")
	says("", "3 it is so")
	says("box", "3 it is so")
	file("[machines.desk]\nalias = \"oak\"\n")
	says("", "3 it is so")
	says("box", "3 it is so")
	file("max_stories = 2\n")
	says("", "2 written in machines.toml")
	says("box", "2 written in machines.toml")
}
