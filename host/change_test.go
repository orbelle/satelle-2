package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAProgramThatBreaksDuringTheWaitLapsesNothing(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	open := filepath.Join(t.TempDir(), "open")
	w.Holds(open)
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\nchange_wait = \"1s\"\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
	w.ApplyNow()
	w.CheckPasses()
	raise := func(id string) {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	ended := func(id string) func() bool {
		return func() bool { it, err := w.Item(id); return err == nil && it.Ended }
	}
	raise("sto_1")
	r := w.Replaceable(1)
	r.Turn(r.Ctx)
	r.UntilDone("the step is at work", func() bool { return w.Counts("sto_1")[engine.OpStarted] == 1 })
	loop := r.Done
	r.Replace()
	hosttest.Must(t, r.Step(r.Ctx))
	if !r.F.Ends.Load() || r.Change == nil || r.Next != "satelle 2.9.2" || r.Until == nil {
		t.Fatalf("serve does not wait to change its program: %+v", r.Change)
	}
	raise("sto_2")
	r.UntilDone("the time is over", func() bool {
		hosttest.Must(t, r.Step(r.Ctx))
		return r.Change == nil
	})
	if r.F.Ends.Load() || r.Done != loop || w.Counts("sto_1")[engine.OpLapsed] != 0 || len(w.Held()[factory.Worker])+len(w.Held()[w.Me()]) == 0 {
		t.Fatalf("the wait was not taken back whole: %v\n%s", w.Counts("sto_1"), r.Said.String())
	}
	if said := r.Said.String(); !strings.Contains(said, "does not run") || !strings.Contains(said, "stays satelle 2.9.1") {
		t.Errorf("serve says\n%s", said)
	}
	hosttest.Write(t, open, "")
	r.UntilDone("both are done", func() bool { return ended("sto_1")() && ended("sto_2")() })
	for _, id := range []string{"sto_1", "sto_2"} {
		if n := w.Counts(id); n[engine.OpStarted] != 1 || n[engine.OpFinished] != 1 || n[engine.OpLapsed] != 0 {
			t.Errorf("the record of %s is %v", id, n)
		}
	}
	hosttest.Must(t, r.Step(r.Ctx))
	if r.Change != nil {
		t.Error("a program that was found not to run is asked again")
	}
}

func TestStatusFollowsAProgramThatIsReplacedDuringTheWait(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	r := w.Replaceable(9)
	w.Share.Tasks[1] = &factory.Task{Cancel: func() {}}
	for _, c := range []struct {
		program, next string
		takes         bool
	}{{hosttest.Takes, "satelle 2.9.2", true}, {"#!/bin/sh\ntest \"$*\" = version && echo satelle 2.9.3\n", "satelle 2.9.3", false}, {hosttest.Takes, "satelle 2.9.2", true}} {
		hosttest.Write(t, r.NextProgram, c.program)
		hosttest.Must(t, os.Chmod(r.NextProgram, 0o755))
		r.Replace()
		hosttest.Must(t, r.Step(r.Ctx))
		if now, err := w.Served(); err != nil || now.Change == nil || now.Next != c.next || now.Takes != c.takes {
			t.Errorf("serve.json says %+v, %v, and the program is %s", now.Change, err, c.next)
		}
	}
}

func TestALoopThatEndedForAProgramThatThenBreaksIsBegunAgain(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.CheckPasses()
	r := w.Replaceable(1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	r.Replace()
	r.Turn(ctx)
	go func() { done <- r.Run(ctx) }()
	r.UntilDone("serve says that it stays", func() bool { return strings.Contains(r.Said.String(), "stays satelle 2.9.1") })
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, hosttest.Ann))
	r.UntilDone("what is raised later is done", func() bool { it, err := w.Item("sto_1"); return err == nil && it.Ended })
	cancel()
	hosttest.Must(t, <-done)
}

