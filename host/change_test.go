package host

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type replaceable struct {
	*shift
	t    *testing.T
	ctx  context.Context
	said cloudtest.Log
	next string
}

func (w *trial) replaceable(runs int) *replaceable {
	w.t.Helper()
	dir := w.t.TempDir()
	program := filepath.Join(dir, "satelle")
	write(w.t, program, "the program that runs")
	r := &replaceable{t: w.t, next: program + ".next"}
	write(w.t, r.next, fmt.Sprintf("#!/bin/sh\necho x >> %q\ntest $(wc -l < %q) -le %d && echo satelle 2.9.2\n", dir+"/asked", dir+"/asked", runs))
	must(w.t, os.Chmod(r.next, 0o755))
	var cancel context.CancelFunc
	r.ctx, cancel = context.WithCancel(context.Background())
	var err error
	r.shift, err = w.shift(r.ctx, program, "satelle 2.9.1", once(func(s string) { r.said.Write([]byte(s + "\n")) }))
	must(w.t, err)
	w.t.Cleanup(func() { cancel(); r.halt() })
	return r
}

func (r *replaceable) replace() {
	r.t.Helper()
	must(r.t, os.Rename(r.next, r.Program))
}

func (r *replaceable) until(what string, done func() bool) {
	r.t.Helper()
	testutil.Until(r.t, 10*time.Millisecond, what, done, r.said.String)
}

func (w *trial) holds(open string) {
	w.t.Helper()
	write(w.t, filepath.Join(w.Root, folder, "scripts", "small"), fmt.Sprintf("#!/bin/sh\nwhile [ ! -e %q ]; do sleep 0.05; done\necho it is so\n", open))
}

func (w *trial) counts(id string) map[string]int {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	n := map[string]int{}
	for _, did := range operations(events, id) {
		n[did]++
	}
	return n
}

func TestAProgramThatBreaksDuringTheWaitLapsesNothing(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	open := filepath.Join(t.TempDir(), "open")
	w.holds(open)
	w.edit(configFile, "[machine]\n", "[machine]\nchange_wait = \"1s\"\n")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
	w.apply()
	w.checkPasses()
	raise := func(id string) {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	ended := func(id string) func() bool {
		return func() bool { it, err := w.item(id); return err == nil && it.Ended }
	}
	raise("sto_1")
	r := w.replaceable(1)
	r.turn(r.ctx)
	r.until("the step is at work", func() bool { return w.counts("sto_1")[engine.OpStarted] == 1 })
	loop := r.done
	r.replace()
	must(t, r.step(r.ctx))
	if !r.f.ends.Load() || r.Change == nil || r.Next != "satelle 2.9.2" || r.Until == nil {
		t.Fatalf("serve does not wait to change its program: %+v", r.Change)
	}
	raise("sto_2")
	r.until("the time is over", func() bool {
		must(t, r.step(r.ctx))
		return r.Change == nil
	})
	if r.f.ends.Load() || r.done != loop || w.counts("sto_1")[engine.OpLapsed] != 0 || len(w.held()[worker])+len(w.held()[w.me()]) == 0 {
		t.Fatalf("the wait was not taken back whole: %v\n%s", w.counts("sto_1"), r.said.String())
	}
	if said := r.said.String(); !strings.Contains(said, "does not run") || !strings.Contains(said, "stays satelle 2.9.1") {
		t.Errorf("serve says\n%s", said)
	}
	write(t, open, "")
	r.until("both are done", func() bool { return ended("sto_1")() && ended("sto_2")() })
	for _, id := range []string{"sto_1", "sto_2"} {
		if n := w.counts(id); n[engine.OpStarted] != 1 || n[engine.OpFinished] != 1 || n[engine.OpLapsed] != 0 {
			t.Errorf("the record of %s is %v", id, n)
		}
	}
	must(t, r.step(r.ctx))
	if r.Change != nil {
		t.Error("a program that was found not to run is asked again")
	}
}

const (
	formOfNext         = "SATELLE_TEST_FORM"
	thisForm, nextForm = "satelle 2.9.1", "satelle 2.9.2"
)

func keepsNextState(t *testing.T, before string) string {
	return fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n\"version --takes\") echo 1 2 ;;\nversion*) echo %s ;;\n*)\n%s\nXDG_CONFIG_HOME=%q %s=%q exec %q \"$@\" ;;\nesac\n",
		nextForm, before, t.TempDir(), formOfNext, nextForm, os.Args[0])
}

