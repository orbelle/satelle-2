package lead_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestTimePassesForNoMachineWhileTheLockOfTheFactoryIsHeld(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Pair()
	var passing sync.WaitGroup
	defer passing.Wait()
	holder := cloudtest.Connect(t, s.Owner)
	defer holder.Close(context.Background())
	hosts := func() (rows string, seen []time.Time) {
		t.Helper()
		hosttest.Must(t, holder.QueryRow(t.Context(), "SELECT string_agg(h::text, ' ' ORDER BY h.host), array_agg(h.seen ORDER BY h.host) FROM (SELECT * FROM cloud.hosts FOR UPDATE NOWAIT) h").Scan(&rows, &seen))
		return rows, seen
	}
	_, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock(id) FROM cloud.factories WHERE name = 'trial'")
	hosttest.Must(t, err)
	before, seen := hosts()
	var passed atomic.Bool
	passing.Go(func() {
		defer passed.Store(true)
		s.Passes(time.Minute)
	})
	waits := func() {
		t.Helper()
		testutil.Until(t, 10*time.Millisecond, "the time passes or waits for the holder", func() bool {
			_, err := holder.Exec(t.Context(), "SELECT pg_stat_clear_snapshot()")
			hosttest.Must(t, err)
			var waits bool
			hosttest.Must(t, holder.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE usename = current_user AND pg_backend_pid() = ANY(pg_blocking_pids(pid)))").Scan(&waits))
			return waits || passed.Load()
		}, nil)
	}
	waits()
	_, err = holder.Exec(t.Context(), "BEGIN")
	hosttest.Must(t, err)
	if now, _ := hosts(); passed.Load() || now != before {
		t.Errorf("the time passed while the lock was held: %s\nbefore: %s", now, before)
	}
	_, err = holder.Exec(t.Context(), "SELECT pg_advisory_unlock_all()")
	hosttest.Must(t, err)
	waits()
	var free bool
	hosttest.Must(t, holder.QueryRow(t.Context(), "SELECT pg_try_advisory_lock(id) FROM cloud.factories WHERE name = 'trial'").Scan(&free))
	if free || passed.Load() {
		t.Error("the rows of the machines are changed without the lock")
	}
	_, err = holder.Exec(t.Context(), "COMMIT")
	hosttest.Must(t, err)
	passing.Wait()
	_, after := hosts()
	if len(seen) != 2 || !slices.EqualFunc(seen, after, func(was, is time.Time) bool { return was.Add(-time.Minute).Equal(is) }) {
		t.Errorf("the machines were seen at %v, and after a minute at %v", seen, after)
	}
}

func TestAPrimeThatIsCutOffStopsAlsoWhenTheOnlyOtherMachineHasLeftTheList(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	s.OnlyWorks(a, 2, "attic")
	b.Stop()
	s.Silent(11*time.Minute, 2)
	a.Until("the machine has left the list", func() bool { return !a.ListsMachine(2) })
	a.SentAll()
	a.CutOff()
	s.Passes(time.Minute, a)
	b.ServeNow()
	b.Until("the machine that left is prime", func() bool { _, may := b.Role.May(); return may && factory.ThisOf(b.Role.Known()).Prime })
	a.RaiseAt("sto_1")
	time.Sleep(4 * factory.Every)
	if _, may := a.Role.May(); may || len(a.Did("sto_1", engine.OpStarted)) != 0 {
		t.Error("the one that is cut off acts as prime beside it")
	}
}

