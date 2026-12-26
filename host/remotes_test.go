package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	farKey   = "the-key-for-work-of-far-1618"
	farToken = "the-token-of-far-3141"
)

const farAway = `
[remotes.far]
check = "far-check"
start = "far-start"
stop = "far-stop"
key = "FAR_KEY"
secrets = ["FAR_TOKEN"]
most = 1
after = "1s"
idle = "4s"
life = "1h"
silent = "1h"
every = "1s"
limit = "30s"
tries = 1
[secrets.FAR_KEY]
command = "far-key"
[secrets.FAR_TOKEN]
command = "far-token"
`

var passed = strings.NewReplacer("key = \"FAR_KEY\"\n", "", "[secrets.FAR_KEY]\ncommand = \"far-key\"\n", "").Replace(farAway)

func farScripts(more ...string) map[string]string {
	scripts := map[string]string{
		"far-key": "echo " + farKey + "\n", "far-token": "echo " + farToken + "\n",
		"far-check": "echo \"check $SATELLE_REMOTE $SATELLE_REMOTE_ITEMS\" >> $stage/calls\npwd >> $stage/at\ntest -e $stage/there-$SATELLE_REMOTE\n",
		"far-start": "echo \"start $SATELLE_REMOTE\" >> $stage/calls\ntouch $stage/there-$SATELLE_REMOTE\n",
		"far-stop":  "echo \"stop $SATELLE_REMOTE\" >> $stage/calls\nrm -f $stage/there-$SATELLE_REMOTE\n",
		"hold":      hold, "look": "true\n",
	}
	for i := 0; i < len(more); i += 2 {
		scripts[more[i]] = more[i+1]
	}
	return scripts
}

func remoteScripts() map[string]string {
	scripts := map[string]string{}
	for name, text := range farScripts() {
		scripts["scripts/"+name] = "#!/bin/sh\n" + text
	}
	return scripts
}

func (s *site) far(n int, config string, more ...string) *fleet {
	return s.fleet(n, config+"[people]\nann = []\n", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, farScripts(more...))
}

func (m *member) remotesNow() (all []engine.RemoteRun) {
	m.Book.View(func(_ engine.Applied, state engine.State) {
		for _, r := range state.Remotes {
			all = append(all, *r)
		}
	})
	slices.SortFunc(all, func(a, b engine.RemoteRun) int { return a.Started.Compare(b.Started) })
	return all
}

func (m *member) firstRemote(what string, is func(engine.RemoteRun) bool) (r engine.RemoteRun) {
	m.t.Helper()
	m.until("the first remote "+what, func() bool {
		all := m.remotesNow()
		if len(all) != 0 {
			r = all[0]
		}
		return len(all) != 0 && is(r)
	})
	return r
}

func (fl *fleet) calls(does, id string) int {
	data, _ := os.ReadFile(filepath.Join(fl.stage, "calls"))
	return len(regexp.MustCompile("(?m)^"+does+" "+id).FindAllString(string(data), -1))
}

func (fl *fleet) comesAs(id string) *member {
	fl.t.Helper()
	w := fl.hosts[0].clone()
	git(fl.t, w.child, "remote", "set-url", "origin", fl.bare)
	m := fl.member(w, true)
	_, err := m.Join(fl.t.Context(), m.server, "")
	must(fl.t, err)
	m.remoteID = id
	m.serve()
	return m
}

func inRemotesFile(config string) (remotes, rest string) {
	remotes, rest, _ = strings.Cut(config, "[secrets.")
	return strings.NewReplacer("\nmost = ", "\nlimit = ", "\nlimit = ", "\nscript_time = ").Replace(remotes), "[secrets." + rest
}

func TestCheckRefusesARemoteThatIsNotWhole(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	path := filepath.Join(w.Root, folder, configFile)
	config := read(t, w.Root, filepath.Join(folder, configFile))
	for name, text := range farScripts() {
		write(t, filepath.Join(w.Root, folder, "scripts", name), text)
		must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts", name), 0o755))
	}
	for _, file := range []string{configFile, remotesFile} {
		most, limit := "most", "limit"
		puts := func(text string) { write(t, path, config+text) }
		if file == remotesFile {
			most, limit = "limit", "script_time"
			puts = func(text string) {
				remotes, rest := inRemotesFile(text)
				write(t, path, config+rest)
				write(t, filepath.Join(w.Root, folder, remotesFile), remotes)
			}
		}
		puts(farAway)
		_, err := Check(w.Root)
		must(t, err)
		puts(passed)
		if _, err := Check(w.Root); err != nil {
			t.Errorf("%s: a remote without a key is refused: %v", file, err)
		}
		refuses := func(from, to, want string) {
			t.Helper()
			if !strings.Contains(farAway, from) {
				t.Fatalf("there is no %s", from)
			}
			puts(strings.Replace(farAway, from, to, 1))
			if _, err := Check(w.Root); err == nil || !strings.Contains(err.Error(), file+": remotes.far"+want) {
				t.Errorf("%s: with %q for %q: %v", file, to, from, err)
			}
		}
		called := func(key string) string {
			switch key {
			case "most":
				return most
			case "limit":
				return limit
			}
			return key
		}
		for _, line := range strings.Split(strings.TrimSpace(farAway), "\n")[1:14] {
			if key, _, _ := strings.Cut(line, " "); key != "secrets" && key != "key" && key != "most" {
				refuses(line+"\n", "", "."+called(key)+" is missing")
			}
		}
		for _, key := range []string{`after = "1s"`, `idle = "4s"`, `silent = "1h"`, `every = "1s"`, `limit = "30s"`} {
			name, _, _ := strings.Cut(key, " ")
			refuses(key, name+` = "0s"`, "."+called(name)+" is missing")
		}
		for _, none := range []string{"", "most = 0\n"} {
			puts(strings.Replace(farAway, "most = 1\n", none, 1))
			if _, err := Check(w.Root); err != nil {
				t.Errorf("%s: a remote with %q for its number of machines is refused: %v", file, none, err)
			}
		}
		refuses("most = 1", "most = -1", "."+most+" is missing")
		refuses("tries = 1", "tries = -1", ".tries is missing")
		refuses("tries = 1", "tries = 1\nitems = 0", ".items is 0, and it must be at least 1")
		refuses("tries = 1", "tries = 1\nitems = -1", ".items is -1, and it must be at least 1")
		puts(limitedTo(1, farAway))
		if _, err := Check(w.Root); err != nil {
			t.Errorf("%s: a remote for one item is refused: %v", file, err)
		}
		refuses(`life = "1h"`, `life = "30s"`, ".life is 30s, and it must be longer than "+limit+",")
		refuses(`stop = "far-stop"`, `stop = "nothing"`, ` names script "nothing"`)
		refuses(`key = "FAR_KEY"`, `key = "OTHER"`, ` names secret "OTHER"`)
		refuses(`["FAR_TOKEN"]`, `["OTHER"]`, ` names secret "OTHER"`)
		puts(strings.Replace(farAway, "tries = 1\n", "tries = 1\nby = [\"nobody\"]\n", 1))
		if notes, err := Check(w.Root); err != nil || !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, file+": remotes.far is for nobody") }) {
			t.Errorf("%s: %v %v", file, notes, err)
		}
	}
	remotes, _ := inRemotesFile(farAway)
	write(t, filepath.Join(w.Root, folder, remotesFile), remotes+"most = 1\n")
	_, err := Check(w.Root)
	holds(t, err, "remotes.toml: unknown key remotes.far.most")
}

func TestCheckFailsForALabelThatNoMachineAndNoRemoteHas(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	files := map[string]string{configFile: read(t, w.Root, filepath.Join(folder, configFile)) + labelled(farAway, "heavy")}
	for name, text := range farScripts() {
		files["scripts/"+name] = "#!/bin/sh\n" + text
	}
	w.put(files)
	const step = "command = \"small\"\n"
	w.edit("workflows/small.toml", step, step+"labels = [\"heavy\"]\n")
	if _, err := Check(w.Root); err != nil {
		t.Errorf("a label that a remote has: %v", err)
	}
	w.edit("workflows/small.toml", "heavy", "havy")
	if _, err := Check(w.Root); err == nil || !strings.Contains(err.Error(), `step first: it names label "havy", which no machine and no remote has`) {
		t.Errorf("a label that nothing has: %v", err)
	}
	w.put(map[string]string{machinesFile: "[machines.nuc]\nlabels = [\"havy\"]\n"})
	if _, err := Check(w.Root); err != nil {
		t.Errorf("a label that only a machine has: %v", err)
	}
}

