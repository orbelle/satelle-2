package lead_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestASecondHostJoinsWithTheLedgerOfTheHubAndAnotherLedgerIsRefusedUntouched(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Events(1100)
	a := s.Member(w, false)
	_, err := a.Join(t.Context(), a.Server, "")
	hosttest.Must(t, err)
	hosttest.Must(t, a.Send(t.Context()))

	b := s.Member(w.Clone(), false)
	j, err := b.Join(t.Context(), b.Server, "")
	if err != nil || j.Unsent != 0 || len(j.Hosts) != 2 || !slices.Equal(b.Events0(), a.Events0()) {
		t.Fatalf("AC1: %+v %v, and %d events of %d", j, err, len(b.Events0()), len(a.Events0()))
	}
	if now, err := b.Status(t.Context()); err != nil || now.Name != "trial" {
		t.Errorf("AC1: the ledger that was fetched is not used: %+v %v", now, err)
	}

	other := s.Member(w.Clone(), false)
	other.ApplyNow()
	other.Events(3)
	short := s.Member(w.Clone(), false)
	hosttest.Must(t, short.Store.Append(a.Events0()[:700]))
	altered := s.Member(w.Clone(), false)
	hosttest.Must(t, short.Book.Follow())
	refused := func(m *hosttest.Member, want string) {
		t.Helper()
		before := m.Events0()
		_, err := m.Join(t.Context(), m.Server, "")
		hosttest.Holds(t, err, want)
		if j, err := m.Joined(); j != nil || err != nil || !slices.Equal(m.Events0(), before) {
			t.Errorf("AC1: a host that was refused was changed: %+v %v", j, err)
		}
		if hosts, err := a.AskHosts(t.Context(), a.Server, "trial"); err != nil || len(hosts) > 3 {
			t.Errorf("AC1: a host that was refused is one of the factory's: %+v %v", hosts, err)
		}
	}
	refused(other, "another factory has joined as trial")
	_, err = short.Join(t.Context(), short.Server, "")
	if err != nil || !slices.Equal(short.Events0(), a.Events0()) {
		t.Errorf("AC1: a host with the first events of the ledger: %v", err)
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.events SET event = replace(event, '\"noted\"', '\"altered\"') WHERE sequence = 900")
	refused(altered, "hash does not match its content")
}

func TestAMachineWithoutServeListsWhatThePrimeLacks(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Lacking()
	a.ServeNow()
	a.Says("this machine is prime under number")
	const why = "waits for its files at revision aaaaaaaaaaaa, which the lead does not hold: nut did the last work on them"
	a.Until("status lists it on the other machine", func() bool {
		_, _, lines := b.ListedAs("sto_1")
		return len(lines["orchestrator"]) == 1 && lines["orchestrator"][0].What == why && len(lines["waits"]) == 0
	})
	if offers := b.OfferedOf("sto_1"); len(offers) != 1 || offers[0].Title != why {
		t.Errorf("what waits for the orchestrator there is %+v", offers)
	}
	j, err := b.Membership()
	hosttest.Must(t, err)
	if o, _ := work.Waits(j.Hosts); len(o.Files) != 0 {
		t.Errorf("what it kept of the prime says already that it lacks %v", o.Files)
	}
}

func TestTheOthersStandByFollowTheLedgerAndGoOnWhenThePrimeLeaves(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	a.RaiseAt("sto_1")
	a.Until("the prime does the work", func() bool { return a.Ended("sto_1") })
	b.Until("the other host has the ledger", func() bool { return b.Ended("sto_1") })
	hosttest.Holds(t, b.MayChange(t.Context(), "story new"), "(machine 1) is prime for this factory")
	hosttest.Must(t, a.MayChange(t.Context(), "story new"))
	now, err := b.Status(t.Context())
	if err != nil || !slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool { return h.Prime && !h.This && h.Signed == cloud.ByPerson }) || len(now.Joined.Hosts) != 2 {
		t.Errorf("AC6: %+v %v", now.Joined, err)
	}
	a.Stop()
	b.Says("this machine is prime under number")
	now, err = b.Status(t.Context())
	hosttest.Must(t, err)
	seen := map[bool]time.Time{}
	for _, h := range now.Joined.Hosts {
		seen[h.Prime && h.This] = h.Seen
	}
	if took := seen[true].Sub(seen[false]); len(seen) != 2 || took > 10*time.Second {
		t.Errorf("AC4: by the clock of the hub a prime that left was followed after %s: %+v", took, now.Joined.Hosts)
	}
	b.RaiseAt("sto_2")
	b.Until("the next prime does the work", func() bool { return b.Ended("sto_2") })
	if n := strings.Count(strings.Join(hosttest.Operations(b.Events0(), "sto_1"), " "), engine.OpStarted); n != 1 {
		t.Errorf("AC4: a finished step was done %d times", n)
	}
	hosttest.Holds(t, a.MayChange(t.Context(), "apply"), "(machine 2) is prime for this factory")
	hosttest.Must(t, b.HandBack(t.Context()))
	a.ServeNow()
	b.Says("it hands over to a machine that comes first")
	hosttest.Holds(t, b.MayChange(t.Context(), "story new"), "story new is refused here")
	a.Until("the other host is prime again", func() bool { return strings.Count(a.Said.String(), "this machine is prime under number") == 2 })
}

func TestTwoMachinesNeverLeadAtOnceWhileTheirServerMovesToOneAddress(t *testing.T) {
	testutil.Beside(t)
	stage := cloudtest.On(t, cloudtest.Migrated(t))
	hub := stage.StartHub()
	s := &hosttest.Site{Stage: stage, T: t, Address: hub.URL, Line: "satelle test"}
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	a, deployA := s.Movable(w, s.Address)
	b, deployB := s.Movable(w.Clone(), s.Address)
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	hosttest.NeverBothLead(t, a, b)
	listens := func(m *hosttest.Member) {
		t.Helper()
		m.Until("its connection for notices is open where it calls", m.ListensWhereItCalls)
	}
	listens(a)
	listens(b)
	moves := func(m *hosttest.Member, deploy func(string) string) {
		t.Helper()
		deploy(m.Server)
		if now, err := client.Moved(t.Context(), m.Server); err != nil || now.Hub != m.Server {
			t.Fatalf("after the move the machine asks %q and not %q: %v", now.Hub, m.Server, err)
		}
	}
	ends := func(id string, leads, follows *hosttest.Member) {
		t.Helper()
		leads.RaiseAt(id)
		leads.Until("the machine that leads does "+id, func() bool { return leads.Ended(id) })
		follows.Until("the other machine follows "+id, func() bool { return follows.Ended(id) })
	}
	moves(a, deployA)
	ends("sto_1", a, b)
	hosttest.Must(t, a.HandBack(t.Context()))
	b.Says("this machine is prime under number")
	ends("sto_2", b, a)
	moves(b, deployB)
	listens(a)
	listens(b)
	hub.Close()
	ends("sto_3", b, a)
}