func TestWorkBegunBeforeAnOutageEndsAndCountsOnThePrimeAndOnAWorker(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "limit = \"30m\"\n")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	a.SentAll()
	a.CutOff()
	b.CutOff()
	s.Passes(time.Hour, a, b)
	a.Opens("sto_1")
	b.Opens("sto_2")
	a.Until("the prime of before records what it did", func() bool { return len(a.Finished("sto_1", "first")) == 1 })
	b.Until("the worker keeps its result", func() bool {
		b.Share.Mu.Lock()
		defer b.Share.Mu.Unlock()
		for _, t := range b.Share.Tasks {
			return t.Result != ""
		}
		return false
	})
	if begun := a.Did("sto_1", engine.OpStarted); len(begun) != 1 {
		t.Errorf("AC1: something new was begun after the time of the prime: %+v", begun)
	}
	b.Cut.Store(false)
	b.Says("no machine is prime now")
	a.Cut.Store(false)
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") })
	for _, id := range []string{"sto_1", "sto_2"} {
		fl.Begins(id, 1)
		if begun, results := a.Did(id, engine.OpStarted), a.Finished(id, "first"); len(results) != 1 || results[0].Verdict != engine.Passed || begun[0].Step != "first" || begun[1].Step == "first" {
			t.Errorf("AC1: of %s the ledger holds %+v and %+v", id, begun, results)
		}
	}
	if a.AsideCount()+b.AsideCount() != 0 {
		t.Error("AC1: events were set aside")
	}
}

func TestWorkOfAnotherMachineCountsWhenOnlyThePrimeIsNotHeardForAShortWhile(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	hosttest.NeverBothLead(t, a, b)
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	a.Opens("sto_1")
	a.Until("its own work ends", func() bool { return a.Ended("sto_1") })
	a.SentAll()
	a.CutOff()
	s.Passes(cloud.LeaseLife, a)
	a.RaiseAt("sto_3")
	const leads = "this machine is prime under number"
	b.Until("the other hears that the lease has ended", func() bool {
		return strings.Contains(b.Said.String(), "no machine is prime now") || strings.Contains(b.Said.String(), leads)
	})
	b.Opens("sto_2")
	b.Until("its work is done", func() bool {
		b.Share.Mu.Lock()
		defer b.Share.Mu.Unlock()
		for _, t := range b.Share.Tasks {
			return t.Result != ""
		}
		return false
	})
	stays := func() {
		t.Helper()
		if strings.Contains(b.Said.String(), leads) {
			t.Fatalf("the lead moved:\n%s", b.Said.String())
		}
	}
	stays()
	if begun := a.Did("sto_3", engine.OpStarted); len(begun) != 0 {
		t.Errorf("the prime that is not heard began %+v", begun)
	}
	a.Cut.Store(false)
	a.Until("the work of the other ends", func() bool { return a.Ended("sto_2") })
	a.Opens("sto_3")
	b.Opens("sto_3")
	a.Until("the new story is worked on and ends", func() bool { return a.Ended("sto_3") })
	fl.Begins("sto_2", 1)
	if got := a.Finished("sto_2", "first"); len(got) != 1 || got[0].Verdict != engine.Passed {
		t.Errorf("the result of the other does not count: %+v", got)
	}
	stays()
}

func TestThePrimeOfBeforeEndsItsOwnWorkWhenAnotherIsPrime(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct {
		away   time.Duration
		unsent bool
	}{
		"it is heard again at once":                      {},
		"it is not heard for a minute":                   {away: time.Minute},
		"the server never had the beginning of the work": {unsent: true},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := hosttest.OutageOf(s, "")
			a, b := fl.Hosts[0], fl.Hosts[1]
			fl.Ready()
			id := "sto_1"
			fl.Works(a, id)
			if c.unsent {
				fl.Works(b, "sto_2")
				a.RaiseAt("sto_3")
			}
			a.SentAll()
			if c.unsent {
				s.Decides(b, "UPDATE cloud.hosts SET does = 'work' WHERE host = %d")
			}
			a.CutOff()
			if c.unsent {
				a.LeadsForAnHour()
				a.Opens(id)
				id = "sto_3"
				a.Until("it begins the next", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
				s.Decides(b, "UPDATE cloud.hosts SET does = 'lead' WHERE host = %d")
			}
			if c.away == 0 {
				s.NamesAnother(b)
			} else {
				s.Passes(c.away, a)
				b.Says("this machine is prime under number")
				b.KeepsWorkOf(1, c.away)
			}
			a.Cut.Store(false)
			a.Says("and what runs here goes on to its end")
			time.Sleep(4 * factory.Every)
			if _, may := a.Role.May(); may || a.AsideCount() != 0 {
				t.Error("AC1: it acts as prime beside the other")
			}
			a.Opens(id)
			b.Until("the result is taken", func() bool { return b.Ended(id) })
			if c.unsent {
				b.Opens("sto_2")
				b.Until("the others end", func() bool { return b.Ended("sto_1") && b.Ended("sto_2") })
			}
			a.Until("it follows the other", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
			fl.Begins("sto_1", 1)
			fl.Begins(id, 1)
			if got := b.Finished(id, "first"); len(got) != 1 || got[0].From == "" || got[0].Verdict != engine.Passed {
				t.Errorf("AC1: the result of the prime of before does not count: %+v", got)
			}
		})
	}
}

