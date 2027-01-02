package share_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestAStepGoesOnlyWhereItsSecretAndItsRepositoryAreAndTheCommitComesBackByTheGitRemote(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Unswept = true
	value := "s3cret-of-one-host-4711"
	fl := s.Fleet(2, "secrets = [\"ONE\"]\n[repositories.moon]\npath = \"../moon\"\nbranch = \"main\"\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
		"small.toml": strings.NewReplacer("command = \"hold\"", "command = \"use\"\nsecrets = [\"ONE\"]", "[\"seen\"]", "[\"seen\", \"asked\"]").Replace(hosttest.TwoSteps),
		"plain.toml": strings.Replace(strings.Replace(hosttest.TwoSteps, "command = \"hold\"", "command = \"use\"", 1), "\"small\"\nstart", "\"plain\"\nstart", 1),
		"rules.toml": "[[workflows.rule]]\nworkflow = \"plain\"\nrepository = \"moon\"\n[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nsecrets = [\"ONE\"]\n" + hosttest.Seen,
	}, map[string]string{
		"send": "echo $ONE > $stage/sent\n", "reply": "echo ${ONE:-nothing} >> $stage/replies\n[ $(wc -l < $stage/replies) -gt 1 ] || exit 75\n",
		"one": "cat ../one\n", "look": "test -s made\n",
		"use": "echo \"it is ${ONE:-nothing}\"\necho \"${ONE:-nothing}\" | wc -c > made\ngit add --all\ngit commit --quiet -m made\n",
	})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	getsMoon := func(m *hosttest.Member) {
		hosttest.Git(t, filepath.Dir(m.Root), "clone", "--quiet", fl.Bare, "moon")
		m.Able.Forget(factory.RepositoryOf("moon"))
		m.Able.Forget(factory.RemoteOf("moon"))
	}
	hosttest.Must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "moon"}, hosttest.Ann))
	a.Waits("sto_2", factory.Nobody, "m1: it has not got repository moon: ", "m2: it has not got a git remote of repository moon: ")
	getsMoon(a)
	a.RaiseAt("sto_1")
	const lacks = "m2: it has not got secret ONE: "
	a.Waits("sto_1", "m1: it has not got secret ONE: ", lacks)
	b.Waits("sto_1", "m1: it has not got secret ONE: ", lacks)
	a.Until("the story without the secret ends", func() bool { return a.Ended("sto_2") })
	for _, step := range a.Did("sto_2", engine.OpStarted) {
		if step.Worker != "host 1" {
			t.Errorf("AC5: %s has not got the repository and was given %s", step.Worker, step.Step)
		}
	}
	if len(a.Did("sto_1", engine.OpStarted)) != 0 {
		t.Error("AC5: a step was given to a host that cannot do it")
	}

	hosttest.Write(t, filepath.Join(filepath.Dir(b.Root), "one"), value+"\n")
	b.Able.Forget(factory.SecretOf("ONE"))
	a.Until("the other story ends", func() bool { return a.Ended("sto_1") })
	if first := a.Did("sto_1", engine.OpStarted)[0]; first.Worker != "host 2" || first.Step != "first" {
		t.Errorf("AC5: the first step of sto_1 was given to %q", first.Worker)
	}
	if got := hosttest.Read(t, fl.Folder, "replies"); got != value+"\n"+value+"\n" {
		t.Errorf("AC5: a question was looked at without the secret, or not twice: %q", strings.ReplaceAll(got, value, factory.Hidden))
	}
	it, err := a.Item("sto_1")
	hosttest.Must(t, err)
	if got := hosttest.Git(t, a.Child, "show", it.Revision.ID+":made"); got != fmt.Sprint(len(value)+1) {
		t.Errorf("AC2: the prime has %q of what the other host made", got)
	}
	if got := hosttest.Git(t, fl.Bare, "rev-parse", "refs/heads/satelle/sto_1."+it.Revision.ID[:12]); got != it.Revision.ID {
		t.Errorf("AC2: the branch of the item is at %s", got)
	}
	ended := func(id string) (string, bool) { return map[string]string{"sto_1": it.Revision.ID}[id], id == "sto_1" }
	c, err := a.Config(t.Context())
	hosttest.Must(t, err)
	hosttest.Must(t, c.Repositories["child"].Sweep(t.Context(), ended))
	if got := hosttest.Git(t, fl.Bare, "for-each-ref", "refs/heads/satelle/sto_1.*"); got != "" {
		t.Errorf("the branches of an item that ended stay: %s", got)
	}
	if got := hosttest.Git(t, fl.Bare, "for-each-ref", "refs/heads/satelle/sto_2.*"); got == "" {
		t.Error("the branches of another item are gone")
	}

	var said []string
	for _, e := range a.Events0() {
		said = append(said, e.Evidence)
	}
	conn := hosttest.Column(t, s.Owner, "SELECT offer::text FROM cloud.hosts UNION ALL SELECT result FROM cloud.leases UNION ALL SELECT event FROM cloud.events")
	if all := strings.Join(append(said, conn...), "\n"); strings.Contains(all, value) || !strings.Contains(all, "it is [hidden]") {
		t.Error("AC5: the value of a secret left its host, or the test did not see what the script said")
	}
}

func TestAStepWhoseSecretCannotBeReadGoesToAMachineThatCanReadIt(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		s := hosttest.MemorySite(t)
		const value = "a-value-of-one-4717"
		fl := s.Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
			"small.toml": hosttest.UsesOne,
			"plain.toml": "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		}, map[string]string{"one": hosttest.ReadsOne, "use": "echo \"it is $ONE\"\n", "hold": hosttest.Hold})
		a, b := fl.Hosts[0], fl.Hosts[1]
		fl.Ready()
		fl.AllKeepOne(value)
		by := func(id, operation string) (who []string) {
			for _, did := range a.Did(id, operation) {
				who = append(who, did.Worker)
			}
			return who
		}
		hosttest.Must(t, os.Remove(a.VaultOne()))
		a.RaiseAt("sto_1")
		a.Until("the story ends", func() bool { return a.Ended("sto_1") })
		if started, lapsed := by("sto_1", engine.OpStarted), by("sto_1", engine.OpLapsed); !slices.Equal(started, []string{"host 1", "host 2"}) || !slices.Equal(lapsed, []string{"host 1"}) {
			t.Errorf("the step was given to %q, and lapsed on %q", started, lapsed)
		}
		if done := hosttest.ResultsIn(t, a.Events0(), "sto_1"); len(done) != 1 || done[0].Verdict != engine.Passed {
			t.Errorf("the step ended as %+v", done)
		}

		hosttest.Must(t, os.Remove(b.VaultOne()))
		a.RaiseAt("sto_2")
		a.Waits("sto_2", factory.Nobody, "m1: "+hosttest.NoOne, "m2: "+hosttest.NoOne)
		a.RaiseAt("sto_3")
		a.Waits("sto_3", factory.Nobody, "m1: "+hosttest.NoOne, "m2: "+hosttest.NoOne)
		for _, id := range []string{"sto_plain1", "sto_plain2"} {
			a.RaiseAs(id, "child", "plain")
			a.Until(id+" is started", a.Started(id))
		}
		fl.OpenItem("sto_plain1", "sto_plain2")
		if one, other := by("sto_plain1", engine.OpStarted), by("sto_plain2", engine.OpStarted); len(one) != 1 || len(other) != 1 || one[0] == other[0] {
			t.Errorf("the stories without the secret were given to %q and %q", one, other)
		}
		if started, lapsed := by("sto_2", engine.OpStarted), by("sto_2", engine.OpLapsed); !slices.Equal(started, []string{"host 2"}) || !slices.Equal(lapsed, started) || len(by("sto_3", engine.OpStarted)) != 0 {
			t.Errorf("without the secret sto_2 was given to %q and lapsed on %q, and sto_3 was given to %q", started, lapsed, by("sto_3", engine.OpStarted))
		}

		now, err := a.Status(t.Context())
		hosttest.Must(t, err)
		text, err := json.Marshal(now)
		hosttest.Must(t, err)
		said := []string{string(text), a.Said.String(), b.Said.String()}
		for _, e := range a.Events0() {
			said = append(said, e.Evidence)
		}
		said = append(said, s.Memory.Texts()...)
		if all := strings.Join(said, "\n"); strings.Contains(all, value) || strings.Contains(all, hosttest.PrintedOne) || !strings.Contains(all, "it is [hidden]") {
			t.Error("the value or what the script of the secret printed left its host, or the test did not see what the command said")
		}
	})
}

func TestTheNextLookForAnAnswerIsMadeWhereTheSecretCanBeRead(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{"small.toml": hosttest.AskedFlow,
		"rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nsecrets = [\"ONE\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"},
		map[string]string{"one": hosttest.ReadsOne, "send": "echo sent >> $stage/sent\n", "reply": "pwd >> $stage/replies\n[ -e $stage/open ] || exit 75\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.AllKeepOne("a-value-of-one-4718")
	a.RaiseAt("sto_1")
	looks := func(m *hosttest.Member) func() bool {
		return func() bool {
			at, _ := os.ReadFile(filepath.Join(fl.Folder, "replies"))
			return strings.Contains(string(at), m.Root+"/")
		}
	}
	a.Until("the prime looks for the answer", looks(a))
	if looks(b)() {
		t.Fatal("the other host looked before the prime lost the secret")
	}
	hosttest.Must(t, os.Remove(a.VaultOne()))
	a.Until("the other host looks for the answer", looks(b))
	ofGate := func() (n int) {
		for _, r := range hosttest.ResultsIn(t, a.Events0(), "sto_1") {
			if r.Gate == "asked" {
				n++
			}
		}
		return n
	}
	if n := ofGate(); n != 1 {
		t.Errorf("the gate has %d results before its answer", n)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open"), "")
	a.Until("the story ends with the answer", func() bool { return a.Ended("sto_1") })
	if sent := hosttest.Read(t, fl.Folder, "sent"); sent != "sent\n" {
		t.Errorf("the question was asked as %q", sent)
	}
}

func TestWorkGoesOnlyToAMachineThatHasTheToolsOfTheList(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"../tools.toml": hosttest.ListOf("quill", "1.2")}, nil)
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	const lack = "its machine check has not passed: tool quill 1.2: quill is not on the PATH; install quill 1.2 from https://tools.example/quill"
	a.Waits("sto_1", "no machine can do it: ", "m1: "+lack, "m2: "+lack)
	b.Gets("quill", "1.2")
	a.Until("the story ends", func() bool { return a.Ended("sto_1") })
	for _, step := range a.Did("sto_1", engine.OpStarted) {
		if step.Worker != "host 2" {
			t.Errorf("the script was given to %s, which has not got its tool", step.Worker)
		}
	}
	b.Until("the prime tells the others what it lacks and how to mend it", func() bool {
		return slices.ContainsFunc(b.Role.Known(), func(h cloud.Host) bool {
			return h.Prime && h.Check() != nil && strings.Contains(h.Check().Says(), lack) && len(h.Nowhere()) == 0
		})
	})
}