func TestMachinesThatServeMoveToAHubAndBackWhileAStepRuns(t *testing.T) {
	testutil.Beside(t)
	stage := cloudtest.On(t, cloudtest.Migrated(t))
	hub := stage.StartHub()
	s := &hosttest.Site{Stage: stage, T: t, Address: hub.URL, Line: "satelle test", Moves: true}
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	held := func(first, second string) {
		t.Helper()
		for i, id := range []string{first, second} {
			a.RaiseAt(id)
			a.Until(id+" runs", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
			if who, want := a.Runs(id), fmt.Sprintf("host %d", i+1); who != want {
				t.Fatalf("%s runs at %q, and not at %q", id, who, want)
			}
		}
	}
	named := func(address func(*hosttest.Member) string) {
		t.Helper()
		var wants []client.SignIn
		for i, m := range fl.Hosts {
			want, err := client.SignedIn(m.Server)
			hosttest.Must(t, err)
			want.Hub = address(m)
			wants = append(wants, want)
			s.Deploys[i](want.Hub)
		}
		testutil.AwaitFor(t, 2*time.Minute, "both machines work at the address that is named, with the same sign-in", func() bool {
			for i, m := range fl.Hosts {
				if now, err := client.SignedIn(m.Server); err != nil || now != wants[i] {
					return false
				}
			}
			return true
		}, func() string { return a.Said.String() + b.Said.String() })
		for _, m := range fl.Hosts {
			m.Until("its connection for notices is open where it calls", m.ListensWhereItCalls)
		}
	}
	end := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
		}
		for i, id := range ids {
			for _, m := range fl.Hosts {
				m.Until(id+" ends", func() bool { return m.Ended(id) })
			}
			starts := slices.DeleteFunc(a.Did(id, engine.OpStarted), func(x engine.Action) bool { return x.Step != "first" })
			if want := fmt.Sprintf("host %d", i+1); len(starts) != 1 || starts[0].Worker != want {
				t.Errorf("the step of %s was not started once at %s: %+v", id, want, starts)
			}
			done := 0
			for _, e := range a.Events0() {
				if e.Subject == id && e.Station == "first" && e.Operation == engine.OpFinished {
					done++
				}
			}
			if lapsed := a.Did(id, engine.OpLapsed); done != 1 || len(lapsed) != 0 {
				t.Errorf("the step of %s was finished %d times, and lapsed: %+v", id, done, lapsed)
			}
		}
		a.Until("every event is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	}

	held("sto_1", "sto_2")
	named(func(*hosttest.Member) string { return hub.URL })
	for _, m := range fl.Hosts {
		m.Cut.Store(true)
	}
	end("sto_1", "sto_2")
	for _, m := range fl.Hosts {
		m.Cut.Store(false)
	}
	held("sto_3", "sto_4")
	named(func(m *hosttest.Member) string { return m.Server })
	hub.Close()
	end("sto_3", "sto_4")

	const leads = "this machine is prime under number"
	if n := strings.Count(a.Said.String(), leads); n != 1 || strings.Contains(b.Said.String(), leads) {
		t.Errorf("the prime changed in a move: the first machine led %d times, and the other said\n%s", n, b.Said.String())
	}
}

func TestAMachineThatServesSaysThatAnAddressIsNotSafeAndWorksOn(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	m, deploy := s.Movable(w, "")
	was, err := client.SignedIn(m.Server)
	hosttest.Must(t, err)
	deploy("http://hub.example")
	m.ServeNow()
	m.Says("the address that " + m.Server + " gives is not kept: the address of the hub, \"http://hub.example\": it must be https")
	if now, err := client.SignedIn(m.Server); err != nil || now != was || now.Hub != m.Server {
		t.Errorf("the machine works at %q, or its sign-in is another one: %v", now.Hub, err)
	}
	m.RaiseAt("sto_1")
	m.Until("it works on", func() bool { return m.Ended("sto_1") })
}

func TestAMachineThatWasOffSinceBeforeTheHubWorksThereAndSendsWhatItHolds(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	m, deploy := s.Movable(w, "")
	m.RaiseAt("sto_1")
	want, err := client.SignedIn(m.Server)
	hosttest.Must(t, err)
	if j, err := m.Joined(); err != nil || j.Unsent == 0 || want.Hub != m.Server {
		t.Fatalf("the machine works at %q and holds %+v: %v", want.Hub, j, err)
	}

	s.Parted = true
	deploy(s.Address)
	_, err = want.Head(t.Context(), "trial")
	if client.Status(err) != http.StatusMisdirectedRequest || !strings.Contains(err.Error(), s.Address) {
		t.Errorf("at the old address the machine is answered %v", err)
	}
	want.Hub = s.Address
	m.ServeNow()
	testutil.AwaitFor(t, 2*time.Minute, "the machine leads at the hub with its old sign-in, and the hub has every event", func() bool {
		now, err := client.SignedIn(m.Server)
		if err != nil || now != want {
			return false
		}
		_, leads := m.Role.May()
		j, err := m.Joined()
		if err != nil || !leads || j.Unsent != 0 || !m.Ended("sto_1") {
			return false
		}
		sent, err := want.Events(t.Context(), "trial", 0)
		return err == nil && slices.Equal(sent, m.Events0())
	}, m.Said.String)
}

func TestAPrimeThatIsCutOffStartsNothingNewAndNothingItDidIsDroppedWithoutAWord(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	a.Until("both hold every event", func() bool {
		j, _ := a.Joined()
		return j.Unsent == 0 && slices.Contains(hosttest.Operations(a.Events0(), ""), engine.OpRunningTaken) && slices.Equal(a.Events0(), b.Events0())
	})
	s.CutsOffPrime(a)
	a.RaiseAt("sto_1")
	s.EndsCutOff(a, "sto_1")
	a.Role.Set(false, true, 1, time.Now())
	a.RaiseAt("sto_2")
	time.Sleep(4 * factory.Every)
	if did := hosttest.Operations(a.Events0(), "sto_2"); slices.Contains(did, engine.OpStarted) {
		t.Fatalf("AC5: something new was started after its time: %v", did)
	}
	lost := a.Events0()[len(b.Events0()):]
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
	b.Says("this machine is prime under number")
	b.RaiseAt("sto_3")
	b.Until("the next prime works", func() bool { return b.Ended("sto_3") })
	a.Cut.Store(false)
	a.Says("(machine 2) is prime under number")
	var said []share.SetAside
	b.Until("the ledger names what was set aside", func() bool {
		said = nil
		for _, e := range b.Events0() {
			if e.Operation == factory.OpAside {
				var one share.SetAside
				hosttest.Must(t, json.Unmarshal([]byte(e.Evidence), &one))
				said = append(said, one)
			}
		}
		return len(said) != 0
	})
	a.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) && a.Ended("sto_3") })
	time.Sleep(6 * time.Second)
	files, _ := filepath.Glob(a.Runtime(factory.AsideFile + "*"))
	if len(files) != 1 || len(said) != 1 || said[0].File != files[0] || said[0].Events != len(lost) || !strings.Contains(said[0].Host, "(machine 1)") || !strings.Contains(said[0].Reason, "events of m1 never reached") {
		t.Fatalf("AC5: %d events were lost, the files are %v, and the ledger says %+v", len(lost), files, said)
	}
	if n := strings.Count(strings.Join(hosttest.Operations(b.Events0(), ""), " "), factory.OpAside); n != 1 {
		t.Errorf("AC5: %d events name one file", n)
	}
	data, err := os.ReadFile(files[0])
	hosttest.Must(t, err)
	var kept []ledger.Event
	for line := range strings.Lines(string(data)) {
		var e ledger.Event
		hosttest.Must(t, json.Unmarshal([]byte(line), &e))
		kept = append(kept, e)
	}
	if !slices.Equal(kept, lost) {
		t.Errorf("AC5: the file holds %d events of %d", len(kept), len(lost))
	}
	if _, err := a.Item("sto_1"); err == nil {
		t.Error("AC5: what was set aside is still in the ledger")
	}
	_, err = a.Store.DB.Exec("DELETE FROM events")
	hosttest.Holds(t, err, "append only")
}