func (w *trial) replacedBy(next string) *replaceable {
	w.t.Helper()
	w.apply()
	w.checkPasses()
	w.start.by = &Opener{Form: thisForm, Runs: thisForm}
	w.looksAtStart()
	must(w.t, w.keepsStart(w.t.Context()))
	must(w.t, w.fitsNext(thisForm))
	r := w.replaceable(9)
	w.t.Cleanup(r.endsKeeping)
	write(w.t, r.next, next)
	must(w.t, os.Link(r.Program, r.Program+".prev"))
	r.turn(r.ctx)
	r.replace()
	return r
}

func (r *replaceable) steps(what string, done func() bool) {
	r.t.Helper()
	r.until(what, func() bool {
		must(r.t, r.step(r.ctx))
		return done()
	})
}

func (r *replaceable) works(id string) {
	r.t.Helper()
	must(r.t, r.f.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	r.steps(id+" ends", func() bool { it, err := r.f.item(id); return err == nil && it.Ended })
	if r.Change != nil || r.f.ends.Load() {
		r.t.Errorf("serve has announced the change before the state is in place: %+v", r.Change)
	}
}

func TestWorkGoesOnWhenTheStateForTheNextProgramIsNotMade(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ breaks, why string }{
		"it fails":     {"echo the disk is full >&2; exit 1", "exit status 1: the disk is full"},
		"it is killed": {"kill -9 $$", "signal: killed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, mended := newSmall(t), filepath.Join(t.TempDir(), "mended")
			r := w.replacedBy(keepsNextState(t, fmt.Sprintf("test -e %q || { %s; }", mended, c.breaks)))
			const fault = "the state for satelle 2.9.2 is not made, so serve stays satelle 2.9.1 and hands out work, and that is tried again: "
			r.steps("the log says why", func() bool { return strings.Contains(r.said.String(), fault+c.why) })
			r.works("sto_1")
			if p := w.prepares.Load(); p == nil || p.Fault != c.why || p.All == 0 {
				t.Errorf("the machine tells of it as %+v", p)
			}
			write(t, mended, "")
			r.works("sto_2")
			if err := w.fitsNext(thisForm); err != nil {
				t.Errorf("the state of the program that runs is gone: %v", err)
			}
			r.keeps.again = time.Now()
			r.steps("serve goes on as the next program", func() bool { return r.Change != nil })
			if err := w.fitsNext(nextForm); err != nil || w.prepares.Load() != nil {
				t.Errorf("the change is announced without its state: %v, %+v", err, w.prepares.Load())
			}
		})
	}
}

func TestAProgramThatCannotMakeItsStateBeforeIsTakenAsBefore(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	r := w.replacedBy(keepsNextState(t, "echo satelle COMMAND >&2; exit 2"))
	r.steps("the change is announced", func() bool { return r.Change != nil })
	if said := r.said.String(); !strings.Contains(said, "satelle 2.9.2 cannot make its state before") || w.prepares.Load() != nil {
		t.Errorf("serve tells of %+v and says\n%s", w.prepares.Load(), said)
	}
}

