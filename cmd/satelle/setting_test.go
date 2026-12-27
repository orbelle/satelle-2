package main

import (
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAnOperatorSetsShowsAndTakesBackASettingWithOneCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 9")
	u, err := user.Current()
	w.must(err)
	machine, err := os.Hostname()
	w.must(err)
	shows := func(line string, args ...string) {
		t.Helper()
		if out := w.ok(append([]string{"setting"}, args...)...); !regexp.MustCompile(`(?m)^ *` + strings.ReplaceAll(line, " ", " +")).MatchString(out) {
			t.Errorf("setting %v does not show %q:\n%s", args, line, out)
		}
	}
	unusual := func(want ...string) {
		t.Helper()
		var got []string
		text := w.ok("status")
		for _, s := range w.status().Settings {
			got = append(got, strings.TrimSpace(s.Key+"="+s.Value+" "+s.Machine))
			if s.By != u.Username || s.At == nil || !strings.Contains(text, "by "+u.Username+" at "+clock(*s.At)+": "+s.Reason) {
				t.Errorf("status does not say who set %+v and when:\n%s", s, text)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("status lists the settings %q, and not %q", got, want)
		}
	}
	shows("max_stories 9 written in machines.toml$")
	shows("parallel.limit not set as usual")
	w.refused("needs a reason", "setting", "max_stories=2")
	w.refused("satelle COMMAND", "setting", "max_stories")
	w.refused("max_stories cannot be", "setting", "max_stories=none", "why")

	w.refused("max_stories cannot be 10: the most is 9, the number in machines.toml", "setting", "max_stories=10", "more")

	w.ok("setting", "max_stories=2", "it", "is", "hot")
	w.ok("setting", "max_stories=3", "--machine", machine, "it bears more")
	quoted := regexp.QuoteMeta(machine)
	shows("max_stories 2 by " + u.Username + " at .*: it is hot")
	shows("max_stories on " + quoted + " 3 by " + u.Username + " at .*: it bears more")
	shows("max_stories on "+quoted+" 3 by", "--machine", machine)
	unusual("max_stories=2", "max_stories=3 "+machine)
	if s := w.status(); s.Items != 3 {
		t.Errorf("the machine takes %d", s.Items)
	}

	w.ok("setting", "max_stories=", "--machine", machine, "it is hot too")
	unusual("max_stories=2")
	w.refused("is not set, so there is nothing to take back", "setting", "max_stories=", "--machine", machine, "again")
	w.ok("setting", "max_stories=9", "as usual")
	unusual()

	log := w.ok("log")
	for _, want := range []string{"running.set max_stories from not set to 2 ", "running.set max_stories on " + machine + " from 3 to not set ",
		"running.set max_stories from 2 to 9 "} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not hold %q:\n%s", want, log)
		}
	}
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1", "SATELLE_SESSION=s")
	w.refused("this is an agent's session", "setting", "max_stories=2", "why")
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("needs a reason", "setting", "max_stories=2")
	shows("max_stories 9 by " + u.Username)
	w.orchestrates(machine)
}

func (w *world) orchestrates(machine string) {
	w.t.Helper()
	w.ok("setting", "max_stories=6", "there is room")
	w.ok("setting", "max_stories=5", "it is hot")
	w.ok("setting", "max_stories=7", "--machine", machine, "it bears more")
	if s := w.status(); s.Items != 7 {
		w.t.Errorf("the machine takes %d", s.Items)
	}
	w.ok("setting", "max_stories=", "--machine", machine, "it is hot too")
	if s := w.status(); s.Items != 5 {
		w.t.Errorf("after its own value was taken back the machine takes %d", s.Items)
	}
	log := w.ok("log")
	for _, want := range []string{"max_stories from 6 to 5 .*it is hot", "max_stories on " + regexp.QuoteMeta(machine) + " from not set to 7 .*it bears more",
		"max_stories on " + regexp.QuoteMeta(machine) + " from 7 to not set .*it is hot too"} {
		if !regexp.MustCompile(`(?m)^.*claude as orchestrator .*running\.set +` + want).MatchString(log) {
			w.t.Errorf("the log does not name the orchestrator with %q:\n%s", want, log)
		}
	}
}

func TestCheckNamesEachKeyOfTheFilesThatHasNoEffect(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.edit("satelle.toml", "[machine]\n", "[machine]\nitems = -7\nroom_after = \"15m\"\nload = { cpu = \"hot\", colour = 1 }\n[machine.pressure]\nio = -1\n")
	w.write(w.path("machines.toml"), "max_stories = 4\n[machines.nuc]\nalias = \"desk\"\ndynamic = \"seldom\"\n")
	w.rents("on = false\n", "")
	notes := func() (of []string) {
		t.Helper()
		out := w.ok("check")
		if !strings.HasSuffix(out, " can be applied") {
			t.Errorf("check says %s", out)
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "no effect") {
				of = append(of, line)
			}
		}
		slices.Sort(of)
		return of
	}
	const instead = " has no effect: take it out, and use max_stories in machines.toml or with satelle setting"
	const typed = " has no effect: take it out, and use machine_type in machines.toml or with satelle setting"
	old := []string{"note: machines.toml: machines.nuc.dynamic" + instead, "note: satelle.toml: machine.items" + instead,
		"note: satelle.toml: machine.load" + typed, "note: satelle.toml: machine.pressure" + typed}
	if got := notes(); !slices.Equal(got, old) {
		t.Errorf("before the values are taken over check says %q", got)
	}
	w.ok("apply")
	w.ok("setting", "max_stories=3", "--machine", "desk", "it is hot")
	want := []string{
		old[0],
		"note: remotes.toml: remotes.far.on has no effect: take it out, and change remotes.far.on with satelle setting",
		old[1],
		old[2],
		old[3],
	}
	if got := notes(); !slices.Equal(got, want) {
		t.Errorf("after they are taken over check says\n%s", strings.Join(got, "\n"))
	}
	all := w.status().Remotes.Names
	if i := slices.IndexFunc(all, func(r engine.RemoteStanding) bool { return r.Name == "far" }); all[i].On || all[i].Most != 1 {
		t.Errorf("after they are taken over the remote is %+v", all[i])
	}
}