func TestAServeThatStartsAgainWithAnOldAttemptFollowsTheOtherPrime(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.Stop()
	b.Says("this machine is prime under number")
	a.RaiseAt("sto_old")
	due, err := a.Book.Due()
	hosttest.Must(t, err)
	i := slices.IndexFunc(due, func(d engine.Action) bool { return d.Item == "sto_old" && d.Works() })
	hosttest.Must(t, a.Book.Do(due[i], factory.Satelle, "host 1"))
	a.ServeNow()
	a.Until("it holds the common ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
	if _, err := a.Item("sto_old"); err == nil {
		t.Error("AC1: the old attempt is still in the ledger")
	}
}

func TestOnlyTheTimeWithoutAPrimeIsTakenFromALimit(t *testing.T) {
	testutil.Beside(t)
	since := func(m *hosttest.Member) (found []ledger.Event) {
		for _, e := range m.Events0() {
			if e.Operation == engine.OpResumed && strings.Contains(e.Evidence, `"From"`) {
				found = append(found, e)
			}
		}
		return found
	}
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	one := s.Fleet(1, "", map[string]string{"small.toml": strings.Replace(hosttest.TwoSteps, "command = \"hold\"\n", "command = \"hold\"\nlimit = \"5h\"\n", 1), "rules.toml": hosttest.Seen},
		map[string]string{"hold": hosttest.PerHost, "look": "true\n"})
	alone := one.Hosts[0]
	one.Works(alone, "sto_1")
	alone.SentAll()
	was, err := alone.Item("sto_1")
	hosttest.Must(t, err)
	alone.CutOff()
	s.Passes(time.Hour, alone)
	alone.Cut.Store(false)
	alone.Until("the server answers it", func() bool { return alone.At().Away.IsZero() })
	alone.Until("it is prime again", func() bool { return factory.IsBefore(alone.At().Until) })
	if now, err := alone.Item("sto_1"); err != nil || len(since(alone)) != 0 || !now.Began.Equal(was.Began) {
		t.Errorf("AC1: a machine that was alone and worked on gives a step more time: %+v %v", now.Began, err)
	}

	s = hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "limit = \"5h\"\n")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	a.SentAll()
	b.Until("it has the first", b.Started("sto_1"))
	b.CutOff()
	a.RaiseAt("sto_2")
	a.SentAll()
	a.CutOff()
	s.Passes(time.Hour, a, b)
	b.Until("an outage is known", func() bool { return !b.At().Unled.IsZero() })
	from := b.At().Unled.Add(factory.Silence)
	b.Cut.Store(false)
	b.Says("no machine is prime now")
	s.Passes(70*time.Second, a)
	b.Says("this machine is prime under number")
	b.Until("the time is taken from the limits", func() bool { return len(since(b)) == 2 })
	for _, e := range since(b) {
		var said engine.Action
		hosttest.Must(t, json.Unmarshal([]byte(e.Evidence), &said))
		if !said.From.Equal(from) {
			t.Errorf("AC1: the time is counted from %s and not from the end of the lease at %s", said.From, from)
		}
	}
	if _, err := b.Item("sto_2"); err != nil || !b.At().Unled.IsZero() {
		t.Errorf("AC1: the time was counted before the ledger was followed: %v", err)
	}
}