func TestAProgramThatIsPutBackEndsTheMakingOfTheStateForTheOther(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	r := w.replacedBy(keepsNextState(t, ""))
	held, err := w.locks(stateLock, answering)
	must(t, err)
	defer held.Close()
	r.steps("all events are read", func() bool { p := w.prepares.Load(); return p != nil && p.Done != 0 && p.Done == p.All })
	must(t, os.Rename(r.Program+".prev", r.Program))
	must(t, r.step(r.ctx))
	if now, err := w.served(); err != nil || now.Prepares != nil || w.prepares.Load() != nil || r.keeps.done != nil || w.makesState() {
		t.Errorf("the making goes on: %+v, %v", now, err)
	}
	held.Close()
	r.works("sto_1")
	must(t, w.fitsNext(thisForm))
}

func TestStatusFollowsAProgramThatIsReplacedDuringTheWait(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	r := w.replaceable(9)
	w.share.tasks[1] = &task{cancel: func() {}}
	for _, c := range []struct {
		program, next string
		takes         bool
	}{{takes, "satelle 2.9.2", true}, {"#!/bin/sh\ntest \"$*\" = version && echo satelle 2.9.3\n", "satelle 2.9.3", false}, {takes, "satelle 2.9.2", true}} {
		write(t, r.next, c.program)
		must(t, os.Chmod(r.next, 0o755))
		r.replace()
		must(t, r.step(r.ctx))
		if now, err := w.served(); err != nil || now.Change == nil || now.Next != c.next || now.Takes != c.takes {
			t.Errorf("serve.json says %+v, %v, and the program is %s", now.Change, err, c.next)
		}
	}
}

func TestALoopThatEndedForAProgramThatThenBreaksIsBegunAgain(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.checkPasses()
	r := w.replaceable(1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	r.replace()
	r.turn(ctx)
	go func() { done <- r.run(ctx) }()
	r.until("serve says that it stays", func() bool { return strings.Contains(r.said.String(), "stays satelle 2.9.1") })
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, ann))
	r.until("what is raised later is done", func() bool { it, err := w.item("sto_1"); return err == nil && it.Ended })
	cancel()
	must(t, <-done)
}

func TestAHostThatStandsByBeginsNothingWhenTheChangeIsTakenBack(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	r := b.replaceable(1)
	b.role.set(true, true, 0, time.Time{})
	stands := func() {
		t.Helper()
		if _, may := b.role.may(); may || r.done != nil {
			t.Errorf("a host that stands by works: %t %v\n%s", may, r.done, r.said.String())
		}
	}
	r.turn(r.ctx)
	stands()
	r.replace()
	must(t, r.step(r.ctx))
	if r.Change != nil || r.f.ends.Load() || !strings.Contains(r.said.String(), "stays satelle 2.9.1") {
		t.Errorf("the change is not taken back: %+v\n%s", r.Change, r.said.String())
	}
	stands()
	r.turn(r.ctx)
	stands()
	hosts, err := a.askHosts(t.Context(), a.server, "trial")
	must(t, err)
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime }); i < 0 || !hosts[i].This {
		t.Errorf("the prime lost its role: %+v", hosts)
	}

	left := b.clone().replaceable(9)
	left.replace()
	if err := left.step(left.ctx); !errors.As(err, new(Replaced)) {
		t.Errorf("a host where nothing runs does not go on at once: %v", err)
	}
	var kept served
	must(t, json.Unmarshal([]byte(read(t, left.f.runtime(), "serve.json")), &kept))
	if kept.Change == nil || kept.Next != "satelle 2.9.2" {
		t.Errorf("what serve waits for is written as %+v", kept)
	}
}

func (m *member) serveReplaceable() (replace func(), over chan error) {
	m.t.Helper()
	m.serveNext("#!/bin/sh\necho satelle 2.9.2\n")
	return m.replace, m.over
}

func (m *member) replace() { must(m.t, os.Rename(m.next, strings.TrimSuffix(m.next, ".next"))) }

