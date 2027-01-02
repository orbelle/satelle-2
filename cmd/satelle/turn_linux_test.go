package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const whileEarly = "sequence BETWEEN 50 AND 150"

func newLong(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.grow(func(g *grown, _ *engine.Book) { g.adds(300, "host.checked", "", "", "it is so") })
	w.ok("status")
	return w
}

func (w *world) other() *world {
	w.t.Helper()
	other := w.small("other", oneCommand)
	other.ok("apply")
	w.t.Cleanup(func() {
		if other.serving != nil {
			other.kill()
		}
	})
	return other
}

func (w *world) starts(args ...string) *testutil.Program {
	w.t.Helper()
	return testutil.Start(w.t, w.command(args...))
}

func (w *world) comesToTurn(p *testutil.Program) {
	w.t.Helper()
	settings := filepath.Join(w.stage, ".config")
	for _, e := range w.env {
		if to, is := strings.CutPrefix(e, "XDG_CONFIG_HOME="); is {
			settings = to
		}
	}
	turn := filepath.Join(settings, "satelle/whole/turn")
	w.until(strings.Join(p.Cmd.Args[1:], " ")+" takes its turn or waits for it", func() bool {
		p.Alive()
		return w.hasOpen(p, turn)
	})
}

func (w *world) reading(args ...string) *testutil.Program {
	w.t.Helper()
	p := w.starts(args...)
	w.comesToTurn(p)
	w.worksOn(p, "ledger.db")
	return p
}

func (w *world) wait(waiting ...*testutil.Program) {
	w.t.Helper()
	for _, p := range waiting {
		w.comesToTurn(p)
	}
	for range 10 {
		time.Sleep(100 * time.Millisecond)
		for _, p := range waiting {
			p.Alive()
		}
	}
	for _, p := range waiting {
		if used := w.usedBy(p.Cmd.Process.Pid); used >= time.Second/2 {
			w.t.Errorf("%q took %s of the processor while it waits", p.Cmd.Args[1:], used)
		}
	}
}

func (w *world) succeed(all ...*testutil.Program) {
	w.t.Helper()
	for _, p := range all {
		if err := p.Wait(); err != nil {
			w.t.Errorf("%q waited and ended with %v:\n%s", p.Cmd.Args[1:], err, p.Said())
		}
	}
}

func (w *world) madeOnce() {
	w.t.Helper()
	lines, err := filepath.Glob(w.path("runtime/remade/*"))
	w.must(err)
	if len(lines) != 1 {
		w.t.Errorf("the state was made %d times", len(lines))
	}
	w.must(os.RemoveAll(w.path("runtime/remade")))
}

func TestCommandsThatStartTogetherMakeTheStateOnce(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	other := w.other()
	id := other.story("A story", "a text", "")
	show, list := []string{"story", "show", id}, []string{"story", "ls"}
	shown, listed := other.ok(show...), other.ok(list...)
	w.readsForever(whileEarly)
	w.must(os.RemoveAll(other.path("runtime/remade")))
	for name, spoils := range map[string]func(){
		"missing":         other.losesItsState,
		"of another form": other.keepsAnotherForm,
		"of another ledger": func() {
			other.onState(func(db *sql.DB) error { _, err := db.Exec("UPDATE head SET hash = 'another'"); return err })
		},
	} {
		spoils()
		first := w.reading("doctor")
		showing, listing := other.starts(show...), other.starts(list...)
		all := []*testutil.Program{showing, listing, other.starts("status"), other.starts("query", question(`"stories":{}`))}
		other.wait(all...)
		first.Kill()
		other.succeed(all...)
		t.Log("state.db was " + name)
		other.madeOnce()
		if got := strings.TrimSpace(showing.Said()); got != shown {
			t.Errorf("story show prints\n%s\nand before\n%s", got, shown)
		}
		if got := strings.TrimSpace(listing.Said()); got != listed {
			t.Errorf("story ls prints\n%s\nand before\n%s", got, listed)
		}
	}
}

func TestOnlyOneCommandOfAUserReadsAWholeLedgerAtATime(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	other := w.other()
	stories := question(`"stories":{}`)
	w.readsForever(whileEarly)
	for _, args := range [][]string{{"doctor"}, {"brief"}, {"query", "--follow", stories}, {"status"}} {
		if args[0] == "status" {
			w.losesItsState()
		}
		other.ok("status")
		first := w.reading(args...)
		follows := other.starts("query", "--follow", stories)
		other.wait(follows)
		other.losesItsState()
		doctor := other.starts("doctor")
		rest := []*testutil.Program{other.starts("story", "ls"), other.starts("brief"), other.starts("check")}
		other.wait(append(rest, doctor, follows)...)
		first.Alive()
		first.Kill()
		other.succeed(rest...)
		doctor.Wait()
		if said := doctor.Said(); !strings.Contains(said, "ok     ledger") {
			t.Errorf("doctor waited for %v and says\n%s", args, said)
		}
		other.until("the question that follows is answered", func() bool {
			follows.Alive()
			return strings.Contains(follows.Said(), `"stories"`)
		})
		follows.Kill()
	}
}