func TestAStartedMachineThatIsAloneWaitsForTheServerToo(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	m := s.Lone(nil, factory.Begun{})
	m.Remote("")
	m.ServeNow()
	m.Says("this machine is prime under number")
	m.CutOff()
	if m.At().Unled.IsZero() {
		t.Error("AC1: the time in which it may start nothing counts against the limits")
	}
	var away factory.Away
	if err := m.MayChange(t.Context(), "story new"); !errors.As(err, &away) {
		t.Errorf("AC4: a story is not kept: %v", err)
	}
	s.Passes(time.Hour, m)
	if err := m.MayChange(t.Context(), "story new"); !errors.As(err, &away) {
		t.Errorf("AC4: a story is not kept after its time: %v", err)
	}
	if now, err := m.Status(t.Context()); err != nil || !now.Joined.Started {
		t.Errorf("AC5: status does not know that it was started: %+v %v", now.Joined, err)
	}
	m.Cut.Store(false)
	m.Until("the time is taken from the limits", func() bool { return m.At().Unled.IsZero() })
}

func TestTheEventsOfAnOutageAreSentAndNotSetAside(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	b.CutOff()
	a.SentAll()
	a.CutOff()
	a.RaiseAt("sto_1")
	s.EndsCutOff(a, "sto_1")
	did := a.Events0()
	s.Passes(time.Hour, a, b)
	b.Cut.Store(false)
	b.Says("no machine is prime now")
	time.Sleep(factory.Again + factory.Every)
	s.Decides(a, "UPDATE cloud.hosts SET grace = grace + interval '1 hour' WHERE host = %d")
	a.Cut.Store(false)
	b.Until("the other machine has all of it", func() bool { return len(b.Events0()) >= len(did) && b.Ended("sto_1") })
	if !slices.Equal(b.Events0()[:len(did)], did) || a.AsideCount() != 0 || strings.Contains(b.Said.String(), "this machine is prime under number") {
		t.Errorf("AC2: %d files are set aside, and the other machine says\n%s", a.AsideCount(), b.Said.String())
	}
}

func TestStatusKnowsSinceWhenTheServerIsAwayAndHowManyEventsWait(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	a.SentAll()
	if now, err := a.Status(t.Context()); err != nil || now.Joined.Away != nil || now.Joined.Until == nil {
		t.Fatalf("AC5: a server that answers: %+v %v", now.Joined, err)
	}
	began := a.Role.Heard()
	a.CutOff()
	a.LeadsForAnHour()
	a.RaiseAt("sto_1")
	a.Until("it works while its time runs", func() bool { return a.Ended("sto_1") })
	now, err := a.Status(t.Context())
	if hosttest.Must(t, err); now.Joined.Away == nil || now.Joined.Away.Before(began) || now.Joined.Unsent < 3 {
		t.Fatalf("AC5: %+v", now.Joined)
	}
	since := *now.Joined.Away
	time.Sleep(factory.Again + factory.Every)
	if at := a.At().Away; !at.Equal(since) {
		t.Errorf("AC5: a second beat with no answer moves the time from %s to %s", since, at)
	}
	a.Cut.Store(false)
	a.Until("the time is cleared", func() bool { return a.At().Away.IsZero() })
	a.Stop()
	hosttest.Must(t, b.SetJoined(func(j *factory.Membership) *factory.Membership { j.Away = since; return j }))
	if now, err := b.Status(t.Context()); err != nil || now.Joined.Away != nil {
		t.Errorf("AC5: an old outage is shown when serve does not run: %+v %v", now.Joined, err)
	}
	b.Cut.Store(true)
	if now, err := b.Status(t.Context()); err != nil || now.Joined.Away == nil || !now.Joined.Away.Equal(since) {
		t.Errorf("AC5: a server that is away is not shown when serve does not run: %+v %v", now.Joined, err)
	}
	for status, away := range map[int]bool{0: true, http.StatusUnauthorized: false, http.StatusForbidden: false, http.StatusNotFound: false, http.StatusInternalServerError: true, http.StatusBadGateway: true} {
		if got := factory.Unanswered(factory.Answered(t.Context(), cloud.Fault{Status: status, Text: "it says"})); got != away {
			t.Errorf("AC5: a status of %d means that the server is away: %t", status, got)
		}
	}
}