func (m *member) serveNext(next string) {
	m.t.Helper()
	m.reopens()
	program := filepath.Join(m.t.TempDir(), "satelle")
	write(m.t, program, "the program that runs")
	m.next = program + ".next"
	write(m.t, m.next, next)
	must(m.t, os.Chmod(m.next, 0o755))
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan error, 1)
	m.over, m.cancel = over, cancel
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		over <- whenFree(func() error {
			return m.serveAs(ctx, program, cmp.Or(m.form, "satelle 2.9.1"), func(s string) {
				m.said.Write([]byte(s + "\n"))
				if m.hears != nil {
					m.hears(s)
				}
			})
		})
	}()
	m.stop = func() { cancel(); <-ended }
	m.t.Cleanup(m.stop)
	m.until("serve knows its program", func() bool { now, err := m.served(); return err == nil && now.Program == program })
}

func (m *member) goesOn(over chan error) {
	m.t.Helper()
	var err error
	m.until("serve goes on as the new program", func() bool {
		select {
		case err = <-over:
			return true
		default:
			return false
		}
	})
	if !errors.As(err, new(Replaced)) {
		m.t.Fatalf("serve ended with %v\n%s", err, m.said.String())
	}
	m.stop()
	must(m.t, m.Close())
	m.Factory, err = Open(m.Root)
	must(m.t, err)
	m.serve()
}

func (fl *fleet) shares() (a, b *member, replace func(), over chan error) {
	fl.t.Helper()
	a, b = fl.hosts[0], fl.hosts[1]
	replace, over = b.serveReplaceable()
	fl.ready()
	a.until("the check of the prime passes", func() bool { return a.checkNow().State == cloud.CheckPassed })
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	a.raise("sto_2")
	a.until("the other host works on the second", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
	if who := []string{a.runs("sto_1"), a.runs("sto_2")}; !slices.Equal(who, []string{"host 1", "host 2"}) {
		fl.t.Fatalf("the work is with %v", who)
	}
	b.until("the other host knows of its work", b.started("sto_2"))
	return a, b, replace, over
}

func (m *member) starts(id, step string) (n int) {
	m.t.Helper()
	for _, a := range m.did(id, engine.OpStarted) {
		if a.Step == step && a.Gate == "" {
			n++
		}
	}
	return n
}

func TestAHostThatStandsByEndsTheWorkItWasGivenBeforeItChangesItsProgram(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a, b, replace, over := fl.shares()
	replace()
	b.until("serve waits", func() bool { now, err := b.Status(t.Context()); return err == nil && now.Change != nil })
	a.raise("sto_3")
	a.lists("sto_3", func(s Status) []Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: it starts nothing new until it has changed its program")
	select {
	case err := <-over:
		t.Fatalf("serve did not wait for the work it was given: %v\n%s", err, b.said.String())
	default:
	}
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	b.goesOn(over)
	a.until("the new program is given the third", func() bool { return a.runs("sto_3") == "host 2" })
	for _, id := range []string{"sto_1", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		a.until(id+" ends", func() bool { return a.ended(id) })
		if n := a.starts(id, "first"); n != 1 || len(a.did(id, engine.OpLapsed)) != 0 {
			t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.did(id, engine.OpLapsed))
		}
	}
}

func TestWhatAHostThatStandsByCutsOffLapsesAndIsStartedAgain(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		s.grace = "change_wait = \"1s\"\n"
		fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
		a, b, replace, over := fl.shares()
		replace()
		b.goesOn(over)
		a.until("what was cut off has lapsed", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
		for _, id := range []string{"sto_1", "sto_2"} {
			write(t, filepath.Join(fl.stage, "open-"+id), "")
		}
		for i, id := range []string{"sto_1", "sto_2"} {
			a.until(id+" ends", func() bool { return a.ended(id) })
			if n := a.starts(id, "first"); n != i+1 || len(a.did(id, engine.OpLapsed)) != i {
				t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.did(id, engine.OpLapsed))
			}
		}
	})
}

func (s *site) handing(config string, flows, scripts map[string]string) (fl *fleet, a, b *member) {
	s.t.Helper()
	s.hands = true
	fl = s.fleet(2, config, flows, scripts)
	fl.ready()
	return fl, fl.hosts[0], fl.hosts[1]
}