func labelled(remote string, labels ...string) string {
	return strings.Replace(remote, "most = ", fmt.Sprintf("labels = [\"%s\"]\nmost = ", strings.Join(labels, "\", \"")), 1)
}

func TestAStepWithALabelIsDoneByTheRemoteThatIsStartedForIt(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(1, strings.Replace(labelled(farAway, "heavy"), `idle = "4s"`, `idle = "1h"`, 1)+"[people]\nann = []\n", map[string]string{
		"small.toml": strings.Replace(twoSteps, "command = \"hold\"\n", "command = \"hold\"\nlabels = [\"heavy\"]\ngates = [\"seen\"]\n", 1),
		"plain.toml": strings.Replace(twoSteps, "name = \"small\"", "name = \"plain\"", 1), "rules.toml": seen}, farScripts())
	a := fl.hosts[0]
	const waits = "waits for a machine with the label heavy: "
	a.raise("sto_1")
	a.waits("sto_1", waits, noLabel)
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	if r.Name != "far" || !strings.Contains(r.Reason, "sto_1 waits since") || !strings.Contains(r.Reason, waits) {
		t.Errorf("it is started because %q", r.Reason)
	}
	fl.comesAs(r.ID)
	a.until("the first step is at work", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first story ends", func() bool { return a.ended("sto_1") })
	did := func(id string) (all []string) {
		for _, d := range a.did(id, engine.OpStarted) {
			all = append(all, strings.TrimSpace(d.Step+" "+d.Gate)+" on "+d.Worker)
		}
		return all
	}
	if got, want := did("sto_1"), []string{"first on host 2", "first seen on host 2", "second on host 1"}; !slices.Equal(got, want) {
		t.Errorf("the story was done by %q, and not by %q", got, want)
	}
	for _, id := range []string{"sto_2", "sto_3"} {
		must(t, a.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "plain"}, ann))
	}
	a.until("one of two stories without a label waits beside a free machine that has one", func() bool {
		return slices.ContainsFunc([]string{"sto_2", "sto_3"}, func(id string) bool {
			found, ok := a.obstacleOf(id)
			return ok && strings.Contains(found.why, onlyLabel)
		})
	})
	for _, id := range []string{"sto_2", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
		a.until(id+" ends", func() bool { return a.ended(id) })
		if got := strings.Join(did(id), ", "); strings.Contains(got, "host 2") {
			t.Errorf("work without a label was given to the machine with one: %s", got)
		}
	}
	if all := a.remotesNow(); len(all) != 1 {
		t.Errorf("a remote was started for work that it may not take: %+v", all)
	}
}

func TestARemoteIsStartedOnlyForWorkThatNoMachineHasRoomFor(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, strings.Replace(farAway, `after = "1s"`, `after = "4s"`, 1))
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	must(t, a.Book.Create("sto_none", engine.Created{Title: "no repository"}, ann))
	a.until("the item with no repository waits", func() bool { return a.waitsSince("sto_none", 6*time.Second) })
	if len(a.remotesNow()) != 0 {
		t.Fatalf("AC2: a remote was started for an item that no other machine can do: %+v", a.remotesNow())
	}
	raised := time.Now()
	a.raise("sto_2")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	if r.Started.Before(raised.Add(4*time.Second)) || !strings.Contains(r.Reason, "sto_2") || !strings.Contains(r.Reason, "works on 1 of 1 items") || r.Name != "far" {
		t.Errorf("AC2: raised at %s: %+v", raised, r)
	}
	a.until("it is started", func() bool { return fl.calls("start", r.ID) == 1 })

	if waits := a.awaiting(t.Context()); len(waits) != 1 || waits[0].item != "sto_2" {
		t.Errorf("AC2: %+v wait for a machine", waits)
	}
}

func TestOneMoreMachineIsSoughtOnlyWhereItHelps(t *testing.T) {
	proc(t)
	w := newSmall(t)
	w.apply()
	for i := range 6 {
		id := fmt.Sprintf("sto_%d", i+1)
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range append(has, agentOf("writer"), agentOf("coder")) {
		w.able.found[need] = finding{}
	}
	other := func(serves bool, o offer) {
		text, err := json.Marshal(o)
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: serves, Offer: text}})
	}
	w.role.hires = true
	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	limits := func(from, to string) {
		t.Helper()
		w.parallel(from, to)
		takes := sh.loop
		takes.Take = func(engine.Action) (string, []string) { return "", nil }
		must(t, takes.Settle(t.Context()))
		due, err := w.Book.Due()
		must(t, err)
		for _, a := range due {
			w.pushed.Store(a.Item, a.Revision.ID)
		}
	}
	asks := func(name, agent string, want bool) engine.Action {
		t.Helper()
		due, err := w.Book.Due()
		must(t, err)
		a := due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_4" })]
		a.Agent = agent
		sh.loop.Take(a)
		if _, sought := w.remotes.sought.Load(piece{item: "sto_4"}); sought != want {
			t.Errorf("AC2: %s: a machine more is sought: %v", name, sought)
		}
		return a
	}
	busy := offer{Items: 1, Full: "pressed", Has: has}
	free := offer{Items: 1, Has: append(slices.Clone(has), agentOf("coder"))}
	other(true, free)
	w.count("sto_1", 1)
	w.count("sto_2", 1)
	asks("the other machine has room", "", false)
	other(true, busy)
	a := asks("all are full", "", true)
	if _, err := sh.loop.Author(engine.Action{Item: "sto_4", Kind: engine.KindAgent, Agent: "nobody"}); err == nil {
		t.Fatal("an agent that is not there is an author")
	}
	if _, sought := w.remotes.sought.Load(piece{item: "sto_4"}); sought {
		t.Error("AC2: what its agent holds back seeks a machine")
	}
	a.Look = &engine.Looking{}
	sh.loop.Take(a)
	if _, sought := w.remotes.sought.Load(piece{item: "sto_4"}); sought {
		t.Error("AC2: a look, which stays on the prime, seeks a machine")
	}
	a.Look, a.Prime = nil, true
	sh.loop.Take(a)
	if _, sought := w.remotes.sought.Load(piece{item: "sto_4"}); sought {
		t.Error("AC2: a step that only the prime does seeks a machine")
	}

	limits("items = 2\n", "items = 2\n[parallel]\nlimit = 2\n")
	other(false, busy)
	if p := w.pace(); p.By != engine.ByLimit {
		t.Fatalf("%+v", p)
	}
	asks("the hard limit holds it back", "", false)
	limits("limit = 2", "limit = 4")
	if p := w.pace(); p.By != engine.ByLoad || p.Number != 2 {
		t.Fatalf("%+v", p)
	}
	asks("the machines that are there hold the number down", "", true)
	limits("limit = 4", "limit = 5")
	other(true, free)
	w.count("sto_3", 1)
	if p := w.pace(); p.By != engine.ByLoad || p.Number != 4 {
		t.Fatalf("%+v", p)
	}
	asks("the other machine has room, and its agent", "coder", false)
	asks("the other machine has not got the agent that stands in", "writer", true)

	other(true, busy)
	due, err := w.Book.Due()
	must(t, err)
	for _, a := range due {
		if !slices.Contains([]string{"sto_1", "sto_2", "sto_3"}, a.Item) {
			sh.loop.Take(a)
		}
	}
	if waits := w.awaiting(t.Context()); len(waits) != 2 {
		t.Errorf("AC2: 3 of at most 5 are at work, and %+v seek a machine", waits)
	}
	if newSmall(t).seeksForThird(noPlace) {
		t.Error("a step without a place that waits for its turn seeks a machine")
	}
}

