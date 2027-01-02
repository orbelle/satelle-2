package host

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const hire = `mkdir $stage/lock || echo "$*" >> $stage/overlaps
trap 'rmdir $stage/lock' EXIT
test -n "$ONE"
echo "$*" >> $stage/calls
echo "$PWD" >> $stage/where
while [ -e $stage/holds-$1 ]; do sleep 0.1; done
if [ -e $stage/refuses-$1 ]; then cat $stage/refuses-$1; exit 1; fi
case $1 in
list)
	echo looked
	printf '{"roles":%s,"used":"3 of 20 hours","later":1,"machines":[' "$(cat $stage/roles)"
	between=
	while read -r name role why; do
		printf '%s{"name":"%s","role":"%s","replace":"%s"}' "$between" "$name" "$role" "$why"
		between=,
	done < $stage/machines
	echo ']}' ;;
start)
	new=$2-new$(grep -c '^start' $stage/calls)
	echo "$new $2" >> $stage/machines
	echo "started $new" ;;
stop)
	grep -v "^$2 " $stage/machines > $stage/left || true
	mv $stage/left $stage/machines
	echo "stopped $2" ;;
replace)
	sed "s/^$2 \\([a-z]*\\).*/$2-next \\1/" $stage/machines > $stage/left
	mv $stage/left $stage/machines
	echo "replaced $2"
	echo "$2-next" ;;
esac
`

const roleTables = "[can_run.roles]\norchestrator = []\nbuilder = [\"small\", \"sealed\", \"asks\"]\ntester = [\"heavy\"]\n"

const onlyFirst = "name = %q\nstart = \"first\"\n[steps.first]\n%s\npass = \"last\"\n[steps.last]\nend = true\n"

type hirings struct {
	*fleet
	a *member
}

func (s *site) hires(n int, idle, config, rules string, prime ...string) hirings {
	s.t.Helper()
	fl := s.fleet(n, config+fmt.Sprintf("[secrets.ONE]\ncommand = \"one\"\n[secrets.TWO]\ncommand = \"two\"\n[pool]\ncommand = \"hire\"\nsecret = \"ONE\"\nidle = %q\n", idle), map[string]string{
		"small.toml":  fmt.Sprintf(onlyFirst, "small", "command = \"hold\""),
		"heavy.toml":  fmt.Sprintf(onlyFirst, "heavy", "command = \"hold\""),
		"sealed.toml": fmt.Sprintf(onlyFirst, "sealed", "command = \"hold\"\nsecrets = [\"TWO\"]"),
		"asks.toml":   fmt.Sprintf(onlyFirst, "asks", "person = \"ann\""),
		"rules.toml":  roleTables + "[[workflows.rule]]\nworkflow = \"small\"\n" + rules,
	}, map[string]string{"hold": hold, "one": readsOne, "two": "exit 1\n", "hire": hire})
	h := hirings{fl, fl.hosts[0]}
	fl.ready()
	if len(prime) != 0 {
		roles, err := json.Marshal(prime)
		must(s.t, err)
		h.a.put(map[string]string{machinesFile: read(s.t, h.a.Root, filepath.Join(folder, machinesFile)) + fmt.Sprintf("[machines.%q]\ncan_run = %s\n", h.a.fullName(), roles)})
	}
	h.has("roles", `{"builder":{"fewest":0,"most":2},"tester":{"fewest":0,"most":1}}`)
	h.has("machines", "")
	return h
}

func (h hirings) has(name, text string) {
	h.t.Helper()
	path := filepath.Join(h.stage, name)
	write(h.t, path+".next", text)
	must(h.t, os.Rename(path+".next", path))
}

func (h hirings) hasNot(name string) {
	h.t.Helper()
	must(h.t, os.Remove(filepath.Join(h.stage, name)))
}

func (h hirings) lines(name string) []string {
	data, _ := os.ReadFile(filepath.Join(h.stage, name))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

func (h hirings) changes() []string {
	return slices.DeleteFunc(h.lines("calls"), func(l string) bool { return l == "list" })
}

func (h hirings) pool(m *member) PoolStatus {
	h.t.Helper()
	now, err := m.Status(h.t.Context())
	must(h.t, err)
	if now.Pool == nil {
		h.t.Fatal("status has no pool")
	}
	return *now.Pool
}

func (h hirings) row(role string) PoolRole {
	h.t.Helper()
	rows := h.pool(h.a).Roles
	if i := slices.IndexFunc(rows, func(r PoolRole) bool { return r.Role == role }); i >= 0 {
		return rows[i]
	}
	return PoolRole{}
}

func (h hirings) shows(want PoolRole) {
	h.t.Helper()
	h.a.until(fmt.Sprintf("status shows %+v", want), func() bool { return h.row(want.Role) == want })
}

func (h hirings) calls(want ...string) {
	h.t.Helper()
	h.a.until(fmt.Sprintf("the command was asked to %q", want), func() bool { return len(h.changes()) >= len(want) })
	if got := h.changes(); !slices.Equal(got, want) {
		h.t.Fatalf("the command was asked to %q, and not %q", got, want)
	}
}

func (h hirings) staysSo(want ...string) {
	h.t.Helper()
	rounds, last := 0, time.Time{}
	h.a.until("the prime has looked again and again", func() bool {
		if at := h.pool(h.a).At; !at.Equal(last) {
			rounds, last = rounds+1, at
		}
		return rounds > 4
	})
	h.calls(want...)
}

func (h hirings) idleFor(worker string, long time.Duration) {
	h.t.Helper()
	h.a.until("the prime has looked at "+worker+" after it was idle for "+long.String(), func() bool {
		h.a.hiring.mu.Lock()
		since := h.a.hiring.idle[worker]
		h.a.hiring.mu.Unlock()
		return !since.IsZero() && h.pool(h.a).At.After(since.Add(long))
	})
}

func (h hirings) entries(operation string) (all []engine.PoolAnswer) {
	h.t.Helper()
	for _, e := range h.a.events0() {
		if e.Operation == operation {
			var a engine.PoolAnswer
			must(h.t, json.Unmarshal([]byte(e.Evidence), &a))
			all = append(all, a)
		}
	}
	return all
}

func (h hirings) isCalled(name string) {
	h.t.Helper()
	cloudtest.Exec(h.t, h.Owner, fmt.Sprintf("UPDATE cloud.credentials SET machine = '%s' WHERE id = 1", name))
	h.a.until("the prime is called "+name, func() bool { return cloud.NameOf(h.a.role.known(), 1) == name })
}

func (h hirings) needsNoMachine() {
	h.t.Helper()
	from := time.Now()
	var p PoolStatus
	h.a.until("the prime has looked at the pool", func() bool {
		p = h.pool(h.a)
		return p.At.After(from) && len(p.Roles) != 0
	})
	if p.Why != "" || !slices.Contains(p.Roles, PoolRole{Role: "builder", There: 1, Wanted: 1, Most: 2}) {
		h.t.Errorf("status shows %+v", p)
	}
	if called := h.entries(engine.OpPoolCalled); len(called) != 0 {
		h.t.Errorf("the ledger has %+v", called)
	}
}

func (h hirings) busy(id string) {
	h.t.Helper()
	h.a.raise(id)
	h.a.until(id+" has begun", h.a.started(id))
}

func TestAMachineIsStartedForWorkThatNoMachineHasRoomForUpToTheMost(t *testing.T) {
	t.Parallel()
	h := newSite(t, cloudtest.Migrated(t)).hires(1, "1h", "", "", "orchestrator", "builder")
	h.a.keeps("a-value-of-one-4801")
	h.busy("sto_1")
	for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
		h.a.raise(id)
	}
	h.shows(PoolRole{Role: "builder", Waiting: 3, There: 2, Coming: 2, Wanted: 2, Most: 2})
	h.a.raiseAs("sto_heavy", "child", "heavy")
	h.shows(PoolRole{Role: "tester", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 1})
	want := []string{"start builder", "start builder", "start tester"}
	h.staysSo(want...)
	if p := h.pool(h.a); p.Used != "3 of 20 hours" || p.Why != "" || p.Failure != nil || p.Call != "" {
		t.Errorf("status shows %+v", p)
	}
	h.a.until("the server says of the pool what status says", func() bool {
		text, err := json.Marshal(h.a.statusOfServer()["pool"])
		must(t, err)
		var told PoolStatus
		must(t, json.Unmarshal(text, &told))
		now := h.pool(h.a)
		told.At = now.At
		return len(told.Roles) != 0 && reflect.DeepEqual(told, now)
	})
	called, answered := h.entries(engine.OpPoolCalled), h.entries(engine.OpPoolAnswered)
	if len(called) != 3 || len(answered) != 3 {
		t.Fatalf("the ledger has %+v and %+v", called, answered)
	}
	for i, a := range answered {
		role := strings.TrimPrefix(want[i], "start ")
		if a.PoolCall != called[i].PoolCall || a.Role != role || a.Verdict != engine.Passed || a.Answer != fmt.Sprintf("started %s-new%d", role, i+1) || !strings.Contains(a.Reason, "a machine that can run "+role) {
			t.Errorf("start %d is in the ledger as %+v", i+1, a)
		}
	}
	for _, e := range h.a.events0() {
		if strings.Contains(e.Evidence, "a-value-of-one-4801") {
			t.Error("the ledger holds the secret")
		}
	}
	h.open("sto_1", "sto_2", "sto_3", "sto_4")

	h = newSite(t, cloudtest.Migrated(t)).hires(1, "1h", "", "", "lead", "builder")
	h.has("roles", `{"orchestrator":{"fewest":0,"most":1}}`)
	h.a.put(map[string]string{"workflows/rules.toml": strings.NewReplacer("orchestrator = []", "lead = [\"heavy\"]", "\ntester = [\"heavy\"]", "").Replace(roleTables) + "[[workflows.rule]]\nworkflow = \"small\"\n"})
	h.a.keeps("a-value-of-one-4801")
	h.busy("sto_1")
	h.a.raiseAs("sto_heavy", "child", "heavy")
	h.shows(PoolRole{Role: "orchestrator", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 1})
	h.calls("start orchestrator")
	if called := h.entries(engine.OpPoolCalled); len(called) != 1 || called[0].Reason != "1 item waits for a machine that can run lead" {
		t.Errorf("for a pool that says orchestrator the ledger has %+v", called)
	}
}