func agents(more string) map[string]string {
	return map[string]string{"small.toml": works, "../skills/do.md": "Do it.\n", "../agents.toml": coder, "rules.toml": more + "[[workflows.rule]]\nworkflow = \"small\"\n"}
}

func (m *member) overhears(what string) (found *atomic.Bool) {
	found = &atomic.Bool{}
	asked := func(r *http.Request) {
		data, err := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		if err == nil && strings.Contains(string(data), what) {
			found.Store(true)
		}
	}
	m.asked.Store(&asked)
	return found
}

func leasesOf(t *testing.T, s *site, where string) []string {
	t.Helper()
	return column(t, s.Owner, "SELECT id::text FROM cloud.leases WHERE "+where)
}

func TestAHostThatStandsByHandsItsAgentToTheNewProgram(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.items = 2
	fl, a, b := s.handing("", agents(""), nil)
	fl.able("coder")
	a.until("each has two places", func() bool {
		return !slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { o, _ := a.offerOf(h); return o.Items != 2 })
	})
	door := a.holdsContent("the door.png", "a door")
	b.holdsContent("the door.png", "a door")
	var goOn []func()
	of := map[string][]string{}
	for i := range 3 {
		id := fmt.Sprintf("sto_stand%d", i)
		goOn = append(goOn, a.paused(id))
		must(t, a.Book.Create(id, engine.Created{Title: id, Repository: "child", Attachments: []ledger.Attachment{door}}, ann))
		a.atWork(id)
		of[a.runs(id)] = append(of[a.runs(id)], id)
	}
	if len(of["host 1"]) != 2 || len(of["host 2"]) != 1 {
		t.Fatalf("the work is with %v", of)
	}
	id := of["host 2"][0]
	leases := leasesOf(t, s, "host = 2")
	leaves := b.overhears(`"leaves":true`)
	r := b.handsOver()
	if len(r.Work) != 1 || r.Work[0].Item != id {
		t.Fatalf("%+v was handed over", r.Work)
	}
	if l := r.Work[0].Lease; l == nil || fmt.Sprint(l.ID) != leases[0] {
		t.Errorf("the work is handed over under the lease %+v and not %s", l, leases[0])
	}
	reads := func(when string) {
		t.Helper()
		if data, err := os.ReadFile(b.copiesFor(r.Work[0].Session)[0]); err != nil || string(data) != "a door" {
			t.Errorf("%s the agent reads %q of what came with its story: %v", when, data, err)
		}
	}
	reads("after the hand-over")
	b.serveNext(takes)
	a.raise("sto_more")
	a.until("another is done meanwhile", func() bool { return a.ended("sto_more") })
	if who := a.did("sto_more", engine.OpStarted)[0].Worker; who != "host 2" {
		t.Errorf("the free place was on host 2, and the work went to %s", who)
	}
	if now := leasesOf(t, s, "host = 2"); !slices.Contains(now, leases[0]) || leaves.Load() {
		t.Errorf("the lease was %v and is %v, and the hub was told that the host leaves: %v", leases, now, leaves.Load())
	}
	reads("under the new program")
	write(t, filepath.Join(b.workDir(id), "late"), "x\n")
	for _, let := range goOn {
		let()
	}
	for i := range 3 {
		a.once(fmt.Sprintf("sto_stand%d", i))
	}
	b.noCopies()
	it, err := a.item(id)
	must(t, err)
	if got := git(t, a.child, "show", it.Revision.ID+":late"); got != "x" || len(began(id)) != 1 {
		t.Errorf("the prime has %q of what the agent made, and it began %d times", got, len(began(id)))
	}
}

