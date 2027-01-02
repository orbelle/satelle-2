package host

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
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

var perHost = "echo start $PWD >> $stage/$SATELLE_ITEM\n" + awaits("$PWD/../open-$SATELLE_ITEM") + "echo $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"

func outageOf(s *site, limit string) *fleet {
	s.t.Helper()
	return s.fleet(2, "", map[string]string{"small.toml": strings.Replace(twoSteps, "command = \"hold\"\n", "command = \"hold\"\n"+limit, 1), "rules.toml": seen},
		map[string]string{"hold": perHost, "look": "test -e made-$SATELLE_ITEM\n"})
}

func (m *member) opens(id string) {
	m.t.Helper()
	write(m.t, m.runtime("work", "open-"+id), "")
}

func (m *member) at() joined {
	m.t.Helper()
	j, err := m.joined()
	must(m.t, err)
	return *j
}

func (m *member) cutOff() {
	m.t.Helper()
	m.cut.Store(true)
	m.until("no request of it is under way, and it knows that the server is away", func() bool { return m.under.Load() == 0 && !m.at().Away.IsZero() })
}

func (s *site) cutsOffPrime(prime *member) {
	s.t.Helper()
	lasts := func() {
		if s.memory != nil {
			s.memory.LeadEnds(func(_, until time.Time) time.Time { return until.Add(time.Hour) })
			return
		}
		cloudtest.Exec(s.t, s.Owner, "UPDATE cloud.primes SET until = until + interval '1 hour'")
	}
	prime.cut.Store(true)
	lasts()
	prime.until("no request of the prime is under way", func() bool { return prime.under.Load() == 0 })
	lasts()
	prime.cutOff()
}

func (s *site) endsCutOff(prime *member, id string) {
	s.t.Helper()
	lasts := func(d time.Duration) {
		prime.role.mu.Lock()
		defer prime.role.mu.Unlock()
		prime.role.until = prime.role.until.Add(d)
	}
	lasts(time.Hour)
	prime.until("the prime that is cut off ends it", func() bool { return prime.ended(id) })
	lasts(-time.Hour)
}

func (s *site) passes(d time.Duration, members ...*member) {
	s.t.Helper()
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	cloudtest.Exec(s.t, s.Owner, "BEGIN", "SELECT pg_advisory_xact_lock(id) FROM cloud.factories",
		"ALTER TABLE cloud.primes DISABLE TRIGGER one_prime", "UPDATE cloud.primes SET until = until - "+by,
		"UPDATE cloud.hosts SET seen = seen - "+by+", serves = serves - "+by+", grace = grace - "+by, "UPDATE cloud.leases SET until = until - "+by,
		"ALTER TABLE cloud.primes ENABLE TRIGGER one_prime", "COMMIT")
	for _, m := range members {
		must(s.t, m.setJoined(func(j *joined) *joined {
			for _, at := range []*time.Time{&j.Away, &j.Unled, &j.Until} {
				if !at.IsZero() {
					*at = at.Add(-d)
				}
			}
			return j
		}))
		m.role.mu.Lock()
		m.role.until = m.role.until.Add(-d)
		m.role.mu.Unlock()
	}
}

func (m *member) finished(id, step string) (found []engine.Result) {
	m.t.Helper()
	for _, e := range m.events0() {
		if e.Subject == id && e.Station == step && e.Operation == engine.OpFinished {
			var r engine.Result
			must(m.t, json.Unmarshal([]byte(e.Evidence), &r))
			found = append(found, r)
		}
	}
	return found
}

func (m *member) sentAll() {
	m.t.Helper()
	m.until("all is sent", func() bool { j, err := m.Joined(); return err == nil && j.Unsent == 0 })
}

func (m *member) asideCount() int {
	m.t.Helper()
	files, err := m.asideFiles()
	must(m.t, err)
	return len(files)
}

func (fl *fleet) begins(id string, n int) {
	fl.t.Helper()
	if got := strings.Count(read(fl.t, fl.stage, id), "start"); got != n {
		fl.t.Errorf("the step of %s was begun %d times and not %d", id, got, n)
	}
}

func (fl *fleet) works(on *member, id string) {
	fl.t.Helper()
	fl.hosts[0].raise(id)
	fl.hosts[0].until(id+" is begun", func() bool {
		data, _ := os.ReadFile(filepath.Join(fl.stage, id))
		return strings.Contains(string(data), on.Root)
	})
}