func TestAHostThatStandsByBeginsNothingWhenTheChangeIsTakenBack(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	r := b.Replaceable(1)
	b.Role.Set(true, true, 0, time.Time{})
	stands := func() {
		t.Helper()
		if _, may := b.Role.May(); may || r.Done != nil {
			t.Errorf("a host that stands by works: %t %v\n%s", may, r.Done, r.Said.String())
		}
	}
	r.Turn(r.Ctx)
	stands()
	r.Replace()
	hosttest.Must(t, r.Step(r.Ctx))
	if r.Change != nil || r.F.Ends.Load() || !strings.Contains(r.Said.String(), "stays satelle 2.9.1") {
		t.Errorf("the change is not taken back: %+v\n%s", r.Change, r.Said.String())
	}
	stands()
	r.Turn(r.Ctx)
	stands()
	hosts, err := a.AskHosts(t.Context(), a.Server, "trial")
	hosttest.Must(t, err)
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime }); i < 0 || !hosts[i].This {
		t.Errorf("the prime lost its role: %+v", hosts)
	}

	left := b.Clone().Replaceable(9)
	left.Replace()
	if err := left.Step(left.Ctx); !errors.As(err, new(lead.Replaced)) {
		t.Errorf("a host where nothing runs does not go on at once: %v", err)
	}
	var kept factory.Served
	hosttest.Must(t, json.Unmarshal([]byte(hosttest.Read(t, left.F.Runtime(), "serve.json")), &kept))
	if kept.Change == nil || kept.Next != "satelle 2.9.2" {
		t.Errorf("what serve waits for is written as %+v", kept)
	}
}

func TestAHostThatStandsByEndsTheWorkItWasGivenBeforeItChangesItsProgram(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b, replace, over := fl.Shares()
	replace()
	b.Until("serve waits", func() bool { now, err := b.Status(t.Context()); return err == nil && now.Change != nil })
	a.RaiseAt("sto_3")
	a.Lists("sto_3", func(s work.Status) []factory.Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: it starts nothing new until it has changed its program")
	select {
	case err := <-over:
		t.Fatalf("serve did not wait for the work it was given: %v\n%s", err, b.Said.String())
	default:
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
	b.GoesOn(over)
	a.Until("the new program is given the third", func() bool { return a.Runs("sto_3") == "host 2" })
	for _, id := range []string{"sto_1", "sto_3"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		a.Until(id+" ends", func() bool { return a.Ended(id) })
		if n := a.Starts(id, "first"); n != 1 || len(a.Did(id, engine.OpLapsed)) != 0 {
			t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.Did(id, engine.OpLapsed))
		}
	}
}

func TestWhatAHostThatStandsByCutsOffLapsesAndIsStartedAgain(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		s := hosttest.MemorySite(t)
		s.Grace = "change_wait = \"1s\"\n"
		fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
		a, b, replace, over := fl.Shares()
		replace()
		b.GoesOn(over)
		a.Until("what was cut off has lapsed", func() bool { return len(a.Did("sto_2", engine.OpLapsed)) == 1 })
		for _, id := range []string{"sto_1", "sto_2"} {
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
		}
		for i, id := range []string{"sto_1", "sto_2"} {
			a.Until(id+" ends", func() bool { return a.Ended(id) })
			if n := a.Starts(id, "first"); n != i+1 || len(a.Did(id, engine.OpLapsed)) != i {
				t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.Did(id, engine.OpLapsed))
			}
		}
	})
}

func leasesOf(t *testing.T, s *hosttest.Site, where string) []string {
	t.Helper()
	return hosttest.Column(t, s.Owner, "SELECT id::text FROM cloud.leases WHERE "+where)
}

func TestAHostThatStandsByHandsItsAgentToTheNewProgram(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 2
	fl, a, b := s.Handing("", hosttest.Agents(""), nil)
	fl.Able("coder")
	a.Until("each has two places", func() bool {
		return !slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool { o, _ := a.OfferOf(h); return o.Items != 2 })
	})
	door := a.HoldsContent("the door.png", "a door")
	b.HoldsContent("the door.png", "a door")
	var goOn []func()
	of := map[string][]string{}
	for i := range 3 {
		id := fmt.Sprintf("sto_stand%d", i)
		goOn = append(goOn, a.Paused(id))
		hosttest.Must(t, a.Book.Create(id, engine.Created{Title: id, Repository: "child", Attachments: []ledger.Attachment{door}}, hosttest.Ann))
		a.AtWork(id)
		of[a.Runs(id)] = append(of[a.Runs(id)], id)
	}
	if len(of["host 1"]) != 2 || len(of["host 2"]) != 1 {
		t.Fatalf("the work is with %v", of)
	}
	id := of["host 2"][0]
	leases := leasesOf(t, s, "host = 2")
	leaves := b.Overhears(`"leaves":true`)
	r := b.HandsOver()
	if len(r.Work) != 1 || r.Work[0].Item != id {
		t.Fatalf("%+v was handed over", r.Work)
	}
	if l := r.Work[0].Lease; l == nil || fmt.Sprint(l.ID) != leases[0] {
		t.Errorf("the work is handed over under the lease %+v and not %s", l, leases[0])
	}
	reads := func(when string) {
		t.Helper()
		if data, err := os.ReadFile(b.CopiesFor(r.Work[0].Session)[0]); err != nil || string(data) != "a door" {
			t.Errorf("%s the agent reads %q of what came with its story: %v", when, data, err)
		}
	}
	reads("after the hand-over")
	b.ServeNext(hosttest.Takes)
	a.RaiseAt("sto_more")
	a.Until("another is done meanwhile", func() bool { return a.Ended("sto_more") })
	if who := a.Did("sto_more", engine.OpStarted)[0].Worker; who != "host 2" {
		t.Errorf("the free place was on host 2, and the work went to %s", who)
	}
	if now := leasesOf(t, s, "host = 2"); !slices.Contains(now, leases[0]) || leaves.Load() {
		t.Errorf("the lease was %v and is %v, and the hub was told that the host leaves: %v", leases, now, leaves.Load())
	}
	reads("under the new program")
	hosttest.Write(t, filepath.Join(b.WorkDir(id), "late"), "x\n")
	for _, let := range goOn {
		let()
	}
	for i := range 3 {
		a.Once(fmt.Sprintf("sto_stand%d", i))
	}
	b.NoCopies()
	it, err := a.Item(id)
	hosttest.Must(t, err)
	if got := hosttest.Git(t, a.Child, "show", it.Revision.ID+":late"); got != "x" || len(hosttest.Began(id)) != 1 {
		t.Errorf("the prime has %q of what the agent made, and it began %d times", got, len(hosttest.Began(id)))
	}
}

