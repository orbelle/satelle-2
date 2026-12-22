package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type fleet struct {
	*site
	bare  string
	stage string
	hosts []*member
}

func (s *site) fleet(n int, config string, flows map[string]string, scripts map[string]string) *fleet {
	s.t.Helper()
	fl := &fleet{site: s, stage: s.t.TempDir()}
	w := newSmall(s.t)
	fl.bare = filepath.Join(s.t.TempDir(), "child.git")
	git(s.t, w.child, "clone", "--quiet", "--bare", w.child, fl.bare)
	git(s.t, w.child, "remote", "add", "origin", fl.bare)
	at := filepath.Join(w.Root, folder)
	write(s.t, filepath.Join(at, configFile), "name = \"trial\"\n[machine]\nitems = 1\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n"+config)
	for name, text := range flows {
		write(s.t, filepath.Join(at, "workflows", name), text)
	}
	for name, text := range scripts {
		write(s.t, filepath.Join(at, "scripts", name), "#!/bin/sh\nset -eu\nstage="+fl.stage+"\n"+text)
		must(s.t, os.Chmod(filepath.Join(at, "scripts", name), 0o755))
	}
	git(s.t, w.Root, "add", "--all")
	git(s.t, w.Root, "commit", "--quiet", "-m", "Shared")
	w.apply()
	for i := range n {
		of := w
		if i != 0 {
			of = w.clone()
			git(s.t, of.child, "remote", "set-url", "origin", fl.bare)
		}
		m := s.member(of, false)
		_, err := m.Join(s.t.Context(), m.server)
		must(s.t, err)
		fl.hosts = append(fl.hosts, m)
	}
	for i, m := range fl.hosts {
		m.serve()
		if i == 0 {
			m.says("this host is prime under number")
		} else {
			m.says("this host stands by for work")
		}
	}
	return fl
}

func (fl *fleet) ready() {
	fl.t.Helper()
	fl.hosts[0].until("every host says what it can do", func() bool {
		known := fl.hosts[0].role.known()
		return len(known) == len(fl.hosts) && !slices.ContainsFunc(known, func(h cloud.Host) bool {
			o, ok := offered(h)
			return !ok || !h.Serves || o.Lacks[repositoryOf("child")] != "" || !slices.Contains(o.Has, repositoryOf("child"))
		})
	})
}

func (m *member) did(id, operation string) (found []engine.Action) {
	m.t.Helper()
	for _, e := range m.events0() {
		if e.Subject == id && e.Operation == operation {
			var a engine.Action
			must(m.t, json.Unmarshal([]byte(e.Evidence), &a))
			a.Step = e.Station
			found = append(found, a)
		}
	}
	return found
}

func column(t *testing.T, address, query string) []string {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), address)
	must(t, err)
	defer conn.Close(t.Context())
	rows, err := conn.Query(t.Context(), query)
	must(t, err)
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	return found
}

func (m *member) runs(id string) (who string) {
	for _, a := range m.Book.Begun(func(a engine.Action) bool { return a.Item == id }) {
		who = a.Worker
	}
	return who
}

func (m *member) started(id string) func() bool {
	return func() bool { return m.runs(id) != "" }
}

const twoSteps = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n"

const seen = "[gates.seen]\ncommand = \"look\"\n[[workflows.rule]]\nworkflow = \"small\"\n"

const hold = "echo start >> $stage/$SATELLE_ITEM\nwhile [ ! -e $stage/open-$SATELLE_ITEM ]; do sleep 0.1; done\necho $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"

func (m *member) waits(id string, want ...string) {
	m.t.Helper()
	m.lists(id, func(s Status) []Line { return s.Waits }, want...)
}

func (m *member) lists(id string, of func(Status) []Line, want ...string) {
	m.t.Helper()
	m.until(fmt.Sprintf("status says of %s %q", id, want), func() bool {
		now, err := m.Status(m.t.Context())
		must(m.t, err)
		return slices.ContainsFunc(of(now), func(l Line) bool {
			return l.Item == id && !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(l.What, w) })
		})
	})
}

