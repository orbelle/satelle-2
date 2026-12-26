package main

import (
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestAnOperatorSetsShowsAndTakesBackASettingWithOneCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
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
	shows("machine.items 4 written in satelle.toml")
	shows("machine.dynamic true as usual")
	shows("parallel.limit not set as usual")
	w.refused("needs a reason", "setting", "machine.items=2")
	w.refused("satelle COMMAND", "setting", "machine.items")
	w.refused("machine.items cannot be", "setting", "machine.items=none", "why")

	w.ok("setting", "machine.items=2", "it", "is", "hot")
	w.ok("setting", "machine.items=3", "--machine", machine, "it bears more")
	quoted := regexp.QuoteMeta(machine)
	shows("machine.items 2 by " + u.Username + " at .*: it is hot")
	shows("machine.items on " + quoted + " 3 by " + u.Username + " at .*: it bears more")
	shows("machine.items on "+quoted+" 3 by", "--machine", machine)
	unusual("machine.items=2", "machine.items=3 "+machine)
	if s := w.status(); s.Items != 3 {
		t.Errorf("the machine takes %d", s.Items)
	}

	w.ok("setting", "machine.items=", "--machine", machine, "it is hot too")
	unusual("machine.items=2")
	w.refused("is not set, so there is nothing to take back", "setting", "machine.items=", "--machine", machine, "again")
	w.ok("setting", "machine.items=1", "machine.dynamic=true", "as usual")
	unusual()

	log := w.ok("log")
	for _, want := range []string{"running.taken machine.items from not set to 4 ", "running.set machine.items from 4 to 2 ", "running.set machine.items on " + machine + " from 3 to not set ",
		"running.set machine.items from 2 to 1, machine.dynamic from not set to true "} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not hold %q:\n%s", want, log)
		}
	}
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1", "SATELLE_SESSION=s")
	w.refused("this is an agent's session", "setting", "machine.items=2", "why")
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("needs a reason", "setting", "machine.items=2")
	shows("machine.items 1 by " + u.Username)
	w.orchestrates(machine)
}

func (w *world) orchestrates(machine string) {
	w.t.Helper()
	w.ok("setting", "machine.items=6", "there is room")
	w.ok("setting", "machine.items=5", "it is hot")
	w.ok("setting", "machine.items=7", "--machine", machine, "it bears more")
	if s := w.status(); s.Items != 7 {
		w.t.Errorf("the machine takes %d", s.Items)
	}
	w.ok("setting", "machine.items=", "--machine", machine, "it is hot too")
	if s := w.status(); s.Items != 5 {
		w.t.Errorf("after its own value was taken back the machine takes %d", s.Items)
	}
	log := w.ok("log")
	for _, want := range []string{"machine.items from 6 to 5 .*it is hot", "machine.items on " + regexp.QuoteMeta(machine) + " from not set to 7 .*it bears more",
		"machine.items on " + regexp.QuoteMeta(machine) + " from 7 to not set .*it is hot too"} {
		if !regexp.MustCompile(`(?m)^.*claude as orchestrator .*running\.set +` + want).MatchString(log) {
			w.t.Errorf("the log does not name the orchestrator with %q:\n%s", want, log)
		}
	}
}

func TestCheckNamesEachKeyOfTheFilesThatHasNoEffect(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("machines.toml"), "[machines.nuc]\nalias = \"desk\"\ndynamic = false\n")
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
	if got := notes(); len(got) != 0 {
		t.Errorf("before they are taken over check says %q", got)
	}
	w.ok("setting", "machine.dynamic=true", "--machine", "desk", "it is judged again")
	want := []string{
		"note: machines.toml: machines.nuc.dynamic has no effect: take it out, and change machine.dynamic with satelle setting",
		"note: remotes.toml: remotes.far.on has no effect: take it out, and change remotes.far.on with satelle setting",
		"note: satelle.toml: machine.items has no effect: take it out, and change machine.items with satelle setting",
	}
	if got := notes(); !slices.Equal(got, want) {
		t.Errorf("after they are taken over check says\n%s", strings.Join(got, "\n"))
	}
	all := w.status().Remotes.Names
	if i := slices.IndexFunc(all, func(r engine.RemoteStanding) bool { return r.Name == "far" }); all[i].On || all[i].Most != 1 {
		t.Errorf("after they are taken over the remote is %+v", all[i])
	}
}

func TestACommitSetsTheLimitOfARemoteAndSettingSaysWhereItComesFrom(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("runtime/joined.json"), `{"Server":"`+nowhere+`","Name":"trial","Hosts":[{"id":1,"this":true,"prime":true}]}`)
	w.rents("", "")
	w.ok("setting", "machine.items=2", "it is hot")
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