func TestAHostThatJoinedUnderTheReleaseBeforeAndIsTheOnlyOneGoesOnWithAndWithoutTheHub(t *testing.T) {
	testutil.Beside(t)
	d := cloudtest.Before(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	first, err := w.Store.Read(0)
	hosttest.Must(t, err)
	cloudtest.Hold(t, d.Owner, 1, first)
	d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0)).Close()
	s := hosttest.NewSite(t, d)
	m := &hosttest.Member{Trial: w, Server: "http://127.0.0.1:2"}
	hosttest.Write(t, w.Runtime("joined.json"), `{"Server":"http://127.0.0.1:2","Name":"trial","Sent":1}`)
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "satelle", "sign-ins", url.PathEscape(m.Server)+".json")
	keep := func(hub string) {
		hosttest.Write(t, file, `{"server":"`+m.Server+`","hub":"`+hub+`","principal":"ann","token":"the token of v2.3.4"}`)
	}
	keep("http://127.0.0.1:2")
	m.ServeNow()
	m.Says("the hub does not say which machine is prime")
	m.RaiseAt("sto_1")
	hosttest.Must(t, m.MayChange(t.Context(), "story new"))
	m.Until("it works without the hub", func() bool { return m.Ended("sto_1") })
	keep(s.Address)
	m.Until("the ledger is sent", func() bool { j, err := m.Joined(); return err == nil && j.Unsent == 0 })
	m.Says("this machine is prime under number")
	m.RaiseAt("sto_2")
	m.Until("it goes on", func() bool { return m.Ended("sto_2") })
}

