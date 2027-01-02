package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAnOperatorSetsShowsAndTakesBackASettingWithOneCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 9\nheavy_gates = 1")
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
	w.refused(`max_stories cannot be "0"`, "setting", "max_stories=0", "nothing anywhere")
	w.ok("setting", "max_stories=0", "--machine", machine, "it is to be removed")
	shows("max_stories on "+quoted+" 0 by "+u.Username+" at .*: it is to be removed", "--machine", machine)
	unusual("max_stories=2", "max_stories=0 "+machine)
	if text := w.ok("status"); !strings.Contains(text, "\nmax_stories 0, takes nothing new\n") || strings.Contains(text, "items at once") {
		t.Errorf("status of a machine that takes nothing new says\n%s", text)
	}
	w.ok("setting", "max_stories=", "--machine", machine, "it stays")
	unusual("max_stories=2")
	w.ok("setting", "max_stories=9", "as usual")
	unusual()

	shows("heavy_gates 1 written in machines.toml$")
	w.ok("setting", "heavy_gates=2", "two are worth it")
	w.ok("setting", "heavy_gates=3", "--machine", machine, "it has many processors")
	shows("heavy_gates 2 by " + u.Username + " at .*: two are worth it")
	shows("heavy_gates on "+quoted+" 3 by "+u.Username+" at .*: it has many processors", "--machine", machine)
	unusual("heavy_gates=2", "heavy_gates=3 "+machine)
	if text := w.ok("status"); !strings.Contains(text, "\nheavy_gates 3\n") {
		t.Errorf("status does not say the number of heavy gates:\n%s", text)
	}
	w.ok("setting", "heavy_gates=", "--machine", machine, "as the others")
	w.ok("setting", "heavy_gates=", "as the file says")
	shows("heavy_gates 1 written in machines.toml$")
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

func TestAnOperatorWhoSaysDedicatedIsToldThatItIsCalledServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	machine, err := os.Hostname()
	w.must(err)
	const renamed = "dedicated is now called server"
	sets := func(value string, told bool, more ...string) {
		t.Helper()
		if said := w.ok(append([]string{"setting", "machine_type=" + value}, more...)...); strings.Contains(said, renamed) != told {
			t.Errorf("machine_type=%s %q is answered:\n%s", value, more, said)
		}
	}
	names := func(when string, want ...string) {
		t.Helper()
		text := w.ok("status")
		if !strings.Contains(text, "\nmachine_type server\n") {
			t.Errorf("%s status does not show the type server:\n%s", when, text)
		}
		var got []string
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, renamed) {
				got = append(got, strings.Join(strings.Fields(line), " "))
			}
		}
		if !slices.EqualFunc(got, want, strings.HasPrefix) {
			t.Errorf("%s status names %q, and not %q", when, got, want)
		}
	}
	sets("dedicated", true, "they only do stories")
	sets("dedicated", true, "--machine", machine, "it only does stories")
	names("with the old name in both,", "machine_type server by ", "machine_type on "+machine+" server by ")
	sets("server", false, "the new name")
	names("with the old name in that of the machine,", "machine_type on "+machine+" server by ")
	sets("server", false, "--machine", machine, "the new name")
	names("with the new name in both,")
}

func TestTheLogShowsWhichSettingsAnApplyEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 9")
	machine, err := os.Hostname()
	w.must(err)
	w.ok("setting", "max_stories=2", "it is hot")
	w.ok("setting", "max_stories=3", "--machine", machine, "it bears more")
	w.ok("setting", "machine_type=dedicated", "it only does stories")
	w.ok("setting", "parallel.limit=7", "no more")
	w.edit("machines.toml", "max_stories = 9", "max_stories = 8")
	w.commit(w.factory, "Another number")
	w.ok("apply")

	log := w.ok("log")
	ended := regexp.MustCompile(`(?m)^.*running\.set.*to not set.*$`).FindAllString(log, -1)
	if len(ended) != 1 {
		t.Fatalf("the log shows %d ends of settings:\n%s", len(ended), log)
	}
	for _, want := range []string{"max_stories from 2 to not set", "commit " + w.git(w.factory, "rev-parse", "HEAD")[:12] + " changes machines.toml"} {
		if !strings.Contains(ended[0], want) {
			t.Errorf("the log does not say %q: %s", want, ended[0])
		}
	}
	for _, other := range []string{"parallel.limit", "machine_type", "max_stories on "} {
		if strings.Contains(ended[0], other) {
			t.Errorf("the log says that %s ended: %s", other, ended[0])
		}
	}
	if _, after, _ := strings.Cut(log, "applied commit "+w.git(w.factory, "rev-parse", "HEAD")); !strings.Contains(after, ended[0]) {
		t.Errorf("the end of the settings is not after the apply:\n%s", log)
	}
	if out := w.ok("setting"); !regexp.MustCompile(`(?m)^ *max_stories +8 +written in machines\.toml$`).MatchString(out) || !regexp.MustCompile(`(?m)^ *parallel\.limit +7 +by `).MatchString(out) {
		t.Errorf("setting says\n%s", out)
	}
}