func TestAStepWhoseLeaseEndsIsGivenOutAgainAndTheLateResultIsRefused(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = "work_grace = \"30m\"\n"
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	a.RaiseAt("sto_2")
	a.Until("the other host works on the second", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_2")) })
	if who := []string{a.Runs("sto_1"), a.Runs("sto_2")}; !slices.Equal(who, []string{"host 1", "host 2"}) {
		t.Fatalf("AC1: the work is with %v", who)
	}
	now, err := b.Status(t.Context())
	if err != nil || !slices.ContainsFunc(now.Runs, func(l factory.Line) bool { return l.Item == "sto_2" && strings.HasSuffix(l.Host, "(host 2)") }) {
		t.Errorf("AC7: %+v %v", now.Runs, err)
	}
	a.RaiseAt("sto_3")
	for _, m := range fl.Hosts {
		m.Lists("sto_3", func(s work.Status) []factory.Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: it works on 1 of 1 items")
	}

	b.CutOff()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_3"), "")
	a.Until("the prime ends its own", func() bool { return a.Ended("sto_1") && a.Ended("sto_3") })
	s.Silent(4*time.Minute, 2)
	a.KeepsWorkOf(2, 4*time.Minute)
	if lapsed := a.Did("sto_2", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("AC3: the work was taken back before its time was over: %+v", lapsed)
	}
	s.Silent(30*time.Minute, 2)
	a.Until("the lease has ended", func() bool { return len(a.Did("sto_2", engine.OpLapsed)) == 1 })
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
	b.Until("the late result is there", func() bool {
		b.Share.Mu.Lock()
		defer b.Share.Mu.Unlock()
		for _, t := range b.Share.Tasks {
			return t.Result != ""
		}
		return false
	})
	b.Cut.Store(false)
	a.Until("the second ends", func() bool { return a.Ended("sto_2") })
	b.Until("the other host drops what is not its any more", func() bool { return b.Ended("sto_2") && !b.Share.Carries(a.Did("sto_2", engine.OpStarted)[0].Event()) })
	starts, done := a.Did("sto_2", engine.OpStarted), 0
	for _, e := range a.Events0() {
		if e.Subject == "sto_2" && e.Station == "first" && e.Operation == engine.OpFinished {
			done++
		}
	}
	if done != 1 || starts[0].Worker != "host 2" || starts[1].Step != "first" || starts[1].Attempt != 2 {
		t.Errorf("AC3: the step was finished %d times, after %+v", done, starts)
	}
	if ledger.Verify(a.Events0()) != nil {
		t.Error("AC3: the ledger does not hold together")
	}
}

func TestAMachineBeginsNoWorkUnderALeaseThatHasRunOut(t *testing.T) {
	testutil.Beside(t)
	h := newAhead(t)
	h.begin("host 1")
	begun := h.Book.Begun(func(engine.Action) bool { return true })
	l := cloud.Lease{ID: 7, Event: begun[0].Event(), Host: 1}
	t.Cleanup(h.Share.Stop)
	for _, left := range []int64{-1, 0, 1000} {
		l.Milliseconds = left
		hosttest.Must(t, h.Factory.TakeLeases(t.Context(), []cloud.Lease{l}))
		if began := h.Share.Carries(l.Event); began != (left > 0) {
			t.Errorf("with %d milliseconds left on its lease the work is begun: %v", left, began)
		}
	}
}

func TestWhatAStepStartedEndsWithItsLeaseAndWhenItsStoryMoves(t *testing.T) {
	testutil.Beside(t)
	for _, c := range []struct {
		name string
		ids  []string
		ends func(s *hosttest.Site, a, b *hosttest.Member, id string)
	}{
		{"the lease lapses", []string{"sto_2"}, func(s *hosttest.Site, a, b *hosttest.Member, id string) {
			b.Cut.Store(true)
			a.Until("the lease has ended", func() bool {
				cloudtest.Exec(s.T, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp() WHERE host = 2", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
				return len(a.Did(id, engine.OpLapsed)) == 1
			})
			b.Cut.Store(false)
		}},
		{"the story moves", []string{"sto_2", "sto_1"}, func(s *hosttest.Site, a, _ *hosttest.Member, id string) {
			hosttest.Must(s.T, a.Book.Move(id, "parked", "", "it waits", hosttest.Ann))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl, left := s.Leaving()
			a, b := fl.Hosts[0], fl.Hosts[1]
			for _, id := range c.ids {
				c.ends(s, a, b, id)
				a.Until("what "+id+" started has ended", func() bool { return hosttest.AllDead(left[id]) })
				if id == "sto_2" && slices.ContainsFunc(left["sto_1"], hosttest.Dead) {
					t.Error("a program of another step was ended")
				}
			}
		})
	}
}

func TestWorkGivenToAHostWhoseSignInWasJustRevokedLapsesAndIsDoneElsewhere(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.Hosts[0]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", func() bool { return a.Runs("sto_1") == "host 1" })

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
	a.Asked.Store(&asked)
	a.RaiseAt("sto_2")
	a.Until("the beat that gives the second to the other host is held", func() bool {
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
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") })

	starts, lapsed := a.Did("sto_2", engine.OpStarted), a.Did("sto_2", engine.OpLapsed)
	if starts[0].Worker != "host 2" || len(starts) < 2 || slices.ContainsFunc(starts[1:], func(s engine.Action) bool { return s.Worker != "host 1" }) {
		t.Errorf("the work was given out as %+v", starts)
	}
	if len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, "is no longer a machine of this factory") {
		t.Errorf("what lapsed is %+v", lapsed)
	}
	if got := hosttest.Read(t, fl.Folder, "sto_2"); got != "start\n" {
		t.Errorf("the step was run as %q", got)
	}
}

func TestAStoryPutOnHoldWhileItsWorktreeIsMadeLeavesItsMachineFreeForAnother(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", func() bool { return a.Runs("sto_1") == "host 1" })
	halted, goOn := b.Halts()
	a.RaiseAt("sto_2")
	a.Until("the second machine makes the worktree of the second", halted)
	entry := filepath.Join(b.Child, ".git", "worktrees", "sto_2")
	hosttest.Write(t, filepath.Join(entry, "commondir"), "")
	hosttest.Must(t, a.Hold("sto_2", "", time.Time{}, "it has to wait", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}))
	b.Says("the worktree of sto_2 in repository child at " + b.Child + " was half made since ")
	if factory.Exists(entry) || factory.Exists(b.WorkDir("sto_2")) {
		t.Error("a half-made worktree is left")
	}
	goOn()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_3"), "")
	a.RaiseAt("sto_3")
	a.Until("the third ends", func() bool { return a.Ended("sto_3") })
	starts := slices.DeleteFunc(a.Did("sto_3", engine.OpStarted), func(s engine.Action) bool { return s.Step != "first" })
	if len(starts) != 1 || starts[0].Worker != "host 2" {
		t.Errorf("the third was started as %+v", starts)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the first ends", func() bool { return a.Ended("sto_1") })
}

func TestTheNextPrimeGoesOnWithTheLeasesThatRunAndWithTheCommitsOfTheOthers(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(3, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b, c := fl.Hosts[0], fl.Hosts[1], fl.Hosts[2]
	fl.Ready()
	ids := []string{"sto_1", "sto_2", "sto_3"}
	for _, id := range ids {
		a.RaiseAt(id)
		a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
	}
	if a.Runs("sto_1") != "host 1" || a.Runs("sto_2") != "host 2" || a.Runs("sto_3") != "host 3" {
		t.Fatalf("AC1: the work is with %s, %s and %s", a.Runs("sto_1"), a.Runs("sto_2"), a.Runs("sto_3"))
	}
	a.Until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.Stop()
	var prime *hosttest.Member
	b.Until("another is prime", func() bool {
		for _, m := range []*hosttest.Member{b, c} {
			if strings.Contains(m.Said.String(), "this machine is prime under number") {
				prime = m
			}
		}
		return prime != nil
	})
	for _, id := range ids {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	for i, id := range ids {
		prime.Until(id+" ends", func() bool { return prime.Ended(id) })
		first := 0
		for _, step := range prime.Did(id, engine.OpStarted) {
			if step.Step == "first" {
				first++
			}
		}
		if want := []int{2, 1, 1}[i]; first != want {
			t.Errorf("AC6: the first step of %s was begun %d times and not %d", id, first, want)
		}
		it, err := prime.Item(id)
		hosttest.Must(t, err)
		if got := hosttest.Git(t, prime.Child, "show", it.Revision.ID+":made-"+id); got != id {
			t.Errorf("AC4: the prime holds %q of %s", got, id)
		}
	}
}

func TestAWorktreeThatIsBehindFollowsTheLedgerAndWorkDoneHereCounts(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	commit := func(name string) string {
		hosttest.Write(t, filepath.Join(p.Dir, name), "x\n")
		hosttest.Git(t, p.Dir, "add", "--all")
		hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", name)
		return hosttest.Git(t, p.Dir, "rev-parse", "HEAD")
	}
	old := w.RevisionOf("sto_1")
	hosttest.Must(t, w.Book.Revise("sto_1", old, hosttest.Ann))
	w.RevisionOf("sto_1")
	here := commit("here")
	if r := w.RevisionOf("sto_1"); r.ID != here || r.Base != old.ID {
		t.Fatalf("what is done here does not count: %+v", r)
	}
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	w.RevisionOf("sto_1")
	there := commit("there")
	hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", here)
	hosttest.Write(t, filepath.Join(p.Dir, "left"), "x\n")
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: there, Base: old.ID}, hosttest.Ann))
	if r := w.RevisionOf("sto_1"); r.ID != there || !factory.Exists(filepath.Join(p.Dir, "there")) || factory.Exists(filepath.Join(p.Dir, "left")) {
		t.Errorf("a worktree that is behind is taken for new work: %+v, and the ledger is at %s", r, there)
	}
}

func TestWhatAHostHasIsLookedAtAgainWhenItWasFoundWantingAndForgottenWhenItFails(t *testing.T) {
	a := factory.Able{Found: map[string]factory.Found{}, Items: 1}
	looks := 0
	look := func(err error) func() error { return func() error { looks++; return err } }
	a.Learn("one", time.Hour, 0, look(fmt.Errorf("no")))
	if o := a.Offer(nil); o.Lacks["one"] != "no" || len(o.Has) != 0 {
		t.Errorf("%+v", o)
	}
	a.Learn("one", time.Hour, 0, look(nil))
	a.Learn("one", time.Hour, 0, look(nil))
	if o := a.Offer(nil); looks != 2 || !slices.Equal(o.Has, []string{"one"}) || len(o.Lacks) != 0 {
		t.Errorf("after %d looks %+v", looks, o)
	}
	a.Forget("one")
	if o := a.Offer(nil); len(o.Has) != 0 {
		t.Errorf("an old answer is given: %+v", o)
	}
	a.Learn("one", time.Hour, 0, func() error {
		a.Fails("one", fmt.Errorf("gone since"))
		return nil
	})
	if o := a.Offer(nil); o.Lacks["one"] != "gone since" {
		t.Errorf("a look that began before the failure counts: %+v", o)
	}
	hosttest.Ages(&a, "one")
	a.Learn("one", time.Hour, 0, look(nil))
	if o := a.Offer(nil); !slices.Equal(o.Has, []string{"one"}) || len(o.Lacks) != 0 {
		t.Errorf("the next look does not count: %+v", o)
	}
}

func TestAnAgentAtItsLimitHandsOverToItsFallbackOnAnotherHostAndEachHostSaysWhatWaits(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		for _, name := range []string{"coder", "alone"} {
			hosttest.RunsAs(t, "at-its-limit-"+name, `case $(cat) in *sto_2*) echo half > half ;; esac
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'
exit 1
`)
		}
		s := hosttest.MemorySite(t)
		agent := func(name, family, more string) string {
			return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = \"at-its-limit-%s\"\nfamily = \"%s\"\nlimit = \"1m\"\nagain = \"1h\"\n%s", name, name, family, more)
		}
		flow := func(name, does string) string {
			return fmt.Sprintf("name = %q\nstart = \"first\"\n[steps.first]\n%s\npass = \"last\"\n[steps.last]\nend = true\n", name, does)
		}
		fl := s.Fleet(2, "", map[string]string{
			"small.toml": flow("small", "command = \"hold\""), "rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n",
			"spared.toml": flow("spared", "agent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]"), "alone.toml": flow("alone", "agent = \"alone\"\nskill = \"do\""),
			"../skills/do.md": "Do it.\n", "../agents.toml": agent("coder", "one", "fallback = \"spare\"\n") + agent("spare", "two", "") + agent("alone", "one", ""),
		}, map[string]string{"hold": hosttest.Hold})
		a, b := fl.Hosts[0], fl.Hosts[1]
		fl.Ready()
		a.RaiseAt("sto_1")
		a.Until("the prime works on the first", a.Started("sto_1"))
		hosttest.Must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "spared"}, hosttest.Ann))
		a.Until("the second ends", func() bool { return a.Ended("sto_2") })
		starts := a.Did("sto_2", engine.OpStarted)
		if len(starts) != 2 || starts[0].Agent != "coder" || starts[1].Agent != "spare" || starts[0].Worker != "host 2" || starts[1].Worker != "host 2" {
			t.Errorf("AC1: %+v", starts)
		}
		it, err := a.Item("sto_2")
		hosttest.Must(t, err)
		if got := hosttest.Git(t, a.Child, "show", it.Revision.ID+":half"); got != "half" || !slices.Contains(it.Families, "one") {
			t.Errorf("AC2: what was done before the limit is %q, by %v", got, it.Families)
		}
		hosttest.Must(t, a.Book.Create("sto_3", engine.Created{Title: "three", Repository: "child", Workflow: "alone"}, hosttest.Ann))
		a.Waits("sto_3", "agent alone is at its limit until ")
		b.Waits("sto_3", "agent alone is at its limit until ")
		hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
		a.Until("the first ends", func() bool { return a.Ended("sto_1") })
	})
}

func TestThePrimeGivesItselfNoStepBeforeItKnowsThatItHasWhatTheStepNeeds(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
		"small.toml": strings.Replace(hosttest.TwoSteps, "command = \"hold\"", "command = \"small\"\nsecrets = [\"ONE\"]", 1), "rules.toml": hosttest.Seen,
	}, map[string]string{"one": "while [ ! -e ../open ]; do sleep 0.1; done\necho a-value-of-one-4712\n", "look": "true\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Waits("sto_1", "m1: it has not said that it has secret ONE", "m2: it has not said that it has secret ONE")
	hosttest.Write(t, filepath.Join(filepath.Dir(b.Root), "open"), "")
	a.Until("the first step is given out", func() bool { return len(a.Did("sto_1", engine.OpStarted)) != 0 })
	if first := a.Did("sto_1", engine.OpStarted)[0]; first.Worker != "host 2" {
		t.Errorf("AC5: the step was given to %q, which does not know that it has the secret", first.Worker)
	}
	a.Until("the story ends", func() bool { return a.Ended("sto_1") })
	hosttest.Write(t, filepath.Join(filepath.Dir(a.Root), "open"), "")
}

func TestTheOnlyHostThatJoinedIsNamedByWhatItDoes(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(1, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	a := fl.Hosts[0]
	a.RaiseAt("sto_1")
	a.Until("it works", a.Started("sto_1"))
	now, err := a.Status(t.Context())
	hosttest.Must(t, err)
	if len(now.Runs) != 1 || now.Runs[0].Host != now.Joined.Hosts[0].Name() {
		t.Errorf("AC7: %+v is done by %+v", now.Runs, now.Joined.Hosts)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the story ends", func() bool { return a.Ended("sto_1") })
}

func TestAnAnswerThatNobodyWaitsForIsDroppedWhileItsGateIsOpen(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{
		"small.toml": strings.NewReplacer("command = \"hold\"", "command = \"small\"", "[\"seen\"]", "[\"asked\"]").Replace(hosttest.TwoSteps),
		"rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\n" + hosttest.Seen,
	}, map[string]string{"look": "true\n", "send": "true\n", "reply": "[ -e $stage/answer ] || exit 75\n"})
	a := fl.Hosts[0]
	fl.Ready()
	a.RaiseAt("sto_1")
	open := func() []engine.Action {
		return a.Book.Begun(func(a engine.Action) bool { return a.Kind == engine.KindCheck })
	}
	a.Until("the gate waits for its answer", func() bool { return len(open()) == 1 })
	cloudtest.Exec(t, s.Owner, fmt.Sprintf(`INSERT INTO cloud.leases (factory, event, turn, host, until, result)
		SELECT factory, %d, %d, 2, clock_timestamp() + interval '1 hour', '{"Report":{"Verdict":"cannot"}}' FROM cloud.primes`, open()[0].Event(), factory.Checked))
	a.Until("the answer that an earlier prime asked for is gone", func() bool {
		return len(hosttest.Column(t, s.Owner, "SELECT result FROM cloud.leases WHERE host = 2")) == 0
	})
	if len(open()) != 1 {
		t.Error("AC6: the gate did not stay open")
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "answer"), "")
	a.Until("the story ends", func() bool { return a.Ended("sto_1") })
}

type ahead struct {
	*hosttest.Trial
	factory.Place
	old, now engine.Revision
}

func newAhead(t *testing.T) *ahead {
	t.Helper()
	w := hosttest.NewSmall(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "small.toml"), strings.NewReplacer("\"hold\"\n", "\"small\"\ngates = [\"seen\"]\n").Replace(hosttest.TwoSteps))
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), strings.Replace(hosttest.Seen, "\"look\"", "\"small\"", 1))
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "A gate")
	w.ApplyNow()
	w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
	h := &ahead{Trial: w, Place: w.Story("sto_1", "child")}
	h.old = w.RevisionOf("sto_1")
	hosttest.Must(t, w.Book.Revise("sto_1", h.old, hosttest.Ann))
	w.RevisionOf("sto_1")
	w.Commit(h.Place, "recorded")
	h.now = w.RevisionOf("sto_1")
	hosttest.Must(t, w.Book.Revise("sto_1", h.now, hosttest.Ann))
	return h
}

func (h *ahead) begin(who string) engine.Action {
	h.T.Helper()
	due, err := h.Book.Due()
	hosttest.Must(h.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })
	if i < 0 {
		h.T.Fatal("nothing is due")
	}
	hosttest.Must(h.T, h.Book.Do(due[i], factory.Satelle, who))
	return due[i]
}

func (h *ahead) stopped(who string) {
	h.T.Helper()
	h.begin(who)
	hosttest.Must(h.T, h.Book.Lapse("sto_1", who, "stopped", factory.Satelle))
}

func (h *ahead) finished(who string) {
	h.T.Helper()
	r := h.begin(who).Answer(engine.Passed, "")
	r.After = &h.now
	hosttest.Must(h.T, h.Book.Finish(r, factory.Satelle))
}

func (h *ahead) again() {
	h.T.Helper()
	hosttest.Must(h.T, h.Close())
	hosts := h.Role.Known()
	f, err := host.Open(h.Root)
	hosttest.Must(h.T, err)
	f.Role.Know(hosts)
	h.Factory = f
}

func (h *ahead) head() string { return hosttest.Git(h.T, h.Dir, "rev-parse", "HEAD") }