func TestWhenTheCommandThatMakesTheStateEndsAnotherOneMakesIt(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	for _, told := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		w.losesItsState()
		w.must(os.RemoveAll(w.path("runtime/remade")))
		w.readsForever(whileEarly)
		first := w.reading("status")
		all := []*testutil.Program{w.starts("story", "ls"), w.starts("status"), w.starts("query", question(`"stories":{}`))}
		w.wait(all...)
		w.madeOnce()
		w.readsAsBefore()
		first.Alive()
		w.must(first.Cmd.Process.Signal(told))
		w.succeed(all...)
		w.madeOnce()
		if err := first.Wait(); err == nil {
			t.Errorf("the first command was ended by %s and succeeds", told)
		}
		if w.keptForm() == "" {
			t.Error("no state is kept")
		}
	}
}

func TestACommandThatWaitsForItsTurnEndsSoon(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	other := w.other()
	id := other.story("A story", "a text", "")
	before := other.entries("", "")
	stories := question(`"stories":{}`)
	w.readsForever(whileEarly)
	first := w.reading("doctor")
	other.losesItsState()
	t.Run("told", func(t *testing.T) {
		for name, told := range toldToEnd {
			for _, args := range [][]string{{"story", "ls"}, {"status"}, {"brief"}, {"doctor"}, {"query", stories}, {"query", "--follow", stories}, {"check"}, {"hold", id, "wait"}} {
				t.Run(name+" "+strings.Join(args, " "), func(t *testing.T) {
					t.Parallel()
					one := *other
					one.t = t
					p := one.starts(args...)
					one.wait(p)
					one.endsWhenTold(p, told)
				})
			}
		}
	})
	first.Alive()
	first.Kill()
	if after := other.entries("", ""); !reflect.DeepEqual(after, before) {
		t.Errorf("the ledger held\n%+v\nand holds\n%+v", before, after)
	}
}

func TestACommandWithAKeptStateWaitsForNoOther(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	other := w.other()
	other.ok("status")
	w.readsForever(whileEarly)
	first := w.reading("doctor")
	for _, args := range [][]string{{"story", "ls"}, {"status"}, {"query", question(`"stories":{}`)}} {
		other.ok(args...)
	}
	first.Alive()
}

func TestTheRolesAreToldWithoutReadingTheWholeLedger(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	bin, called := filepath.Join(w.stage, "agents"), filepath.Join(w.stage, "called")
	for _, name := range []string{"claude", "grok", "agy"} {
		w.write(filepath.Join(bin, name), "#!/bin/sh\necho "+name+" >> "+called+"\n")
		w.must(os.Chmod(filepath.Join(bin, name), 0o755))
	}
	w.env = append(w.env, "PATH="+bin+":"+w.shellPath())
	w.losesItsState()
	w.readsForever(whileEarly)
	first := w.reading("status")
	for _, args := range [][]string{{"role"}, {"role", "lead"}, {"role", "worker"}, {"role", "--machine"}} {
		w.contains(w.ok(args...), "factory trial, in "+w.factory)
	}
	first.Alive()
	if w.keepsState() {
		t.Error("a state was made")
	}
	if exists(called) {
		t.Errorf("an agent was started: %s", w.read("called"))
	}
}

func TestServeStartsWhileACommandMakesTheState(t *testing.T) {
	t.Parallel()
	w, c := newLong(t), newCloud(t)
	other := w.other()
	other.ok("login", c.URL)
	w.readsForever(whileEarly)
	first := w.reading("doctor")
	other.losesItsState()
	other.serve()
	other.until("serve keeps the state that it made", other.keepsState)
	other.end(other.story("One", "a text", ""))
	other.stop()
	other.install()
	b := other.boot()
	other.end(other.story("Two", "a text", ""))
	b.end()
	other.ok("join", "--as", "lead", "--no-service")
	first.Alive()
	first.Kill()

	w.losesItsState()
	w.serve()
	w.until("serve reads its ledger", func() bool { return w.usedBy(w.serving.Process.Pid) > time.Second })
	other.losesItsState()
	status := other.starts("status")
	other.wait(status)
	w.kill()
	other.succeed(status)
}