func TestAPrimeThatLosesItsRoleAfterTheHandOverGoesOn(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, a, b := s.handing("", agents(""), nil)
	fl.able("coder")
	id := "sto_role"
	goOn := a.paused(id)
	a.raise(id)
	pid := a.atWork(id)
	a.until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	if a.runs(id) != "host 1" {
		t.Fatalf("the work is with %s", a.runs(id))
	}
	leaves := a.overhears(`"leaves":true`)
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
	a.says("(machine 2) is prime under number")
	if leaves.Load() || dead(pid) {
		t.Errorf("the hub was told that the host leaves: %v, and the agent has ended: %v", leaves.Load(), dead(pid))
	}
	goOn()
	b.once(id)
	if n := len(began(id)); n != 1 {
		t.Errorf("the agent began %d times", n)
	}
}

const askedFlow = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func (s *site) asking() (fl *fleet, a, b *member) {
	s.t.Helper()
	return s.handing("secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{"small.toml": askedFlow,
		"rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nsecrets = [\"ONE\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"},
		map[string]string{"one": "cat ../one\n", "send": "true\n", "reply": "pwd >> $stage/replies\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\necho \"it is so\"\n"})
}

func (m *member) keeps(value string) {
	m.t.Helper()
	write(m.t, filepath.Join(filepath.Dir(m.Root), "one"), value+"\n")
	m.able.forget(secretOf("ONE"))
	m.until("it has the secret", func() bool { return slices.Contains(m.able.offer(nil).Has, secretOf("ONE")) })
}

func (fl *fleet) checksOnce(a *member) {
	fl.t.Helper()
	write(fl.t, filepath.Join(fl.stage, "open"), "")
	a.once("sto_1")
	if got := strings.Count(read(fl.t, fl.stage, "replies"), "\n"); got != 1 {
		fl.t.Errorf("the check ran %d times\n%s", got, a.said.String())
	}
}

func TestACheckThatRunsHereStaysHereWhenWhatIsKnownHasRunOut(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, a, b := s.asking()
	a.keeps("a-value-of-one-4712")
	b.keeps("a-value-of-one-4712")
	a.until("the prime knows it", func() bool {
		return !slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { o, _ := a.offerOf(h); return !slices.Contains(o.Has, secretOf("ONE")) })
	})
	a.raise("sto_1")
	a.until("the check runs", func() bool { at, _ := os.ReadFile(filepath.Join(fl.stage, "replies")); return len(at) > 0 })
	if at := read(t, fl.stage, "replies"); !strings.HasPrefix(at, a.Root) {
		t.Fatalf("the check runs in %s", at)
	}
	r := a.handsOver()
	r.Found[secretOf("ONE")] = keptFinding{Until: time.Now().Add(-time.Hour)}
	a.rewrite(r)
	must(t, os.Remove(filepath.Join(filepath.Dir(a.Root), "one")))
	gives := a.overhears(`"turn":1`)
	a.serveNext(takes)
	a.until("the new program is prime", func() bool { return strings.Count(a.said.String(), "this machine is prime under number") == 2 })
	a.until("it knows that the secret is gone", func() bool { return a.able.offer(nil).Lacks[secretOf("ONE")] != "" })
	fl.checksOnce(a)
	if gives.Load() {
		t.Error("the check was given to a host")
	}
}

func TestACheckOnAnotherHostIsAnsweredOnceWhenThePrimeChanges(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, a, b := s.asking()
	b.keeps("a-value-of-one-4712")
	a.raise("sto_1")
	a.until("the check runs", func() bool { at, _ := os.ReadFile(filepath.Join(fl.stage, "replies")); return len(at) > 0 })
	if at := read(t, fl.stage, "replies"); !strings.HasPrefix(at, b.Root) {
		t.Fatalf("the check runs in %s", at)
	}
	before := leasesOf(t, s, "turn = 1")
	if r := a.handsOver(); len(r.Expected) != 1 || len(r.Work) != 0 {
		t.Errorf("%+v was handed over, and %+v is expected", r.Work, r.Expected)
	}
	a.serveNext(takes)
	a.until("the new program is prime", func() bool { return strings.Count(a.said.String(), "this machine is prime under number") == 2 })
	a.until("it waits for the answer", func() bool { a.share.mu.Lock(); defer a.share.mu.Unlock(); return len(a.share.errands) == 1 })
	if now := leasesOf(t, s, "turn = 1"); !slices.Equal(now, before) || len(now) != 1 {
		t.Errorf("the lease was %v and is %v", before, now)
	}
	fl.checksOnce(a)
}