func TestAC1AC2AC5AStepGoesOnlyWhereItsSecretAndItsRepositoryAreAndTheCommitComesBackByTheGitRemote(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	value := "s3cret-of-one-host-4711"
	fl := s.fleet(2, "secrets = [\"ONE\"]\n[repositories.moon]\npath = \"../moon\"\nbranch = \"main\"\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
		"small.toml": strings.NewReplacer("command = \"hold\"", "command = \"use\"\nsecrets = [\"ONE\"]", "[\"seen\"]", "[\"seen\", \"asked\"]").Replace(twoSteps),
		"plain.toml": strings.Replace(strings.Replace(twoSteps, "command = \"hold\"", "command = \"use\"", 1), "\"small\"\nstart", "\"plain\"\nstart", 1),
		"rules.toml": "[[workflows.rule]]\nworkflow = \"plain\"\nrepository = \"moon\"\n[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nsecrets = [\"ONE\"]\n" + seen,
	}, map[string]string{
		"send": "echo $ONE > $stage/sent\n", "reply": "echo ${ONE:-nothing} >> $stage/replies\n[ $(wc -l < $stage/replies) -gt 1 ] || exit 75\n",
		"one": "cat ../one\n", "look": "test -s made\n",
		"use": "echo \"it is ${ONE:-nothing}\"\necho \"${ONE:-nothing}\" | wc -c > made\ngit add --all\ngit commit --quiet -m made\n",
	})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "moon"}, ann))
	a.waits("sto_1", "(host 1): it has not got secret ONE: ", "(host 2): it has not got secret ONE")
	b.waits("sto_1", "(host 1): it has not got secret ONE: ")
	a.waits("sto_2", "(host 2): it has not got ")
	if len(a.did("sto_1", engine.OpStarted))+len(a.did("sto_2", engine.OpStarted)) != 0 {
		t.Error("AC5: a step was given to a host that cannot do it")
	}

	write(t, filepath.Join(filepath.Dir(b.Root), "one"), value+"\n")
	b.able.forget(secretOf("ONE"))
	git(t, filepath.Dir(b.Root), "clone", "--quiet", fl.bare, "moon")
	for _, id := range []string{"sto_1", "sto_2"} {
		a.until(id+" ends", func() bool { return a.ended(id) })
		first := a.did(id, engine.OpStarted)[0]
		if first.Worker != "host 2" || first.Step != "first" {
			t.Errorf("AC5: the first step of %s was given to %q", id, first.Worker)
		}
	}
	for _, step := range a.did("sto_2", engine.OpStarted) {
		if step.Worker != "host 2" {
			t.Errorf("AC5: %s has not got the repository and was given %s", step.Worker, step.Step)
		}
	}
	if got := read(t, fl.stage, "replies"); got != value+"\n"+value+"\n" {
		t.Errorf("AC5: a question was looked at without the secret, or not twice: %q", strings.ReplaceAll(got, value, hidden))
	}
	it, err := a.item("sto_1")
	must(t, err)
	if got := git(t, a.child, "show", it.Revision.ID+":made"); got != fmt.Sprint(len(value)+1) {
		t.Errorf("AC2: the prime has %q of what the other host made", got)
	}
	if got := git(t, fl.bare, "rev-parse", "refs/heads/satelle/sto_1."+it.Revision.ID[:12]); got != it.Revision.ID {
		t.Errorf("AC2: the branch of the item is at %s", got)
	}
	ended := map[string]string{"sto_1": it.Revision.ID}
	c, err := a.Config(t.Context())
	must(t, err)
	must(t, c.Repositories["child"].sweep(t.Context(), ended))
	if got := git(t, fl.bare, "for-each-ref", "refs/heads/satelle/sto_1.*"); got != "" {
		t.Errorf("the branches of an item that ended stay: %s", got)
	}
	if got := git(t, fl.bare, "for-each-ref", "refs/heads/satelle/sto_2.*"); got == "" {
		t.Error("the branches of another item are gone")
	}

	var said []string
	for _, e := range a.events0() {
		said = append(said, e.Evidence)
	}
	conn := column(t, s.Owner, "SELECT offer::text FROM cloud.hosts UNION ALL SELECT result FROM cloud.leases UNION ALL SELECT event FROM cloud.events")
	if all := strings.Join(append(said, conn...), "\n"); strings.Contains(all, value) || !strings.Contains(all, "it is [hidden]") {
		t.Error("AC5: the value of a secret left its host, or the test did not see what the script said")
	}
}

