package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type member struct {
	*trial
	server string
	line   string
	cut    cutting
	wire   wire
	under  atomic.Int64
	asked  atomic.Pointer[func(*http.Request)]

	changes atomic.Pointer[changing]
	said    cloudtest.Log
	stop    func()
	hears   func(string)
	cancel  context.CancelFunc
	over    chan error
	next    string
	form    string

	contents sync.Map
}

type site struct {
	*cloudtest.Stage
	memory *cloudtest.Memory
	hubs   http.Handler

	t     *testing.T
	hub   string
	line  string
	hands bool
	items int
	grace string

	moves   bool
	parted  bool
	unswept bool
	around  time.Duration
	deploys []func(hub string) (pages string)
}

func newSite(t *testing.T, d cloudtest.Database) *site {
	t.Helper()
	s := cloudtest.On(t, d)
	return &site{Stage: s, t: t, hub: s.StartHub().URL, line: "satelle test"}
}

func (s *site) member(w *trial, asDevice bool) *member {
	s.t.Helper()
	m := &member{trial: w, line: s.line, stop: func() {}}
	m.cut.wire = &m.wire
	w.left(9, time.Now())
	if s.memory != nil {
		s.remembers(m, m.front(s.hubs), asDevice)
		return m
	}
	to, err := url.Parse(s.hub)
	must(s.t, err)
	plain := httputil.NewSingleHostReverseProxy(to)
	hub := httptest.NewServer(m.front(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c := m.changes.Load(); c != nil {
			one := httputil.NewSingleHostReverseProxy(to)
			one.Transport, c.then = c, http.DefaultTransport
			one.ServeHTTP(w, r)
			return
		}
		plain.ServeHTTP(w, r)
	})))
	s.t.Cleanup(hub.Close)
	m.server = s.StartServer(cloudtest.Ann, hub.URL).URL
	s.signsIn(m, m.server, asDevice)
	return m
}

func (m *member) front(forward http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.NoticesPath {
			m.wire.carry(w, r, &m.cut, forward)
			return
		}
		m.under.Add(1)
		defer m.under.Add(-1)
		if m.cut.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if asked := m.asked.Load(); asked != nil {
			(*asked)(r)
		}
		if sum, content := strings.CutPrefix(r.URL.Path, cloud.AttachmentsPath); content {
			m.answersContent(w, r, sum)
			return
		}
		forward.ServeHTTP(w, r)
	})
}

