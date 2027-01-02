package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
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
	write(s.t, filepath.Join(at, configFile), fmt.Sprintf("name = \"trial\"\n[machine]\n%s[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n", s.grace)+config)
	write(s.t, filepath.Join(at, machinesFile), fmt.Sprintf("max_stories = %d\n", cmp.Or(s.items, 1)))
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
		var m *member
		if s.moves {
			var deploy func(string) string
			m, deploy = s.movable(of, "")
			s.deploys = append(s.deploys, deploy)
		} else {
			m = s.member(of, false)
			_, err := m.Join(s.t.Context(), m.server, "")
			must(s.t, err)
		}
		fl.hosts = append(fl.hosts, m)
	}
	for i, m := range fl.hosts {
		if s.unswept {
			m.swept = time.Now().Add(24 * time.Hour)
		}
		m.aroundWork = s.around
		if s.hands {
			m.serveNext(takes)
		} else {
			m.serve()
		}
		if i == 0 {
			m.says("this machine is prime under number")
		} else {
			m.says("this machine stands by for work")
		}
	}
	return fl
}

func (fl *fleet) joins() *member {
	fl.t.Helper()
	w := fl.hosts[0].clone()
	git(fl.t, w.child, "remote", "set-url", "origin", fl.bare)
	m := fl.member(w, true)
	_, err := m.Join(fl.t.Context(), m.server, "")
	must(fl.t, err)
	m.serve()
	return m
}

func (fl *fleet) ready() {
	fl.t.Helper()
	fl.hosts[0].until("every host says what it can do", func() bool {
		known := fl.hosts[0].role.known()
		return len(known) == len(fl.hosts) && !slices.ContainsFunc(known, func(h cloud.Host) bool {
			o, _ := offered(h)
			remote, lacks := hasNot(o, []string{remoteOf("child")})
			return o.Check == nil || o.Check.State == cloud.CheckRuns || !h.Serves || o.Lacks[repositoryOf("child")] != "" || !slices.Contains(o.Has, repositoryOf("child")) || remote != "" && !lacks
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

func (m *member) went(id, step string) string {
	m.t.Helper()
	var parts []string
	for _, e := range m.events0() {
		if e.Subject != id || e.Station != step || e.Operation != engine.OpStarted && e.Operation != engine.OpLapsed {
			continue
		}
		var a engine.Action
		must(m.t, json.Unmarshal([]byte(e.Evidence), &a))
		if e.Operation == engine.OpStarted {
			parts = append(parts, "given to "+a.Worker)
		} else {
			parts = append(parts, "given back by "+a.Worker+": "+a.Reason)
		}
	}
	return id + " was " + strings.Join(parts, ", ")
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

var hold = "echo start >> $stage/$SATELLE_ITEM\n" + awaits("$stage/open-$SATELLE_ITEM") + "echo $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"

func (m *member) waits(id string, want ...string) {
	m.t.Helper()
	m.lists(id, func(s Status) []Line { return s.Waits }, want...)
}

func (m *member) lists(id string, of func(Status) []Line, want ...string) {
	m.t.Helper()
	m.until(fmt.Sprintf("status says of %s %q", id, want), func() bool {
		f, err := Open(m.Root)
		must(m.t, err)
		defer f.Close()
		now, err := f.Status(m.t.Context())
		must(m.t, err)
		return slices.ContainsFunc(of(now), func(l Line) bool {
			return l.Item == id && !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(l.What, w) })
		})
	})
}

func (m *member) obstacleOf(id string) (obstacle, bool) {
	found, ok := m.Factory.waits.Load(id)
	if !ok {
		return obstacle{}, false
	}
	return found.(obstacle), true
}

func TestAStepGoesOnlyWhereItsSecretAndItsRepositoryAreAndTheCommitComesBackByTheGitRemote(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.unswept = true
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
	getsMoon := func(m *member) {
		git(t, filepath.Dir(m.Root), "clone", "--quiet", fl.bare, "moon")
		m.able.forget(repositoryOf("moon"))
		m.able.forget(remoteOf("moon"))
	}
	must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "moon"}, ann))
	a.waits("sto_2", nobody, "m1: it has not got repository moon: ", "m2: it has not got a git remote of repository moon: ")
	getsMoon(a)
	a.raise("sto_1")
	const lacks = "m2: it has not got secret ONE: "
	a.waits("sto_1", "m1: it has not got secret ONE: ", lacks)
	b.waits("sto_1", "m1: it has not got secret ONE: ", lacks)
	a.until("the story without the secret ends", func() bool { return a.ended("sto_2") })
	for _, step := range a.did("sto_2", engine.OpStarted) {
		if step.Worker != "host 1" {
			t.Errorf("AC5: %s has not got the repository and was given %s", step.Worker, step.Step)
		}
	}
	if len(a.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("AC5: a step was given to a host that cannot do it")
	}

	write(t, filepath.Join(filepath.Dir(b.Root), "one"), value+"\n")
	b.able.forget(secretOf("ONE"))
	a.until("the other story ends", func() bool { return a.ended("sto_1") })
	if first := a.did("sto_1", engine.OpStarted)[0]; first.Worker != "host 2" || first.Step != "first" {
		t.Errorf("AC5: the first step of sto_1 was given to %q", first.Worker)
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
	ended := func(id string) (string, bool) { return map[string]string{"sto_1": it.Revision.ID}[id], id == "sto_1" }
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

func (fl *fleet) allKeepOne(value string) {
	fl.t.Helper()
	for _, m := range fl.hosts {
		m.keeps(value)
	}
	fl.hosts[0].until("the prime knows that every host has the secret", func() bool {
		return !slices.ContainsFunc(fl.hosts[0].role.known(), func(h cloud.Host) bool {
			o, _ := fl.hosts[0].offerOf(h)
			return !slices.Contains(o.Has, secretOf("ONE"))
		})
	})
}

func TestAStepWhoseSecretCannotBeReadGoesToAMachineThatCanReadIt(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		const value = "a-value-of-one-4717"
		fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
			"small.toml": usesOne,
			"plain.toml": "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		}, map[string]string{"one": readsOne, "use": "echo \"it is $ONE\"\n", "hold": hold})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		fl.allKeepOne(value)
		by := func(id, operation string) (who []string) {
			for _, did := range a.did(id, operation) {
				who = append(who, did.Worker)
			}
			return who
		}
		must(t, os.Remove(a.vaultOne()))
		a.raise("sto_1")
		a.until("the story ends", func() bool { return a.ended("sto_1") })
		if started, lapsed := by("sto_1", engine.OpStarted), by("sto_1", engine.OpLapsed); !slices.Equal(started, []string{"host 1", "host 2"}) || !slices.Equal(lapsed, []string{"host 1"}) {
			t.Errorf("the step was given to %q, and lapsed on %q", started, lapsed)
		}
		if done := resultsIn(t, a.events0(), "sto_1"); len(done) != 1 || done[0].Verdict != engine.Passed {
			t.Errorf("the step ended as %+v", done)
		}

		must(t, os.Remove(b.vaultOne()))
		a.raise("sto_2")
		a.waits("sto_2", nobody, "m1: "+noOne, "m2: "+noOne)
		a.raise("sto_3")
		a.waits("sto_3", nobody, "m1: "+noOne, "m2: "+noOne)
		for _, id := range []string{"sto_plain1", "sto_plain2"} {
			a.raiseAs(id, "child", "plain")
			a.until(id+" is started", a.started(id))
		}
		fl.open("sto_plain1", "sto_plain2")
		if one, other := by("sto_plain1", engine.OpStarted), by("sto_plain2", engine.OpStarted); len(one) != 1 || len(other) != 1 || one[0] == other[0] {
			t.Errorf("the stories without the secret were given to %q and %q", one, other)
		}
		if started, lapsed := by("sto_2", engine.OpStarted), by("sto_2", engine.OpLapsed); !slices.Equal(started, []string{"host 2"}) || !slices.Equal(lapsed, started) || len(by("sto_3", engine.OpStarted)) != 0 {
			t.Errorf("without the secret sto_2 was given to %q and lapsed on %q, and sto_3 was given to %q", started, lapsed, by("sto_3", engine.OpStarted))
		}

		now, err := a.Status(t.Context())
		must(t, err)
		text, err := json.Marshal(now)
		must(t, err)
		said := []string{string(text), a.said.String(), b.said.String()}
		for _, e := range a.events0() {
			said = append(said, e.Evidence)
		}
		said = append(said, s.memory.Texts()...)
		if all := strings.Join(said, "\n"); strings.Contains(all, value) || strings.Contains(all, printedOne) || !strings.Contains(all, "it is [hidden]") {
			t.Error("the value or what the script of the secret printed left its host, or the test did not see what the command said")
		}
	})
}

func TestTheNextLookForAnAnswerIsMadeWhereTheSecretCanBeRead(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{"small.toml": askedFlow,
		"rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nsecrets = [\"ONE\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"},
		map[string]string{"one": readsOne, "send": "echo sent >> $stage/sent\n", "reply": "pwd >> $stage/replies\n[ -e $stage/open ] || exit 75\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.allKeepOne("a-value-of-one-4718")
	a.raise("sto_1")
	looks := func(m *member) func() bool {
		return func() bool {
			at, _ := os.ReadFile(filepath.Join(fl.stage, "replies"))
			return strings.Contains(string(at), m.Root+"/")
		}
	}
	a.until("the prime looks for the answer", looks(a))
	if looks(b)() {
		t.Fatal("the other host looked before the prime lost the secret")
	}
	must(t, os.Remove(a.vaultOne()))
	a.until("the other host looks for the answer", looks(b))
	ofGate := func() (n int) {
		for _, r := range resultsIn(t, a.events0(), "sto_1") {
			if r.Gate == "asked" {
				n++
			}
		}
		return n
	}
	if n := ofGate(); n != 1 {
		t.Errorf("the gate has %d results before its answer", n)
	}
	write(t, filepath.Join(fl.stage, "open"), "")
	a.until("the story ends with the answer", func() bool { return a.ended("sto_1") })
	if sent := read(t, fl.stage, "sent"); sent != "sent\n" {
		t.Errorf("the question was asked as %q", sent)
	}
}

func TestWorkGoesOnlyToAMachineThatHasTheToolsOfTheList(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"../tools.toml": listOf("quill", "1.2")}, nil)
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	const lack = "its machine check has not passed: tool quill 1.2: quill is not on the PATH; install quill 1.2 from https://tools.example/quill"
	a.waits("sto_1", "no machine can do it: ", "m1: "+lack, "m2: "+lack)
	b.gets("quill", "1.2")
	a.until("the story ends", func() bool { return a.ended("sto_1") })
	for _, step := range a.did("sto_1", engine.OpStarted) {
		if step.Worker != "host 2" {
			t.Errorf("the script was given to %s, which has not got its tool", step.Worker)
		}
	}
	b.until("the prime tells the others what it lacks and how to mend it", func() bool {
		return slices.ContainsFunc(b.role.known(), func(h cloud.Host) bool {
			return h.Prime && h.Check() != nil && strings.Contains(h.Check().Says(), lack) && len(h.Nowhere()) == 0
		})
	})
}