func TestAC3AStepWhoseLeaseEndsIsGivenOutAgainAndTheLateResultIsRefused(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	a.raise("sto_2")
	a.until("the other host works on the second", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	if who := []string{a.runs("sto_1"), a.runs("sto_2")}; !slices.Equal(who, []string{"host 1", "host 2"}) {
		t.Fatalf("AC1: the work is with %v", who)
	}
	now, err := b.Status(t.Context())
	if err != nil || !slices.ContainsFunc(now.Runs, func(l Line) bool { return l.Item == "sto_2" && strings.HasSuffix(l.Host, "(host 2)") }) {
		t.Errorf("AC7: %+v %v", now.Runs, err)
	}
	a.raise("sto_3")
	for _, m := range fl.hosts {
		m.lists("sto_3", func(s Status) []Line { return s.Places }, "(host 1): this machine works on 1 of 1 items", "(host 2): it works on 1 of 1 items")
	}

	b.cut.Store(true)
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	write(t, filepath.Join(fl.stage, "open-sto_3"), "")
	a.until("the prime ends its own", func() bool { return a.ended("sto_1") && a.ended("sto_3") })
	time.Sleep(brisk)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
	a.until("the lease has ended", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	b.until("the late result is there", func() bool {
		b.share.mu.Lock()
		defer b.share.mu.Unlock()
		for _, t := range b.share.tasks {
			return t.result != ""
		}
		return false
	})
	b.cut.Store(false)
	a.until("the second ends", func() bool { return a.ended("sto_2") })
	b.until("the other host drops what is not its any more", func() bool { return b.ended("sto_2") && !b.share.carries(a.did("sto_2", engine.OpStarted)[0].Event()) })
	starts, done := a.did("sto_2", engine.OpStarted), 0
	for _, e := range a.events0() {
		if e.Subject == "sto_2" && e.Station == "first" && e.Operation == engine.OpFinished {
			done++
		}
	}
	if done != 1 || starts[0].Worker != "host 2" || starts[1].Step != "first" || starts[1].Attempt != 2 {
		t.Errorf("AC3: the step was finished %d times, after %+v", done, starts)
	}
	if ledger.Verify(a.events0()) != nil {
		t.Error("AC3: the ledger does not hold together")
	}
}

func TestAC4AC6TheNextPrimeGoesOnWithTheLeasesThatRunAndWithTheCommitsOfTheOthers(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(3, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b, c := fl.hosts[0], fl.hosts[1], fl.hosts[2]
	fl.ready()
	ids := []string{"sto_1", "sto_2", "sto_3"}
	for _, id := range ids {
		a.raise(id)
		a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
	}
	if a.runs("sto_1") != "host 1" || a.runs("sto_2") != "host 2" || a.runs("sto_3") != "host 3" {
		t.Fatalf("AC1: the work is with %s, %s and %s", a.runs("sto_1"), a.runs("sto_2"), a.runs("sto_3"))
	}
	a.until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.stop()
	var prime *member
	b.until("another is prime", func() bool {
		for _, m := range []*member{b, c} {
			if strings.Contains(m.said.String(), "this host is prime under number") {
				prime = m
			}
		}
		return prime != nil
	})
	for _, id := range ids {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	for i, id := range ids {
		prime.until(id+" ends", func() bool { return prime.ended(id) })
		first := 0
		for _, step := range prime.did(id, engine.OpStarted) {
			if step.Step == "first" {
				first++
			}
		}
		if want := []int{2, 1, 1}[i]; first != want {
			t.Errorf("AC6: the first step of %s was begun %d times and not %d", id, first, want)
		}
		it, err := prime.item(id)
		must(t, err)
		if got := git(t, prime.child, "show", it.Revision.ID+":made-"+id); got != id {
			t.Errorf("AC4: the prime holds %q of %s", got, id)
		}
	}
}

func TestAC4AWorktreeThatIsBehindFollowsTheLedgerAndWorkDoneHereCounts(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	commit := func(name string) string {
		write(t, filepath.Join(p.dir, name), "x\n")
		git(t, p.dir, "add", "--all")
		git(t, p.dir, "commit", "--quiet", "-m", name)
		return git(t, p.dir, "rev-parse", "HEAD")
	}
	old := w.revision("sto_1")
	must(t, w.Book.Revise("sto_1", old, ann))
	w.revision("sto_1")
	here := commit("here")
	if r := w.revision("sto_1"); r.ID != here || r.Base != old.ID {
		t.Fatalf("what is done here does not count: %+v", r)
	}
	must(t, w.Book.Revise("sto_1", w.revision("sto_1"), ann))
	w.revision("sto_1")
	there := commit("there")
	git(t, p.dir, "reset", "--quiet", "--hard", here)
	write(t, filepath.Join(p.dir, "left"), "x\n")
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: there, Base: old.ID}, ann))
	if r := w.revision("sto_1"); r.ID != there || !exists(filepath.Join(p.dir, "there")) || exists(filepath.Join(p.dir, "left")) {
		t.Errorf("a worktree that is behind is taken for new work: %+v, and the ledger is at %s", r, there)
	}
}

func TestAC5WhatAHostHasIsLookedAtAgainWhenItWasFoundWantingAndForgottenWhenItFails(t *testing.T) {
	a := able{found: map[string]finding{}, items: 1}
	looks := 0
	look := func(err error) func() error { return func() error { looks++; return err } }
	a.learn("one", time.Hour, 0, look(fmt.Errorf("no")))
	if o := a.offer(nil); o.Lacks["one"] != "no" || len(o.Has) != 0 {
		t.Errorf("%+v", o)
	}
	a.learn("one", time.Hour, 0, look(nil))
	a.learn("one", time.Hour, 0, look(nil))
	if o := a.offer(nil); looks != 2 || !slices.Equal(o.Has, []string{"one"}) || len(o.Lacks) != 0 {
		t.Errorf("after %d looks %+v", looks, o)
	}
	a.forget("one")
	if o := a.offer(nil); len(o.Has) != 0 {
		t.Errorf("an old answer is given: %+v", o)
	}
}

func TestAC1AC7AnAgentAtItsLimitHandsOverToItsFallbackOnAnotherHostAndEachHostSaysWhatWaits(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "claude"), `#!/bin/sh
prompt=$(cat)
case "$* " in
*"--model spare "*)
	echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
	exit ;;
esac
case $prompt in *sto_2*) echo half > half ;; esac
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'
exit 1
`)
	must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	s := newSite(t, cloudtest.Migrated(t))
	agent := func(name, family, more string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = \"%s\"\nfamily = \"%s\"\nlimit = \"1m\"\nagain = \"1h\"\n%s", name, name, family, more)
	}
	flow := func(name, does string) string {
		return fmt.Sprintf("name = %q\nstart = \"first\"\n[steps.first]\n%s\npass = \"last\"\n[steps.last]\nend = true\n", name, does)
	}
	fl := s.fleet(2, "", map[string]string{
		"small.toml": flow("small", "command = \"hold\""), "rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n",
		"spared.toml": flow("spared", "agent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]"), "alone.toml": flow("alone", "agent = \"alone\"\nskill = \"do\""),
		"../skills/do.md": "Do it.\n", "../agents.toml": agent("coder", "one", "fallback = \"spare\"\n") + agent("spare", "two", "") + agent("alone", "one", ""),
	}, map[string]string{"hold": hold})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "spared"}, ann))
	a.until("the second ends", func() bool { return a.ended("sto_2") })
	starts := a.did("sto_2", engine.OpStarted)
	if len(starts) != 2 || starts[0].Agent != "coder" || starts[1].Agent != "spare" || starts[0].Worker != "host 2" || starts[1].Worker != "host 2" {
		t.Errorf("AC1: %+v", starts)
	}
	it, err := a.item("sto_2")
	must(t, err)
	if got := git(t, a.child, "show", it.Revision.ID+":half"); got != "half" || !slices.Contains(it.Families, "one") {
		t.Errorf("AC2: what was done before the limit is %q, by %v", got, it.Families)
	}
	must(t, a.Book.Create("sto_3", engine.Created{Title: "three", Repository: "child", Workflow: "alone"}, ann))
	a.waits("sto_3", "agent alone is at its limit until ")
	b.waits("sto_3", "agent alone is at its limit until ")
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first ends", func() bool { return a.ended("sto_1") })
}

