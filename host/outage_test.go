package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const perHost = "echo start $PWD >> $stage/$SATELLE_ITEM\nwhile [ ! -e $PWD/../open-$SATELLE_ITEM ]; do sleep 0.1; done\necho $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"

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

func (s *site) passes(d time.Duration, members ...*member) {
	s.t.Helper()
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	cloudtest.Exec(s.t, s.Owner, "ALTER TABLE cloud.primes DISABLE TRIGGER one_prime", "UPDATE cloud.primes SET until = until - "+by,
		"UPDATE cloud.hosts SET seen = seen - "+by+", serves = serves - "+by+", grace = grace - "+by, "UPDATE cloud.leases SET until = until - "+by,
		"ALTER TABLE cloud.primes ENABLE TRIGGER one_prime")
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

func (s *site) namesAnother(m *member) {
	s.t.Helper()
	cloudtest.Exec(s.t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
	m.says("this machine is prime under number")
}

func TestAC1WorkBegunBeforeAnOutageEndsAndCountsOnThePrimeAndOnAWorker(t *testing.T) {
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

func TestAC1ThePrimeOfBeforeEndsItsOwnWorkWhenAnotherIsPrime(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.works(a, "sto_1")
	a.sentAll()
	a.cutOff()
	s.namesAnother(b)
	a.cut.Store(false)
	a.says("and what runs here goes on to its end")
	time.Sleep(4 * every)
	if _, may := a.role.may(); may || a.asideCount() != 0 {
		t.Error("AC1: it acts as prime beside the other, or follows before its work has ended")
	}
	a.opens("sto_1")
	b.until("the result is taken", func() bool { return b.ended("sto_1") })
	a.until("it follows the other", func() bool { return slices.Equal(a.events0(), b.events0()) })
	if got := b.finished("sto_1", "first"); len(got) != 1 || got[0].From == "" || got[0].Verdict != engine.Passed {
		t.Errorf("AC1: the result of the prime of before does not count: %+v", got)
	}
}

func TestAC1AServeThatStartsAgainWithAnOldAttemptFollowsTheOtherPrime(t *testing.T) {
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

func TestAC1OnlyTheTimeWithoutAPrimeIsTakenFromALimit(t *testing.T) {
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

func TestAC1AStartedMachineThatIsAloneWaitsForTheServerToo(t *testing.T) {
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

func TestAC2TheEventsOfAnOutageAreSentAndNotSetAside(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("and this machine stands by")
	a.sentAll()
	a.cutOff()
	b.cutOff()
	a.raise("sto_1")
	a.until("it works while its time runs", func() bool { return a.ended("sto_1") })
	did := a.events0()
	s.passes(time.Hour, a, b)
	b.cut.Store(false)
	b.says("no machine is prime now")
	time.Sleep(again + every)
	a.cut.Store(false)
	b.until("the other machine has all of it", func() bool { return len(b.events0()) >= len(did) && b.ended("sto_1") })
	if !slices.Equal(b.events0()[:len(did)], did) || a.asideCount() != 0 || strings.Contains(b.said.String(), "this machine is prime under number") {
		t.Errorf("AC2: %d files are set aside, and the other machine says\n%s", a.asideCount(), b.said.String())
	}
}

func TestAC5StatusKnowsSinceWhenTheServerIsAwayAndHowManyEventsWait(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	a.sentAll()
	if now, err := a.Status(t.Context()); err != nil || now.Joined.Away != nil || now.Joined.Until == nil {
		t.Fatalf("AC5: a server that answers: %+v %v", now.Joined, err)
	}
	began := time.Now()
	a.cutOff()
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