func TestAStepWhoseLeaseEndsIsGivenOutAgainAndTheLateResultIsRefused(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.grace = "work_grace = \"30m\"\n"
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
		m.lists("sto_3", func(s Status) []Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: it works on 1 of 1 items")
	}

	b.cutOff()
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	write(t, filepath.Join(fl.stage, "open-sto_3"), "")
	a.until("the prime ends its own", func() bool { return a.ended("sto_1") && a.ended("sto_3") })
	s.silent(4*time.Minute, 2)
	a.keepsWorkOf(2, 4*time.Minute)
	if lapsed := a.did("sto_2", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("AC3: the work was taken back before its time was over: %+v", lapsed)
	}
	s.silent(30*time.Minute, 2)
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

func TestAMachineBeginsNoWorkUnderALeaseThatHasRunOut(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	h.begin("host 1")
	begun := h.Book.Begun(func(engine.Action) bool { return true })
	l := cloud.Lease{ID: 7, Event: begun[0].Event(), Host: 1}
	t.Cleanup(h.share.stop)
	for _, left := range []int64{-1, 0, 1000} {
		l.Milliseconds = left
		must(t, h.Factory.take(t.Context(), []cloud.Lease{l}))
		if began := h.share.carries(l.Event); began != (left > 0) {
			t.Errorf("with %d milliseconds left on its lease the work is begun: %v", left, began)
		}
	}
}

var leaves = "leave $stage/left-$SATELLE_ITEM-$SATELLE_ATTEMPT\n" + hold

const parks = "[steps.parked]\npark = true\n[[route]]\nfrom = [\"*\"]\nto = \"parked\"\n"

func (s *site) leaving() (fl *fleet, left map[string][]int) {
	s.t.Helper()
	s.grace = noGrace
	fl = s.fleet(2, "", map[string]string{"small.toml": twoSteps + parks, "rules.toml": seen}, map[string]string{"hold": leaves, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.hosts[0]
	fl.ready()
	left = map[string][]int{}
	for i, id := range []string{"sto_1", "sto_2"} {
		a.raise(id)
		a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
		if who := a.runs(id); who != fmt.Sprintf("host %d", i+1) {
			s.t.Fatalf("%s is with %s", id, who)
		}
		left[id] = pidsIn(s.t, filepath.Join(fl.stage, "left-"+id+"-1"))
	}
	return fl, left
}

func TestWhatAStepStartedEndsWithItsLeaseAndWhenItsStoryMoves(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		ids  []string
		ends func(s *site, a, b *member, id string)
	}{
		{"the lease lapses", []string{"sto_2"}, func(s *site, a, b *member, id string) {
			b.cut.Store(true)
			a.until("the lease has ended", func() bool {
				cloudtest.Exec(s.t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp() WHERE host = 2", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
				return len(a.did(id, engine.OpLapsed)) == 1
			})
			b.cut.Store(false)
		}},
		{"the story moves", []string{"sto_2", "sto_1"}, func(s *site, a, _ *member, id string) {
			must(s.t, a.Book.Move(id, "parked", "", "it waits", ann))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl, left := s.leaving()
			a, b := fl.hosts[0], fl.hosts[1]
			for _, id := range c.ids {
				c.ends(s, a, b, id)
				a.until("what "+id+" started has ended", func() bool { return allDead(left[id]) })
				if id == "sto_2" && slices.ContainsFunc(left["sto_1"], dead) {
					t.Error("a program of another step was ended")
				}
			}
		})
	}
}

func TestWorkGivenToAHostWhoseSignInWasJustRevokedLapsesAndIsDoneElsewhere(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.hosts[0]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", func() bool { return a.runs("sto_1") == "host 1" })

	held, open := make(chan struct{}), make(chan struct{})
	reached, release := sync.OnceFunc(func() { close(held) }), sync.OnceFunc(func() { close(open) })
	t.Cleanup(release)
	asked := func(r *http.Request) {
		if r.URL.Path != cloud.PrimePath {
			return
		}
		var b cloud.Beat
		body, err := io.ReadAll(r.Body)
		if r.Body = io.NopCloser(bytes.NewReader(body)); err == nil && json.Unmarshal(body, &b) == nil && len(b.Gives) != 0 {
			reached()
			<-open
		}
	}
	a.asked.Store(&asked)
	a.raise("sto_2")
	a.until("the beat that gives the second to the other host is held", func() bool {
		select {
		case <-held:
			return true
		default:
			return false
		}
	})
	cloudtest.Exec(t, s.Owner, "DELETE FROM cloud.credentials WHERE id = 2")
	release()
	for _, id := range []string{"sto_1", "sto_2"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	a.until("both end", func() bool { return a.ended("sto_1") && a.ended("sto_2") })

	starts, lapsed := a.did("sto_2", engine.OpStarted), a.did("sto_2", engine.OpLapsed)
	if starts[0].Worker != "host 2" || len(starts) < 2 || slices.ContainsFunc(starts[1:], func(s engine.Action) bool { return s.Worker != "host 1" }) {
		t.Errorf("the work was given out as %+v", starts)
	}
	if len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, "is no longer a machine of this factory") {
		t.Errorf("what lapsed is %+v", lapsed)
	}
	if got := read(t, fl.stage, "sto_2"); got != "start\n" {
		t.Errorf("the step was run as %q", got)
	}
}

func TestAStoryPutOnHoldWhileItsWorktreeIsMadeLeavesItsMachineFreeForAnother(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", func() bool { return a.runs("sto_1") == "host 1" })
	halted, goOn := b.halts()
	a.raise("sto_2")
	a.until("the second machine makes the worktree of the second", halted)
	entry := filepath.Join(b.child, ".git", "worktrees", "sto_2")
	write(t, filepath.Join(entry, "commondir"), "")
	must(t, a.Hold("sto_2", "", time.Time{}, "it has to wait", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}))
	b.says("the worktree of sto_2 in repository child at " + b.child + " was half made since ")
	if exists(entry) || exists(b.workDir("sto_2")) {
		t.Error("a half-made worktree is left")
	}
	goOn()
	write(t, filepath.Join(fl.stage, "open-sto_3"), "")
	a.raise("sto_3")
	a.until("the third ends", func() bool { return a.ended("sto_3") })
	starts := slices.DeleteFunc(a.did("sto_3", engine.OpStarted), func(s engine.Action) bool { return s.Step != "first" })
	if len(starts) != 1 || starts[0].Worker != "host 2" {
		t.Errorf("the third was started as %+v", starts)
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first ends", func() bool { return a.ended("sto_1") })
}

func TestTheNextPrimeGoesOnWithTheLeasesThatRunAndWithTheCommitsOfTheOthers(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	const ran = time.Hour
	began := time.Now()
	limited := strings.Replace(twoSteps, "command = \"hold\"", "command = \"hold\"\nlimit = \"3h\"", 1)
	fl := s.fleet(3, "", map[string]string{"small.toml": limited, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b, c := fl.hosts[0], fl.hosts[1], fl.hosts[2]
	fl.ready()
	ids := []string{"sto_1", "sto_2", "sto_3"}
	for _, id := range ids {
		a.raise(id)
		a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
	}
	if a.runs("sto_1") != "host 1" || a.runs("sto_2") != "host 2" || a.runs("sto_3") != "host 3" {
		t.Fatalf("AC1: the work is with %s, %s and %s\n%s\n%s\n%s", a.runs("sto_1"), a.runs("sto_2"), a.runs("sto_3"), a.went("sto_1", "first"), a.went("sto_2", "first"), a.went("sto_3", "first"))
	}
	a.until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	event := map[string]uint64{"sto_2": fl.lastStart("sto_2"), "sto_3": fl.lastStart("sto_3")}
	a.stop()
	b.scripts.takes([]scriptAt{{Event: event["sto_2"], Ago: ran.Milliseconds()}}, time.Now())
	c.scripts.takes([]scriptAt{{Event: event["sto_3"], Ago: ran.Milliseconds()}}, time.Now())
	var prime *member
	b.until("another is prime", func() bool {
		for _, m := range []*member{b, c} {
			if strings.Contains(m.said.String(), "this machine is prime under number") {
				prime = m
			}
		}
		return prime != nil
	})
	for id, of := range event {
		prime.until("the next lead knows how long "+id+" has run", func() bool {
			s := prime.scripts.sees(of, nil, time.Now())
			return s.Ran >= ran && s.Began.Before(began)
		})
	}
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

func TestAWorktreeThatIsBehindFollowsTheLedgerAndWorkDoneHereCounts(t *testing.T) {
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

func TestWhatAHostHasIsLookedAtAgainWhenItWasFoundWantingAndForgottenWhenItFails(t *testing.T) {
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
	a.learn("one", time.Hour, 0, func() error {
		a.fails("one", fmt.Errorf("gone since"))
		return nil
	})
	if o := a.offer(nil); o.Lacks["one"] != "gone since" {
		t.Errorf("a look that began before the failure counts: %+v", o)
	}
	a.ages("one")
	a.learn("one", time.Hour, 0, look(nil))
	if o := a.offer(nil); !slices.Equal(o.Has, []string{"one"}) || len(o.Lacks) != 0 {
		t.Errorf("the next look does not count: %+v", o)
	}
}

func runsAs(t *testing.T, model, script string) {
	t.Helper()
	path := filepath.Join(os.Getenv("STAGE"), "as", model)
	write(t, path, "#!/bin/sh\n"+script)
	must(t, os.Chmod(path, 0o755))
	t.Cleanup(func() { os.Remove(path) })
}

func TestAnAgentAtItsLimitHandsOverToItsFallbackOnAnotherHostAndEachHostSaysWhatWaits(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		for _, name := range []string{"coder", "alone"} {
			runsAs(t, "at-its-limit-"+name, `case $(cat) in *sto_2*) echo half > half ;; esac
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'
exit 1
`)
		}
		s := memorySite(t)
		agent := func(name, family, more string) string {
			return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = \"at-its-limit-%s\"\nfamily = \"%s\"\nlimit = \"1m\"\nagain = \"1h\"\n%s", name, name, family, more)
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
	})
}

func TestThePrimeGivesItselfNoStepBeforeItKnowsThatItHasWhatTheStepNeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
		"small.toml": strings.Replace(twoSteps, "command = \"hold\"", "command = \"small\"\nsecrets = [\"ONE\"]", 1), "rules.toml": seen,
	}, map[string]string{"one": "while [ ! -e ../open ]; do sleep 0.1; done\necho a-value-of-one-4712\n", "look": "true\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.waits("sto_1", "m1: it has not said that it has secret ONE", "m2: it has not said that it has secret ONE")
	write(t, filepath.Join(filepath.Dir(b.Root), "open"), "")
	a.until("the first step is given out", func() bool { return len(a.did("sto_1", engine.OpStarted)) != 0 })
	if first := a.did("sto_1", engine.OpStarted)[0]; first.Worker != "host 2" {
		t.Errorf("AC5: the step was given to %q, which does not know that it has the secret", first.Worker)
	}
	a.until("the story ends", func() bool { return a.ended("sto_1") })
	write(t, filepath.Join(filepath.Dir(a.Root), "open"), "")
}

func TestTheOnlyHostThatJoinedIsNamedByWhatItDoes(t *testing.T) {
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

func TestAnAnswerThatNobodyWaitsForIsDroppedWhileItsGateIsOpen(t *testing.T) {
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

type ahead struct {
	*trial
	place
	old, now engine.Revision
}

func newAhead(t *testing.T) *ahead {
	t.Helper()
	w := newSmall(t)
	write(t, filepath.Join(w.Root, folder, "workflows", "small.toml"), strings.NewReplacer("\"hold\"\n", "\"small\"\ngates = [\"seen\"]\n").Replace(twoSteps))
	write(t, filepath.Join(w.Root, folder, "workflows", "rules.toml"), strings.Replace(seen, "\"look\"", "\"small\"", 1))
	git(t, w.Root, "commit", "--quiet", "-am", "A gate")
	w.apply()
	w.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
	h := &ahead{trial: w, place: w.story("sto_1", "child")}
	h.old = w.revision("sto_1")
	must(t, w.Book.Revise("sto_1", h.old, ann))
	w.revision("sto_1")
	w.commit(h.place, "recorded")
	h.now = w.revision("sto_1")
	must(t, w.Book.Revise("sto_1", h.now, ann))
	return h
}

func (h *ahead) begin(who string) engine.Action {
	h.t.Helper()
	due, err := h.Book.Due()
	must(h.t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })
	if i < 0 {
		h.t.Fatal("nothing is due")
	}
	must(h.t, h.Book.Do(due[i], satelle, who))
	return due[i]
}

func (h *ahead) stopped(who string) {
	h.t.Helper()
	h.begin(who)
	must(h.t, h.Book.Lapse("sto_1", who, "stopped", satelle))
}

func (h *ahead) finished(who string) {
	h.t.Helper()
	r := h.begin(who).Answer(engine.Passed, "")
	r.After = &h.now
	must(h.t, h.Book.Finish(r, satelle))
}

func (h *ahead) again() {
	h.t.Helper()
	must(h.t, h.Close())
	hosts := h.role.known()
	f, err := Open(h.Root)
	must(h.t, err)
	f.role.know(hosts)
	h.Factory = f
}

func (h *ahead) head() string { return git(h.t, h.dir, "rev-parse", "HEAD") }

func TestAWorktreeIsResetOnlyWhenItIsNotAheadOrAnotherHostWorkedSince(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		do    func(h *ahead) string
		stays bool
	}{
		"ahead of a revision that it was not seen at": {func(h *ahead) string {
			h.stopped("host 1")
			return h.commit(h.place, "last")
		}, true},
		"ahead, and another host finished since": {func(h *ahead) string {
			h.revision("sto_1")
			h.stopped("host 1")
			last := h.commit(h.place, "last")
			h.finished("host 2")
			return last
		}, false},
		"ahead, and another host finished since, and a gate was started here": {func(h *ahead) string {
			h.revision("sto_1")
			h.stopped("host 1")
			last := h.commit(h.place, "last")
			h.finished("host 2")
			if a := h.begin("host 1"); a.Gate != "seen" {
				h.t.Fatalf("%+v was started", a)
			}
			return last
		}, false},
		"ahead by what was done after another host finished": {func(h *ahead) string {
			h.revision("sto_1")
			h.finished("host 2")
			h.revision("sto_1")
			return h.commit(h.place, "last")
		}, true},
		"on another line": {func(h *ahead) string {
			git(h.t, h.dir, "reset", "--quiet", "--hard", h.old.ID)
			return h.commit(h.place, "last")
		}, false},
	} {
		for _, reopened := range []bool{false, true} {
			for _, given := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, reopened %v, given %v", what, reopened, given), func(t *testing.T) {
					t.Parallel()
					h := newAhead(t)
					last := c.do(h)
					if reopened {
						h.again()
					}
					want := h.now.ID
					if c.stays {
						want = last
					}
					if given {
						must(t, h.bring(t.Context(), h.place, engine.Action{Item: "sto_1", Revision: h.now}))
					} else if got := h.revision("sto_1").ID; got != want {
						t.Errorf("the revision is %s and not %s", got, want)
					}
					if got := h.head(); got != want {
						t.Errorf("the worktree is at %s and not at %s", got, want)
					}
				})
			}
		}
	}
}

func TestAGateIsNotRunOnAHeadThatIsAheadOfItsRevision(t *testing.T) {
	t.Parallel()
	for _, kind := range []engine.Kind{engine.KindCommand, engine.KindAsk, engine.KindCheck, engine.KindCold} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			h := newAhead(t)
			bare := filepath.Join(t.TempDir(), "child.git")
			git(t, h.child, "clone", "--quiet", "--bare", h.child, bare)
			git(t, h.child, "remote", "add", "origin", bare)
			ran := 0
			h.runners = map[engine.Kind]engine.Runner{kind: h.runner(func(context.Context, engine.Action) (engine.Report, error) {
				ran++
				return engine.Report{Verdict: engine.Passed}, nil
			})}
			h.stopped("host 1")
			last := h.commit(h.place, "last")
			a := engine.Action{Item: "sto_1", Kind: kind, Gate: "seen", Revision: h.now, Session: "none"}
			p := h.carryOut(t.Context(), a)
			if ran != 0 || p.Lost != "" || p.Now == nil || p.Now.ID != last || !p.Barred || p.Report.Verdict != engine.Cannot || h.head() != last {
				t.Fatalf("the gate ran %d times, the worktree is at %s, and %+v came back", ran, h.head(), p)
			}
			if got := git(t, bare, "rev-parse", shared("sto_1", last)); got != last {
				t.Errorf("the git remote has %s", got)
			}
			must(t, h.Book.Revise("sto_1", *p.Now, ann))
			a.Revision = *p.Now
			if p := h.carryOut(t.Context(), a); ran != 1 || p.Report.Verdict != engine.Passed {
				t.Errorf("the gate ran %d times on the revision of the ledger: %+v", ran, p)
			}
		})
	}
}

func TestAGateDoesNotRunWhenItsWorktreeIsMovedAsItBegins(t *testing.T) {
	t.Parallel()
	for _, kind := range []engine.Kind{engine.KindCommand, engine.KindAsk, engine.KindCheck, engine.KindCold} {
		for _, earlier := range []bool{false, true} {
			name := "the ledger goes on"
			if earlier {
				name = "a gate of an earlier revision"
			}
			t.Run(string(kind)+", "+name, func(t *testing.T) {
				t.Parallel()
				h := newAhead(t)
				h.upstream("origin", "main")
				given := h.now
				if earlier {
					git(t, h.dir, "reset", "--quiet", "--hard", h.old.ID)
					given = engine.Revision{ID: h.commit(h.place, "other"), Base: h.now.Base}
					must(t, h.Book.Revise("sto_1", given, ann))
				}
				ran, moved := 0, ""
				real := h.runner(func(context.Context, engine.Action) (engine.Report, error) {
					ran++
					return engine.Report{Verdict: engine.Passed}, nil
				})
				h.runners = map[engine.Kind]engine.Runner{kind: stoodIn(func(ctx context.Context, a engine.Action) engine.Report {
					if earlier {
						must(t, h.bring(ctx, h.place, engine.Action{Item: "sto_1", Revision: h.now}))
					} else {
						h.commit(h.place, "next")
						must(t, h.Book.Revise("sto_1", h.revision("sto_1"), ann))
					}
					moved = h.head()
					return real.Run(ctx, a)
				})}
				p := h.carryOut(t.Context(), engine.Action{Item: "sto_1", Kind: kind, Gate: "seen", Revision: given, Session: "none"})
				if moved == given.ID || earlier && moved != h.now.ID {
					t.Fatalf("the worktree was moved from %s to %s", given.ID, moved)
				}
				if ran != 0 {
					t.Fatalf("the gate of %s ran at %s: %+v", given.ID, moved, p)
				}
				if earlier && (p.Lost == "" || p.Unfit) {
					t.Errorf("the gate is not given back to be started again: %+v", p)
				}
				if !earlier && (p.Lost != "" || !p.Barred || p.Report.Verdict != engine.Cannot || p.Now == nil || p.Now.ID != moved) {
					t.Errorf("the gate does not say that the work goes on at %s: %+v", moved, p)
				}
			})
		}
	}
}