func TestAC5ThePrimeGivesItselfNoStepBeforeItKnowsThatItHasWhatTheStepNeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
		"small.toml": strings.Replace(twoSteps, "command = \"hold\"", "command = \"small\"\nsecrets = [\"ONE\"]", 1), "rules.toml": seen,
	}, map[string]string{"one": "while [ ! -e ../open ]; do sleep 0.1; done\necho a-value-of-one-4712\n", "look": "true\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.waits("sto_1", "(host 1): it has not said that it has secret ONE", "(host 2): it has not said that it has secret ONE")
	write(t, filepath.Join(filepath.Dir(b.Root), "open"), "")
	a.until("the first step is given out", func() bool { return len(a.did("sto_1", engine.OpStarted)) != 0 })
	if first := a.did("sto_1", engine.OpStarted)[0]; first.Worker != "host 2" {
		t.Errorf("AC5: the step was given to %q, which does not know that it has the secret", first.Worker)
	}
	a.until("the story ends", func() bool { return a.ended("sto_1") })
	write(t, filepath.Join(filepath.Dir(a.Root), "open"), "")
}

func TestAC6AC7TheOnlyHostThatJoinedIsNamedByWhatItDoes(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(1, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("it works", a.started("sto_1"))
	now, err := a.Status(t.Context())
	must(t, err)
	if len(now.Runs) != 1 || now.Runs[0].Host != now.Joined.Hosts[0].Name() {
		t.Errorf("AC7: %+v is done by %+v", now.Runs, now.Joined.Hosts)
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the story ends", func() bool { return a.ended("sto_1") })
}

func TestAC3AC6AnAnswerThatNobodyWaitsForIsDroppedWhileItsGateIsOpen(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{
		"small.toml": strings.NewReplacer("command = \"hold\"", "command = \"small\"", "[\"seen\"]", "[\"asked\"]").Replace(twoSteps),
		"rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\n" + seen,
	}, map[string]string{"look": "true\n", "send": "true\n", "reply": "[ -e $stage/answer ] || exit 75\n"})
	a := fl.hosts[0]
	fl.ready()
	a.raise("sto_1")
	open := func() []engine.Action {
		return a.Book.Begun(func(a engine.Action) bool { return a.Kind == engine.KindCheck })
	}
	a.until("the gate waits for its answer", func() bool { return len(open()) == 1 })
	cloudtest.Exec(t, s.Owner, fmt.Sprintf(`INSERT INTO cloud.leases (factory, event, turn, host, until, result)
		SELECT factory, %d, %d, 2, clock_timestamp() + interval '1 hour', '{"Report":{"Verdict":"cannot"}}' FROM cloud.primes`, open()[0].Event(), checked))
	a.until("the answer that an earlier prime asked for is gone", func() bool {
		return len(column(t, s.Owner, "SELECT result FROM cloud.leases WHERE host = 2")) == 0
	})
	if len(open()) != 1 {
		t.Error("AC6: the gate did not stay open")
	}
	write(t, filepath.Join(fl.stage, "answer"), "")
	a.until("the story ends", func() bool { return a.ended("sto_1") })
}

func TestThePrimeGivesAnItemToTheMachineWithTheMostRoom(t *testing.T) {
	w := newSmall(t)
	w.edit("satelle.toml", "items = 2", "items = 3")
	git(t, w.Root, "commit", "--quiet", "-am", "Three items")
	w.apply()
	has := []string{repositoryOf("child"), remoteOf("child")}
	w.able.items = 3
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	numbers := func(two, three int) {
		hosts := []cloud.Host{{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true}}
		for i, n := range []int{two, three} {
			text, err := json.Marshal(offer{Items: n, Has: has})
			must(t, err)
			hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: "attic", Serves: true, Offer: text})
		}
		w.role.know(hosts)
	}
	goes := func(id, want string) {
		t.Helper()
		if who, why, _ := w.assign(t.Context(), engine.Action{Item: id, Step: "first"}); who != want {
			t.Errorf("%s goes to %q and not to %s: %s", id, who, want, why)
		}
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	numbers(4, 5)
	goes("sto_1", "host 3")
	w.begin("sto_1", "host 3")
	w.begin("sto_2", "host 3")
	goes("sto_3", "host 2")
	numbers(3, 5)
	goes("sto_3", "host 1")
	numbers(9, 5)
	goes("sto_3", "host 2")
	goes("sto_1", "host 3")
}

