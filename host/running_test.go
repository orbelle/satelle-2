package host

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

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
		{"machine.items=0", `machine.items cannot be "0": it is a whole number of at least 1`},
		{"machine.items=many", "a whole number of at least 1"},
		{"parallel.limit=1.5", "a whole number of at least 1"},
		{"remotes.far.limit=-1", "a whole number of at least 1"},
		{"machine.dynamic=no", "true or false"},
		{"remotes.far.on=off", "true or false"},
		{"machine.pressure.cpu=101", "a percentage from 0 to 100"},
		{"machine.pressure.io=NaN", "a percentage from 0 to 100"},
		{"machine.load.down=0s", "a length of time above 0"},
		{"machine.load.up=soon", "a length of time above 0"},
		{"machine.colour=1", `"machine.colour" is no running setting: they are machine.items`},
		{"remotes.moon.on=true", `"moon" is not an applied remote`},
		{"machine.load.cpu=80", "machine.load: it needs down and up"},
		{"machine.load.down=1m", "machine.load: it needs a limit"},
	} {
		refused(c.want, "", c.value)
	}
	refused(`"moon" is no machine of this factory`, "moon", "machine.items=1")
	refused("parallel.limit is a setting of the factory", "nuc", "parallel.limit=2")
	refused("on nuc-one: machine.load: it needs down and up", "nuc", "machine.load.cpu=80")

	w.sets("nuc", "machine.load.cpu=80", "machine.load.down=60s", "machine.load.up=2m")
	if l := w.on("nuc-one").Machine.Load; l == nil || *l != (Limits{CPU: 80, Down: engine.Duration(time.Minute), Up: engine.Duration(2 * time.Minute)}) {
		t.Errorf("the machine that is named by its short name has the limits %+v", l)
	}
	if l := w.on("another").Machine.Load; l != nil {
		t.Errorf("another machine has the limits %+v", l)
	}
	refused("on nuc-one: machine.load and machine.pressure do not go together", "", "machine.pressure.cpu=30")
}

func TestTheOrchestratorSetsAndTakesBackEachRunningSettingWithAndWithoutRoles(t *testing.T) {
	values := map[string][]string{engine.RunningCount.Says: {"4", "6", "3"}, engine.RunningEither.Says: {"false", "true"}}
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
		changes := func(machine, key, to string, with ...string) {
			t.Helper()
			must(t, w.changesTo(lead, machine, append(with, key+"="+to)...))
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
				to, with, back := values[k.Kind.Says], []string(nil), []string(nil)
				switch {
				case key == engine.RunningLoad+"down" || key == engine.RunningLoad+"up":
					other := map[string]string{"down": "up", "up": "down"}[strings.TrimPrefix(key, engine.RunningLoad)]
					to, with, back = []string{"2m"}, []string{"machine.load.cpu=70", engine.RunningLoad + other + "=1m"}, []string{"machine.load.cpu=", engine.RunningLoad + other + "="}
				case strings.HasPrefix(key, engine.RunningLoad):
					to, with, back = []string{"70"}, []string{"machine.load.down=1m", "machine.load.up=3m"}, []string{"machine.load.down=", "machine.load.up="}
				case strings.HasPrefix(key, engine.RunningPressure):
					to = []string{"30", "60", "40"}
				}
				changes(machine, key, to[0], with...)
				for _, next := range to[1:] {
					changes(machine, key, next)
				}
				changes(machine, key, "", back...)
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
			files := map[string]string{configFile: strings.Replace(base, "items = 2\n", machine, 1) + rest, machinesFile: "[machines.\"" + name + "\"]\nalias = \"desk\"\n" + dynamic}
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
			return held{here.Machine, there.Machine, *here.Parallel, far.Off, far.Most, far.Start, here.Machines[name]}
		}
		same := func(when string, want held) {
			t.Helper()
			if got := now(); !reflect.DeepEqual(got, want) {
				t.Errorf("%s they are\n%+v, and not\n%+v", when, got, want)
			}
		}
		was := now()
		if was.Here.Load != nil || was.There.Load == nil || was.There.Load.CPU != 80 || was.Here.Items != 3 || was.Parallel.Limit != 5 || was.Off != own || was.Most != 1 {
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
				if e.Actor != satelle.Name || !strings.Contains(e.Evidence, "taken over from satelle.toml, machines.toml") {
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
	files := map[string]string{configFile: strings.Replace(read(t, w.Root, filepath.Join(folder, configFile)), "[machine]\nitems = 2\n", "", 1) + "[people]\nann = []\n" + rest, remotesFile: remotes}
	for name, text := range farScripts() {
		files["scripts/"+name] = "#!/bin/sh\n" + text
	}
	w.put(files)
	for _, when := range []string{"before", "after"} {
		c, err := w.Config(t.Context())
		must(t, err)
		if c.Machine.Items != 1 || c.Machine.Load != nil || c.Machine.Pressure != (Pressure{}) || c.Parallel != nil {
			t.Errorf("%s the first run: %+v %+v", when, c.Machine, c.Parallel)
		}
		w.Book.View(func(applied engine.Applied, state engine.State) {
			if far := applied.RemoteStandings(state)[0]; !far.On || far.Most != 0 || !strings.Contains(far.String(), "remotes.far.limit is not set") {
				t.Errorf("%s the first run the remote is %s", when, far)
			}
		})
		holds(t, w.Book.StartRemote("rem_1", "far", "", ann), "remotes.far.limit is not set")
		must(t, w.takeSettings(t.Context()))
	}
	w.sets("", "remotes.far.limit=2")
	w.Book.View(func(applied engine.Applied, state engine.State) {
		if far := applied.RemoteStandings(state)[0]; far.Most != 2 {
			t.Errorf("with a running setting alone the remote is %s", far)
		}
	})
}