func TestWorkWhoseCommitsAreOnAnotherHostWaitsUntilTheyAreFetched(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	c := w.Clone()
	p := w.Story("sto_1", "child")
	hosttest.Write(t, filepath.Join(p.Dir, "new"), "x\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "New")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	hosttest.Must(t, c.Store.Append(events))
	hosttest.Must(t, c.Book.Follow())
	_, err = c.Revision(t.Context(), "sto_1")
	hosttest.Holds(t, err, "which this machine does not hold")
	due, err := c.Book.Due()
	hosttest.Must(t, err)
	for _, others := range []int{0, 1} {
		c.Count("sto_2", others)
		c.Count("sto_3", others)
		if why, full := c.Room(t.Context(), due[0]); full || !strings.Contains(why, "fetch it from the machine") {
			t.Errorf("the work does not wait for its commits: %q, %t", why, full)
		}
		c.Count("sto_2", -others)
		c.Count("sto_3", -others)
	}
	hosttest.Git(t, c.Child, "fetch", "--quiet", w.Child, "satelle/sto_1")
	why, _ := c.Room(t.Context(), due[0])
	if r, err := c.Revision(t.Context(), "sto_1"); err != nil || r.ID != w.RevisionOf("sto_1").ID || why != "" {
		t.Errorf("the work does not go on from its commits: %+v %v %q", r, err, why)
	}
}

func TestAHostWithoutTheAppliedCommitIsNotPrimeUntilItHasIt(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	url := strings.TrimSpace(hosttest.Git(t, b.Root, "remote", "get-url", "origin"))
	hosttest.Git(t, b.Root, "remote", "remove", "origin")
	hosttest.Write(t, filepath.Join(a.Root, factory.Folder, "scripts", "small"), "#!/bin/sh\necho it is still so\n")
	hosttest.Git(t, a.Root, "commit", "--quiet", "--all", "-m", "Again")
	a.ApplyNow()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	b.Until("the other host has the ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
	a.Stop()
	b.Says("no machine is prime now")
	b.Says("this machine cannot work until it is")
	time.Sleep(2 * factory.Again)
	if strings.Contains(b.Said.String(), "this machine is prime under number") {
		t.Fatalf("AC4: a host that cannot work is prime:\n%s", b.Said.String())
	}
	hosttest.Holds(t, b.MayChange(t.Context(), "story new"), "no machine is prime now")
	hosttest.Git(t, b.Root, "remote", "add", "origin", url)
	b.Hasten()
	b.Says("this machine is prime under number")
	b.RaiseAt("sto_1")
	b.Until("it works once it has the commit", func() bool { return b.Ended("sto_1") })

	hosttest.Must(t, b.SetJoined(func(j *factory.Membership) *factory.Membership { j.Until = time.Time{}; return j }))
	hosttest.Holds(t, b.MayChange(t.Context(), "story new"), "has not taken the factory over yet")
}

func TestAHostThatCannotTakeTheFactoryOverActsAsPrimeAtNoTimeAndGivesTheRoleBack(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	hosttest.Git(t, b.Root, "remote", "remove", "origin")
	hosttest.Write(t, filepath.Join(a.Root, factory.Folder, "scripts", "small"), "#!/bin/sh\necho it is still so\n")
	hosttest.Git(t, a.Root, "commit", "--quiet", "--all", "-m", "Again")
	a.ApplyNow()
	a.Stop()
	var fetches, early atomic.Int32
	asked := func(r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == cloud.EventsPath {
			fetches.Add(1)
			if _, may := b.Role.May(); may {
				early.Add(1)
			}
		}
	}
	b.Asked.Store(&asked)
	b.ServeNow()
	b.Says("this machine cannot work until it is")
	b.Until("a host that cannot work gives the role back", func() bool {
		hosts, err := a.AskHosts(t.Context(), a.Server, "trial")
		hosttest.Must(t, err)
		return !slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	})
	if _, may := b.Role.May(); may || fetches.Load() == 0 || early.Load() != 0 {
		t.Errorf("AC2: it may act: %t, and it might %d times of %d before it had the ledger", may, early.Load(), fetches.Load())
	}
}

func TestWhatWasLeftHalfDoneWhenTheLedgerWasFetchedIsDoneNextTime(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	a.RaiseAt("sto_1")
	a.Until("it is done and sent", func() bool { j, err := a.Joined(); return err == nil && a.Ended("sto_1") && j.Unsent == 0 })
	a.Stop()
	at, err := client.SignedIn(b.Server)
	hosttest.Must(t, err)
	head, err := at.Head(t.Context(), "trial")
	hosttest.Must(t, err)
	follow := func() error {
		j, err := b.Membership()
		hosttest.Must(t, err)
		return b.Follow(t.Context(), at, j, head, false, func() bool { return false })
	}
	part := b.Runtime("joined.part")
	hosttest.Must(t, os.MkdirAll(part, 0o700))
	if err := follow(); err == nil {
		t.Fatal("what was fetched is noted though it cannot be written")
	}
	hosttest.Must(t, os.Remove(part))
	hosttest.Must(t, follow())
	if j, err := b.Membership(); err != nil || j.Sent != head.Sequence {
		t.Errorf("the host does not note what the hub holds: %+v %v", j, err)
	}

	late := s.Member(a.Clone(), false)
	_, err = late.Join(t.Context(), late.Server, "")
	hosttest.Must(t, err)
	a.RaiseAt("sto_2")
	hosttest.Must(t, late.Store.Append(a.Events0()[len(late.Events0()):]))
	events := late.Events0()
	last := events[len(events)-1]
	j, err := late.Membership()
	hosttest.Must(t, err)
	hosttest.Must(t, late.Follow(t.Context(), at, j, cloud.Head{Sequence: last.Sequence, Hash: last.Hash}, true, func() bool { return false }))
	if _, err := late.Item("sto_2"); err != nil {
		t.Errorf("the book does not follow the ledger that is there: %v", err)
	}
}

func TestAnotherPrimeRecordsAnUnchangedAgentNoSecondTime(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.PairOf(hosttest.WithAgents(t))
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	a.Counts(1, 4)
	a.Counts(2, 4)
	a.Stop()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET seen = clock_timestamp() + interval '1 hour' WHERE host = 1")
	b.Says("this machine is prime under number")
	b.RaiseAt("sto_1")
	b.Until("the next prime works", func() bool { return b.Ended("sto_1") })
	time.Sleep(2 * factory.Every)
	b.TellsStates(1, cloud.Working)
	b.TellsStates(2, cloud.Working)
}

func TestAFactoryThatJoinsEndsWhatItRecordedAlone(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.WithAgents(t)
	w.ApplyNow()
	m := s.Member(w, false)
	m.ServeNow()
	m.Counts(0, 4)
	m.Stop()
	_, err := m.Join(t.Context(), m.Server, "")
	hosttest.Must(t, err)
	m.ServeNow()
	m.Counts(0, 8)
	m.Counts(1, 4)
	time.Sleep(factory.Again + 2*factory.Every)
	m.TellsStates(0, cloud.Working, cloud.Unchecked)
	m.TellsStates(1, cloud.Working)
}

func TestThePrimeRecordsAMachineThatIsGoneOnce(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.PairOf(hosttest.WithAgents(t))
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	a.Counts(1, 4)
	a.Counts(2, 4)
	b.Stop()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET seen = clock_timestamp() - interval '1 minute' WHERE host = 2")
	a.Counts(2, 8)
	time.Sleep(factory.Again + 2*factory.Every)
	a.TellsStates(1, cloud.Working)
	a.TellsStates(2, cloud.Working, cloud.Unchecked)
}

func TestTheLoadReachesTheHubOutsideTheLedger(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	m := s.Member(w, false)
	_, err := m.Join(t.Context(), m.Server, "")
	hosttest.Must(t, err)
	m.ServeNow()
	m.Until("the hub has the load", func() bool {
		hosts, err := m.AskHosts(t.Context(), m.Server, "trial")
		hosttest.Must(t, err)
		l := hosts[0].Load()
		return l != nil && l.Number == 2 && l.Most == 2 && strings.HasPrefix(l.Why, "all is within the limits") && len(l.Measures) == 8 && l.Measures[0].Name == factory.CpuUse
	})
	for _, e := range m.Events0() {
		if strings.Contains(e.Evidence, factory.CpuUse) || strings.Contains(e.Evidence, "within the limits") {
			t.Errorf("the ledger holds the load: %+v", e)
		}
	}
}

func TestThePrimeKnowsOfASessionOnAMachineThatStandsBy(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.AttendedPair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	if now := a.Attended(); now.There || now.Heard != nil {
		t.Fatalf("before a session was heard the prime says %+v", now)
	}
	at := time.Now()
	hosttest.Must(t, b.HearSession(at))
	a.Until("the prime knows of the session", func() bool { now := a.Attended(); return now.There && now.Heard.Equal(at) })
}

func TestTheNextPrimeGoesByWhatWasLastHeardOfASession(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.AttendedPair()
	at := time.Now().Add(-30 * time.Minute)
	hosttest.Must(t, a.HearSession(at))
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	b.Until("the other machine keeps when the session was heard", func() bool {
		heard, err := b.SessionHeard()
		hosttest.Must(t, err)
		return heard.Equal(at)
	})
	a.Stop()
	cloudtest.Exec(t, s.Owner, "DELETE FROM cloud.credentials WHERE id = 1")
	b.Says("this machine is prime under number")
	b.Until("the machine before is gone at the hub", func() bool {
		hosts, err := b.AskHosts(t.Context(), b.Server, "trial")
		hosttest.Must(t, err)
		return len(hosts) == 1
	})
	if now := b.Attended(); !now.There || !now.Heard.Equal(at) {
		t.Errorf("of a session heard at %s the next prime says %+v", at, now)
	}
}

func TestTheNextPrimeGoesByASessionHeardOnAMachineThatHasLeftTheList(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.AttendedPair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	s.OnlyWorks(a, 2, "attic")
	a.Stop()
	b.Says("this machine is prime under number")
	at := time.Now().Add(-30 * time.Minute)
	hosttest.Must(t, b.HearSession(at))
	b.Until("the hub has when the session was heard", func() bool {
		hosts, err := a.AskHosts(t.Context(), a.Server, "trial")
		hosttest.Must(t, err)
		return slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.ID == 2 && h.SessionHeard().Equal(at) })
	})
	b.Stop()
	s.Silent(11*time.Minute, 2)
	if a.ListsMachine(2) {
		t.Fatal("the machine is still listed")
	}
	a.ServeNow()
	a.Until("the next prime knows of the session", func() bool { now := a.Attended(); return now.There && now.Heard.Equal(at) })
}