func TestGatesOfAStoryThatBeginWhileAnotherFetchHoldsTheRefAllGetItsCommitAndRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		held   string
		landed bool
	}{
		"the commit is shared":  {"refs/satelle/got/sto_1", false},
		"the commit has landed": {"refs/satelle/landed/sto_1", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const gates = 4
			h := newAhead(t)
			bare := h.upstream("origin", "main")
			main := git(t, bare, "rev-parse", "main")
			commit := lands(t, bare, "main", "elsewhere")
			if !c.landed {
				git(t, bare, "update-ref", shared("sto_1", commit), commit)
				git(t, bare, "update-ref", "refs/heads/main", main)
			}
			if h.place.commit(t.Context(), commit) != "" {
				t.Fatal("the commit is there before it is fetched")
			}
			must(t, h.Book.Revise("sto_1", engine.Revision{ID: commit, Base: main}, ann))
			ran := make(chan string, gates)
			h.runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.runner(func(context.Context, engine.Action) (engine.Report, error) {
				if !exists(filepath.Join(h.dir, "elsewhere")) {
					t.Error("the file of the commit is not in the worktree")
				}
				ran <- h.place.commit(t.Context(), "HEAD")
				return engine.Report{Verdict: engine.Passed}, nil
			})}
			holdsRefs(t, h.child, "update "+c.held+" "+main)
			var all sync.WaitGroup
			for range gates {
				all.Go(func() {
					p := h.carryOut(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Gate: "seen", Revision: engine.Revision{ID: commit}})
					if p.Lost != "" || p.Report.Verdict != engine.Passed {
						t.Errorf("a gate came back with %+v", p)
					}
				})
			}
			all.Wait()
			close(ran)
			count := 0
			for at := range ran {
				count++
				if at != commit {
					t.Errorf("a gate ran at %s and not at %s", at, commit)
				}
			}
			if count != gates {
				t.Errorf("%d of %d gates ran", count, gates)
			}
		})
	}
}

func TestALateCommitOfALostAttemptDoesNotCount(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	h.revision("sto_1")
	h.stopped("host 1")
	found, _ := h.turns.LoadOrStore("sto_1", &turn{})
	held := found.(*turn)
	held.work.Lock()
	h.finished("host 2")
	if got := h.revision("sto_1").ID; got != h.now.ID {
		t.Fatalf("the revision is %s", got)
	}
	late := h.commit(h.place, "late")
	held.work.Unlock()
	if got := h.revision("sto_1").ID; got != h.now.ID {
		t.Errorf("the late commit %s counts: the revision is %s", late, got)
	}
	if got := git(t, h.child, "for-each-ref", "--format=%(objectname)", "refs/satelle/left/sto_1/"); got != late {
		t.Errorf("%q is kept and not the late commit %s", got, late)
	}
}

func TestWorkGivenToAHostThatStandsByIsKeptWhenItsMarkIsOld(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	h.stopped("host 1")
	last := h.commit(h.place, "last")
	h.again()
	h.role.set(true, true, 1, time.Now().Add(time.Hour))
	a := h.begin("host 1")
	must(t, h.bring(t.Context(), h.place, a))
	if got := h.head(); got != last {
		t.Errorf("the work goes on from %s and not from %s", got, last)
	}
}

func TestAHostThatStandsByIsStoppedInAStepAndItsWorkReachesThePrime(t *testing.T) {
	t.Parallel()
	runsAs(t, "stopped-in-a-step", `case $(cat) in
*sto_2*)
	if [ ! -e half ]; then
		echo half > half
		exec sleep 300
	fi
	echo more > more ;;
esac
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{
		"small.toml":      "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"work.toml":       "name = \"work\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"rules.toml":      seen,
		"../skills/do.md": "Do it.\n",
		"../agents.toml":  "[agents.coder]\nprogram = \"claude\"\nmodel = \"stopped-in-a-step\"\nfamily = \"one\"\nlimit = \"5m\"\n",
	}, map[string]string{"hold": hold, "look": "test -e half\ntest -e more\necho $SATELLE_REVISION >> $stage/judged\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "work"}, ann))
	b.until("the other host has changed the files", func() bool { return exists(filepath.Join(b.workDir("sto_2"), "half")) })
	b.stop()
	kept := git(t, b.child, "rev-parse", "refs/heads/satelle/sto_2")
	if got := git(t, b.child, "show", kept+":half"); got != "half" {
		t.Fatalf("the stopped step left %q", got)
	}
	must(t, b.Close())
	f, err := Open(b.Root)
	must(t, err)
	b.Factory = f
	b.serve()
	a.until("the second ends", func() bool { return a.ended("sto_2") })
	it, err := a.item("sto_2")
	must(t, err)
	git(t, a.child, "merge-base", "--is-ancestor", kept, it.Revision.ID)
	if got := git(t, a.child, "show", it.Revision.ID+":half", it.Revision.ID+":more"); got != "half\nmore" {
		t.Errorf("the last commit holds %q", got)
	}
	if got := strings.TrimSpace(read(t, fl.stage, "judged")); got != it.Revision.ID {
		t.Errorf("the gate judged %q, and the ledger names %s", got, it.Revision.ID)
	}
	for _, step := range a.did("sto_2", engine.OpStarted) {
		if step.Gate == "" && step.Worker != "host 2" {
			t.Errorf("the step was given to %s", step.Worker)
		}
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first ends", func() bool { return a.ended("sto_1") })
}

func TestWorkOfAStoppedAgentReachesTheNextPrimeFromAMachineThatIsNotPrime(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "claude"), `#!/bin/sh
cat > /dev/null
[ -e half ] || echo half > half
echo $$ >> ../pids
[ ! -e ../asleep ] || exec sleep 300
echo more > more
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
	must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	orchestrator := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}
	for name, restarts := range map[string]bool{"it goes on running": false, "it is started again": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl := s.fleet(2, "", map[string]string{"small.toml": works, "../skills/do.md": "Do it.\n", "../agents.toml": coder}, nil)
			a, b := fl.hosts[0], fl.hosts[1]
			fl.ready()
			b.stop()
			serveAgain := func(m *member) {
				m.stop()
				must(t, m.Close())
				f, err := Open(m.Root)
				must(t, err)
				m.Factory = f
				m.serve()
			}
			write(t, a.runtime("work", "asleep"), "")
			refuses := filepath.Join(fl.bare, "hooks", "pre-receive")
			write(t, refuses, "#!/bin/sh\nexit 1\n")
			must(t, os.Chmod(refuses, 0o755))
			a.raise("sto_1")
			half := filepath.Join(a.workDir("sto_1"), "half")
			a.until("the agent has changed the files", func() bool { return exists(half) })
			serveAgain(a)
			var kept string
			a.until("the ledger names the commit that was kept", func() bool {
				it, err := a.item("sto_1")
				must(t, err)
				kept = it.Revision.ID
				return kept != "" && (tree{dir: a.child}).ref(t.Context(), kept+":half") != ""
			})
			var agents []int
			a.until("the agent works again", func() bool {
				agents = pidsIn(t, a.runtime("work", "pids"))
				return len(agents) == 2
			})
			stopped := func() {
				t.Helper()
				a.until("the agent is stopped", func() bool { return allDead(agents) })
			}
			if !restarts {
				must(t, a.Hold("sto_1", "", time.Time{}, "it has to wait", orchestrator))
				stopped()
			}
			b.serve()
			b.says("stands by for work")
			must(t, a.HandBack(t.Context()))
			b.until("it is prime", func() bool { _, may := b.role.may(); return may })
			a.until("it is not prime", func() bool { _, may := a.role.may(); return !may })
			if restarts {
				if b.runs("sto_1") == "" || allDead(agents) {
					t.Fatal("the agent ended before it was stopped")
				}
				serveAgain(a)
				stopped()
			} else {
				must(t, b.Unhold("sto_1", "", orchestrator))
			}
			b.lists("sto_1", func(s Status) []Line {
				a.share.hurry.Store(true)
				b.share.hurry.Store(true)
				return s.Waits
			}, kept, "which this machine does not hold")
			if got := git(t, fl.bare, "for-each-ref", shared("sto_1", kept)); got != "" {
				t.Fatalf("the git remote has %s", got)
			}
			must(t, os.Remove(refuses))
			b.until("the story ends", func() bool {
				a.Factory.paused.Clear()
				b.Factory.paused.Clear()
				return b.ended("sto_1")
			})
			it, err := b.item("sto_1")
			must(t, err)
			git(t, b.child, "merge-base", "--is-ancestor", kept, it.Revision.ID)
			if got := git(t, b.child, "show", it.Revision.ID+":half", it.Revision.ID+":more"); got != "half\nmore" {
				t.Errorf("the last commit holds %q", got)
			}
			begun := b.did("sto_1", engine.OpStarted)
			if last := begun[len(begun)-1].Worker; last != "host 2" {
				t.Errorf("the work was ended by %s", last)
			}
		})
	}
}

func TestAStepThatOnlyReadsEndsOnAMachineThatCannotPush(t *testing.T) {
	t.Parallel()
	s, stage := newSite(t, cloudtest.Migrated(t)), t.TempDir()
	w := newSmall(t)
	const roles = "[can_run.roles]\norchestrator = []\nsmith = [{ gate = \"seen\" }]\ntester = [\"small\"]\n"
	w.put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nonly_reads = true\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": seen + roles,
		"scripts/look":         "#!/bin/sh\ntest -e landed || exit 1\nwhile [ ! -e " + stage + "/open ]; do sleep 0.05; done\n",
	})
	bare := w.remote("")
	w.published()
	factory := git(t, w.Root, "remote", "get-url", "origin")
	a, b := s.pairOf(w)
	a.begun.CanRun, b.begun.CanRun = []string{engine.Orchestrator, "smith"}, []string{"tester"}
	b.onlyReads(bare)
	b.takesNoPush(b.Root, factory)
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	tip := lands(t, bare, "main", "landed")
	a.raise("sto_1")
	a.until("the gate looks at the work of the step", func() bool { return len(a.did("sto_1", engine.OpStarted)) == 2 })
	b.until("the second machine follows the commit", func() bool {
		at, _ := b.got.Load("sto_1")
		return at == tip
	})
	write(t, filepath.Join(stage, "open"), "")
	a.until("the story ends", func() bool { return a.ended("sto_1") })
	started := a.did("sto_1", engine.OpStarted)
	if len(started) != 2 || started[0].Worker != b.me() || started[1].Worker != a.me() || len(a.did("sto_1", engine.OpLapsed)) != 0 {
		t.Errorf("this was started: %+v", started)
	}
	if it := a.itemNow("sto_1"); it.Revision.ID != tip {
		t.Errorf("the story ended at %s and not at the commit %s of the branch", it.Revision.ID, tip)
	}
	if said := b.said.String(); strings.Contains(said, "is not shared with the git remote") || strings.Contains(said, "takes no push") {
		t.Errorf("the second machine says:\n%s", said)
	}
}

func TestASavedCommitIsPushedAgainUntilTheRemoteHasItOrTheLedgerNamesAnother(t *testing.T) {
	t.Parallel()
	inPlace := func(do func()) { do() }
	begin := func(t *testing.T) (h *ahead, bare string, said *cloudtest.Log, tell func(string)) {
		h = newAhead(t)
		bare = h.upstream("origin", "main")
		h.role.set(true, true, 1, time.Time{})
		said = &cloudtest.Log{}
		return h, bare, said, func(s string) { said.Write([]byte(s + "\n")) }
	}
	missing := func(h *ahead) []string { return h.offerWith(h.t.Context(), nil).Said().Missing }
	at := func(h *ahead, bare string) string {
		return git(h.t, bare, "for-each-ref", "--format=%(objectname)", "refs/heads/satelle/*.*")
	}
	refuse := func(h *ahead) {
		git(h.t, h.child, "remote", "set-url", "--push", "origin", filepath.Join(h.t.TempDir(), "away.git"))
	}
	t.Run("the push is refused", func(t *testing.T) {
		t.Parallel()
		h, bare, said, tell := begin(t)
		refuse(h)
		h.shareWork(t.Context(), tell, inPlace)
		until, ok := h.Factory.paused.Load(shared("sto_1", h.now.ID))
		if !ok || time.Until(until.(time.Time)) > time.Minute || !slices.Equal(missing(h), []string{"sto_1"}) || !strings.Contains(said.String(), "is not shared with the git remote") {
			t.Fatalf("the next try is at %v, %v is missing, and it says %q", until, missing(h), said.String())
		}
		git(t, h.child, "remote", "set-url", "--push", "origin", bare)
		h.Factory.paused.Clear()
		h.shareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != h.now.ID || len(missing(h)) != 0 {
			t.Errorf("the git remote has %q, and %v is missing", got, missing(h))
		}
	})
	t.Run("a push hangs", func(t *testing.T) {
		t.Parallel()
		h, bare, said, tell := begin(t)
		dir := t.TempDir()
		hangs, opens, slow := filepath.Join(dir, "hangs"), filepath.Join(dir, "opens"), filepath.Join(dir, "slow")
		write(t, slow, "#!/bin/sh\nmkdir "+hangs+" 2> /dev/null || exec git-receive-pack \"$@\"\nwhile [ ! -e "+opens+" ]; do sleep 0.1; done\nexit 1\n")
		must(t, os.Chmod(slow, 0o755))
		git(t, h.child, "config", "remote.origin.receivepack", slow)
		var first sync.WaitGroup
		h.shareWork(t.Context(), tell, first.Go)
		testutil.Until(t, 20*time.Millisecond, "the first push hangs", func() bool { return exists(hangs) }, said.String)
		h.Factory.paused.Clear()
		h.shareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != h.now.ID {
			t.Errorf("while one push hangs the git remote has %q", got)
		}
		write(t, opens, "")
		first.Wait()
		if len(missing(h)) != 0 || said.String() != "" {
			t.Errorf("after the commit was pushed %v is missing, and it says %q", missing(h), said.String())
		}
	})
	t.Run("this machine only reads", func(t *testing.T) {
		t.Parallel()
		h, bare, said, tell := begin(t)
		h.able.tries = map[string]bool{"child": false}
		h.shareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != "" || !strings.Contains(said.String(), "this machine may not push to it") {
			t.Errorf("the git remote has %q, and it says %q", got, said.String())
		}
		h, bare, said, tell = begin(t)
		h.able.tries = map[string]bool{"child": false}
		git(t, h.child, "update-ref", h.place.remoteTip(), h.now.ID)
		h.shareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != "" || said.String() != "" || len(missing(h)) != 0 {
			t.Errorf("of a commit of the branch the git remote has %q, %v is missing, and it says %q", got, missing(h), said.String())
		}
	})
	t.Run("the ledger names another", func(t *testing.T) {
		t.Parallel()
		h, bare, _, tell := begin(t)
		refuse(h)
		h.shareWork(t.Context(), tell, inPlace)
		h.commit(h.place, "next")
		next := h.revision("sto_1")
		must(t, h.Book.Revise("sto_1", next, ann))
		git(t, h.child, "remote", "set-url", "--push", "origin", bare)
		h.shareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != next.ID || len(missing(h)) != 0 {
			t.Errorf("the git remote has %q and not %s, and %v is missing", got, next.ID, missing(h))
		}
	})
	t.Run("another machine holds the commit", func(t *testing.T) {
		t.Parallel()
		h, bare, said, tell := begin(t)
		there := lands(t, bare, "main", "there")
		git(t, bare, "update-ref", shared("sto_1", there), there)
		must(t, h.Book.Revise("sto_1", engine.Revision{ID: there, Base: h.old.ID}, ann))
		h.shareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != there || h.repository.tree().commit(t.Context(), there) != "" || len(missing(h)) != 0 || said.String() != "" {
			t.Errorf("the git remote has %q, %v is missing, and it says %q", got, missing(h), said.String())
		}
	})
}