func (fl *fleet) eachWorks() (on []string) {
	fl.t.Helper()
	prime := fl.hosts[0]
	on = make([]string, len(fl.hosts))
	for i := range fl.hosts {
		prime.raise(fmt.Sprintf("sto_%d", i+1))
	}
	testutil.Until(fl.t, 20*time.Millisecond, "each machine has begun one story", func() bool {
		for i := range fl.hosts {
			id := fmt.Sprintf("sto_%d", i+1)
			data, _ := os.ReadFile(filepath.Join(fl.stage, id))
			if at := slices.IndexFunc(fl.hosts, func(m *member) bool { return strings.Contains(string(data), m.Root) }); at >= 0 {
				on[at] = id
			}
		}
		return !slices.Contains(on, "")
	}, func() string {
		said := prime.said.String()
		for i := range fl.hosts {
			id := fmt.Sprintf("sto_%d", i+1)
			said += fmt.Sprintf("%s runs on %q\n", id, prime.runs(id))
		}
		now, err := prime.Status(fl.t.Context())
		return said + fmt.Sprintf("status says that these wait: %+v %v", now.Waits, err)
	})
	return on
}

func (s *site) decides(m *member, change string) {
	s.t.Helper()
	cloudtest.Exec(s.t, s.Owner, "BEGIN; SELECT pg_advisory_xact_lock(id) FROM cloud.factories; "+fmt.Sprintf(change, m.role.this())+"; COMMIT")
}

func (m *member) leadsForAnHour() {
	m.role.mu.Lock()
	defer m.role.mu.Unlock()
	m.role.until = time.Now().Add(time.Hour)
}

func (s *site) namesAnother(m *member) {
	s.t.Helper()
	s.decides(m, "ALTER TABLE cloud.primes DISABLE TRIGGER one_prime; UPDATE cloud.primes SET until = least(until, clock_timestamp() - interval '1 minute') WHERE host <> %d; ALTER TABLE cloud.primes ENABLE TRIGGER one_prime")
	m.says("this machine is prime under number")
}

func TestTimePassesForNoMachineWhileTheLockOfTheFactoryIsHeld(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.pair()
	var passing sync.WaitGroup
	defer passing.Wait()
	holder := cloudtest.Connect(t, s.Owner)
	defer holder.Close(context.Background())
	hosts := func() (rows string, seen []time.Time) {
		t.Helper()
		must(t, holder.QueryRow(t.Context(), "SELECT string_agg(h::text, ' ' ORDER BY h.host), array_agg(h.seen ORDER BY h.host) FROM (SELECT * FROM cloud.hosts FOR UPDATE NOWAIT) h").Scan(&rows, &seen))
		return rows, seen
	}
	_, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock(id) FROM cloud.factories WHERE name = 'trial'")
	must(t, err)
	before, seen := hosts()
	var passed atomic.Bool
	passing.Go(func() {
		defer passed.Store(true)
		s.passes(time.Minute)
	})
	waits := func() {
		t.Helper()
		testutil.Until(t, 10*time.Millisecond, "the time passes or waits for the holder", func() bool {
			_, err := holder.Exec(t.Context(), "SELECT pg_stat_clear_snapshot()")
			must(t, err)
			var waits bool
			must(t, holder.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE usename = current_user AND pg_backend_pid() = ANY(pg_blocking_pids(pid)))").Scan(&waits))
			return waits || passed.Load()
		}, nil)
	}
	waits()
	_, err = holder.Exec(t.Context(), "BEGIN")
	must(t, err)
	if now, _ := hosts(); passed.Load() || now != before {
		t.Errorf("the time passed while the lock was held: %s\nbefore: %s", now, before)
	}
	_, err = holder.Exec(t.Context(), "SELECT pg_advisory_unlock_all()")
	must(t, err)
	waits()
	var free bool
	must(t, holder.QueryRow(t.Context(), "SELECT pg_try_advisory_lock(id) FROM cloud.factories WHERE name = 'trial'").Scan(&free))
	if free || passed.Load() {
		t.Error("the rows of the machines are changed without the lock")
	}
	_, err = holder.Exec(t.Context(), "COMMIT")
	must(t, err)
	passing.Wait()
	_, after := hosts()
	if len(seen) != 2 || !slices.EqualFunc(seen, after, func(was, is time.Time) bool { return was.Add(-time.Minute).Equal(is) }) {
		t.Errorf("the machines were seen at %v, and after a minute at %v", seen, after)
	}
}

func TestAPrimeThatIsCutOffStopsAlsoWhenTheOnlyOtherMachineHasLeftTheList(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	s.onlyWorks(a, 2, "attic")
	b.stop()
	s.silent(11*time.Minute, 2)
	a.until("the machine has left the list", func() bool { return !a.listsMachine(2) })
	a.sentAll()
	a.cutOff()
	s.passes(time.Minute, a)
	b.serve()
	b.until("the machine that left is prime", func() bool { _, may := b.role.may(); return may && thisOf(b.role.known()).Prime })
	a.raise("sto_1")
	time.Sleep(4 * every)
	if _, may := a.role.may(); may || len(a.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("the one that is cut off acts as prime beside it")
	}
}