var heldOpen = "echo start $$ >> $stage/$SATELLE_ITEM\n" + hosttest.Awaits("$stage/open-$SATELLE_ITEM")

const endless = " ended without a result"

func TestWorkGoesOnWhereItRunsWhenTheLeadIsHandedBack(t *testing.T) {
	testutil.Beside(t)
	gated := func(gate string) map[string]string {
		return map[string]string{"small.toml": strings.Replace(hosttest.AskedFlow, "command = \"small\"", "command = \"makes\"", 1), "rules.toml": "[gates.asked]\n" + gate + hosttest.OnlyRule}
	}
	made := "echo $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"
	for name, c := range map[string]struct {
		flows, scripts map[string]string
		agent          bool
	}{
		"a command":                       {flows: map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, scripts: map[string]string{"hold": heldOpen + made, "look": "test -e made-$SATELLE_ITEM\n"}},
		"an agent":                        {flows: hosttest.Agents(""), agent: true},
		"a gate":                          {flows: gated("command = \"judge\"\n"), scripts: map[string]string{"makes": made, "judge": heldOpen}},
		"a look at a gate that was asked": {flows: gated("ask = \"send\"\nanswer = \"reply\"\n"), scripts: map[string]string{"makes": made, "send": "true\n", "reply": heldOpen + "echo it is so\n"}},
	} {
		do := func(t *testing.T, s *hosttest.Site) {
			fl := s.Fleet(2, "", c.flows, c.scripts)
			a := fl.Hosts[0]
			fl.Ready()
			id, next := "sto_1", "sto_2"
			begun := func() (pids []int) {
				data, _ := os.ReadFile(filepath.Join(fl.Folder, id))
				for line := range strings.Lines(string(data)) {
					pid := 0
					if n, _ := fmt.Sscanf(line, "start %d", &pid); n == 1 {
						pids = append(pids, pid)
					}
				}
				return pids
			}
			goOn := func() { hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "") }
			if c.agent {
				fl.Able("coder")
				id, next = "sto_back", "sto_after"
				goOn = a.Paused(id)
				begun = func() []int { return hosttest.Began(id) }
			}
			a.RaiseAt(id)
			a.Until("it runs", func() bool { return len(begun()) == 1 })
			pid := begun()[0]
			a, b := fl.HandsBack()
			starts := func() int {
				return strings.Count(strings.Join(hosttest.Operations(a.Events0(), id), " "), engine.OpStarted)
			}
			before := starts()
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+next), "")
			b.RaiseAt(next)
			b.Until("the new prime does other work", func() bool { return b.Ended(next) })
			a.Until("the machine that handed the lead back follows", func() bool { _, err := a.Item(next); return err == nil })
			time.Sleep(factory.Again + 4*factory.Every)
			if n := len(begun()); n != 1 || hosttest.Dead(pid) || len(b.Did(id, engine.OpLapsed)) != 0 {
				t.Errorf("the work was begun %d times, its process is dead: %v, and it lapsed as %+v", n, hosttest.Dead(pid), b.Did(id, engine.OpLapsed))
			}
			if starts() != before {
				t.Error("something of the old work is started again")
			}
			goOn()
			b.Until("the item ends", func() bool { return b.Ended(id) })
			var taken []engine.Result
			for _, r := range b.Finished(id, "first") {
				if r.From != "" {
					taken = append(taken, r)
				}
			}
			if len(taken) != 1 || taken[0].Verdict != engine.Passed || len(begun()) != 1 {
				t.Errorf("the work was begun %d times, and what counts is %+v", len(begun()), taken)
			}
			a.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
		}
		t.Run(name, func(t *testing.T) {
			if c.agent {
				testutil.OnTheRealClock(t, "it needs a real process: an agent is held while the machines go on, and its output is a pipe")
				do(t, hosttest.NewSite(t, cloudtest.Migrated(t)))
				return
			}
			testutil.Beside(t)
			hosttest.Virtually(t, func(t *testing.T) { do(t, hosttest.MemorySite(t)) })
		})
	}
}

