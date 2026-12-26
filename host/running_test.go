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
	files := map[string]string{configFile: read(t, w.Root, filepath.Join(folder, configFile)) + farAway + "[people]\nann = []\n",
		machinesFile: "[machines.nuc-one]\nalias = \"nuc\"\n"}
	for name, text := range farScripts() {
		files["scripts/"+name] = "#!/bin/sh\n" + text
	}
	w.put(files)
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
		{"remotes.far.limit=-1", "a whole number of at least 1"},
		{"remotes.far.on=off", "true or false"},
		{"machine.colour=1", `"machine.colour" is no running setting: they are max_stories`},
		{"remotes.moon.on=true", `"moon" is not an applied remote`},
	} {
		refused(c.want, "", c.value)
	}
	for _, machine := range []string{"", "nuc"} {
		for _, value := range []string{"0", "-2", "1.5", "many"} {
			refused(`max_stories cannot be "`+value+`": it is -1 or a whole number of at least 1`, machine, "max_stories="+value)
		}
		for _, value := range []string{"off", "fast", "Dedicated"} {
			refused(`machine_type cannot be "`+value+`": it is dedicated or balanced`, machine, "machine_type="+value)
		}
	}
	refused(`"moon" is no machine of this factory`, "moon", "max_stories=1")
	refused("parallel.limit is a setting of the factory", "nuc", "parallel.limit=2")

	w.sets("", "machine_type=balanced")
	w.sets("nuc", "machine_type=dedicated")
	if m := w.on("nuc-one").Machine; m.Type != engine.Dedicated || m.Limits != limitsOf(engine.Dedicated) {
		t.Errorf("the machine that is named by its short name is %+v", m)
	}
	if m := w.on("another").Machine; m.Type != engine.Balanced || m.Limits != limitsOf(engine.Balanced) {
		t.Errorf("another machine is %+v", m)
	}
}

func TestTheOrchestratorSetsAndTakesBackEachRunningSettingWithAndWithoutRoles(t *testing.T) {
	values := map[string][]string{engine.RunningStories.Says: {"-1", "6", "1"}, engine.RunningCount.Says: {"4", "6", "3"}, engine.RunningEither.Says: {"false", "true"}, engine.RunningTypes.Says: {"dedicated", "balanced"}}
	for _, people := range []string{"[people]\nann = []\n", roster} {
		w := newTrial(t)
		files := map[string]string{configFile: read(t, w.Root, filepath.Join(folder, configFile)) + farAway + people,
			machinesFile: "[machines.nuc-one]\nalias = \"nuc\"\n"}
		for name, text := range farScripts() {
			files["scripts/"+name] = "#!/bin/sh\n" + text
		}
		w.put(files)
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
				full = "nuc-one"
			}
			if got := own(key, full); got != to {
				t.Errorf("%s on %q is %q, and not %q", key, machine, got, to)
			}
		}
		for _, k := range engine.RunningKeys {
			key := k.Of([]string{"far"})[0]
			for _, machine := range []string{"", "nuc"} {
				if machine != "" && !k.OfMachine() {
					continue
				}
				for _, to := range append(values[k.Kind.Says], "") {
					changes(machine, key, to)
				}
			}
		}
	}
}