func TestAWorktreeIsResetOnlyWhenItIsNotAheadOrAnotherHostWorkedSince(t *testing.T) {
	testutil.Beside(t)
	for what, c := range map[string]struct {
		do    func(h *ahead) string
		stays bool
	}{
		"ahead of a revision that it was not seen at": {func(h *ahead) string {
			h.stopped("host 1")
			return h.Commit(h.Place, "last")
		}, true},
		"ahead, and another host finished since": {func(h *ahead) string {
			h.RevisionOf("sto_1")
			h.stopped("host 1")
			last := h.Commit(h.Place, "last")
			h.finished("host 2")
			return last
		}, false},
		"ahead, and another host finished since, and a gate was started here": {func(h *ahead) string {
			h.RevisionOf("sto_1")
			h.stopped("host 1")
			last := h.Commit(h.Place, "last")
			h.finished("host 2")
			if a := h.begin("host 1"); a.Gate != "seen" {
				h.T.Fatalf("%+v was started", a)
			}
			return last
		}, false},
		"ahead by what was done after another host finished": {func(h *ahead) string {
			h.RevisionOf("sto_1")
			h.finished("host 2")
			h.RevisionOf("sto_1")
			return h.Commit(h.Place, "last")
		}, true},
		"on another line": {func(h *ahead) string {
			hosttest.Git(h.T, h.Dir, "reset", "--quiet", "--hard", h.old.ID)
			return h.Commit(h.Place, "last")
		}, false},
	} {
		for _, reopened := range []bool{false, true} {
			for _, given := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, reopened %v, given %v", what, reopened, given), func(t *testing.T) {
					testutil.Beside(t)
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
						hosttest.Must(t, h.Bring(t.Context(), h.Place, engine.Action{Item: "sto_1", Revision: h.now}))
					} else if got := h.RevisionOf("sto_1").ID; got != want {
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
	testutil.Beside(t)
	for _, kind := range []engine.Kind{engine.KindCommand, engine.KindAsk, engine.KindCheck, engine.KindCold} {
		t.Run(string(kind), func(t *testing.T) {
			testutil.Beside(t)
			h := newAhead(t)
			bare := filepath.Join(t.TempDir(), "child.git")
			hosttest.Git(t, h.Child, "clone", "--quiet", "--bare", h.Child, bare)
			hosttest.Git(t, h.Child, "remote", "add", "origin", bare)
			ran := 0
			h.Runners = map[engine.Kind]engine.Runner{kind: h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
				ran++
				return engine.Report{Verdict: engine.Passed}, nil
			})}
			h.stopped("host 1")
			last := h.Commit(h.Place, "last")
			a := engine.Action{Item: "sto_1", Kind: kind, Gate: "seen", Revision: h.now, Session: "none"}
			p := h.CarryOut(t.Context(), a)
			if ran != 0 || p.Lost != "" || p.Now == nil || p.Now.ID != last || !p.Barred || p.Report.Verdict != engine.Cannot || h.head() != last {
				t.Fatalf("the gate ran %d times, the worktree is at %s, and %+v came back", ran, h.head(), p)
			}
			if got := hosttest.Git(t, bare, "rev-parse", factory.Shared("sto_1", last)); got != last {
				t.Errorf("the git remote has %s", got)
			}
			hosttest.Must(t, h.Book.Revise("sto_1", *p.Now, hosttest.Ann))
			a.Revision = *p.Now
			if p := h.CarryOut(t.Context(), a); ran != 1 || p.Report.Verdict != engine.Passed {
				t.Errorf("the gate ran %d times on the revision of the ledger: %+v", ran, p)
			}
		})
	}
}

func TestAGateDoesNotRunWhenItsWorktreeIsMovedAsItBegins(t *testing.T) {
	testutil.Beside(t)
	for _, kind := range []engine.Kind{engine.KindCommand, engine.KindAsk, engine.KindCheck, engine.KindCold} {
		for _, earlier := range []bool{false, true} {
			name := "the ledger goes on"
			if earlier {
				name = "a gate of an earlier revision"
			}
			t.Run(string(kind)+", "+name, func(t *testing.T) {
				testutil.Beside(t)
				h := newAhead(t)
				h.Upstream("origin", "main")
				given := h.now
				if earlier {
					hosttest.Git(t, h.Dir, "reset", "--quiet", "--hard", h.old.ID)
					given = engine.Revision{ID: h.Commit(h.Place, "other"), Base: h.now.Base}
					hosttest.Must(t, h.Book.Revise("sto_1", given, hosttest.Ann))
				}
				ran, moved := 0, ""
				real := h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
					ran++
					return engine.Report{Verdict: engine.Passed}, nil
				})
				h.Runners = map[engine.Kind]engine.Runner{kind: hosttest.StoodIn(func(ctx context.Context, a engine.Action) engine.Report {
					if earlier {
						hosttest.Must(t, h.Bring(ctx, h.Place, engine.Action{Item: "sto_1", Revision: h.now}))
					} else {
						h.Commit(h.Place, "next")
						hosttest.Must(t, h.Book.Revise("sto_1", h.RevisionOf("sto_1"), hosttest.Ann))
					}
					moved = h.head()
					return real.Run(ctx, a)
				})}
				p := h.CarryOut(t.Context(), engine.Action{Item: "sto_1", Kind: kind, Gate: "seen", Revision: given, Session: "none"})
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
	testutil.Beside(t)
	for name, c := range map[string]struct {
		held   string
		landed bool
	}{
		"the commit is shared":  {"refs/satelle/got/sto_1", false},
		"the commit has landed": {"refs/satelle/landed/sto_1", true},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			const gates = 4
			h := newAhead(t)
			bare := h.Upstream("origin", "main")
			main := hosttest.Git(t, bare, "rev-parse", "main")
			commit := hosttest.Lands(t, bare, "main", "elsewhere")
			if !c.landed {
				hosttest.Git(t, bare, "update-ref", factory.Shared("sto_1", commit), commit)
				hosttest.Git(t, bare, "update-ref", "refs/heads/main", main)
			}
			if h.Place.Commit(t.Context(), commit) != "" {
				t.Fatal("the commit is there before it is fetched")
			}
			hosttest.Must(t, h.Book.Revise("sto_1", engine.Revision{ID: commit, Base: main}, hosttest.Ann))
			ran := make(chan string, gates)
			h.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
				if !factory.Exists(filepath.Join(h.Dir, "elsewhere")) {
					t.Error("the file of the commit is not in the worktree")
				}
				ran <- h.Place.Commit(t.Context(), "HEAD")
				return engine.Report{Verdict: engine.Passed}, nil
			})}
			hosttest.HoldsRefs(t, h.Child, "update "+c.held+" "+main)
			var all sync.WaitGroup
			for range gates {
				all.Go(func() {
					p := h.CarryOut(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Gate: "seen", Revision: engine.Revision{ID: commit}})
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
	testutil.Beside(t)
	h := newAhead(t)
	h.RevisionOf("sto_1")
	h.stopped("host 1")
	found, _ := h.Turns.LoadOrStore("sto_1", &work.Turn{})
	held := found.(*work.Turn)
	held.Work.Lock()
	h.finished("host 2")
	if got := h.RevisionOf("sto_1").ID; got != h.now.ID {
		t.Fatalf("the revision is %s", got)
	}
	late := h.Commit(h.Place, "late")
	held.Work.Unlock()
	if got := h.RevisionOf("sto_1").ID; got != h.now.ID {
		t.Errorf("the late commit %s counts: the revision is %s", late, got)
	}
	if got := hosttest.Git(t, h.Child, "for-each-ref", "--format=%(objectname)", "refs/satelle/left/sto_1/"); got != late {
		t.Errorf("%q is kept and not the late commit %s", got, late)
	}
}

func TestWorkGivenToAHostThatStandsByIsKeptWhenItsMarkIsOld(t *testing.T) {
	testutil.Beside(t)
	h := newAhead(t)
	h.stopped("host 1")
	last := h.Commit(h.Place, "last")
	h.again()
	h.Role.Set(true, true, 1, time.Now().Add(time.Hour))
	a := h.begin("host 1")
	hosttest.Must(t, h.Bring(t.Context(), h.Place, a))
	if got := h.head(); got != last {
		t.Errorf("the work goes on from %s and not from %s", got, last)
	}
}

func TestAHostThatStandsByIsStoppedInAStepAndItsWorkReachesThePrime(t *testing.T) {
	testutil.Beside(t)
	hosttest.RunsAs(t, "stopped-in-a-step", `case $(cat) in
*sto_2*)
	if [ ! -e half ]; then
		echo half > half
		exec sleep 300
	fi
	echo more > more ;;
esac
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{
		"small.toml":      "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"work.toml":       "name = \"work\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"rules.toml":      hosttest.Seen,
		"../skills/do.md": "Do it.\n",
		"../agents.toml":  "[agents.coder]\nprogram = \"claude\"\nmodel = \"stopped-in-a-step\"\nfamily = \"one\"\nlimit = \"5m\"\n",
	}, map[string]string{"hold": hosttest.Hold, "look": "test -e half\ntest -e more\necho $SATELLE_REVISION >> $stage/judged\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	hosttest.Must(t, a.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "work"}, hosttest.Ann))
	b.Until("the other host has changed the files", func() bool { return factory.Exists(filepath.Join(b.WorkDir("sto_2"), "half")) })
	b.Stop()
	kept := hosttest.Git(t, b.Child, "rev-parse", "refs/heads/satelle/sto_2")
	if got := hosttest.Git(t, b.Child, "show", kept+":half"); got != "half" {
		t.Fatalf("the stopped step left %q", got)
	}
	hosttest.Must(t, b.Close())
	f, err := host.Open(b.Root)
	hosttest.Must(t, err)
	b.Factory = f
	b.ServeNow()
	a.Until("the second ends", func() bool { return a.Ended("sto_2") })
	it, err := a.Item("sto_2")
	hosttest.Must(t, err)
	hosttest.Git(t, a.Child, "merge-base", "--is-ancestor", kept, it.Revision.ID)
	if got := hosttest.Git(t, a.Child, "show", it.Revision.ID+":half", it.Revision.ID+":more"); got != "half\nmore" {
		t.Errorf("the last commit holds %q", got)
	}
	if got := strings.TrimSpace(hosttest.Read(t, fl.Folder, "judged")); got != it.Revision.ID {
		t.Errorf("the gate judged %q, and the ledger names %s", got, it.Revision.ID)
	}
	for _, step := range a.Did("sto_2", engine.OpStarted) {
		if step.Gate == "" && step.Worker != "host 2" {
			t.Errorf("the step was given to %s", step.Worker)
		}
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the first ends", func() bool { return a.Ended("sto_1") })
}

func TestWorkOfAStoppedAgentReachesTheNextPrimeFromAMachineThatIsNotPrime(t *testing.T) {
	bin := t.TempDir()
	hosttest.Write(t, filepath.Join(bin, "claude"), `#!/bin/sh
cat > /dev/null
[ -e half ] || echo half > half
echo $$ >> ../pids
[ ! -e ../asleep ] || exec sleep 300
echo more > more
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	orchestrator := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}
	for name, restarts := range map[string]bool{"it goes on running": false, "it is started again": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.Works, "../skills/do.md": "Do it.\n", "../agents.toml": hosttest.Coder}, nil)
			a, b := fl.Hosts[0], fl.Hosts[1]
			fl.Ready()
			b.Stop()
			serveAgain := func(m *hosttest.Member) {
				m.Stop()
				hosttest.Must(t, m.Close())
				f, err := host.Open(m.Root)
				hosttest.Must(t, err)
				m.Factory = f
				m.ServeNow()
			}
			hosttest.Write(t, a.Runtime("work", "asleep"), "")
			refuses := filepath.Join(fl.Bare, "hooks", "pre-receive")
			hosttest.Write(t, refuses, "#!/bin/sh\nexit 1\n")
			hosttest.Must(t, os.Chmod(refuses, 0o755))
			a.RaiseAt("sto_1")
			half := filepath.Join(a.WorkDir("sto_1"), "half")
			a.Until("the agent has changed the files", func() bool { return factory.Exists(half) })
			serveAgain(a)
			var kept string
			a.Until("the ledger names the commit that was kept", func() bool {
				it, err := a.Item("sto_1")
				hosttest.Must(t, err)
				kept = it.Revision.ID
				return kept != "" && (factory.Tree{Dir: a.Child}).Ref(t.Context(), kept+":half") != ""
			})
			var agents []int
			a.Until("the agent works again", func() bool {
				agents = hosttest.PidsIn(t, a.Runtime("work", "pids"))
				return len(agents) == 2
			})
			stopped := func() {
				t.Helper()
				a.Until("the agent is stopped", func() bool { return hosttest.AllDead(agents) })
			}
			if !restarts {
				hosttest.Must(t, a.Hold("sto_1", "", time.Time{}, "it has to wait", orchestrator))
				stopped()
			}
			b.ServeNow()
			b.Says("stands by for work")
			hosttest.Must(t, a.HandBack(t.Context()))
			b.Until("it is prime", func() bool { _, may := b.Role.May(); return may })
			a.Until("it is not prime", func() bool { _, may := a.Role.May(); return !may })
			if restarts {
				if b.Runs("sto_1") == "" || hosttest.AllDead(agents) {
					t.Fatal("the agent ended before it was stopped")
				}
				serveAgain(a)
				stopped()
			} else {
				hosttest.Must(t, b.Unhold("sto_1", "", orchestrator))
			}
			b.Lists("sto_1", func(s work.Status) []factory.Line {
				a.Share.Hurry.Store(true)
				b.Share.Hurry.Store(true)
				return s.Waits
			}, kept, "which this machine does not hold")
			if got := hosttest.Git(t, fl.Bare, "for-each-ref", factory.Shared("sto_1", kept)); got != "" {
				t.Fatalf("the git remote has %s", got)
			}
			hosttest.Must(t, os.Remove(refuses))
			b.Until("the story ends", func() bool {
				a.Factory.Paused.Clear()
				b.Factory.Paused.Clear()
				return b.Ended("sto_1")
			})
			it, err := b.Item("sto_1")
			hosttest.Must(t, err)
			hosttest.Git(t, b.Child, "merge-base", "--is-ancestor", kept, it.Revision.ID)
			if got := hosttest.Git(t, b.Child, "show", it.Revision.ID+":half", it.Revision.ID+":more"); got != "half\nmore" {
				t.Errorf("the last commit holds %q", got)
			}
			begun := b.Did("sto_1", engine.OpStarted)
			if last := begun[len(begun)-1].Worker; last != "host 2" {
				t.Errorf("the work was ended by %s", last)
			}
		})
	}
}