func TestThePrimeGivesAnItemToTheMachineWithTheMostRoom(t *testing.T) {
	w := newSmall(t)
	w.edit(machinesFile, "max_stories = 2", "max_stories = 3")
	git(t, w.Root, "commit", "--quiet", "-am", "Three items")
	w.apply()
	has := []string{repositoryOf("child"), remoteOf("child")}
	w.able.items = 3
	for _, need := range has {
		w.holdsAll(need)
	}
	numbers := func(two, three int) {
		hosts := []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}}
		for i, n := range []int{two, three} {
			text, err := offerText(offer{Items: n, Has: has})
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

func TestAMachineWhoseCheckHasFailedIsGivenNoStepAndNoGate(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	w.able.parts = []string{remoteOf("factory")}
	w.able.found[remoteOf("factory")] = finding{fault: "the remote origin takes no push"}
	failed := &cloud.Check{State: cloud.CheckFailed, Parts: []cloud.Part{{Name: remoteOf("factory"), Why: "the remote origin takes no push"}}}
	text, err := offerText(offer{Items: 9, Has: []string{repositoryOf("child"), remoteOf("child"), agentOf("writer")}, Check: failed})
	must(t, err)
	w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	all := []string{"**"}
	for name, a := range map[string]engine.Action{
		"a command":             {Kind: engine.KindCommand, Command: "small"},
		"a command with writes": {Kind: engine.KindCommand, Command: "small", Writes: all},
		"an agent":              {Kind: engine.KindAgent, Agent: "writer", Writes: all},
		"a gate with a command": {Kind: engine.KindCommand, Command: "small", Gate: "seen"},
		"a gate with a review":  {Kind: engine.KindCold, Agent: "writer", Gate: "seen"},
		"a gate that asks":      {Kind: engine.KindAsk, Command: "small", Gate: "seen", NoPlace: true},
		"a look for an answer":  {Kind: engine.KindCheck, Command: "small", Gate: "seen"},
	} {
		a.Item, a.Step = "sto_1", "first"
		if who, why, _ := w.assign(t.Context(), a); who != "" || !strings.HasPrefix(why, nobody) || strings.Count(why, "its machine check has not passed: "+remoteOf("factory")+": the remote origin takes no push") != 2 {
			t.Errorf("%s is given to %q: %s", name, who, why)
		}
	}
}

func TestAMachineThatTakesNothingNewIsGivenNoStepAndNoGate(t *testing.T) {
	t.Parallel()
	w := withAgents(t)
	w.put(map[string]string{machinesFile: "max_stories = 9\n[machines.nut]\nalias = \"n\"\n[machines.attic]\nalias = \"a\"\n"})
	w.able.items = 9
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	writer := agentOf("writer")
	w.holdsAll(writer)
	w.joinedBy(map[string]offer{"attic": {Items: 20, Type: engine.Dedicated, Has: []string{writer}}})
	w.begin("sto_2", "host 2")
	step := func(a engine.Action) engine.Action {
		a.Item, a.Step = cmp.Or(a.Item, "sto_1"), "first"
		return a
	}
	works := map[string]engine.Action{
		"a command":                         step(engine.Action{Kind: engine.KindCommand, Command: "small"}),
		"an agent":                          step(engine.Action{Kind: engine.KindAgent, Agent: "writer"}),
		"a command without a place":         step(engine.Action{Kind: engine.KindCommand, Command: "small", NoPlace: true}),
		"an agent without a place":          step(engine.Action{Kind: engine.KindAgent, Agent: "writer", NoPlace: true}),
		"a light gate with a command":       step(engine.Action{Kind: engine.KindCommand, Command: "small", Gate: "seen", NoPlace: true}),
		"a light gate with a review":        step(engine.Action{Kind: engine.KindCold, Agent: "writer", Gate: "seen", NoPlace: true}),
		"a gate with a command":             step(engine.Action{Kind: engine.KindCommand, Command: "small", Gate: "seen"}),
		"a gate with a review":              step(engine.Action{Kind: engine.KindCold, Agent: "writer", Gate: "seen"}),
		"a gate that asks":                  step(engine.Action{Kind: engine.KindAsk, Command: "small", Gate: "seen", NoPlace: true}),
		"a step of an item that it does":    step(engine.Action{Kind: engine.KindCommand, Command: "small", Item: "sto_2"}),
		"a gate of an item that it does":    step(engine.Action{Kind: engine.KindCommand, Command: "small", Item: "sto_2", Gate: "seen"}),
		"a quick step of an item it had":    step(engine.Action{Kind: engine.KindCommand, Command: "small", Item: "sto_2", NoPlace: true}),
		"a review of an item that it works": step(engine.Action{Kind: engine.KindCold, Agent: "writer", Item: "sto_2", Gate: "seen"}),
	}
	look := step(engine.Action{Kind: engine.KindCheck, Command: "small", Gate: "seen"})
	all := func(when, want string) {
		t.Helper()
		for what, a := range works {
			w.goes(when+" "+what, a, want, "")
		}
	}
	all("before", "host 2")
	w.sets("attic", "max_stories=0")
	all("with nothing new on the other machine", "host 1")
	w.goes("a look for an answer", look, "host 1", "")
	w.sets("nut", "max_stories=0")
	works["a look for an answer"] = look
	for what, a := range works {
		if who, why, full := w.assign(t.Context(), a); who != "" || len(full) != 0 || why != "m1: "+nothingNew+"; m2: "+nothingNew {
			t.Errorf("with nothing new on both %s goes to %q, %v are full: %s", what, who, full, why)
		}
	}
	w.sets("attic", "max_stories=")
	all("after it was taken back", "host 2")
	w.goes("a look for an answer after it was taken back", look, "host 2", "")
}

func TestWorkEndsOnAMachineThatTakesNothingNewAndGoesOnElsewhere(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.items = 2
	fl := s.fleet(2, "", map[string]string{"small.toml": strings.Replace(twoSteps, "command = \"hold\"", "command = \"hold\"\ngates = [\"seen\"]", 1), "rules.toml": seen}, map[string]string{
		"hold": strings.Replace(hold, "[ ! -e $stage/open-$SATELLE_ITEM ]", "[ ! -e $stage/open-$SATELLE_ITEM ] && [ ! -e $stage/step-$SATELLE_ITEM ]", 1),
		"look": "echo start >> $stage/gate-$SATELLE_ITEM\nwhile [ ! -e $stage/open-$SATELLE_ITEM ]; do sleep 0.1; done\ntest -e made-$SATELLE_ITEM\n"})
	a := fl.hosts[0]
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET machine = 'attic' WHERE id = 2")
	a.until("the second machine has its own name and takes two", func() bool {
		return slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool {
			o, _ := offered(h)
			return h.ID == 2 && h.Machine == "attic" && o.Items == 2
		})
	})
	fl.ready()
	at := func(who string) (ids []string) {
		for i := range 8 {
			if id := fmt.Sprintf("sto_%d", i+1); a.runs(id) == who {
				ids = append(ids, id)
			}
		}
		return ids
	}
	for i := range 4 {
		a.raise(fmt.Sprintf("sto_%d", i+1))
	}
	a.until("both work on two", func() bool { return len(at("host 1")) == 2 && len(at("host 2")) == 2 })
	first, theirs := at("host 1"), at("host 2")
	atGate, atStep := theirs[0], theirs[1]
	write(t, filepath.Join(fl.stage, "step-"+atGate), "")
	a.until("a gate runs on the second machine beside a step", func() bool {
		return exists(filepath.Join(fl.stage, "gate-"+atGate)) && slices.Equal(at("host 2"), theirs)
	})

	a.sets("attic", "max_stories=0")
	a.raise("sto_5")
	a.lists("sto_5", func(s Status) []Line { return slices.Concat(s.Places, s.Waits) }, nothingNew)
	write(t, filepath.Join(fl.stage, "open-"+first[0]), "")
	a.until("the next goes to the first machine", func() bool { return a.runs("sto_5") == "host 1" })
	if got := at("host 2"); !slices.Equal(got, theirs) {
		t.Errorf("it works on %v, and no longer on %v", got, theirs)
	}
	fl.open(slices.Concat(theirs, first, []string{"sto_5"})...)
	for id, want := range map[string][]string{
		atGate: {"first on host 2", "first seen on host 2", "second on host 1"},
		atStep: {"first on host 2", "first seen on host 1", "second on host 1"},
	} {
		var on []string
		for _, step := range a.did(id, engine.OpStarted) {
			on = append(on, strings.TrimSpace(step.Step+" "+step.Gate)+" on "+step.Worker)
		}
		if !slices.Equal(on, want) {
			t.Errorf("%s was worked on as %q, and not %q", id, on, want)
		}
		if lapsed := a.did(id, engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("the work of %s was cut off: %+v", id, lapsed)
		}
	}

	a.sets("attic", "max_stories=")
	again := []string{"sto_6", "sto_7", "sto_8"}
	for _, id := range again {
		a.raise(id)
	}
	a.until("a new story begins on the second machine", func() bool { return len(at("host 2")) != 0 })
	fl.open(again...)
}

func TestTheNumberThatIsOfferedFollowsTheLoadWithoutAnotherLook(t *testing.T) {
	w := newSmall(t)
	proc(t)
	w.stories(3)
	git(t, w.Root, "commit", "--quiet", "-am", "Three items")
	w.apply()
	must(t, w.learn(t.Context()))
	for _, need := range []string{repositoryOf("child"), remoteOf("child")} {
		w.holdsAll(need)
	}
	must(t, w.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_2", engine.Created{Title: "Two", Repository: "child"}, ann))
	start := time.Now()
	for i, want := range []int{3, 3, 3, 3, 3, 2, 2, 2, 2, 2, 1} {
		stat(t, 100*i, 0)
		must(t, w.measure(t.Context(), start.Add(time.Duration(i)*measuring)))
		sent := w.offer(t.Context())
		o, ok := offered(cloud.Host{Offer: sent})
		if !ok || o.Items != want || i != 0 && o.Load.Number != want {
			t.Fatalf("after %d readings the offer is %s, and the number is %d", i+1, offertest.Text(sent), want)
		}
	}
	this := cloud.Host{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: w.offer(t.Context())}
	next := engine.Action{Item: "sto_2", Step: "first"}
	two, err := offerText(offer{Items: 2, Has: []string{repositoryOf("child"), remoteOf("child")}})
	must(t, err)
	w.role.know([]cloud.Host{this, {ID: 3, Machine: "shed", Serves: true, Offer: two}})
	if who, why, _ := w.assign(t.Context(), next); who != "host 3" {
		t.Errorf("the prime has one place and gives the item to %q: %s", who, why)
	}
	w.role.know([]cloud.Host{this, that})
	w.begin("sto_1", "host 2")
	if why, full := w.unfit(t.Context(), that, next, "child", w.held()["host 2"]); why != "it works on 1 of 1 items" || full != crowded {
		t.Errorf("a second item for a host whose number is 1: %q", why)
	}
}

func (m *member) lentBy(p *places) {
	m.t.Helper()
	program, err := os.Executable()
	must(m.t, err)
	watch, err := watching(program)
	must(m.t, err)
	m.lent = &lent{watch, p, func(ready bool) bool { return ready }}
}

func TestWorkFromAnotherPrimeWaitsForAPlaceOfTheMachine(t *testing.T) {
	file := filepath.Join(ownFolder(t), ownFile)
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
	fl.ready()
	a, b := fl.hosts[0], fl.hosts[1]
	b.stop()
	write(t, file, "items = 2\n")
	p := &places{}
	must(t, p.joins([]string{b.Root, "other"}, time.Now()))
	holds := func(items ...string) {
		t.Helper()
		must(t, p.says("other", func() atHand { return atHand{busy: items, own: 2, most: 2} }, time.Now()))
	}
	holds()
	must(t, p.says(b.Root, func() atHand { return atHand{own: 1, most: 1} }, time.Now()))
	for _, item := range []string{"one", "two"} {
		if began, err := p.begins("other", item, time.Now(), func() (bool, error) { return true, nil }); !began || err != nil {
			t.Fatalf("the other factory does not get a place: %v", err)
		}
	}
	b.lentBy(p)
	b.serve()
	const taken = "the places of this machine are taken: it has 2, this factory holds 0 and others hold 2"
	offers := func() offer { o, _ := offered(a.role.known()[1]); return o }
	a.until("the offer says that the machine is full", func() bool {
		return a.role.known()[1].Serves && strings.HasPrefix(offers().Full, taken+"; another factory holds the place")
	})
	a.raise("sto_1")
	a.until("the prime has its own work", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	a.raise("sto_2")
	a.lists("sto_2", func(s Status) []Line { return s.Places }, taken)
	if who := a.runs("sto_2"); who != "" {
		t.Fatalf("the item is given to %s", who)
	}

	var fell sync.Once
	asked := func(*http.Request) {
		if a.runs("sto_2") == "host 2" {
			fell.Do(func() {
				write(t, file, "items = 1\n")
				if err := p.measure(time.Now().Add(time.Minute)); err != nil {
					t.Error(err)
				}
			})
		}
	}
	a.asked.Store(&asked)
	holds("one")
	waits := func() bool {
		b.share.mu.Lock()
		defer b.share.mu.Unlock()
		return len(b.share.tasks) == 1 && strings.Contains(p.may(b.Root, "sto_2", time.Now()), "it has 1, this factory holds 0 and others hold 1")
	}
	b.until("the item is given and waits", waits)
	for range 3 {
		s.silent(cloud.LeaseLife/2, 2)
		b.until("the lease is renewed", func() bool {
			return column(t, s.Owner, "SELECT (until > now() + interval '15 seconds')::text FROM cloud.leases WHERE host = 2")[0] == "true"
		})
	}
	if !waits() || exists(filepath.Join(fl.stage, "sto_2")) {
		t.Fatal("the item runs without a place")
	}
	holds()
	b.until("the item runs", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	for _, id := range []string{"sto_1", "sto_2"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
		a.until(id+" ends", func() bool { return a.ended(id) })
	}
	fl.begins("sto_2", 1)
	if n := a.trial.counts("sto_2"); n[engine.OpLapsed] != 0 {
		t.Errorf("the record of the item that waited is %v", n)
	}
}

func TestAnItemThatGaveItsPlaceToAnotherFactoryGoesOnWhereItWas(t *testing.T) {
	write(t, filepath.Join(ownFolder(t), ownFile), "items = 1\n")
	s := newSite(t, cloudtest.Migrated(t))
	flow := "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	fl := s.fleet(2, "[parallel]\nlimit = 4\n", map[string]string{"small.toml": flow, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\necho look >> $stage/looks-$SATELLE_ITEM\n"})
	fl.ready()
	a, b := fl.hosts[0], fl.hosts[1]
	b.stop()
	p := &places{}
	must(t, p.joins([]string{b.Root, "other"}, time.Now()))
	other := func(items ...string) {
		t.Helper()
		must(t, p.says("other", func() atHand { return atHand{busy: items, own: 1, most: 1} }, time.Now()))
	}
	other()
	b.lentBy(p)
	b.serve()
	a.until("the other machine serves", func() bool { return a.role.known()[1].Serves })
	a.raise("sto_1")
	a.until("the prime has its own work", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	a.raise("sto_2")
	a.until("the item runs on the other machine", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	b.until("the other factory waits for a place", func() bool { return strings.Contains(p.may("other", "x", time.Now()), "others hold 1") })
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	a.until("the place went to the other factory", func() bool { return p.may("other", "x", time.Now()) == "" && len(a.did("sto_2", engine.OpLeft)) == 1 })
	if began, err := p.begins("other", "x", time.Now(), func() (bool, error) { return true, nil }); !began || err != nil {
		t.Fatalf("the other factory gets no place: %v", err)
	}
	a.lists("sto_2", func(s Status) []Line { return s.Places }, "it has 1, this factory holds 0 and others hold 1")
	it, err := a.item("sto_2")
	must(t, err)
	if left := a.did("sto_2", engine.OpLeft); left[0].Cause != engine.CauseTurn || it.Work == nil || it.Work.Verdict != engine.Passed || len(it.Open) != 0 || exists(filepath.Join(fl.stage, "looks-sto_2")) {
		t.Errorf("the item that waits is %+v, after %+v", it, left)
	}
	other()
	a.until("the item ends", func() bool { return a.ended("sto_2") })
	fl.begins("sto_2", 1)
	if looks := strings.Count(read(t, fl.stage, "looks-sto_2"), "look"); looks != 1 || a.trial.counts("sto_2")[engine.OpLapsed] != 0 {
		t.Errorf("its gate ran %d times, and its record is %v", looks, a.trial.counts("sto_2"))
	}
	fl.open("sto_1")
}

func TestAnItemWaitsForAPlaceOnlyOnTheHostsThatCouldTakeIt(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range append(has, agentOf("writer")) {
		w.holdsAll(need)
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
		text, err := offerText(c.other)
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

func TestAStepThatNoMachineCanDoIsMarkedAndOneThatWaitsForRoomIsNot(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{toolsFile: listOf("quill", "1.2")})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	const quill = "tool quill 1.2"
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.holdsAll(need)
	}
	w.able.found[quill], w.able.parts = finding{fault: "it is gone"}, []string{quill}
	lacks := &cloud.Check{State: cloud.CheckFailed, Parts: []cloud.Part{{Name: quill, Why: "it is gone"}}}
	for _, c := range []struct {
		name  string
		other offer
		off   bool
		want  []string
		kept  []string
	}{
		{"both lack the tool", offer{Items: 1, Has: has, Lacks: map[string]string{quill: "it is gone"}, Check: lacks}, false, []string{"sto_1"}, nil},
		{"the other is only full", offer{Items: 1, Has: append(has, quill), Full: "pressed"}, false, nil, nil},
		{"the other has not looked yet", offer{Items: 1, Has: has, Check: &cloud.Check{State: cloud.CheckRuns}}, false, nil, nil},
		{"the serve of the other is off", offer{Items: 1, Has: append(has, quill)}, true, []string{"sto_1"}, nil},
		{"it is kept from this one and the other is only full", offer{Items: 1, Has: append(has, quill), Full: "pressed"}, false, nil, []string{"host 1"}},
		{"it is kept from both", offer{Items: 1, Has: append(has, quill)}, false, []string{"sto_1"}, []string{"host 2"}},
	} {
		for _, who := range c.kept {
			w.able.found[quill] = finding{}
			w.triesOnce("sto_1", who, func(context.Context, engine.Action) engine.Report {
				return givesBack(engine.Report{Verdict: engine.Cannot, Lacks: "a scanner"})
			})
		}
		text, err := offerText(c.other)
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: !c.off, Offer: text}})
		who, why, full := w.assign(t.Context(), engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		must(t, w.meets("sto_1", why, len(full) != 0))
		said := w.offer(t.Context()).Said()
		if who != "" || !slices.Equal(said.Nowhere, c.want) || strings.HasPrefix(said.Waits["sto_1"], "no machine can do it: ") != (c.want != nil) {
			t.Errorf("%s: it goes to %q, %v are marked, and it waits for %q", c.name, who, said.Nowhere, said.Waits["sto_1"])
		}
	}
}

func TestALookStaysOnThePrime(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.holdsAll(need)
	}
	text, err := offerText(offer{Items: 9, Has: has})
	must(t, err)
	w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	if who, why, _ := w.assign(t.Context(), a); who != "host 2" {
		t.Fatalf("other work goes to %q: %s", who, why)
	}
	a.Look = &engine.Looking{}
	if who, why, _ := w.assign(t.Context(), a); who != "host 1" {
		t.Errorf("the look goes to %q: %s", who, why)
	}
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	if who, why, full := w.assign(t.Context(), a); who != "" || !slices.Equal(full, []string{"host 1"}) || !strings.Contains(why, "is looked at on the lead") {
		t.Errorf("without a place on the prime the look goes to %q, and %v are full: %s", who, full, why)
	}
}