func TestALookIsNotDoneAgainWhileItsResultIsStillToBeRecorded(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.AskedFlow, "rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\n" + hosttest.OnlyRule},
		map[string]string{"small": "true\n", "send": "true\n", "reply": heldOpen + "echo it is so\n"})
	a := fl.Hosts[0]
	fl.Ready()
	begun := func() int {
		data, _ := os.ReadFile(filepath.Join(fl.Folder, "sto_1"))
		return strings.Count(string(data), "start")
	}
	inHand := func() int {
		a.Share.Mu.Lock()
		defer a.Share.Mu.Unlock()
		return len(a.Share.Hands)
	}
	a.RaiseAt("sto_1")
	a.Until("it looks", func() bool { return begun() == 1 })
	a, b := fl.HandsBack()
	a.Making.Lock()
	free := sync.OnceFunc(a.Making.Unlock)
	defer free()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("the look has ended", func() bool { return inHand() == 0 })
	time.Sleep(factory.Again + 4*factory.Every)
	if n := begun(); n != 1 || b.Ended("sto_1") || !slices.Contains(a.Drains(), "sto_1") {
		t.Errorf("%d looks were begun before the result of the first was recorded, and the machine that looked names %q", n, a.Drains())
	}
	free()
	b.Until("the item ends", func() bool { return b.Ended("sto_1") })
	if n := begun(); n != 1 {
		t.Errorf("%d looks were begun", n)
	}
}

func TestTheNextPrimeWaitsForAResultWhoseCommitIsStillOnItsWay(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct {
		away int
		held func(a *hosttest.Member) bool
	}{
		"it is not pushed yet":  {0, func(a *hosttest.Member) bool { return a.AsideCount() == 1 }},
		"it is not fetched yet": {1, func(a *hosttest.Member) bool { return len(a.AsidesOf()) == 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := hosttest.OutageOf(s, "")
			fl.Ready()
			fl.Works(fl.Hosts[0], "sto_1")
			a, b := fl.HandsBack()
			hosttest.Git(t, fl.Hosts[c.away].Child, "remote", "set-url", "origin", fl.Bare+".gone")
			a.Opens("sto_1")
			a.Until("its work has ended", func() bool { return c.held(a) })
			time.Sleep(factory.Again + 4*factory.Every)
			if b.Ended("sto_1") || b.LapsedAs("sto_1", "") != 0 {
				t.Errorf("the next prime did not wait: %+v", b.Did("sto_1", engine.OpLapsed))
			}
			hosttest.Git(t, fl.Hosts[c.away].Child, "remote", "set-url", "origin", fl.Bare)
			b.Until("the result is taken", func() bool { return b.Ended("sto_1") })
			fl.Begins("sto_1", 1)
			if got := b.Finished("sto_1", "first"); len(got) != 1 || got[0].From == "" || b.LapsedAs("sto_1", endless) != 0 {
				t.Errorf("the result is recorded as %+v, and what lapsed is %+v", got, b.Did("sto_1", engine.OpLapsed))
			}
		})
	}
}

func TestWorkOfAMachineThatHandedTheLeadBackIsStartedAgainWhenItIsNotHeard(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	fl.Ready()
	fl.Works(fl.Hosts[0], "sto_1")
	a, b := fl.HandsBack()
	a.CutOff()
	s.Silent(time.Minute, 1)
	b.KeepsWorkOf(1, time.Minute)
	if lapsed := b.Did("sto_1", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("the work was taken back before its time was over: %+v", lapsed)
	}
	s.Silent(5*time.Minute, 1)
	b.Until("the work has lapsed", func() bool { return b.LapsedAs("sto_1", endless) == 1 })
	b.Opens("sto_1")
	b.Until("the next prime does it", func() bool { return b.Ended("sto_1") })
	fl.Begins("sto_1", 2)
	if n := len(b.Did("sto_1", engine.OpLapsed)); n != 1 {
		t.Errorf("the work lapsed %d times", n)
	}
}