func TestASavedCommitIsPushedAgainUntilTheRemoteHasItOrTheLedgerNamesAnother(t *testing.T) {
	testutil.Beside(t)
	inPlace := func(do func()) { do() }
	begin := func(t *testing.T) (h *ahead, bare string, said *cloudtest.Log, tell func(string)) {
		h = newAhead(t)
		bare = h.Upstream("origin", "main")
		h.Role.Set(true, true, 1, time.Time{})
		said = &cloudtest.Log{}
		return h, bare, said, func(s string) { said.Write([]byte(s + "\n")) }
	}
	missing := func(h *ahead) []string { return h.OfferWith(h.T.Context(), nil).Said().Missing }
	at := func(h *ahead, bare string) string {
		return hosttest.Git(h.T, bare, "for-each-ref", "--format=%(objectname)", "refs/heads/satelle/*.*")
	}
	refuse := func(h *ahead) {
		hosttest.Git(h.T, h.Child, "remote", "set-url", "--push", "origin", filepath.Join(h.T.TempDir(), "away.git"))
	}
	t.Run("the push is refused", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, said, tell := begin(t)
		refuse(h)
		h.ShareWork(t.Context(), tell, inPlace)
		until, ok := h.Factory.Paused.Load(factory.Shared("sto_1", h.now.ID))
		if !ok || time.Until(until.(time.Time)) > time.Minute || !slices.Equal(missing(h), []string{"sto_1"}) || !strings.Contains(said.String(), "is not shared with the git remote") {
			t.Fatalf("the next try is at %v, %v is missing, and it says %q", until, missing(h), said.String())
		}
		hosttest.Git(t, h.Child, "remote", "set-url", "--push", "origin", bare)
		h.Factory.Paused.Clear()
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != h.now.ID || len(missing(h)) != 0 {
			t.Errorf("the git remote has %q, and %v is missing", got, missing(h))
		}
	})
	t.Run("a push hangs", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, said, tell := begin(t)
		dir := t.TempDir()
		hangs, opens, slow := filepath.Join(dir, "hangs"), filepath.Join(dir, "opens"), filepath.Join(dir, "slow")
		hosttest.Write(t, slow, "#!/bin/sh\nmkdir "+hangs+" 2> /dev/null || exec git-receive-pack \"$@\"\nwhile [ ! -e "+opens+" ]; do sleep 0.1; done\nexit 1\n")
		hosttest.Must(t, os.Chmod(slow, 0o755))
		hosttest.Git(t, h.Child, "config", "remote.origin.receivepack", slow)
		var first sync.WaitGroup
		h.ShareWork(t.Context(), tell, first.Go)
		testutil.Until(t, 20*time.Millisecond, "the first push hangs", func() bool { return factory.Exists(hangs) }, said.String)
		h.Factory.Paused.Clear()
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != h.now.ID {
			t.Errorf("while one push hangs the git remote has %q", got)
		}
		hosttest.Write(t, opens, "")
		first.Wait()
		if len(missing(h)) != 0 || said.String() != "" {
			t.Errorf("after the commit was pushed %v is missing, and it says %q", missing(h), said.String())
		}
	})
	t.Run("the ledger names another", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, _, tell := begin(t)
		refuse(h)
		h.ShareWork(t.Context(), tell, inPlace)
		h.Commit(h.Place, "next")
		next := h.RevisionOf("sto_1")
		hosttest.Must(t, h.Book.Revise("sto_1", next, hosttest.Ann))
		hosttest.Git(t, h.Child, "remote", "set-url", "--push", "origin", bare)
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != next.ID || len(missing(h)) != 0 {
			t.Errorf("the git remote has %q and not %s, and %v is missing", got, next.ID, missing(h))
		}
	})
	t.Run("another machine holds the commit", func(t *testing.T) {
		testutil.Beside(t)
		h, bare, said, tell := begin(t)
		there := hosttest.Lands(t, bare, "main", "there")
		hosttest.Git(t, bare, "update-ref", factory.Shared("sto_1", there), there)
		hosttest.Must(t, h.Book.Revise("sto_1", engine.Revision{ID: there, Base: h.old.ID}, hosttest.Ann))
		h.ShareWork(t.Context(), tell, inPlace)
		if got := at(h, bare); got != there || h.Repository.Tree().Commit(t.Context(), there) != "" || len(missing(h)) != 0 || said.String() != "" {
			t.Errorf("the git remote has %q, %v is missing, and it says %q", got, missing(h), said.String())
		}
	})
}

func TestThePrimeGivesAnItemToTheMachineWithTheMostRoom(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.Edit(factory.MachinesFile, "max_stories = 2", "max_stories = 3")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Three items")
	w.ApplyNow()
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	w.Able.Items = 3
	for _, need := range has {
		w.HoldsAll(need)
	}
	numbers := func(two, three int) {
		hosts := []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}}
		for i, n := range []int{two, three} {
			text, err := hosttest.OfferText(factory.Offer{Items: n, Has: has})
			hosttest.Must(t, err)
			hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: "attic", Serves: true, Offer: text})
		}
		w.Role.Know(hosts)
	}
	goes := func(id, want string) {
		t.Helper()
		if who, why, _ := w.Assign(t.Context(), engine.Action{Item: id, Step: "first"}); who != want {
			t.Errorf("%s goes to %q and not to %s: %s", id, who, want, why)
		}
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	numbers(4, 5)
	goes("sto_1", "host 3")
	w.Begin("sto_1", "host 3")
	w.Begin("sto_2", "host 3")
	goes("sto_3", "host 2")
	numbers(3, 5)
	goes("sto_3", "host 1")
	numbers(9, 5)
	goes("sto_3", "host 2")
	goes("sto_1", "host 3")
}

func TestAMachineWhoseCheckHasFailedIsGivenNoStepAndNoGate(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	w.Able.Parts = []string{factory.RemoteOf("factory")}
	w.Able.Found[factory.RemoteOf("factory")] = factory.Found{Fault: "the remote origin takes no push"}
	failed := &cloud.Check{State: cloud.CheckFailed, Parts: []cloud.Part{{Name: factory.RemoteOf("factory"), Why: "the remote origin takes no push"}}}
	text, err := hosttest.OfferText(factory.Offer{Items: 9, Has: []string{factory.RepositoryOf("child"), factory.RemoteOf("child"), factory.AgentOf("writer")}, Check: failed})
	hosttest.Must(t, err)
	w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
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
		if who, why, _ := w.Assign(t.Context(), a); who != "" || !strings.HasPrefix(why, factory.Nobody) || strings.Count(why, "its machine check has not passed: "+factory.RemoteOf("factory")+": the remote origin takes no push") != 2 {
			t.Errorf("%s is given to %q: %s", name, who, why)
		}
	}
}

func TestAMachineThatTakesNothingNewIsGivenNoStepAndNoGate(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.WithAgents(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 9\n[machines.nut]\nalias = \"n\"\n[machines.attic]\nalias = \"a\"\n"})
	w.Able.Items = 9
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	writer := factory.AgentOf("writer")
	w.HoldsAll(writer)
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 20, Type: engine.Dedicated, Has: []string{writer}}})
	w.Begin("sto_2", "host 2")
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
			w.GoesAs(when+" "+what, a, want, "")
		}
	}
	all("before", "host 2")
	w.Sets("attic", "max_stories=0")
	all("with nothing new on the other machine", "host 1")
	w.GoesAs("a look for an answer", look, "host 1", "")
	w.Sets("nut", "max_stories=0")
	works["a look for an answer"] = look
	for what, a := range works {
		if who, why, full := w.Assign(t.Context(), a); who != "" || len(full) != 0 || why != "m1: "+share.NothingNew+"; m2: "+share.NothingNew {
			t.Errorf("with nothing new on both %s goes to %q, %v are full: %s", what, who, full, why)
		}
	}
	w.Sets("attic", "max_stories=")
	all("after it was taken back", "host 2")
	w.GoesAs("a look for an answer after it was taken back", look, "host 2", "")
}

func TestWorkEndsOnAMachineThatTakesNothingNewAndGoesOnElsewhere(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 2
	fl := s.Fleet(2, "", map[string]string{"small.toml": strings.Replace(hosttest.TwoSteps, "command = \"hold\"", "command = \"hold\"\ngates = [\"seen\"]", 1), "rules.toml": hosttest.Seen}, map[string]string{
		"hold": strings.Replace(hosttest.Hold, "[ ! -e $stage/open-$SATELLE_ITEM ]", "[ ! -e $stage/open-$SATELLE_ITEM ] && [ ! -e $stage/step-$SATELLE_ITEM ]", 1),
		"look": "echo start >> $stage/gate-$SATELLE_ITEM\nwhile [ ! -e $stage/open-$SATELLE_ITEM ]; do sleep 0.1; done\ntest -e made-$SATELLE_ITEM\n"})
	a := fl.Hosts[0]
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET machine = 'attic' WHERE id = 2")
	a.Until("the second machine has its own name and takes two", func() bool {
		return slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool {
			o, _ := factory.Offered(h)
			return h.ID == 2 && h.Machine == "attic" && o.Items == 2
		})
	})
	fl.Ready()
	at := func(who string) (ids []string) {
		for i := range 8 {
			if id := fmt.Sprintf("sto_%d", i+1); a.Runs(id) == who {
				ids = append(ids, id)
			}
		}
		return ids
	}
	for i := range 4 {
		a.RaiseAt(fmt.Sprintf("sto_%d", i+1))
	}
	a.Until("both work on two", func() bool { return len(at("host 1")) == 2 && len(at("host 2")) == 2 })
	first, theirs := at("host 1"), at("host 2")
	atGate, atStep := theirs[0], theirs[1]
	hosttest.Write(t, filepath.Join(fl.Folder, "step-"+atGate), "")
	a.Until("a gate runs on the second machine beside a step", func() bool {
		return factory.Exists(filepath.Join(fl.Folder, "gate-"+atGate)) && slices.Equal(at("host 2"), theirs)
	})

	a.Sets("attic", "max_stories=0")
	a.RaiseAt("sto_5")
	a.Lists("sto_5", func(s work.Status) []factory.Line { return slices.Concat(s.Places, s.Waits) }, share.NothingNew)
	hosttest.Write(t, filepath.Join(fl.Folder, "open-"+first[0]), "")
	a.Until("the next goes to the first machine", func() bool { return a.Runs("sto_5") == "host 1" })
	if got := at("host 2"); !slices.Equal(got, theirs) {
		t.Errorf("it works on %v, and no longer on %v", got, theirs)
	}
	fl.OpenItem(slices.Concat(theirs, first, []string{"sto_5"})...)
	for id, want := range map[string][]string{
		atGate: {"first on host 2", "first seen on host 2", "second on host 1"},
		atStep: {"first on host 2", "first seen on host 1", "second on host 1"},
	} {
		var on []string
		for _, step := range a.Did(id, engine.OpStarted) {
			on = append(on, strings.TrimSpace(step.Step+" "+step.Gate)+" on "+step.Worker)
		}
		if !slices.Equal(on, want) {
			t.Errorf("%s was worked on as %q, and not %q", id, on, want)
		}
		if lapsed := a.Did(id, engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("the work of %s was cut off: %+v", id, lapsed)
		}
	}

	a.Sets("attic", "max_stories=")
	again := []string{"sto_6", "sto_7", "sto_8"}
	for _, id := range again {
		a.RaiseAt(id)
	}
	a.Until("a new story begins on the second machine", func() bool { return len(at("host 2")) != 0 })
	fl.OpenItem(again...)
}

func TestTheNumberThatIsOfferedFollowsTheLoadWithoutAnotherLook(t *testing.T) {
	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	w.Stories(3)
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Three items")
	w.ApplyNow()
	hosttest.Must(t, w.Learn(t.Context()))
	for _, need := range []string{factory.RepositoryOf("child"), factory.RemoteOf("child")} {
		w.HoldsAll(need)
	}
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "Two", Repository: "child"}, hosttest.Ann))
	start := time.Now()
	for i, want := range []int{3, 3, 3, 3, 3, 2, 2, 2, 2, 2, 1} {
		hosttest.Stat(t, 100*i, 0)
		hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
		sent := w.Offer(t.Context())
		o, ok := factory.Offered(cloud.Host{Offer: sent})
		if !ok || o.Items != want || i != 0 && o.Load.Number != want {
			t.Fatalf("after %d readings the offer is %s, and the number is %d", i+1, offertest.Text(sent), want)
		}
	}
	this := cloud.Host{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: w.Offer(t.Context())}
	next := engine.Action{Item: "sto_2", Step: "first"}
	two, err := hosttest.OfferText(factory.Offer{Items: 2, Has: []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}})
	hosttest.Must(t, err)
	w.Role.Know([]cloud.Host{this, {ID: 3, Machine: "shed", Serves: true, Offer: two}})
	if who, why, _ := w.Assign(t.Context(), next); who != "host 3" {
		t.Errorf("the prime has one place and gives the item to %q: %s", who, why)
	}
	w.Role.Know([]cloud.Host{this, that})
	w.Begin("sto_1", "host 2")
	if why, full := w.Unfit(t.Context(), that, next, "child", w.Held()["host 2"]); why != "it works on 1 of 1 items" || full != share.Crowded {
		t.Errorf("a second item for a host whose number is 1: %q", why)
	}
}

func TestWorkFromAnotherPrimeWaitsForAPlaceOfTheMachine(t *testing.T) {
	file := filepath.Join(hosttest.OwnFolder(t), factory.OwnFile)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	fl.Ready()
	a, b := fl.Hosts[0], fl.Hosts[1]
	b.Stop()
	hosttest.Write(t, file, "items = 2\n")
	p := &factory.Places{}
	hosttest.Must(t, p.Joins([]string{b.Root, "other"}, time.Now()))
	holds := func(items ...string) {
		t.Helper()
		hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Busy: items, Own: 2, Most: 2} }, time.Now()))
	}
	holds()
	hosttest.Must(t, p.Says(b.Root, func() factory.AtHand { return factory.AtHand{Own: 1, Most: 1} }, time.Now()))
	for _, item := range []string{"one", "two"} {
		if began, err := p.Begins("other", item, time.Now(), func() (bool, error) { return true, nil }); !began || err != nil {
			t.Fatalf("the other factory does not get a place: %v", err)
		}
	}
	b.LentBy(p)
	b.ServeNow()
	const taken = "the places of this machine are taken: it has 2, this factory holds 0 and others hold 2"
	offers := func() factory.Offer { o, _ := factory.Offered(a.Role.Known()[1]); return o }
	a.Until("the offer says that the machine is full", func() bool {
		return a.Role.Known()[1].Serves && strings.HasPrefix(offers().Full, taken+"; another factory holds the place")
	})
	a.RaiseAt("sto_1")
	a.Until("the prime has its own work", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_1")) })
	a.RaiseAt("sto_2")
	a.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, taken)
	if who := a.Runs("sto_2"); who != "" {
		t.Fatalf("the item is given to %s", who)
	}

	var fell sync.Once
	asked := func(*http.Request) {
		if a.Runs("sto_2") == "host 2" {
			fell.Do(func() {
				hosttest.Write(t, file, "items = 1\n")
				if err := p.Measure(time.Now().Add(time.Minute)); err != nil {
					t.Error(err)
				}
			})
		}
	}
	a.Asked.Store(&asked)
	holds("one")
	waits := func() bool {
		b.Share.Mu.Lock()
		defer b.Share.Mu.Unlock()
		return len(b.Share.Tasks) == 1 && strings.Contains(p.May(b.Root, "sto_2", time.Now()), "it has 1, this factory holds 0 and others hold 1")
	}
	b.Until("the item is given and waits", waits)
	for range 3 {
		s.Silent(cloud.LeaseLife/2, 2)
		b.Until("the lease is renewed", func() bool {
			return hosttest.Column(t, s.Owner, "SELECT (until > now() + interval '15 seconds')::text FROM cloud.leases WHERE host = 2")[0] == "true"
		})
	}
	if !waits() || factory.Exists(filepath.Join(fl.Folder, "sto_2")) {
		t.Fatal("the item runs without a place")
	}
	holds()
	b.Until("the item runs", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_2")) })
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
		a.Until(id+" ends", func() bool { return a.Ended(id) })
	}
	fl.Begins("sto_2", 1)
	if n := a.Trial.Counts("sto_2"); n[engine.OpLapsed] != 0 {
		t.Errorf("the record of the item that waited is %v", n)
	}
}