func TestAColdReviewOnAHostThatStandsByKeepsItsSession(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	flows := agents("[gates.liked]\nreview = \"do\"\nagents = [\"coder\"]\n")
	flows["small.toml"] = strings.Replace(askedFlow, "asked", "liked", 1)
	fl, a, b := s.handing("", flows, map[string]string{"small": "true\n"})
	fl.able("coder")
	one, two := "sto_cold1", "sto_cold2"
	goOn := []func(){a.paused(one), a.paused(two)}
	a.raise(one)
	a.atWork(one)
	a.raise(two)
	a.atWork(two)
	r := b.handsOver()
	if len(r.Work) != 1 || r.Work[0].Item != two || r.Work[0].Kind != engine.KindCold || r.Work[0].Session == "" {
		t.Fatalf("%+v was handed over", r.Work)
	}
	over, empty, reads := b.runtime("sessions", "over", "repositories"), b.runtime("sessions", "over", "start"), filepath.Join(b.sessionDir(r.Work[0].Session), "repositories")
	must(t, errors.Join(os.MkdirAll(over, 0o700), os.MkdirAll(empty, 0o700)))
	b.serveNext(takes)
	b.until("the files of a reader that is over are removed", func() bool { return !exists(over) && !exists(empty) })
	if !exists(filepath.Join(reads, "child")) {
		t.Error("the reader that goes on has lost the files of the repositories")
	}
	for _, let := range goOn {
		let()
	}
	a.once(two)
	named := false
	for _, e := range a.events0() {
		named = named || e.Subject == two && e.Operation == engine.OpFinished && strings.Contains(e.Evidence, r.Work[0].Session)
	}
	if n := len(began(two)); n != 1 || !named {
		t.Errorf("the review was begun %d times, and its session is named: %v", n, named)
	}
	if exists(filepath.Join(b.sessionDir(r.Work[0].Session), "checkout")) {
		t.Error("the files that were reviewed are still there")
	}
	if exists(reads) {
		t.Error("the files of the repositories are still there")
	}
}

func TestAProgramThatBreaksAtTheLastMomentLeavesThePrimeAsItWas(t *testing.T) {
	t.Parallel()
	m := alone(t, agentWork())
	asked := filepath.Join(t.TempDir(), "asked")
	goOn := m.paused("sto_last1")
	m.serveNext("#!/bin/sh\ntest \"$*\" != \"version --takes\" || { echo 1 2; exit; }\necho x >> " + asked + "\ntest $(wc -l < " + asked + ") -le 1 && echo satelle 2.9.2\n")
	m.raise("sto_last1")
	pid := m.atWork("sto_last1")
	m.replace()
	m.says("stays satelle 2.9.1")
	m.raise("sto_last2")
	m.once("sto_last2")
	if said := m.said.String(); !strings.Contains(said, "which takes over what runs") || strings.Contains(said, "is handed over") || exists(m.runtime(handedFile)) || dead(pid) {
		t.Errorf("serve says\n%s", said)
	}
	goOn()
	m.once("sto_last1")
}