func TestWorkGoesOnWhenTheLeadComesBackBecauseNoOtherTookIt(t *testing.T) {
	testutil.Beside(t)
	t.Run("no other led", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		fl := hosttest.OutageOf(s, "")
		a, b := fl.Hosts[0], fl.Hosts[1]
		fl.Ready()
		fl.Works(a, "sto_1")
		a.SentAll()
		b.CutOff()
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET serves = clock_timestamp() + interval '1 hour' WHERE host = 2")
		hosttest.Must(t, a.HandBack(t.Context()))
		a.Says("no machine is prime now, and what runs here goes on to its end")
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
		a.Role.Mu.Lock()
		a.Role.Led = a.Role.Led.Add(-factory.Silence)
		a.Role.Mu.Unlock()
		a.Until("it is prime again", func() bool { return strings.Count(a.Said.String(), "this machine is prime under number") == 2 })
		if a.Ended("sto_1") || a.Runs("sto_1") != "host 1" {
			t.Errorf("the work is with %q", a.Runs("sto_1"))
		}
		a.Opens("sto_1")
		a.Until("the work ends", func() bool { return a.Ended("sto_1") })
		fl.Begins("sto_1", 1)
		if lapsed := a.Did("sto_1", engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("what lapsed is %+v", lapsed)
		}
	})
	t.Run("another led and went away", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		s.Items, s.Grace = 2, hosttest.NoGrace
		fl := hosttest.OutageOf(s, "")
		fl.Ready()
		fl.Works(fl.Hosts[0], "sto_1")
		a, b := fl.HandsBack()
		b.RaiseAt("sto_2")
		b.Until("the other does new work", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_2")) && b.Runs("sto_2") == "host 2" })
		a.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
		b.CutOff()
		a.Hears = func(said string) {
			if strings.Contains(said, "this machine is prime under number") {
				a.Pending.Mu.Lock()
				time.AfterFunc(3*time.Second, a.Pending.Mu.Unlock)
			}
		}
		s.Silent(2*time.Minute, 2)
		s.NamesAnother(a)
		a.Until("it is prime again", func() bool { return strings.Count(a.Said.String(), "this machine is prime under number") == 2 })
		a.Opens("sto_2")
		a.Until("the work of the other ends here", func() bool { return a.Ended("sto_2") })
		if a.Ended("sto_1") {
			t.Error("the old work ended before it was let go on")
		}
		a.Opens("sto_1")
		a.Until("the old work ends", func() bool { return a.Ended("sto_1") })
		fl.Begins("sto_1", 2)
		if lapsed := a.Did("sto_1", engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("what lapsed is %+v", lapsed)
		}
	})
}

func TestAMachineThatHandedTheLeadOnDoesNewWorkWhileItsOldWorkRuns(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 2
	fl := hosttest.OutageOf(s, "")
	fl.Ready()
	fl.Works(fl.Hosts[0], "sto_1")
	a, b := fl.HandsBack()
	end := time.Now().Add(time.Minute)
	well := func() bool {
		return slices.ContainsFunc(b.Role.Known(), func(h cloud.Host) bool { return h.ID == 1 && h.Serves }) &&
			!slices.ContainsFunc(b.OpenTroubles(), func(t engine.Trouble) bool { return strings.Contains(t.Reason, "its serve does not run") })
	}
	b.Until("the machine serves again", well)
	if time.Now().After(end) {
		t.Error("it does not serve again within a minute")
	}
	ids := []string{"sto_2", "sto_3", "sto_4"}
	for _, id := range ids {
		b.RaiseAt(id)
	}
	var given string
	b.Until("the machine begins new work", func() bool {
		for _, id := range ids {
			if data, _ := os.ReadFile(filepath.Join(fl.Folder, id)); strings.Contains(string(data), a.Root) {
				given = id
			}
		}
		return given != ""
	})
	a.Opens(given)
	b.Until("the result of the new work counts", func() bool { return len(b.Finished(given, "first")) == 1 })
	if got := b.Finished(given, "first"); got[0].Verdict != engine.Passed {
		t.Errorf("the new work ended as %+v", got)
	}
	for until := time.Now().Add(factory.Silence + factory.Again); time.Now().Before(until); time.Sleep(factory.Every) {
		if !well() {
			t.Fatalf("while its old work runs it is known as %+v, with the troubles %+v", b.Role.Known(), b.OpenTroubles())
		}
	}
	if len(a.Finished("sto_1", "first"))+len(b.Finished("sto_1", "first")) != 0 {
		t.Error("the old work ended before it was let go on")
	}
	ids = append(ids, "sto_1")
	for _, id := range ids {
		a.Opens(id)
		b.Opens(id)
	}
	for _, id := range ids {
		b.Until(id+" ends", func() bool { return b.Ended(id) })
		fl.Begins(id, 1)
	}
	if got := b.Finished("sto_1", "first"); len(got) != 1 || got[0].From == "" || got[0].Verdict != engine.Passed {
		t.Errorf("the result of the old work does not count: %+v", got)
	}
	a.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
}

