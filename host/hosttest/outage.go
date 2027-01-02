package hosttest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

var PerHost = "echo start $PWD >> $stage/$SATELLE_ITEM\n" + Awaits("$PWD/../open-$SATELLE_ITEM") + "echo $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"

func OutageOf(s *Site, limit string) *Fleet {
	s.T.Helper()
	return s.Fleet(2, "", map[string]string{"small.toml": strings.Replace(TwoSteps, "command = \"hold\"\n", "command = \"hold\"\n"+limit, 1), "rules.toml": Seen},
		map[string]string{"hold": PerHost, "look": "test -e made-$SATELLE_ITEM\n"})
}

func (m *Member) Opens(id string) {
	m.T.Helper()
	Write(m.T, m.Runtime("work", "open-"+id), "")
}

func (m *Member) At() factory.Membership {
	m.T.Helper()
	j, err := m.Membership()
	Must(m.T, err)
	return *j
}

func (m *Member) CutOff() {
	m.T.Helper()
	m.Cut.Store(true)
	m.Until("no request of it is under way, and it knows that the server is away", func() bool { return m.Under.Load() == 0 && !m.At().Away.IsZero() })
}

func (s *Site) CutsOffPrime(prime *Member) {
	s.T.Helper()
	lasts := func() {
		if s.Memory != nil {
			s.Memory.LeadEnds(func(_, until time.Time) time.Time { return until.Add(time.Hour) })
			return
		}
		cloudtest.Exec(s.T, s.Owner, "UPDATE cloud.primes SET until = until + interval '1 hour'")
	}
	prime.Cut.Store(true)
	lasts()
	prime.Until("no request of the prime is under way", func() bool { return prime.Under.Load() == 0 })
	lasts()
	prime.CutOff()
}

func (s *Site) EndsCutOff(prime *Member, id string) {
	s.T.Helper()
	lasts := func(d time.Duration) {
		prime.Role.Mu.Lock()
		defer prime.Role.Mu.Unlock()
		prime.Role.Until = prime.Role.Until.Add(d)
	}
	lasts(time.Hour)
	prime.Until("the prime that is cut off ends it", func() bool { return prime.Ended(id) })
	lasts(-time.Hour)
}

func (s *Site) Passes(d time.Duration, members ...*Member) {
	s.T.Helper()
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	cloudtest.Exec(s.T, s.Owner, "BEGIN", "SELECT pg_advisory_xact_lock(id) FROM cloud.factories",
		"ALTER TABLE cloud.primes DISABLE TRIGGER one_prime", "UPDATE cloud.primes SET until = until - "+by,
		"UPDATE cloud.hosts SET seen = seen - "+by+", serves = serves - "+by+", grace = grace - "+by, "UPDATE cloud.leases SET until = until - "+by,
		"ALTER TABLE cloud.primes ENABLE TRIGGER one_prime", "COMMIT")
	for _, m := range members {
		Must(s.T, m.SetJoined(func(j *factory.Membership) *factory.Membership {
			for _, at := range []*time.Time{&j.Away, &j.Unled, &j.Until} {
				if !at.IsZero() {
					*at = at.Add(-d)
				}
			}
			return j
		}))
		m.Role.Mu.Lock()
		m.Role.Until = m.Role.Until.Add(-d)
		m.Role.Mu.Unlock()
	}
}

func (m *Member) Finished(id, step string) (found []engine.Result) {
	m.T.Helper()
	for _, e := range m.Events0() {
		if e.Subject == id && e.Station == step && e.Operation == engine.OpFinished {
			var r engine.Result
			Must(m.T, json.Unmarshal([]byte(e.Evidence), &r))
			found = append(found, r)
		}
	}
	return found
}

func (m *Member) SentAll() {
	m.T.Helper()
	m.Until("all is sent", func() bool { j, err := m.Joined(); return err == nil && j.Unsent == 0 })
}

func (m *Member) AsideCount() int {
	m.T.Helper()
	files, err := m.AsideFiles()
	Must(m.T, err)
	return len(files)
}

func (fl *Fleet) Begins(id string, n int) {
	fl.T.Helper()
	if got := strings.Count(Read(fl.T, fl.Folder, id), "start"); got != n {
		fl.T.Errorf("the step of %s was begun %d times and not %d", id, got, n)
	}
}

func (fl *Fleet) Works(on *Member, id string) {
	fl.T.Helper()
	fl.Hosts[0].RaiseAt(id)
	fl.Hosts[0].Until(id+" is begun", func() bool {
		data, _ := os.ReadFile(filepath.Join(fl.Folder, id))
		return strings.Contains(string(data), on.Root)
	})
}

func (s *Site) Decides(m *Member, change string) {
	s.T.Helper()
	cloudtest.Exec(s.T, s.Owner, "BEGIN; SELECT pg_advisory_xact_lock(id) FROM cloud.factories; "+fmt.Sprintf(change, m.Role.This())+"; COMMIT")
}

func (m *Member) LeadsForAnHour() {
	m.Role.Mu.Lock()
	defer m.Role.Mu.Unlock()
	m.Role.Until = time.Now().Add(time.Hour)
}

func (s *Site) NamesAnother(m *Member) {
	s.T.Helper()
	s.Decides(m, "ALTER TABLE cloud.primes DISABLE TRIGGER one_prime; UPDATE cloud.primes SET until = least(until, clock_timestamp() - interval '1 minute') WHERE host <> %d; ALTER TABLE cloud.primes ENABLE TRIGGER one_prime")
	m.Says("this machine is prime under number")
}

func (fl *Fleet) HandsBack() (a, b *Member) {
	fl.T.Helper()
	a, b = fl.Hosts[0], fl.Hosts[1]
	a.SentAll()
	Must(fl.T, a.HandBack(fl.T.Context()))
	a.Says("it hands over to a machine that comes first")
	b.Says("this machine is prime under number")
	return a, b
}

func (m *Member) LapsedAs(id, why string) (n int) {
	m.T.Helper()
	for _, a := range m.Did(id, engine.OpLapsed) {
		if strings.Contains(a.Reason, why) {
			n++
		}
	}
	return n
}