func (s *site) signsIn(m *member, pages string, asDevice bool) {
	s.t.Helper()
	b := s.SignIn(pages, cloudtest.Ann)
	_, err := client.Login(s.t.Context(), m.server, asDevice, func(_ string, args ...any) {
		for _, a := range args {
			if word, ok := a.(string); ok && regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`).MatchString(word) {
				if asked, _ := cloudtest.Confirm(b, pages, word, "approve"); strings.Contains(asked.Body, "as a device") != asDevice {
					s.t.Errorf("the page does not say how the machine signs in:\n%s", asked.Body)
				}
			}
		}
	})
	must(s.t, err)
}

func whenFree(serve func() error) error {
	for end := time.Now().Add(testutil.Patience); ; time.Sleep(20 * time.Millisecond) {
		if err := serve(); !errors.Is(err, errServing) || time.Now().After(end) {
			return err
		}
	}
}

func (m *member) reopens() {
	m.t.Helper()
	m.stop()
	must(m.t, m.Close())
	var err error
	if m.form == "" {
		m.Factory, err = Open(m.Root)
	} else if m.Factory, err = ToServe(m.Root, &Opener{Form: m.form, Runs: m.form}); err == nil {
		m.start.letGo(false)
	}
	must(m.t, err)
}

func (m *member) holdsState(form string) (letGo func()) {
	m.t.Helper()
	for _, end := range []string{"", "-wal", "-shm"} {
		must(m.t, os.RemoveAll(m.runtime(stateFile+end)))
	}
	lock, err := m.locks(stateLock, answering)
	must(m.t, err)
	m.form = form
	letGo = sync.OnceFunc(func() { lock.Close() })
	m.t.Cleanup(letGo)
	return letGo
}

func (m *member) comesBack(line string) (letGo func()) {
	m.t.Helper()
	m.handsOver()
	letGo = m.holdsState(line)
	m.serveNext(takes)
	return letGo
}

func (m *member) keepsItsState() {
	m.t.Helper()
	m.until("its state is in place", func() bool { return !m.makesState() })
	if head, err := m.keptAt(); err != nil || head.form != m.form {
		m.t.Errorf("what is kept is %+v, %v", head, err)
	}
}

func (m *member) serve() {
	m.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var all sync.WaitGroup
	all.Go(func() {
		if err := whenFree(func() error {
			return m.Serve(ctx, m.line, func(s string) {
				m.said.Write([]byte(s + "\n"))
				if m.hears != nil {
					m.hears(s)
				}
			})
		}); err != nil {
			m.t.Errorf("serve: %v", err)
		}
	})
	m.stop = sync.OnceFunc(func() { cancel(); all.Wait() })
	m.t.Cleanup(m.stop)
}

func (m *member) until(what string, done func() bool) {
	m.t.Helper()
	testutil.Until(m.t, 20*time.Millisecond, what, done, m.said.String)
}

func (m *member) says(what string) {
	m.t.Helper()
	m.until("serve says "+what, func() bool { return strings.Contains(m.said.String(), what) })
}

func (m *member) events0() []ledger.Event {
	m.t.Helper()
	events, err := m.store.Read(0)
	must(m.t, err)
	return events
}

func (m *member) ended(id string) bool {
	it, err := m.item(id)
	return err == nil && it.Ended
}

func newSmall(t *testing.T) *trial {
	t.Helper()
	w := newTrial(t)
	must(t, os.RemoveAll(filepath.Join(w.Root, folder, "workflows")))
	write(t, filepath.Join(w.Root, folder, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n")
	write(t, filepath.Join(w.Root, folder, "workflows", "rules.toml"), "[[workflows.rule]]\nworkflow = \"small\"\n")
	must(t, os.Remove(filepath.Join(w.Root, folder, agentsFile)))
	write(t, filepath.Join(w.Root, folder, "scripts", "small"), "#!/bin/sh\necho it is so\n")
	must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts", "small"), 0o755))
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Small")
	return w
}

func (w *trial) clone() *trial {
	w.t.Helper()
	dir, err := filepath.EvalSymlinks(w.t.TempDir())
	must(w.t, err)
	testutil.DropLeftFolders(w.t, dir)
	c := &trial{t: w.t, child: filepath.Join(dir, "child")}
	git(w.t, dir, "clone", "--quiet", w.child, c.child)
	git(w.t, dir, "clone", "--quiet", w.Root, filepath.Join(dir, "factory"))
	c.Factory, err = Open(filepath.Join(dir, "factory"))
	must(w.t, err)
	w.t.Cleanup(func() { c.Close() })
	return c
}

func (m *member) raise(id string) {
	m.t.Helper()
	must(m.t, m.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
}

func (s *site) pair() (a, b *member) {
	s.t.Helper()
	return s.pairOf(newSmall(s.t))
}

func (s *site) pairOf(w *trial) (a, b *member) {
	s.t.Helper()
	w.apply()
	a, b = s.member(w, false), s.member(w.clone(), false)
	for _, m := range []*member{a, b} {
		_, err := m.Join(s.t.Context(), m.server, "")
		must(s.t, err)
	}
	return a, b
}

func TestASecondHostJoinsWithTheLedgerOfTheHubAndAnotherLedgerIsRefusedUntouched(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		w := newSmall(t)
		w.apply()
		w.events(1100)
		a := s.member(w, false)
		_, err := a.Join(t.Context(), a.server, "")
		must(t, err)
		must(t, a.send(t.Context()))

		b := s.member(w.clone(), false)
		j, err := b.Join(t.Context(), b.server, "")
		if err != nil || j.Unsent != 0 || len(j.Hosts) != 2 || !slices.Equal(b.events0(), a.events0()) {
			t.Fatalf("AC1: %+v %v, and %d events of %d", j, err, len(b.events0()), len(a.events0()))
		}
		if now, err := b.Status(t.Context()); err != nil || now.Name != "trial" {
			t.Errorf("AC1: the ledger that was fetched is not used: %+v %v", now, err)
		}

		time.Sleep(time.Millisecond)
		other := s.member(w.clone(), false)
		other.apply()
		other.events(3)
		short := s.member(w.clone(), false)
		must(t, short.store.Append(a.events0()[:700]))
		altered := s.member(w.clone(), false)
		must(t, short.Book.Follow())
		refused := func(m *member, want string) {
			t.Helper()
			before := m.events0()
			_, err := m.Join(t.Context(), m.server, "")
			holds(t, err, want)
			if j, err := m.Joined(); j != nil || err != nil || !slices.Equal(m.events0(), before) {
				t.Errorf("AC1: a host that was refused was changed: %+v %v", j, err)
			}
			if hosts, err := a.askHosts(t.Context(), a.server, "trial"); err != nil || len(hosts) > 3 {
				t.Errorf("AC1: a host that was refused is one of the factory's: %+v %v", hosts, err)
			}
		}
		refused(other, "another factory has joined as trial")
		_, err = short.Join(t.Context(), short.server, "")
		if err != nil || !slices.Equal(short.events0(), a.events0()) {
			t.Errorf("AC1: a host with the first events of the ledger: %v", err)
		}
		s.memory.Alters(900, "altered")
		refused(altered, "hash does not match its content")
	})
}

func (s *site) lacking() (a, b *member) {
	s.t.Helper()
	w := newSmall(s.t)
	w.apply()
	past, err := engine.Open(w.store, "nut", func() time.Time { return time.Now().Add(-11 * time.Minute) })
	must(s.t, err)
	must(s.t, past.Create("sto_1", engine.Created{Title: "a story"}, ann))
	must(s.t, past.Revise("sto_1", engine.Revision{ID: strings.Repeat("a", 40)}, satelle))
	must(s.t, w.Book.Follow())
	a = s.member(w, false)
	_, err = a.Join(s.t.Context(), a.server, "")
	must(s.t, err)
	must(s.t, a.send(s.t.Context()))
	b = s.member(w.clone(), false)
	_, err = b.Join(s.t.Context(), b.server, "")
	must(s.t, err)
	return a, b
}

func TestAMachineWithoutServeListsWhatThePrimeLacks(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.lacking()
		a.serve()
		a.says("this machine is prime under number")
		const why = "waits for its files at revision aaaaaaaaaaaa, which the lead does not hold: nut did the last work on them"
		a.until("status lists it on the other machine", func() bool {
			_, _, lines := b.listedAs("sto_1")
			return len(lines["orchestrator"]) == 1 && lines["orchestrator"][0].What == why && len(lines["waits"]) == 0
		})
		if offers := b.offeredOf("sto_1"); len(offers) != 1 || offers[0].Title != why {
			t.Errorf("what waits for the orchestrator there is %+v", offers)
		}
		j, err := b.joined()
		must(t, err)
		if o, _ := waits(j.Hosts); len(o.Files) != 0 {
			t.Errorf("what it kept of the prime says already that it lacks %v", o.Files)
		}
	})
}

func TestTheOthersStandByFollowTheLedgerAndGoOnWhenThePrimeLeaves(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		a.raise("sto_1")
		a.until("the prime does the work", func() bool { return a.ended("sto_1") })
		b.until("the other host has the ledger", func() bool { return b.ended("sto_1") })
		holds(t, b.MayChange(t.Context(), "story new"), "(machine 1) is prime for this factory")
		must(t, a.MayChange(t.Context(), "story new"))
		now, err := b.Status(t.Context())
		if err != nil || !slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool { return h.Prime && !h.This && h.Signed == cloud.ByPerson }) || len(now.Joined.Hosts) != 2 {
			t.Errorf("AC6: %+v %v", now.Joined, err)
		}
		a.stop()
		b.says("this machine is prime under number")
		now, err = b.Status(t.Context())
		must(t, err)
		seen := map[bool]time.Time{}
		for _, h := range now.Joined.Hosts {
			seen[h.Prime && h.This] = h.Seen
		}
		if took := seen[true].Sub(seen[false]); len(seen) != 2 || took > 10*time.Second {
			t.Errorf("AC4: by the clock of the hub a prime that left was followed after %s: %+v", took, now.Joined.Hosts)
		}
		b.raise("sto_2")
		b.until("the next prime does the work", func() bool { return b.ended("sto_2") })
		if n := strings.Count(strings.Join(operations(b.events0(), "sto_1"), " "), engine.OpStarted); n != 1 {
			t.Errorf("AC4: a finished step was done %d times", n)
		}
		holds(t, a.MayChange(t.Context(), "apply"), "(machine 2) is prime for this factory")
		must(t, b.HandBack(t.Context()))
		a.serve()
		b.says("it hands over to a machine that comes first")
		holds(t, b.MayChange(t.Context(), "story new"), "story new is refused here")
		a.until("the other host is prime again", func() bool { return strings.Count(a.said.String(), "this machine is prime under number") == 2 })
	})
}

func (s *site) movable(w *trial, named string) (m *member, deploy func(hub string) (pages string)) {
	s.t.Helper()
	m = &member{trial: w, line: s.line, stop: func() {}}
	m.cut.wire = &m.wire
	w.left(9, time.Now())
	before := s.StartHub().URL
	var next atomic.Pointer[http.Handler]
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.NoticesPath {
			m.wire.carry(w, r, &m.cut, *next.Load())
			return
		}
		if m.cut.Load() && strings.HasPrefix(r.URL.Path, "/v1/") && r.URL.Path != cloud.AddressPath {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		(*next.Load()).ServeHTTP(w, r)
	}))
	s.t.Cleanup(front.Close)
	deploy = func(hub string) string {
		s.t.Helper()
		pages := s.StartServer(cloudtest.Ann, hub).URL
		to, err := url.Parse(pages)
		must(s.t, err)
		at := cloudtest.Both(pages, before)
		if s.parted {
			at = httputil.NewSingleHostReverseProxy(to)
		}
		next.Store(&at)
		return pages
	}
	m.server = front.URL
	s.signsIn(m, deploy(cmp.Or(named, m.server)), false)
	_, err := m.Join(s.t.Context(), m.server, "")
	must(s.t, err)
	return m, deploy
}

func neverBothLead(t *testing.T, a, b *member) {
	t.Helper()
	over, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			_, first := a.role.may()
			_, other := b.role.may()
			_, still := a.role.may()
			if first && other && still {
				t.Error("two machines lead at once")
				return
			}
			select {
			case <-over:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { close(over); <-ended })
}

func TestTwoMachinesNeverLeadAtOnceWhileTheirServerMovesToOneAddress(t *testing.T) {
	testutil.OnTheRealClock(t, "two servers answer from one Postgres, or from the tables of an earlier release")
	stage := cloudtest.On(t, cloudtest.Migrated(t))
	hub := stage.StartHub()
	s := &site{Stage: stage, t: t, hub: hub.URL, line: "satelle test"}
	w := newSmall(t)
	w.apply()
	a, deployA := s.movable(w, s.hub)
	b, deployB := s.movable(w.clone(), s.hub)
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("(machine 1) is prime under number")
	neverBothLead(t, a, b)
	listens := func(m *member) {
		t.Helper()
		m.until("its connection for notices is open where it calls", m.listensWhereItCalls)
	}
	listens(a)
	listens(b)
	moves := func(m *member, deploy func(string) string) {
		t.Helper()
		deploy(m.server)
		if now, err := client.Moved(t.Context(), m.server); err != nil || now.Hub != m.server {
			t.Fatalf("after the move the machine asks %q and not %q: %v", now.Hub, m.server, err)
		}
	}
	ends := func(id string, leads, follows *member) {
		t.Helper()
		leads.raise(id)
		leads.until("the machine that leads does "+id, func() bool { return leads.ended(id) })
		follows.until("the other machine follows "+id, func() bool { return follows.ended(id) })
	}
	moves(a, deployA)
	ends("sto_1", a, b)
	must(t, a.HandBack(t.Context()))
	b.says("this machine is prime under number")
	ends("sto_2", b, a)
	moves(b, deployB)
	listens(a)
	listens(b)
	hub.Close()
	ends("sto_3", b, a)
}

func TestMachinesThatServeMoveToAHubAndBackWhileAStepRuns(t *testing.T) {
	testutil.OnTheRealClock(t, "two servers answer from one Postgres, or from the tables of an earlier release")
	stage := cloudtest.On(t, cloudtest.Migrated(t))
	hub := stage.StartHub()
	s := &site{Stage: stage, t: t, hub: hub.URL, line: "satelle test", moves: true}
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	held := func(first, second string) {
		t.Helper()
		for i, id := range []string{first, second} {
			a.raise(id)
			a.until(id+" runs", func() bool { return exists(filepath.Join(fl.stage, id)) })
			if who, want := a.runs(id), fmt.Sprintf("host %d", i+1); who != want {
				t.Fatalf("%s runs at %q, and not at %q", id, who, want)
			}
		}
	}
	named := func(address func(*member) string) {
		t.Helper()
		var wants []client.SignIn
		for i, m := range fl.hosts {
			want, err := client.SignedIn(m.server)
			must(t, err)
			want.Hub = address(m)
			wants = append(wants, want)
			s.deploys[i](want.Hub)
		}
		testutil.AwaitFor(t, 2*time.Minute, "both machines work at the address that is named, with the same sign-in", func() bool {
			for i, m := range fl.hosts {
				if now, err := client.SignedIn(m.server); err != nil || now != wants[i] {
					return false
				}
			}
			return true
		}, func() string { return a.said.String() + b.said.String() })
		for _, m := range fl.hosts {
			m.until("its connection for notices is open where it calls", m.listensWhereItCalls)
		}
	}
	end := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			write(t, filepath.Join(fl.stage, "open-"+id), "")
		}
		for i, id := range ids {
			for _, m := range fl.hosts {
				m.until(id+" ends", func() bool { return m.ended(id) })
			}
			starts := slices.DeleteFunc(a.did(id, engine.OpStarted), func(x engine.Action) bool { return x.Step != "first" })
			if want := fmt.Sprintf("host %d", i+1); len(starts) != 1 || starts[0].Worker != want {
				t.Errorf("the step of %s was not started once at %s: %+v", id, want, starts)
			}
			done := 0
			for _, e := range a.events0() {
				if e.Subject == id && e.Station == "first" && e.Operation == engine.OpFinished {
					done++
				}
			}
			if lapsed := a.did(id, engine.OpLapsed); done != 1 || len(lapsed) != 0 {
				t.Errorf("the step of %s was finished %d times, and lapsed: %+v", id, done, lapsed)
			}
		}
		a.until("every event is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	}

	held("sto_1", "sto_2")
	named(func(*member) string { return hub.URL })
	for _, m := range fl.hosts {
		m.cut.Store(true)
	}
	end("sto_1", "sto_2")
	for _, m := range fl.hosts {
		m.cut.Store(false)
	}
	held("sto_3", "sto_4")
	named(func(m *member) string { return m.server })
	hub.Close()
	end("sto_3", "sto_4")

	const leads = "this machine is prime under number"
	if n := strings.Count(a.said.String(), leads); n != 1 || strings.Contains(b.said.String(), leads) {
		t.Errorf("the prime changed in a move: the first machine led %d times, and the other said\n%s", n, b.said.String())
	}
}

func TestAMachineThatServesSaysThatAnAddressIsNotSafeAndWorksOn(t *testing.T) {
	testutil.OnTheRealClock(t, "two servers answer from one Postgres, or from the tables of an earlier release")
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	m, deploy := s.movable(w, "")
	was, err := client.SignedIn(m.server)
	must(t, err)
	deploy("http://hub.example")
	m.serve()
	m.says("the address that " + m.server + " gives is not kept: the address of the hub, \"http://hub.example\": it must be https")
	if now, err := client.SignedIn(m.server); err != nil || now != was || now.Hub != m.server {
		t.Errorf("the machine works at %q, or its sign-in is another one: %v", now.Hub, err)
	}
	m.raise("sto_1")
	m.until("it works on", func() bool { return m.ended("sto_1") })
}

func TestAMachineThatWasOffSinceBeforeTheHubWorksThereAndSendsWhatItHolds(t *testing.T) {
	testutil.OnTheRealClock(t, "two servers answer from one Postgres, or from the tables of an earlier release")
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	m, deploy := s.movable(w, "")
	m.raise("sto_1")
	want, err := client.SignedIn(m.server)
	must(t, err)
	if j, err := m.Joined(); err != nil || j.Unsent == 0 || want.Hub != m.server {
		t.Fatalf("the machine works at %q and holds %+v: %v", want.Hub, j, err)
	}

	s.parted = true
	deploy(s.hub)
	_, err = want.Head(t.Context(), "trial")
	if client.Status(err) != http.StatusMisdirectedRequest || !strings.Contains(err.Error(), s.hub) {
		t.Errorf("at the old address the machine is answered %v", err)
	}
	want.Hub = s.hub
	m.serve()
	testutil.AwaitFor(t, 2*time.Minute, "the machine leads at the hub with its old sign-in, and the hub has every event", func() bool {
		now, err := client.SignedIn(m.server)
		if err != nil || now != want {
			return false
		}
		_, leads := m.role.may()
		j, err := m.Joined()
		if err != nil || !leads || j.Unsent != 0 || !m.ended("sto_1") {
			return false
		}
		sent, err := want.Events(t.Context(), "trial", 0)
		return err == nil && slices.Equal(sent, m.events0())
	}, m.said.String)
}

func operations(events []ledger.Event, id string) (found []string) {
	for _, e := range events {
		if e.Subject == id {
			found = append(found, e.Operation)
		}
	}
	return found
}

func TestAPrimeThatIsCutOffStartsNothingNewAndNothingItDidIsDroppedWithoutAWord(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("and this machine stands by")
		a.until("both hold every event", func() bool {
			j, _ := a.Joined()
			return j.Unsent == 0 && slices.Contains(operations(a.events0(), ""), engine.OpRunningTaken) && slices.Equal(a.events0(), b.events0())
		})
		s.cutsOffPrime(a)
		a.raise("sto_1")
		s.endsCutOff(a, "sto_1")
		a.role.set(false, true, 1, time.Now())
		a.raise("sto_2")
		time.Sleep(4 * every)
		if did := operations(a.events0(), "sto_2"); slices.Contains(did, engine.OpStarted) {
			t.Fatalf("AC5: something new was started after its time: %v", did)
		}
		lost := a.events0()[len(b.events0()):]
		s.memory.LeadEnds(func(now, _ time.Time) time.Time { return now.Add(-time.Minute) })
		b.says("this machine is prime under number")
		b.raise("sto_3")
		b.until("the next prime works", func() bool { return b.ended("sto_3") })
		a.cut.Store(false)
		a.says("(machine 2) is prime under number")
		var said []setAside
		b.until("the ledger names what was set aside", func() bool {
			said = nil
			for _, e := range b.events0() {
				if e.Operation == OpAside {
					var one setAside
					must(t, json.Unmarshal([]byte(e.Evidence), &one))
					said = append(said, one)
				}
			}
			return len(said) != 0
		})
		a.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) && a.ended("sto_3") })
		time.Sleep(6 * time.Second)
		files, _ := filepath.Glob(a.runtime(asideFile + "*"))
		if len(files) != 1 || len(said) != 1 || said[0].File != files[0] || said[0].Events != len(lost) || !strings.Contains(said[0].Host, "(machine 1)") || !strings.Contains(said[0].Reason, "events of m1 never reached") {
			t.Fatalf("AC5: %d events were lost, the files are %v, and the ledger says %+v", len(lost), files, said)
		}
		if n := strings.Count(strings.Join(operations(b.events0(), ""), " "), OpAside); n != 1 {
			t.Errorf("AC5: %d events name one file", n)
		}
		data, err := os.ReadFile(files[0])
		must(t, err)
		var kept []ledger.Event
		for line := range strings.Lines(string(data)) {
			var e ledger.Event
			must(t, json.Unmarshal([]byte(line), &e))
			kept = append(kept, e)
		}
		if !slices.Equal(kept, lost) {
			t.Errorf("AC5: the file holds %d events of %d", len(kept), len(lost))
		}
		if _, err := a.item("sto_1"); err == nil {
			t.Error("AC5: what was set aside is still in the ledger")
		}
		_, err = a.store.db.Exec("DELETE FROM events")
		holds(t, err, "append only")
	})
}

func TestAHostThatJoinedUnderTheReleaseBeforeAndIsTheOnlyOneGoesOnWithAndWithoutTheHub(t *testing.T) {
	testutil.OnTheRealClock(t, "two servers answer from one Postgres, or from the tables of an earlier release")
	d := cloudtest.Before(t)
	w := newSmall(t)
	w.apply()
	first, err := w.store.Read(0)
	must(t, err)
	cloudtest.Hold(t, d.Owner, 1, first)
	d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0)).Close()
	s := newSite(t, d)
	m := &member{trial: w, server: "http://127.0.0.1:2"}
	write(t, w.runtime("joined.json"), `{"Server":"http://127.0.0.1:2","Name":"trial","Sent":1}`)
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "satelle", "sign-ins", url.PathEscape(m.server)+".json")
	keep := func(hub string) {
		write(t, file, `{"server":"`+m.server+`","hub":"`+hub+`","principal":"ann","token":"the token of v2.3.4"}`)
	}
	keep("http://127.0.0.1:2")
	m.serve()
	m.says("the hub does not say which machine is prime")
	m.raise("sto_1")
	must(t, m.MayChange(t.Context(), "story new"))
	m.until("it works without the hub", func() bool { return m.ended("sto_1") })
	keep(s.hub)
	m.until("the ledger is sent", func() bool { j, err := m.Joined(); return err == nil && j.Unsent == 0 })
	m.says("this machine is prime under number")
	m.raise("sto_2")
	m.until("it goes on", func() bool { return m.ended("sto_2") })
}

func TestWorkWhoseCommitsAreOnAnotherHostWaitsUntilTheyAreFetched(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	c := w.clone()
	p := w.story("sto_1", "child")
	write(t, filepath.Join(p.dir, "new"), "x\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "New")
	must(t, w.Book.Revise("sto_1", w.revision("sto_1"), ann))
	events, err := w.store.Read(0)
	must(t, err)
	must(t, c.store.Append(events))
	must(t, c.Book.Follow())
	_, err = c.Revision(t.Context(), "sto_1")
	holds(t, err, "which this machine does not hold")
	due, err := c.Book.Due()
	must(t, err)
	for _, others := range []int{0, 1} {
		c.count("sto_2", others)
		c.count("sto_3", others)
		if why, full := c.room(t.Context(), due[0]); full || !strings.Contains(why, "fetch it from the machine") {
			t.Errorf("the work does not wait for its commits: %q, %t", why, full)
		}
		c.count("sto_2", -others)
		c.count("sto_3", -others)
	}
	git(t, c.child, "fetch", "--quiet", w.child, "satelle/sto_1")
	why, _ := c.room(t.Context(), due[0])
	if r, err := c.Revision(t.Context(), "sto_1"); err != nil || r.ID != w.revision("sto_1").ID || why != "" {
		t.Errorf("the work does not go on from its commits: %+v %v %q", r, err, why)
	}
}

func TestAHostWithoutTheAppliedCommitIsNotPrimeUntilItHasIt(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		url := strings.TrimSpace(git(t, b.Root, "remote", "get-url", "origin"))
		git(t, b.Root, "remote", "remove", "origin")
		write(t, filepath.Join(a.Root, folder, "scripts", "small"), "#!/bin/sh\necho it is still so\n")
		git(t, a.Root, "commit", "--quiet", "--all", "-m", "Again")
		a.apply()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		b.until("the other host has the ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
		a.stop()
		b.says("no machine is prime now")
		b.says("this machine cannot work until it is")
		time.Sleep(2 * again)
		if strings.Contains(b.said.String(), "this machine is prime under number") {
			t.Fatalf("AC4: a host that cannot work is prime:\n%s", b.said.String())
		}
		holds(t, b.MayChange(t.Context(), "story new"), "no machine is prime now")
		git(t, b.Root, "remote", "add", "origin", url)
		b.hasten()
		b.says("this machine is prime under number")
		b.raise("sto_1")
		b.until("it works once it has the commit", func() bool { return b.ended("sto_1") })

		must(t, b.setJoined(func(j *joined) *joined { j.Until = time.Time{}; return j }))
		holds(t, b.MayChange(t.Context(), "story new"), "has not taken the factory over yet")
	})
}

func TestAHostThatCannotTakeTheFactoryOverActsAsPrimeAtNoTimeAndGivesTheRoleBack(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		git(t, b.Root, "remote", "remove", "origin")
		write(t, filepath.Join(a.Root, folder, "scripts", "small"), "#!/bin/sh\necho it is still so\n")
		git(t, a.Root, "commit", "--quiet", "--all", "-m", "Again")
		a.apply()
		a.stop()
		var fetches, early atomic.Int32
		asked := func(r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == cloud.EventsPath {
				fetches.Add(1)
				if _, may := b.role.may(); may {
					early.Add(1)
				}
			}
		}
		b.asked.Store(&asked)
		b.serve()
		b.says("this machine cannot work until it is")
		b.until("a host that cannot work gives the role back", func() bool {
			hosts, err := a.askHosts(t.Context(), a.server, "trial")
			must(t, err)
			return !slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.Prime })
		})
		if _, may := b.role.may(); may || fetches.Load() == 0 || early.Load() != 0 {
			t.Errorf("AC2: it may act: %t, and it might %d times of %d before it had the ledger", may, early.Load(), fetches.Load())
		}
	})
}

func TestWhatWasLeftHalfDoneWhenTheLedgerWasFetchedIsDoneNextTime(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		a.raise("sto_1")
		a.until("it is done and sent", func() bool { j, err := a.Joined(); return err == nil && a.ended("sto_1") && j.Unsent == 0 })
		a.stop()
		at, err := client.SignedIn(b.server)
		must(t, err)
		head, err := at.Head(t.Context(), "trial")
		must(t, err)
		follow := func() error {
			j, err := b.joined()
			must(t, err)
			return b.follow(t.Context(), at, j, head, false, func() bool { return false })
		}
		part := b.runtime("joined.part")
		must(t, os.MkdirAll(part, 0o700))
		if err := follow(); err == nil {
			t.Fatal("what was fetched is noted though it cannot be written")
		}
		must(t, os.Remove(part))
		must(t, follow())
		if j, err := b.joined(); err != nil || j.Sent != head.Sequence {
			t.Errorf("the host does not note what the hub holds: %+v %v", j, err)
		}

		late := s.member(a.clone(), false)
		_, err = late.Join(t.Context(), late.server, "")
		must(t, err)
		a.raise("sto_2")
		must(t, late.store.Append(a.events0()[len(late.events0()):]))
		events := late.events0()
		last := events[len(events)-1]
		j, err := late.joined()
		must(t, err)
		must(t, late.follow(t.Context(), at, j, cloud.Head{Sequence: last.Sequence, Hash: last.Hash}, true, func() bool { return false }))
		if _, err := late.item("sto_2"); err != nil {
			t.Errorf("the book does not follow the ledger that is there: %v", err)
		}
	})
}

func withAgents(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	data, err := os.ReadFile(filepath.Join(stage, "factory", agentsFile))
	must(t, err)
	write(t, filepath.Join(w.Root, folder, agentsFile), string(data))
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Agents")
	return w
}

func (w *trial) told(id int64) (states map[string][]string, all int) {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	states = map[string][]string{}
	for _, e := range events {
		var said health
		if e.Operation != OpChecked {
			continue
		}
		must(w.t, json.Unmarshal([]byte(e.Evidence), &said))
		if said.ID == id {
			states[said.Agent] = append(states[said.Agent], said.State)
			all++
		}
	}
	return states, all
}

func (m *member) tells(id int64, want ...string) {
	m.t.Helper()
	states, _ := m.told(id)
	if len(states) != 4 {
		m.t.Errorf("host %d has records of %d agents and not of 4", id, len(states))
	}
	for name, got := range states {
		if !slices.Equal(got, want) {
			m.t.Errorf("the records of %s on host %d are %q and not %q", name, id, got, want)
		}
	}
}

func (m *member) counts(id int64, n int) {
	m.t.Helper()
	m.until("the agents of the host are recorded", func() bool { _, all := m.told(id); return all >= n })
}

func TestAnotherPrimeRecordsAnUnchangedAgentNoSecondTime(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pairOf(withAgents(t))
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		a.counts(1, 4)
		a.counts(2, 4)
		a.stop()
		s.memory.Seen(1, time.Now().Add(time.Hour))
		b.says("this machine is prime under number")
		b.raise("sto_1")
		b.until("the next prime works", func() bool { return b.ended("sto_1") })
		time.Sleep(2 * every)
		b.tells(1, cloud.Working)
		b.tells(2, cloud.Working)
	})
}

func TestAFactoryThatJoinsEndsWhatItRecordedAlone(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		w := withAgents(t)
		w.apply()
		m := s.member(w, false)
		m.serve()
		m.counts(0, 4)
		m.stop()
		_, err := m.Join(t.Context(), m.server, "")
		must(t, err)
		m.serve()
		m.counts(0, 8)
		m.counts(1, 4)
		time.Sleep(again + 2*every)
		m.tells(0, cloud.Working, cloud.Unchecked)
		m.tells(1, cloud.Working)
	})
}

func TestThePrimeRecordsAMachineThatIsGoneOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pairOf(withAgents(t))
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		a.counts(1, 4)
		a.counts(2, 4)
		b.stop()
		s.memory.Seen(2, time.Now().Add(-time.Minute))
		a.counts(2, 8)
		time.Sleep(again + 2*every)
		a.tells(1, cloud.Working)
		a.tells(2, cloud.Working, cloud.Unchecked)
	})
}

func TestTheLoadReachesTheHubOutsideTheLedger(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		w := newSmall(t)
		w.apply()
		m := s.member(w, false)
		_, err := m.Join(t.Context(), m.server, "")
		must(t, err)
		m.serve()
		m.until("the hub has the load", func() bool {
			hosts, err := m.askHosts(t.Context(), m.server, "trial")
			must(t, err)
			l := hosts[0].Load()
			return l != nil && l.Number == 2 && l.Most == 2 && strings.HasPrefix(l.Why, "all is within the limits") && len(l.Measures) == 8 && l.Measures[0].Name == cpuUse
		})
		for _, e := range m.events0() {
			if strings.Contains(e.Evidence, cpuUse) || strings.Contains(e.Evidence, "within the limits") {
				t.Errorf("the ledger holds the load: %+v", e)
			}
		}
	})
}

func (s *site) attendedPair() (a, b *member) {
	s.t.Helper()
	w := newSmall(s.t)
	w.edit(configFile, "[machine]\n", "[session]\ngone_after = \"1h\"\n[machine]\n")
	git(s.t, w.Root, "commit", "--quiet", "--all", "-m", "Say how long a session counts")
	return s.pairOf(w)
}

func (m *member) attended() Orchestrates {
	m.t.Helper()
	now, err := m.Status(m.t.Context())
	must(m.t, err)
	if now.Session == nil {
		m.t.Fatal("the status does not say whether a session is there")
	}
	return *now.Session
}

func TestThePrimeKnowsOfASessionOnAMachineThatStandsBy(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.attendedPair()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		if now := a.attended(); now.There || now.Heard != nil {
			t.Fatalf("before a session was heard the prime says %+v", now)
		}
		at := time.Now()
		must(t, b.hearSession(at))
		a.until("the prime knows of the session", func() bool { now := a.attended(); return now.There && now.Heard.Equal(at) })
	})
}

func TestTheNextPrimeGoesByWhatWasLastHeardOfASession(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.attendedPair()
		at := time.Now().Add(-30 * time.Minute)
		must(t, a.hearSession(at))
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		b.until("the other machine keeps when the session was heard", func() bool {
			heard, err := b.sessionHeard()
			must(t, err)
			return heard.Equal(at)
		})
		a.stop()
		s.memory.Revoked(1)
		b.says("this machine is prime under number")
		b.until("the machine before is gone at the hub", func() bool {
			hosts, err := b.askHosts(t.Context(), b.server, "trial")
			must(t, err)
			return len(hosts) == 1
		})
		if now := b.attended(); !now.There || !now.Heard.Equal(at) {
			t.Errorf("of a session heard at %s the next prime says %+v", at, now)
		}
	})
}

func TestTheNextPrimeGoesByASessionHeardOnAMachineThatHasLeftTheList(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.attendedPair()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		s.onlyWorks(a, 2, "attic")
		a.stop()
		b.says("this machine is prime under number")
		at := time.Now().Add(-30 * time.Minute)
		must(t, b.hearSession(at))
		b.until("the hub has when the session was heard", func() bool {
			hosts, err := a.askHosts(t.Context(), a.server, "trial")
			must(t, err)
			return slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.ID == 2 && h.SessionHeard().Equal(at) })
		})
		b.stop()
		s.silent(11*time.Minute, 2)
		if a.listsMachine(2) {
			t.Fatal("the machine is still listed")
		}
		a.serve()
		a.until("the next prime knows of the session", func() bool { now := a.attended(); return now.There && now.Heard.Equal(at) })
	})
}

func (s *site) forWork(w *trial) (m *member, b *browsertest.Browser) {
	s.t.Helper()
	return s.withKey(w, true)
}

func (s *site) withKey(w *trial, work bool) (m *member, b *browsertest.Browser) {
	s.t.Helper()
	m = s.member(w, false)
	return m, s.withOneKey(work, m)
}

func (s *site) withOneKey(work bool, all ...*member) *browsertest.Browser {
	s.t.Helper()
	name := "remotes"
	if !work {
		name = "person"
	}
	b := s.SignIn(all[0].server, cloudtest.Ann)
	private := all[0].newKey(b, name, "trial", work)
	for _, m := range all {
		_, err := client.LoginWithKey(s.t.Context(), m.server, private)
		must(s.t, err)
	}
	return b
}

func (m *member) commanded(act string) (Caller, error) {
	m.t.Helper()
	by, err := m.Caller(m.t.Context(), act)
	must(m.t, err)
	return by, m.ActsHere(m.t.Context(), by, act)
}

func (m *member) orchestrates() bool {
	m.t.Helper()
	by, err := m.commanded("story new")
	if by.Name != engine.Orchestrator || by.Kind != ledger.KindAgent || !slices.Equal(by.Roles, []string{engine.Orchestrator}) {
		m.t.Errorf("a command on a machine for work is of %+v", by)
	}
	return err == nil
}

func (m *member) raisesByCommand(id string) {
	m.t.Helper()
	by, err := m.commanded("story new")
	must(m.t, err)
	must(m.t, m.Book.Create(id, engine.Created{Title: id, Repository: "child"}, by.Actor))
}

func (m *member) isRefusedForThePrime() {
	m.t.Helper()
	hosts, err := m.askHosts(m.t.Context(), m.server, "trial")
	must(m.t, err)
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	if i < 0 || hosts[i].This {
		m.t.Fatalf("no other machine is prime: %+v", hosts)
	}
	_, err = m.commanded("story new")
	holds(m.t, err, "story new is refused here: "+cloud.NameOf(hosts, hosts[i].ID)+" is prime for this factory, so run it there")
}

func (m *member) newKey(b *browsertest.Browser, name, factory string, work bool) (private string) {
	m.t.Helper()
	at, err := client.SignedIn(m.server)
	must(m.t, err)
	_, err = at.NewKey(m.t.Context(), name, factory, work, func(_ string, args ...any) {
		cloudtest.Confirm(b, m.server, args[2].(string), "approve")
	}, func(text string) error { private = text; return nil })
	must(m.t, err)
	return private
}

func TestAMachineForWorkActsAsTheOrchestratorOnlyWhileItIsPrime(t *testing.T) {
	testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	person := s.member(w, false)
	_, err := person.Join(t.Context(), person.server, "")
	must(t, err)
	work, _ := s.forWork(w.clone())
	_, err = work.Join(t.Context(), work.server, "")
	must(t, err)
	device := s.member(w.clone(), true)
	keyed, _ := s.withKey(w.clone(), false)
	for _, m := range []*member{device, keyed} {
		_, err := m.Join(t.Context(), m.server, "")
		must(t, err)
	}
	user, err := Username()
	must(t, err)
	for name, m := range map[string]*member{"a person": person, "a device": device, "a key made without --work": keyed} {
		if by, err := m.Caller(t.Context(), "story new"); err != nil || by.Name != user || by.Kind != ledger.KindPerson || by.OnlyPrime {
			t.Errorf("a command on a machine signed in by %s is of %+v: %v", name, by, err)
		}
	}
	for _, m := range []*member{person, device, keyed} {
		_, err := client.Logout(t.Context(), m.server)
		must(t, err)
	}
	_, err = work.commanded("story new")
	holds(t, err, "story new is refused here: this machine is signed in for work only, and acts as the orchestrator only while it is prime and its serve runs")

	work.serve()
	work.until("a command on it acts as the orchestrator", work.orchestrates)
	by, err := work.commanded("story new")
	must(t, err)
	file := filepath.Join(t.TempDir(), "story.toml")
	write(t, file, "title = \"One\"\nrepository = \"child\"\n")
	id, err := work.NewStory(t.Context(), file, by.Actor)
	must(t, err)
	work.until("the story ends, and the server has all of it", func() bool {
		j, err := work.Joined()
		must(t, err)
		return work.ended(id) && j.Unsent == 0
	})
	for _, e := range work.events0() {
		if e.Subject == id && e.Operation == engine.OpCreated && (e.Actor != engine.Orchestrator || e.ActorKind != ledger.KindAgent) {
			t.Errorf("the log says that %s of kind %s raised the story", e.Actor, e.ActorKind)
		}
	}

	s.signsIn(person, person.server, false)
	_, err = person.Join(t.Context(), person.server, "")
	must(t, err)
	person.serve()
	person.says("this machine is prime under number")
	work.isRefusedForThePrime()
}

func TestAMachineForWorkDoesNothingThatIsLeftToAPerson(t *testing.T) {
	testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	user, err := Username()
	must(t, err)
	write(t, filepath.Join(w.Root, folder, "workflows", "asks.toml"), "name = \"asks\"\nstart = \"first\"\n[steps.first]\ngates = [\"liked\"]\npass = \"last\"\n[steps.last]\nend = true\n")
	write(t, filepath.Join(w.Root, folder, "workflows", "rules.toml"), "[gates.liked]\nperson = \"owner\"\n"+onlyRule)
	w.config(fmt.Sprintf("[people]\n%q = [\"owner\"]\n[actions]\nfirst = \"orchestrator\"\n[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n", user))
	person := engine.Actor{Name: user, Kind: ledger.KindPerson, Roles: []string{"owner", engine.Orchestrator}}
	_, err = w.Apply(t.Context(), Caller{Actor: person}, asFirst)
	must(t, err)
	m := s.member(w, false)
	_, err = m.Join(t.Context(), m.server, "")
	must(t, err)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, person))
	action, err := w.Book.Ask("sto_1", engine.Call{Kind: engine.CallDo, Title: "Pay", Reason: "it costs", Steps: []string{"pay"}}, person)
	must(t, err)
	must(t, w.Book.Release(action, "the card", person))
	must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "asks"}, person))
	_, err = w.made(t.Context(), "sto_2")
	must(t, err)
	w.recorded("sto_2")
	w.begin("sto_2", worker)

	s.withOneKey(true, m)
	for _, act := range []string{"reply", "answer", "apply"} {
		_, err := m.commanded(act)
		holds(t, err, act+" is refused here: ")
	}
	by, err := m.Caller(t.Context(), "answer")
	must(t, err)
	holds(t, w.Reply(action, engine.ReplyDone, "paid", by.Actor), "is only for the operator")
	for _, yes := range []bool{true, false} {
		holds(t, w.Answer("sto_2", "liked", yes, "it reads well", by.Actor), "gate liked is for the person owner to answer, and orchestrator is not")
	}
	by, err = m.Caller(t.Context(), "apply")
	must(t, err)
	_, err = w.Apply(t.Context(), by, asFirst)
	holds(t, err, "is applied, so this is not the first one")
	fresh := w.clone()
	_, err = fresh.Apply(t.Context(), by, asFirst)
	holds(t, err, "in person, and orchestrator is not that person")
	_, err = fresh.Apply(t.Context(), Caller{Actor: person}, asFirst)
	must(t, err)
	source, err := w.source()
	must(t, err)
	must(t, os.Remove(filepath.Join(w.runtime("commits", source), configFile)))
	_, err = w.Apply(t.Context(), by, Exception{As: engine.AsRepair, Reason: "it cannot be read"})
	holds(t, err, "in person, and orchestrator is not that person")
}

func TestAMachineForWorkStopsWhenItsKeyIsRevokedAlsoWhenItIsAlone(t *testing.T) {
	testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	person := s.member(w, false)
	_, err := person.Join(t.Context(), person.server, "")
	must(t, err)
	m, b := s.forWork(w.clone())
	_, err = m.Join(t.Context(), m.server, "")
	must(t, err)
	_, err = client.Logout(t.Context(), person.server)
	must(t, err)
	m.serve()
	m.says("this machine is prime under number")
	m.raise("sto_1")
	m.until("it works alone", func() bool { return m.ended("sto_1") })

	revokes(t, b, m.server)
	m.says("is no longer good")
	m.until("it may not act", func() bool { _, may := m.role.may(); return !may })
	m.raise("sto_2")
	idle := func(when string) {
		t.Helper()
		time.Sleep(again + 4*every)
		if did := operations(m.events0(), "sto_2"); slices.Contains(did, engine.OpStarted) {
			t.Errorf("AC4: %s it takes work: %v", when, did)
		}
	}
	idle("after its key was revoked")
	m.stop()
	said := len(m.said.String())
	m.serve()
	m.until("the next serve says so", func() bool { return strings.Contains(m.said.String()[said:], "is no longer good") })
	idle("started again")
}

func TestAMachineWhoseKeyIsRevokedTakesNoWorkWhileTheServerDoesNotAnswer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		starts bool
	}{{"serve goes on", false}, {"serve starts again", true}} {
		t.Run(c.name, func(t *testing.T) {
			testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
			s := newSite(t, cloudtest.Migrated(t))
			w := newSmall(t)
			w.apply()
			person := s.member(w, false)
			_, err := person.Join(t.Context(), person.server, "")
			must(t, err)
			m, b := s.forWork(w.clone())
			_, err = m.Join(t.Context(), m.server, "")
			must(t, err)
			_, err = client.Logout(t.Context(), person.server)
			must(t, err)
			m.serve()
			m.says("this machine is prime under number")

			revokes(t, b, m.server)
			m.says("is no longer good")
			m.until("it may not act", func() bool { _, may := m.role.may(); return !may })
			if c.starts {
				m.stop()
			}
			m.cut.Store(true)
			m.raise("sto_2")
			if c.starts {
				m.serve()
			}
			m.says("the hub does not say which machine is prime")
			time.Sleep(again + 4*every)
			if did := operations(m.events0(), "sto_2"); slices.Contains(did, engine.OpStarted) {
				t.Errorf("without the server it takes work: %v", did)
			}

			m.cut.Store(false)
			_, err = client.LoginWithKey(t.Context(), m.server, s.member(w.clone(), false).newKey(b, "next", "trial", true))
			must(t, err)
			m.until("signed in again it does the work", func() bool { return m.ended("sto_2") })
		})
	}
}

func TestALoneMachineThatDoesNotLeadDoesNotActAsPrime(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		w := newSmall(t)
		w.apply()
		m := s.member(w, false)
		_, err := m.Join(t.Context(), m.server, staff.Work)
		holds(t, err, "events that the server has not got, and only the prime sends them: join as lead and run satelle serve first")
		if j, err := m.Joined(); j != nil || err != nil {
			t.Errorf("a join that was refused is kept: %+v %v", j, err)
		}
		_, err = m.Join(t.Context(), m.server, staff.Lead)
		must(t, err)
		m.serve()
		const leads = "this machine is prime under number"
		m.says(leads)
		j, err := m.Join(t.Context(), m.server, staff.Work)
		must(t, err)
		if h := thisOf(j.Hosts); h.Does != staff.Work || h.Chose != "" || !h.Manages {
			t.Fatalf("the machine that was joined for work is %+v", h)
		}
		m.says("no machine is prime now, and this machine stands by for work")
		if j, err = m.Joined(); err != nil || j.Unsent != 0 {
			t.Errorf("it stands by with %+v %v", j, err)
		}
		const refusal = "apply is refused here: only the prime changes the factory, no machine is prime now, and this one cannot be: it does work"
		holds(t, m.MayChange(t.Context(), "apply"), refusal)
		m.cut.Store(true)
		if err := m.MayChange(t.Context(), "apply"); err == nil {
			t.Error("without the server a machine that does not lead changes the factory")
		}
		m.cut.Store(false)
		var beats atomic.Int64
		count := func(r *http.Request) {
			if r.URL.Path == cloud.PrimePath {
				beats.Add(1)
			}
		}
		m.asked.Store(&count)
		m.until("the server was asked again", func() bool { return beats.Load() >= 3 })
		holds(t, m.MayChange(t.Context(), "apply"), refusal)
		_, err = m.Join(t.Context(), m.server, staff.Lead)
		must(t, err)
		m.until("once it leads it is prime again", func() bool { return strings.Count(m.said.String(), leads) == 2 })
		must(t, m.MayChange(t.Context(), "apply"))
		m.raise("sto_1")
		m.until("it does the work", func() bool { return m.ended("sto_1") })
	})
}

func TestARemovedMachineStopsItsWorkAndWorksAgainOnceItJoins(t *testing.T) {
	t.Parallel()
	const removed = "this machine was removed from this factory, and satelle join brings it back"
	t.Run("one that works", func(t *testing.T) {
		testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
		s := newSite(t, cloudtest.Migrated(t))
		fl, left := s.leaving()
		a, b := fl.hosts[0], fl.hosts[1]
		s.removes(a, 2)
		b.says(removed)
		b.until("what its step started has ended", func() bool { return allDead(left["sto_2"]) })
		a.until("the prime takes the work back", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
		for _, when := range []string{"while its serve runs", "without its serve"} {
			if when == "without its serve" {
				b.stop()
			}
			now, err := b.Status(t.Context())
			must(t, err)
			if !now.Joined.Removed || slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool { return h.This || h.ID == 2 }) {
				t.Errorf("%s its status is %+v", when, now.Joined)
			}
		}
		b.serve()
		if got := a.did("sto_2", engine.OpStarted); slices.ContainsFunc(got[1:], func(a engine.Action) bool { return a.Worker == "host 2" }) {
			t.Errorf("the removed machine was given work: %+v", got)
		}
		_, err := b.Join(t.Context(), b.server, "")
		must(t, err)
		if j := b.at(); j.Removed || !thisOf(j.Hosts).TakesAny() {
			t.Errorf("once it has joined it stands as %+v", j)
		}
		a.until("it works again", func() bool {
			got := a.did("sto_2", engine.OpStarted)
			return len(got) > 1 && got[len(got)-1].Worker == "host 2"
		})
	})
	t.Run("one that was alone", func(t *testing.T) {
		testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
		s := newSite(t, cloudtest.Migrated(t))
		w := newSmall(t)
		w.apply()
		m := s.member(w, false)
		_, err := m.Join(t.Context(), m.server, "")
		must(t, err)
		m.serve()
		m.says("this machine is prime under number")
		m.stop()
		must(t, m.MayChange(t.Context(), "apply"))
		s.removes(m, 1)
		refused := m.MayChange(t.Context(), "apply")
		holds(t, refused, "apply is refused here: ")
		holds(t, refused, removed)
	})
}

func TestARemovedMachineWithEventsThatWereNeverSentJoinsAgainAndSetsThemAside(t *testing.T) {
	t.Parallel()
	for does, unsent := range map[string]int{staff.Lead: 1, staff.Work: 200} {
		t.Run(does, func(t *testing.T) {
			testutil.OnTheRealClock(t, "the key is made or revoked, or the machine removed, in Postgres")
			s := newSite(t, cloudtest.Migrated(t))
			a, b := s.pair()
			a.serve()
			a.says("this machine is prime under number")
			b.serve()
			b.says("and this machine stands by")
			a.until("both hold every event", func() bool {
				j, err := a.Joined()
				return err == nil && j.Unsent == 0 && slices.Contains(operations(a.events0(), ""), engine.OpRunningTaken) && slices.Equal(a.events0(), b.events0())
			})
			s.cutsOffPrime(a)
			a.stop()
			a.events(unsent)
			alone := a.events0()
			lost := len(alone) - len(b.events0())
			s.namesAnother(b)
			b.raise("sto_1")
			b.until("the next prime works, and all is sent", func() bool {
				j, err := b.Joined()
				return err == nil && b.ended("sto_1") && j.Unsent == 0
			})
			s.removes(b, 1)
			a.cut.Store(false)

			j, err := a.Join(t.Context(), a.server, does)
			must(t, err)
			if j.Aside != lost || j.Unsent != 0 || thisOf(j.Hosts).Does != does {
				t.Errorf("of %d events that were never sent the join says %d, and that %d are sent, as %+v", lost, j.Aside, j.Unsent, thisOf(j.Hosts))
			}
			if !slices.Equal(a.events0(), alone) {
				t.Error("the join changed the ledger")
			}
			a.serve()
			b.until("the ledger names what was set aside", func() bool { return len(b.asidesOf()) != 0 })
			a.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
			files, err := a.asideFiles()
			must(t, err)
			if said := b.asidesOf(); len(files) != 1 || len(said) != 1 || said[0].File != files[0] || said[0].Events != lost {
				t.Errorf("%d events were never sent, the files are %v, and the ledger says %+v", lost, files, said)
			}
		})
	}
}

func (m *member) leadsNotFor(d time.Duration) {
	m.t.Helper()
	for over := time.Now().Add(d); time.Now().Before(over); time.Sleep(20 * time.Millisecond) {
		if at := m.at(); m.mayAct() || at.led() {
			m.t.Fatalf("it leads while its state is not in place\n%s", m.said.String())
		}
	}
}

func (s *site) termNow() string {
	s.t.Helper()
	_, number, _ := s.memory.Prime()
	return fmt.Sprint(number)
}

func TestAMachineWithoutItsStateDoesNotTakeTheLead(t *testing.T) {
	t.Parallel()
	t.Run("after a start", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			a, b := s.pair()
			a.serve()
			a.says("this machine is prime under number")
			must(t, a.HandBack(t.Context()))
			lead := s.lead()
			letGo := b.holdsState("satelle 2.9.2")
			b.reopens()
			b.serve()
			b.says("(machine 1) is prime under number")
			b.leadsNotFor(2*again + 2*time.Second)
			s.stillLeads(lead, a)
			letGo()
			b.says("this machine is prime under number")
			b.keepsItsState()
		})
	})
	t.Run("after an update, when it led before", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			a, b := s.pair()
			b.serveNext(takes)
			b.says("this machine is prime under number")
			a.serve()
			a.says("(machine 2) is prime under number")
			must(t, a.HandBack(t.Context()))
			b.sentAll()
			b.handsOver()
			letGo := b.holdsState("satelle 2.9.2")
			s.passes(cloud.LeaseLife, b)
			must(t, b.callsWhile(&Opener{Runs: "satelle 2.9.2"}, func() error {
				a.says("this machine is prime under number")
				a.until("the prime knows that the other one makes its state", func() bool {
					h, _ := hostIn(a.role.known(), 2)
					return h.Making() && !h.Serves && h.Runs().Version == "2.9.2"
				})
				return nil
			}))
			lead := s.lead()
			b.serveNext(takes)
			b.says("(machine 1) is prime under number")
			b.leadsNotFor(2*again + 2*time.Second)
			s.stillLeads(lead, a)
			letGo()
			b.keepsItsState()
			a.until("the other one can be given work again", func() bool {
				h, _ := hostIn(a.role.known(), 2)
				return !h.Making() && h.Serves
			})
		})
	})
}

func TestTheFirstMachineWithItsStateLeads(t *testing.T) {
	t.Parallel()
	t.Run("of two", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			a, b := s.pair()
			first, second := a.holdsState("satelle 2.9.2"), b.holdsState("satelle 2.9.2")
			for _, m := range []*member{a, b} {
				m.reopens()
				m.serve()
				m.says("no machine is prime now")
			}
			a.leadsNotFor(again + 2*time.Second)
			b.leadsNotFor(again + 2*time.Second)
			second()
			b.says("this machine is prime under number")
			b.raise("sto_1")
			b.until("it leads the work", func() bool { return b.ended("sto_1") })
			first()
			a.keepsItsState()
			a.says("(machine 2) is prime under number")
		})
	})
	t.Run("alone", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			w := newSmall(t)
			w.apply()
			m := s.member(w, false)
			_, err := m.Join(t.Context(), m.server, "")
			must(t, err)
			m.holdsState("satelle 2.9.2")
			m.reopens()
			m.serve()
			m.says("this machine is prime under number")
			m.raise("sto_1")
			m.until("it works", func() bool { return m.ended("sto_1") })
			if !m.makesState() {
				t.Error("its state is in place already, so this shows nothing")
			}
		})
	})
	t.Run("when no state can be kept", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			a, b := s.pair()
			must(t, errors.Join(a.setJoined(func(j *joined) *joined {
				j.Hosts = b.at().Hosts
				j.Hosts[0].This, j.Hosts[1].This = true, false
				return j
			})))
			a.holdsState("satelle 2.9.2")()
			write(t, filepath.Join(a.runtime(stateFile), "in the way"), "x")
			a.reopens()
			a.serve()
			a.says("the state is not kept, so each command makes it, and that is tried again: ")
			a.says("this machine is prime under number")
		})
	})
}

func TestTheLeadMovesOnceWhileThePrimeMakesItsState(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		c := s.member(a.clone(), false)
		_, err := c.Join(t.Context(), c.server, "")
		must(t, err)
		a.serveNext(takes)
		a.says("this machine is prime under number")
		for _, m := range []*member{b, c} {
			m.serve()
			m.says("(machine 1) is prime under number")
		}
		a.sentAll()
		a.handsOver()
		letGo := a.holdsState("satelle 2.9.2")
		leads := func() *member {
			for _, m := range []*member{b, c} {
				if m.mayAct() {
					return m
				}
			}
			return nil
		}
		first := s.termNow()
		must(t, a.callsWhile(&Opener{Runs: "satelle 2.9.2"}, func() error {
			a.until("the others know that the prime makes its state", func() bool {
				h, _ := hostIn(b.role.known(), 1)
				return h.Making()
			})
			s.passes(time.Minute, a)
			a.until("another machine leads", func() bool { return leads() != nil })
			return nil
		}))
		lead, next := s.lead(), leads()
		if now := s.termNow(); first != "2" || now != "3" {
			t.Fatalf("the lead was under number %s and is under %s", first, now)
		}
		a.serveNext(takes)
		next.raise("sto_1")
		next.until("work is handed out meanwhile", func() bool { return next.ended("sto_1") })
		a.leadsNotFor(cloud.LeaseLife)
		s.stillLeads(lead, next)
		letGo()
		a.keepsItsState()
		next.until("all three can lead", func() bool {
			return !slices.ContainsFunc(next.role.known(), func(h cloud.Host) bool { return !h.Serves || h.Making() })
		})
		s.stillLeads(lead, next)
	})
}

func TestAMachineSaysEveryFlagThatEarlierServersKnow(t *testing.T) {
	t.Parallel()
	text, err := json.Marshal(Says())
	must(t, err)
	var said map[string]any
	must(t, json.Unmarshal(text, &said))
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