func TestAHostThatLacksTheAppliedCommitOrAnAgentIsNotOneWithoutAPlace(t *testing.T) {
	w := newTrial(t)
	w.edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.apply()
	source, err := w.source()
	must(t, err)
	agents, err := w.agentsAt(t.Context(), source)
	must(t, err)
	for name := range agents {
		w.able.found[agentOf(name)] = finding{until: time.Now().Add(time.Hour)}
	}
	must(t, w.learn(t.Context()))
	free := w.able.offer(nil)
	free.Has, free.Lacks = []string{repositoryOf("child"), remoteOf("child"), agentOf("writer")}, nil
	pressed := free
	pressed.Full = "this machine is under pressure"
	must(t, w.setJoined(func(*joined) *joined { return &joined{} }))
	kept := filepath.Join(w.Root, ".git")
	must(t, os.Rename(kept, kept+"-away"))
	behind := w.offer(t.Context()).Said()
	must(t, os.Rename(kept+"-away", kept))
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
		{"this one is full, and the other is under pressure", "", 1, pressed, "under pressure", []string{"host 1", "host 2"}},
	} {
		text, err := offerText(c.other)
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

func TestTheLeaseOfACheckIsKeptUntilTheNewLoopAsksForIt(t *testing.T) {
	t.Parallel()
	who := func(id int64) string { return fmt.Sprint("host ", id) }
	for _, result := range []string{"", `{"Report":{"Verdict":"passed","Reason":"it is so"}}`} {
		s := share{expected: []cloud.Lease{{Event: 7, Turn: checked, Host: 2}}}
		of := cloud.Lease{ID: 4, Event: 7, Turn: checked, Host: 2, Milliseconds: 1000, Result: result}
		nobody := cloud.Lease{ID: 5, Event: 8, Turn: checked, Host: 2, Milliseconds: 1000}
		s.told(cloud.Beat{}, []cloud.Lease{of, nobody}, nil, who, unbarred)
		if !slices.Equal(s.ends, []int64{5}) {
			t.Errorf("with the result %q the leases %v are ended", result, s.ends)
		}
		got := make(chan parcel, 1)
		go func() { got <- s.await(t.Context(), cloud.Lease{Event: 7, Turn: checked, Host: 2}) }()
		for !s.busy() || !s.hurry.Load() {
			time.Sleep(time.Millisecond)
		}
		of.Result = `{"Report":{"Verdict":"passed","Reason":"it is so"}}`
		s.told(cloud.Beat{}, []cloud.Lease{of}, nil, who, unbarred)
		if p := <-got; p.Lost != "" || p.Report.Reason != "it is so" || len(s.expected) != 0 || !slices.Contains(s.ends, 4) {
			t.Errorf("%+v came, %v are expected and %v are ended", p, s.expected, s.ends)
		}
	}
	a, _ := newSite(t, cloudtest.Migrated(t)).pair()
	must(t, a.send(t.Context()))
	closed := cloud.Lease{ID: 9, Event: 1, Turn: checked, Host: 2}
	a.share.expected, a.share.leases = []cloud.Lease{closed}, []cloud.Lease{closed}
	must(t, a.endLeases())
	if len(a.share.expected) != 0 || !slices.Equal(a.share.ends, []int64{9}) {
		t.Errorf("a closed attempt leaves %v, and ends %v", a.share.expected, a.share.ends)
	}
}

const guest = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"guest\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"second\"\n[steps.second]\ncommand = \"small\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func (s *site) trials(n int) *fleet {
	s.t.Helper()
	return s.fleet(n, "[trial]\nends = [\"second\"]\n", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
}

func (fl *fleet) remote() string {
	fl.t.Helper()
	bare := filepath.Join(fl.t.TempDir(), "factory.git")
	git(fl.t, fl.hosts[0].Root, "clone", "--quiet", "--bare", "--single-branch", "--branch", "main", fl.hosts[0].Root, bare)
	for i, m := range fl.hosts {
		git(fl.t, m.Root, "remote", []string{"add", "set-url"}[min(i, 1)], "origin", bare)
	}
	return bare
}

func (m *member) guest() (id, commit string) {
	m.t.Helper()
	at := filepath.Join(m.Root, folder)
	commit = m.beside(func() {
		write(m.t, filepath.Join(at, "workflows", "small.toml"), guest)
		write(m.t, filepath.Join(at, "skills", "do.md"), "Do it.\n")
		write(m.t, filepath.Join(at, agentsFile), "[agents.guest]\nprogram = \"claude\"\nmodel = \"guest\"\nfamily = \"one\"\nlimit = \"1m\"\n")
	})
	return m.tried(commit), commit
}

func (m *member) passed(id string) {
	m.t.Helper()
	defer func() {
		if m.t.Failed() {
			now, err := m.Status(context.Background())
			m.t.Logf("%s waits for %+v, and has no place for %+v, %v", id, now.Waits, now.Places, err)
		}
	}()
	m.until("the trial ends", func() bool { return m.ended(id) })
	it, err := m.item(id)
	must(m.t, err)
	if it.Step != "second" || it.Trial.Result != engine.Passed {
		m.t.Errorf("the trial ended at %s: %+v", it.Step, it.Trial)
	}
}

func TestAnotherHostFetchesTheCommitOfATrialFromNoMergedBranch(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.trials(2)
	bare := fl.remote()
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	id, commit := a.guest()
	a.passed(id)
	for _, step := range a.did(id, engine.OpStarted) {
		if step.Gate == "" && step.Worker != "host 2" {
			t.Errorf("%s was done by %s", step.Step, step.Worker)
		}
	}
	if b.tree().ref(t.Context(), "refs/satelle/applied/"+commit) != commit || git(t, bare, "for-each-ref", "--contains", commit, "refs/heads/main") != "" {
		t.Error("the other host did not keep the commit, or it is merged")
	}
	must(t, a.sweepTrials(t.Context()))
	if left := git(t, bare, "for-each-ref", "refs/heads/satelle/"); left != "" {
		t.Errorf("after the end the git remote still has %s", left)
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first ends", func() bool { return a.ended("sto_1") })
}

func TestANewPrimeFetchesTheCommitOfATrial(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.trials(2)
	fl.remote()
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	b.stop()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	id, commit := a.guest()
	a.until("the commit is shared and all is sent", func() bool {
		j, err := a.Joined()
		return a.unshared(id) == "" && err == nil && j.Unsent == 0
	})
	if b.tree().commit(t.Context(), commit) != "" {
		t.Fatal("the other host has the commit before it is prime")
	}
	a.stop()
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	b.serve()
	b.passed(id)
	b.until("the first ends", func() bool { return b.ended("sto_1") })
}

func TestATrialRaisedBeforeTheRemoteOrTheHostWasThereIsShared(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.trials(2)
	a := fl.hosts[0]
	git(t, fl.hosts[1].Root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "away"))
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	id, commit := a.guest()
	a.lists(id, func(s Status) []Line { return s.Places }, fmt.Sprintf("m2: it has not got commit %.12s of the factory", commit))
	a.says("is not shared with the git remote")
	fl.remote()
	a.until("the commit is shared", func() bool {
		a.Factory.paused.Clear()
		return a.unshared(id) == ""
	})
	a.passed(id)
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first ends", func() bool { return a.ended("sto_1") })
}

func TestARefusalOnAnotherHostReachesTheLedgerOnce(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.trials(2)
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	b.until("it has the story", func() bool { _, err := b.item("sto_1"); return err == nil })
	by := Caller{Actor: satelle, Inside: ofScript, Item: "sto_1"}
	holds(t, b.May(t.Context(), by, "trial"), "trial is refused")
	files := func() int { found, _ := filepath.Glob(b.runtime("refused", "*")); return len(found) }
	if files() != 1 {
		t.Fatalf("%d refusals are kept", files())
	}
	noted := func() (n int) {
		for _, e := range a.events0() {
			if e.Operation == OpRefused && e.Subject == "sto_1" && strings.HasSuffix(e.Host, "(machine 2)") && strings.Contains(e.Evidence, "trial is refused") {
				n++
			}
		}
		return n
	}
	b.until("the ledger holds it, and the file is gone", func() bool { return noted() == 1 && files() == 0 })
	time.Sleep(again + every)
	if noted() != 1 {
		t.Errorf("it is noted %d times", noted())
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the first ends", func() bool { return a.ended("sto_1") })
}

func TestWhatAppliesTheSubstrateRunsOnThePrime(t *testing.T) {
	t.Parallel()
	w := newRuled(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "factory"}, ann))
	has, err := offerText(offer{Items: 2, Has: []string{repositoryOf("factory"), remoteOf("factory")}})
	must(t, err)
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: has}
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}, that})
	const want = "what applies commits of the factory runs on the lead"
	step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Command: "small"}
	gate, other := step, step
	gate.Gate, other.Workflow = "seen", "another"
	for _, c := range []struct {
		a    engine.Action
		kept bool
	}{{step, true}, {gate, false}, {other, false}} {
		if why, _ := w.unfit(t.Context(), that, c.a, "factory", nil); (why == want) != c.kept {
			t.Errorf("AC2: %+v on another host: %q", c.a, why)
		}
	}
}

func (w *trial) two(other offer) {
	w.t.Helper()
	other.Has = append([]string{repositoryOf("child"), remoteOf("child")}, other.Has...)
	for _, need := range other.Has {
		w.holdsAll(need)
	}
	text, err := offerText(other)
	must(w.t, err)
	w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
}

func TestAStepForThePrimeIsGivenToNoOtherMachine(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	w.two(offer{Items: 9})
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	if who, why, _ := w.assign(t.Context(), a); who != "host 2" {
		t.Fatalf("other work goes to %q: %s", who, why)
	}
	a.Prime = true
	if who, why, _ := w.assign(t.Context(), a); who != "host 1" {
		t.Errorf("AC1: the step goes to %q: %s", who, why)
	}
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	refused := func(when string) {
		t.Helper()
		who, why, full := w.assign(t.Context(), a)
		if who != "" || !slices.Equal(full, []string{"host 1"}) || !strings.Contains(why, "m2: only the lead does this step") {
			t.Errorf("AC3: %s it goes to %q, and %v are full: %s", when, who, full, why)
		}
	}
	refused("without a place on the prime")
	hosts := slices.Clone(w.role.known())
	hosts[1].Serves = false
	w.role.know(hosts)
	refused("when the other does not serve")
}