func TestAnItemThatGaveItsPlaceToAnotherFactoryGoesOnWhereItWas(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 1\n")
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	flow := "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	fl := s.Fleet(2, "[parallel]\nlimit = 4\n", map[string]string{"small.toml": flow, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\necho look >> $stage/looks-$SATELLE_ITEM\n"})
	fl.Ready()
	a, b := fl.Hosts[0], fl.Hosts[1]
	b.Stop()
	p := &factory.Places{}
	hosttest.Must(t, p.Joins([]string{b.Root, "other"}, time.Now()))
	other := func(items ...string) {
		t.Helper()
		hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Busy: items, Own: 1, Most: 1} }, time.Now()))
	}
	other()
	b.LentBy(p)
	b.ServeNow()
	a.Until("the other machine serves", func() bool { return a.Role.Known()[1].Serves })
	a.RaiseAt("sto_1")
	a.Until("the prime has its own work", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_1")) })
	a.RaiseAt("sto_2")
	a.Until("the item runs on the other machine", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_2")) })
	b.Until("the other factory waits for a place", func() bool { return strings.Contains(p.May("other", "x", time.Now()), "others hold 1") })
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
	a.Until("the place went to the other factory", func() bool { return p.May("other", "x", time.Now()) == "" && len(a.Did("sto_2", engine.OpLeft)) == 1 })
	if began, err := p.Begins("other", "x", time.Now(), func() (bool, error) { return true, nil }); !began || err != nil {
		t.Fatalf("the other factory gets no place: %v", err)
	}
	a.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, "it has 1, this factory holds 0 and others hold 1")
	it, err := a.Item("sto_2")
	hosttest.Must(t, err)
	if left := a.Did("sto_2", engine.OpLeft); left[0].Cause != engine.CauseTurn || it.Work == nil || it.Work.Verdict != engine.Passed || len(it.Open) != 0 || factory.Exists(filepath.Join(fl.Folder, "looks-sto_2")) {
		t.Errorf("the item that waits is %+v, after %+v", it, left)
	}
	other()
	a.Until("the item ends", func() bool { return a.Ended("sto_2") })
	fl.Begins("sto_2", 1)
	if looks := strings.Count(hosttest.Read(t, fl.Folder, "looks-sto_2"), "look"); looks != 1 || a.Trial.Counts("sto_2")[engine.OpLapsed] != 0 {
		t.Errorf("its gate ran %d times, and its record is %v", looks, a.Trial.Counts("sto_2"))
	}
	fl.OpenItem("sto_1")
}

func TestAnItemWaitsForAPlaceOnlyOnTheHostsThatCouldTakeIt(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	for _, need := range append(has, factory.AgentOf("writer")) {
		w.HoldsAll(need)
	}
	for _, c := range []struct {
		name  string
		here  int
		other factory.Offer
		agent string
		who   string
		full  []string
	}{
		{"both are full", 1, factory.Offer{Items: 1, Full: "pressed", Has: has}, "", "", []string{"host 1", "host 2"}},
		{"the other cannot do it", 1, factory.Offer{Items: 1, Full: "pressed"}, "", "", []string{"host 1"}},
		{"the other has a place", 1, factory.Offer{Items: 1, Has: has}, "", "host 2", nil},
		{"the other has no such agent", 1, factory.Offer{Items: 1, Has: has}, "writer", "", []string{"host 1"}},
		{"this one has a place", 0, factory.Offer{Items: 1, Full: "pressed", Has: has}, "", "host 1", nil},
	} {
		text, err := hosttest.OfferText(c.other)
		hosttest.Must(t, err)
		w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
		w.Count("sto_2", c.here)
		w.Count("sto_3", c.here)
		who, why, full := w.Assign(t.Context(), engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Agent: c.agent})
		if who != c.who || !slices.Equal(full, c.full) {
			t.Errorf("%s: it goes to %q, and %v are full: %s", c.name, who, full, why)
		}
		w.Count("sto_2", -c.here)
		w.Count("sto_3", -c.here)
	}
}

func TestAStepThatNoMachineCanDoIsMarkedAndOneThatWaitsForRoomIsNot(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.ToolsFile: hosttest.ListOf("quill", "1.2")})
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	const quill = "tool quill 1.2"
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	for _, need := range has {
		w.HoldsAll(need)
	}
	w.Able.Found[quill], w.Able.Parts = factory.Found{Fault: "it is gone"}, []string{quill}
	lacks := &cloud.Check{State: cloud.CheckFailed, Parts: []cloud.Part{{Name: quill, Why: "it is gone"}}}
	for _, c := range []struct {
		name  string
		other factory.Offer
		off   bool
		want  []string
		kept  []string
	}{
		{"both lack the tool", factory.Offer{Items: 1, Has: has, Lacks: map[string]string{quill: "it is gone"}, Check: lacks}, false, []string{"sto_1"}, nil},
		{"the other is only full", factory.Offer{Items: 1, Has: append(has, quill), Full: "pressed"}, false, nil, nil},
		{"the other has not looked yet", factory.Offer{Items: 1, Has: has, Check: &cloud.Check{State: cloud.CheckRuns}}, false, nil, nil},
		{"the serve of the other is off", factory.Offer{Items: 1, Has: append(has, quill)}, true, []string{"sto_1"}, nil},
		{"it is kept from this one and the other is only full", factory.Offer{Items: 1, Has: append(has, quill), Full: "pressed"}, false, nil, []string{"host 1"}},
		{"it is kept from both", factory.Offer{Items: 1, Has: append(has, quill)}, false, []string{"sto_1"}, []string{"host 2"}},
	} {
		for _, who := range c.kept {
			w.Able.Found[quill] = factory.Found{}
			w.TriesOnce("sto_1", who, func(context.Context, engine.Action) engine.Report {
				return share.GivesBack(engine.Report{Verdict: engine.Cannot, Lacks: "a scanner"})
			})
		}
		text, err := hosttest.OfferText(c.other)
		hosttest.Must(t, err)
		w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: !c.off, Offer: text}})
		who, why, full := w.Assign(t.Context(), engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		hosttest.Must(t, w.Meets("sto_1", why, len(full) != 0))
		said := w.Offer(t.Context()).Said()
		if who != "" || !slices.Equal(said.Nowhere, c.want) || strings.HasPrefix(said.Waits["sto_1"], "no machine can do it: ") != (c.want != nil) {
			t.Errorf("%s: it goes to %q, %v are marked, and it waits for %q", c.name, who, said.Nowhere, said.Waits["sto_1"])
		}
	}
}

func TestALookStaysOnThePrime(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	for _, need := range has {
		w.HoldsAll(need)
	}
	text, err := hosttest.OfferText(factory.Offer{Items: 9, Has: has})
	hosttest.Must(t, err)
	w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	if who, why, _ := w.Assign(t.Context(), a); who != "host 2" {
		t.Fatalf("other work goes to %q: %s", who, why)
	}
	a.Look = &engine.Looking{}
	if who, why, _ := w.Assign(t.Context(), a); who != "host 1" {
		t.Errorf("the look goes to %q: %s", who, why)
	}
	w.Count("sto_2", 1)
	w.Count("sto_3", 1)
	if who, why, full := w.Assign(t.Context(), a); who != "" || !slices.Equal(full, []string{"host 1"}) || !strings.Contains(why, "is looked at on the lead") {
		t.Errorf("without a place on the prime the look goes to %q, and %v are full: %s", who, full, why)
	}
}

func TestAHostThatLacksTheAppliedCommitOrAnAgentIsNotOneWithoutAPlace(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.ApplyNow()
	source, err := w.Source()
	hosttest.Must(t, err)
	agents, err := w.AgentsAt(t.Context(), source)
	hosttest.Must(t, err)
	for name := range agents {
		w.Able.Found[factory.AgentOf(name)] = factory.Found{Until: time.Now().Add(time.Hour)}
	}
	hosttest.Must(t, w.Learn(t.Context()))
	free := w.Able.Offer(nil)
	free.Has, free.Lacks = []string{factory.RepositoryOf("child"), factory.RemoteOf("child"), factory.AgentOf("writer")}, nil
	pressed := free
	pressed.Full = "this machine is under pressure"
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership { return &factory.Membership{} }))
	kept := filepath.Join(w.Root, ".git")
	hosttest.Must(t, os.Rename(kept, kept+"-away"))
	behind := w.Offer(t.Context()).Said()
	hosttest.Must(t, os.Rename(kept+"-away", kept))
	for i, id := range []string{"sto_1", "sto_2", "sto_3"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "article"}, hosttest.Ann))
		if i == 2 {
			break
		}
		due, err := w.Book.Due()
		hosttest.Must(t, err)
		at := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		hosttest.Must(t, w.Book.Do(due[at], factory.Satelle, []string{factory.Worker, "host 2"}[i]))
	}
	for _, c := range []struct {
		name  string
		agent string
		here  int
		other factory.Offer
		why   string
		full  []string
	}{
		{"the agent is at its limit, and the other is behind", "writer", 0, behind, "sessions open", nil},
		{"the agent is at its limit on both, and the other is under pressure", "writer", 0, pressed, "sessions open", nil},
		{"this one is full, and the other is behind", "", 1, behind, "the applied commit", []string{"host 1"}},
		{"this one is full, and the other is under pressure", "", 1, pressed, "under pressure", []string{"host 1", "host 2"}},
	} {
		text, err := hosttest.OfferText(c.other)
		hosttest.Must(t, err)
		w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
		w.Count("sto_4", c.here)
		who, why, full := w.Assign(t.Context(), engine.Action{Item: "sto_3", Step: "first", Kind: engine.KindCommand, Agent: c.agent})
		if who != "" || !slices.Equal(full, c.full) || !strings.Contains(why, c.why) {
			t.Errorf("%s: it goes to %q, and %v are full: %s", c.name, who, full, why)
		}
		w.Count("sto_4", -c.here)
	}
}

func TestTheLeaseOfACheckIsKeptUntilTheNewLoopAsksForIt(t *testing.T) {
	testutil.Beside(t)
	who := func(id int64) string { return fmt.Sprint("host ", id) }
	for _, result := range []string{"", `{"Report":{"Verdict":"passed","Reason":"it is so"}}`} {
		s := factory.Share{Expected: []cloud.Lease{{Event: 7, Turn: factory.Checked, Host: 2}}}
		of := cloud.Lease{ID: 4, Event: 7, Turn: factory.Checked, Host: 2, Milliseconds: 1000, Result: result}
		nobody := cloud.Lease{ID: 5, Event: 8, Turn: factory.Checked, Host: 2, Milliseconds: 1000}
		s.Told(cloud.Beat{}, []cloud.Lease{of, nobody}, nil, who, unbarred)
		if !slices.Equal(s.Ends, []int64{5}) {
			t.Errorf("with the result %q the leases %v are ended", result, s.Ends)
		}
		got := make(chan factory.Parcel, 1)
		go func() { got <- s.Await(t.Context(), cloud.Lease{Event: 7, Turn: factory.Checked, Host: 2}) }()
		for !s.Busy() || !s.Hurry.Load() {
			time.Sleep(time.Millisecond)
		}
		of.Result = `{"Report":{"Verdict":"passed","Reason":"it is so"}}`
		s.Told(cloud.Beat{}, []cloud.Lease{of}, nil, who, unbarred)
		if p := <-got; p.Lost != "" || p.Report.Reason != "it is so" || len(s.Expected) != 0 || !slices.Contains(s.Ends, 4) {
			t.Errorf("%+v came, %v are expected and %v are ended", p, s.Expected, s.Ends)
		}
	}
	a, _ := hosttest.NewSite(t, cloudtest.Migrated(t)).Pair()
	hosttest.Must(t, a.Send(t.Context()))
	closed := cloud.Lease{ID: 9, Event: 1, Turn: factory.Checked, Host: 2}
	a.Share.Expected, a.Share.Leases = []cloud.Lease{closed}, []cloud.Lease{closed}
	hosttest.Must(t, a.EndLeases())
	if len(a.Share.Expected) != 0 || !slices.Equal(a.Share.Ends, []int64{9}) {
		t.Errorf("a closed attempt leaves %v, and ends %v", a.Share.Expected, a.Share.Ends)
	}
}

func TestAnotherHostFetchesTheCommitOfATrialFromNoMergedBranch(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Trials(2)
	bare := fl.Remote()
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	id, commit := a.Guest()
	a.Passed(id)
	for _, step := range a.Did(id, engine.OpStarted) {
		if step.Gate == "" && step.Worker != "host 2" {
			t.Errorf("%s was done by %s", step.Step, step.Worker)
		}
	}
	if b.Tree().Ref(t.Context(), "refs/satelle/applied/"+commit) != commit || hosttest.Git(t, bare, "for-each-ref", "--contains", commit, "refs/heads/main") != "" {
		t.Error("the other host did not keep the commit, or it is merged")
	}
	hosttest.Must(t, a.SweepTrials(t.Context()))
	if left := hosttest.Git(t, bare, "for-each-ref", "refs/heads/satelle/"); left != "" {
		t.Errorf("after the end the git remote still has %s", left)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the first ends", func() bool { return a.Ended("sto_1") })
}

func TestANewPrimeFetchesTheCommitOfATrial(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Trials(2)
	fl.Remote()
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	b.Stop()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	id, commit := a.Guest()
	a.Until("the commit is shared and all is sent", func() bool {
		j, err := a.Joined()
		return a.Unshared(id) == "" && err == nil && j.Unsent == 0
	})
	if b.Tree().Commit(t.Context(), commit) != "" {
		t.Fatal("the other host has the commit before it is prime")
	}
	a.Stop()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	b.ServeNow()
	b.Passed(id)
	b.Until("the first ends", func() bool { return b.Ended("sto_1") })
}

func TestATrialRaisedBeforeTheRemoteOrTheHostWasThereIsShared(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Trials(2)
	a := fl.Hosts[0]
	hosttest.Git(t, fl.Hosts[1].Root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "away"))
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	id, commit := a.Guest()
	a.Lists(id, func(s work.Status) []factory.Line { return s.Places }, fmt.Sprintf("m2: it has not got commit %.12s of the factory", commit))
	a.Says("is not shared with the git remote")
	fl.Remote()
	a.Until("the commit is shared", func() bool {
		a.Factory.Paused.Clear()
		return a.Unshared(id) == ""
	})
	a.Passed(id)
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the first ends", func() bool { return a.Ended("sto_1") })
}

func TestARefusalOnAnotherHostReachesTheLedgerOnce(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Trials(2)
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	b.Until("it has the story", func() bool { _, err := b.Item("sto_1"); return err == nil })
	by := factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript, Item: "sto_1"}
	hosttest.Holds(t, b.May(t.Context(), by, "trial"), "trial is refused")
	files := func() int { found, _ := filepath.Glob(b.Runtime("refused", "*")); return len(found) }
	if files() != 1 {
		t.Fatalf("%d refusals are kept", files())
	}
	noted := func() (n int) {
		for _, e := range a.Events0() {
			if e.Operation == work.OpRefused && e.Subject == "sto_1" && strings.HasSuffix(e.Host, "(machine 2)") && strings.Contains(e.Evidence, "trial is refused") {
				n++
			}
		}
		return n
	}
	b.Until("the ledger holds it, and the file is gone", func() bool { return noted() == 1 && files() == 0 })
	time.Sleep(factory.Again + factory.Every)
	if noted() != 1 {
		t.Errorf("it is noted %d times", noted())
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the first ends", func() bool { return a.Ended("sto_1") })
}

