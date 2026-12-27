package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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
		m := s.member(of, false)
		_, err := m.Join(s.t.Context(), m.server, "")
		must(s.t, err)
		fl.hosts = append(fl.hosts, m)
	}
	for i, m := range fl.hosts {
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

func (fl *fleet) ready() {
	fl.t.Helper()
	fl.hosts[0].until("every host says what it can do", func() bool {
		known := fl.hosts[0].role.known()
		return len(known) == len(fl.hosts) && !slices.ContainsFunc(known, func(h cloud.Host) bool {
			o, ok := offered(h)
			remote, lacks := o.hasNot([]string{remoteOf("child")})
			return !ok || !h.Serves || o.Lacks[repositoryOf("child")] != "" || !slices.Contains(o.Has, repositoryOf("child")) || remote != "" && !lacks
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

func TestAStepGoesOnlyWhereItsSecretAndItsRepositoryAreAndTheCommitComesBackByTheGitRemote(t *testing.T) {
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
	a.waits("sto_1", "(machine 1): it has not got secret ONE: ", "(machine 2): it has not got secret ONE")
	b.waits("sto_1", "(machine 1): it has not got secret ONE: ")
	a.waits("sto_2", "(machine 2): it has not got ")
	if len(a.did("sto_1", engine.OpStarted))+len(a.did("sto_2", engine.OpStarted)) != 0 {
		t.Error("AC5: a step was given to a host that cannot do it")
	}

	write(t, filepath.Join(filepath.Dir(b.Root), "one"), value+"\n")
	b.able.forget(secretOf("ONE"))
	git(t, filepath.Dir(b.Root), "clone", "--quiet", fl.bare, "moon")
	ids := []string{"sto_1", "sto_2"}
	count := func(done func(string) bool) (n int) {
		for _, id := range ids {
			if done(id) {
				n++
			}
		}
		return n
	}
	for n := 1; n <= len(ids); n++ {
		a.until(fmt.Sprintf("%d of the two are begun", n), func() bool {
			return count(func(id string) bool { return len(a.did(id, engine.OpStarted)) != 0 }) >= n
		})
		a.until(fmt.Sprintf("%d of the two have ended", n), func() bool { return count(a.ended) >= n })
	}
	for _, id := range ids {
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

func TestAScriptGoesOnlyToAMachineThatHasTheToolsOfTheList(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"../tools.toml": listOf("quill", "1.2")}, nil)
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	const lack = "it has not got tool quill 1.2: quill is not on the PATH; install quill 1.2 from https://tools.example/quill"
	a.waits("sto_1", "no machine can do it: ", "(machine 1): "+lack, "(machine 2): "+lack)
	b.gets("quill", "1.2")
	a.until("the story ends", func() bool { return a.ended("sto_1") })
	for _, step := range a.did("sto_1", engine.OpStarted) {
		if step.Worker != "host 2" {
			t.Errorf("the script was given to %s, which has not got its tool", step.Worker)
		}
	}
	b.until("the prime tells the others what it lacks and how to mend it", func() bool {
		return slices.ContainsFunc(b.role.known(), func(h cloud.Host) bool {
			return h.Prime && strings.Contains(strings.Join(h.TakesLess(), "\n"), lack) && len(h.Nowhere()) == 0
		})
	})
}

func TestAStepWhoseLeaseEndsIsGivenOutAgainAndTheLateResultIsRefused(t *testing.T) {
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
		m.lists("sto_3", func(s Status) []Line { return s.Places }, "(machine 1): this machine works on 1 of 1 items", "(machine 2): it works on 1 of 1 items")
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
	s.silent(2*time.Minute, 2)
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

const leaves = "leave $stage/left-$SATELLE_ITEM-$SATELLE_ATTEMPT\n" + hold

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
			if strings.Contains(m.said.String(), "this machine is prime under number") {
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
	refused := onlyReads("it only reads")
	looks = 0
	for range 3 {
		a.learn("one", time.Hour, 0, look(refused))
	}
	if o := a.offer(nil); looks != 2 || o.Lacks["one"] != "it only reads" || !slices.Equal(o.Has, []string{"reading of one"}) {
		t.Errorf("a push that is refused twice is tried %d times, and the offer is %+v", looks, o)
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
	for _, name := range []string{"coder", "alone"} {
		runsAs(t, "at-its-limit-"+name, `case $(cat) in *sto_2*) echo half > half ;; esac
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'
exit 1
`)
	}
	s := newSite(t, cloudtest.Migrated(t))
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
	a.waits("sto_1", "(machine 1): it has not said that it has secret ONE", "(machine 2): it has not said that it has secret ONE")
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
			git(t, a.child, "remote", "set-url", "--push", "origin", filepath.Join(t.TempDir(), "away.git"))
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
			git(t, a.child, "remote", "set-url", "--push", "origin", fl.bare)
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
	missing := func(h *ahead) []string {
		var o offer
		if text := h.offerWith(h.t.Context(), nil); text != nil {
			must(h.t, json.Unmarshal(text, &o))
		}
		return o.Missing
	}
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
	w.stories(3)
	git(t, w.Root, "commit", "--quiet", "-am", "Three items")
	w.apply()
	must(t, w.learn(t.Context()))
	for _, need := range []string{repositoryOf("child"), remoteOf("child")} {
		w.able.found[need] = finding{}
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
			t.Fatalf("after %d readings the offer is %s, and the number is %d", i+1, sent, want)
		}
	}
	this := cloud.Host{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true}
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: w.offer(t.Context())}
	next := engine.Action{Item: "sto_2", Step: "first"}
	two, err := json.Marshal(offer{Items: 2, Has: []string{repositoryOf("child"), remoteOf("child")}})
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
	a.until("the offer says that the machine is full", func() bool { return a.role.known()[1].Serves && offers().Full == taken })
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

func TestAnItemWaitsForAPlaceOnlyOnTheHostsThatCouldTakeIt(t *testing.T) {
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

func TestAStepThatNoMachineCanDoIsMarkedAndOneThatWaitsForRoomIsNot(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{toolsFile: listOf("quill", "1.2")})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	const quill = "tool quill 1.2"
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	w.able.found[quill] = finding{fault: "it is gone"}
	for _, c := range []struct {
		name  string
		other offer
		off   bool
		want  []string
	}{
		{"both lack the tool", offer{Items: 1, Has: has, Lacks: map[string]string{quill: "it is gone"}}, false, []string{"sto_1"}},
		{"the other is only full", offer{Items: 1, Has: append(has, quill), Full: "pressed"}, false, nil},
		{"the other has not looked yet", offer{Items: 1, Has: has}, false, nil},
		{"the serve of the other is off", offer{Items: 1, Has: append(has, quill)}, true, []string{"sto_1"}},
	} {
		text, err := json.Marshal(c.other)
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: !c.off, Offer: text}})
		who, why, full := w.assign(t.Context(), engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		must(t, w.meets("sto_1", why, len(full) != 0))
		var said offer
		must(t, json.Unmarshal(w.offer(t.Context()), &said))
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
		w.able.found[need] = finding{}
	}
	text, err := json.Marshal(offer{Items: 9, Has: has})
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
	if who, why, full := w.assign(t.Context(), a); who != "" || !slices.Equal(full, []string{"host 1"}) || !strings.Contains(why, "is looked at on the orchestrator") {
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
	var behind offer
	must(t, json.Unmarshal(w.offer(t.Context()), &behind))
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
	a.lists(id, func(s Status) []Line { return s.Places }, fmt.Sprintf("(machine 2): it has not got commit %.12s of the factory", commit))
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
	time.Sleep(brisk)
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
	has, err := json.Marshal(offer{Items: 2, Has: []string{repositoryOf("factory"), remoteOf("factory")}})
	must(t, err)
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: has}
	w.role.know([]cloud.Host{{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true}, that})
	const want = "what applies commits of the factory runs on the orchestrator"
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
	w.role.know([]cloud.Host{{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true}})
	w.role.hires = true
	for _, c := range []struct {
		a      engine.Action
		sought bool
	}{{other, true}, {step, false}} {
		w.seeks(t.Context(), c.a, "", "it waits")
		if _, sought := w.remotes.sought.Load(pieceOf(c.a)); sought != c.sought {
			t.Errorf("AC2: %+v seeks a machine more: %v", c.a, sought)
		}
	}
}

func (w *trial) two(other offer) {
	w.t.Helper()
	other.Has = []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range other.Has {
		w.able.found[need] = finding{}
	}
	text, err := json.Marshal(other)
	must(w.t, err)
	w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
}

func (w *trial) besideAReader() {
	w.t.Helper()
	reads := able{items: 9, found: map[string]finding{repositoryOf("child"): {}, agentOf("writer"): {}, remoteOf("child"): {fault: "it only reads", reads: true}}}
	text, err := json.Marshal(reads.offer(nil))
	must(w.t, err)
	w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
}

func TestAMachineThatOnlyReadsIsGivenGatesAndCommandsWithoutWrites(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	w.besideAReader()
	all := []string{"**"}
	for name, c := range map[string]struct {
		a   engine.Action
		why string
	}{
		"a command":                    {engine.Action{Kind: engine.KindCommand, Command: "small"}, ""},
		"a gate with a command":        {engine.Action{Kind: engine.KindCommand, Command: "small", Gate: "seen"}, ""},
		"a gate with a review":         {engine.Action{Kind: engine.KindCold, Agent: "writer", Gate: "seen"}, ""},
		"a gate that asks":             {engine.Action{Kind: engine.KindAsk, Command: "small", Gate: "seen"}, ""},
		"a look for an answer":         {engine.Action{Kind: engine.KindCheck, Command: "small", Gate: "seen"}, ""},
		"a command with writes":        {engine.Action{Kind: engine.KindCommand, Command: "small", Writes: all}, "it only reads"},
		"an agent that writes":         {engine.Action{Kind: engine.KindAgent, Agent: "writer", Writes: all}, "it only reads"},
		"an agent without writes":      {engine.Action{Kind: engine.KindAgent, Agent: "writer"}, "it only reads"},
		"a command that left a commit": {engine.Action{Kind: engine.KindCommand, Command: "small", Left: true}, "left a commit on such a machine before"},
		"a gate that left a commit":    {engine.Action{Kind: engine.KindCommand, Command: "small", Gate: "seen", Left: true}, "left a commit on such a machine before"},
	} {
		c.a.Item, c.a.Step = "sto_1", "first"
		who, why, _ := w.assign(t.Context(), c.a)
		if c.why == "" && who != "host 2" || c.why != "" && (who != "" || !strings.Contains(why, c.why)) {
			t.Errorf("%s goes to %q: %s", name, who, why)
		}
	}
}

func TestAMachineThatOnlyReadsWaitsForTheCommitToBeAtTheRemote(t *testing.T) {
	t.Parallel()
	for name, prime := range map[string]bool{"another machine": false, "the prime itself": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.apply()
			w.story("sto_1", "child")
			made := w.revision("sto_1")
			want := "host 2"
			if prime {
				want = "host 1"
				w.starts(begun{})
				w.able.items, w.able.whole = 1, true
				w.able.found = map[string]finding{repositoryOf("child"): {}, remoteOf("child"): {fault: "it only reads", reads: true}}
				w.role.set(false, true, 1, time.Now().Add(time.Hour))
				w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}})
			} else {
				w.besideAReader()
			}
			a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small", Revision: made}
			if who, why, _ := w.assign(t.Context(), a); who != "" || !strings.Contains(why, "is not at the git remote yet") {
				t.Errorf("before its commit is at the remote the work goes to %q: %s", who, why)
			}
			w.pushed.Store("sto_1", made.ID)
			if who, why, _ := w.assign(t.Context(), a); who != want {
				t.Errorf("once its commit is at the remote the work goes to %q: %s", who, why)
			}
		})
	}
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
		if who != "" || !slices.Equal(full, []string{"host 1"}) || !strings.Contains(why, "machine 2: only the orchestrator does this step") {
			t.Errorf("AC3: %s it goes to %q, and %v are full: %s", when, who, full, why)
		}
	}
	refused("without a place on the prime")
	hosts := slices.Clone(w.role.known())
	hosts[1].Serves = false
	w.role.know(hosts)
	refused("when the other does not serve")
}