func TestTheNumberThatIsOfferedFollowsTheLoadWithoutAnotherLook(t *testing.T) {
	w := newSmall(t)
	proc(t)
	w.edit("satelle.toml", "items = 2", "items = 3\nload = { cpu = 80, down = \"15s\", up = \"15s\" }")
	git(t, w.Root, "commit", "--quiet", "-am", "Three items, and a limit")
	w.apply()
	must(t, w.learn(t.Context()))
	for _, need := range []string{repositoryOf("child"), remoteOf("child")} {
		w.able.found[need] = finding{}
	}
	must(t, w.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_2", engine.Created{Title: "Two", Repository: "child"}, ann))
	start := time.Now()
	for i, want := range []int{3, 3, 2, 2, 1} {
		stat(t, 100*i, 0)
		must(t, w.measure(t.Context(), start.Add(time.Duration(i)*measuring)))
		sent := w.offer()
		o, ok := offered(cloud.Host{Offer: sent})
		if !ok || o.Items != want || i != 0 && o.Load.Number != want {
			t.Fatalf("after %d readings the offer is %s, and the number is %d", i+1, sent, want)
		}
	}
	this := cloud.Host{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true}
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: w.offer()}
	next := engine.Action{Item: "sto_2", Step: "first"}
	two, err := json.Marshal(offer{Items: 2, Has: []string{repositoryOf("child"), remoteOf("child")}})
	must(t, err)
	w.role.know([]cloud.Host{this, {ID: 3, Machine: "shed", Serves: true, Offer: two}})
	if who, why, _ := w.assign(t.Context(), next); who != "host 3" {
		t.Errorf("the prime has one place and gives the item to %q: %s", who, why)
	}
	w.role.know([]cloud.Host{this, that})
	w.begin("sto_1", "host 2")
	if why, full := w.unfit(t.Context(), that, next, "child", w.held()["host 2"]); why != "it works on 1 of 1 items" || !full {
		t.Errorf("a second item for a host whose number is 1: %q", why)
	}
}