func TestWorkBegunBeforeAnOutageEndsAndCountsOnThePrimeAndOnAWorker(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "limit = \"30m\"\n")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	a.sentAll()
	a.cutOff()
	b.cutOff()
	s.passes(time.Hour, a, b)
	a.opens("sto_1")
	b.opens("sto_2")
	a.until("the prime of before records what it did", func() bool { return len(a.finished("sto_1", "first")) == 1 })
	b.until("the worker keeps its result", func() bool {
		b.share.mu.Lock()
		defer b.share.mu.Unlock()
		for _, t := range b.share.tasks {
			return t.result != ""
		}
		return false
	})
	if begun := a.did("sto_1", engine.OpStarted); len(begun) != 1 {
		t.Errorf("AC1: something new was begun after the time of the prime: %+v", begun)
	}
	b.cut.Store(false)
	b.says("no machine is prime now")
	a.cut.Store(false)
	a.until("both end", func() bool { return a.ended("sto_1") && a.ended("sto_2") })
	for _, id := range []string{"sto_1", "sto_2"} {
		fl.begins(id, 1)
		if begun, results := a.did(id, engine.OpStarted), a.finished(id, "first"); len(results) != 1 || results[0].Verdict != engine.Passed || begun[0].Step != "first" || begun[1].Step == "first" {
			t.Errorf("AC1: of %s the ledger holds %+v and %+v", id, begun, results)
		}
	}
	if a.asideCount()+b.asideCount() != 0 {
		t.Error("AC1: events were set aside")
	}
}

func TestWorkOfAnotherMachineCountsWhenOnlyThePrimeIsNotHeardForAShortWhile(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	neverBothLead(t, a, b)
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	a.opens("sto_1")
	a.until("its own work ends", func() bool { return a.ended("sto_1") })
	a.sentAll()
	a.cutOff()
	s.passes(cloud.LeaseLife, a)
	a.raise("sto_3")
	const leads = "this machine is prime under number"
	b.until("the other hears that the lease has ended", func() bool {
		return strings.Contains(b.said.String(), "no machine is prime now") || strings.Contains(b.said.String(), leads)
	})
	b.opens("sto_2")
	b.until("its work is done", func() bool {
		b.share.mu.Lock()
		defer b.share.mu.Unlock()
		for _, t := range b.share.tasks {
			return t.result != ""
		}
		return false
	})
	stays := func() {
		t.Helper()
		if strings.Contains(b.said.String(), leads) {
			t.Fatalf("the lead moved:\n%s", b.said.String())
		}
	}
	stays()
	if begun := a.did("sto_3", engine.OpStarted); len(begun) != 0 {
		t.Errorf("the prime that is not heard began %+v", begun)
	}
	a.cut.Store(false)
	a.until("the work of the other ends", func() bool { return a.ended("sto_2") })
	a.opens("sto_3")
	b.opens("sto_3")
	a.until("the new story is worked on and ends", func() bool { return a.ended("sto_3") })
	fl.begins("sto_2", 1)
	if got := a.finished("sto_2", "first"); len(got) != 1 || got[0].Verdict != engine.Passed {
		t.Errorf("the result of the other does not count: %+v", got)
	}
	stays()
}

func TestThePrimeOfBeforeEndsItsOwnWorkWhenAnotherIsPrime(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		away   time.Duration
		unsent bool
	}{
		"it is heard again at once":                      {},
		"it is not heard for a minute":                   {away: time.Minute},
		"the server never had the beginning of the work": {unsent: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl := outageOf(s, "")
			a, b := fl.hosts[0], fl.hosts[1]
			fl.ready()
			id := "sto_1"
			fl.works(a, id)
			if c.unsent {
				fl.works(b, "sto_2")
				a.raise("sto_3")
			}
			a.sentAll()
			if c.unsent {
				s.decides(b, "UPDATE cloud.hosts SET does = 'work' WHERE host = %d")
			}
			a.cutOff()
			if c.unsent {
				a.leadsForAnHour()
				a.opens(id)
				id = "sto_3"
				a.until("it begins the next", func() bool { return exists(filepath.Join(fl.stage, id)) })
				s.decides(b, "UPDATE cloud.hosts SET does = 'lead' WHERE host = %d")
			}
			if c.away == 0 {
				s.namesAnother(b)
			} else {
				s.passes(c.away, a)
				b.says("this machine is prime under number")
				b.keepsWorkOf(1, c.away)
			}
			a.cut.Store(false)
			a.says("and what runs here goes on to its end")
			time.Sleep(4 * every)
			if _, may := a.role.may(); may || a.asideCount() != 0 {
				t.Error("AC1: it acts as prime beside the other")
			}
			a.opens(id)
			b.until("the result is taken", func() bool { return b.ended(id) })
			if c.unsent {
				b.opens("sto_2")
				b.until("the others end", func() bool { return b.ended("sto_1") && b.ended("sto_2") })
			}
			a.until("it follows the other", func() bool { return slices.Equal(a.events0(), b.events0()) })
			fl.begins("sto_1", 1)
			fl.begins(id, 1)
			if got := b.finished(id, "first"); len(got) != 1 || got[0].From == "" || got[0].Verdict != engine.Passed {
				t.Errorf("AC1: the result of the prime of before does not count: %+v", got)
			}
		})
	}
}