func (w *trial) withLabels() {
	w.t.Helper()
	w.edit(configFile, "[machine]", strings.Replace(labelled(farAway, "x"), "[remotes.far]", "[remotes.x]", 1)+
		strings.SplitN(strings.Replace(labelled(farAway, "y"), "[remotes.far]", "[remotes.y]", 1), "[secrets", 2)[0]+"[machine]")
	scripts := map[string]string{}
	for name, text := range farScripts() {
		scripts["scripts/"+name] = "#!/bin/sh\n" + text
	}
	w.put(scripts)
	must(w.t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	hosts := []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	for i, name := range []string{"x", "y"} {
		id := "rem_" + name
		host := cloud.Host{ID: int64(i + 2), Serves: true}
		must(w.t, w.Book.StartRemote(id, name, "", satelle))
		must(w.t, w.Book.JoinRemote(id, host.Worker(), satelle))
		text, err := json.Marshal(offer{Items: 9, Has: has, Remote: id})
		must(w.t, err)
		host.Offer = text
		hosts = append(hosts, host)
	}
	w.role.know(hosts)
}

func TestWorkThatNamesALabelGoesOnlyToAMachineWithItAndOtherWorkToAny(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.withLabels()
	all := w.role.known()
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	for what, a := range map[string]engine.Action{"the step": step, "a gate": gate, "a look for an answer": check} {
		for _, c := range []struct {
			labels []string
			hosts  []cloud.Host
			who    []string
			why    string
		}{
			{nil, all, []string{"host 1", "host 2", "host 3"}, ""},
			{[]string{"x"}, all, []string{"host 2"}, ""},
			{[]string{"y"}, all, []string{"host 3"}, ""},
			{[]string{"x", "y"}, all, []string{"host 2", "host 3"}, ""},
			{[]string{"y"}, all[:2], []string{""}, noLabel},
			{[]string{"x"}, all[:1], []string{""}, noLabel},
		} {
			w.role.know(c.hosts)
			a.Labels = c.labels
			if who, why, _ := w.assign(t.Context(), a); !slices.Contains(c.who, who) || !strings.Contains(why, c.why) {
				t.Errorf("%s with the labels %v goes to %q, and not to one of %q: %s", what, c.labels, who, c.who, why)
			}
		}
	}
	w.role.know(all)
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	step.Labels = nil
	if who, why, full := w.assign(t.Context(), step); !slices.Contains([]string{"host 2", "host 3"}, who) {
		t.Errorf("without a place on the prime work without a label goes to %q, and %v are full: %s", who, full, why)
	}
	w.role.know(all[:2])
	step.Labels = []string{"y"}
	if who, _, full := w.assign(t.Context(), step); who != "" || len(full) != 0 {
		t.Errorf("work for a label that no machine has goes to %q, and holds others back at %v", who, full)
	}
	w.remoteID = "rem_x"
	step.Labels = nil
	w.count("sto_2", -1)
	w.count("sto_3", -1)
	w.role.know(all[:1])
	w.role.hires = true
	if who, why, _ := w.assign(t.Context(), step); who != w.me() {
		t.Errorf("beside a prime with a label work without one goes to %q: %s", who, why)
	}
}

func TestAMachineWithALabelIsGivenPlainWorkOnlyWithAllThatTheWorkNeeds(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.withLabels()
	w.put(map[string]string{toolsFile: listOf("quill", "1.2")})
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	hosts := w.role.known()[:2]
	command := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small", Secrets: []string{"ONE"}, Writes: []string{"**"}}
	agent := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "writer", Writes: []string{"**"}}
	needs := []string{agentOf("writer"), toolOf("quill", "1.2"), secretOf("ONE"), repositoryOf("child"), remoteOf("child")}
	offers := func(lacks, because string, more ...string) {
		t.Helper()
		o := offer{Items: 9, Has: more, Lacks: map[string]string{}, Remote: "rem_x"}
		for _, need := range needs {
			if need == lacks {
				o.Lacks[need] = because
			} else {
				o.Has = append(o.Has, need)
			}
		}
		text, err := json.Marshal(o)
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
	for _, c := range []struct {
		lacks, because string
		more           []string
		a              engine.Action
	}{
		{needs[0], "it is not there", nil, agent},
		{needs[1], "it is not there", nil, command},
		{needs[2], "it is not there", nil, command},
		{needs[3], "it is not there", nil, command},
		{needs[4], "it is not there", nil, command},
		{needs[4], "it only reads", []string{readingOf("child")}, command},
	} {
		offers(c.lacks, c.because, c.more...)
		if who, why, _ := w.assign(t.Context(), c.a); who != "" || !strings.Contains(why, "machine 2: it has not got "+c.lacks+": "+c.because) {
			t.Errorf("without %s, as %s, it goes to %q: %s", c.lacks, c.because, who, why)
		}
	}
}

func (w *trial) limitedFlow(items int, flow string) {
	w.t.Helper()
	w.edit(configFile, "[machine]", limitedTo(items, labelled(farAway, "x"))+"[machine]")
	files := map[string]string{"workflows/small.toml": strings.Replace(flow, "command = \"small\"\n", "command = \"small\"\nlabels = [\"x\"]\n", 1),
		"workflows/rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\n" + onlyRule, "scripts/send": "#!/bin/sh\n", "scripts/reply": "#!/bin/sh\n"}
	for name, text := range farScripts() {
		files["scripts/"+name] = "#!/bin/sh\n" + text
	}
	w.put(files)
}

func (w *trial) awaitsRemote(id string, host int64) {
	w.t.Helper()
	must(w.t, w.Book.StartRemote(id, "far", "", satelle))
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	text, err := json.Marshal(offer{Items: 9, Has: has, Remote: id})
	must(w.t, err)
	w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: host, Serves: true, Offer: text}})
}