func TestWhatAppliesTheSubstrateRunsOnThePrime(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewRuled(t)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "factory"}, hosttest.Ann))
	has, err := hosttest.OfferText(factory.Offer{Items: 2, Has: []string{factory.RepositoryOf("factory"), factory.RemoteOf("factory")}})
	hosttest.Must(t, err)
	that := cloud.Host{ID: 2, Machine: "attic", Serves: true, Offer: has}
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}, that})
	const want = "what applies commits of the factory runs on the lead"
	step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Command: "small"}
	gate, other := step, step
	gate.Gate, other.Workflow = "seen", "another"
	for _, c := range []struct {
		a    engine.Action
		kept bool
	}{{step, true}, {gate, false}, {other, false}} {
		if why, _ := w.Unfit(t.Context(), that, c.a, "factory", nil); (why == want) != c.kept {
			t.Errorf("AC2: %+v on another host: %q", c.a, why)
		}
	}
}

func TestAStepForThePrimeIsGivenToNoOtherMachine(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	w.Two(factory.Offer{Items: 9})
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	if who, why, _ := w.Assign(t.Context(), a); who != "host 2" {
		t.Fatalf("other work goes to %q: %s", who, why)
	}
	a.Prime = true
	if who, why, _ := w.Assign(t.Context(), a); who != "host 1" {
		t.Errorf("AC1: the step goes to %q: %s", who, why)
	}
	w.Count("sto_2", 1)
	w.Count("sto_3", 1)
	refused := func(when string) {
		t.Helper()
		who, why, full := w.Assign(t.Context(), a)
		if who != "" || !slices.Equal(full, []string{"host 1"}) || !strings.Contains(why, "m2: only the lead does this step") {
			t.Errorf("AC3: %s it goes to %q, and %v are full: %s", when, who, full, why)
		}
	}
	refused("without a place on the prime")
	hosts := slices.Clone(w.Role.Known())
	hosts[1].Serves = false
	w.Role.Know(hosts)
	refused("when the other does not serve")
}

func TestAMachineIsGivenWorkOnlyWithAllThatTheWorkNeeds(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 2\n", factory.ToolsFile: hosttest.ListOf("quill", "1.2"), "scripts/one": "#!/bin/sh\n" + hosttest.ReadsOne,
		factory.ConfigFile: hosttest.HasOne + "[secrets.TWO]\ncommand = \"one\"\n"})
	w.BesideMachines("box-x", "box-y")
	w.Count("sto_2", 1)
	w.Count("sto_3", 1)
	hosts := w.Role.Known()[:2]
	command := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small", Secrets: []string{"ONE"}, Writes: []string{"**"}}
	agent := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "writer", Writes: []string{"**"}}
	needs := []string{factory.AgentOf("writer"), factory.ToolOf("quill", "1.2"), factory.SecretOf("ONE"), factory.RepositoryOf("child"), factory.RemoteOf("child")}
	offers := func(lacks, because string, more ...string) {
		t.Helper()
		o := factory.Offer{Items: 9, Has: more, Lacks: map[string]string{}}
		if lacks != "" {
			o.Lacks[lacks] = because
		}
		if strings.HasPrefix(lacks, factory.OfTool) {
			o.Check = &cloud.Check{State: cloud.CheckFailed, Parts: []cloud.Part{{Name: lacks, Why: because}}}
		}
		for _, need := range needs {
			if need != lacks {
				o.Has = append(o.Has, need)
			}
		}
		text, err := hosttest.OfferText(o)
		hosttest.Must(t, err)
		hosts[1].Offer = text
		w.Role.Know(hosts)
	}
	offers("", "")
	for what, a := range map[string]engine.Action{"a command": command, "a step of an agent": agent} {
		if who, why, _ := w.Assign(t.Context(), a); who != "host 2" {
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
		if who, why, _ := w.Assign(t.Context(), c.a); who != "" || !strings.Contains(why, "m2: "+c.says+c.lacks+": "+c.because) {
			t.Errorf("without %s, as %s, it goes to %q: %s", c.lacks, c.because, who, why)
		}
		c.a.NoPlace = true
		if why, _ := w.Unfit(t.Context(), hosts[1], c.a, "child", nil); why != c.says+c.lacks+": "+c.because {
			t.Errorf("work that needs no place, without %s, as %s: %q", c.lacks, c.because, why)
		}
	}
	offers(factory.SecretOf("TWO"), "it is not there")
	command.Secrets = []string{"TWO"}
	if who, why, _ := w.Assign(t.Context(), command); who != "host 2" {
		t.Errorf("a command waits for a secret that its repository may not use: %q %s", who, why)
	}
	offers("", "")
	sent := offertest.Text(hosts[1].Offer)
	for field, want := range map[string]string{"notes": "", "lacks": "what it offers cannot be read: lacks: "} {
		hosts[1].Offer = offertest.Of(strings.TrimSuffix(sent, "}") + fmt.Sprintf(`,%q:5}`, field))
		w.Role.Know(hosts)
		if who, why, _ := w.Assign(t.Context(), agent); who != map[bool]string{true: "host 2"}[want == ""] || !strings.Contains(why, want) {
			t.Errorf("when its %s cannot be read, it goes to %q: %s", field, who, why)
		}
	}
}

func TestAStepForThePrimeLeavesTheMachineThatHasTheItem(t *testing.T) {
	testutil.Beside(t)
	for name, table := range map[string]string{"without parallel": "", "with parallel": "[parallel]\nlimit = 4\n"} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nprime = true\nneeds = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n")
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), strings.Replace(hosttest.Seen, "\"look\"", "\"small\"", 1))
			w.Parallel("[machine]\n", "[machine]\n"+table)
			w.Two(factory.Offer{Items: 9})
			w.Story("sto_1", "child")
			now := w.RevisionOf("sto_1")
			hosttest.Must(t, w.Book.Revise("sto_1", now, hosttest.Ann))
			w.Pushes("sto_1", now.ID)
			goes := func(a engine.Action, want string) {
				t.Helper()
				if who, why, _ := w.Assign(t.Context(), a); who != want {
					t.Errorf("AC2: it goes to %q and not to %s: %s", who, want, why)
				}
			}
			gate := w.Begin("sto_1", "host 2")
			if gate.Gate != "seen" || gate.Prime {
				t.Fatalf("the gate is %+v", gate)
			}
			step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Revision: now}
			goes(step, "host 2")
			step.Prime = true
			goes(step, "host 1")
			hosttest.Must(t, w.Book.Finish(gate.Answer(engine.Passed, ""), factory.Satelle))
			if got := w.Placed()["sto_1"]; got != "host 2" {
				t.Fatalf("the place of the item is on %q", got)
			}
			due, err := w.Book.Due()
			hosttest.Must(t, err)
			if len(due) != 1 || due[0].Gate != "" || !due[0].Prime {
				t.Fatalf("due is %+v", due)
			}
			goes(due[0], "host 1")
			w.Begin("sto_1", "host 1")
			it, err := w.Item("sto_1")
			hosttest.Must(t, err)
			c, err := w.Config(t.Context())
			hosttest.Must(t, err)
			busy := w.Busy(c)
			_, here := busy["host 1"]["sto_1"]
			_, there := busy["host 2"]["sto_1"]
			if it.Place != "host 1" || !here || there {
				t.Errorf("AC2: the place is on %s, and what is at work is %v", it.Place, busy)
			}
		})
	}
}

var secondOnPrime = strings.Replace(hosttest.TwoSteps, "command = \"small\"\ngates = [\"seen\"]", "command = \"check\"\nprime = true", 1)

const ranOnce = "echo $SATELLE_ITEM >> $stage/ran\ntest -e made-$SATELLE_ITEM\n"

func TestAStepForThePrimeWaitsForItAndTheNextPrimeDoesIt(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": secondOnPrime, "rules.toml": hosttest.OnlyRule}, map[string]string{"hold": hosttest.Hold, "check": ranOnce})
	fl.BothWork()
	a, b := fl.Hosts[0], fl.Hosts[1]
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
	for _, m := range fl.Hosts {
		m.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: only the lead does this step")
	}
	if factory.Exists(filepath.Join(fl.Folder, "ran")) {
		t.Error("AC3: the step ran while the prime was full")
	}
	a.Until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.Stop()
	b.Says("this machine is prime under number")
	b.Until("the next prime ends the story", func() bool { return b.Ended("sto_2") })
	b.DidOnce(fl.Folder, "sto_2", "host 2")
}

func TestAStepForThePrimeEndsOnTheEarlierPrimeBeforeTheNextOneDoesIt(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl, a, b := s.Handing("", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"alone\"\nprime = true\npass = \"last\"\n[steps.last]\nend = true\n",
		"rules.toml": hosttest.OnlyRule,
	}, map[string]string{"alone": "if [ -e $stage/pid ]; then\n\tif kill -0 $(cat $stage/pid); then echo both > $stage/both; fi\n\texit 0\nfi\necho $$ > $stage/new\nmv $stage/new $stage/pid\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\n"})
	t.Cleanup(func() { hosttest.Write(t, filepath.Join(fl.Folder, "open"), "") })
	a.RaiseAt("sto_1")
	a.Until("the step runs", func() bool { return factory.Exists(filepath.Join(fl.Folder, "pid")) })
	a.Until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.Hears = func(said string) {
		if strings.Contains(said, "is handed over to") {
			a.Cut.Store(true)
			a.Role.Set(true, true, 1, time.Time{})
		}
	}
	a.HandsOver()
	a.Hears = nil
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
	b.Says("this machine is prime under number")
	a.Cut.Store(false)
	a.ServeNext(hosttest.Takes)
	b.Until("the next prime ends the story", func() bool { return b.Ended("sto_1") })
	var who []string
	for _, begun := range b.Did("sto_1", engine.OpStarted) {
		who = append(who, begun.Worker)
	}
	if !slices.Equal(who, []string{"host 1", "host 2"}) {
		t.Errorf("AC3: the step was started on %v", who)
	}
	if factory.Exists(filepath.Join(fl.Folder, "both")) {
		t.Error("AC3: the step ran on both machines at once")
	}
}

func TestAStepForThePrimeIsNotRunUnderALease(t *testing.T) {
	testutil.Beside(t)
	h := newAhead(t)
	ran := 0
	h.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
		ran++
		return engine.Report{Verdict: engine.Passed}, nil
	})}
	a := engine.Action{Item: "sto_1", Kind: engine.KindCommand, Revision: h.now, Prime: true}
	if p := h.CarryOut(t.Context(), a); ran != 0 || p.Unfit || !strings.Contains(p.Lost, "only the lead does this step") {
		t.Errorf("AC3: it ran %d times, and %+v came back", ran, p)
	}
	made := &factory.Hand{F: h.Factory.Base(), Parcel: &factory.Parcel{Report: engine.Report{Verdict: engine.Passed}, Now: &h.now}}
	if p := h.CarryOut(context.WithValue(t.Context(), factory.InHand{}, made), a); ran != 0 || p.Lost != "" || p.Report.Verdict != engine.Passed {
		t.Errorf("AC3: what it had made as the prime does not count: it ran %d times, and %+v came back", ran, p)
	}
}

func TestAStepForThePrimeRunsThereOnceWithTheWorkOfTheOtherMachine(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 2
	fl := s.Fleet(2, "", map[string]string{"small.toml": secondOnPrime, "rules.toml": hosttest.OnlyRule}, map[string]string{"hold": hosttest.Hold, "check": ranOnce})
	a := fl.Hosts[0]
	fl.Ready()
	a.Until("each has two places", func() bool {
		return !slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool { o, _ := a.OfferOf(h); return o.Items != 2 })
	})
	var other string
	for i := 1; other == ""; i++ {
		id := fmt.Sprintf("sto_%d", i)
		a.RaiseAt(id)
		a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
		switch who := a.Runs(id); {
		case i == 1 && who != "host 1":
			t.Fatalf("the first is with %s", who)
		case who == "host 2":
			other = id
		}
	}
	for i := 2; fmt.Sprintf("sto_%d", i) != other; i++ {
		fl.OpenItem(fmt.Sprintf("sto_%d", i))
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-"+other), "")
	a.Until(other+" ends", func() bool { return a.Ended(other) })
	if a.Runs("sto_1") != "host 1" {
		t.Errorf("AC6: the first is not at work on the prime any more, but on %q", a.Runs("sto_1"))
	}
	a.DidOnce(fl.Folder, other, "host 1")
	if first := a.Did(other, engine.OpStarted)[0]; first.Step != "first" || first.Worker != "host 2" {
		t.Errorf("AC4: the first step was %s on %s", first.Step, first.Worker)
	}
	fl.OpenItem("sto_1")
}

func TestTheReasonsInTheLedgerSayMachine(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = hosttest.NoGrace
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	a.RaiseAt("sto_2")
	a.Until("the other works on the second", func() bool { return a.Runs("sto_2") == "host 2" })
	a.RaiseAt("sto_3")
	a.Lists("sto_3", func(s work.Status) []factory.Line { return s.Places }, "m1: ", "m2: ")
	b.CutOff()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
	a.Until("the lease has ended", func() bool { return len(a.Did("sto_2", engine.OpLapsed)) == 1 })
	if got, want := a.Did("sto_2", engine.OpLapsed)[0].Reason, "the lease of m2 ended without a result"; got != want {
		t.Errorf("AC5: the ledger says %q, and not %q", got, want)
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}

	gone := cloud.Lease{Event: 7, Host: 9}
	e := &factory.Errand{Lease: gone, Answer: make(chan factory.Parcel, 1)}
	waiting := factory.Share{Errands: []*factory.Errand{e}}
	waiting.Told(cloud.Beat{Gives: []cloud.Lease{gone}}, nil, nil, func(id int64) string { return cloud.NameOf(nil, id) }, unbarred)
	if got := (<-e.Answer).Lost; got != "machine 9 is no longer a machine of this factory" {
		t.Errorf("AC5: %q", got)
	}
	hosttest.Must(t, os.MkdirAll(b.SessionDir("ses_1"), 0o755))
	if got := b.CarryOut(t.Context(), engine.Action{Kind: engine.KindAgent, Session: "ses_1"}).Lost; !strings.HasSuffix(got, "with the serve of its machine") {
		t.Errorf("AC5: %q", got)
	}
}