func TestARemoteLetsAFactoryWithAHardLimitWorkOnMoreAndNeverOnTooMany(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, "[parallel]\nlimit = 2\n"+strings.Replace(farAway, "most = 1", "most = 2", 1))
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	a.raise("sto_2")
	a.raise("sto_3")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	if !strings.Contains(r.Reason, "the factory works on 1 of 1 items") {
		t.Errorf("AC2: it is started because %s", r.Reason)
	}
	fl.comesAs(r.ID)
	taken, waits := "sto_2", "sto_3"
	a.until("the remote works", func() bool {
		if a.runs("sto_3") != "" {
			taken, waits = "sto_3", "sto_2"
		}
		return exists(filepath.Join(fl.stage, taken))
	})
	a.lists(waits, func(s Status) []Line { return s.Places }, "the factory works on 2 of 2 items")
	time.Sleep(3 * looking)
	if all := a.remotesNow(); len(all) != 1 || a.runs(taken) != "host 2" {
		t.Errorf("AC2: the hard limit is reached, and %+v were started", all)
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	a.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
	if !a.ended(waits) || mostAtWork(t, a.events0()) != 2 || len(a.remotesNow()) != 1 {
		t.Errorf("AC2: %+v", a.remotesNow())
	}
}

func (m *member) waitsSince(id string, long time.Duration) bool {
	found, ok := m.obstacleOf(id)
	return ok && found.why != "" && found.since.Add(long).Before(time.Now())
}

func (m *member) obstacleOf(id string) (obstacle, bool) {
	found, ok := m.Factory.waits.Load(id)
	if !ok {
		return obstacle{}, false
	}
	return found.(obstacle), true
}

type later struct {
	scene
	t     *testing.T
	minds map[string]mind
}

func newLater(t *testing.T, change func(*engine.Remote)) *later {
	t.Helper()
	def := engine.Remote{Check: "c", Start: "s", Stop: "e", Key: "K", Most: 2, After: engine.Duration(time.Minute), Idle: engine.Duration(10 * time.Minute), Life: engine.Duration(8 * time.Hour),
		Silent: engine.Duration(5 * time.Minute), Every: engine.Duration(time.Minute), Limit: engine.Duration(2 * time.Minute), Tries: 3}
	if change != nil {
		change(&def)
	}
	l := &later{t: t, minds: map[string]mind{}}
	l.scene = scene{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC), holds: map[string][]string{}, leased: map[string]bool{}, mind: func(id string) mind { return l.minds[id] },
		applied: engine.Applied{Current: "one", Sets: map[string]*engine.Set{"one": {Source: "one", Remotes: map[string]engine.Remote{"far": def}}}},
		state:   engine.State{Remotes: map[string]*engine.RemoteRun{}, Failures: map[string]engine.RemoteFailures{}}}
	return l
}

func (l *later) waiting(ids ...string) {
	for _, id := range ids {
		l.waits = append(l.waits, awaited{item: id, why: "all is full", since: l.now})
	}
}

func (l *later) runs(id string, started time.Duration, change func(*engine.RemoteRun)) *engine.RemoteRun {
	r := &engine.RemoteRun{ID: id, Name: "far", Version: "one", Started: l.now.Add(-started)}
	if change != nil {
		change(r)
	}
	l.state.Remotes[id] = r
	l.minds[id] = mind{begun: true, looked: l.now}
	return r
}

func (l *later) host(id int64, remote string, serves bool) {
	l.hosts = append(l.hosts, cloud.Host{ID: id, Serves: serves, Offer: json.RawMessage(fmt.Sprintf(`{"items":1,"remote":%q}`, remote))})
}

func (l *later) decides(what string, want ...string) (deeds []deed) {
	l.t.Helper()
	deeds = l.decide()
	var got []string
	for _, d := range deeds {
		text := strings.TrimSpace(d.does + " " + d.id)
		if d.ending.Failed {
			text += " failed"
		}
		got = append(got, text)
	}
	if !slices.Equal(got, want) {
		l.t.Errorf("%s: %q, and not %q", what, got, want)
	}
	return deeds
}

func TestAnIdleRemoteIsStoppedAndNeitherTheNumberNorTheLifeIsExceeded(t *testing.T) {
	t.Parallel()
	l := newLater(t, nil)
	l.waiting("a", "b", "c")
	l.decides("AC2: before `after`")
	l.now = l.now.Add(time.Minute)
	l.decides("AC2: three wait, and two is the most", "start", "start")
	l.runs("rem_1", time.Second, nil)
	l.decides("AC2: one comes", "start")
	l.runs("rem_2", time.Second, func(r *engine.RemoteRun) { r.Ending = l.now })
	l.minds["rem_2"] = mind{busy: true}
	l.decides("AC2: one that is ending counts")
	l.state.Off = true
	l.decides("AC6: switched off", "end rem_1")

	l = newLater(t, nil)
	l.waiting("a")
	l.now = l.now.Add(time.Minute)
	l.runs("rem_1", time.Second, nil)
	l.decides("AC2: one comes for the one that waits")

	l = newLater(t, func(r *engine.Remote) { r.Idle = engine.Duration(time.Second) })
	l.waiting("a")
	l.now = l.now.Add(time.Minute)
	joined := l.runs("rem_1", time.Minute, func(r *engine.RemoteRun) { r.Host, r.Joined = "host 5", l.now.Add(time.Second-settling) })
	l.host(5, "rem_1", true)
	l.minds["rem_1"] = mind{begun: true, looked: l.now}
	l.decides("AC2: one that has just joined gets time for its first work, also when `idle` is shorter")
	joined.Joined = l.now.Add(-settling)
	l.decides("AC2: it got none in that time", "hold rem_1", "start")

	l = newLater(t, nil)
	r := l.runs("rem_1", time.Hour, func(r *engine.RemoteRun) {
		r.Host, r.Joined, r.Worked = "host 5", l.now.Add(-time.Hour), l.now.Add(-9*time.Minute)
	})
	l.host(5, "rem_1", true)
	l.decides("AC2: idle for less than `idle`")
	r.Worked = l.now.Add(-10 * time.Minute)
	l.decides("AC2: idle", "hold rem_1")
	l.minds["rem_1"] = mind{begun: true, looked: l.now, held: l.now}
	l.decides("AC2: held back in this same look", "hold rem_1")
	l.minds["rem_1"] = mind{begun: true, looked: l.now, held: l.now.Add(-looking)}
	l.decides("AC2: still idle at the next look", "end rem_1")
	l.leased["host 5"] = true
	l.decides("AC2: it was given work in between", "release rem_1")
	l.minds["rem_1"] = mind{begun: true, looked: l.now}
	r.Started = l.now.Add(-8*time.Hour + 2*time.Minute + time.Second)
	l.decides("AC2: its life is not over")
	r.Started = r.Started.Add(-time.Second)
	r.Did = true
	l.decides("AC2: `stop` is over before its life is", "end rem_1")
	r.Did = false
	l.decides("AC3: a life with no step done", "end rem_1 failed")
}

func limitedTo(items int, remote string) string {
	return strings.Replace(remote, "tries = 1\n", fmt.Sprintf("tries = 1\nitems = %d\n", items), 1)
}

func items(n int) func(*engine.Remote) { return func(r *engine.Remote) { r.Items = &n } }

func (l *later) joined(id string, host int64, took ...uint64) *engine.RemoteRun {
	l.host(host, id, true)
	return l.runs(id, time.Hour, func(r *engine.RemoteRun) {
		r.Host, r.Joined, r.Worked, r.Took = fmt.Sprintf("host %d", host), l.now.Add(-time.Hour), l.now, took
	})
}