func TestAServeThatStartsAgainWithAnOldAttemptFollowsTheOtherPrime(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.stop()
	b.says("this machine is prime under number")
	a.raise("sto_old")
	due, err := a.Book.Due()
	must(t, err)
	i := slices.IndexFunc(due, func(d engine.Action) bool { return d.Item == "sto_old" && d.Works() })
	must(t, a.Book.Do(due[i], satelle, "host 1"))
	a.serve()
	a.until("it holds the common ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
	if _, err := a.item("sto_old"); err == nil {
		t.Error("AC1: the old attempt is still in the ledger")
	}
}

func TestOnlyTheTimeWithoutAPrimeIsTakenFromALimit(t *testing.T) {
	t.Parallel()
	since := func(m *member) (found []ledger.Event) {
		for _, e := range m.events0() {
			if e.Operation == engine.OpResumed && strings.Contains(e.Evidence, `"From"`) {
				found = append(found, e)
			}
		}
		return found
	}
	s := newSite(t, cloudtest.Migrated(t))
	one := s.fleet(1, "", map[string]string{"small.toml": strings.Replace(twoSteps, "command = \"hold\"\n", "command = \"hold\"\nlimit = \"5h\"\n", 1), "rules.toml": seen},
		map[string]string{"hold": perHost, "look": "true\n"})
	alone := one.hosts[0]
	one.works(alone, "sto_1")
	alone.sentAll()
	was, err := alone.item("sto_1")
	must(t, err)
	alone.cutOff()
	s.passes(time.Hour, alone)
	alone.cut.Store(false)
	alone.until("the server answers it", func() bool { return alone.at().Away.IsZero() })
	alone.until("it is prime again", func() bool { return before(alone.at().Until) })
	if now, err := alone.item("sto_1"); err != nil || len(since(alone)) != 0 || !now.Began.Equal(was.Began) {
		t.Errorf("AC1: a machine that was alone and worked on gives a step more time: %+v %v", now.Began, err)
	}

	s = newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "limit = \"5h\"\n")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.works(a, "sto_1")
	a.sentAll()
	b.until("it has the first", b.started("sto_1"))
	b.cutOff()
	a.raise("sto_2")
	a.sentAll()
	a.cutOff()
	s.passes(time.Hour, a, b)
	b.until("an outage is known", func() bool { return !b.at().Unled.IsZero() })
	from := b.at().Unled.Add(silence)
	b.cut.Store(false)
	b.says("no machine is prime now")
	s.passes(70*time.Second, a)
	b.says("this machine is prime under number")
	b.until("the time is taken from the limits", func() bool { return len(since(b)) == 2 })
	for _, e := range since(b) {
		var said engine.Action
		must(t, json.Unmarshal([]byte(e.Evidence), &said))
		if !said.From.Equal(from) {
			t.Errorf("AC1: the time is counted from %s and not from the end of the lease at %s", said.From, from)
		}
	}
	if _, err := b.item("sto_2"); err != nil || !b.at().Unled.IsZero() {
		t.Errorf("AC1: the time was counted before the ledger was followed: %v", err)
	}
}

func TestAStartedMachineThatIsAloneWaitsForTheServerToo(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(nil, begun{})
	m.remote("")
	m.serve()
	m.says("this machine is prime under number")
	m.cutOff()
	if m.at().Unled.IsZero() {
		t.Error("AC1: the time in which it may start nothing counts against the limits")
	}
	var away Away
	if err := m.MayChange(t.Context(), "story new"); !errors.As(err, &away) {
		t.Errorf("AC4: a story is not kept: %v", err)
	}
	s.passes(time.Hour, m)
	if err := m.MayChange(t.Context(), "story new"); !errors.As(err, &away) {
		t.Errorf("AC4: a story is not kept after its time: %v", err)
	}
	if now, err := m.Status(t.Context()); err != nil || !now.Joined.Started {
		t.Errorf("AC5: status does not know that it was started: %+v %v", now.Joined, err)
	}
	m.cut.Store(false)
	m.until("the time is taken from the limits", func() bool { return m.at().Unled.IsZero() })
}