func TestStatusNamesASettingThatACommitEndedUntilSomebodyHasSeenIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 9")
	u, err := user.Current()
	w.must(err)
	machine, err := os.Hostname()
	w.must(err)
	applies := func(from, to string) string {
		t.Helper()
		w.edit("machines.toml", from, to)
		w.commit(w.factory, "Other machines")
		w.ok("apply")
		return w.git(w.factory, "rev-parse", "HEAD")
	}
	type end struct {
		commit   string
		settings []engine.EndedSetting
	}
	names := func(when string, want ...end) (events []string) {
		t.Helper()
		text, now := w.ok("status"), w.status().EndedSettings
		if len(now) != len(want) || strings.Count(text, " ended these running settings at ") != len(want) {
			t.Fatalf("%s status names %+v, and not %+v:\n%s", when, now, want, text)
		}
		for i, e := range now {
			if e.Commit != want[i].commit || !slices.Equal(e.Settings, want[i].settings) {
				t.Errorf("%s status names %+v, and not %+v", when, e, want[i])
			}
			lines := fmt.Sprintf("commit %.12s ended these running settings at %s:\n", e.Commit, clock(e.At))
			for _, s := range want[i].settings {
				of := "for the factory"
				if s.Machine != "" {
					of = "on " + s.Machine
				}
				lines += "  " + s.Key + " " + of + ", which was " + s.Value + "\n"
			}
			event := fmt.Sprint(e.Event)
			if lines += "  satelle seen " + event + "\n"; !strings.Contains(text, lines) {
				t.Errorf("%s status does not hold\n%s\nbut\n%s", when, lines, text)
			}
			events = append(events, event)
		}
		return events
	}
	w.ok("setting", "max_stories=2", "it is hot")
	w.ok("setting", "max_stories=0", "--machine", machine, "it is to be mended")
	w.ok("setting", "heavy_gates=3", "--machine", machine, "it bears more")
	w.ok("setting", "machine_type=server", "they only do stories")
	w.ok("setting", "heavy_gates=", "--machine", machine, "as the others")
	names("after one was taken back by hand")

	first := end{applies("max_stories = 9", fmt.Sprintf("max_stories = 8\n[machines.%q]\nmax_stories = 7", machine)),
		[]engine.EndedSetting{{Key: "max_stories", Value: "2"}, {Key: "max_stories", Machine: machine, Value: "0"}}}
	names("after an apply that ended two", first)
	applies("max_stories = 7", "max_stories = 7\nalias = \"desk\"")
	names("after an apply that ended none", first)
	second := end{applies("max_stories = 8", "max_stories = 8\nmachine_type = \"balanced\""), []engine.EndedSetting{{Key: "machine_type", Value: "server"}}}
	names("after one more that ended one", first, second)
	for range 2 {
		w.serve()
		w.until("the factory is served", func() bool { return w.status().Serving })
		names("while it is served", first, second)
		w.stop()
	}
	events := names("after a restart", first, second)

	w.ok("seen", events[0])
	names("after the first was seen", second)
	w.refused("event "+events[0]+" is nothing that waits to be seen", "seen", events[0])
	w.env = append(slices.Clone(w.env), "CLAUDECODE=1")
	w.ok("seen", events[1])
	names("after both were seen")

	log := w.ok("log")
	for by, commit := range map[string]string{u.Username: first.commit, "claude as orchestrator": second.commit} {
		if !regexp.MustCompile(`(?m)^.*\d\d:\d\d.* ` + by + ` .*running\.seen .*the end of the running settings by commit ` + commit[:12] + ` was seen`).MatchString(log) {
			t.Errorf("the log does not say that %s saw the end by %.12s, and when:\n%s", by, commit, log)
		}
	}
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
	w.write(w.path("machines.toml"), "max_stories = 4\n[machines.nut]\nalias = \"desk\"\ndynamic = \"seldom\"\n")
	w.write(w.path("remotes.toml"), "[remotes.far]\non = false\nlimit = 1\n")
	w.commit(w.factory, "Old keys")
	w.ok("apply")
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
	want := []string{"note: machines.toml: machines.nut.dynamic" + instead,
		"note: remotes.toml has no effect: a pool of machines is named in the table pool. Take it out, with the scripts and secrets that only it names",
		"note: satelle.toml: machine.items" + instead,
		"note: satelle.toml: machine.load" + typed, "note: satelle.toml: machine.pressure" + typed}
	if got := notes(); !slices.Equal(got, want) {
		t.Errorf("before the values are taken over check says %q", got)
	}
	w.ok("apply")
	w.ok("setting", "max_stories=3", "--machine", "desk", "it is hot")
	if got := notes(); !slices.Equal(got, want) {
		t.Errorf("after they are taken over check says\n%s", strings.Join(got, "\n"))
	}
}