func TestAPrimeThatLosesItsRoleAfterTheHandOverGoesOn(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl, a, b := s.Handing("", hosttest.Agents(""), nil)
	fl.Able("coder")
	id := "sto_role"
	goOn := a.Paused(id)
	a.RaiseAt(id)
	pid := a.AtWork(id)
	a.Until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	if a.Runs(id) != "host 1" {
		t.Fatalf("the work is with %s", a.Runs(id))
	}
	leaves := a.Overhears(`"leaves":true`)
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
	a.Says("(machine 2) is prime under number")
	if leaves.Load() || hosttest.Dead(pid) {
		t.Errorf("the hub was told that the host leaves: %v, and the agent has ended: %v", leaves.Load(), hosttest.Dead(pid))
	}
	goOn()
	b.Once(id)
	if n := len(hosttest.Began(id)); n != 1 {
		t.Errorf("the agent began %d times", n)
	}
}

func TestACheckThatRunsHereStaysHereWhenWhatIsKnownHasRunOut(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl, a, b := s.Asking()
	a.Keeps("a-value-of-one-4712")
	b.Keeps("a-value-of-one-4712")
	a.Until("the prime knows it", func() bool {
		return !slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool { o, _ := a.OfferOf(h); return !slices.Contains(o.Has, factory.SecretOf("ONE")) })
	})
	a.RaiseAt("sto_1")
	a.Until("the check runs", func() bool { at, _ := os.ReadFile(filepath.Join(fl.Folder, "replies")); return len(at) > 0 })
	if at := hosttest.Read(t, fl.Folder, "replies"); !strings.HasPrefix(at, a.Root) {
		t.Fatalf("the check runs in %s", at)
	}
	r := a.HandsOver()
	r.Found[factory.SecretOf("ONE")] = factory.KeptFinding{Until: time.Now().Add(-time.Hour)}
	a.Rewrite(r)
	hosttest.Must(t, os.Remove(filepath.Join(filepath.Dir(a.Root), "one")))
	gives := a.Overhears(`"turn":1`)
	a.ServeNext(hosttest.Takes)
	a.Until("the new program is prime", func() bool { return strings.Count(a.Said.String(), "this machine is prime under number") == 2 })
	a.Until("it knows that the secret is gone", func() bool { return a.Able.Offer(nil).Lacks[factory.SecretOf("ONE")] != "" })
	fl.ChecksOnce(a)
	if gives.Load() {
		t.Error("the check was given to a host")
	}
}