func TestAMachineOnItsWayCountsForOneWaitingItem(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(2, "1h", "", "", "orchestrator", "builder")
	s.onlyWorks(h.a, 2, "builder-new1")
	h.hosts[1].stop()
	h.a.until("the other machine has ended", func() bool {
		return slices.ContainsFunc(h.a.role.known(), func(o cloud.Host) bool { said, _ := offered(o); return o.ID == 2 && said.Stops && !serves(o) })
	})
	h.a.keeps("a-value-of-one-4802")
	h.busy("sto_1")
	h.a.raise("sto_2")
	h.shows(PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.staysSo("start builder")
	h.a.raise("sto_3")
	h.shows(PoolRole{Role: "builder", Waiting: 2, There: 2, Coming: 2, Wanted: 2, Most: 2})
	h.staysSo("start builder", "start builder")
	h.open("sto_1", "sto_2", "sto_3")
}

func TestNoMachineIsStartedForWorkThatWaitsForSomethingElse(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.items = 5
	h := s.hires(1, "1h", "secrets = [\"TWO\"]\n[parallel]\nlimit = 2\n", "[depends]\ntag = \"after\"\nmet_by = [\"last\"]\n", "orchestrator", "builder")
	h.isCalled("builder-1")
	h.has("machines", "builder-1 builder\n")
	h.a.keeps("a-value-of-one-4803")
	h.busy("sto_1")
	h.a.raiseAs("sto_asks", "child", "asks")
	h.a.raiseAs("sto_sealed", "child", "sealed")
	h.a.waits("sto_sealed", "it has not got secret TWO")
	must(t, h.a.Book.Create("sto_2", engine.Created{Title: "after another", Repository: "child", Tags: []string{"after:sto_1"}}, ann))
	h.needsNoMachine()
	h.busy("sto_3")
	h.a.raise("sto_4")
	h.a.lists("sto_4", func(s Status) []Line { return s.Places }, "the factory works on 2 of 2 items")
	h.needsNoMachine()
	h.open("sto_1", "sto_2", "sto_3", "sto_4")
}

func TestNoMachineIsStartedWhileOneWithTheRoleIsNotReadyYet(t *testing.T) {
	t.Parallel()
	const fetches = "the applied commit is not here yet"
	builds := offer{Items: 1, Cannot: fetches, CanRun: []string{"builder"}}
	with := func(change func(*offer)) offer {
		o := builds
		change(&o)
		return o
	}
	for what, c := range map[string]struct {
		says   offer
		since  time.Duration
		host   func(*cloud.Host)
		beside map[string]offer
		want   string
	}{
		"it has just said that it cannot work": {says: builds},
		"it has said so for longer than idle":  {says: builds, since: 2 * time.Hour, want: "start builder"},
		"it has another role":                  {says: with(func(o *offer) { o.CanRun = []string{"tester"} }), want: "start builder"},
		"it is gone":                           {says: builds, host: func(h *cloud.Host) { h.Gone = true }, want: "start builder"},
		"it only watches":                      {says: builds, host: func(h *cloud.Host) { h.Does = staff.Watch }, want: "start builder"},
		"its serve has ended":                  {says: with(func(o *offer) { o.Stops = true }), want: "start builder"},
		"another with the role is full":        {says: builds, beside: map[string]offer{"builder-2": {Items: 1, Full: "pressed", CanRun: []string{"builder"}}}, want: "start builder"},
	} {
		w := newSmall(t)
		w.edit(configFile, "[machine]", "[secrets.ONE]\ncommand = \"small\"\n[pool]\ncommand = \"small\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]")
		w.put(map[string]string{
			machinesFile:           "max_stories = 2\n[machines.nut]\ncan_run = [\"orchestrator\"]\n",
			"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\ntester = []\n[[workflows.rule]]\nworkflow = \"small\"\n",
		})
		w.begun.CanRun = []string{"orchestrator"}
		w.readyItems(1)
		machines := map[string]offer{"a-runner": {Items: 1, Has: []string{secretOf("ONE")}, CanRun: []string{"tester"}}, "builder-1": c.says}
		maps.Copy(machines, c.beside)
		w.joinedBy(machines)
		hosts := w.role.known()
		hosts[2].Serves = false
		if c.host != nil {
			c.host(&hosts[2])
		}
		w.role.know(hosts)
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
		config, err := w.Config(t.Context())
		must(t, err)

		now, none, most, used := time.Now(), 0, 2, ""
		w.hiring.begins(true, 1)
		w.hiring.list, w.hiring.listed = &poolList{Roles: map[string]span{"builder": {&none, &most}}, Used: &used}, now
		if !c.says.Stops {
			w.hiring.list.Machines = []poolMachine{{Name: "builder-1", Role: "builder"}}
		}
		w.seesIdle(config, now.Add(-c.since))
		due, err := w.Book.Due()
		must(t, err)
		for _, a := range due {
			who, why, full := w.assign(t.Context(), a)
			w.notesMachineless(t.Context(), a, who, why, full)
		}
		got := ""
		ask, status := w.leadsPool(config, now)
		if ask != nil {
			got = ask.String()
		}
		if got != c.want || status.Why != "" {
			t.Errorf("%s: the command is asked to %q, and not to %q: %+v", what, got, c.want, status)
		}
	}
}

func TestWorkWhoseAgentIsAtItsLimitWaitsForNoMachine(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(1, "1h", "", "", "orchestrator", "builder")
	h.a.put(map[string]string{agentsFile: coder, "skills/do.md": "Do it.\n", "workflows/asks.toml": fmt.Sprintf(onlyFirst, "asks", "agent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]")})
	h.a.keeps("a-value-of-one-4811")
	h.busy("sto_1")
	h.a.raiseAs("sto_2", "child", "asks")
	h.shows(PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	account := engine.AtMachine{Account: engine.Account{Agent: "coder", Program: "claude", Model: "coder"}}
	must(t, h.a.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: account, Until: time.Now().Add(time.Hour), Named: true}, satelle))
	h.shows(PoolRole{Role: "builder", There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.a.raise("sto_3")
	h.shows(PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.staysSo("start builder")
	h.open("sto_1", "sto_3")
}

func TestAMachineWithoutWorkIsGivenNothingNewAndThenStoppedDownToTheFewest(t *testing.T) {
	testutil.OnTheRealClock(t, "it needs a real process: the script of the pool is held while the lead gives out work")
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(3, "4s", "", "", "orchestrator")
	s.onlyWorks(h.a, 2, "builder-1")
	s.onlyWorks(h.a, 3, "builder-2")
	h.has("roles", `{"builder":{"fewest":1,"most":1}}`)
	h.has("machines", "builder-1 builder\nbuilder-2 builder\n")
	h.has("holds-stop", "")
	h.a.keeps("a-value-of-one-4804")
	h.a.until("one of them is to be stopped", func() bool { return len(h.changes()) == 1 })
	first, name, other := h.hosts[1], "builder-1", "host 3"
	if h.changes()[0] == "stop builder-2" {
		first, name, other = h.hosts[2], "builder-2", "host 2"
	}
	h.calls("stop " + name)
	h.a.until("status names the stop", func() bool { return h.pool(h.a).Call == "stop "+name })
	h.busy("sto_1")
	if who := h.a.runs("sto_1"); who != other {
		t.Errorf("while %s is stopped the story was given to %s", name, who)
	}
	h.a.raise("sto_2")
	h.a.lists("sto_2", func(s Status) []Line { return s.Places }, nothingMore)
	h.hasNot("holds-stop")
	h.a.until("the stop is answered", func() bool { return len(h.entries(engine.OpPoolAnswered)) == 1 })
	first.stop()
	if a := h.entries(engine.OpPoolAnswered)[0]; a.Machine != name || a.Verdict != engine.Passed || a.Answer != "stopped "+name || a.Reason != "it had no work for 4s" {
		t.Errorf("the stop is in the ledger as %+v", a)
	}
	h.open("sto_1", "sto_2")
	h.a.until("the stories end", func() bool { return h.a.ended("sto_1") && h.a.ended("sto_2") })
	if got := h.a.did("sto_2", engine.OpStarted); len(got) != 1 || got[0].Worker != other {
		t.Errorf("the second story was given out as %+v", got)
	}
	h.idleFor(other, 4*time.Second)
	h.staysSo("stop " + name)
}

func TestAMachineWithWorkThePrimeAndOneThatTheListLacksAreNotStopped(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(3, "2s", "", "", "orchestrator")
	s.onlyWorks(h.a, 2, "builder-1")
	s.onlyWorks(h.a, 3, "of-a-person")
	h.busy("sto_1")
	h.busy("sto_2")
	works, rests := "sto_1", "sto_2"
	if h.a.runs("sto_1") != "host 2" {
		works, rests = rests, works
	}
	h.open(rests)
	h.has("machines", h.a.fullName()+" builder\nbuilder-1 builder\n")
	h.a.keeps("a-value-of-one-4805")
	h.shows(PoolRole{Role: "builder", There: 2, Wanted: 2, Most: 2})
	h.idleFor("host 3", 2*time.Second)
	h.idleFor("host 1", 2*time.Second)
	h.staysSo()
	h.open(works)

	type heldBy struct {
		does  func(*trial, *offer)
		idle  bool
		prime bool
		says  string
	}
	cases := map[string]heldBy{
		"a result that is not sent": {does: func(_ *trial, o *offer) { o.Drains = []string{"sto_7"} }, says: "it has work"},
		"a record that is not sent": {does: func(_ *trial, o *offer) { o.Unsent = "story sto_7" }, says: "it has work"},
		"a check":                   {does: func(w *trial, _ *offer) { w.share.leases = []cloud.Lease{{ID: 1, Host: 2}} }, says: "it has work"},
		"the lead":                  {does: func(*trial, *offer) {}, idle: true, prime: true, says: "it is prime"},
		"nothing":                   {does: func(*trial, *offer) {}, idle: true},
	}
	check := func(act, what string, c heldBy) {
		w := newSmall(t)
		w.apply()
		var o offer
		c.does(w, &o)
		w.joinedBy(map[string]offer{"builder-1": o})
		if c.prime {
			hosts := slices.Clone(w.role.known())
			hosts[1].Prime = true
			w.role.know(hosts)
		}
		config, err := w.Config(t.Context())
		must(t, err)
		w.hiring.begins(true, 1)
		now := time.Now()
		w.seesIdle(config, now)
		if _, idle := w.hiring.idle["host 2"]; idle != c.idle {
			t.Errorf("with %s the machine counts as idle: %v", what, idle)
		}
		must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: act, Role: "builder", Machine: "builder-1", Worker: "host 2", Host: "host 1"}, satelle))
		var open *engine.OpenPoolCall
		w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
		ask := w.callOpen(config, open, "", time.Hour, now)
		w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
		if handed := ask != nil; handed != (c.says == "") || handed != (open != nil) {
			t.Errorf("with %s the %s is handed on: %v, and open: %v", what, act, handed, open != nil)
		}
		events, err := w.store.Read(0)
		must(t, err)
		if last := events[len(events)-1]; c.says != "" && !strings.Contains(last.Evidence, "not called: "+c.says) {
			t.Errorf("with %s the %s ends in the ledger as %+v", what, act, last)
		}
	}
	for what, c := range cases {
		check(engine.PoolStop, what, c)
		check(engine.PoolReplace, what, c)
	}
}