func TestAStepWaitsWhileTheRemoteDoesNotAnswer(t *testing.T) {
	testutil.Beside(t)
	ran := filepath.Join(t.TempDir(), "ran")
	m := hosttest.Alone(t, map[string]string{"scripts/small": "#!/bin/sh\necho $SATELLE_REVISION $SATELLE_BASE_COMMIT >> " + ran + "\n"})
	bare := m.Upstream("origin", "main")
	tip := hosttest.Lands(t, bare, "main", "landed")
	m.ServeNow()
	m.Until("its check passes", func() bool { return m.CheckNow().State == cloud.CheckPassed })
	hosttest.Must(t, os.Rename(bare, bare+".away"))
	m.RaiseAt("sto_1")
	m.Until("the attempt lapses", func() bool { return len(m.Did("sto_1", engine.OpLapsed)) == 1 })
	other, err := host.Look(t.Context(), m.Root, t.TempDir())
	hosttest.Must(t, err)
	defer other.Close()
	s, err := other.Status(t.Context())
	hosttest.Must(t, err)
	if len(s.Waits) != 1 || !strings.Contains(s.Waits[0].What, "the newest commit of branch main of repository child is not known") || !strings.Contains(s.Waits[0].What, bare) {
		t.Errorf("status says %+v", s.Waits)
	}
	m.Lacking("the newest commits of branch main of repository child: git fetch in " + m.Child + ": fatal: '" + bare + "'")
	time.Sleep(3 * factory.Every)
	it, err := m.Item("sto_1")
	hosttest.Must(t, err)
	if factory.Exists(ran) || len(it.Failures) != 0 || it.Step != "first" || len(m.Did("sto_1", engine.OpStarted)) != 1 {
		t.Errorf("it did not wait: %+v", it)
	}
	hosttest.Must(t, os.Rename(bare+".away", bare))
	m.GaveBack.Clear()
	m.Until("the story ends", func() bool { return m.Ended("sto_1") })
	if got := hosttest.Read(t, filepath.Dir(ran), "ran"); got != tip+" "+tip+"\n" {
		t.Errorf("it worked from %q and not from %s", got, tip)
	}
	m.LacksNothing()
}

func TestAHostWhoseRemoteDoesNotAnswerGivesTheStepBack(t *testing.T) {
	testutil.Beside(t)
	h := newAhead(t)
	hosttest.Git(t, h.Child, "remote", "add", "origin", filepath.Join(t.TempDir(), "gone.git"))
	ran := 0
	h.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
		ran++
		return engine.Report{Verdict: engine.Passed}, nil
	})}
	p := h.CarryOut(t.Context(), h.begin("host 1"))
	if ran != 0 || !p.Unfit || !strings.Contains(p.Lost, "the newest commit of branch main of repository child is not known") {
		t.Fatalf("the step ran %d times, and %+v came back", ran, p)
	}

	const absent = "0123456789abcdef0123456789abcdef01234567"
	for name, c := range map[string]struct {
		breaks func(t *testing.T, h *ahead, bare string)
		says   string
	}{
		"a gate, and the remote is gone": {func(t *testing.T, _ *ahead, bare string) {
			hosttest.Must(t, os.RemoveAll(bare))
		}, "does not appear to be a git repository"},
		"a gate, and the remote lacks the commit": {func(*testing.T, *ahead, string) {}, "couldn't find remote ref " + factory.Shared("sto_1", absent)},
		"a gate, and the remote stays silent": {func(t *testing.T, h *ahead, _ string) {
			pack := filepath.Join(t.TempDir(), "pack")
			hosttest.Write(t, pack, "#!/bin/sh\nexec sleep 60\n")
			hosttest.Must(t, os.Chmod(pack, 0o755))
			hosttest.Git(t, h.Child, "config", "remote.origin.uploadpack", pack)
		}, "git fetch in "},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			h := newAhead(t)
			c.breaks(t, h, h.Upstream("origin", "main"))
			ran := 0
			h.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
				ran++
				return engine.Report{Verdict: engine.Passed}, nil
			})}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			back := make(chan factory.Parcel, 1)
			go func() {
				back <- h.CarryOut(ctx, engine.Action{Item: "sto_1", Kind: engine.KindCommand, Gate: "seen", Revision: engine.Revision{ID: absent}})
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
	testutil.Beside(t)
	h := newAhead(t)
	bare := h.Upstream("origin", "main")
	h.Able.Items = 1
	for _, need := range []string{factory.RepositoryOf("child"), factory.RemoteOf("child")} {
		h.HoldsAll(need)
	}
	a := h.begin("host 1")
	a.Worker = "host 1"
	if r := (share.Spread{F: h.Factory.Factory.Factory, Local: loses("no answer")}).Run(t.Context(), a); r.Lost != "no answer" {
		t.Fatalf("%+v", r)
	}
	if got := hosttest.Git(t, bare, "for-each-ref", "refs/heads/satelle/*.*"); got != "" {
		t.Errorf("work that was not done is published: %s", got)
	}
	hosttest.Must(t, h.Book.Lapse("sto_1", "host 1", "no answer", factory.Satelle))
	if who, why, _ := h.Assign(t.Context(), a); who != "" || !strings.Contains(why, "it is passed over for now: no answer") {
		t.Errorf("the step goes to %q: %s", who, why)
	}
}

func TestScriptsThatKnowOnlyTheNameOfTheBranchPassAndLand(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\ngates = [\"seen\"]\npass = \"land\"\n[steps.land]\ncommand = \"land\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": hosttest.Seen,
		"scripts/make":         "#!/bin/sh\nset -e\necho x > own\ngit add own\ngit commit --quiet -m own\n",
		"scripts/look":         "#!/bin/sh\nset -e\ngit diff --name-only \"$SATELLE_BASE...HEAD\" | grep -qx own\ngit diff --name-only \"refs/heads/$SATELLE_BASE...HEAD\" | grep -qx own\n",
		"scripts/land":         "#!/bin/sh\nset -e\ngit push --quiet origin \"HEAD:refs/heads/$SATELLE_BASE\"\ngit -C \"$SATELLE_REPOSITORY\" merge --quiet --ff-only \"$SATELLE_REVISION\"\n",
	})
	bare := m.Upstream("origin", "main")
	tip := hosttest.Lands(t, bare, "main", "landed")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Until("the story lands", func() bool { return m.Ended("sto_1") })
	it, err := m.Item("sto_1")
	hosttest.Must(t, err)
	if got := hosttest.Git(t, bare, "rev-parse", "main", "main~1"); got != it.Revision.ID+"\n"+tip || hosttest.Git(t, m.Child, "rev-parse", "main") != it.Revision.ID {
		t.Errorf("the remote holds %s, and not %s on %s", got, it.Revision.ID, tip)
	}
	if !slices.Equal(it.Revision.Paths, []string{"own"}) {
		t.Errorf("%+v", it.Revision)
	}
}

func TestAnotherMachineWorksFromTheChosenBranch(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	flows, scripts := shareable()
	fl := s.Fleet(2, "", flows, scripts)
	a, b := fl.Hosts[0], fl.Hosts[1]
	hosttest.Git(t, fl.Bare, "branch", hosttest.Fixes, "main")
	tip := hosttest.Lands(t, fl.Bare, hosttest.Fixes, "old")
	hosttest.Lands(t, fl.Bare, "main", "new")
	fl.Able("coder")
	ids := []string{"sto_far1", "sto_far2"}
	var goOn []func()
	for _, id := range ids {
		goOn = append(goOn, a.Paused(id))
		hosttest.Must(t, a.Book.Create(id, engine.Created{Title: id, Text: "branch " + hosttest.Fixes + " " + hosttest.Fix, Repository: "child"}, hosttest.Ann))
		a.AtWork(id)
	}
	at := map[string]bool{}
	for i, id := range slices.Backward(ids) {
		goOn[i]()
		a.Until(id+" ends", func() bool { return a.Ended(id) })
		it, err := a.Item(id)
		hosttest.Must(t, err)
		if it.Branch == nil || it.Branch.Name != hosttest.Fixes || it.Revision.ID != tip || it.Revision.Base != tip {
			t.Errorf("%s is on %+v at %+v, and the branch is at %s", id, it.Branch, it.Revision, tip)
		}
		given := fl.Given(id)
		if len(given) != 4 || !slices.Equal(given[:3], []string{hosttest.Fixes, tip, tip}) {
			t.Fatalf("the script of %s is given %v", id, given)
		}
		at[given[3]] = true
	}
	if !at[b.Child] {
		t.Errorf("the other machine did none of it: %v", at)
	}
}

func TestAStepThatIsBegunAsTheLeadIsHandedBackIsNotRun(t *testing.T) {
	testutil.Beside(t)
	h := newAhead(t)
	a := h.begin("host 1")
	a.Worker = "host 1"
	h.Role.Drain(1, true)
	ran := 0
	local := h.Runner(func(context.Context, engine.Action) (engine.Report, error) {
		ran++
		return engine.Report{Verdict: engine.Passed}, nil
	})
	if r := (share.Spread{F: h.Factory.Factory.Factory, Local: local}).Run(t.Context(), a); ran != 0 || r.Lost == "" || r.Verdict != engine.Cannot {
		t.Errorf("it ran %d times, and %+v came back", ran, r)
	}
}

func TestAMachineOfAContributorTakesOnlyTheStepsOfTheirStories(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Edit(factory.ConfigFile, "[machine]", "[people]\nann = [\"reader\"]\nbo = [\"reader\"]\n[machine]")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "People")
	w.ApplyNow()
	w.Of("sto_ann", "ann")
	w.Of("sto_bo", "bo")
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
		w.Among(cloud.Host{Principal: "bo", Does: c.does})
		if who, why, _ := w.Assign(t.Context(), step(c.id)); who != c.who {
			t.Errorf("beside a machine of bo that does %s a step of %s goes to %q: %s", c.does, c.id, who, why)
		}
		if why := w.Barred(w.Role.Known()[1], step(c.id)); why != c.why {
			t.Errorf("the machine of bo that does %s says of %s %q, and not %q", c.does, c.id, why, c.why)
		}
	}
	w.Among(cloud.Host{Principal: "bo", Does: staff.Own})
	secret := step("sto_bo")
	secret.Secrets = []string{"BUILDER"}
	if who, _, _ := w.Assign(t.Context(), secret); who == "host 2" {
		t.Error("a step with a secret goes to a machine that does own")
	}
	hosttest.Must(t, w.Book.Contributor("sto_ann", "bo", false, hosttest.Ann))
	if who, why, _ := w.Assign(t.Context(), step("sto_ann")); who != "host 2" {
		t.Errorf("once bo contributes to it the step goes to %q: %s", who, why)
	}
}

func TestNobodysMachineJudgesAStoryTheyContributeToUnlessTheyManage(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Of("sto_ann", "ann")
	w.Of("sto_bo", "bo")
	step := engine.Action{Item: "sto_bo", Step: "first", Kind: engine.KindCommand, Command: "small"}
	gate, review, look, test, carrying := step, step, step, step, step
	gate.Gate = "seen"
	review.Gate, review.Kind = "liked", engine.KindCold
	look.Gate, look.Kind = "asked", engine.KindCheck
	test.Criteria = []string{"it is so"}
	carrying.Item, carrying.Gate, carrying.Carries = "sto_ann", "seen", []engine.Carried{{Item: "sto_bo"}}
	theirs, managed, other := cloud.Host{Principal: "bo", Does: staff.Work}, cloud.Host{Principal: "bo", Does: staff.Work, Manages: true}, cloud.Host{Principal: "cy", Does: staff.Work}
	w.Among(theirs, managed, other)
	hosts := w.Role.Known()
	if why := w.Barred(hosts[1], step); why != "" {
		t.Errorf("the machine of bo does not take a step that judges nothing: %s", why)
	}
	const own, along = "bo contributes to this story and may not judge it", "bo contributes to sto_bo and may not judge it"
	for what, a := range map[string]engine.Action{"a gate": gate, "a review": review, "a look for an answer": look, "a test": test, "a gate of a story that takes it along": carrying} {
		said := own
		if len(a.Carries) != 0 {
			said = along
		}
		for i, want := range []string{"", said, "", ""} {
			if why := w.Barred(hosts[i], a); why != want {
				t.Errorf("%s on machine %d: %q", what, i+1, why)
			}
		}
	}
	for _, c := range []struct {
		beside cloud.Host
		who    string
	}{{theirs, "host 1"}, {managed, "host 2"}, {other, "host 2"}} {
		w.Among(c.beside)
		if who, why, _ := w.Assign(t.Context(), gate); who != c.who {
			t.Errorf("beside a machine of %s, who manages %t, the gate goes to %q: %s", c.beside.Principal, c.beside.Manages, who, why)
		}
	}
	w.Among(theirs)
	w.Able.Found[factory.RepositoryOf("child")] = factory.Found{Fault: "it is not here"}
	if who, why, full := w.Assign(t.Context(), gate); who != "" || len(full) != 0 || !strings.Contains(why, factory.Nobody) || !strings.Contains(why, "m2: "+own) {
		t.Errorf("where no other machine can, the gate goes to %q, %v are full, and it says %q", who, full, why)
	}
}

const crewed = "[people]\nann = [\"admin\"]\n[roles]\nadmin = [\"ask\", \"follow\", \"see\", \"contribute\", \"change\", \"answer\", \"manage\"]\ndeveloper = [\"see\", \"change\"]\nhelper = [\"contribute\"]\nguest = [\"see\"]\nuser = [\"ask\"]\n"

func TestWorkOnAMachineThatMayNoLongerDoItGoesOnElsewhereAtOnce(t *testing.T) {
	testutil.Beside(t)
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
			testutil.Beside(t)
			hosttest.Virtually(t, func(t *testing.T) {
				s := hosttest.MemorySite(t)
				fl := s.Fleet(2, crewed, map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": "leave $stage/left-$SATELLE_ITEM-$SATELLE_ATTEMPT\n" + hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
				a, b := fl.Hosts[0], fl.Hosts[1]
				fl.Gives(c.host, "bo", c.was)
				fl.Ready()
				ids := []string{"sto_1", "sto_2"}
				for i, id := range ids {
					a.RaiseAt(id)
					a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
					if who := a.Runs(id); who != fmt.Sprintf("host %d", i+1) {
						t.Fatalf("%s is with %s", id, who)
					}
				}
				lost, next, goesOn := ids[c.host-1], a, "host 1"
				if c.host == 1 {
					next, goesOn = b, "host 2"
				}
				left := hosttest.PidsIn(t, filepath.Join(fl.Folder, "left-"+lost+"-1"))
				c.change(s.Memory)
				next.Until("the work was taken back", func() bool { return len(next.Did(lost, engine.OpLapsed)) == 1 })
				next.Until("what the step started has ended", func() bool { return hosttest.AllDead(left) })
				for _, id := range ids {
					hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
				}
				next.Until("both end", func() bool { return next.Ended("sto_1") && next.Ended("sto_2") })
				if why := next.Did(lost, engine.OpLapsed)[0].Reason; !strings.Contains(why, c.why) {
					t.Errorf("it was taken back because %q, and not %q", why, c.why)
				}
				for i, step := range next.Did(lost, engine.OpStarted) {
					if i != 0 && step.Worker != goesOn {
						t.Errorf("%s went on at %s", step.Step, step.Worker)
					}
				}
				ends := 0
				for _, e := range next.Events0() {
					if e.Subject == lost && e.Station == "first" && e.Operation == engine.OpFinished {
						ends++
					}
				}
				if ends != 1 || ledger.Verify(next.Events0()) != nil {
					t.Errorf("the step was finished %d times, or the ledger does not hold together", ends)
				}
			})
		})
	}
}

func unbarred(cloud.Lease) string { return "" }