func TestAMachineForWorkActsAsTheOrchestratorOnlyWhileItIsPrime(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	person := s.Member(w, false)
	_, err := person.Join(t.Context(), person.Server, "")
	hosttest.Must(t, err)
	work, _ := s.ForWork(w.Clone())
	_, err = work.Join(t.Context(), work.Server, "")
	hosttest.Must(t, err)
	device := s.Member(w.Clone(), true)
	keyed, _ := s.WithKey(w.Clone(), false)
	for _, m := range []*hosttest.Member{device, keyed} {
		_, err := m.Join(t.Context(), m.Server, "")
		hosttest.Must(t, err)
	}
	user, err := factory.Username()
	hosttest.Must(t, err)
	for name, m := range map[string]*hosttest.Member{"a person": person, "a device": device, "a key made without --work": keyed} {
		if by, err := m.Caller(t.Context(), "story new"); err != nil || by.Name != user || by.Kind != ledger.KindPerson || by.OnlyPrime {
			t.Errorf("a command on a machine signed in by %s is of %+v: %v", name, by, err)
		}
	}
	for _, m := range []*hosttest.Member{person, device, keyed} {
		_, err := client.Logout(t.Context(), m.Server)
		hosttest.Must(t, err)
	}
	_, err = work.Commanded("story new")
	hosttest.Holds(t, err, "story new is refused here: this machine is signed in for work only, and acts as the orchestrator only while it is prime and its serve runs")

	work.ServeNow()
	work.Until("a command on it acts as the orchestrator", work.Orchestrates)
	by, err := work.Commanded("story new")
	hosttest.Must(t, err)
	file := filepath.Join(t.TempDir(), "story.toml")
	hosttest.Write(t, file, "title = \"One\"\nrepository = \"child\"\n")
	id, err := work.NewStory(t.Context(), file, by.Actor)
	hosttest.Must(t, err)
	work.Until("the story ends, and the server has all of it", func() bool {
		j, err := work.Joined()
		hosttest.Must(t, err)
		return work.Ended(id) && j.Unsent == 0
	})
	for _, e := range work.Events0() {
		if e.Subject == id && e.Operation == engine.OpCreated && (e.Actor != engine.Orchestrator || e.ActorKind != ledger.KindAgent) {
			t.Errorf("the log says that %s of kind %s raised the story", e.Actor, e.ActorKind)
		}
	}

	s.SignsIn(person, person.Server, false)
	_, err = person.Join(t.Context(), person.Server, "")
	hosttest.Must(t, err)
	person.ServeNow()
	person.Says("this machine is prime under number")
	work.IsRefusedForThePrime()
}