func TestTheEventsOfAnOutageAreSentAndNotSetAside(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("and this machine stands by")
	b.cutOff()
	a.sentAll()
	a.cutOff()
	a.raise("sto_1")
	s.endsCutOff(a, "sto_1")
	did := a.events0()
	s.passes(time.Hour, a, b)
	b.cut.Store(false)
	b.says("no machine is prime now")
	time.Sleep(again + every)
	s.decides(a, "UPDATE cloud.hosts SET grace = grace + interval '1 hour' WHERE host = %d")
	a.cut.Store(false)
	b.until("the other machine has all of it", func() bool { return len(b.events0()) >= len(did) && b.ended("sto_1") })
	if !slices.Equal(b.events0()[:len(did)], did) || a.asideCount() != 0 || strings.Contains(b.said.String(), "this machine is prime under number") {
		t.Errorf("AC2: %d files are set aside, and the other machine says\n%s", a.asideCount(), b.said.String())
	}
}

func TestStatusKnowsSinceWhenTheServerIsAwayAndHowManyEventsWait(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	a.sentAll()
	if now, err := a.Status(t.Context()); err != nil || now.Joined.Away != nil || now.Joined.Until == nil {
		t.Fatalf("AC5: a server that answers: %+v %v", now.Joined, err)
	}
	began := a.role.heard()
	a.cutOff()
	a.leadsForAnHour()
	a.raise("sto_1")
	a.until("it works while its time runs", func() bool { return a.ended("sto_1") })
	now, err := a.Status(t.Context())
	if must(t, err); now.Joined.Away == nil || now.Joined.Away.Before(began) || now.Joined.Unsent < 3 {
		t.Fatalf("AC5: %+v", now.Joined)
	}
	since := *now.Joined.Away
	time.Sleep(again + every)
	if at := a.at().Away; !at.Equal(since) {
		t.Errorf("AC5: a second beat with no answer moves the time from %s to %s", since, at)
	}
	a.cut.Store(false)
	a.until("the time is cleared", func() bool { return a.at().Away.IsZero() })
	a.stop()
	must(t, b.setJoined(func(j *joined) *joined { j.Away = since; return j }))
	if now, err := b.Status(t.Context()); err != nil || now.Joined.Away != nil {
		t.Errorf("AC5: an old outage is shown when serve does not run: %+v %v", now.Joined, err)
	}
	b.cut.Store(true)
	if now, err := b.Status(t.Context()); err != nil || now.Joined.Away == nil || !now.Joined.Away.Equal(since) {
		t.Errorf("AC5: a server that is away is not shown when serve does not run: %+v %v", now.Joined, err)
	}
	for status, away := range map[int]bool{0: true, http.StatusUnauthorized: false, http.StatusForbidden: false, http.StatusNotFound: false, http.StatusInternalServerError: true, http.StatusBadGateway: true} {
		if got := unanswered(answered(t.Context(), cloud.Fault{Status: status, Text: "it says"})); got != away {
			t.Errorf("AC5: a status of %d means that the server is away: %t", status, got)
		}
	}
}

var heldOpen = "echo start $$ >> $stage/$SATELLE_ITEM\n" + awaits("$stage/open-$SATELLE_ITEM")

const endless = " ended without a result"

func (fl *fleet) handsBack() (a, b *member) {
	fl.t.Helper()
	a, b = fl.hosts[0], fl.hosts[1]
	a.sentAll()
	must(fl.t, a.HandBack(fl.t.Context()))
	a.says("it hands over to a machine that comes first")
	b.says("this machine is prime under number")
	return a, b
}

func (m *member) lapsedAs(id, why string) (n int) {
	m.t.Helper()
	for _, a := range m.did(id, engine.OpLapsed) {
		if strings.Contains(a.Reason, why) {
			n++
		}
	}
	return n
}