func TestAnActionAskedOnAnotherMachineReachesTheOperator(t *testing.T) {
	testutil.Beside(t)
	const asks = "[ $SATELLE_ITEM = $asking ] || exit 0\nif [ -z \"$SATELLE_REPLY\" ]; then\n\tprintf 'kind = \"do\"\\ntitle = \"Approve it\"\\nreason = \"r\"\\nsteps = [\"a\"]\\n' > \"$SATELLE_ACTION\"\n\texit 0\nfi\n" +
		"grep -q 'Approve it' \"$SATELLE_ASKED\"\necho \"$SATELLE_REPLY $SATELLE_REPLY_NOTE\" >> $stage/given-$SATELLE_ITEM\n"
	for name, handed := range map[string]bool{"a machine that stands by": false, "the prime of before": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			on, id := "host 2", "sto_2"
			if handed {
				on, id = "host 1", "sto_1"
			}
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := s.Fleet(2, "[people]\nann = []\n", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": "asking=" + id + "\n" + heldOpen + asks, "look": "true\n"})
			prime := fl.Hosts[0]
			fl.Ready()
			prime.RaiseAt("sto_1")
			prime.Until("the first is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_1")) })
			if handed {
				_, prime = fl.HandsBack()
			} else {
				prime.RaiseAt(id)
				prime.Until("the second is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
			}
			if who := prime.Runs(id); who != on {
				t.Fatalf("it runs on %s and not on %s", who, on)
			}
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
			var open *engine.OpenCall
			prime.Until("the operator is asked", func() bool {
				it, err := prime.Item(id)
				hosttest.Must(t, err)
				open = it.Call
				return open != nil
			})
			n := 0
			for _, e := range prime.Events0() {
				if e.Subject == id && e.Operation == engine.OpAsked {
					n++
				}
			}
			if n != 1 || open.By != "hold" || open.Step != "first" {
				t.Errorf("it was asked %d times, as %+v", n, open)
			}
			hosttest.Must(t, prime.Reply(open.ID, engine.ReplyDone, "with pleasure", hosttest.Ann))
			prime.Until("the item ends", func() bool { return prime.Ended(id) })
			if got := hosttest.Read(t, fl.Folder, "given-"+id); got != "done with pleasure\n" {
				t.Errorf("the step was given %q", got)
			}
			fl.OpenItem("sto_1")
		})
	}
}

func TestAMachineWithoutTheServerGoesOnWithTheLastSettings(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	takes := func(f *host.Factory) int {
		c, err := f.Config(t.Context())
		hosttest.Must(t, err)
		return c.Machine.Most
	}
	a.Sets("", "max_stories=1")
	b.Until("it has the setting", func() bool { return takes(b.Factory) == 1 })
	b.CutOff()
	a.Sets("", "max_stories=2")
	a.SentAll()
	again, err := host.Open(b.Root)
	hosttest.Must(t, err)
	defer again.Close()
	if now, opened := takes(b.Factory), takes(again); now != 1 || opened != 1 {
		t.Errorf("without the server it takes %d, and %d when it is opened again", now, opened)
	}
	b.Cut.Store(false)
	b.Until("it has the change once the server answers", func() bool { return takes(b.Factory) == 2 })
}