func (w *world) keepsState() (keeps bool) {
	db, err := sql.Open("sqlite", "file:"+w.path("runtime/state.db")+"?mode=ro")
	if err != nil {
		return false
	}
	defer db.Close()
	form := ""
	return db.QueryRow("SELECT form FROM head").Scan(&form) == nil && form != ""
}

func (w *world) holdsTheWriting() (letGo func()) {
	w.t.Helper()
	lock, err := os.OpenFile(w.path("runtime/state.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	w.must(err)
	w.t.Cleanup(func() { lock.Close() })
	w.must(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))
	return func() { lock.Close() }
}

func (w *world) threeCommands() []*testutil.Program {
	w.t.Helper()
	return []*testutil.Program{w.starts("story", "ls"), w.starts("status"), w.starts("query", question(`"stories":{}`))}
}

func TestCommandsThatStartWhileServeMakesTheStateGoOnFromIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("status")
	w.losesItsState()
	w.must(os.RemoveAll(w.path("runtime/remade")))
	letGo := w.holdsTheWriting()
	w.serve()
	w.until("serve runs", func() bool { return exists(w.path("runtime/serve.json")) })
	all := w.threeCommands()
	w.wait(all...)
	if w.keepsState() {
		t.Error("the state is kept already, so this shows nothing")
	}
	letGo()
	w.succeed(all...)
	if !w.keepsState() {
		t.Error("serve kept no state")
	}
	w.stop()
	if log := w.read("serve.log"); strings.Contains(log, "the state was made again") || exists(w.path("runtime/remade")) {
		t.Errorf("a command made the state again:\n%s", log)
	}
}

func TestWhenServeEndsBeforeItsStateIsKeptACommandMakesIt(t *testing.T) {
	t.Parallel()
	for name, ends := range map[string]func(w *world) (all []*testutil.Program){
		"killed while it reads": func(w *world) []*testutil.Program {
			w.readsForever(whileEarly)
			w.serve()
			w.until("serve reads its ledger", func() bool { return w.usedBy(w.serving.Process.Pid) > time.Second })
			all := w.threeCommands()
			w.wait(all...)
			w.readsAsBefore()
			w.kill()
			return all
		},
		"told to end while it writes": func(w *world) []*testutil.Program {
			letGo := w.holdsTheWriting()
			w.serve()
			w.until("serve runs", func() bool { return exists(w.path("runtime/serve.json")) })
			all := w.threeCommands()
			w.wait(all...)
			w.stop()
			if w.keepsState() {
				w.t.Error("serve kept its state, so this shows nothing")
			}
			letGo()
			return all
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newLong(t)
			w.losesItsState()
			w.must(os.RemoveAll(w.path("runtime/remade")))
			w.succeed(ends(w)...)
			w.madeOnce()
			if !w.keepsState() {
				t.Error("no state is kept")
			}
		})
	}
}

func TestAMachineBecomesAWorkerWhileACommandMakesTheState(t *testing.T) {
	t.Parallel()
	r, w := newReleaseWorld(t, steadyAgent), newLong(t)
	w.readsForever(whileEarly)
	var reading []*testutil.Program
	for _, settings := range []string{filepath.Join(r.stage, ".config"), filepath.Join(r.home, "settings")} {
		one := *w
		one.env = append(slices.Clone(w.env), "XDG_CONFIG_HOME="+settings)
		reading = append(reading, one.reading("doctor"))
	}
	r.whole(r.worker(""))
	r.until("the machine has the ledger", func() bool { return exists(filepath.Join(r.root(), ".satelle", "runtime", "ledger.db")) })
	program, other := filepath.Join(r.home, ".local", "bin", "satelle"), filepath.Join(r.home, "other")
	r.must(os.WriteFile(other, []byte(r.holds(program)), 0o755))
	unit := r.holds(r.unitThere())
	r.write(r.unitThere(), strings.Replace(unit, `ExecStart="`+program+`"`, `ExecStart="`+other+`"`, 1))
	if r.holds(r.unitThere()) == unit {
		t.Fatalf("the unit does not start %s:\n%s", program, unit)
	}
	r.whole(r.worker(""))
	for _, p := range reading {
		p.Alive()
	}
}