func TestWorkGoesOnWhereItRunsWhenTheLeadIsHandedBack(t *testing.T) {
	t.Parallel()
	gated := func(gate string) map[string]string {
		return map[string]string{"small.toml": strings.Replace(askedFlow, "command = \"small\"", "command = \"makes\"", 1), "rules.toml": "[gates.asked]\n" + gate + onlyRule}
	}
	made := "echo $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"
	for name, c := range map[string]struct {
		flows, scripts map[string]string
		agent          bool
	}{
		"a command":                       {flows: map[string]string{"small.toml": twoSteps, "rules.toml": seen}, scripts: map[string]string{"hold": heldOpen + made, "look": "test -e made-$SATELLE_ITEM\n"}},
		"an agent":                        {flows: agents(""), agent: true},
		"a gate":                          {flows: gated("command = \"judge\"\n"), scripts: map[string]string{"makes": made, "judge": heldOpen}},
		"a look at a gate that was asked": {flows: gated("ask = \"send\"\nanswer = \"reply\"\n"), scripts: map[string]string{"makes": made, "send": "true\n", "reply": heldOpen + "echo it is so\n"}},
	} {
		do := func(t *testing.T, s *site) {
			fl := s.fleet(2, "", c.flows, c.scripts)
			a := fl.hosts[0]
			fl.ready()
			id, next := "sto_1", "sto_2"
			begun := func() (pids []int) {
				data, _ := os.ReadFile(filepath.Join(fl.stage, id))
				for line := range strings.Lines(string(data)) {
					pid := 0
					if n, _ := fmt.Sscanf(line, "start %d", &pid); n == 1 {
						pids = append(pids, pid)
					}
				}
				return pids
			}
			goOn := func() { write(t, filepath.Join(fl.stage, "open-"+id), "") }
			if c.agent {
				fl.able("coder")
				id, next = "sto_back", "sto_after"
				goOn = a.paused(id)
				begun = func() []int { return began(id) }
			}
			a.raise(id)
			a.until("it runs", func() bool { return len(begun()) == 1 })
			pid := begun()[0]
			a, b := fl.handsBack()
			starts := func() int { return strings.Count(strings.Join(operations(a.events0(), id), " "), engine.OpStarted) }
			before := starts()
			write(t, filepath.Join(fl.stage, "open-"+next), "")
			b.raise(next)
			b.until("the new prime does other work", func() bool { return b.ended(next) })
			a.until("the machine that handed the lead back follows", func() bool { _, err := a.item(next); return err == nil })
			time.Sleep(again + 4*every)
			if n := len(begun()); n != 1 || dead(pid) || len(b.did(id, engine.OpLapsed)) != 0 {
				t.Errorf("the work was begun %d times, its process is dead: %v, and it lapsed as %+v", n, dead(pid), b.did(id, engine.OpLapsed))
			}
			if starts() != before {
				t.Error("something of the old work is started again")
			}
			goOn()
			b.until("the item ends", func() bool { return b.ended(id) })
			var taken []engine.Result
			for _, r := range b.finished(id, "first") {
				if r.From != "" {
					taken = append(taken, r)
				}
			}
			if len(taken) != 1 || taken[0].Verdict != engine.Passed || len(begun()) != 1 {
				t.Errorf("the work was begun %d times, and what counts is %+v", len(begun()), taken)
			}
			a.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
		}
		t.Run(name, func(t *testing.T) {
			if c.agent {
				testutil.OnTheRealClock(t, "it needs a real process: an agent is held while the machines go on, and its output is a pipe")
				do(t, newSite(t, cloudtest.Migrated(t)))
				return
			}
			t.Parallel()
			virtually(t, func(t *testing.T) { do(t, memorySite(t)) })
		})
	}
}

func TestALookIsNotDoneAgainWhileItsResultIsStillToBeRecorded(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": askedFlow, "rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\n" + onlyRule},
		map[string]string{"small": "true\n", "send": "true\n", "reply": heldOpen + "echo it is so\n"})
	a := fl.hosts[0]
	fl.ready()
	begun := func() int {
		data, _ := os.ReadFile(filepath.Join(fl.stage, "sto_1"))
		return strings.Count(string(data), "start")
	}
	inHand := func() int {
		a.share.mu.Lock()
		defer a.share.mu.Unlock()
		return len(a.share.hands)
	}
	a.raise("sto_1")
	a.until("it looks", func() bool { return begun() == 1 })
	a, b := fl.handsBack()
	a.making.Lock()
	free := sync.OnceFunc(a.making.Unlock)
	defer free()
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("the look has ended", func() bool { return inHand() == 0 })
	time.Sleep(again + 4*every)
	if n := begun(); n != 1 || b.ended("sto_1") || !slices.Contains(a.drains(), "sto_1") {
		t.Errorf("%d looks were begun before the result of the first was recorded, and the machine that looked names %q", n, a.drains())
	}
	free()
	b.until("the item ends", func() bool { return b.ended("sto_1") })
	if n := begun(); n != 1 {
		t.Errorf("%d looks were begun", n)
	}
}

func TestTheNextPrimeWaitsForAResultWhoseCommitIsStillOnItsWay(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		away int
		held func(a *member) bool
	}{
		"it is not pushed yet":  {0, func(a *member) bool { return a.asideCount() == 1 }},
		"it is not fetched yet": {1, func(a *member) bool { return len(a.asidesOf()) == 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl := outageOf(s, "")
			fl.ready()
			fl.works(fl.hosts[0], "sto_1")
			a, b := fl.handsBack()
			git(t, fl.hosts[c.away].child, "remote", "set-url", "origin", fl.bare+".gone")
			a.opens("sto_1")
			a.until("its work has ended", func() bool { return c.held(a) })
			time.Sleep(again + 4*every)
			if b.ended("sto_1") || b.lapsedAs("sto_1", "") != 0 {
				t.Errorf("the next prime did not wait: %+v", b.did("sto_1", engine.OpLapsed))
			}
			git(t, fl.hosts[c.away].child, "remote", "set-url", "origin", fl.bare)
			b.until("the result is taken", func() bool { return b.ended("sto_1") })
			fl.begins("sto_1", 1)
			if got := b.finished("sto_1", "first"); len(got) != 1 || got[0].From == "" || b.lapsedAs("sto_1", endless) != 0 {
				t.Errorf("the result is recorded as %+v, and what lapsed is %+v", got, b.did("sto_1", engine.OpLapsed))
			}
		})
	}
}