func TestNewWorkGoesToABalancedMachineOnlyWhenNoServerHasAFreePlace(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 9\n"})
	w.Able.Items = 9
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	hosttest.Must(t, w.TakeSettings(t.Context()))
	goes := func(what string, a engine.Action, want, because string) {
		t.Helper()
		w.GoesAs(what, a, want, because)
		plain := w.Role.Known()
		tagged := slices.Clone(plain)
		var set, back []engine.RunningChange
		for i, h := range plain {
			o, _ := factory.Offered(h)
			o.Tags = []string{engine.Balanced, "machine:container"}
			if of, _ := engine.MachineType(o.Type); of != engine.Server {
				o.Tags[0] = engine.Server
			}
			text, err := hosttest.OfferText(o)
			hosttest.Must(t, err)
			tagged[i].Offer = text
			set = append(set, engine.RunningChange{Key: engine.RunningTags, Machine: h.Machine, To: o.Tags[0]})
			back = append(back, engine.RunningChange{Key: engine.RunningTags, Machine: h.Machine})
		}
		w.Role.Know(tagged)
		w.GoesAs(what+", and tags that the machines say,", a, want, because)
		change := func(changes []engine.RunningChange) {
			hosttest.Must(t, w.Book.SetRunning(changes, "it is so", func(engine.Running) error { return nil }, hosttest.Ann))
		}
		change(set)
		w.GoesAs(what+", and tags that were set,", a, want, because)
		change(back)
		w.Role.Know(plain)
	}
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	both := func(what, want string) {
		t.Helper()
		goes("a step "+what, step, want, "")
		goes("a gate "+what, gate, want, "")
	}
	dedicated := func(items int) factory.Offer { return factory.Offer{Items: items, Type: engine.Dedicated} }
	server := func(items int) factory.Offer { return factory.Offer{Items: items, Type: engine.Server} }

	w.JoinedBy(map[string]factory.Offer{"attic": dedicated(1), "barn": server(2), "desk": {Items: 20}})
	both("with a free place on two servers", "host 3")
	goes("a look for an answer", check, "host 1", "")
	w.Begin("sto_2", "host 3")
	w.Begin("sto_3", "host 3")
	both("with a free place on one server", "host 2")
	w.Begin("sto_4", "host 2")
	both("with every server at its number", "host 4")
	full := dedicated(5)
	full.Full = "the machine has no place"
	w.JoinedBy(map[string]factory.Offer{"attic": full, "barn": server(1), "desk": {Items: 20}})
	both("with no place left on any server", "host 4")
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, Type: engine.Dedicated, Ends: true}, "desk": {Items: 20}})
	both("with a server that may not take it", "host 3")

	w.Begin("sto_1", "host 4")
	w.JoinedBy(map[string]factory.Offer{"attic": dedicated(2), "barn": server(1), "desk": {Items: 20}})
	goes("a gate of an item that a balanced machine works on", gate, "host 2", "")

	step.Item, gate.Item = "sto_5", "sto_5"
	hosttest.Must(t, w.Book.Create("sto_5", engine.Created{Title: "five", Repository: "child"}, hosttest.Ann))
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 3}, "desk": {Items: 20}})
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 9\n[machines.attic]\nmachine_type = \"dedicated\"\n"})
	both("with a machine that machines.toml calls dedicated", "host 2")
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 9\nmachine_type = \"dedicated\"\n"})
	both("with servers only", "host 3")
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 3}, "desk": {Items: 4}})
	both("with servers only, and the most room on the prime", "host 1")
}

func TestABalancedPrimeLeavesWorkWhoseCommitIsOnItsWayToADedicatedMachine(t *testing.T) {
	testutil.Beside(t)
	begin := func(t *testing.T, other factory.Offer) (w *hosttest.Trial, bare string, a engine.Action) {
		w = hosttest.NewSmall(t)
		w.ApplyNow()
		bare = filepath.Join(t.TempDir(), "child.git")
		hosttest.Git(t, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
		hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
		w.Story("sto_1", "child")
		now := w.RevisionOf("sto_1")
		hosttest.Must(t, w.Book.Revise("sto_1", now, hosttest.Ann))
		w.JoinedBy(map[string]factory.Offer{"attic": other})
		return w, bare, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Revision: now}
	}
	share := func(w *hosttest.Trial) { w.ShareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
	dedicated := factory.Offer{Items: 1, Type: engine.Dedicated}
	const way = "is not at the git remote yet"
	t.Run("sent", func(t *testing.T) {
		testutil.Beside(t)
		w, _, a := begin(t, dedicated)
		w.GoesAs("before the push it", a, "", way)
		share(w)
		w.GoesAs("after the push it", a, "host 2", "")
	})
	t.Run("not sent", func(t *testing.T) {
		testutil.Beside(t)
		w, bare, a := begin(t, dedicated)
		hosttest.Must(t, os.Rename(bare, bare+".gone"))
		w.GoesAs("before the push it", a, "", way)
		share(w)
		w.GoesAs("after the push has failed it", a, "host 1", "")
	})
	t.Run("a commit that nothing sends", func(t *testing.T) {
		testutil.Beside(t)
		w, _, a := begin(t, dedicated)
		a.Carries = []engine.Carried{{Item: "sto_gone", Revision: engine.Revision{ID: "gone"}}}
		w.GoesAs("it", a, "host 1", "")
	})
	t.Run("no free place", func(t *testing.T) {
		testutil.Beside(t)
		w, _, a := begin(t, dedicated)
		hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, hosttest.Ann))
		w.Begin("sto_2", "host 2")
		w.GoesAs("with the dedicated machine full it", a, "host 1", "")
	})
	t.Run("one type", func(t *testing.T) {
		testutil.Beside(t)
		w, _, a := begin(t, factory.Offer{Items: 1})
		w.GoesAs("beside a balanced machine it", a, "host 1", "")
	})
}

func TestAStoryIsHandedOutAgainAfterAReportThatCameTooLateToCount(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct{ lead, commits, revised, unlooked bool }{
		"another machine, a later commit":                               {commits: true},
		"another machine, a later commit, and no look at the remote":    {commits: true, unlooked: true},
		"another machine, no commit, and a story revised while on hold": {revised: true},
		"another machine, no commit":                                    {},
		"the lead, a later commit":                                      {lead: true, commits: true},
		"the lead, no commit":                                           {lead: true},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			w.Upstream("origin", "main")
			w.Role.Started = true
			p := w.Story("sto_1", "child")
			hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, hosttest.Ann))
			w.Commit(p, "earlier")
			now := w.Recorded("sto_1")
			w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9}})
			shares := func() { w.ShareWork(t.Context(), func(string) {}, func(do func()) { do() }) }
			if c.unlooked {
				w.Publish(t.Context(), "sto_1")
			} else {
				shares()
			}
			who := "host 2"
			if c.lead {
				who = "host 1"
			}
			w.Begin("sto_1", who)
			begun := w.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_1" })
			if len(begun) != 1 {
				t.Fatalf("begun is %+v", begun)
			}
			a, after := begun[0], now
			held := func() {
				hosttest.Must(t, w.Hold("sto_1", "", time.Time{}, "not now", hosttest.Conductor))
				if c.commits {
					w.Commit(p, "later")
					after = w.RevisionOf("sto_1")
				}
			}
			var r engine.Report
			if c.lead {
				r = share.Spread{F: w.Factory.Factory.Factory, Local: w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
					held()
					return engine.Report{Verdict: engine.Passed}, nil
				})}.Run(t.Context(), a)
			} else {
				came := make(chan engine.Report, 1)
				go func() { came <- share.Spread{F: w.Factory.Factory.Factory}.Run(t.Context(), a) }()
				waiting := func() (leases []cloud.Lease) {
					w.Share.Mu.Lock()
					defer w.Share.Mu.Unlock()
					for _, e := range w.Share.Errands {
						leases = append(leases, e.Lease)
					}
					return leases
				}
				for len(waiting()) == 0 {
					time.Sleep(time.Millisecond)
				}
				held()
				if c.commits {
					hosttest.Must(t, p.Publish(t.Context(), after.ID))
					w.GoesBack(t.Context(), p, a)
				}
				if c.revised {
					w.Commit(p, "revised")
					now = w.Recorded("sto_1")
					shares()
				}
				result, err := json.Marshal(factory.Parcel{Report: engine.Report{Verdict: engine.Passed}, Now: &after})
				hosttest.Must(t, err)
				l := waiting()[0]
				l.ID, l.Result = 1, string(result)
				w.Share.Told(cloud.Beat{}, []cloud.Lease{l}, nil, func(int64) string { return "attic" }, unbarred)
				r = <-came
			}
			if r.Lost != "" || r.Now == nil || r.Now.ID != after.ID || c.commits == (after.ID == a.Revision.ID) {
				t.Fatalf("the report is %+v, and the step left %+v", r, after)
			}
			var refused engine.Refusal
			if err := w.Book.Finish(engine.Result{Item: a.Item, Visit: a.Visit, Attempt: a.Attempt, Revision: a.Revision.ID, After: r.Now, Report: r}, factory.Satelle); !errors.As(err, &refused) {
				t.Fatalf("the late report counts: %v", err)
			}
			w.GoesBack(t.Context(), p, engine.Action{Item: "sto_1", Revision: now})
			hosttest.Must(t, w.Unhold("sto_1", "now", hosttest.Conductor))
			if !c.unlooked {
				shares()
			}
			due, err := w.Book.Due()
			hosttest.Must(t, err)
			i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })
			if i < 0 || due[i].Revision.ID != now.ID || due[i].Attempt <= a.Attempt {
				t.Fatalf("due is %+v, and not a new attempt at %s", due, now.ID)
			}
			w.GoesAs("the story", due[i], "host 2", "")
			w.GoesAs("work that takes the story along", engine.Action{Item: "sto_2", Step: "first", Kind: engine.KindCommand,
				Carries: []engine.Carried{{Item: "sto_1", Revision: now}}}, "host 2", "")
		})
	}
}

func TestWhatOnlyABalancedMachineMayDoGoesThereBesideAFreeDedicatedOne(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{
		"workflows/tidy.toml":   hosttest.Tidy + "on = \"" + engine.OnMachine + "\"\n",
		"scripts/tidy":          "#!/bin/sh\n",
		"workflows/rules.toml":  "[can_run.roles]\norchestrator = []\nworker = [\"small\", \"tidy\"]\nsigner = [\"signed\"]\nheavy = [\"heavy\"]\n" + hosttest.OnlyRule,
		"workflows/signed.toml": strings.Replace(hosttest.OneStep, "\"small\"", "\"signed\"", 1),
		"workflows/heavy.toml":  strings.Replace(hosttest.OneStep, "\"small\"", "\"heavy\"", 1),
		factory.MachinesFile: "[machines.nut]\ncan_run = [\"orchestrator\", \"worker\", \"signer\"]\n[machines.desk]\ncan_run = [\"worker\", \"heavy\"]\n" +
			"[machines.attic]\ncan_run = [\"worker\"]\n",
	})
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_none", engine.Created{Title: "none"}, hosttest.Ann))
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 1, Type: engine.Dedicated}, "desk": {Items: 9}})
	tasks, err := w.StartSchedule("tidy", "host 1", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	hosttest.Must(t, err)
	step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindCommand}
	w.GoesAs("a step that each may do", step, "host 2", "")
	prime, signed, heavy, homeless, bound := step, step, step, step, step
	prime.Prime = true
	signed.Workflow, heavy.Workflow = "signed", "heavy"
	homeless.Item, homeless.Gate = "sto_none", "seen"
	bound.Item, bound.Workflow, bound.Gate = tasks[0], "tidy", "seen"
	w.GoesAs("a step for the prime", prime, "host 1", "")
	w.GoesAs("work for a role of the prime", signed, "host 1", "")
	w.GoesAs("work for a role of another balanced machine", heavy, "host 3", "")
	w.GoesAs("a gate of an item without a repository", homeless, "host 1", "")
	w.GoesAs("a gate of a task of one machine", bound, "host 1", "")
}

func TestServeStartsAndStopsNoMachineHoweverLongWorkWaits(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(1, hosttest.Somebody, map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n", "hire": "echo \"$SATELLE_REMOTE\" >> $stage/hired\n"})
	a := fl.Hosts[0]
	var set map[string]any
	a.Book.View(func(applied engine.Applied, _ engine.State) {
		text, err := json.Marshal(applied.Sets[applied.Current])
		hosttest.Must(t, err)
		hosttest.Must(t, json.Unmarshal(text, &set))
	})
	set["Remotes"] = map[string]any{"near": map[string]any{"Check": "hire", "Start": "hire", "Stop": "hire", "Most": 2, "Life": "2s", "Tries": 2, "Limited": true}}
	hosttest.Must(t, a.Book.Note(engine.OpApplied, "with-remotes", map[string]any{"Version": "with-remotes", "Set": set}, hosttest.Ann))
	for _, id := range []string{"rem_open", "rem_ending"} {
		hosttest.Must(t, a.Book.Note("remote.started", id, map[string]any{"Name": "near", "Version": "with-remotes", "Reason": "work waits"}, factory.Satelle))
		hosttest.Must(t, a.Book.Note("remote.joined", id, map[string]any{"Host": "host 7"}, factory.Satelle))
	}
	hosttest.Must(t, a.Book.Note("remote.ending", "rem_ending", map[string]any{"Reason": "it had no work"}, factory.Satelle))
	a.Put(map[string]string{factory.RemotesFile: hosttest.OldRemotes, "workflows/rules.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\nheavy = [\"heavy\"]\n" + hosttest.Seen,
		factory.MachinesFile: hosttest.Read(t, a.Root, filepath.Join(factory.Folder, factory.MachinesFile)) + fmt.Sprintf("[machines.%q]\ncan_run = [\"orchestrator\", \"worker\"]\n", a.FullName()), "workflows/heavy.toml": "name = \"heavy\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"})
	hosttest.Must(t, a.Book.Create("sto_heavy", engine.Created{Title: "heavy", Repository: "child", Workflow: "heavy"}, hosttest.Ann))
	a.Waits("sto_heavy", "waits for a machine that can run heavy")
	a.RaiseAt("sto_1")
	a.Until("the only machine is full", a.Started("sto_1"))
	a.RaiseAt("sto_2")
	a.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, "works on 1 of 1 items")
	for _, id := range []string{"sto_heavy", "sto_2"} {
		a.Until(id+" waits for long", func() bool { return a.WaitsSince(id, 3*time.Second) })
	}
	fl.OpenItem("sto_1", "sto_2")
	if hired, err := os.ReadFile(filepath.Join(fl.Folder, "hired")); err == nil {
		t.Errorf("a script of remotes.toml ran for %s", hired)
	}
	for id, want := range map[string][]string{"rem_open": {"remote.started", "remote.joined"}, "rem_ending": {"remote.started", "remote.joined", "remote.ending"}} {
		if got := hosttest.Operations(a.Events0(), id); !slices.Equal(got, want) {
			t.Errorf("of %s the ledger has %q, and not %q", id, got, want)
		}
	}
	if slices.ContainsFunc(a.Events0(), func(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "pool.") }) {
		t.Error("without a pool the ledger has a call of one")
	}
	if now, err := a.Status(t.Context()); err != nil || now.Pool != nil {
		t.Errorf("without a pool status shows %+v: %v", now.Pool, err)
	}
}