func TestTheCommandRunsOnceAtATimeWhereItsSecretCanBeRead(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(2, "1h", "", "")
	a, b := h.a, h.hosts[1]
	h.busy("sto_1")
	h.busy("sto_2")
	a.raise("sto_3")
	a.until("status says that no machine can read the secret", func() bool {
		return strings.Contains(h.pool(a).Why, "no machine that serves can read secret ONE")
	})
	h.staysSo()
	if got := h.lines("calls"); len(got) != 0 {
		t.Errorf("without the secret the command was asked to %q", got)
	}
	if found := a.withoutONE(); found.ID == 0 || len(found.Machines) != 0 {
		t.Errorf("while no machine reads the secret of the pool the action is %+v", found)
	}
	h.has("holds-start", "")
	b.keeps("a-value-of-one-4806")
	a.until("the action ends once one machine reads it", func() bool { return a.withoutONE().ID == 0 })
	if !a.able.misses(secretOf("ONE")) {
		t.Error("the prime reads the secret too, so nothing shows that one machine is enough")
	}
	h.calls("start builder")
	b.until("the other machine shows the call too", func() bool { return h.pool(b).Call == "start builder" })
	must(t, a.moves(cloud.NameOf(a.role.known(), 2), time.Minute))
	moved := time.Now()
	b.until("the new prime sees the open call", func() bool {
		_, may := b.role.may()
		p := h.pool(b)
		return may && p.Call == "start builder" && p.At.After(moved)
	})
	h.hasNot("holds-start")
	h.a = b
	b.until("the start is answered", func() bool { return len(h.entries(engine.OpPoolAnswered)) == 1 })
	if got := h.entries(engine.OpPoolAnswered)[0]; got.Verdict != engine.Passed || got.Answer != "started builder-new1" {
		t.Errorf("after the prime changed the start is in the ledger as %+v", got)
	}
	h.shows(PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.staysSo("start builder")
	if got := h.lines("overlaps"); len(got) != 0 {
		t.Errorf("these calls ran beside another: %q", got)
	}
	for _, at := range h.lines("where") {
		if at != b.Root {
			t.Errorf("the command ran in %s, where its secret cannot be read", at)
		}
	}
	h.open("sto_1", "sto_2", "sto_3")
}

func TestANewPrimeWaitsForWhatTheOneBeforeMayStillHaveAskedFor(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ act, says, ledger, then string }{
		"it ran the stop":             {engine.PoolStop, "said", "stopped builder-1", ""},
		"it never had the stop":       {engine.PoolStop, "follows", "not called: it is not heard", ""},
		"it is not heard any more":    {engine.PoolStop, "nothing", "did not answer in", "list"},
		"it ran the replacement":      {engine.PoolReplace, "said", "stopped builder-1", ""},
		"it never had it":             {engine.PoolReplace, "follows", "not called: it is not heard", ""},
		"it is lost with what it ran": {engine.PoolReplace, "nothing", "did not answer in", "list"},
	} {
		w := newSmall(t)
		w.edit(configFile, "[machine]", "[secrets.ONE]\ncommand = \"small\"\n[pool]\ncommand = \"small\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]")
		w.put(map[string]string{"workflows/roles.toml": "[can_run.roles]\nbuilder = [\"small\"]\n"})
		w.hiring.begins(true, 2)
		hears := func(o poolOffer) {
			t.Helper()
			w.joinedBy(map[string]offer{"a-runner": {Items: 1, Has: []string{secretOf("ONE")}, Pool: &o}, "builder-1": {Items: 1}})
			hosts := w.role.known()
			hosts[2].Serves = false
			must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
		}
		config, err := w.Config(t.Context())
		must(t, err)
		now := time.Now()
		asks := func(at time.Time, want string) {
			t.Helper()
			got := ""
			if ask, _ := w.leadsPool(config, at); ask != nil {
				got = ask.String()
			}
			if got != want {
				t.Errorf("%s: the new prime asks to %q, and not to %q", name, got, want)
			}
		}
		must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: c.act, Role: "builder", Machine: "builder-1", Worker: "host 3", Host: "host 2"}, satelle))
		hears(poolOffer{Led: "the one before"})
		asks(now, "")
		switch c.says {
		case "said":
			hears(poolOffer{Led: "the one before", Runs: "one"})
			asks(now, c.act+" builder-1")
			hears(poolOffer{Led: w.hiring.led, Said: &poolSaid{ID: "one", Verdict: engine.Passed, Text: "stopped builder-1"}})
			asks(now, "list")
		case "follows":
			hears(poolOffer{Led: w.hiring.led})
			asks(now, "list")
		default:
			asks(now.Add(time.Hour), c.then)
		}
		events, err := w.store.Read(0)
		must(t, err)
		if last := events[len(events)-1]; last.Operation != engine.OpPoolAnswered || !strings.Contains(last.Evidence, c.ledger) {
			t.Errorf("%s: the ledger ends with %+v, and not with %q", name, last, c.ledger)
		}

		w.hiring.begins(true, 3)
		hears(poolOffer{Led: "the one before"})
		asks(now, "")
		hears(poolOffer{Led: w.hiring.led})
		asks(now, "list")
	}
}