func TestWorkOfAMachineThatHandedTheLeadBackIsStartedAgainWhenItIsNotHeard(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	fl.ready()
	fl.works(fl.hosts[0], "sto_1")
	a, b := fl.handsBack()
	a.cutOff()
	s.silent(time.Minute, 1)
	b.keepsWorkOf(1, time.Minute)
	if lapsed := b.did("sto_1", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("the work was taken back before its time was over: %+v", lapsed)
	}
	s.silent(5*time.Minute, 1)
	b.until("the work has lapsed", func() bool { return b.lapsedAs("sto_1", endless) == 1 })
	b.opens("sto_1")
	b.until("the next prime does it", func() bool { return b.ended("sto_1") })
	fl.begins("sto_1", 2)
	if n := len(b.did("sto_1", engine.OpLapsed)); n != 1 {
		t.Errorf("the work lapsed %d times", n)
	}
}

func TestWorkGoesOnWhenTheLeadComesBackBecauseNoOtherTookIt(t *testing.T) {
	t.Parallel()
	t.Run("no other led", func(t *testing.T) {
		t.Parallel()
		s := newSite(t, cloudtest.Migrated(t))
		fl := outageOf(s, "")
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		fl.works(a, "sto_1")
		a.sentAll()
		b.cutOff()
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET serves = clock_timestamp() + interval '1 hour' WHERE host = 2")
		must(t, a.HandBack(t.Context()))
		a.says("no machine is prime now, and what runs here goes on to its end")
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
		a.role.mu.Lock()
		a.role.led = a.role.led.Add(-silence)
		a.role.mu.Unlock()
		a.until("it is prime again", func() bool { return strings.Count(a.said.String(), "this machine is prime under number") == 2 })
		if a.ended("sto_1") || a.runs("sto_1") != "host 1" {
			t.Errorf("the work is with %q", a.runs("sto_1"))
		}
		a.opens("sto_1")
		a.until("the work ends", func() bool { return a.ended("sto_1") })
		fl.begins("sto_1", 1)
		if lapsed := a.did("sto_1", engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("what lapsed is %+v", lapsed)
		}
	})
	t.Run("another led and went away", func(t *testing.T) {
		t.Parallel()
		s := newSite(t, cloudtest.Migrated(t))
		s.items, s.grace = 2, noGrace
		fl := outageOf(s, "")
		fl.ready()
		fl.works(fl.hosts[0], "sto_1")
		a, b := fl.handsBack()
		b.raise("sto_2")
		b.until("the other does new work", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) && b.runs("sto_2") == "host 2" })
		a.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
		b.cutOff()
		a.hears = func(said string) {
			if strings.Contains(said, "this machine is prime under number") {
				a.pending.mu.Lock()
				time.AfterFunc(3*time.Second, a.pending.mu.Unlock)
			}
		}
		s.silent(2*time.Minute, 2)
		s.namesAnother(a)
		a.until("it is prime again", func() bool { return strings.Count(a.said.String(), "this machine is prime under number") == 2 })
		a.opens("sto_2")
		a.until("the work of the other ends here", func() bool { return a.ended("sto_2") })
		if a.ended("sto_1") {
			t.Error("the old work ended before it was let go on")
		}
		a.opens("sto_1")
		a.until("the old work ends", func() bool { return a.ended("sto_1") })
		fl.begins("sto_1", 2)
		if lapsed := a.did("sto_1", engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("what lapsed is %+v", lapsed)
		}
	})
}