func TestTheOldSettingsOfAMachineAreRefusedAndOnlyTheLogStillShowsThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4\n", "")
	f, err := host.Open(w.factory)
	w.must(err)
	satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	w.must(f.Book.TakeRunning([]engine.RunningChange{{Key: "machine.items", To: "9"}, {Key: "machine.dynamic", To: "false"}, {Key: "machine.load.cpu", To: "1"}, {Key: "machine.pressure.cpu", To: "1"}}, "taken over from satelle.toml", satelle))
	w.must(f.Close())
	for _, change := range []string{"machine.items=2", "machine.items=", "machine.dynamic=true", "machine.dynamic="} {
		key, _, _ := strings.Cut(change, "=")
		w.refused(key+" is no running setting any more: max_stories says how many stories a machine takes, and -1 leaves it to the load", "setting", change, "why")
	}
	for _, key := range []string{"machine.load.cpu", "machine.load.memory", "machine.load.pressure.cpu", "machine.load.pressure.memory", "machine.load.pressure.io", "machine.load.down", "machine.load.up",
		"machine.pressure.cpu", "machine.pressure.memory", "machine.pressure.io"} {
		for _, value := range []string{"5", ""} {
			w.refused(key+" is no running setting any more: machine_type says by which limits the load of a machine is judged", "setting", key+"="+value, "why")
		}
	}
	out := w.ok("setting") + w.ok("status")
	if regexp.MustCompile(`machine\.(items|dynamic|load|pressure)`).MatchString(out) || !strings.Contains(out, "\nmachine_type balanced\n") || !strings.Contains(out, "\nmax_stories dynamic\n") {
		t.Errorf("setting and status say\n%s", out)
	}
	if log := w.ok("log"); !strings.Contains(log, "machine.items from not set to 9, machine.dynamic from not set to false, machine.load.cpu from not set to 1, machine.pressure.cpu from not set to 1") {
		t.Errorf("the log says\n%s", log)
	}
}

func TestAMachineThatJoinedBeforeIsCalledByItsNumberInStatusSettingAndLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const full = "satelle-factory-box-three--dtqnpw443f-d5b99f"
	w.write(w.path("runtime/joined.json"), `{"Server":"`+nowhere+`","Name":"trial","Hosts":[{"id":53,"machine":"`+full+`","this":true,"prime":true,"offer":{"items":4}}]}`)
	w.ok("setting", "max_stories=2", "--machine", "m53", "it is hot")
	for _, c := range []struct{ said, want string }{
		{w.ok("setting", "--machine", "m53"), `(?m)^ *max_stories +on ` + full + ` +2 +.*: it is hot$`},
		{w.ok("status"), `(?m)^ *` + full + ` +m53 `},
		{w.ok("log"), `running\.set max_stories on m53 from not set to 2 `},
	} {
		if !regexp.MustCompile(c.want).MatchString(c.said) {
			t.Errorf("nothing says %q:\n%s", c.want, c.said)
		}
	}
}

func TestACommitSetsTheLimitOfARemoteAndSettingSaysWhereItComesFrom(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("runtime/joined.json"), `{"Server":"`+nowhere+`","Name":"trial","Hosts":[{"id":1,"this":true,"prime":true}]}`)
	w.rents("", "")
	w.ok("setting", "max_stories=2", "it is hot")
	says := func(status, setting string) {
		t.Helper()
		if out := w.ok("status"); !strings.Contains(out, "far is on, and has "+status) {
			t.Errorf("status does not say %q:\n%s", status, out)
		}
		if out := w.ok("setting"); !regexp.MustCompile(`(?m)^ *remotes\.far\.limit +` + setting).MatchString(out) {
			t.Errorf("setting does not say %q:\n%s", setting, out)
		}
	}
	limits := func(from, to string) {
		t.Helper()
		w.edit("remotes.toml", "limit = "+from, "limit = "+to)
		w.commit(w.factory, "Another limit")
	}
	w.ok("remote", "start", "far")
	w.refused("has 1 of 1 machines", "remote", "start", "far")
	says("1 of 1 machines by remotes.toml", `1 +written in remotes\.toml$`)

	limits("1", "3")
	says("1 of 1 machines by remotes.toml", `1 +written in remotes\.toml$`)
	w.ok("apply")
	says("1 of 3 machines by remotes.toml", `3 +written in remotes\.toml$`)
	w.ok("remote", "start", "far")

	w.refused("remotes.far.limit cannot be 4: the most is 3, the number in remotes.toml", "setting", "remotes.far.limit=4", "more")
	w.ok("setting", "remotes.far.limit=2", "too dear")
	says("2 of 2 machines by a running setting", `2 +running setting, by .*: too dear$`)
	w.refused("has 2 of 2 machines", "remote", "start", "far")

	limits("3", "1")
	w.ok("apply")
	says("2 of 1 machines by remotes.toml", `1 +written in remotes\.toml, and the running setting 2 is above it$`)
	for _, s := range w.status().Settings {
		if s.Key == "remotes.far.limit" {
			t.Errorf("status lists the running setting that is not in force: %+v", s)
		}
	}
}