func TestARefusedStartIsShownAndTriedAgainAfterAPauseThatGrows(t *testing.T) {
	t.Parallel()
	h := newSite(t, cloudtest.Migrated(t)).hires(1, "1h", "", "", "orchestrator", "builder")
	h.has("refuses-start", "the limit of the day is reached\n")
	h.a.keeps("a-value-of-one-4807")
	h.busy("sto_1")
	h.a.raise("sto_2")
	h.a.until("status shows the reason and the next try", func() bool {
		f := h.pool(h.a).Failure
		return f != nil && f.Call == "start builder" && strings.Contains(f.Why, "the limit of the day is reached") && f.Next.After(time.Now())
	})
	h.a.until("it was tried three times", func() bool { return len(h.changes()) >= 3 })
	h.hasNot("refuses-start")
	var at []time.Time
	for _, e := range h.a.events0() {
		if e.Operation == engine.OpPoolCalled {
			when, err := time.Parse(time.RFC3339Nano, e.At)
			must(t, err)
			at = append(at, when)
		}
	}
	if first, second := at[1].Sub(at[0]), at[2].Sub(at[1]); first < again || second < 2*again {
		t.Errorf("the pauses were %s and %s", first, second)
	}
	h.a.until("it starts one once it can, and the failure is gone", func() bool {
		return h.row("builder").There == 1 && h.pool(h.a).Failure == nil
	})
	h.open("sto_1", "sto_2")
}

func TestNothingIsStartedOrStoppedWhenWhatWaitsOrIsIdleIsNotKnown(t *testing.T) {
	t.Parallel()
	known := []string{"builder", "lead", "tester"}
	for text, want := range map[string]string{
		"started": "is not the JSON object",
		`{"roles":{"lead":{"fewest":0,"most":1},"orchestrator":{"fewest":0,"most":1}},"machines":[],"used":""}`: "names role lead twice, as lead and as orchestrator",
		`{"roles":{},"machines":[]}`:                                                                                                         "lacks roles, machines or used",
		`{"roles":{"cook":{"fewest":0,"most":1}},"machines":[],"used":""}`:                                                                   `role "cook"`,
		`{"roles":{"builder":{"most":1}},"machines":[],"used":""}`:                                                                           "does not say the fewest",
		`{"roles":{"builder":{"fewest":2,"most":1}},"machines":[],"used":""}`:                                                                "not above the most",
		`{"roles":{"builder":{"fewest":-1,"most":1}},"machines":[],"used":""}`:                                                               "at least 0",
		`{"roles":{"builder":{"fewest":0,"most":1}},"machines":[{"name":"one","role":"tester"}],"used":""}`:                                  `role "tester"`,
		`{"roles":{"builder":{"fewest":0,"most":1}},"machines":[{"role":"builder"}],"used":""}`:                                              "without a name",
		`{"roles":{"builder":{"fewest":0,"most":1}},"machines":[{"name":"one","role":"builder"},{"name":"one","role":"builder"}],"used":""}`: "names machine one twice",
	} {
		if _, err := readList(text, known); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the list %s is judged as %v, and not as %q", text, err, want)
		}
	}

	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(3, "2s", "", "", "orchestrator")
	a, b := h.a, h.hosts[1]
	s.onlyWorks(a, 2, "builder-1")
	s.onlyWorks(a, 3, "builder-2")
	h.has("roles", `{"cook":{"fewest":0,"most":2}}`)
	h.has("machines", "builder-1 builder\n")
	h.busy("sto_1")
	h.busy("sto_2")
	a.raise("sto_3")
	a.keeps("a-value-of-one-4808")
	a.until("status says what is wrong with the list", func() bool { f := h.pool(a).Failure; return f != nil && strings.Contains(f.Why, `role "cook"`) })
	h.staysSo()

	lost := b
	if a.runs("sto_1") == "host 3" {
		h.open("sto_1")
	} else {
		h.open("sto_2")
	}
	lost.cutOff()
	s.silent(time.Minute, 2)
	a.keepsWorkOf(2, time.Minute)
	h.has("roles", `{"builder":{"fewest":0,"most":1}}`)
	a.until("status names the machine that is lost", func() bool { return slices.Equal(h.pool(a).Lost, []string{"builder-1"}) })
	h.staysSo()
	lost.cut.Store(false)
	a.until("it is heard again", func() bool { return len(h.pool(a).Lost) == 0 })

	h.open("sto_1", "sto_2", "sto_3")

	for want, silent := range map[string]bool{"not called: the server does not answer": false, "not called: it is not heard": true} {
		w := newSmall(t)
		w.apply()
		w.joinedBy(map[string]offer{"builder-1": {}})
		cannot := "the server does not answer"
		if silent {
			cannot = ""
			w.role.know(w.role.known()[:1])
		}
		c, err := w.Config(t.Context())
		must(t, err)
		w.hiring.begins(true, 1)
		must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: engine.PoolStop, Role: "builder", Machine: "builder-1", Worker: "host 2", Host: "host 1"}, satelle))
		var open *engine.OpenPoolCall
		w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
		if ask := w.callOpen(c, open, cannot, time.Hour, time.Now()); ask != nil {
			t.Errorf("a stop is handed on as %+v, and not %s", ask, want)
		}
		events, err := w.store.Read(0)
		must(t, err)
		if last := events[len(events)-1]; last.Operation != engine.OpPoolAnswered || !strings.Contains(last.Evidence, want) {
			t.Errorf("the ledger ends with %+v, and not with %q", last, want)
		}
	}

	w := newSmall(t)
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}, {ID: 2, Machine: "one", Serves: true}, {ID: 3, Machine: "one", Serves: true}})
	w.hiring.begins(true, 1)
	none, one := 0, 1
	list := poolList{Roles: map[string]span{"builder": {&none, &one}}, Machines: []poolMachine{{Name: "one", Role: "builder"}}}
	if _, _, why := w.hiredIn(list, 1, time.Now()); why != "two machines that serve are called one" {
		t.Errorf("with one name twice it says %q", why)
	}
}

func TestNoMachineIsStartedWhileTheServerDoesNotAnswer(t *testing.T) {
	t.Parallel()
	h := newSite(t, cloudtest.Migrated(t)).hires(1, "1h", "", "", "orchestrator", "builder")
	h.has("holds-list", "")
	h.a.keeps("a-value-of-one-4812")
	h.busy("sto_1")
	h.a.raise("sto_2")
	h.a.until("the list is asked for", func() bool { return len(h.lines("calls")) == 1 })
	h.a.cutOff()
	h.hasNot("holds-list")
	h.a.until("a machine is due and status says that the server does not answer", func() bool {
		row := h.row("builder")
		return row.Wanted > row.There && h.pool(h.a).Why == "the server does not answer"
	})
	h.staysSo()
	h.a.cut.Store(false)
	h.calls("start builder")
	h.open("sto_1", "sto_2")
}