func (w *trial) comes(id string, host int64) {
	w.t.Helper()
	w.awaitsRemote(id, host)
	must(w.t, w.Book.JoinRemote(id, cloud.Host{ID: host}.Worker(), satelle))
}

func TestAMachineThatTookItsNumberOfItemsIsPassedOverAlsoForAnItemItHolds(t *testing.T) {
	t.Parallel()
	for _, items := range []int{1, 2} {
		w := newSmall(t)
		w.limitedFlow(items, askedFlow)
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Revision: engine.Revision{ID: "r1"}}, ann))
		w.pushed.Store("sto_1", "r1")
		w.awaitsRemote("rem_1", 2)
		gate := engine.Action{Item: "sto_1", Step: "first", Gate: "other", Kind: engine.KindCommand, Labels: []string{"x"}}
		if who, why, _ := w.assign(t.Context(), gate); who != "" || !strings.Contains(why, "it is not recorded yet that it has joined") {
			t.Errorf("work that would not be counted goes to %q: %s", who, why)
		}
		must(t, w.Book.JoinRemote("rem_1", "host 2", satelle))
		goes := func(what string, a engine.Action, want string) {
			t.Helper()
			who, why, _ := w.assign(t.Context(), a)
			if who != want || who == "" && !strings.Contains(why, fmt.Sprintf("it was given its number of items, which is %d", items)) {
				t.Errorf("with %d items %s goes to %q, and not to %q: %s", items, what, who, want, why)
			}
		}
		work := w.begin("sto_1", "host 2")
		if items == 1 {
			goes("a gate of the item that it holds", gate, "")
			continue
		}
		goes("a gate of the item that it holds", gate, "host 2")
		must(t, w.Book.Finish(work.Answer(engine.Passed, ""), satelle))
		must(t, w.Book.Finish(w.begin("sto_1", "host 2").Answer(engine.Passed, ""), satelle))
		due, err := w.Book.Due()
		must(t, err)
		goes("the look at the gate that it asked", due[0], "host 2")
		goes("another gate", gate, "")

		must(t, w.Book.EndRemote("rem_1", engine.Ending{Reason: "asked"}, satelle))
		must(t, w.Book.RemoteEnded("rem_1", satelle))
		w.comes("rem_2", 3)
		ctx, cancel := context.WithCancel(t.Context())
		over := make(chan engine.Report)
		go func() { over <- spread{f: w.Factory}.Run(ctx, due[0]) }()
		testutil.Until(t, 10*time.Millisecond, "the look counts for the machine that it goes to", func() (counts bool) {
			w.Book.View(func(_ engine.Applied, state engine.State) {
				counts = slices.Equal(state.Remotes["rem_2"].Took, []uint64{due[0].Event()})
			})
			return counts
		}, func() string { return "" })
		cancel()
		<-over
	}
}