func TestAMachineIsGivenWorkOnlyWithAllThatTheWorkNeeds(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 2\n", toolsFile: listOf("quill", "1.2"), "scripts/one": "#!/bin/sh\n" + readsOne,
		configFile: hasOne + "[secrets.TWO]\ncommand = \"one\"\n"})
	w.besideMachines("box-x", "box-y")
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	hosts := w.role.known()[:2]
	command := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small", Secrets: []string{"ONE"}, Writes: []string{"**"}}
	agent := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "writer", Writes: []string{"**"}}
	needs := []string{agentOf("writer"), toolOf("quill", "1.2"), secretOf("ONE"), repositoryOf("child"), remoteOf("child")}
	offers := func(lacks, because string, more ...string) {
		t.Helper()
		o := offer{Items: 9, Has: more, Lacks: map[string]string{}}
		if lacks != "" {
			o.Lacks[lacks] = because
		}
		if strings.HasPrefix(lacks, ofTool) {
			o.Check = &cloud.Check{State: cloud.CheckFailed, Parts: []cloud.Part{{Name: lacks, Why: because}}}
		}
		for _, need := range needs {
			if need != lacks {
				o.Has = append(o.Has, need)
			}
		}
		text, err := offerText(o)
		must(t, err)
		hosts[1].Offer = text
		w.role.know(hosts)
	}
	offers("", "")
	for what, a := range map[string]engine.Action{"a command": command, "a step of an agent": agent} {
		if who, why, _ := w.assign(t.Context(), a); who != "host 2" {
			t.Errorf("%s goes to %q, and not to the machine that has all it needs: %s", what, who, why)
		}
	}
	const fails = "its machine check has not passed: "
	for _, c := range []struct {
		says           string
		lacks, because string
		more           []string
		a              engine.Action
	}{
		{"it has not got ", needs[0], "it is not there", nil, agent},
		{fails, needs[1], "it is not there", nil, command},
		{"it has not got ", needs[2], "it is not there", nil, command},
		{"it has not got ", needs[3], "it is not there", nil, command},
		{"it has not got ", needs[4], "it is not there", nil, command},
	} {
		offers(c.lacks, c.because, c.more...)
		if who, why, _ := w.assign(t.Context(), c.a); who != "" || !strings.Contains(why, "m2: "+c.says+c.lacks+": "+c.because) {
			t.Errorf("without %s, as %s, it goes to %q: %s", c.lacks, c.because, who, why)
		}
		c.a.NoPlace = true
		if why, _ := w.unfit(t.Context(), hosts[1], c.a, "child", nil); why != c.says+c.lacks+": "+c.because {
			t.Errorf("work that needs no place, without %s, as %s: %q", c.lacks, c.because, why)
		}
	}
	offers(secretOf("TWO"), "it is not there")
	command.Secrets = []string{"TWO"}
	if who, why, _ := w.assign(t.Context(), command); who != "host 2" {
		t.Errorf("a command waits for a secret that its repository may not use: %q %s", who, why)
	}
	offers("", "")
	sent := offertest.Text(hosts[1].Offer)
	for field, want := range map[string]string{"notes": "", "lacks": "what it offers cannot be read: lacks: "} {
		hosts[1].Offer = offertest.Of(strings.TrimSuffix(sent, "}") + fmt.Sprintf(`,%q:5}`, field))
		w.role.know(hosts)
		if who, why, _ := w.assign(t.Context(), agent); who != map[bool]string{true: "host 2"}[want == ""] || !strings.Contains(why, want) {
			t.Errorf("when its %s cannot be read, it goes to %q: %s", field, who, why)
		}
	}
}

func (w *trial) besideMachines(names ...string) (all []cloud.Host) {
	w.t.Helper()
	must(w.t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.holdsAll(need)
	}
	text, err := offerText(offer{Items: 9, Has: has})
	must(w.t, err)
	all = []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
	for i, name := range names {
		all = append(all, cloud.Host{ID: int64(i + 2), Machine: name, Serves: true, Offer: text})
	}
	w.role.know(all)
	return all
}

func TestAStepForThePrimeLeavesTheMachineThatHasTheItem(t *testing.T) {
	t.Parallel()
	for name, table := range map[string]string{"without parallel": "", "with parallel": "[parallel]\nlimit = 4\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			write(t, filepath.Join(w.Root, folder, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nprime = true\nneeds = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n")
			write(t, filepath.Join(w.Root, folder, "workflows", "rules.toml"), strings.Replace(seen, "\"look\"", "\"small\"", 1))
			w.parallel("[machine]\n", "[machine]\n"+table)
			w.two(offer{Items: 9})
			w.story("sto_1", "child")
			now := w.revision("sto_1")
			must(t, w.Book.Revise("sto_1", now, ann))
			w.pushes("sto_1", now.ID)
			goes := func(a engine.Action, want string) {
				t.Helper()
				if who, why, _ := w.assign(t.Context(), a); who != want {
					t.Errorf("AC2: it goes to %q and not to %s: %s", who, want, why)
				}
			}
			gate := w.begin("sto_1", "host 2")
			if gate.Gate != "seen" || gate.Prime {
				t.Fatalf("the gate is %+v", gate)
			}
			step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Revision: now}
			goes(step, "host 2")
			step.Prime = true
			goes(step, "host 1")
			must(t, w.Book.Finish(gate.Answer(engine.Passed, ""), satelle))
			if got := w.placed()["sto_1"]; got != "host 2" {
				t.Fatalf("the place of the item is on %q", got)
			}
			due, err := w.Book.Due()
			must(t, err)
			if len(due) != 1 || due[0].Gate != "" || !due[0].Prime {
				t.Fatalf("due is %+v", due)
			}
			goes(due[0], "host 1")
			w.begin("sto_1", "host 1")
			it, err := w.item("sto_1")
			must(t, err)
			c, err := w.Config(t.Context())
			must(t, err)
			busy := w.busy(c)
			_, here := busy["host 1"]["sto_1"]
			_, there := busy["host 2"]["sto_1"]
			if it.Place != "host 1" || !here || there {
				t.Errorf("AC2: the place is on %s, and what is at work is %v", it.Place, busy)
			}
		})
	}
}

var secondOnPrime = strings.Replace(twoSteps, "command = \"small\"\ngates = [\"seen\"]", "command = \"check\"\nprime = true", 1)

const onlyRule = "[[workflows.rule]]\nworkflow = \"small\"\n"

const ranOnce = "echo $SATELLE_ITEM >> $stage/ran\ntest -e made-$SATELLE_ITEM\n"

func (m *member) didOnce(stage, id, who string) {
	m.t.Helper()
	var second []string
	for _, a := range m.did(id, engine.OpStarted) {
		if a.Step == "second" {
			second = append(second, a.Worker)
		}
	}
	if !slices.Equal(second, []string{who}) {
		m.t.Errorf("the step of %s was started on %v and not once on %s", id, second, who)
	}
	if lapsed := m.did(id, engine.OpLapsed); len(lapsed) != 0 {
		m.t.Errorf("work of %s lapsed: %+v", id, lapsed)
	}
	if n := strings.Count(read(m.t, stage, "ran"), id+"\n"); n != 1 {
		m.t.Errorf("the script ran %d times for %s", n, id)
	}
}

func TestAStepForThePrimeWaitsForItAndTheNextPrimeDoesIt(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": secondOnPrime, "rules.toml": onlyRule}, map[string]string{"hold": hold, "check": ranOnce})
	fl.bothWork()
	a, b := fl.hosts[0], fl.hosts[1]
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	for _, m := range fl.hosts {
		m.lists("sto_2", func(s Status) []Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: only the lead does this step")
	}
	if exists(filepath.Join(fl.stage, "ran")) {
		t.Error("AC3: the step ran while the prime was full")
	}
	a.until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.stop()
	b.says("this machine is prime under number")
	b.until("the next prime ends the story", func() bool { return b.ended("sto_2") })
	b.didOnce(fl.stage, "sto_2", "host 2")
}

func TestAStepForThePrimeEndsOnTheEarlierPrimeBeforeTheNextOneDoesIt(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, a, b := s.handing("", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"alone\"\nprime = true\npass = \"last\"\n[steps.last]\nend = true\n",
		"rules.toml": onlyRule,
	}, map[string]string{"alone": "if [ -e $stage/pid ]; then\n\tif kill -0 $(cat $stage/pid); then echo both > $stage/both; fi\n\texit 0\nfi\necho $$ > $stage/new\nmv $stage/new $stage/pid\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\n"})
	t.Cleanup(func() { write(t, filepath.Join(fl.stage, "open"), "") })
	a.raise("sto_1")
	a.until("the step runs", func() bool { return exists(filepath.Join(fl.stage, "pid")) })
	a.until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.hears = func(said string) {
		if strings.Contains(said, "is handed over to") {
			a.cut.Store(true)
			a.role.set(true, true, 1, time.Time{})
		}
	}
	a.handsOver()
	a.hears = nil
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
	b.says("this machine is prime under number")
	a.cut.Store(false)
	a.serveNext(takes)
	b.until("the next prime ends the story", func() bool { return b.ended("sto_1") })
	var who []string
	for _, begun := range b.did("sto_1", engine.OpStarted) {
		who = append(who, begun.Worker)
	}
	if !slices.Equal(who, []string{"host 1", "host 2"}) {
		t.Errorf("AC3: the step was started on %v", who)
	}
	if exists(filepath.Join(fl.stage, "both")) {
		t.Error("AC3: the step ran on both machines at once")
	}
}

func TestAStepForThePrimeIsNotRunUnderALease(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	ran := 0
	h.runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.runner(func(context.Context, engine.Action) (engine.Report, error) {
		ran++
		return engine.Report{Verdict: engine.Passed}, nil
	})}
	a := engine.Action{Item: "sto_1", Kind: engine.KindCommand, Revision: h.now, Prime: true}
	if p := h.carryOut(t.Context(), a); ran != 0 || p.Unfit || !strings.Contains(p.Lost, "only the lead does this step") {
		t.Errorf("AC3: it ran %d times, and %+v came back", ran, p)
	}
	made := &hand{f: h.Factory, parcel: &parcel{Report: engine.Report{Verdict: engine.Passed}, Now: &h.now}}
	if p := h.carryOut(context.WithValue(t.Context(), inHand{}, made), a); ran != 0 || p.Lost != "" || p.Report.Verdict != engine.Passed {
		t.Errorf("AC3: what it had made as the prime does not count: it ran %d times, and %+v came back", ran, p)
	}
}

func TestAStepForThePrimeRunsThereOnceWithTheWorkOfTheOtherMachine(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.items = 2
	fl := s.fleet(2, "", map[string]string{"small.toml": secondOnPrime, "rules.toml": onlyRule}, map[string]string{"hold": hold, "check": ranOnce})
	a := fl.hosts[0]
	fl.ready()
	a.until("each has two places", func() bool {
		return !slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { o, _ := a.offerOf(h); return o.Items != 2 })
	})
	var other string
	for i := 1; other == ""; i++ {
		id := fmt.Sprintf("sto_%d", i)
		a.raise(id)
		a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
		switch who := a.runs(id); {
		case i == 1 && who != "host 1":
			t.Fatalf("the first is with %s", who)
		case who == "host 2":
			other = id
		}
	}
	for i := 2; fmt.Sprintf("sto_%d", i) != other; i++ {
		fl.open(fmt.Sprintf("sto_%d", i))
	}
	write(t, filepath.Join(fl.stage, "open-"+other), "")
	a.until(other+" ends", func() bool { return a.ended(other) })
	if a.runs("sto_1") != "host 1" {
		t.Errorf("AC6: the first is not at work on the prime any more, but on %q", a.runs("sto_1"))
	}
	a.didOnce(fl.stage, other, "host 1")
	if first := a.did(other, engine.OpStarted)[0]; first.Step != "first" || first.Worker != "host 2" {
		t.Errorf("AC4: the first step was %s on %s", first.Step, first.Worker)
	}
	fl.open("sto_1")
}

func TestTheReasonsInTheLedgerSayMachine(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.grace = noGrace
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	a.raise("sto_2")
	a.until("the other works on the second", func() bool { return a.runs("sto_2") == "host 2" })
	a.raise("sto_3")
	a.lists("sto_3", func(s Status) []Line { return s.Places }, "m1: ", "m2: ")
	b.cutOff()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
	a.until("the lease has ended", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
	if got, want := a.did("sto_2", engine.OpLapsed)[0].Reason, "the lease of m2 ended without a result"; got != want {
		t.Errorf("AC5: the ledger says %q, and not %q", got, want)
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}

	gone := cloud.Lease{Event: 7, Host: 9}
	e := &errand{gone, make(chan parcel, 1)}
	waiting := share{errands: []*errand{e}}
	waiting.told(cloud.Beat{Gives: []cloud.Lease{gone}}, nil, nil, func(id int64) string { return cloud.NameOf(nil, id) }, unbarred)
	if got := (<-e.answer).Lost; got != "machine 9 is no longer a machine of this factory" {
		t.Errorf("AC5: %q", got)
	}
	must(t, os.MkdirAll(b.sessionDir("ses_1"), 0o755))
	if got := b.carryOut(t.Context(), engine.Action{Kind: engine.KindAgent, Session: "ses_1"}).Lost; !strings.HasSuffix(got, "with the serve of its machine") {
		t.Errorf("AC5: %q", got)
	}
}

func TestAStepWaitsWhileTheRemoteDoesNotAnswer(t *testing.T) {
	t.Parallel()
	ran := filepath.Join(t.TempDir(), "ran")
	m := alone(t, map[string]string{"scripts/small": "#!/bin/sh\necho $SATELLE_REVISION $SATELLE_BASE_COMMIT >> " + ran + "\n"})
	bare := m.upstream("origin", "main")
	tip := lands(t, bare, "main", "landed")
	m.serve()
	m.until("its check passes", func() bool { return m.checkNow().State == cloud.CheckPassed })
	must(t, os.Rename(bare, bare+".away"))
	m.raise("sto_1")
	m.until("the attempt lapses", func() bool { return len(m.did("sto_1", engine.OpLapsed)) == 1 })
	other, err := Look(t.Context(), m.Root, t.TempDir())
	must(t, err)
	defer other.Close()
	s, err := other.Status(t.Context())
	must(t, err)
	if len(s.Waits) != 1 || !strings.Contains(s.Waits[0].What, "the newest commit of branch main of repository child is not known") || !strings.Contains(s.Waits[0].What, bare) {
		t.Errorf("status says %+v", s.Waits)
	}
	m.lacking("the newest commits of branch main of repository child: git fetch in " + m.child + ": fatal: '" + bare + "'")
	time.Sleep(3 * every)
	it, err := m.item("sto_1")
	must(t, err)
	if exists(ran) || len(it.Failures) != 0 || it.Step != "first" || len(m.did("sto_1", engine.OpStarted)) != 1 {
		t.Errorf("it did not wait: %+v", it)
	}
	must(t, os.Rename(bare+".away", bare))
	m.gaveBack.Clear()
	m.until("the story ends", func() bool { return m.ended("sto_1") })
	if got := read(t, filepath.Dir(ran), "ran"); got != tip+" "+tip+"\n" {
		t.Errorf("it worked from %q and not from %s", got, tip)
	}
	m.lacksNothing()
}

func TestAHostWhoseRemoteDoesNotAnswerGivesTheStepBack(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	git(t, h.child, "remote", "add", "origin", filepath.Join(t.TempDir(), "gone.git"))
	ran := 0
	h.runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.runner(func(context.Context, engine.Action) (engine.Report, error) {
		ran++
		return engine.Report{Verdict: engine.Passed}, nil
	})}
	p := h.carryOut(t.Context(), h.begin("host 1"))
	if ran != 0 || !p.Unfit || !strings.Contains(p.Lost, "the newest commit of branch main of repository child is not known") {
		t.Fatalf("the step ran %d times, and %+v came back", ran, p)
	}

	const absent = "0123456789abcdef0123456789abcdef01234567"
	for name, c := range map[string]struct {
		breaks func(t *testing.T, h *ahead, bare string)
		says   string
	}{
		"a gate, and the remote is gone": {func(t *testing.T, _ *ahead, bare string) {
			must(t, os.RemoveAll(bare))
		}, "does not appear to be a git repository"},
		"a gate, and the remote lacks the commit": {func(*testing.T, *ahead, string) {}, "couldn't find remote ref " + shared("sto_1", absent)},
		"a gate, and the remote stays silent": {func(t *testing.T, h *ahead, _ string) {
			pack := filepath.Join(t.TempDir(), "pack")
			write(t, pack, "#!/bin/sh\nexec sleep 60\n")
			must(t, os.Chmod(pack, 0o755))
			git(t, h.child, "config", "remote.origin.uploadpack", pack)
		}, "git fetch in "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newAhead(t)
			c.breaks(t, h, h.upstream("origin", "main"))
			ran := 0
			h.runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.runner(func(context.Context, engine.Action) (engine.Report, error) {
				ran++
				return engine.Report{Verdict: engine.Passed}, nil
			})}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			back := make(chan parcel, 1)
			go func() {
				back <- h.carryOut(ctx, engine.Action{Item: "sto_1", Kind: engine.KindCommand, Gate: "seen", Revision: engine.Revision{ID: absent}})
			}()
			select {
			case p := <-back:
				if ran != 0 || !p.Unfit || !strings.Contains(p.Lost, c.says) {
					t.Errorf("the gate ran %d times, and %+v came back", ran, p)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the gate waits for the remote past its time limit")
			}
		})
	}
}