func TestAMachineForWorkDoesNothingThatIsLeftToAPerson(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	user, err := factory.Username()
	hosttest.Must(t, err)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "asks.toml"), "name = \"asks\"\nstart = \"first\"\n[steps.first]\ngates = [\"liked\"]\npass = \"last\"\n[steps.last]\nend = true\n")
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), "[gates.liked]\nperson = \"owner\"\n"+hosttest.OnlyRule)
	w.ConfigWith(fmt.Sprintf("[people]\n%q = [\"owner\"]\n[actions]\nfirst = \"orchestrator\"\n[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n", user))
	person := engine.Actor{Name: user, Kind: ledger.KindPerson, Roles: []string{"owner", engine.Orchestrator}}
	_, err = w.Apply(t.Context(), factory.Caller{Actor: person}, hosttest.AsFirst)
	hosttest.Must(t, err)
	m := s.Member(w, false)
	_, err = m.Join(t.Context(), m.Server, "")
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, person))
	action, err := w.Book.Ask("sto_1", engine.Call{Kind: engine.CallDo, Title: "Pay", Reason: "it costs", Steps: []string{"pay"}}, person)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Release(action, "the card", person))
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "asks"}, person))
	_, err = w.Made(t.Context(), "sto_2")
	hosttest.Must(t, err)
	w.Recorded("sto_2")
	w.Begin("sto_2", factory.Worker)

	s.WithOneKey(true, m)
	for _, act := range []string{"reply", "answer", "apply"} {
		_, err := m.Commanded(act)
		hosttest.Holds(t, err, act+" is refused here: ")
	}
	by, err := m.Caller(t.Context(), "answer")
	hosttest.Must(t, err)
	hosttest.Holds(t, w.Reply(action, engine.ReplyDone, "paid", by.Actor), "is only for the operator")
	for _, yes := range []bool{true, false} {
		hosttest.Holds(t, w.Answer("sto_2", "liked", yes, "it reads well", by.Actor), "gate liked is for the person owner to answer, and orchestrator is not")
	}
	by, err = m.Caller(t.Context(), "apply")
	hosttest.Must(t, err)
	_, err = w.Apply(t.Context(), by, hosttest.AsFirst)
	hosttest.Holds(t, err, "is applied, so this is not the first one")
	fresh := w.Clone()
	_, err = fresh.Apply(t.Context(), by, hosttest.AsFirst)
	hosttest.Holds(t, err, "in person, and orchestrator is not that person")
	_, err = fresh.Apply(t.Context(), factory.Caller{Actor: person}, hosttest.AsFirst)
	hosttest.Must(t, err)
	source, err := w.Source()
	hosttest.Must(t, err)
	hosttest.Must(t, os.Remove(filepath.Join(w.Runtime("commits", source), factory.ConfigFile)))
	_, err = w.Apply(t.Context(), by, factory.Exception{As: engine.AsRepair, Reason: "it cannot be read"})
	hosttest.Holds(t, err, "in person, and orchestrator is not that person")
}

func TestAMachineForWorkStopsWhenItsKeyIsRevokedAlsoWhenItIsAlone(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	person := s.Member(w, false)
	_, err := person.Join(t.Context(), person.Server, "")
	hosttest.Must(t, err)
	m, b := s.ForWork(w.Clone())
	_, err = m.Join(t.Context(), m.Server, "")
	hosttest.Must(t, err)
	_, err = client.Logout(t.Context(), person.Server)
	hosttest.Must(t, err)
	m.ServeNow()
	m.Says("this machine is prime under number")
	m.RaiseAt("sto_1")
	m.Until("it works alone", func() bool { return m.Ended("sto_1") })

	hosttest.Revokes(t, b, m.Server)
	m.Says("is no longer good")
	m.Until("it may not act", func() bool { _, may := m.Role.May(); return !may })
	m.RaiseAt("sto_2")
	idle := func(when string) {
		t.Helper()
		time.Sleep(factory.Again + 4*factory.Every)
		if did := hosttest.Operations(m.Events0(), "sto_2"); slices.Contains(did, engine.OpStarted) {
			t.Errorf("AC4: %s it takes work: %v", when, did)
		}
	}
	idle("after its key was revoked")
	m.Stop()
	said := len(m.Said.String())
	m.ServeNow()
	m.Until("the next serve says so", func() bool { return strings.Contains(m.Said.String()[said:], "is no longer good") })
	idle("started again")
}

func TestAMachineWhoseKeyIsRevokedTakesNoWorkWhileTheServerDoesNotAnswer(t *testing.T) {
	testutil.Beside(t)
	for _, c := range []struct {
		name   string
		starts bool
	}{{"serve goes on", false}, {"serve starts again", true}} {
		t.Run(c.name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			person := s.Member(w, false)
			_, err := person.Join(t.Context(), person.Server, "")
			hosttest.Must(t, err)
			m, b := s.ForWork(w.Clone())
			_, err = m.Join(t.Context(), m.Server, "")
			hosttest.Must(t, err)
			_, err = client.Logout(t.Context(), person.Server)
			hosttest.Must(t, err)
			m.ServeNow()
			m.Says("this machine is prime under number")

			hosttest.Revokes(t, b, m.Server)
			m.Says("is no longer good")
			m.Until("it may not act", func() bool { _, may := m.Role.May(); return !may })
			if c.starts {
				m.Stop()
			}
			m.Cut.Store(true)
			m.RaiseAt("sto_2")
			if c.starts {
				m.ServeNow()
			}
			m.Says("the hub does not say which machine is prime")
			time.Sleep(factory.Again + 4*factory.Every)
			if did := hosttest.Operations(m.Events0(), "sto_2"); slices.Contains(did, engine.OpStarted) {
				t.Errorf("without the server it takes work: %v", did)
			}

			m.Cut.Store(false)
			_, err = client.LoginWithKey(t.Context(), m.Server, s.Member(w.Clone(), false).NewKey(b, "next", "trial", true))
			hosttest.Must(t, err)
			m.Until("signed in again it does the work", func() bool { return m.Ended("sto_2") })
		})
	}
}

func TestALoneMachineThatDoesNotLeadDoesNotActAsPrime(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		s := hosttest.MemorySite(t)
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		m := s.Member(w, false)
		_, err := m.Join(t.Context(), m.Server, staff.Work)
		hosttest.Holds(t, err, "events that the server has not got, and only the prime sends them: join as lead and run satelle serve first")
		if j, err := m.Joined(); j != nil || err != nil {
			t.Errorf("a join that was refused is kept: %+v %v", j, err)
		}
		_, err = m.Join(t.Context(), m.Server, staff.Lead)
		hosttest.Must(t, err)
		m.ServeNow()
		const leads = "this machine is prime under number"
		m.Says(leads)
		j, err := m.Join(t.Context(), m.Server, staff.Work)
		hosttest.Must(t, err)
		if h := factory.ThisOf(j.Hosts); h.Does != staff.Work || h.Chose != "" || !h.Manages {
			t.Fatalf("the machine that was joined for work is %+v", h)
		}
		m.Says("no machine is prime now, and this machine stands by for work")
		if j, err = m.Joined(); err != nil || j.Unsent != 0 {
			t.Errorf("it stands by with %+v %v", j, err)
		}
		const refusal = "apply is refused here: only the prime changes the factory, no machine is prime now, and this one cannot be: it does work"
		hosttest.Holds(t, m.MayChange(t.Context(), "apply"), refusal)
		m.Cut.Store(true)
		if err := m.MayChange(t.Context(), "apply"); err == nil {
			t.Error("without the server a machine that does not lead changes the factory")
		}
		m.Cut.Store(false)
		var beats atomic.Int64
		count := func(r *http.Request) {
			if r.URL.Path == cloud.PrimePath {
				beats.Add(1)
			}
		}
		m.Asked.Store(&count)
		m.Until("the server was asked again", func() bool { return beats.Load() >= 3 })
		hosttest.Holds(t, m.MayChange(t.Context(), "apply"), refusal)
		_, err = m.Join(t.Context(), m.Server, staff.Lead)
		hosttest.Must(t, err)
		m.Until("once it leads it is prime again", func() bool { return strings.Count(m.Said.String(), leads) == 2 })
		hosttest.Must(t, m.MayChange(t.Context(), "apply"))
		m.RaiseAt("sto_1")
		m.Until("it does the work", func() bool { return m.Ended("sto_1") })
	})
}