func (w *trial) waitsLonger(d time.Duration) {
	w.labelled.Range(func(of, found any) bool {
		l := found.(labelWait)
		l.since = l.since.Add(-d)
		w.labelled.Store(of, l)
		return true
	})
}

func (w *trial) besideMachines(names ...string) (all []cloud.Host) {
	w.t.Helper()
	must(w.t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	text, err := json.Marshal(offer{Items: 9, Has: has})
	must(w.t, err)
	all = []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
	for i, name := range names {
		all = append(all, cloud.Host{ID: int64(i + 2), Machine: name, Serves: true, Offer: text})
	}
	w.role.know(all)
	return all
}

func TestAMachineThatIsNoRemoteTakesTheWorkOfItsLabelAndAllOtherWork(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 2\n[machines.nuc]\nlabels = [\"signer\"]\n"})
	all := w.besideMachines("nuc", "attic")
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	goes := func(what string, a engine.Action, want, because string) {
		t.Helper()
		if who, why, _ := w.assign(t.Context(), a); who != want || !strings.Contains(why, because) {
			t.Errorf("%s goes to %q, and not to %q: %s", what, who, want, why)
		}
	}
	signed := map[string]engine.Action{"the step": step, "a gate": gate, "a look for an answer": check}
	for what, a := range signed {
		a.Labels = []string{"other", "signer"}
		goes(what+" with its label", a, "host 2", "")
	}
	w.role.know(all[:2])
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	goes("work without a label", step, "host 2", "")
	other := step
	other.Labels = []string{"other"}
	goes("work with another label", other, "", "nuc: "+noLabel)
	other.LabelWait = engine.Duration(time.Hour)
	goes("work with another label before its time", other, "", "nuc: "+noLabel)
	w.waitsLonger(time.Hour)
	goes("work with another label after its time", other, "host 2", "")

	w.put(map[string]string{machinesFile: "max_stories = 2\n[machines.nuc]\nalias = \"desk\"\n"})
	for what, a := range signed {
		a.Labels = []string{"signer"}
		goes(what+" once the machine has no label", a, "", noLabel)
	}
}