func TestAMachineStartsAsAWorkerWhileACommandMakesTheState(t *testing.T) {
	t.Parallel()
	w, c := newLong(t), newCloud(t)
	other := w.other()
	key := c.newKey(t, "worker")
	other.ok("login", c.URL)
	other.ok("join", "--as", "lead", "--no-service")
	other.serve()
	other.until("the ledger is sent", func() bool { s := other.status(); return s.Serving && s.Joined.Unsent == 0 })
	other.stop()
	w.readsForever(whileEarly)
	first := w.reading("doctor")
	root := filepath.Join(w.stage, "new")
	cmd := other.command("worker", "--start")
	cmd.Dir = w.stage
	cmd.Env = append(slices.Clone(cmd.Env), "SATELLE_SERVER="+c.URL, "SATELLE_FACTORY="+root, "SATELLE_FACTORY_URL="+other.factory, "SATELLE_AGENT_SIGNIN_KEY="+key, "SATELLE_CAN_RUN=orchestrator")
	p := testutil.Start(t, cmd)
	defer p.Kill()
	w.until("the worker serves", func() bool {
		p.Alive()
		return exists(filepath.Join(root, ".satelle/runtime/serve.json"))
	})
	first.Alive()
}

func (w *world) before() *world {
	prev := *w
	prev.program = w.program + ".prev"
	return &prev
}

func TestWorkStartsWhileTheNewProgramMakesItsState(t *testing.T) {
	t.Parallel()
	w := newWorldTo(t, trial, "")
	id := w.story("Part one", part("one", "2", "2"))
	goOn := w.pause(id)
	w.serve()
	w.works(id, "plan")
	events := len(w.entries("", ""))
	letGo := w.holdsTheWriting()
	w.ok("update")
	var making host.StateMaking
	w.until("status says that all events are read", func() bool {
		making = host.StateMaking{}
		w.json(&making, "status")
		return making.Done != 0 && making.Done == making.All
	})
	if making.All < uint64(events) || making.Serves != line(older) || making.Next != line(trial) || making.Fault != "" {
		t.Errorf("the ledger has %d events, and status says %+v", events, making)
	}
	w.tells(w.ok("status"), "this machine makes its state for "+line(trial)+": ", " events of the ledger are read", "serve goes on as "+line(older)+" and hands out work meanwhile")
	before := w.before()
	second := before.story("Part two", part("two", "2", "2"))
	before.until("the second story is at work", func() bool { return len(before.entries(second, "started")) != 0 })
	letGo()
	w.runsAs(trial)
	goOn()
	w.at("done", id, second)
	for _, id := range []string{id, second} {
		if started, finished := w.times(id, "started", "plan"), w.times(id, "finished", "plan"); started != 1 || finished != 1 {
			t.Errorf("the ledger holds %d starts and %d ends of the first step of %s", started, finished, id)
		}
	}
	if n := len(w.entries("", "lapsed")); n != 0 {
		t.Errorf("%d attempts lapsed", n)
	}
	if said := w.ok("status"); strings.Contains(said, "makes its state") {
		t.Errorf("status still says that the state is made:\n%s", said)
	}
	w.stop()
}

func (w *world) ended(id string) (ended bool) {
	w.t.Helper()
	store, err := host.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	defer store.Close()
	events, err := store.Read(0)
	w.must(err)
	return slices.ContainsFunc(events, func(e ledger.Event) bool { return e.Subject == id && e.Operation == engine.OpFinished })
}

func TestNoFactoryOfTheServiceStandsStillWhileTheStateOfAnotherIsMade(t *testing.T) {
	t.Parallel()
	w := newWorldTo(t, trial, "")
	quick, slow, late := w.small("quick", oneCommand), w.small("slow", oneCommand), w.small("late", oneCommand)
	w.places(3)
	quick.install()
	for _, f := range []*world{quick, slow, late} {
		f.ok("apply")
	}
	quick.ok("service", "add")
	slow.ok("service", "add")
	waits := late.story("Late", "a text", "")
	quick.boot()
	for _, f := range []*world{quick, slow} {
		f.end(f.story("One", "a text", ""))
	}
	letGo := slow.holdsTheWriting()
	quick.ok("update")
	next := quick.ok("version", "--state")
	quick.until("the state of one factory is made", func() bool { return quick.keptForm() == next })
	one := quick.story("Two", "a text", "")
	quick.until("its work goes on", func() bool { return quick.ended(one) })
	late.ok("service", "add")
	late.until("a factory that is given meanwhile is worked for", func() bool { return late.ended(waits) })
	if said := w.read(serviceLog); strings.Contains(said, "nothing new is started") {
		t.Errorf("a factory has announced the change before every state is there:\n%s", said)
	}
	letGo()
	for _, f := range []*world{quick, slow, late} {
		f.runsAs(trial)
		f.end(f.story("Three", "a text", ""))
	}
}