func TestAC2AnItemWaitsForAPlaceOnlyOnTheHostsThatCouldTakeIt(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range append(has, agentOf("writer")) {
		w.able.found[need] = finding{}
	}
	for _, c := range []struct {
		name  string
		here  int
		other offer
		agent string
		who   string
		full  []string
	}{
		{"both are full", 1, offer{Items: 1, Full: "pressed", Has: has}, "", "", []string{"host 1", "host 2"}},
		{"the other cannot do it", 1, offer{Items: 1, Full: "pressed"}, "", "", []string{"host 1"}},
		{"the other has a place", 1, offer{Items: 1, Has: has}, "", "host 2", nil},
		{"the other has no such agent", 1, offer{Items: 1, Has: has}, "writer", "", []string{"host 1"}},
		{"this one has a place", 0, offer{Items: 1, Full: "pressed", Has: has}, "", "host 1", nil},
	} {
		text, err := json.Marshal(c.other)
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
		w.count("sto_2", c.here)
		w.count("sto_3", c.here)
		who, why, full := w.assign(t.Context(), engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Agent: c.agent})
		if who != c.who || !slices.Equal(full, c.full) {
			t.Errorf("%s: it goes to %q, and %v are full: %s", c.name, who, full, why)
		}
		w.count("sto_2", -c.here)
		w.count("sto_3", -c.here)
	}
}