func TestNothingIsAddedToTheLedgerWhileNothingIsDue(t *testing.T) {
	t.Parallel()
	h := newSite(t, cloudtest.Migrated(t)).hires(1, "1h", "", "")
	h.has("refuses-list", "it cannot be reached\n")
	h.a.keeps("a-value-of-one-4809")
	h.a.until("the list failed twice", func() bool { return len(h.lines("calls")) >= 2 })
	h.hasNot("refuses-list")
	h.shows(PoolRole{Role: "builder", Most: 2})
	h.staysSo()
	if n := slices.IndexFunc(h.a.events0(), func(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "pool.") }); n >= 0 {
		t.Errorf("the ledger has %+v", h.a.events0()[n])
	}
}

func TestAMachineThatNeverJoinedIsStoppedAfterTheIdleTime(t *testing.T) {
	t.Parallel()
	h := newSite(t, cloudtest.Migrated(t)).hires(1, "5s", "", "", "orchestrator", "builder")
	h.a.keeps("a-value-of-one-4810")
	h.busy("sto_1")
	h.a.raise("sto_2")
	h.a.until("it is stopped and another is started", func() bool { return len(h.changes()) >= 3 })
	if got, want := h.changes()[:3], []string{"start builder", "stop builder-new1", "start builder"}; !slices.Equal(got, want) {
		t.Errorf("the command was asked to %q, and not %q", got, want)
	}
	if got := h.entries(engine.OpPoolAnswered)[1]; got.Reason != "it did not join in 5s" {
		t.Errorf("the stop is in the ledger as %+v", got)
	}
	h.open("sto_1", "sto_2")
}

func TestAMachineThatJoinsWhileItIsStoppedIsGivenNothing(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.joinedBy(map[string]offer{"builder-1": {}, "builder-2": {}})
	must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: engine.PoolStop, Role: "builder", Machine: "builder-1", Host: "host 1", Reason: "it did not join in 5s"}, satelle))
	for _, h := range w.role.known() {
		if is := w.isStopped(h); is != (h.Machine == "builder-1") {
			t.Errorf("%s counts as being stopped: %v", h.Machine, is)
		}
	}
}

func (h hirings) runsRelease(number string) {
	h.a.program.starts("satelle " + number + " commit 0123abcd release")
}

func (h hirings) joinedAs(machines ...string) {
	h.t.Helper()
	h.a.until(fmt.Sprintf("the ledger has the joining of %q", machines), func() bool {
		joined := h.a.rollNow().Joined
		return len(joined) == len(machines) && !slices.ContainsFunc(slices.Collect(maps.Values(joined)), func(j engine.JoinedPool) bool { return !slices.Contains(machines, j.Machine) })
	})
}

func (h hirings) hearsAnew(machines ...string) {
	h.t.Helper()
	before := h.a.role.heard()
	h.a.until(fmt.Sprintf("the prime hears %q again", machines), func() bool {
		known := h.a.role.known()
		return !slices.ContainsFunc(machines, func(name string) bool {
			return !slices.ContainsFunc(known, func(o cloud.Host) bool { return o.Machine == name && serves(o) && o.Seen.After(before) })
		})
	})
}

func (h hirings) isAtItsTurn(name string, called bool, due ...string) {
	h.t.Helper()
	var p PoolStatus
	testutil.Until(h.t, 20*time.Millisecond, fmt.Sprintf("status says that %s is replaced and %q are still due", name, due), func() bool {
		p = h.pool(h.a)
		var others []string
		for _, d := range p.Due {
			others = append(others, d.Machine)
		}
		return p.Replaces != nil && p.Replaces.Machine == name && p.Replaces.Called == called && slices.Equal(others, due)
	}, func() string {
		text, err := json.Marshal(p)
		must(h.t, err)
		return fmt.Sprintf("status says of the pool %s\n%s", text, h.a.said.String())
	})
}

func (h hirings) limits() (found []engine.Trouble) {
	h.a.Book.View(func(_ engine.Applied, state engine.State) {
		for _, t := range state.Troubles {
			if t.Key == query.TroublePool {
				found = append(found, t)
			}
		}
	})
	return found
}

func TestMachinesOfAPoolAreReplacedOneAfterAnotherWhenThePrimeTakesANewerRelease(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.items = 2
	h := s.hires(4, "1h", "", "", "orchestrator")
	for id, name := range map[int64]string{2: "builder-1", 3: "builder-2", 4: "of-a-person"} {
		s.onlyWorks(h.a, id, name)
	}
	prime := h.a.fullName()
	h.runsRelease("2.3.1")
	h.has("roles", `{"builder":{"fewest":3,"most":3}}`)
	h.has("machines", prime+" builder its image is old\nbuilder-1 builder\nbuilder-2 builder\n")
	on, all := map[string][]string{}, []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5", "sto_6"}
	for _, id := range all {
		h.busy(id)
	}
	h.a.until("each machine works on two stories", func() bool {
		clear(on)
		for _, id := range all {
			who := h.a.runs(id)
			on[who] = append(on[who], id)
		}
		return len(on["host 2"]) == 2 && len(on["host 3"]) == 2
	})
	first, second := on["host 2"], on["host 3"]
	h.a.keeps("a-value-of-one-4813")
	h.joinedAs(prime, "builder-1", "builder-2")
	h.hearsAnew("builder-1", "builder-2")
	h.runsRelease("2.3.2")
	h.isAtItsTurn("builder-1", false, prime, "builder-2")
	h.open(first[0])
	h.a.raise("sto_7")
	h.a.lists("sto_7", func(s Status) []Line { return s.Places }, nothingLast)
	h.staysSo()
	h.open(first[1])
	h.calls("replace builder-1")
	h.isAtItsTurn("builder-1", true, prime, "builder-2")
	h.hosts[1].stop()
	h.open(second[0])
	h.a.until("the next one is given work as before", func() bool { return h.a.runs("sto_7") == "host 3" })
	h.staysSo("replace builder-1")

	h.joins()
	s.onlyWorks(h.a, 5, "builder-1-next")
	h.isAtItsTurn("builder-2", false, prime)
	h.staysSo("replace builder-1")
	h.open(second[1], "sto_7")
	h.calls("replace builder-1", "replace builder-2")
	h.isAtItsTurn("builder-2", true, prime)
	h.staysSo("replace builder-1", "replace builder-2")
	for i, a := range h.entries(engine.OpPoolAnswered) {
		if name := fmt.Sprintf("builder-%d", i+1); a.Act != engine.PoolReplace || a.Machine != name || a.Verdict != engine.Passed || a.Reason != "the lead runs 2.3.2, and ran 2.3.1 when it joined" {
			t.Errorf("the replacement of %s is in the ledger as %+v", name, a)
		}
	}
	h.open(all...)
}

func TestNoFurtherMachineIsReplacedWhileTheNewOneHasNotJoinedAndOneLimitSaysSo(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(3, "5s", "", "", "orchestrator")
	s.onlyWorks(h.a, 2, "builder-1")
	s.onlyWorks(h.a, 3, "builder-2")
	h.has("roles", `{"builder":{"fewest":2,"most":2}}`)
	h.has("machines", "builder-1 builder its image is old\nbuilder-2 builder its sign-in has ended\n")
	h.a.keeps("a-value-of-one-4814")
	h.calls("replace builder-1")
	h.hosts[1].stop()
	h.a.until("a limit names it", func() bool { return len(h.limits()) != 0 })
	if got := h.limits(); len(got) != 1 || got[0].Kind != engine.KindLimit || got[0].Whose() != engine.ForOrchestrator || got[0].Title != "pool: builder-1-next has not joined" {
		t.Errorf("the limits are %+v", got)
	}
	for _, e := range h.a.events0() {
		if e.Operation == engine.OpTroubleRaised && strings.Contains(e.Evidence, "builder-1-next") {
			at, err := time.Parse(time.RFC3339Nano, e.At)
			must(t, err)
			if early := at.Sub(h.limits()[0].Since); early < 5*time.Second {
				t.Errorf("the limit is there %s after the replacement", early)
			}
		}
	}
	h.staysSo("replace builder-1")
	h.joins()
	s.onlyWorks(h.a, 4, "builder-1-next")
	h.a.until("the limit has ended", func() bool { return len(h.limits()) == 0 })
	h.calls("replace builder-1", "replace builder-2")
	if got := h.entries(engine.OpPoolCalled)[1]; got.Reason != "its sign-in has ended" {
		t.Errorf("the second replacement is in the ledger as %+v", got)
	}
}