func TestAMachineThatTookItsNumberDoesNotCountAsOneThatCouldTakeMore(t *testing.T) {
	t.Parallel()
	one := items(1)
	l := newLater(t, one)
	l.waiting("a", "b")
	l.joined("rem_1", 5, 7)
	l.holds["host 5"] = []string{"sto_1"}
	l.decides("one at its last item, and two is the most", "start")
	delete(l.holds, "host 5")
	l.decides("it has done its item", "end rem_1", "start")
	l.state.Remotes["rem_1"].Ending = l.now
	l.minds["rem_1"] = mind{busy: true}
	l.decides("one that is ending", "start")
	l.state.Remotes["rem_1"].Ended = l.now
	l.decides("one that has ended", "start", "start")

	l.runs("rem_2", time.Second, nil)
	l.decides("the newest one comes, so `after` holds for the other that waits")
	l.now = l.now.Add(time.Minute)
	l.minds["rem_2"] = mind{begun: true, looked: l.now}
	l.decides("`after` is over", "start")

	l = newLater(t, one)
	l.waiting("a")
	l.decides("`after` holds for the first machine")
	l.runs("rem_1", time.Hour, func(r *engine.RemoteRun) { r.Ended = l.now })
	l.decides("`after` holds behind one that ended idle")

	for _, c := range []struct {
		change func(*engine.Remote)
		want   []string
	}{{one, []string{"start", "start"}}, {nil, []string{"start"}}} {
		l = newLater(t, c.change)
		l.waits = []awaited{{item: "a", since: l.now.Add(-time.Minute), more: 1}}
		l.decides("two gates of one item wait", c.want...)
	}
	l = newLater(t, one)
	l.waits = []awaited{{item: "a", since: l.now.Add(-time.Minute), more: 1}}
	l.runs("rem_1", time.Second, nil)
	l.decides("two gates of one item wait, and one machine comes", "start")
}

func TestARemoteThatWaitsForTheAnswerToItsGateIsNotEndedByItsNumber(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.limitedFlow(1, askedFlow)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Revision: engine.Revision{ID: "r1"}}, ann))
	must(t, w.Book.Finish(w.begin("sto_1", worker).Answer(engine.Passed, ""), satelle))
	w.comes("rem_1", 2)
	must(t, w.Book.Finish(w.begin("sto_1", "host 2").Answer(engine.Passed, ""), satelle))
	l := newLater(t, nil)
	l.host(2, "rem_1", true)
	now := func(what string, want ...string) {
		t.Helper()
		w.Book.View(func(applied engine.Applied, state engine.State) {
			l.applied, l.state = applied, state
			l.now = state.Remotes["rem_1"].Worked
			l.minds["rem_1"] = mind{begun: true, looked: l.now}
			l.decides(what, want...)
		})
	}
	now("its gate is asked and not answered")
	due, err := w.Book.Due()
	must(t, err)
	must(t, w.Book.Finish(due[0].Answer(engine.Passed, ""), satelle))
	now("its gate is answered", "end rem_1")
}

func TestARemoteThatOnlyGaveItsWorkBackCountsAsFailed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what         string
		gave, lapsed bool
		want         string
	}{
		{"it finished its item", true, false, "end rem_1"},
		{"it finished one and gave one back", true, true, "end rem_1"},
		{"its agent was at its limit", false, false, "end rem_1"},
		{"it finished none and gave one back", false, true, "end rem_1 failed"},
	} {
		l := newLater(t, items(2))
		r := l.joined("rem_1", 5, 7, 9)
		r.Gave, r.Lapsed = c.gave, c.lapsed
		if d := l.decides(c.what, c.want); len(d) == 1 && (!d[0].ending.Idle || !strings.HasSuffix(d[0].ending.Reason, "its number of items, which is 2")) {
			t.Errorf("%s: %+v", c.what, d[0].ending)
		}
	}
}

const heavyFirst = "command = \"hold\"\nlabels = [\"heavy\"]\n"

func (s *site) limitedFar(n, items int) *fleet {
	config := strings.NewReplacer(`idle = "4s"`, `idle = "1h"`, `after = "1s"`, `after = "1h"`).Replace(limitedTo(items, labelled(farAway, "heavy")))
	return s.fleet(n, config+"[people]\nann = []\n", map[string]string{"small.toml": strings.Replace(twoSteps, "command = \"hold\"\n", heavyFirst, 1), "rules.toml": seen}, farScripts())
}

func (m *member) firstOf(id string) (who []string) {
	for _, d := range m.did(id, engine.OpStarted) {
		if d.Step == "first" {
			who = append(who, d.Worker)
		}
	}
	return who
}

func TestARemoteEndsAfterItsNumberOfItemsAndTheNextOneIsStartedAtOnce(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.limitedFar(1, 1)
	a := fl.hosts[0]
	_, err := a.StartRemote("far", ann)
	must(t, err)
	a.raise("sto_1")
	a.raise("sto_2")
	var workers []string
	for i := range 2 {
		a.until(fmt.Sprintf("remote %d is started", i+1), func() bool { return len(a.remotesNow()) == i+1 })
		r := a.remotesNow()[i]
		b := fl.comesAs(r.ID)
		var id string
		a.until("it works", func() bool {
			for _, of := range []string{"sto_1", "sto_2"} {
				if exists(filepath.Join(fl.stage, of)) && !exists(filepath.Join(fl.stage, "open-"+of)) {
					id = of
				}
			}
			return id != ""
		})
		write(t, filepath.Join(fl.stage, "open-"+id), "")
		a.until("the remote has ended", func() bool { return !a.remotesNow()[i].Ended.IsZero() })
		b.stop()
		if r = a.remotesNow()[i]; r.Failed || r.Why != "it finished its number of items, which is 1" || len(r.Took) != 1 {
			t.Errorf("it ended as %+v", r)
		}
		a.until(id+" ends", func() bool { return a.ended(id) })
		workers = append(workers, a.firstOf(id)...)
	}
	if !slices.Equal(workers, []string{"host 2", "host 3"}) {
		t.Errorf("the two steps were done by %q", workers)
	}
	a.Book.View(func(_ engine.Applied, state engine.State) {
		if len(state.Failures) != 0 || len(state.Remotes) != 2 {
			t.Errorf("%+v failed, and %d were started", state.Failures, len(state.Remotes))
		}
	})
}