func TestTheTimeOfALabelBeginsAnewOnceAMachineThatIsNoRemoteHasTakenTheWork(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 2\n[machines.nuc]\nlabels = [\"signer\"]\n[machines.attic]\nlabels = [\"other\"]\n"})
	all := w.besideMachines("nuc", "attic")
	w.count("sto_2", 1)
	w.count("sto_3", 1)
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Labels: []string{"signer"}, LabelWait: engine.Duration(time.Hour)}
	goes := func(what, want string) {
		t.Helper()
		if who, why, _ := w.assign(t.Context(), a); who != want {
			t.Errorf("%s: it goes to %q, and not to %q: %s", what, who, want, why)
		}
	}
	attic := []cloud.Host{all[0], all[2]}
	w.role.know(attic)
	goes("at once", "")
	w.waitsLonger(time.Hour)
	goes("after its time", "host 3")
	goes("the machine with another label ends no wait", "host 3")
	w.role.know(all[:2])
	goes("the machine with the label is there", "host 2")
	w.role.know(attic)
	goes("it is gone again", "")
}

func TestWorkWithALabelGoesToAnyOtherMachineOnlyAfterItsTime(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.withLabels()
	all := w.role.known()
	w.role.know([]cloud.Host{all[0], all[2]})
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Attempt: 1, Labels: []string{"x"}, LabelWait: engine.Duration(time.Hour)}
	goes := func(what, want string) {
		t.Helper()
		if who, why, _ := w.assign(t.Context(), a); who != want {
			t.Errorf("%s: it goes to %q, and not to %q: %s", what, who, want, why)
		}
	}
	passes := w.waitsLonger
	goes("at once", "")
	passes(30 * time.Minute)
	goes("before its time", "")
	passes(30 * time.Minute)
	goes("after its time", "host 3")
	a.Attempt = 2
	goes("a new attempt", "")
	passes(time.Hour)
	w.role.know(all)
	goes("a machine with the label is there", "host 2")
	w.role.know([]cloud.Host{all[0], all[2]})
	goes("it is gone again", "")
	passes(time.Hour)
	w.role.know(all[2:])
	w.role.hires = true
	goes("only a machine with another label is there", "host 3")
	w.role.hires = false

	a.LabelWait = 0
	w.role.know(all[:1])
	goes("without a time", "")
	passes(1000 * time.Hour)
	goes("without a time, long after", "")
	a.LabelWait, a.Attempt = engine.Duration(time.Hour), 3
	goes("the only machine, at once", "")
	passes(time.Hour)
	goes("the only machine, after its time", w.me())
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
			w.pushed.Store("sto_1", now.ID)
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
		m.lists("sto_2", func(s Status) []Line { return s.Places }, "(machine 1): this machine works on 1 of 1 items", "(machine 2): only the orchestrator does this step")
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
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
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
	if p := h.carryOut(t.Context(), a); ran != 0 || p.Unfit || !strings.Contains(p.Lost, "only the orchestrator does this step") {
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
	name := a.role.known()[0].Machine
	a.raise("sto_3")
	a.lists("sto_3", func(s Status) []Line { return s.Places }, name+" (machine 1): ", name+" (machine 2): ")
	b.cutOff()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
	a.until("the lease has ended", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
	if got, want := a.did("sto_2", engine.OpLapsed)[0].Reason, "the lease of "+name+" (machine 2) ended without a result"; got != want {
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
	must(t, os.Rename(bare, bare+".away"))
	m.serve()
	m.raise("sto_1")
	m.until("the attempt lapses", func() bool { return len(m.did("sto_1", engine.OpLapsed)) == 1 })
	other, err := Look(m.Root, t.TempDir())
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
		h.able.found[need] = finding{}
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
	h.role.drain(1)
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
	if who, why, full := w.assign(t.Context(), gate); who != "" || len(full) != 0 || !strings.Contains(why, nobody) || !strings.Contains(why, "machine 2: "+own) {
		t.Errorf("where no other machine can, the gate goes to %q, %v are full, and it says %q", who, full, why)
	}
}

const crewed = "[people]\nann = [\"admin\"]\n[roles]\nadmin = [\"ask\", \"follow\", \"see\", \"contribute\", \"change\", \"answer\", \"manage\"]\ndeveloper = [\"see\", \"change\"]\nhelper = [\"contribute\"]\nguest = [\"see\"]\nuser = [\"ask\"]\n"

func (fl *fleet) gives(host int, name, role string) {
	fl.t.Helper()
	cloudtest.Exec(fl.t, fl.Owner,
		"INSERT INTO cloud.members (factory, account, name, role) SELECT id, account, 'ann', 'admin' FROM cloud.factories",
		"INSERT INTO cloud.accounts (namespace, subject, email, principal) SELECT namespace, 'sub-"+name+"', '"+name+"@example.com', '"+name+"' FROM cloud.accounts LIMIT 1",
		"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, '"+name+"', '"+role+"' FROM cloud.factories f, cloud.accounts a WHERE a.principal = '"+name+"'",
		fmt.Sprintf("UPDATE cloud.credentials SET account = (SELECT id FROM cloud.accounts WHERE principal = '%s') WHERE id = %d", name, host))
}

func TestWorkOnAMachineThatMayNoLongerDoItGoesOnElsewhereAtOnce(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, was, change, why string
		host                   int
	}{
		{"a smaller role", "developer", "UPDATE cloud.members SET role = 'helper' WHERE name = 'bo'", "it takes only steps of stories that bo contributes to", 2},
		{"a role that only sees", "developer", "UPDATE cloud.members SET role = 'guest' WHERE name = 'bo'", "it takes no work: it does watch (lead was chosen, and bo has no right manage)", 2},
		{"a role with no right to a machine", "developer", "UPDATE cloud.members SET role = 'user' WHERE name = 'bo'", "it takes no work", 2},
		{"another choice", "developer", "UPDATE cloud.hosts SET does = 'watch' WHERE host = 2", "it takes no work: it does watch", 2},
		{"the prime loses manage", "admin", "UPDATE cloud.members SET role = 'helper' WHERE name = 'bo'", "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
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
			cloudtest.Exec(t, s.Owner, c.change)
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
	}
}

func unbarred(cloud.Lease) string { return "" }

func (w *trial) joinedBy(names map[string]offer) {
	w.t.Helper()
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	all := []cloud.Host{{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true}}
	for i, name := range slices.Sorted(maps.Keys(names)) {
		o := names[name]
		o.Has = append(slices.Clone(has), o.Has...)
		text, err := json.Marshal(o)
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

func TestNewWorkGoesToABalancedMachineOnlyWhenNoDedicatedOneHasAFreePlace(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 9\n"})
	w.able.items = 9
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	both := func(what, want string) {
		t.Helper()
		w.goes("a step "+what, step, want, "")
		w.goes("a gate "+what, gate, want, "")
	}
	dedicated := func(items int) offer { return offer{Items: items, Type: engine.Dedicated} }

	w.joinedBy(map[string]offer{"attic": dedicated(1), "barn": dedicated(2), "desk": {Items: 20}})
	both("with a free place on two dedicated machines", "host 3")
	w.goes("a look for an answer", check, "host 1", "")
	w.begin("sto_2", "host 3")
	w.begin("sto_3", "host 3")
	both("with a free place on one dedicated machine", "host 2")
	w.begin("sto_4", "host 2")
	both("with every dedicated machine at its number", "host 4")
	full := dedicated(5)
	full.Full = "the machine has no place"
	w.joinedBy(map[string]offer{"attic": full, "barn": dedicated(1), "desk": {Items: 20}})
	both("with no place left on any dedicated machine", "host 4")
	w.joinedBy(map[string]offer{"attic": {Items: 9, Type: engine.Dedicated, Ends: true}, "desk": {Items: 20}})
	both("with a dedicated machine that may not take it", "host 3")

	w.begin("sto_1", "host 4")
	w.joinedBy(map[string]offer{"attic": dedicated(2), "barn": dedicated(1), "desk": {Items: 20}})
	w.goes("a gate of an item that a balanced machine works on", gate, "host 2", "")

	step.Item, gate.Item = "sto_5", "sto_5"
	must(t, w.Book.Create("sto_5", engine.Created{Title: "five", Repository: "child"}, ann))
	w.joinedBy(map[string]offer{"attic": {Items: 3}, "desk": {Items: 20}})
	w.put(map[string]string{machinesFile: "max_stories = 9\n[machines.attic]\nmachine_type = \"dedicated\"\n"})
	both("with a machine that machines.toml calls dedicated", "host 2")
	w.put(map[string]string{machinesFile: "max_stories = 9\nmachine_type = \"dedicated\"\n"})
	both("with dedicated machines only", "host 3")
	w.joinedBy(map[string]offer{"attic": {Items: 3}, "desk": {Items: 4}})
	both("with dedicated machines only, and the most room on the prime", "host 1")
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

func TestWhatOnlyABalancedMachineMayDoGoesThereBesideAFreeDedicatedOne(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{
		"workflows/tidy.toml": tidy + "on = \"" + engine.OnMachine + "\"\n",
		"scripts/tidy":        "#!/bin/sh\n",
		machinesFile:          "[machines.nuc]\nlabels = [\"signer\"]\n[machines.desk]\nlabels = [\"heavy\"]\n",
	})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_none", engine.Created{Title: "none"}, ann))
	w.joinedBy(map[string]offer{"attic": {Items: 1, Type: engine.Dedicated}, "desk": {Items: 9}})
	tasks, err := w.StartSchedule("tidy", "host 1", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	w.goes("a step that each may do", step, "host 2", "")
	prime, signed, heavy, homeless, bound := step, step, step, step, step
	prime.Prime = true
	signed.Labels, heavy.Labels = []string{"signer"}, []string{"heavy"}
	homeless.Item, homeless.Gate = "sto_none", "seen"
	bound.Item, bound.Gate = tasks[0], "seen"
	w.goes("a step for the prime", prime, "host 1", "")
	w.goes("work with the label of the prime", signed, "host 1", "")
	w.goes("work with the label of another balanced machine", heavy, "host 3", "")
	w.goes("a gate of an item without a repository", homeless, "host 1", "")
	w.goes("a gate of a task of one machine", bound, "host 1", "")
}