func TestTheValuesOfTheFilesAreTakenOverOnceAndOnlyTheLimitOfARemoteStillCounts(t *testing.T) {
	name, err := os.Hostname()
	must(t, err)
	remotes, rest := inRemotesFile(farAway)
	for _, own := range []bool{true, false} {
		w := newTrial(t)
		base := read(t, w.Root, filepath.Join(folder, configFile)) + "[people]\nann = []\n"
		machine := "items = 3\n[machine.load]\ncpu = 80\npressure = { io = 20 }\ndown = \"1m\"\nup = \"3m\"\n[parallel]\nlimit = 5\nhistory = \"2d\"\n"
		files := func(machine, remotes, rest string, dynamic string) map[string]string {
			files := map[string]string{configFile: strings.Replace(base, "[machine]\n", "[machine]\n"+machine, 1) + rest, machinesFile: "[machines.\"" + name + "\"]\nalias = \"desk\"\n" + dynamic}
			for script, text := range farScripts() {
				files["scripts/"+script] = "#!/bin/sh\n" + text
			}
			if own {
				files[remotesFile] = remotes
			}
			return files
		}
		if own {
			w.put(files(machine, remotes+"on = false\n", rest, "dynamic = false\n"))
		} else {
			w.put(files(machine, "", farAway, "dynamic = false\n"))
		}
		type held struct {
			Here, There Machine
			Parallel    engine.Parallel
			Off         bool
			Most        int
			Start       string
			Alias       string
		}
		now := func() held {
			t.Helper()
			here, there := w.on(name), w.on("another")
			var far engine.Remote
			w.Book.View(func(applied engine.Applied, _ engine.State) { far = applied.Remotes()["far"] })
			for _, m := range []*Machine{&here.Machine, &there.Machine} {
				m.Items, m.Load = nil, nil
			}
			return held{here.Machine, there.Machine, *here.Parallel, far.Off, far.Most, far.Start, here.Machines[name]}
		}
		same := func(when string, want held) {
			t.Helper()
			if got := now(); !reflect.DeepEqual(got, want) {
				t.Errorf("%s they are\n%+v, and not\n%+v", when, got, want)
			}
		}
		was := now()
		if was.Here.Limits != limitsOf(engine.Balanced) || was.Here.Most != 5 || !was.Here.Dynamic || was.Parallel.Limit != 5 || was.Off != own || was.Most != 1 {
			t.Fatalf("the files give %+v", was)
		}
		must(t, w.takeSettings(t.Context()))
		same("after they are taken over", was)

		other := strings.NewReplacer("limit = 1\n", "limit = 9\n", "most = 1\n", "most = 9\n", "far-start", "far-check")
		changed := strings.NewReplacer("items = 3", "items = 1", "cpu = 80", "cpu = 10", "limit = 5", "limit = 1").Replace(machine)
		if own {
			w.put(files(changed, other.Replace(remotes), rest, "dynamic = true\n"))
		} else {
			w.put(files(changed, "", other.Replace(farAway), "dynamic = true\n"))
		}
		must(t, w.takeSettings(t.Context()))
		was.Start = "far-check"
		if own {
			was.Most = 9
		}
		same("after an apply of other values", was)

		none := strings.NewReplacer("limit = 1\n", "", "most = 1\n", "")
		if own {
			w.put(files("[parallel]\nhistory = \"2d\"\n", none.Replace(remotes), rest, ""))
		} else {
			w.put(files("[parallel]\nhistory = \"2d\"\n", "", none.Replace(farAway), ""))
		}
		was.Start = "far-start"
		if own {
			was.Most = 0
		}
		same("after an apply without the keys", was)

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
}

func TestAFactoryWithoutSettingsHasTheUsualValues(t *testing.T) {
	w := newTrial(t)
	remotes, rest := inRemotesFile(strings.Replace(farAway, "most = 1\n", "", 1))
	files := map[string]string{configFile: strings.Replace(read(t, w.Root, filepath.Join(folder, configFile)), "[machine]\n", "", 1) + "[people]\nann = []\n" + rest, remotesFile: remotes, machinesFile: ""}
	for name, text := range farScripts() {
		files["scripts/"+name] = "#!/bin/sh\n" + text
	}
	w.put(files)
	for _, when := range []string{"before", "after"} {
		c, err := w.Config(t.Context())
		must(t, err)
		if !c.Machine.Dynamic || c.Machine.Most != 0 || c.Machine.Limits != limitsOf(engine.Balanced) || c.Parallel != nil {
			t.Errorf("%s the first run: %+v %+v", when, c.Machine, c.Parallel)
		}
		w.Book.View(func(applied engine.Applied, state engine.State) {
			if far := applied.RemoteStandings(state)[0]; !far.On || far.Most != 0 || !strings.Contains(far.String(), "remotes.far.limit is not set") {
				t.Errorf("%s the first run the remote is %s", when, far)
			}
		})
		holds(t, w.Book.StartRemote("rem_1", "far", "", ann), "remotes.far.limit is not set")
		must(t, w.Book.TakeRunning([]engine.RunningChange{{Key: "machine.load.cpu", To: "1"}, {Key: "machine.pressure.cpu", To: "1"}}, "taken over from satelle.toml", satelle))
	}
	w.sets("", "remotes.far.limit=2")
	w.Book.View(func(applied engine.Applied, state engine.State) {
		if far := applied.RemoteStandings(state)[0]; far.Most != 2 {
			t.Errorf("with a running setting alone the remote is %s", far)
		}
	})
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
		all, err := w.Settings(t.Context(), "")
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
	takes("after the apply", 3, "written in machines.toml, and the running setting 5 is above it")
	writes(6)
	w.apply()
	takes("with the first number again", 5, "it is so")
}

func TestSettingSaysWhereTheTypeOfAMachineComesFrom(t *testing.T) {
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "machine_type = \"dedicated\"\n[machines.desk]\nmachine_type = \"off\"\n"})
	w.role.know(nil)
	box := cloud.Host{ID: 2, Machine: "box", Offer: []byte(`{"type":"dedicated"}`)}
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
	says("", "dedicated written in machines.toml", "desk balanced written in machines.toml")
	w.sets("desk", "machine_type=dedicated")
	says("", "dedicated written in machines.toml", "desk dedicated it is so")
	says("box", "dedicated written in machines.toml")
	w.put(map[string]string{machinesFile: "max_stories = 2\n"})
	says("", "balanced", "box dedicated said by the machine when it joined", "desk dedicated it is so")
	says("box", "box dedicated said by the machine when it joined")
}