func TestTheNextPrimeKeepsTheCountOfItemsOfARemote(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.limitedFar(2, 2)
	fl.ready()
	a, b := fl.hosts[0], fl.hosts[1]
	_, err := a.StartRemote("far", ann)
	must(t, err)
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	fl.comesAs(r.ID)
	a.raise("sto_1")
	a.until("the first item is at work", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first item ends", func() bool { return a.ended("sto_1") })
	a.raise("sto_2")
	a.until("the second item is at work", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	a.sentAll()
	a.stop()
	b.says("this machine is prime under number")
	b.raise("sto_3")
	b.waits("sto_3", "it was given its number of items, which is 2")
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	r = b.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
	if r.Failed || r.Why != "it finished its number of items, which is 2" {
		t.Errorf("it ended as %+v", r)
	}
	b.until("the second item ends", func() bool { return b.ended("sto_2") })
	if first, second, third := b.firstOf("sto_1"), b.firstOf("sto_2"), b.firstOf("sto_3"); !slices.Equal(first, []string{"host 3"}) || !slices.Equal(second, first) || len(third) != 0 {
		t.Errorf("the items were given to %q, %q and %q", first, second, third)
	}
}

func TestARemoteThatIsOffIsNotStartedAndEndsOnceItHasNoWork(t *testing.T) {
	t.Parallel()
	const why = "remotes.far.on is false"
	begin := func() *later {
		l := newLater(t, nil)
		def := l.applied.Sets["one"].Remotes["far"]
		off := def
		off.Off = true
		l.applied.Sets["two"] = &engine.Set{Source: "two", Remotes: map[string]engine.Remote{"far": off, "near": def}}
		l.applied.Current = "two"
		return l
	}
	l := begin()
	l.waiting("a")
	l.now = l.now.Add(time.Minute)
	if d := l.decides("work waits", "start"); len(d) == 1 && d[0].name != "near" {
		t.Errorf("%s is started, which is off", d[0].name)
	}

	l = begin()
	l.runs("rem_1", time.Second, nil)
	if d := l.decides("one that comes", "end rem_1"); len(d) == 1 && (d[0].ending.Reason != why || !d[0].ending.Idle) {
		t.Errorf("it ends with %+v", d[0].ending)
	}

	l = begin()
	l.runs("rem_1", time.Hour, func(r *engine.RemoteRun) {
		r.Host, r.Joined, r.Worked = "host 5", l.now.Add(-time.Hour), l.now
	})
	l.host(5, "rem_1", true)
	l.holds["host 5"] = []string{"sto_1"}
	l.decides("one that works")
	delete(l.holds, "host 5")
	l.decides("one without work", "hold rem_1")
	l.minds["rem_1"] = mind{begun: true, looked: l.now, held: l.now.Add(-looking)}
	if d := l.decides("still without work at the next look", "end rem_1"); len(d) == 1 && (d[0].ending.Reason != why || !d[0].ending.Idle) {
		t.Errorf("it ends with %+v", d[0].ending)
	}
}

func TestAMachineAtWorkFinishesItsStepAndGetsNoMoreAfterASettingSwitchesItsRemoteOff(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	remotes, rest := inRemotesFile(strings.Replace(farAway, `idle = "4s"`, `idle = "1h"`, 1))
	fl := s.fleet(1, rest+"[people]\nann = []\n", map[string]string{"small.toml": twoSteps, "rules.toml": seen, "../" + remotesFile: remotes}, farScripts())
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	a.raise("sto_2")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	fl.comesAs(r.ID)
	a.until("the remote works", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	a.sets("", engine.RemoteOn("far")+"=false")
	a.raise("sto_3")
	a.until("the next story waits", func() bool { return a.waitsSince("sto_3", 0) })
	if r = a.remotesNow()[0]; !r.Ending.IsZero() || a.runs("sto_2") != "host 2" {
		t.Fatalf("the work of the remote was cut short: %+v", r)
	}
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	r = a.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
	if r.Failed || !r.Did || r.Why != "remotes.far.on is false" || len(a.remotesNow()) != 1 || fl.calls("stop", r.ID) != 1 {
		t.Errorf("it ended as %+v, one of %d", r, len(a.remotesNow()))
	}
	for id, want := range map[string]int{"sto_2": 1, "sto_3": 0} {
		if n := len(slices.DeleteFunc(a.startedBy(id), func(who string) bool { return who != "host 2" })); n != want {
			t.Errorf("the remote was given %d steps of %s, and not %d", n, id, want)
		}
	}
	for _, id := range []string{"sto_1", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
}

func TestARemoteIsStartedOnlyForWorkThatItMayTake(t *testing.T) {
	t.Parallel()
	heavy := []string{"heavy"}
	begin := func(waits ...awaited) *later {
		l := newLater(t, func(r *engine.Remote) { r.Labels = heavy })
		remotes := l.applied.Sets["one"].Remotes
		plain, other := remotes["far"], remotes["far"]
		plain.Labels, other.Labels = nil, []string{"other"}
		remotes["near"], remotes["third"] = plain, other
		for _, w := range waits {
			w.since = l.now.Add(-time.Minute)
			l.waits = append(l.waits, w)
		}
		return l
	}
	starts := func(l *later, what string, want ...string) {
		t.Helper()
		var got []string
		for _, d := range l.decide() {
			if d.does == willStart {
				got = append(got, d.name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q are started, and not %q", what, got, want)
		}
	}
	labelled, plain, late := awaited{item: "a", labels: heavy}, awaited{item: "b"}, awaited{item: "c", labels: heavy, late: true}
	starts(begin(labelled), "work with a label", "far")
	starts(begin(plain), "work without one", "near")
	starts(begin(labelled, plain), "one of each", "far", "near")

	l := begin(labelled, plain)
	l.runs("rem_1", time.Second, nil)
	starts(l, "a machine with the label comes", "near")
	l = begin(labelled, plain)
	l.runs("rem_1", time.Second, func(r *engine.RemoteRun) { r.Name = "near" })
	starts(l, "a machine without one comes", "far")

	l = begin(labelled, awaited{item: "d", labels: []string{"other"}}, plain)
	l.state.Failures["far"] = engine.RemoteFailures{Row: 3}
	starts(l, "the remote with the label rests", "near", "third")
	l = begin(late)
	l.state.Failures["far"] = engine.RemoteFailures{Row: 3}
	starts(l, "the time of the label is over", "near")
	starts(begin(late), "one machine is enough also then", "far")

	l = begin(plain)
	l.runs("rem_1", time.Hour, func(r *engine.RemoteRun) { r.Host, r.Joined = "host 5", l.now.Add(-time.Hour) })
	l.host(5, "rem_1", true)
	l.minds["rem_1"] = mind{begun: true, looked: l.now, held: l.now.Add(-looking)}
	l.decides("one that is idle beside work that it may not take has not failed", "end rem_1", "start")
}

func TestARemoteInAQuietStepOfAnHourIsNotIdle(t *testing.T) {
	t.Parallel()
	l := newLater(t, nil)
	r := l.runs("rem_1", 2*time.Hour, func(r *engine.RemoteRun) {
		r.Host, r.Joined, r.Worked = "host 5", l.now.Add(-2*time.Hour), l.now.Add(-time.Hour)
	})
	l.host(5, "rem_1", true)
	l.holds["host 5"] = []string{"sto_1"}
	l.decides("AC5: a step that began an hour ago")
	l.minds["rem_1"] = mind{begun: true, looked: l.now.Add(-time.Minute)}
	if d := l.decides("AC5: `every` is over", "check rem_1"); len(d) == 1 && !slices.Equal(d[0].items, []string{"sto_1"}) {
		t.Errorf("AC5: the check is told of %v", d[0].items)
	}
	l.minds["rem_1"] = mind{begun: true, looked: l.now, gone: "it is paused"}
	l.decides("AC5: a bad check of one that serves")
	delete(l.holds, "host 5")
	r.Worked = l.now
	l.decides("AC5: the step has ended now")
	l.now = l.now.Add(10*time.Minute - time.Second)
	l.minds["rem_1"] = mind{begun: true, looked: l.now}
	l.decides("AC5: it is not idle for long enough since then")
	l.now = l.now.Add(time.Second)
	l.decides("AC5: it is", "hold rem_1")
}

func TestARemoteThatWorksIsCheckedWithItsItemAndStoppedOnlyWhenItIsIdle(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, farAway)
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	a.raise("sto_2")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	a.until("its machine is there", func() bool { return exists(filepath.Join(fl.stage, "there-"+r.ID)) })
	b := fl.comesAs(r.ID)
	a.until("the remote works", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	a.until("it is checked while it works", func() bool { return fl.calls("check", r.ID+" sto_2") >= 6 })
	if r = a.remotesNow()[0]; !r.Ending.IsZero() || r.Host != "host 2" || r.Joined.IsZero() || a.runs("sto_2") != "host 2" {
		t.Fatalf("AC5: %+v, and %s works", r, a.runs("sto_2"))
	}
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	r = a.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
	if idle := r.Ending.Sub(r.Worked); idle < 4*time.Second || r.Failed || !r.Did || r.Why != "it had no work for 4s" || len(a.remotesNow()) != 1 {
		t.Errorf("AC2: after %s %+v", idle, r)
	}
	if fl.calls("start", r.ID) != 1 || fl.calls("stop", r.ID) != 1 || exists(filepath.Join(fl.stage, "there-"+r.ID)) {
		t.Error("AC2: the machine was not started once and stopped once")
	}
	if b.ended("sto_1") {
		t.Error("the first story was not held")
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
}

func TestOnlyThePrimeRunsTheScripts(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(2, farAway)
	fl.ready()
	a, b := fl.hosts[0], fl.hosts[1]
	for _, id := range []string{"sto_1", "sto_2"} {
		a.raise(id)
		a.until(id+" is at work", a.started(id))
	}
	a.raise("sto_3")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	b.until("the other host knows of it", func() bool { return len(b.remotesNow()) == 1 })
	a.until("it was checked often", func() bool { return fl.calls("check", r.ID) > 5 })
	for line := range strings.Lines(read(t, fl.stage, "at")) {
		if strings.TrimSpace(line) != a.Root {
			t.Fatalf("AC2: a script ran in %s, and the prime is in %s", line, a.Root)
		}
	}
	if fl.calls("start", "rem_") != 1 || len(b.remotes.minds) != 0 {
		t.Errorf("AC2: %d were started, and the other host minds %v", fl.calls("start", "rem_"), b.remotes.minds)
	}
	if o, _ := offered(b.role.known()[1]); slices.Contains(o.Has, secretOf("FAR_KEY")) || o.Lacks[secretOf("FAR_KEY")] != "" {
		t.Error("AC2: a machine that is not prime looked for the key of a remote")
	}
}

func TestTheNextPrimeTakesOverWhatWasStarted(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(2, strings.Replace(farAway, `silent = "1h"`, `silent = "12s"`, 1), "far-start",
		"echo \"start $SATELLE_REMOTE\" >> $stage/calls\ntouch $stage/there-$SATELLE_REMOTE\nwhile :; do sleep 0.1; done\n")
	fl.ready()
	a, b := fl.hosts[0], fl.hosts[1]
	for _, id := range []string{"sto_1", "sto_2"} {
		a.raise(id)
		a.until(id+" is at work", a.started(id))
	}
	a.raise("sto_3")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	a.until("the start runs", func() bool { return fl.calls("start", r.ID) == 1 })
	a.stop()
	b.says("this machine is prime under number")
	r = b.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
	if fl.calls("start", "rem_") != 1 || fl.calls("stop", r.ID) != 1 || exists(filepath.Join(fl.stage, "there-"+r.ID)) {
		t.Errorf("AC3: %s", read(t, fl.stage, "calls"))
	}
	if r.Name != "far" || !strings.Contains(r.Reason, "sto_3 waits since") || r.Started.IsZero() || r.Why != "it was not ready for work in 12s" || !r.Failed {
		t.Errorf("AC3: the ledger holds %+v", r)
	}
	b.until("the ledger is sent", func() bool { j, err := b.Joined(); return err == nil && j.Unsent == 0 })
	if ledger.Verify(b.events0()) != nil {
		t.Error("AC3: the ledger does not hold together")
	}
}

func TestAScriptOfARemoteThatIsCutShortLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, farAway, "far-start", "leave $stage/left-far\nexec sleep 300\n")
	a := fl.hosts[0]
	_, err := a.StartRemote("far", ann)
	must(t, err)
	a.until("the start has started its programs", func() bool { return exists(filepath.Join(fl.stage, "left-far")) })
	left := pidsIn(t, filepath.Join(fl.stage, "left-far"))
	a.stop()
	a.until("what the start left has ended", func() bool { return allDead(left) })
}

func TestARemoteThatNeverJoinsOrStopsAnsweringIsEndedAndNotStartedWithoutEnd(t *testing.T) {
	t.Parallel()
	l := newLater(t, nil)
	l.runs("rem_1", 5*time.Minute, nil)
	l.decides("AC3: it never joined", "end rem_1 failed")
	l = newLater(t, nil)
	r := l.runs("rem_1", time.Hour, func(r *engine.RemoteRun) {
		r.Host, r.Joined, r.Worked, r.Did = "host 5", l.now.Add(-time.Hour), l.now, true
	})
	l.host(5, "rem_1", false)
	l.holds["host 5"] = []string{"sto_1"}
	l.minds["rem_1"] = mind{begun: true, looked: l.now, away: l.now.Add(-4 * time.Minute)}
	l.decides("AC3: it was silent for less than `silent`")
	l.minds["rem_1"] = mind{begun: true, looked: l.now, away: l.now.Add(-5 * time.Minute)}
	l.decides("AC3: it stopped answering", "end rem_1 failed")
	l.minds["rem_1"] = mind{begun: true, looked: l.now, gone: "no such machine"}
	l.decides("AC3: it is gone", "end rem_1 failed")
	l.hosts = nil
	l.host(5, "rem_1", true)
	delete(l.holds, "host 5")
	r.Did, r.Worked = false, time.Time{}
	l.waiting("a")
	l.now = l.now.Add(time.Minute)
	l.state.Failures["far"] = engine.RemoteFailures{Row: 3}
	l.minds["rem_1"] = mind{begun: true, looked: l.now, held: l.now.Add(-looking)}
	l.decides("AC3: it can do nothing of what waits", "end rem_1 failed")

	s := newSite(t, cloudtest.Migrated(t))
	twice := strings.Replace(farAway, "tries = 1", "tries = 2", 1)
	fl := s.far(1, strings.Replace(twice, `silent = "1h"`, `silent = "2s"`, 1))
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	a.raise("sto_2")
	a.until("two have ended", func() bool {
		all := a.remotesNow()
		return len(all) == 2 && !all[0].Ended.IsZero() && !all[1].Ended.IsZero()
	})
	time.Sleep(3 * looking)
	if n := len(a.remotesNow()); n != 2 {
		t.Fatalf("AC3: %d were started, and `tries` is 2", n)
	}
	now, err := a.Status(t.Context())
	must(t, err)
	if text := now.Remotes.Names[0].String(); !strings.Contains(text, "failed 2 times in a row, so none is started by itself") || !strings.HasSuffix(text, "it was not ready for work in 2s") {
		t.Errorf("AC3: status says %s", text)
	}
	config := read(t, filepath.Join(a.Root, folder), configFile)
	a.put(map[string]string{configFile: strings.Replace(config, `silent = "2s"`, `silent = "1h"`, 1)})
	id, err := a.StartRemote("far", ann)
	must(t, err)
	a.until("a person begins again", func() bool { return fl.calls("start", id) == 1 })
	must(t, a.StopRemote(id, "", ann))
	a.until("after that Satelle begins again by itself", func() bool { return len(a.remotesNow()) == 4 })
}

func TestTheWorkOfARemoteThatWasEndedIsNotWaitedFor(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, farAway)
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	a.raise("sto_2")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	b := fl.comesAs(r.ID)
	a.until("the remote works", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	b.cutOff()
	s.silent(time.Minute, 2)
	a.keepsWorkOf(2, time.Minute)
	if lapsed := a.did("sto_2", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("the work of a remote that is open was taken back: %+v", lapsed)
	}
	must(t, a.StopRemote(r.ID, "not today", ann))
	a.until("its work is given up", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
	if r := a.remotesNow()[0]; r.Ended.IsZero() {
		t.Errorf("the work was taken back before the remote had ended: %+v", r)
	}
}

func TestAStopThatFailsIsNamedAndTriedAgain(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, farAway, "far-stop", "echo \"stop $SATELLE_REMOTE\" >> $stage/calls\ntest -e $stage/mended || { echo \"the provider is down $(date +%N)\"; exit 1; }\nrm -f $stage/there-$SATELLE_REMOTE\n")
	a := fl.hosts[0]
	id, err := a.StartRemote("far", ann)
	must(t, err)
	a.until("its machine is there", func() bool { return exists(filepath.Join(fl.stage, "there-"+id)) })
	must(t, a.StopRemote(id, "not today", ann))
	a.until("the stop is tried again", func() bool { return fl.calls("stop", id) >= 3 })
	r := a.remotesNow()[0]
	if !strings.HasPrefix(r.Fault, "the provider is down") || !r.Ended.IsZero() || r.Why != "not today" || r.By != "ann" {
		t.Errorf("AC3: %+v", r)
	}
	if n := strings.Count(strings.Join(operations(a.events0(), id), " "), engine.OpRemoteFault); n != 1 {
		t.Errorf("AC3: the fault was recorded %d times", n)
	}
	_, err = a.StartRemote("far", ann)
	holds(t, err, "has 1 of 1 machines")
	now, err := a.Status(t.Context())
	if err != nil || !strings.Contains(now.Remotes.Runs[0].Says(), "tried again: the provider is down") {
		t.Errorf("AC3: %+v %v", now.Remotes, err)
	}
	write(t, filepath.Join(fl.stage, "mended"), "")
	a.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
}

const keeps = "env > $stage/env-NAME\necho \"$0 $*\" > $stage/args-NAME\nps -eo args > $stage/ps-NAME\n"

func (s *site) startsAndFails(config, signIn string) (fl *fleet, id string) {
	t := s.t
	t.Helper()
	fl = s.far(1, config, "far-check", strings.ReplaceAll(keeps, "NAME", "check")+"exit 1\n", "far-stop", strings.ReplaceAll(keeps, "NAME", "stop"),
		"far-start", strings.ReplaceAll(keeps, "NAME", "start")+"echo it took $"+signIn+" and $FAR_TOKEN\nexit 1\n")
	a := fl.hosts[0]
	id, err := a.StartRemote("far", ann)
	must(t, err)
	r := a.firstRemote("has ended", func(r engine.RemoteRun) bool { return !r.Ended.IsZero() })
	if r.Why != "it was not started: it took [hidden] and [hidden]" || !r.Failed {
		t.Errorf("AC4: %+v", r)
	}
	return fl, id
}

func (fl *fleet) givenOnlyToStart(id, signIn, value string) {
	t, a := fl.t, fl.hosts[0]
	t.Helper()
	given := strings.Split(read(t, fl.stage, "env-start"), "\n")
	for _, line := range []string{signIn + "=" + value, "FAR_TOKEN=" + farToken, "SATELLE_REMOTE=" + id, "SATELLE_REMOTE_NAME=far", "SATELLE_SERVER=" + a.server, "SATELLE_REMOTE_LIFE=3600", "SATELLE_FACTORY_URL=", "SATELLE_REMOTE_ITEMS="} {
		if !slices.Contains(given, line) {
			t.Errorf("AC4: the start is not given %s", strings.NewReplacer(value, hidden, farToken, hidden).Replace(line))
		}
	}
	if n := len(slices.DeleteFunc(given, func(line string) bool { return !strings.HasPrefix(line, "SATELLE_AGENT_SIGNIN_") })); n != 1 {
		t.Errorf("the start is given %d sign-ins", n)
	}
	for _, name := range []string{"check", "stop"} {
		if env := read(t, fl.stage, "env-"+name); strings.Contains(env, value) || strings.Contains(env, "SATELLE_AGENT_SIGNIN_") || !strings.Contains(env, "FAR_TOKEN="+farToken) {
			t.Errorf("AC4: %s is given the sign-in, or not its secret", name)
		}
	}
	events, err := json.Marshal(a.events0())
	must(t, err)
	hub := strings.Join(column(t, fl.Owner, "SELECT event FROM cloud.events UNION ALL SELECT offer::text FROM cloud.hosts"), "\n")
	where := map[string]string{"the ledger": string(events), "the log": a.said.String(), "the hub": hub, "the log of the services": fl.Log.String()}
	for _, name := range []string{"check", "start", "stop"} {
		where["the arguments of "+name] = read(t, fl.stage, "args-"+name)
		where["the command lines during "+name] = read(t, fl.stage, "ps-"+name)
	}
	for name, text := range where {
		if strings.Contains(text, value) || strings.Contains(text, farToken) {
			t.Errorf("AC4: %s holds a secret", name)
		}
	}
}

func TestTheStartGetsTheKeyAndTheSecretsOnlyInItsEnvironment(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, id := s.startsAndFails(farAway, "SATELLE_AGENT_SIGNIN_KEY")
	fl.givenOnlyToStart(id, "SATELLE_AGENT_SIGNIN_KEY", farKey)
	if n := len(column(t, s.Owner, "SELECT remote FROM cloud.passes")); n != 0 {
		t.Errorf("%d passes were given for a remote with a key", n)
	}
}

func passIn(t *testing.T, env string) string {
	t.Helper()
	found := regexp.MustCompile(`(?m)^SATELLE_AGENT_SIGNIN_PASS=(\S{20,})$`).FindStringSubmatch(env)
	if found == nil {
		t.Fatal("the start is given no pass")
	}
	return found[1]
}

func (m *member) trades(pass, remote string) (at client.SignIn, status int) {
	m.t.Helper()
	body, err := json.Marshal(cloud.RedeemPass{Pass: pass, Remote: remote, Machine: "box"})
	must(m.t, err)
	resp, err := http.Post(m.server+cloud.PassTokenPath, "application/json", bytes.NewReader(body))
	must(m.t, err)
	defer resp.Body.Close()
	var c cloud.Credential
	must(m.t, json.NewDecoder(resp.Body).Decode(&c))
	return client.SignIn{Server: m.server, Hub: c.Hub, Token: c.Token}, resp.StatusCode
}

func TestARemoteWithoutAKeyIsStartedWithAPassThatOnlyItsStartIsGiven(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, id := s.startsAndFails(passed, "SATELLE_AGENT_SIGNIN_PASS")
	pass := passIn(t, read(t, fl.stage, "env-start"))
	fl.givenOnlyToStart(id, "SATELLE_AGENT_SIGNIN_PASS", pass)
	if got := column(t, s.Owner, "SELECT f.name || ' ' || p.remote FROM cloud.passes p JOIN cloud.factories f ON f.id = p.factory"); !slices.Equal(got, []string{"trial " + id}) {
		t.Errorf("the server gave passes for %q", got)
	}
	if _, status := fl.hosts[0].trades(pass, id); status != http.StatusForbidden {
		t.Errorf("the pass of a remote that has ended is answered %d", status)
	}
}

func TestAStoppedRemoteIsShutOutBeforeItsStopRunsAndTheServerIsToldAgainWhenItFailed(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, passed, "far-start", "env > $stage/env-$SATELLE_REMOTE.part\nmv $stage/env-$SATELLE_REMOTE.part $stage/env-$SATELLE_REMOTE\ntouch $stage/there-$SATELLE_REMOTE\n",
		"far-stop", "echo \"stop $SATELLE_REMOTE\" >> $stage/calls\nwhile test ! -e $stage/may-stop; do sleep 0.1; done\nrm -f $stage/there-$SATELLE_REMOTE\n")
	a := fl.hosts[0]
	begin := func() (id string, at client.SignIn) {
		t.Helper()
		id, err := a.StartRemote("far", ann)
		must(t, err)
		a.until("its machine is there", func() bool { return exists(filepath.Join(fl.stage, "there-"+id)) })
		at, status := a.trades(passIn(t, read(t, fl.stage, "env-"+id)), id)
		if _, err := at.Head(t.Context(), "trial"); err != nil || status != http.StatusOK {
			t.Fatalf("the pass does not sign in: %d %v", status, err)
		}
		return id, at
	}
	of := func(id string) engine.RemoteRun {
		all := a.remotesNow()
		return all[slices.IndexFunc(all, func(r engine.RemoteRun) bool { return r.ID == id })]
	}
	shut := func(at client.SignIn) bool {
		_, err := at.Head(t.Context(), "trial")
		return client.Status(err) == http.StatusUnauthorized
	}

	id, at := begin()
	must(t, a.StopRemote(id, "not today", ann))
	a.until("its stop runs", func() bool { return fl.calls("stop", id) == 1 })
	if !shut(at) || !of(id).Ended.IsZero() {
		t.Errorf("while its stop runs its sign-in is good, or it counts as ended: %+v", of(id))
	}
	write(t, filepath.Join(fl.stage, "may-stop"), "")
	a.until("it has ended", func() bool { return !of(id).Ended.IsZero() })

	id, at = begin()
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.passes RENAME TO away")
	must(t, a.StopRemote(id, "not today", ann))
	a.until("its stop has run although the server fails, and is tried again", func() bool { return fl.calls("stop", id) >= 2 })
	if r := of(id); !r.Ended.IsZero() || !strings.HasPrefix(r.Fault, "its sign-in is not ended: ") || exists(filepath.Join(fl.stage, "there-"+id)) {
		t.Errorf("the server was not told that it has ended: %+v", r)
	}
	now, err := a.Status(t.Context())
	if err != nil || !slices.ContainsFunc(now.Remotes.Runs, func(r engine.RemoteRun) bool { return strings.Contains(r.Says(), "its sign-in is not ended") }) {
		t.Errorf("status does not say it: %+v %v", now.Remotes, err)
	}
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.away RENAME TO passes")
	a.until("it has ended", func() bool { return !of(id).Ended.IsZero() })
	if !shut(at) {
		t.Error("it has ended, and its sign-in is still good")
	}
}

func TestWithoutAServerNoRemoteIsStartedAndStatusSaysWhy(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	config := read(t, w.Root, filepath.Join(folder, configFile))
	write(t, filepath.Join(w.Root, folder, configFile), config+farAway)
	for name, text := range farScripts() {
		write(t, filepath.Join(w.Root, folder, "scripts", name), text)
		must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts", name), 0o755))
	}
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Far")
	w.apply()
	_, err := w.StartRemote("far", ann)
	if holds(t, err, "has not joined a server"); !errors.As(err, new(engine.Refusal)) {
		t.Errorf("AC6: %v is no refusal", err)
	}
	now, err := w.Status(t.Context())
	if err != nil || !strings.Contains(now.Remotes.Why, "has not joined a server") {
		t.Errorf("AC6: %+v %v", now.Remotes, err)
	}
}

func TestACommitLinksOnlyWhereTheRepositoryHasAWebAddress(t *testing.T) {
	t.Parallel()
	const page = "https://git.example.com/team/trial/commit/0123abcd"
	for address, want := range map[string]string{
		"https://git.example.com/team/trial.git":        page,
		"https://git.example.com/team/trial":            page,
		"https://git.example.com/team/trial/":           page,
		"http://git.example.com:8080/trial.git":         "http://git.example.com:8080/trial/commit/0123abcd",
		"git@git.example.com:team/trial.git":            page,
		"ssh://git@git.example.com/team/trial.git":      page,
		"ssh://git@git.example.com:2222/team/trial.git": page,
		"":                                "",
		"/srv/git/trial.git":              "",
		"../trial":                        "",
		"file:///srv/git/trial.git":       "",
		"ann@git.example.com:trial.git":   "",
		"ssh://ann@git.example.com/trial": "",
		"ssh://git.example.com/trial":     "",
		"git@git.example.com:/srv/trial":  "",
		"git@work:team/trial.git":         "",
		"ssh://git@work/team/trial.git":   "",
		"git.example.com:team/trial.git":  "",
	} {
		if got := webOf(address, "0123abcd"); got != want {
			t.Errorf("%q leads to %q, and not to %q", address, got, want)
		}
	}
}

func TestWorkWaitsForARemoteThatMayTakeItBeforeAMarkedMachineGetsIt(t *testing.T) {
	t.Parallel()
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	gate := step
	gate.Gate = "seen"
	begin := func(t *testing.T, config string) *trial {
		w := newSmall(t)
		w.edit(configFile, "[machine]", config+"[machine]")
		w.marks(remoteScripts(), "nuc")
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, ann))
		w.offers(nil)
		w.role.hires = true
		return w
	}
	joins := func(w *trial, id string, host int64, more offer) {
		w.t.Helper()
		must(w.t, w.Book.JoinRemote(id, cloud.Host{ID: host}.Worker(), satelle))
		more.Remote = id
		text, err := json.Marshal(more)
		must(w.t, err)
		w.role.know(append(slices.Clone(w.role.known()), cloud.Host{ID: host, Machine: "nuc", Serves: true, Offer: text}))
	}
	has := []string{repositoryOf("child"), remoteOf("child")}
	starts := func(w *trial, id string) { w.t.Helper(); must(w.t, w.Book.StartRemote(id, "far", "", satelle)) }
	fails := func(w *trial, id string) {
		w.t.Helper()
		must(w.t, w.Book.StartRemote(id, "far", "", satelle))
		must(w.t, w.Book.EndRemote(id, engine.Ending{Failed: true, Reason: "it broke"}, satelle))
		must(w.t, w.Book.RemoteEnded(id, satelle))
	}
	two := strings.Replace(farAway, "most = 1", "most = 2", 1)
	const can, starting = "it comes last, and a machine of remote far can be started", "it comes last, and remote rem_1 is starting"
	for name, c := range map[string]struct {
		config string
		does   func(w *trial)
		labels []string
		who    string
		why    string
	}{
		"one can be started": {config: farAway, why: can},
		"one is starting":    {config: farAway, does: func(w *trial) { starts(w, "rem_1") }, why: starting},
		"one has just joined": {config: farAway, does: func(w *trial) {
			starts(w, "rem_1")
			joins(w, "rem_1", 2, offer{})
		}, why: starting},
		"one has room": {config: farAway, does: func(w *trial) {
			starts(w, "rem_1")
			joins(w, "rem_1", 2, offer{Items: 1, Has: has})
		}, who: "host 2"},
		"one is full, and another can be started": {config: two, does: func(w *trial) {
			starts(w, "rem_1")
			joins(w, "rem_1", 2, offer{Items: 1, Has: has})
			w.begin("sto_2", "host 2")
		}, why: can},
		"one is full, and the limit is reached": {config: farAway, does: func(w *trial) {
			starts(w, "rem_1")
			joins(w, "rem_1", 2, offer{Items: 1, Has: has})
			w.begin("sto_2", "host 2")
		}, who: "host 1"},
		"remotes are switched off": {config: farAway, does: func(w *trial) { must(w.t, w.Book.SwitchRemotes(false, "", satelle)) }, who: "host 1"},
		"it is off while one is starting": {config: farAway, does: func(w *trial) {
			starts(w, "rem_1")
			must(w.t, w.Book.SwitchRemotes(false, "", satelle))
		}, who: "host 1"},
		"one that failed may be tried again": {config: strings.Replace(farAway, "tries = 1", "tries = 2", 1), does: func(w *trial) { fails(w, "rem_1") }, why: can},
		"it failed as often as tries allows": {config: farAway, does: func(w *trial) { fails(w, "rem_1") }, who: "host 1"},
		"it lacks what the work needs": {config: two, does: func(w *trial) {
			starts(w, "rem_1")
			joins(w, "rem_1", 2, offer{Items: 1, Has: has[:1], Lacks: map[string]string{has[1]: "it is refused"}})
		}, who: "host 1"},
		"one with its label can be started after its label_wait": {config: labelled(farAway, "heavy"), labels: []string{"heavy"}, why: can},
		"it has not got the label that the marked one has":       {config: labelled(farAway, "heavy"), labels: []string{"signer"}, who: "host 1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := begin(t, c.config)
			if c.does != nil {
				c.does(w)
			}
			for what, a := range map[string]engine.Action{"the step": step, "a gate": gate} {
				a.Labels = c.labels
				if len(c.labels) != 0 {
					a.LabelWait = engine.Duration(time.Nanosecond)
				}
				who, why, _ := w.assign(t.Context(), a)
				if who != c.who || !strings.Contains(why, c.why) {
					t.Errorf("%s goes to %q, and not to %q because %q: %s", what, who, c.who, c.why, why)
				}
				w.seeks(t.Context(), a, who, why)
				if _, sought := w.remotes.sought.Load(pieceOf(a)); sought != (c.who == "") {
					t.Errorf("%s seeks a remote: %v", what, sought)
				}
			}
		})
	}

	t.Run("by a running setting", func(t *testing.T) {
		t.Parallel()
		w := begin(t, farAway)
		must(t, w.takeSettings(t.Context()))
		for _, c := range []struct{ value, who string }{{"false", "host 1"}, {"true", ""}} {
			w.sets("", engine.RemoteOn("far")+"="+c.value)
			w.goes("with "+engine.RemoteOn("far")+" "+c.value+" the step", step, c.who, "")
		}
	})

	t.Run("beside earlier work that no remote takes", func(t *testing.T) {
		t.Parallel()
		w := begin(t, "[parallel]\nlimit = 1\n"+farAway)
		w.pace()
		due, err := w.Book.Due()
		must(t, err)
		due[0].Labels = []string{"heavy"}
		for _, a := range due {
			who, why, _ := w.assign(t.Context(), a)
			w.seeks(t.Context(), a, who, why)
		}
		if waits := w.awaiting(t.Context()); len(waits) != 1 || waits[0].item != "sto_2" {
			t.Errorf("the one free place of the factory is kept for %+v", waits)
		}
	})
}