func TestAMachineThatHandedTheLeadOnDoesNewWorkWhileItsOldWorkRuns(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.items = 2
	fl := outageOf(s, "")
	fl.ready()
	fl.works(fl.hosts[0], "sto_1")
	a, b := fl.handsBack()
	end := time.Now().Add(time.Minute)
	well := func() bool {
		return slices.ContainsFunc(b.role.known(), func(h cloud.Host) bool { return h.ID == 1 && h.Serves }) &&
			!slices.ContainsFunc(b.openTroubles(), func(t engine.Trouble) bool { return strings.Contains(t.Reason, "its serve does not run") })
	}
	b.until("the machine serves again", well)
	if time.Now().After(end) {
		t.Error("it does not serve again within a minute")
	}
	ids := []string{"sto_2", "sto_3", "sto_4"}
	for _, id := range ids {
		b.raise(id)
	}
	var given string
	b.until("the machine begins new work", func() bool {
		for _, id := range ids {
			if data, _ := os.ReadFile(filepath.Join(fl.stage, id)); strings.Contains(string(data), a.Root) {
				given = id
			}
		}
		return given != ""
	})
	a.opens(given)
	b.until("the result of the new work counts", func() bool { return len(b.finished(given, "first")) == 1 })
	if got := b.finished(given, "first"); got[0].Verdict != engine.Passed {
		t.Errorf("the new work ended as %+v", got)
	}
	for until := time.Now().Add(silence + again); time.Now().Before(until); time.Sleep(every) {
		if !well() {
			t.Fatalf("while its old work runs it is known as %+v, with the troubles %+v", b.role.known(), b.openTroubles())
		}
	}
	if len(a.finished("sto_1", "first"))+len(b.finished("sto_1", "first")) != 0 {
		t.Error("the old work ended before it was let go on")
	}
	ids = append(ids, "sto_1")
	for _, id := range ids {
		a.opens(id)
		b.opens(id)
	}
	for _, id := range ids {
		b.until(id+" ends", func() bool { return b.ended(id) })
		fl.begins(id, 1)
	}
	if got := b.finished("sto_1", "first"); len(got) != 1 || got[0].From == "" || got[0].Verdict != engine.Passed {
		t.Errorf("the result of the old work does not count: %+v", got)
	}
	a.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
}

func TestAnActionAskedOnAnotherMachineReachesTheOperator(t *testing.T) {
	t.Parallel()
	const asks = "[ $SATELLE_ITEM = $asking ] || exit 0\nif [ -z \"$SATELLE_REPLY\" ]; then\n\tprintf 'kind = \"do\"\\ntitle = \"Approve it\"\\nreason = \"r\"\\nsteps = [\"a\"]\\n' > \"$SATELLE_ACTION\"\n\texit 0\nfi\n" +
		"grep -q 'Approve it' \"$SATELLE_ASKED\"\necho \"$SATELLE_REPLY $SATELLE_REPLY_NOTE\" >> $stage/given-$SATELLE_ITEM\n"
	for name, handed := range map[string]bool{"a machine that stands by": false, "the prime of before": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			on, id := "host 2", "sto_2"
			if handed {
				on, id = "host 1", "sto_1"
			}
			s := newSite(t, cloudtest.Migrated(t))
			fl := s.fleet(2, "[people]\nann = []\n", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": "asking=" + id + "\n" + heldOpen + asks, "look": "true\n"})
			prime := fl.hosts[0]
			fl.ready()
			prime.raise("sto_1")
			prime.until("the first is begun", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
			if handed {
				_, prime = fl.handsBack()
			} else {
				prime.raise(id)
				prime.until("the second is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
			}
			if who := prime.runs(id); who != on {
				t.Fatalf("it runs on %s and not on %s", who, on)
			}
			write(t, filepath.Join(fl.stage, "open-"+id), "")
			var open *engine.OpenCall
			prime.until("the operator is asked", func() bool {
				it, err := prime.item(id)
				must(t, err)
				open = it.Call
				return open != nil
			})
			n := 0
			for _, e := range prime.events0() {
				if e.Subject == id && e.Operation == engine.OpAsked {
					n++
				}
			}
			if n != 1 || open.By != "hold" || open.Step != "first" {
				t.Errorf("it was asked %d times, as %+v", n, open)
			}
			must(t, prime.Reply(open.ID, engine.ReplyDone, "with pleasure", ann))
			prime.until("the item ends", func() bool { return prime.ended(id) })
			if got := read(t, fl.stage, "given-"+id); got != "done with pleasure\n" {
				t.Errorf("the step was given %q", got)
			}
			fl.open("sto_1")
		})
	}
}

func TestAMachineWithoutTheServerGoesOnWithTheLastSettings(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("and this machine stands by")
	takes := func(f *Factory) int {
		c, err := f.Config(t.Context())
		must(t, err)
		return c.Machine.Most
	}
	a.sets("", "max_stories=1")
	b.until("it has the setting", func() bool { return takes(b.Factory) == 1 })
	b.cutOff()
	a.sets("", "max_stories=2")
	a.sentAll()
	again, err := Open(b.Root)
	must(t, err)
	defer again.Close()
	if now, opened := takes(b.Factory), takes(again); now != 1 || opened != 1 {
		t.Errorf("without the server it takes %d, and %d when it is opened again", now, opened)
	}
	b.cut.Store(false)
	b.until("it has the change once the server answers", func() bool { return takes(b.Factory) == 2 })
}