type loses string

func (l loses) Run(context.Context, engine.Action) engine.Report {
	return engine.Report{Verdict: engine.Cannot, Lost: string(l)}
}

func TestThePrimePublishesNothingForWorkThatWasNotDone(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	bare := h.upstream("origin", "main")
	h.able.items = 1
	for _, need := range []string{repositoryOf("child"), remoteOf("child")} {
		h.holdsAll(need)
	}
	a := h.begin("host 1")
	a.Worker = "host 1"
	if r := (spread{h.Factory, loses("no answer")}).Run(t.Context(), a); r.Lost != "no answer" {
		t.Fatalf("%+v", r)
	}
	if got := git(t, bare, "for-each-ref", "refs/heads/satelle/*.*"); got != "" {
		t.Errorf("work that was not done is published: %s", got)
	}
	must(t, h.Book.Lapse("sto_1", "host 1", "no answer", satelle))
	if who, why, _ := h.assign(t.Context(), a); who != "" || !strings.Contains(why, "it is passed over for now: no answer") {
		t.Errorf("the step goes to %q: %s", who, why)
	}
}

func TestScriptsThatKnowOnlyTheNameOfTheBranchPassAndLand(t *testing.T) {
	t.Parallel()
	m := alone(t, map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\ngates = [\"seen\"]\npass = \"land\"\n[steps.land]\ncommand = \"land\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": seen,
		"scripts/make":         "#!/bin/sh\nset -e\necho x > own\ngit add own\ngit commit --quiet -m own\n",
		"scripts/look":         "#!/bin/sh\nset -e\ngit diff --name-only \"$SATELLE_BASE...HEAD\" | grep -qx own\ngit diff --name-only \"refs/heads/$SATELLE_BASE...HEAD\" | grep -qx own\n",
		"scripts/land":         "#!/bin/sh\nset -e\ngit push --quiet origin \"HEAD:refs/heads/$SATELLE_BASE\"\ngit -C \"$SATELLE_REPOSITORY\" merge --quiet --ff-only \"$SATELLE_REVISION\"\n",
	})
	bare := m.upstream("origin", "main")
	tip := lands(t, bare, "main", "landed")
	m.serve()
	m.raise("sto_1")
	m.until("the story lands", func() bool { return m.ended("sto_1") })
	it, err := m.item("sto_1")
	must(t, err)
	if got := git(t, bare, "rev-parse", "main", "main~1"); got != it.Revision.ID+"\n"+tip || git(t, m.child, "rev-parse", "main") != it.Revision.ID {
		t.Errorf("the remote holds %s, and not %s on %s", got, it.Revision.ID, tip)
	}
	if !slices.Equal(it.Revision.Paths, []string{"own"}) {
		t.Errorf("%+v", it.Revision)
	}
}

func TestAnotherMachineWorksFromTheChosenBranch(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	flows, scripts := shareable()
	fl := s.fleet(2, "", flows, scripts)
	a, b := fl.hosts[0], fl.hosts[1]
	git(t, fl.bare, "branch", fixes, "main")
	tip := lands(t, fl.bare, fixes, "old")
	lands(t, fl.bare, "main", "new")
	fl.able("coder")
	ids := []string{"sto_far1", "sto_far2"}
	var goOn []func()
	for _, id := range ids {
		goOn = append(goOn, a.paused(id))
		must(t, a.Book.Create(id, engine.Created{Title: id, Text: "branch " + fixes + " " + fix, Repository: "child"}, ann))
		a.atWork(id)
	}
	at := map[string]bool{}
	for i, id := range slices.Backward(ids) {
		goOn[i]()
		a.until(id+" ends", func() bool { return a.ended(id) })
		it, err := a.item(id)
		must(t, err)
		if it.Branch == nil || it.Branch.Name != fixes || it.Revision.ID != tip || it.Revision.Base != tip {
			t.Errorf("%s is on %+v at %+v, and the branch is at %s", id, it.Branch, it.Revision, tip)
		}
		given := fl.given(id)
		if len(given) != 4 || !slices.Equal(given[:3], []string{fixes, tip, tip}) {
			t.Fatalf("the script of %s is given %v", id, given)
		}
		at[given[3]] = true
	}
	if !at[b.child] {
		t.Errorf("the other machine did none of it: %v", at)
	}
}

func TestAStepThatIsBegunAsTheLeadIsHandedBackIsNotRun(t *testing.T) {
	t.Parallel()
	h := newAhead(t)
	a := h.begin("host 1")
	a.Worker = "host 1"
	h.role.drain(1, true)
	ran := 0
	local := h.runner(func(context.Context, engine.Action) (engine.Report, error) {
		ran++
		return engine.Report{Verdict: engine.Passed}, nil
	})
	if r := (spread{h.Factory, local}).Run(t.Context(), a); ran != 0 || r.Lost == "" || r.Verdict != engine.Cannot {
		t.Errorf("it ran %d times, and %+v came back", ran, r)
	}
}

func (w *trial) among(others ...cloud.Host) {
	w.t.Helper()
	w.two(offer{Items: 9})
	known := w.role.known()
	hosts := []cloud.Host{known[0]}
	hosts[0].Principal, hosts[0].Does, hosts[0].Manages = "ann", staff.Lead, true
	for i, h := range others {
		h.ID, h.Serves, h.Offer = int64(i+2), true, known[1].Offer
		hosts = append(hosts, h)
	}
	w.role.know(hosts)
}

func (w *trial) of(id, name string) {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, engine.Actor{Name: name, Kind: ledger.KindPerson}))
}

func TestAMachineOfAContributorTakesOnlyTheStepsOfTheirStories(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.edit(configFile, "[machine]", "[people]\nann = [\"reader\"]\nbo = [\"reader\"]\n[machine]")
	git(t, w.Root, "commit", "--quiet", "-am", "People")
	w.apply()
	w.of("sto_ann", "ann")
	w.of("sto_bo", "bo")
	step := func(id string) engine.Action {
		return engine.Action{Item: id, Step: "first", Kind: engine.KindCommand, Command: "small"}
	}
	for _, c := range []struct{ does, id, who, why string }{
		{staff.Work, "sto_ann", "host 2", ""},
		{staff.Own, "sto_bo", "host 2", ""},
		{staff.Own, "sto_ann", "host 1", "it takes only steps of stories that bo contributes to"},
		{staff.Watch, "sto_bo", "host 1", "it takes no work: it does watch"},
		{staff.Nothing, "sto_bo", "host 1", "it takes no work: it does nothing"},
	} {
		w.among(cloud.Host{Principal: "bo", Does: c.does})
		if who, why, _ := w.assign(t.Context(), step(c.id)); who != c.who {
			t.Errorf("beside a machine of bo that does %s a step of %s goes to %q: %s", c.does, c.id, who, why)
		}
		if why := w.barred(w.role.known()[1], step(c.id)); why != c.why {
			t.Errorf("the machine of bo that does %s says of %s %q, and not %q", c.does, c.id, why, c.why)
		}
	}
	w.among(cloud.Host{Principal: "bo", Does: staff.Own})
	secret := step("sto_bo")
	secret.Secrets = []string{"BUILDER"}
	if who, _, _ := w.assign(t.Context(), secret); who == "host 2" {
		t.Error("a step with a secret goes to a machine that does own")
	}
	must(t, w.Book.Contributor("sto_ann", "bo", false, ann))
	if who, why, _ := w.assign(t.Context(), step("sto_ann")); who != "host 2" {
		t.Errorf("once bo contributes to it the step goes to %q: %s", who, why)
	}
}

func TestNobodysMachineJudgesAStoryTheyContributeToUnlessTheyManage(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.of("sto_ann", "ann")
	w.of("sto_bo", "bo")
	step := engine.Action{Item: "sto_bo", Step: "first", Kind: engine.KindCommand, Command: "small"}
	gate, review, look, test, carrying := step, step, step, step, step
	gate.Gate = "seen"
	review.Gate, review.Kind = "liked", engine.KindCold
	look.Gate, look.Kind = "asked", engine.KindCheck
	test.Criteria = []string{"it is so"}
	carrying.Item, carrying.Gate, carrying.Carries = "sto_ann", "seen", []engine.Carried{{Item: "sto_bo"}}
	theirs, managed, other := cloud.Host{Principal: "bo", Does: staff.Work}, cloud.Host{Principal: "bo", Does: staff.Work, Manages: true}, cloud.Host{Principal: "cy", Does: staff.Work}
	w.among(theirs, managed, other)
	hosts := w.role.known()
	if why := w.barred(hosts[1], step); why != "" {
		t.Errorf("the machine of bo does not take a step that judges nothing: %s", why)
	}
	const own, along = "bo contributes to this story and may not judge it", "bo contributes to sto_bo and may not judge it"
	for what, a := range map[string]engine.Action{"a gate": gate, "a review": review, "a look for an answer": look, "a test": test, "a gate of a story that takes it along": carrying} {
		said := own
		if len(a.Carries) != 0 {
			said = along
		}
		for i, want := range []string{"", said, "", ""} {
			if why := w.barred(hosts[i], a); why != want {
				t.Errorf("%s on machine %d: %q", what, i+1, why)
			}
		}
	}
	for _, c := range []struct {
		beside cloud.Host
		who    string
	}{{theirs, "host 1"}, {managed, "host 2"}, {other, "host 2"}} {
		w.among(c.beside)
		if who, why, _ := w.assign(t.Context(), gate); who != c.who {
			t.Errorf("beside a machine of %s, who manages %t, the gate goes to %q: %s", c.beside.Principal, c.beside.Manages, who, why)
		}
	}
	w.among(theirs)
	w.able.found[repositoryOf("child")] = finding{fault: "it is not here"}
	if who, why, full := w.assign(t.Context(), gate); who != "" || len(full) != 0 || !strings.Contains(why, nobody) || !strings.Contains(why, "m2: "+own) {
		t.Errorf("where no other machine can, the gate goes to %q, %v are full, and it says %q", who, full, why)
	}
}

const crewed = "[people]\nann = [\"admin\"]\n[roles]\nadmin = [\"ask\", \"follow\", \"see\", \"contribute\", \"change\", \"answer\", \"manage\"]\ndeveloper = [\"see\", \"change\"]\nhelper = [\"contribute\"]\nguest = [\"see\"]\nuser = [\"ask\"]\n"

func (fl *fleet) gives(host int, name, role string) {
	fl.t.Helper()
	if fl.memory != nil {
		fl.memory.Gives(int64(host), name, role)
		return
	}
	cloudtest.Exec(fl.t, fl.Owner,
		"INSERT INTO cloud.members (factory, account, name, role) SELECT id, account, 'ann', 'admin' FROM cloud.factories",
		"INSERT INTO cloud.accounts (namespace, subject, email, principal) SELECT namespace, 'sub-"+name+"', '"+name+"@example.com', '"+name+"' FROM cloud.accounts LIMIT 1",
		"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, '"+name+"', '"+role+"' FROM cloud.factories f, cloud.accounts a WHERE a.principal = '"+name+"'",
		fmt.Sprintf("UPDATE cloud.credentials SET account = (SELECT id FROM cloud.accounts WHERE principal = '%s') WHERE id = %d", name, host))
}

func TestWorkOnAMachineThatMayNoLongerDoItGoesOnElsewhereAtOnce(t *testing.T) {
	t.Parallel()
	becomes := func(role string) func(m *cloudtest.Memory) {
		return func(m *cloudtest.Memory) { m.Role("bo", role) }
	}
	for _, c := range []struct {
		name, was string
		change    func(m *cloudtest.Memory)
		why       string
		host      int
	}{
		{"a smaller role", "developer", becomes("helper"), "it takes only steps of stories that bo contributes to", 2},
		{"a role that only sees", "developer", becomes("guest"), "it takes no work: it does watch (lead was chosen, and bo has no right manage)", 2},
		{"a role with no right to a machine", "developer", becomes("user"), "it takes no work", 2},
		{"another choice", "developer", func(m *cloudtest.Memory) { m.Does(2, staff.Watch) }, "it takes no work: it does watch", 2},
		{"the prime loses manage", "admin", becomes("helper"), "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				fl := s.fleet(2, crewed, map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": "leave $stage/left-$SATELLE_ITEM-$SATELLE_ATTEMPT\n" + hold, "look": "test -e made-$SATELLE_ITEM\n"})
				a, b := fl.hosts[0], fl.hosts[1]
				fl.gives(c.host, "bo", c.was)
				fl.ready()
				ids := []string{"sto_1", "sto_2"}
				for i, id := range ids {
					a.raise(id)
					a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
					if who := a.runs(id); who != fmt.Sprintf("host %d", i+1) {
						t.Fatalf("%s is with %s", id, who)
					}
				}
				lost, next, goesOn := ids[c.host-1], a, "host 1"
				if c.host == 1 {
					next, goesOn = b, "host 2"
				}
				left := pidsIn(t, filepath.Join(fl.stage, "left-"+lost+"-1"))
				c.change(s.memory)
				next.until("the work was taken back", func() bool { return len(next.did(lost, engine.OpLapsed)) == 1 })
				next.until("what the step started has ended", func() bool { return allDead(left) })
				for _, id := range ids {
					write(t, filepath.Join(fl.stage, "open-"+id), "")
				}
				next.until("both end", func() bool { return next.ended("sto_1") && next.ended("sto_2") })
				if why := next.did(lost, engine.OpLapsed)[0].Reason; !strings.Contains(why, c.why) {
					t.Errorf("it was taken back because %q, and not %q", why, c.why)
				}
				for i, step := range next.did(lost, engine.OpStarted) {
					if i != 0 && step.Worker != goesOn {
						t.Errorf("%s went on at %s", step.Step, step.Worker)
					}
				}
				ends := 0
				for _, e := range next.events0() {
					if e.Subject == lost && e.Station == "first" && e.Operation == engine.OpFinished {
						ends++
					}
				}
				if ends != 1 || ledger.Verify(next.events0()) != nil {
					t.Errorf("the step was finished %d times, or the ledger does not hold together", ends)
				}
			})
		})
	}
}

func unbarred(cloud.Lease) string { return "" }