func TestWorkThatWaitsForTheGitRemoteOrTheHubGoesWithTheChange(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		away  func(fl *fleet, b *member, away bool)
		waits func(b *member) bool
		right func(b *member, r handover) bool
	}{
		{"the git remote", func(fl *fleet, _ *member, away bool) {
			from, to := fl.bare, fl.bare+"-away"
			if !away {
				from, to = to, from
			}
			must(fl.t, os.Rename(from, to))
		}, func(b *member) bool {
			return len(b.share.hands) == 1 && b.share.hands[0].phase == pushing
		}, func(b *member, r handover) bool {
			e := r.Work[0]
			return e.Parcel != nil && e.Parcel.Now != nil && e.Parcel.Report.Verdict == engine.Passed && !e.Since.IsZero() && e.Process == nil &&
				e.Parcel.Now.ID == git(b.t, b.workDir("sto_2"), "rev-parse", "HEAD")
		}},
		{"the hub", func(_ *fleet, b *member, away bool) { b.cut.Store(away) }, func(b *member) bool {
			for _, t := range b.share.tasks {
				return t.result != ""
			}
			return false
		}, func(_ *member, r handover) bool {
			return len(r.Work) == 0 && len(r.Results) == 1 && r.Results[0].Result != ""
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl, a, b := s.handing("", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
			for _, id := range []string{"sto_1", "sto_2"} {
				a.raise(id)
				a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
			}
			c.away(fl, b, true)
			write(t, filepath.Join(fl.stage, "open-sto_2"), "")
			b.until("the result waits", func() bool {
				b.share.mu.Lock()
				defer b.share.mu.Unlock()
				return c.waits(b)
			})
			if r := b.handsOver(); !c.right(b, r) {
				t.Fatalf("%+v was handed over", r)
			}
			b.serveNext(takes)
			c.away(fl, b, false)
			a.once("sto_2")
			if got := read(t, fl.stage, "sto_2"); got != "start\n" {
				t.Errorf("the script ran as %q", got)
			}
			write(t, filepath.Join(fl.stage, "open-sto_1"), "")
			a.once("sto_1")
		})
	}
}

func TestAHostIsGivenWorkBeforeItHasLookedAtItselfAgain(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, a, b := s.handing("secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", agents(""),
		map[string]string{"one": "[ ! -e $stage/hang ] || { touch $stage/hangs; while [ -e $stage/hang ]; do sleep 0.1; done; }\necho a-value-of-one-4712\n"})
	fl.able("coder")
	goOn := a.paused("sto_look1")
	a.raise("sto_look1")
	a.atWork("sto_look1")
	r := b.handsOver()
	r.Found[secretOf("ONE")] = keptFinding{Until: time.Now().Add(-time.Hour)}
	b.rewrite(r)
	write(t, filepath.Join(fl.stage, "hang"), "")
	b.serveNext(takes)
	b.until("the command hangs", func() bool { return exists(filepath.Join(fl.stage, "hangs")) })
	a.raise("sto_look2")
	a.once("sto_look2")
	if who := a.did("sto_look2", engine.OpStarted)[0].Worker; who != "host 2" {
		t.Errorf("the work went to %s", who)
	}
	must(t, os.Remove(filepath.Join(fl.stage, "hang")))
	goOn()
	a.once("sto_look1")
}
func TestAProgramThatIsStillHeldOpenIsAskedAgain(t *testing.T) {
	t.Parallel()
	path := installed(t, "satelle 2.9.2")
	open, err := os.OpenFile(path, os.O_WRONLY, 0)
	must(t, err)
	defer open.Close()
	time.AfterFunc(5*between, func() { open.Close() })
	if said, err := versionOf(t.Context(), path); said != "satelle 2.9.2" || err != nil {
		t.Errorf("it says %q, %v", said, err)
	}
}

func TestAProgramThatAnswersLateIsTaken(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"it says its version late":       "sleep 3\necho satelle 2.9.2\n",
		"a child of it holds its output": "sleep 0.5 &\necho satelle 2.9.2\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			program := filepath.Join(t.TempDir(), "satelle")
			write(t, program, "#!/bin/sh\n"+script)
			must(t, os.Chmod(program, 0o755))
			if said, err := versionOf(t.Context(), program); err != nil || said != "satelle 2.9.2" {
				t.Errorf("AC1: it says %q, %v", said, err)
			}
		})
	}
}