func TestTheOldSettingsOfAMachineAreRefusedAndOnlyTheLogStillShowsThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4\n", "")
	f, err := host.Open(w.factory)
	w.must(err)
	satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	w.must(f.Book.TakeRunning([]engine.RunningChange{{Key: "machine.items", To: "9"}, {Key: "machine.dynamic", To: "false"}, {Key: "machine.load.cpu", To: "1"}, {Key: "machine.pressure.cpu", To: "1"}, {Key: "remotes.far.on", To: "false"}, {Key: "remotes.far.limit", To: "3"}}, "taken over from satelle.toml", satelle))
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
	if regexp.MustCompile(`machine\.(items|dynamic|load|pressure)|remotes`).MatchString(out) || !strings.Contains(out, "\nmachine_type balanced\n") || !strings.Contains(out, "\nmax_stories dynamic\n") {
		t.Errorf("setting and status say\n%s", out)
	}
	if log := w.ok("log"); !strings.Contains(log, "machine.items from not set to 9, machine.dynamic from not set to false, machine.load.cpu from not set to 1, machine.pressure.cpu from not set to 1, remotes.far.on from not set to false, remotes.far.limit from not set to 3") {
		t.Errorf("the log says\n%s", log)
	}
}

func TestAMachineThatJoinedBeforeIsCalledByItsNumberInStatusSettingAndLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const full = "corner-shop-box-three--abcdefghij-01234"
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

func TestSatelleHasNoCommandForRemotes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, args := range [][]string{{"remote", "start", "far"}, {"remote", "stop", "rem_1"}, {"remote", "off"}, {"remote", "on"}} {
		w.refused("satelle COMMAND", args...)
	}
	if help := w.ok("help"); regexp.MustCompile(`(?m)^ *remote\b`).MatchString(help) {
		t.Errorf("help names a command remote:\n%s", help)
	}
}

func TestALedgerWithRemotesFromBeforeIsReadAndOnlyTheLogStillShowsThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	me, err := factory.Username()
	w.must(err)
	person, satelle := engine.Actor{Name: me, Kind: ledger.KindPerson}, engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	f, err := host.Open(w.factory)
	w.must(err)
	var set map[string]any
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		text, err := json.Marshal(applied.Sets[applied.Current])
		w.must(err)
		w.must(json.Unmarshal(text, &set))
	})
	set["Remotes"] = map[string]any{"far": map[string]any{"Check": "c", "Start": "s", "Stop": "e", "Most": 2, "Life": "2s", "Tries": 2}}
	w.must(f.Book.Note(engine.OpApplied, "with-remotes", map[string]any{"Version": "with-remotes", "Set": set}, person))
	w.must(f.Book.TakeRunning([]engine.RunningChange{{Key: "remotes.far.limit", To: "2"}, {Key: "remotes.far.on", To: "true"}}, "taken over from satelle.toml", satelle))
	for _, e := range []struct {
		op, id string
		says   map[string]any
	}{
		{"remote.started", "rem_1", map[string]any{"Name": "far", "Version": "with-remotes", "Reason": "work waits"}},
		{"remote.joined", "rem_1", map[string]any{"Host": "host 7"}},
		{"remote.ending", "rem_1", map[string]any{"Reason": "it had no work"}},
		{"remote.fault", "rem_1", map[string]any{"Reason": "the provider is down"}},
		{"remote.ended", "rem_1", map[string]any{"Reason": "it had no work"}},
		{"remote.started", "rem_2", map[string]any{"Name": "far", "Version": "with-remotes", "Reason": "more work waits"}},
		{"remote.joined", "rem_2", map[string]any{"Host": "host 8"}},
		{"remote.looked", "rem_2", map[string]any{"Gate": 7}},
		{"remote.switched", "", map[string]any{"Off": true, "Reason": "too dear"}},
	} {
		w.must(f.Book.Note(e.op, e.id, e.says, satelle))
	}
	w.must(f.Close())
	f, err = host.Open(w.factory)
	w.must(err)
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if applied.Current != "with-remotes" {
			t.Errorf("the ledger is read up to the set %s", applied.Current)
		}
	})
	w.must(f.Close())
	for _, change := range []string{"remotes.far.on=true", "remotes.far.on=", "remotes.far.limit=1", "remotes.far.limit="} {
		key, _, _ := strings.Cut(change, "=")
		w.refused(`"`+key+`" is no running setting: they are max_stories, machine_type, heavy_gates, parallel.limit`, "setting", change, "why")
	}
	for _, args := range [][]string{{"status"}, {"setting"}} {
		if out := w.ok(args...); regexp.MustCompile(`remotes|rem_[12]`).MatchString(out) {
			t.Errorf("%v names a remote:\n%s", args, out)
		}
	}
	log := w.ok("log")
	for _, want := range []string{`remote\.started .*work waits`, `remote\.joined\b`, `remote\.ending .*it had no work`, `remote\.fault .*the provider is down`, `rem_2 .*remote\.looked`, `remote\.ended `, `remote\.switched .*too dear`, `running\.taken .*remotes\.far\.limit from not set to 2`} {
		if !regexp.MustCompile(want).MatchString(log) {
			t.Errorf("the log does not show %q:\n%s", want, log)
		}
	}
}