func TestACheckOnAnotherHostIsAnsweredOnceWhenThePrimeChanges(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl, a, b := s.Asking()
	b.Keeps("a-value-of-one-4712")
	a.RaiseAt("sto_1")
	a.Until("the check runs", func() bool { at, _ := os.ReadFile(filepath.Join(fl.Folder, "replies")); return len(at) > 0 })
	if at := hosttest.Read(t, fl.Folder, "replies"); !strings.HasPrefix(at, b.Root) {
		t.Fatalf("the check runs in %s", at)
	}
	before := leasesOf(t, s, "turn = 1")
	if r := a.HandsOver(); len(r.Expected) != 1 || len(r.Work) != 0 {
		t.Errorf("%+v was handed over, and %+v is expected", r.Work, r.Expected)
	}
	a.ServeNext(hosttest.Takes)
	a.Until("the new program is prime", func() bool { return strings.Count(a.Said.String(), "this machine is prime under number") == 2 })
	a.Until("it waits for the answer", func() bool { a.Share.Mu.Lock(); defer a.Share.Mu.Unlock(); return len(a.Share.Errands) == 1 })
	if now := leasesOf(t, s, "turn = 1"); !slices.Equal(now, before) || len(now) != 1 {
		t.Errorf("the lease was %v and is %v", before, now)
	}
	fl.ChecksOnce(a)
}

func TestAColdReviewOnAHostThatStandsByKeepsItsSession(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	flows := hosttest.Agents("[gates.liked]\nreview = \"do\"\nagents = [\"coder\"]\n")
	flows["small.toml"] = strings.Replace(hosttest.AskedFlow, "asked", "liked", 1)
	fl, a, b := s.Handing("", flows, map[string]string{"small": "true\n"})
	fl.Able("coder")
	one, two := "sto_cold1", "sto_cold2"
	goOn := []func(){a.Paused(one), a.Paused(two)}
	a.RaiseAt(one)
	a.AtWork(one)
	a.RaiseAt(two)
	a.AtWork(two)
	r := b.HandsOver()
	if len(r.Work) != 1 || r.Work[0].Item != two || r.Work[0].Kind != engine.KindCold || r.Work[0].Session == "" {
		t.Fatalf("%+v was handed over", r.Work)
	}
	over, empty, reads := b.Runtime("sessions", "over", "repositories"), b.Runtime("sessions", "over", "start"), filepath.Join(b.SessionDir(r.Work[0].Session), "repositories")
	hosttest.Must(t, errors.Join(os.MkdirAll(over, 0o700), os.MkdirAll(empty, 0o700)))
	b.ServeNext(hosttest.Takes)
	b.Until("the files of a reader that is over are removed", func() bool { return !factory.Exists(over) && !factory.Exists(empty) })
	if !factory.Exists(filepath.Join(reads, "child")) {
		t.Error("the reader that goes on has lost the files of the repositories")
	}
	for _, let := range goOn {
		let()
	}
	a.Once(two)
	named := false
	for _, e := range a.Events0() {
		named = named || e.Subject == two && e.Operation == engine.OpFinished && strings.Contains(e.Evidence, r.Work[0].Session)
	}
	if n := len(hosttest.Began(two)); n != 1 || !named {
		t.Errorf("the review was begun %d times, and its session is named: %v", n, named)
	}
	if factory.Exists(filepath.Join(b.SessionDir(r.Work[0].Session), "checkout")) {
		t.Error("the files that were reviewed are still there")
	}
	if factory.Exists(reads) {
		t.Error("the files of the repositories are still there")
	}
}

func TestAProgramThatBreaksAtTheLastMomentLeavesThePrimeAsItWas(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, hosttest.AgentWork())
	asked := filepath.Join(t.TempDir(), "asked")
	goOn := m.Paused("sto_last1")
	m.ServeNext("#!/bin/sh\ntest \"$*\" != \"version --takes\" || { echo 1 2; exit; }\necho x >> " + asked + "\ntest $(wc -l < " + asked + ") -le 1 && echo satelle 2.9.2\n")
	m.RaiseAt("sto_last1")
	pid := m.AtWork("sto_last1")
	m.Replace()
	m.Says("stays satelle 2.9.1")
	m.RaiseAt("sto_last2")
	m.Once("sto_last2")
	if said := m.Said.String(); !strings.Contains(said, "which takes over what runs") || strings.Contains(said, "is handed over") || factory.Exists(m.Runtime(factory.HandedFile)) || hosttest.Dead(pid) {
		t.Errorf("serve says\n%s", said)
	}
	goOn()
	m.Once("sto_last1")
}