func TestAnIdleMachineThatIsDueIsStoppedAndNotReplaced(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(2, "4s", "", "", "orchestrator")
	s.onlyWorks(h.a, 2, "builder-1")
	h.has("machines", "builder-1 builder its image is old\n")
	h.a.keeps("a-value-of-one-4815")
	h.isAtItsTurn("builder-1", false)
	h.calls("stop builder-1")
	h.hosts[1].stop()
	h.staysSo("stop builder-1")
}

func TestWithoutFollowingThePrimeOnlyMachinesThatTheListNamesAreReplaced(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(2, "1h", "", "", "orchestrator")
	h.a.put(map[string]string{configFile: read(t, h.a.Root, filepath.Join(folder, configFile)) + "follow_prime = false\n"})
	s.onlyWorks(h.a, 2, "builder-1")
	h.runsRelease("2.3.1")
	h.has("roles", `{"builder":{"fewest":1,"most":1}}`)
	h.has("machines", "builder-1 builder\n")
	h.a.keeps("a-value-of-one-4816")
	h.joinedAs("builder-1")
	h.runsRelease("2.3.2")
	h.staysSo()
	if p := h.pool(h.a); p.Replaces != nil || len(p.Due) != 0 {
		t.Errorf("status shows %+v", p)
	}
	h.has("machines", "builder-1 builder its sign-in has ended\n")
	h.calls("replace builder-1")
}

func TestARefusedReplacementLeavesTheMachineAtWorkAndHoldsNoStartBack(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	h := s.hires(2, "1h", "", "", "orchestrator")
	s.onlyWorks(h.a, 2, "builder-1")
	h.has("roles", `{"builder":{"fewest":1,"most":2}}`)
	h.has("machines", "builder-1 builder its image is old\n")
	h.has("refuses-replace", "the limit of the day is reached\n")
	h.a.keeps("a-value-of-one-4817")
	h.a.until("status says why", func() bool {
		f := h.pool(h.a).Failure
		return f != nil && f.Call == "replace builder-1" && strings.Contains(f.Why, "the limit of the day is reached")
	})
	h.busy("sto_1")
	if who := h.a.runs("sto_1"); who != "host 2" {
		t.Errorf("the story was given to %s", who)
	}
	h.a.raise("sto_2")
	h.a.until("another machine is started", func() bool { return slices.Contains(h.changes(), "start builder") })
	h.has("machines", "builder-1 builder\n")
	h.open("sto_1", "sto_2")
}

func TestAMachineSaysWhenItHoldsSomethingThatWasNotSent(t *testing.T) {
	t.Parallel()
	puts := func(w *trial, kind, name, text string) string {
		must(t, os.MkdirAll(w.runtime(kind), 0o700))
		write(t, w.runtime(kind, name+".json"), text)
		return w.runtime(kind, name+".json")
	}
	cases := map[string]func(w *trial) (want string){
		"nothing": func(*trial) string { return "" },
		"a commit": func(w *trial) string {
			p := w.story("sto_1", "child")
			must(t, w.setJoined(func(j *joined) *joined { j.Sent, _ = w.store.last(); return j }))
			git(t, w.child, "remote", "add", "origin", filepath.Join(t.TempDir(), "nowhere.git"))
			if err := w.Factory.brings(t.Context(), p, p.commit(t.Context(), "HEAD")); err == nil {
				t.Error("the push did not fail")
			}
			return "the commits of sto_1 at the git remote of repository child: "
		},
		"an event": func(w *trial) string {
			must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
			return " of the ledger"
		},
		"a story": func(w *trial) string {
			puts(w, "kept", "sto_9", `{"ID":"sto_9"}`)
			return "story sto_9"
		},
		"a refusal and one that cannot be read": func(w *trial) string {
			puts(w, "refused", "one", `{"ID":"one","By":"ann","Act":"apply","Reason":"no"}`)
			return puts(w, "refused", "another", "{")
		},
	}
	for _, kind := range []string{"refused", "given", "exceptions", "kept"} {
		cases["a file of "+kind+" that cannot be read"] = func(w *trial) string { return puts(w, kind, "one", "{") }
	}
	for name, does := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.apply()
			last, err := w.store.last()
			must(t, err)
			must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Sent: last} }))
			want := does(w)
			o := w.offer(t.Context()).Said()
			if (o.Unsent == "") != (want == "") || !strings.Contains(o.Unsent, want) {
				t.Errorf("it says %q, and not %q", o.Unsent, want)
			}
			if told := len(o.Refused) == 1; told != (name == "a refusal and one that cannot be read") {
				t.Errorf("it tells the refusals %+v", o.Refused)
			}
		})
	}
}