func TestARemovedMachineStopsItsWorkAndWorksAgainOnceItJoins(t *testing.T) {
	testutil.Beside(t)
	const removed = "this machine was removed from this factory, and satelle join brings it back"
	t.Run("one that works", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		fl, left := s.Leaving()
		a, b := fl.Hosts[0], fl.Hosts[1]
		s.Removes(a, 2)
		b.Says(removed)
		b.Until("what its step started has ended", func() bool { return hosttest.AllDead(left["sto_2"]) })
		a.Until("the prime takes the work back", func() bool { return len(a.Did("sto_2", engine.OpLapsed)) == 1 })
		for _, when := range []string{"while its serve runs", "without its serve"} {
			if when == "without its serve" {
				b.Stop()
			}
			now, err := b.Status(t.Context())
			hosttest.Must(t, err)
			if !now.Joined.Removed || slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool { return h.This || h.ID == 2 }) {
				t.Errorf("%s its status is %+v", when, now.Joined)
			}
		}
		b.ServeNow()
		if got := a.Did("sto_2", engine.OpStarted); slices.ContainsFunc(got[1:], func(a engine.Action) bool { return a.Worker == "host 2" }) {
			t.Errorf("the removed machine was given work: %+v", got)
		}
		_, err := b.Join(t.Context(), b.Server, "")
		hosttest.Must(t, err)
		if j := b.At(); j.Removed || !factory.ThisOf(j.Hosts).TakesAny() {
			t.Errorf("once it has joined it stands as %+v", j)
		}
		a.Until("it works again", func() bool {
			got := a.Did("sto_2", engine.OpStarted)
			return len(got) > 1 && got[len(got)-1].Worker == "host 2"
		})
	})
	t.Run("one that was alone", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		m := s.Member(w, false)
		_, err := m.Join(t.Context(), m.Server, "")
		hosttest.Must(t, err)
		m.ServeNow()
		m.Says("this machine is prime under number")
		m.Stop()
		hosttest.Must(t, m.MayChange(t.Context(), "apply"))
		s.Removes(m, 1)
		refused := m.MayChange(t.Context(), "apply")
		hosttest.Holds(t, refused, "apply is refused here: ")
		hosttest.Holds(t, refused, removed)
	})
}

func TestARemovedMachineWithEventsThatWereNeverSentJoinsAgainAndSetsThemAside(t *testing.T) {
	testutil.Beside(t)
	for does, unsent := range map[string]int{staff.Lead: 1, staff.Work: 200} {
		t.Run(does, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			a, b := s.Pair()
			a.ServeNow()
			a.Says("this machine is prime under number")
			b.ServeNow()
			b.Says("and this machine stands by")
			a.Until("both hold every event", func() bool {
				j, err := a.Joined()
				return err == nil && j.Unsent == 0 && slices.Contains(hosttest.Operations(a.Events0(), ""), engine.OpRunningTaken) && slices.Equal(a.Events0(), b.Events0())
			})
			s.CutsOffPrime(a)
			a.Stop()
			a.Events(unsent)
			alone := a.Events0()
			lost := len(alone) - len(b.Events0())
			s.NamesAnother(b)
			b.RaiseAt("sto_1")
			b.Until("the next prime works, and all is sent", func() bool {
				j, err := b.Joined()
				return err == nil && b.Ended("sto_1") && j.Unsent == 0
			})
			s.Removes(b, 1)
			a.Cut.Store(false)

			j, err := a.Join(t.Context(), a.Server, does)
			hosttest.Must(t, err)
			if j.Aside != lost || j.Unsent != 0 || factory.ThisOf(j.Hosts).Does != does {
				t.Errorf("of %d events that were never sent the join says %d, and that %d are sent, as %+v", lost, j.Aside, j.Unsent, factory.ThisOf(j.Hosts))
			}
			if !slices.Equal(a.Events0(), alone) {
				t.Error("the join changed the ledger")
			}
			a.ServeNow()
			b.Until("the ledger names what was set aside", func() bool { return len(b.AsidesOf()) != 0 })
			a.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
			files, err := a.AsideFiles()
			hosttest.Must(t, err)
			if said := b.AsidesOf(); len(files) != 1 || len(said) != 1 || said[0].File != files[0] || said[0].Events != lost {
				t.Errorf("%d events were never sent, the files are %v, and the ledger says %+v", lost, files, said)
			}
		})
	}
}