func TestAC4AHostThatLacksTheAppliedCommitOrAnAgentIsNotOneWithoutAPlace(t *testing.T) {
	w := newTrial(t)
	w.edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	w.edit("satelle.toml", "items = 2", "items = 2\n[machine.pressure]\ncpu = 30")
	git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.apply()
	proc(t)
	source, err := w.source()
	must(t, err)
	agents, err := w.agentsAt(t.Context(), source)
	must(t, err)
	learnt := func(cpu int) offer {
		t.Helper()
		write(t, filepath.Join(procDir, "pressure", "cpu"), fmt.Sprintf("some avg10=%d.00 avg60=1.00 avg300=0.00 total=1\n", cpu))
		for name := range agents {
			w.able.found[agentOf(name)] = finding{until: time.Now().Add(time.Hour)}
		}
		must(t, w.learn(t.Context()))
		o := w.able.offer(nil)
		o.Has, o.Lacks = []string{repositoryOf("child"), remoteOf("child"), agentOf("writer")}, nil
		return o
	}
	pressed := learnt(90)
	kept := filepath.Join(w.Root, ".git")
	must(t, os.Rename(kept, kept+"-away"))
	behind, both := learnt(1), learnt(90)
	must(t, os.Rename(kept+"-away", kept))
	free := learnt(1)
	if !strings.Contains(pressed.Full, "under pressure") || !strings.Contains(behind.Full, "the applied commit") || free.Full != "" {
		t.Fatalf("%q, %q and %q", pressed.Full, behind.Full, free.Full)
	}
	for i, id := range []string{"sto_1", "sto_2", "sto_3"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "article"}, ann))
		if i == 2 {
			break
		}
		due, err := w.Book.Due()
		must(t, err)
		at := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		must(t, w.Book.Do(due[at], satelle, []string{worker, "host 2"}[i]))
	}
	for _, c := range []struct {
		name  string
		agent string
		here  int
		other offer
		why   string
		full  []string
	}{
		{"the agent is at its limit, and the other is behind", "writer", 0, behind, "sessions open", nil},
		{"the agent is at its limit on both, and the other is under pressure", "writer", 0, pressed, "sessions open", nil},
		{"this one is full, and the other is behind", "", 1, behind, "the applied commit", []string{"host 1"}},
		{"this one is full, and the other is behind and under pressure", "", 1, both, "the applied commit", []string{"host 1"}},
		{"this one is full, and the other is under pressure", "", 1, pressed, "under pressure", []string{"host 1", "host 2"}},
	} {
		text, err := json.Marshal(c.other)
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
		w.count("sto_4", c.here)
		who, why, full := w.assign(t.Context(), engine.Action{Item: "sto_3", Step: "first", Kind: engine.KindCommand, Agent: c.agent})
		if who != "" || !slices.Equal(full, c.full) || !strings.Contains(why, c.why) {
			t.Errorf("%s: it goes to %q, and %v are full: %s", c.name, who, full, why)
		}
		w.count("sto_4", -c.here)
	}
}