func TestWorkThatWaitsForTheGitRemoteOrTheHubGoesWithTheChange(t *testing.T) {
	testutil.Beside(t)
	for _, c := range []struct {
		name  string
		away  func(fl *hosttest.Fleet, b *hosttest.Member, away bool)
		waits func(b *hosttest.Member) bool
		right func(b *hosttest.Member, r factory.Handover) bool
	}{
		{"the git remote", func(fl *hosttest.Fleet, _ *hosttest.Member, away bool) {
			from, to := fl.Bare, fl.Bare+"-away"
			if !away {
				from, to = to, from
			}
			hosttest.Must(fl.T, os.Rename(from, to))
		}, func(b *hosttest.Member) bool {
			return len(b.Share.Hands) == 1 && b.Share.Hands[0].Phase == factory.Pushing
		}, func(b *hosttest.Member, r factory.Handover) bool {
			e := r.Work[0]
			return e.Parcel != nil && e.Parcel.Now != nil && e.Parcel.Report.Verdict == engine.Passed && !e.Since.IsZero() && e.Process == nil &&
				e.Parcel.Now.ID == hosttest.Git(b.T, b.WorkDir("sto_2"), "rev-parse", "HEAD")
		}},
		{"the hub", func(_ *hosttest.Fleet, b *hosttest.Member, away bool) { b.Cut.Store(away) }, func(b *hosttest.Member) bool {
			for _, t := range b.Share.Tasks {
				return t.Result != ""
			}
			return false
		}, func(_ *hosttest.Member, r factory.Handover) bool {
			return len(r.Work) == 0 && len(r.Results) == 1 && r.Results[0].Result != ""
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl, a, b := s.Handing("", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
			for _, id := range []string{"sto_1", "sto_2"} {
				a.RaiseAt(id)
				a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
			}
			c.away(fl, b, true)
			hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
			b.Until("the result waits", func() bool {
				b.Share.Mu.Lock()
				defer b.Share.Mu.Unlock()
				return c.waits(b)
			})
			if r := b.HandsOver(); !c.right(b, r) {
				t.Fatalf("%+v was handed over", r)
			}
			b.ServeNext(hosttest.Takes)
			c.away(fl, b, false)
			a.Once("sto_2")
			if got := hosttest.Read(t, fl.Folder, "sto_2"); got != "start\n" {
				t.Errorf("the script ran as %q", got)
			}
			hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
			a.Once("sto_1")
		})
	}
}

func TestAHostIsGivenWorkBeforeItHasLookedAtItselfAgain(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl, a, b := s.Handing("secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", hosttest.Agents(""),
		map[string]string{"one": "[ ! -e $stage/hang ] || { touch $stage/hangs; while [ -e $stage/hang ]; do sleep 0.1; done; }\necho a-value-of-one-4712\n"})
	fl.Able("coder")
	goOn := a.Paused("sto_look1")
	a.RaiseAt("sto_look1")
	a.AtWork("sto_look1")
	r := b.HandsOver()
	r.Found[factory.SecretOf("ONE")] = factory.KeptFinding{Until: time.Now().Add(-time.Hour)}
	b.Rewrite(r)
	hosttest.Write(t, filepath.Join(fl.Folder, "hang"), "")
	b.ServeNext(hosttest.Takes)
	b.Until("the command hangs", func() bool { return factory.Exists(filepath.Join(fl.Folder, "hangs")) })
	a.RaiseAt("sto_look2")
	a.Once("sto_look2")
	if who := a.Did("sto_look2", engine.OpStarted)[0].Worker; who != "host 2" {
		t.Errorf("the work went to %s", who)
	}
	hosttest.Must(t, os.Remove(filepath.Join(fl.Folder, "hang")))
	goOn()
	a.Once("sto_look1")
}
func TestAProgramThatIsStillHeldOpenIsAskedAgain(t *testing.T) {
	testutil.Beside(t)
	path := hosttest.Installed(t, "satelle 2.9.2")
	open, err := os.OpenFile(path, os.O_WRONLY, 0)
	hosttest.Must(t, err)
	defer open.Close()
	time.AfterFunc(5*factory.Between, func() { open.Close() })
	if said, err := factory.VersionOf(t.Context(), path); said != "satelle 2.9.2" || err != nil {
		t.Errorf("it says %q, %v", said, err)
	}
}

func TestAProgramThatAnswersLateIsTaken(t *testing.T) {
	testutil.Beside(t)
	for name, script := range map[string]string{
		"it says its version late":       "sleep 3\necho satelle 2.9.2\n",
		"a child of it holds its output": "sleep 0.5 &\necho satelle 2.9.2\n",
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			program := filepath.Join(t.TempDir(), "satelle")
			hosttest.Write(t, program, "#!/bin/sh\n"+script)
			hosttest.Must(t, os.Chmod(program, 0o755))
			if said, err := factory.VersionOf(t.Context(), program); err != nil || said != "satelle 2.9.2" {
				t.Errorf("AC1: it says %q, %v", said, err)
			}
		})
	}
}