func TestTheNumbersOfAPoolFollowFromWhatWaitsAndWhatIsThere(t *testing.T) {
	t.Parallel()
	now := time.Now()
	long, short := now.Add(-time.Hour), now.Add(-time.Second)
	roles := func(numbers map[string][2]int) poolList {
		l := poolList{Roles: map[string]span{}}
		for role, n := range numbers {
			l.Roles[role] = span{&n[0], &n[1]}
		}
		return l
	}
	of := func(name string, stands stands, stays bool, since time.Time) hired {
		return hired{name: name, role: "builder", worker: "host of " + name, stands: stands, stays: stays, since: since, heard: true}
	}
	turns := func(since time.Time) hired {
		m := of("one", joinedNow, false, since)
		m.due, m.turn, m.may = "its image is old", true, true
		return m
	}
	unheard := turns(long)
	unheard.heard = false
	builder := need{roles: []string{"builder"}}
	either := need{roles: []string{"builder", "tester"}}
	fits := need{roles: []string{"builder"}, fits: []string{"one"}}
	four := map[string][2]int{"builder": {0, 4}}
	for what, c := range map[string]struct {
		numbers map[string][2]int
		all     []hired
		needs   []need
		want    map[string][3]int
		due     string
	}{
		"nothing":                          {four, nil, nil, map[string][3]int{"builder": {0, 0, 0}}, ""},
		"one waits":                        {four, nil, []need{builder}, map[string][3]int{"builder": {1, 0, 1}}, "start builder"},
		"more wait than may be there":      {map[string][2]int{"builder": {0, 1}}, nil, []need{builder, builder}, map[string][3]int{"builder": {2, 0, 1}}, "start builder"},
		"the first role is at its most":    {map[string][2]int{"builder": {0, 1}, "tester": {0, 1}}, []hired{of("one", joinedNow, false, time.Time{})}, []need{either}, map[string][3]int{"builder": {0, 1, 1}, "tester": {1, 0, 1}}, "start tester"},
		"fewer than the fewest":            {map[string][2]int{"builder": {1, 4}}, nil, nil, map[string][3]int{"builder": {0, 0, 1}}, "start builder"},
		"one is on its way":                {four, []hired{of("one", onTheWay, false, short)}, []need{builder}, map[string][3]int{"builder": {1, 1, 1}}, ""},
		"one is on its way for two":        {four, []hired{of("one", onTheWay, false, short)}, []need{builder, builder}, map[string][3]int{"builder": {2, 1, 2}}, "start builder"},
		"one is on its way for too long":   {four, []hired{of("one", onTheWay, false, long)}, nil, map[string][3]int{"builder": {0, 1, 0}}, "stop one"},
		"one is free for it":               {four, []hired{of("one", joinedNow, false, long)}, []need{fits}, map[string][3]int{"builder": {1, 1, 1}}, ""},
		"one is lost":                      {four, []hired{of("one", lostNow, false, long)}, []need{builder}, map[string][3]int{"builder": {1, 1, 2}}, "start builder"},
		"one had no work for a moment":     {four, []hired{of("one", joinedNow, false, short)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one had no work for long":         {four, []hired{of("one", joinedNow, false, short), of("two", joinedNow, false, long)}, nil, map[string][3]int{"builder": {0, 2, 1}}, "stop two"},
		"one works":                        {four, []hired{of("one", joinedNow, false, time.Time{})}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one has to stay":                  {four, []hired{of("one", joinedNow, true, long)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one at its turn works":            {map[string][2]int{"builder": {1, 4}}, []hired{turns(time.Time{})}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one at its turn is needed":        {map[string][2]int{"builder": {1, 4}}, []hired{turns(short)}, nil, map[string][3]int{"builder": {0, 1, 1}}, "replace one"},
		"one at its turn is not heard yet": {map[string][2]int{"builder": {1, 4}}, []hired{unheard}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"work waits for one at its turn":   {four, []hired{turns(short)}, []need{builder}, map[string][3]int{"builder": {1, 1, 1}}, "replace one"},
		"one at its turn rests":            {four, []hired{turns(short)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one at its turn rested for long":  {four, []hired{turns(long)}, nil, map[string][3]int{"builder": {0, 1, 0}}, "stop one"},
		"one at its turn is stopped first": {map[string][2]int{"builder": {1, 4}}, []hired{of("two", joinedNow, false, long.Add(-time.Hour)), turns(long)}, nil, map[string][3]int{"builder": {0, 2, 1}}, "stop one"},
		"a start and the turn of another":  {map[string][2]int{"builder": {1, 1}, "tester": {0, 1}}, []hired{turns(short)}, []need{{roles: []string{"tester"}}}, map[string][3]int{"builder": {0, 1, 1}, "tester": {1, 0, 1}}, "start tester, replace one"},
		"a start and one that is idle":     {map[string][2]int{"builder": {0, 1}, "tester": {0, 1}}, []hired{of("one", joinedNow, false, long)}, []need{{roles: []string{"tester"}}}, map[string][3]int{"builder": {0, 1, 0}, "tester": {1, 0, 1}}, "start tester, stop one"},
		"no more than the fewest are idle": {map[string][2]int{"builder": {1, 4}}, []hired{of("one", joinedNow, false, long)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
	} {
		rows, due := reckon(roles(c.numbers), c.all, c.needs, time.Minute, now)
		got := map[string][3]int{}
		for _, r := range rows {
			got[r.Role] = [3]int{r.Waiting, r.There, r.Wanted}
		}
		var calls []string
		for _, call := range due {
			calls = append(calls, call.Act+" "+call.Object())
		}
		said := strings.Join(calls, ", ")
		if !maps.Equal(got, c.want) || said != c.due {
			t.Errorf("%s: waiting, there and wanted are %v and %q is due, and not %v and %q", what, got, said, c.want, c.due)
		}
	}
}

type pools struct {
	*trial
	config  Config
	from    time.Time
	names   []string
	says    map[string]offer
	roles   string
	list    []poolMachine
	refuses map[string]string
	holds   string
	asked   string
	said    *poolSaid
	gets    map[string]string
	status  *PoolStatus
}

const isOld = "its image is old"

func newPools(t *testing.T, idle, roles string, machines ...poolMachine) *pools {
	t.Helper()
	w := newSmall(t)
	w.edit(configFile, "[machine]", fmt.Sprintf("[secrets.ONE]\ncommand = \"small\"\n[pool]\ncommand = \"small\"\nsecret = \"ONE\"\nidle = %q\ntime = \"100h\"\n[machine]", idle))
	w.put(map[string]string{
		machinesFile:           "max_stories = 4\n[machines.nut]\ncan_run = [\"orchestrator\"]\n",
		"workflows/heavy.toml": fmt.Sprintf(onlyFirst, "heavy", "command = \"small\""),
		"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\ntester = [\"heavy\"]\npacker = []\n[[workflows.rule]]\nworkflow = \"small\"\n",
	})
	w.begun.CanRun = []string{"orchestrator"}
	w.holdsAll(repositoryOf("child"), remoteOf("child"))
	p := &pools{trial: w, from: time.Now(), roles: roles, list: machines, refuses: map[string]string{}, gets: map[string]string{},
		names: []string{"a-runner"}, says: map[string]offer{"a-runner": {Has: []string{secretOf("ONE")}, CanRun: []string{"packer"}}}}
	for _, m := range machines {
		p.names = append(p.names, m.Name)
		p.says[m.Name] = offer{CanRun: []string{m.Role}}
	}
	config, err := w.Config(t.Context())
	must(t, err)
	p.config = config
	w.hiring.begins(true, 1)
	return p
}

func (p *pools) changes(name string, change func(*offer)) {
	o := p.says[name]
	change(&o)
	p.says[name] = o
}

func (p *pools) hears(at time.Time) {
	p.t.Helper()
	hosts := []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true, Seen: at}}
	for i, name := range p.names {
		o := p.says[name]
		o.Items, o.Has = 4, append([]string{repositoryOf("child"), remoteOf("child")}, o.Has...)
		if name == "a-runner" {
			o.Pool = &poolOffer{Led: p.hiring.led, Said: p.said}
		}
		text, err := offerText(o)
		must(p.t, err)
		hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: name, Serves: !o.Stops, Seen: at, Offer: text})
	}
	p.role.know(hosts)
	must(p.t, p.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
}

func (p *pools) gives() {
	p.t.Helper()
	due, err := p.Book.Due()
	must(p.t, err)
	for _, a := range due {
		if !a.Works() {
			continue
		}
		who, why, full := p.assign(p.t.Context(), a)
		p.notesMachineless(p.t.Context(), a, who, why, full)
		if who != "" {
			p.gets[a.Item] = who
			must(p.t, p.Book.Do(a, satelle, who))
		}
	}
}

func (p *pools) answers(ask *poolAsk) {
	p.t.Helper()
	p.said = &poolSaid{ID: ask.ID, Verdict: engine.Passed, Text: "done"}
	at := slices.IndexFunc(p.list, func(m poolMachine) bool { return m.Name == ask.Object })
	switch why := p.refuses[ask.Act]; {
	case why != "":
		p.said.Verdict, p.said.Text = engine.Failed, why
	case ask.Act == engine.PoolList:
		text, err := json.Marshal(p.list)
		must(p.t, err)
		p.said.Text = fmt.Sprintf(`{"roles":%s,"used":"","machines":%s}`, p.roles, text)
	case ask.Act == engine.PoolStart:
		p.list = append(p.list, poolMachine{Name: ask.Object + "-new", Role: ask.Object})
	case ask.Act == engine.PoolStop:
		p.changes(ask.Object, func(o *offer) { o.Stops = true })
		p.list = slices.Delete(p.list, at, at+1)
	case ask.Act == engine.PoolReplace:
		p.changes(ask.Object, func(o *offer) { o.Stops = true })
		p.said.Text = ask.Object + "-next"
		p.list[at] = poolMachine{Name: p.said.Text, Role: p.list[at].Role}
	}
}

func (p *pools) at(second int, want ...string) {
	p.t.Helper()
	at := p.from.Add(time.Duration(second) * time.Second)
	var calls []string
	for range 20 {
		p.hears(at)
		p.gives()
		var ask *poolAsk
		ask, p.status = p.leadsPool(p.config, at)
		if ask == nil && p.status.Call == "" {
			break
		}
		if ask == nil {
			continue
		}
		if ask.Act != engine.PoolList && ask.ID != p.asked {
			calls, p.asked = append(calls, ask.String()), ask.ID
		}
		if ask.Act == p.holds {
			break
		}
		p.answers(ask)
	}
	if !slices.Equal(calls, want) {
		p.t.Fatalf("after %d s the command is asked to %q, and not to %q: %+v", second, calls, want, p.status)
	}
}

func (p *pools) raise(id, workflow string) {
	p.t.Helper()
	must(p.t, p.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
	must(p.t, p.Book.Revise(id, engine.Revision{ID: "made"}, satelle))
	p.pushes(id, "made")
}

func (p *pools) ends(ids ...string) {
	p.t.Helper()
	for _, a := range p.Book.Begun(func(a engine.Action) bool { return slices.Contains(ids, a.Item) }) {
		must(p.t, p.Book.Finish(a.Answer(engine.Passed, ""), satelle))
	}
}

func (p *pools) got(id, want string) {
	p.t.Helper()
	if who := p.gets[id]; who != want {
		p.t.Fatalf("%s was given to %q, and not to %q: %+v", id, who, want, p.status)
	}
}

func (p *pools) kept() (found []engine.Trouble) {
	p.t.Helper()
	p.able.looked, p.troubles.last = true, time.Time{}
	must(p.t, p.noteTroubles(p.t.Context(), p.role.known()))
	p.Book.View(func(_ engine.Applied, state engine.State) {
		for _, o := range state.Troubles {
			if _, is := query.OfPool(o); is {
				found = append(found, o)
			}
		}
	})
	return found
}

func TestWhileStartsAreRefusedADueMachineWorksOnAndIsReplacedOnceItIsIdle(t *testing.T) {
	t.Parallel()
	const fewest, more = `{"builder":{"fewest":1,"most":1},"tester":{"fewest":0,"most":1}}`, `{"builder":{"fewest":0,"most":2},"tester":{"fewest":0,"most":1}}`
	old := poolMachine{"builder-1", "builder", isOld}
	begins := func(t *testing.T, roles string, others ...poolMachine) *pools {
		p := newPools(t, "1h", roles, append([]poolMachine{old}, others...)...)
		p.refuses[engine.PoolStart] = "there is no room"
		p.raise("sto_1", "small")
		p.hears(p.from)
		p.gives()
		p.got("sto_1", "host 3")
		p.raise("sto_heavy", "heavy")
		for _, o := range others {
			p.changes(o.Name, func(o *offer) { o.Does = []Doing{{What: "it packs"}} })
		}
		p.at(0, "start tester")
		return p
	}
	tries := func(p *pools) {
		p.at(4)
		p.at(5, "start tester")
		p.raise("sto_2", "small")
		p.at(14)
		p.got("sto_2", "host 3")
		p.at(15, "start tester")
		p.ends("sto_1", "sto_2")
	}
	for name, c := range map[string]struct {
		roles  string
		others []poolMachine
		then   func(p *pools)
	}{
		"its role has no more than its fewest": {roles: fewest, then: func(p *pools) {
			p.at(16)
			p.at(17, "replace builder-1")
		}},
		"an item waits that it could do": {roles: more, then: func(p *pools) {
			p.at(16)
			p.at(17)
			p.raise("sto_3", "small")
			p.at(18, "replace builder-1")
			p.got("sto_3", "")
		}},
		"another rests at its turn": {roles: strings.Replace(more, "{", `{"packer":{"fewest":1,"most":1},`, 1), others: []poolMachine{{"packer-1", "packer", isOld}}, then: func(p *pools) {
			p.at(16)
			p.changes("packer-1", func(o *offer) { o.Does = nil })
			p.at(17)
			p.at(18, "replace packer-1")
		}},
		"it holds something unsent": {roles: fewest, then: func(p *pools) {
			p.changes("builder-1", func(o *offer) { o.Unsent = "a commit" })
			p.at(16)
			p.at(17)
			p.raise("sto_3", "small")
			p.at(18)
			p.got("sto_3", "host 3")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := begins(t, c.roles, c.others...)
			tries(p)
			c.then(p)
			p.at(34)
			p.at(35, "start tester")
			p.at(74)
			p.at(75, "start tester")
		})
	}
	for name, ends := range map[string]func(p *pools){
		"a start passes": func(p *pools) { clear(p.refuses); p.at(5, "start tester") },
		"none is wanted more": func(p *pools) {
			p.roles = strings.Replace(fewest, `"tester":{"fewest":0,"most":1}`, `"tester":{"fewest":0,"most":0}`, 1)
			p.at(5, "start tester")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := begins(t, fewest)
			p.raise("sto_2", "small")
			p.at(4)
			p.got("sto_2", "host 3")
			ends(p)
			p.at(6)
			p.raise("sto_3", "small")
			p.at(7)
			p.got("sto_3", "")
		})
	}
}

func TestARefusedStartHoldsNoStopBackAndKeepsItsPauses(t *testing.T) {
	t.Parallel()
	for name, refused := range map[string]bool{"the stop passes": false, "the stop is refused": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPools(t, "20s", `{"builder":{"fewest":0,"most":2},"tester":{"fewest":0,"most":1}}`, poolMachine{Name: "builder-1", Role: "builder"})
			p.refuses[engine.PoolStart] = "there is no room"
			p.raise("sto_heavy", "heavy")
			p.at(0, "start tester")
			p.at(5, "start tester")
			p.at(15, "start tester")
			p.at(19)
			if refused {
				p.refuses[engine.PoolStop] = "it is held"
			}
			p.at(20, "stop builder-1")
			p.at(24)
			if refused {
				p.at(25, "stop builder-1")
				p.at(34)
				p.at(35, "start tester", "stop builder-1")
				p.at(55, "stop builder-1")
			} else {
				p.at(34)
				p.at(35, "start tester")
			}
			p.at(74)
			p.at(75, "start tester")
		})
	}
}

func TestADueMachineTakesWorkWhileTheCommandOfThePoolCannotBeCalled(t *testing.T) {
	t.Parallel()
	p := newPools(t, "1h", `{"builder":{"fewest":1,"most":1}}`, poolMachine{"builder-1", "builder", isOld})
	p.hears(p.from)
	p.raise("sto_1", "small")
	p.at(0)
	p.got("sto_1", "host 3")
	p.raise("sto_2", "small")
	p.at(1)
	p.got("sto_2", "")
	p.changes("a-runner", func(o *offer) { o.Has = nil })
	p.at(2)
	p.at(3)
	p.got("sto_2", "host 3")
	p.changes("a-runner", func(o *offer) { o.Has = []string{secretOf("ONE")} })
	p.at(4)
	p.raise("sto_3", "small")
	p.at(5)
	p.got("sto_3", "")
}

func TestAMachineLeftIdleAtItsTurnTakesWorkAgainAndOneLimitSaysWhy(t *testing.T) {
	t.Parallel()
	const fewest, more = `{"builder":{"fewest":1,"most":1},"tester":{"fewest":0,"most":1}}`, `{"builder":{"fewest":0,"most":1},"tester":{"fewest":0,"most":1}}`
	begins := func(t *testing.T) *pools {
		p := newPools(t, "20s", fewest, poolMachine{"builder-1", "builder", isOld})
		p.at(0)
		return p
	}
	isKept := func(p *pools, why string) {
		p.t.Helper()
		if found := p.kept(); len(found) != 1 || found[0].Kind != engine.KindLimit || found[0].Whose() != engine.ForOrchestrator || found[0].Title != "pool: builder-1 was not replaced" || !slices.Equal(found[0].Machines, []string{"builder-1 (host 3)"}) || !strings.Contains(found[0].Reason, why) {
			p.t.Fatalf("the limits are %+v, and not one that says %q", found, why)
		}
	}
	takesAgain := func(p *pools, why string) {
		p.t.Helper()
		p.at(20)
		p.got("sto_1", "")
		if found := p.kept(); len(found) != 0 {
			p.t.Fatalf("before its time there is %+v", found)
		}
		p.at(21)
		p.at(22)
		p.got("sto_1", "host 3")
		isKept(p, why)
	}
	for name, c := range map[string]struct {
		keeps func(p *pools)
		why   string
	}{
		"the list fails": {func(p *pools) {
			p.refuses[engine.PoolList] = "it cannot be reached"
			p.at(15)
			p.raise("sto_1", "small")
		}, "the call list failed: it cannot be reached"},
		"another call runs": {func(p *pools) {
			p.holds = engine.PoolStart
			p.raise("sto_heavy", "heavy")
			p.at(15, "start tester")
			p.raise("sto_1", "small")
		}, "the call start tester still runs"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := begins(t)
			c.keeps(p)
			takesAgain(p, c.why)
		})
	}
	for name, ends := range map[string]func(p *pools){
		"it is replaced": func(p *pools) {
			p.at(45)
			p.at(46, "replace builder-1")
		},
		"it is stopped": func(p *pools) {
			p.roles = more
			p.at(106)
			p.raise("sto_3", "small")
			p.at(107)
			p.got("sto_3", "host 3")
			p.ends("sto_3")
			p.at(108)
			isKept(p, "a commit")
			p.at(128, "stop builder-1")
		},
		"it is no longer due": func(p *pools) {
			p.list[0].Replace = ""
			p.roles = more
			p.at(106)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPools(t, "20s", fewest, poolMachine{"builder-1", "builder", isOld})
			p.changes("builder-1", func(o *offer) { o.Unsent = "a commit" })
			p.at(0)
			p.raise("sto_1", "small")
			takesAgain(p, "a commit")
			p.ends("sto_1")
			p.beginsPool(true, 2)
			isKept(p, "a commit")
			p.raise("sto_2", "small")
			p.at(43)
			p.got("sto_2", "host 3")
			p.at(44)
			isKept(p, "a commit")
			p.changes("builder-1", func(o *offer) { o.Unsent = "" })
			p.ends("sto_2")
			ends(p)
			if found := p.kept(); len(found) != 0 {
				t.Errorf("the limit is still there: %+v", found)
			}
		})
	}
	t.Run("it is replaced in time", func(t *testing.T) {
		t.Parallel()
		p := begins(t)
		p.at(1, "replace builder-1")
		p.at(30)
		if found := p.kept(); len(found) != 0 {
			t.Errorf("there is %+v", found)
		}
	})
}