func (w *trial) joinedBy(names map[string]offer) {
	w.t.Helper()
	has := []string{repositoryOf("child"), remoteOf("child")}
	w.holdsAll(has...)
	all := []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}}
	for i, name := range slices.Sorted(maps.Keys(names)) {
		o := names[name]
		o.Has = append(slices.Clone(has), o.Has...)
		text, err := offerText(o)
		must(w.t, err)
		all = append(all, cloud.Host{ID: int64(i + 2), Machine: name, Serves: true, Offer: text})
	}
	w.role.know(all)
}

func (w *trial) goes(what string, a engine.Action, want, because string) {
	w.t.Helper()
	if who, why, _ := w.assign(w.t.Context(), a); who != want || !strings.Contains(why, because) {
		w.t.Errorf("%s goes to %q, and not to %q because %q: %s", what, who, want, because, why)
	}
}

func TestNewWorkGoesToABalancedMachineOnlyWhenNoServerHasAFreePlace(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 9\n"})
	w.able.items = 9
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	must(t, w.takeSettings(t.Context()))
	goes := func(what string, a engine.Action, want, because string) {
		t.Helper()
		w.goes(what, a, want, because)
		plain := w.role.known()
		tagged := slices.Clone(plain)
		var set, back []engine.RunningChange
		for i, h := range plain {
			o, _ := offered(h)
			o.Tags = []string{engine.Balanced, "machine:container"}
			if of, _ := engine.MachineType(o.Type); of != engine.Server {
				o.Tags[0] = engine.Server
			}
			text, err := offerText(o)
			must(t, err)
			tagged[i].Offer = text
			set = append(set, engine.RunningChange{Key: engine.RunningTags, Machine: h.Machine, To: o.Tags[0]})
			back = append(back, engine.RunningChange{Key: engine.RunningTags, Machine: h.Machine})
		}
		w.role.know(tagged)
		w.goes(what+", and tags that the machines say,", a, want, because)
		change := func(changes []engine.RunningChange) {
			must(t, w.Book.SetRunning(changes, "it is so", func(engine.Running) error { return nil }, ann))
		}
		change(set)
		w.goes(what+", and tags that were set,", a, want, because)
		change(back)
		w.role.know(plain)
	}
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	both := func(what, want string) {
		t.Helper()
		goes("a step "+what, step, want, "")
		goes("a gate "+what, gate, want, "")
	}
	dedicated := func(items int) offer { return offer{Items: items, Type: engine.Dedicated} }
	server := func(items int) offer { return offer{Items: items, Type: engine.Server} }

	w.joinedBy(map[string]offer{"attic": dedicated(1), "barn": server(2), "desk": {Items: 20}})
	both("with a free place on two servers", "host 3")
	goes("a look for an answer", check, "host 1", "")
	w.begin("sto_2", "host 3")
	w.begin("sto_3", "host 3")
	both("with a free place on one server", "host 2")
	w.begin("sto_4", "host 2")
	both("with every server at its number", "host 4")
	full := dedicated(5)
	full.Full = "the machine has no place"
	w.joinedBy(map[string]offer{"attic": full, "barn": server(1), "desk": {Items: 20}})
	both("with no place left on any server", "host 4")
	w.joinedBy(map[string]offer{"attic": {Items: 9, Type: engine.Dedicated, Ends: true}, "desk": {Items: 20}})
	both("with a server that may not take it", "host 3")

	w.begin("sto_1", "host 4")
	w.joinedBy(map[string]offer{"attic": dedicated(2), "barn": server(1), "desk": {Items: 20}})
	goes("a gate of an item that a balanced machine works on", gate, "host 2", "")

	step.Item, gate.Item = "sto_5", "sto_5"
	must(t, w.Book.Create("sto_5", engine.Created{Title: "five", Repository: "child"}, ann))
	w.joinedBy(map[string]offer{"attic": {Items: 3}, "desk": {Items: 20}})
	w.put(map[string]string{machinesFile: "max_stories = 9\n[machines.attic]\nmachine_type = \"dedicated\"\n"})
	both("with a machine that machines.toml calls dedicated", "host 2")
	w.put(map[string]string{machinesFile: "max_stories = 9\nmachine_type = \"dedicated\"\n"})
	both("with servers only", "host 3")
	w.joinedBy(map[string]offer{"attic": {Items: 3}, "desk": {Items: 4}})
	both("with servers only, and the most room on the prime", "host 1")
}

func TestABalancedPrimeLeavesWorkWhoseCommitIsOnItsWayToADedicatedMachine(t *testing.T) {
	t.Parallel()
	begin := func(t *testing.T, other offer) (w *trial, bare string, a engine.Action) {
		w = newSmall(t)
		w.apply()
		bare = filepath.Join(t.TempDir(), "child.git")
		git(t, w.child, "clone", "--quiet", "--bare", w.child, bare)
		git(t, w.child, "remote", "add", "origin", bare)
		w.story("sto_1", "child")
		now := w.revision("sto_1")
		must(t, w.Book.Revise("sto_1", now, ann))
		w.joinedBy(map[string]offer{"attic": other})
		return w, bare, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Revision: now}
	}
	share := func(w *trial) { w.shareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
	dedicated := offer{Items: 1, Type: engine.Dedicated}
	const way = "is not at the git remote yet"
	t.Run("sent", func(t *testing.T) {
		t.Parallel()
		w, _, a := begin(t, dedicated)
		w.goes("before the push it", a, "", way)
		share(w)
		w.goes("after the push it", a, "host 2", "")
	})
	t.Run("not sent", func(t *testing.T) {
		t.Parallel()
		w, bare, a := begin(t, dedicated)
		must(t, os.Rename(bare, bare+".gone"))
		w.goes("before the push it", a, "", way)
		share(w)
		w.goes("after the push has failed it", a, "host 1", "")
	})
	t.Run("a commit that nothing sends", func(t *testing.T) {
		t.Parallel()
		w, _, a := begin(t, dedicated)
		a.Carries = []engine.Carried{{Item: "sto_gone", Revision: engine.Revision{ID: "gone"}}}
		w.goes("it", a, "host 1", "")
	})
	t.Run("no free place", func(t *testing.T) {
		t.Parallel()
		w, _, a := begin(t, dedicated)
		must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, ann))
		w.begin("sto_2", "host 2")
		w.goes("with the dedicated machine full it", a, "host 1", "")
	})
	t.Run("one type", func(t *testing.T) {
		t.Parallel()
		w, _, a := begin(t, offer{Items: 1})
		w.goes("beside a balanced machine it", a, "host 1", "")
	})
}

func TestAStoryIsHandedOutAgainAfterAReportThatCameTooLateToCount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ lead, commits, revised, unlooked bool }{
		"another machine, a later commit":                               {commits: true},
		"another machine, a later commit, and no look at the remote":    {commits: true, unlooked: true},
		"another machine, no commit, and a story revised while on hold": {revised: true},
		"another machine, no commit":                                    {},
		"the lead, a later commit":                                      {lead: true, commits: true},
		"the lead, no commit":                                           {lead: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.apply()
			w.upstream("origin", "main")
			w.role.started = true
			p := w.story("sto_1", "child")
			must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, ann))
			w.commit(p, "earlier")
			now := w.recorded("sto_1")
			w.joinedBy(map[string]offer{"attic": {Items: 9}})
			share := func() { w.shareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
			if c.unlooked {
				w.publish(t.Context(), "sto_1")
			} else {
				share()
			}
			who := "host 2"
			if c.lead {
				who = "host 1"
			}
			w.begin("sto_1", who)
			begun := w.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_1" })
			if len(begun) != 1 {
				t.Fatalf("begun is %+v", begun)
			}
			a, after := begun[0], now
			held := func() {
				must(t, w.Hold("sto_1", "", time.Time{}, "not now", conductor))
				if c.commits {
					w.commit(p, "later")
					after = w.revision("sto_1")
				}
			}
			var r engine.Report
			if c.lead {
				r = spread{w.Factory, w.runner(func(context.Context, engine.Action) (engine.Report, error) {
					held()
					return engine.Report{Verdict: engine.Passed}, nil
				})}.Run(t.Context(), a)
			} else {
				came := make(chan engine.Report, 1)
				go func() { came <- spread{f: w.Factory}.Run(t.Context(), a) }()
				waiting := func() (leases []cloud.Lease) {
					w.share.mu.Lock()
					defer w.share.mu.Unlock()
					for _, e := range w.share.errands {
						leases = append(leases, e.lease)
					}
					return leases
				}
				for len(waiting()) == 0 {
					time.Sleep(time.Millisecond)
				}
				held()
				if c.commits {
					must(t, p.publish(t.Context(), after.ID))
					w.goesBack(t.Context(), p, a)
				}
				if c.revised {
					w.commit(p, "revised")
					now = w.recorded("sto_1")
					share()
				}
				result, err := json.Marshal(parcel{Report: engine.Report{Verdict: engine.Passed}, Now: &after})
				must(t, err)
				l := waiting()[0]
				l.ID, l.Result = 1, string(result)
				w.share.told(cloud.Beat{}, []cloud.Lease{l}, nil, func(int64) string { return "attic" }, unbarred)
				r = <-came
			}
			if r.Lost != "" || r.Now == nil || r.Now.ID != after.ID || c.commits == (after.ID == a.Revision.ID) {
				t.Fatalf("the report is %+v, and the step left %+v", r, after)
			}
			var refused engine.Refusal
			if err := w.Book.Finish(engine.Result{Item: a.Item, Visit: a.Visit, Attempt: a.Attempt, Revision: a.Revision.ID, After: r.Now, Report: r}, satelle); !errors.As(err, &refused) {
				t.Fatalf("the late report counts: %v", err)
			}
			w.goesBack(t.Context(), p, engine.Action{Item: "sto_1", Revision: now})
			must(t, w.Unhold("sto_1", "now", conductor))
			if !c.unlooked {
				share()
			}
			due, err := w.Book.Due()
			must(t, err)
			i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })
			if i < 0 || due[i].Revision.ID != now.ID || due[i].Attempt <= a.Attempt {
				t.Fatalf("due is %+v, and not a new attempt at %s", due, now.ID)
			}
			w.goes("the story", due[i], "host 2", "")
			w.goes("work that takes the story along", engine.Action{Item: "sto_2", Step: "first", Kind: engine.KindCommand,
				Carries: []engine.Carried{{Item: "sto_1", Revision: now}}}, "host 2", "")
		})
	}
}

func TestWhatOnlyABalancedMachineMayDoGoesThereBesideAFreeDedicatedOne(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{
		"workflows/tidy.toml":   tidy + "on = \"" + engine.OnMachine + "\"\n",
		"scripts/tidy":          "#!/bin/sh\n",
		"workflows/rules.toml":  "[can_run.roles]\norchestrator = []\nworker = [\"small\", \"tidy\"]\nsigner = [\"signed\"]\nheavy = [\"heavy\"]\n" + onlyRule,
		"workflows/signed.toml": strings.Replace(oneStep, "\"small\"", "\"signed\"", 1),
		"workflows/heavy.toml":  strings.Replace(oneStep, "\"small\"", "\"heavy\"", 1),
		machinesFile: "[machines.nut]\ncan_run = [\"orchestrator\", \"worker\", \"signer\"]\n[machines.desk]\ncan_run = [\"worker\", \"heavy\"]\n" +
			"[machines.attic]\ncan_run = [\"worker\"]\n",
	})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_none", engine.Created{Title: "none"}, ann))
	w.joinedBy(map[string]offer{"attic": {Items: 1, Type: engine.Dedicated}, "desk": {Items: 9}})
	tasks, err := w.StartSchedule("tidy", "host 1", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)
	step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindCommand}
	w.goes("a step that each may do", step, "host 2", "")
	prime, signed, heavy, homeless, bound := step, step, step, step, step
	prime.Prime = true
	signed.Workflow, heavy.Workflow = "signed", "heavy"
	homeless.Item, homeless.Gate = "sto_none", "seen"
	bound.Item, bound.Workflow, bound.Gate = tasks[0], "tidy", "seen"
	w.goes("a step for the prime", prime, "host 1", "")
	w.goes("work for a role of the prime", signed, "host 1", "")
	w.goes("work for a role of another balanced machine", heavy, "host 3", "")
	w.goes("a gate of an item without a repository", homeless, "host 1", "")
	w.goes("a gate of a task of one machine", bound, "host 1", "")
}

func TestServeStartsAndStopsNoMachineHoweverLongWorkWaits(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(1, somebody, map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n", "hire": "echo \"$SATELLE_REMOTE\" >> $stage/hired\n"})
	a := fl.hosts[0]
	var set map[string]any
	a.Book.View(func(applied engine.Applied, _ engine.State) {
		text, err := json.Marshal(applied.Sets[applied.Current])
		must(t, err)
		must(t, json.Unmarshal(text, &set))
	})
	set["Remotes"] = map[string]any{"near": map[string]any{"Check": "hire", "Start": "hire", "Stop": "hire", "Most": 2, "Life": "2s", "Tries": 2, "Limited": true}}
	must(t, a.Book.Note(engine.OpApplied, "with-remotes", map[string]any{"Version": "with-remotes", "Set": set}, ann))
	for _, id := range []string{"rem_open", "rem_ending"} {
		must(t, a.Book.Note("remote.started", id, map[string]any{"Name": "near", "Version": "with-remotes", "Reason": "work waits"}, satelle))
		must(t, a.Book.Note("remote.joined", id, map[string]any{"Host": "host 7"}, satelle))
	}
	must(t, a.Book.Note("remote.ending", "rem_ending", map[string]any{"Reason": "it had no work"}, satelle))
	a.put(map[string]string{remotesFile: oldRemotes, "workflows/rules.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\nheavy = [\"heavy\"]\n" + seen,
		machinesFile: read(t, a.Root, filepath.Join(folder, machinesFile)) + fmt.Sprintf("[machines.%q]\ncan_run = [\"orchestrator\", \"worker\"]\n", a.fullName()), "workflows/heavy.toml": "name = \"heavy\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"})
	must(t, a.Book.Create("sto_heavy", engine.Created{Title: "heavy", Repository: "child", Workflow: "heavy"}, ann))
	a.waits("sto_heavy", "waits for a machine that can run heavy")
	a.raise("sto_1")
	a.until("the only machine is full", a.started("sto_1"))
	a.raise("sto_2")
	a.lists("sto_2", func(s Status) []Line { return s.Places }, "works on 1 of 1 items")
	for _, id := range []string{"sto_heavy", "sto_2"} {
		a.until(id+" waits for long", func() bool { return a.waitsSince(id, 3*time.Second) })
	}
	fl.open("sto_1", "sto_2")
	if hired, err := os.ReadFile(filepath.Join(fl.stage, "hired")); err == nil {
		t.Errorf("a script of remotes.toml ran for %s", hired)
	}
	for id, want := range map[string][]string{"rem_open": {"remote.started", "remote.joined"}, "rem_ending": {"remote.started", "remote.joined", "remote.ending"}} {
		if got := operations(a.events0(), id); !slices.Equal(got, want) {
			t.Errorf("of %s the ledger has %q, and not %q", id, got, want)
		}
	}
	if slices.ContainsFunc(a.events0(), func(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "pool.") }) {
		t.Error("without a pool the ledger has a call of one")
	}
	if now, err := a.Status(t.Context()); err != nil || now.Pool != nil {
		t.Errorf("without a pool status shows %+v: %v", now.Pool, err)
	}
}