func TestAMachineWithoutItsStateDoesNotTakeTheLead(t *testing.T) {
	testutil.Beside(t)
	t.Run("after a start", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		a, b := s.Pair()
		a.ServeNow()
		a.Says("this machine is prime under number")
		hosttest.Must(t, a.HandBack(t.Context()))
		lead := s.Lead()
		letGo := b.HoldsState("satelle 2.9.2")
		b.Reopens()
		b.ServeNow()
		b.Says("(machine 1) is prime under number")
		b.LeadsNotFor(2*factory.Again + 2*time.Second)
		s.StillLeads(lead, a)
		letGo()
		b.Says("this machine is prime under number")
		b.KeepsItsState()
	})
	t.Run("after an update, when it led before", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		a, b := s.Pair()
		b.ServeNext(hosttest.Takes)
		b.Says("this machine is prime under number")
		a.ServeNow()
		a.Says("(machine 2) is prime under number")
		hosttest.Must(t, a.HandBack(t.Context()))
		b.SentAll()
		b.HandsOver()
		letGo := b.HoldsState("satelle 2.9.2")
		s.Passes(cloud.LeaseLife, b)
		hosttest.Must(t, b.CallsWhile(&factory.Opener{Runs: "satelle 2.9.2"}, func() error {
			a.Says("this machine is prime under number")
			a.Until("the prime knows that the other one makes its state", func() bool {
				h, _ := lead.HostIn(a.Role.Known(), 2)
				return h.Making() && !h.Serves && h.Runs().Version == "2.9.2"
			})
			return nil
		}))
		leader := s.Lead()
		b.ServeNext(hosttest.Takes)
		b.Says("(machine 1) is prime under number")
		b.LeadsNotFor(2*factory.Again + 2*time.Second)
		s.StillLeads(leader, a)
		letGo()
		b.KeepsItsState()
		a.Until("the other one can be given work again", func() bool {
			h, _ := lead.HostIn(a.Role.Known(), 2)
			return !h.Making() && h.Serves
		})
	})
}

func TestTheFirstMachineWithItsStateLeads(t *testing.T) {
	testutil.Beside(t)
	t.Run("of two", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		a, b := s.Pair()
		first, second := a.HoldsState("satelle 2.9.2"), b.HoldsState("satelle 2.9.2")
		for _, m := range []*hosttest.Member{a, b} {
			m.Reopens()
			m.ServeNow()
			m.Says("no machine is prime now")
		}
		a.LeadsNotFor(factory.Again + 2*time.Second)
		b.LeadsNotFor(factory.Again + 2*time.Second)
		second()
		b.Says("this machine is prime under number")
		b.RaiseAt("sto_1")
		b.Until("it leads the work", func() bool { return b.Ended("sto_1") })
		first()
		a.KeepsItsState()
		a.Says("(machine 2) is prime under number")
	})
	t.Run("alone", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		m := s.Member(w, false)
		_, err := m.Join(t.Context(), m.Server, "")
		hosttest.Must(t, err)
		m.HoldsState("satelle 2.9.2")
		m.Reopens()
		m.ServeNow()
		m.Says("this machine is prime under number")
		m.RaiseAt("sto_1")
		m.Until("it works", func() bool { return m.Ended("sto_1") })
		if !m.MakesState() {
			t.Error("its state is in place already, so this shows nothing")
		}
	})
	t.Run("when no state can be kept", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		a, b := s.Pair()
		hosttest.Must(t, errors.Join(a.SetJoined(func(j *factory.Membership) *factory.Membership {
			j.Hosts = b.At().Hosts
			j.Hosts[0].This, j.Hosts[1].This = true, false
			return j
		})))
		a.HoldsState("satelle 2.9.2")()
		hosttest.Write(t, filepath.Join(a.Runtime(factory.StateFile), "in the way"), "x")
		a.Reopens()
		a.ServeNow()
		a.Says("the state is not kept, so each command makes it, and that is tried again: ")
		a.Says("this machine is prime under number")
	})
}

func TestTheLeadMovesOnceWhileThePrimeMakesItsState(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	c := s.Member(a.Clone(), false)
	_, err := c.Join(t.Context(), c.Server, "")
	hosttest.Must(t, err)
	a.ServeNext(hosttest.Takes)
	a.Says("this machine is prime under number")
	for _, m := range []*hosttest.Member{b, c} {
		m.ServeNow()
		m.Says("(machine 1) is prime under number")
	}
	a.SentAll()
	a.HandsOver()
	letGo := a.HoldsState("satelle 2.9.2")
	leads := func() *hosttest.Member {
		for _, m := range []*hosttest.Member{b, c} {
			if m.MayAct() {
				return m
			}
		}
		return nil
	}
	first := s.TermNow()
	hosttest.Must(t, a.CallsWhile(&factory.Opener{Runs: "satelle 2.9.2"}, func() error {
		a.Until("the others know that the prime makes its state", func() bool {
			h, _ := lead.HostIn(b.Role.Known(), 1)
			return h.Making()
		})
		s.Passes(time.Minute, a)
		a.Until("another machine leads", func() bool { return leads() != nil })
		return nil
	}))
	lead, next := s.Lead(), leads()
	if now := s.TermNow(); first != "2" || now != "3" {
		t.Fatalf("the lead was under number %s and is under %s", first, now)
	}
	a.ServeNext(hosttest.Takes)
	next.RaiseAt("sto_1")
	next.Until("work is handed out meanwhile", func() bool { return next.Ended("sto_1") })
	a.LeadsNotFor(cloud.LeaseLife)
	s.StillLeads(lead, next)
	letGo()
	a.KeepsItsState()
	next.Until("all three can lead", func() bool {
		return !slices.ContainsFunc(next.Role.Known(), func(h cloud.Host) bool { return !h.Serves || h.Making() })
	})
	s.StillLeads(lead, next)
}

func TestAMachineSaysEveryFlagThatEarlierServersKnow(t *testing.T) {
	testutil.Beside(t)
	text, err := json.Marshal(factory.Says())
	hosttest.Must(t, err)
	var said map[string]any
	hosttest.Must(t, json.Unmarshal(text, &said))
	for _, flag := range []string{"acts", "clients", "members", "mail", "letters", "services", "readers", "duties", "slack", "github", "machines", "issues", "keys", "commands", "questions", "attachments", "answer_attachments"} {
		if said[flag] != true {
			t.Errorf("a server of the release before is told %s: %v", flag, said[flag])
		}
	}
	var kinds []string
	for _, kind := range said["kinds"].([]any) {
		kinds = append(kinds, kind.(string))
	}
	slices.Sort(kinds)
	if want := []string{"alert", "answer", "carried", "change", "contributor", "decline", "detach", "github", "hand-in", "heard", "hold", "issue", "key", "letter", "machine", "mail", "member", "message", "move", "new",
		"raise", "reply", "request", "schedule", "setting", "slack", "start", "take", "take-back", "talk", "tell", "unhold", "wording"}; !slices.Equal(kinds, want) {
		t.Errorf("a machine says that it knows %q, and not %q", kinds, want)
	}
}
