//go:build perf

package host

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const onlyHolds = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAQuietConnectionKeepsThePrimeAndEveryLeaseForFiveMinutes(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	calls := map[*member]<-chan struct{}{}
	for _, m := range fl.hosts {
		m.wire.goes(standsIn)
		m.listens()
		calls[m] = m.calls()
	}
	for _, m := range fl.hosts {
		settles(t, calls[m])
	}
	leases := func() string {
		return strings.Join(column(t, s.Owner, "SELECT 'lease ' || id || ' of machine ' || host || ' for event ' || event FROM cloud.leases WHERE until > clock_timestamp() ORDER BY id"), ", ")
	}
	lead, held, before := s.lead(), leases(), map[*member]int{}
	if lead == "" || held == "" {
		t.Fatalf("the prime is %q, and the leases are %q", lead, held)
	}
	for _, m := range fl.hosts {
		before[m] = len(calls[m])
	}
	for over := time.After(keepsFor); over != nil; {
		s.stillLeads(lead, a)
		if now := leases(); now != held {
			t.Fatalf("the leases were %s, and now they are %s", held, now)
		}
		select {
		case <-over:
			over = nil
		case <-time.After(time.Second):
		}
	}
	for i, m := range fl.hosts {
		m.listens()
		if asked, _ := m.wire.now(); asked != 1 {
			t.Errorf("machine %d opened its connection %d times", i+1, asked)
		}
		n := len(calls[m]) - before[m]
		if t.Logf("machine %d made %d calls in %s", i+1, n, keepsFor); n > int(keepsFor/again)+1 {
			t.Errorf("machine %d made %d calls in %s", i+1, n, keepsFor)
		}
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		if lapsed := a.did(id, engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("%s lapsed as %+v", id, lapsed)
		}
	}
	a.opens("sto_1")
	b.opens("sto_2")
	a.until("both end", func() bool { return a.ended("sto_1") && a.ended("sto_2") })
}

func (fl *fleet) hears(notices bool) {
	fl.t.Helper()
	way := unknown404
	if notices {
		way = passes
	}
	for _, m := range fl.hosts {
		m.wire.goes(way)
	}
	for _, m := range fl.hosts {
		if notices {
			m.listens()
		} else {
			m.hearsNothing()
		}
	}
}

func part(all []time.Duration, percent int) time.Duration {
	slices.Sort(all)
	return all[(len(all)*percent+99)/100-1]
}

func TestWorkBeginsNoLaterWithNoticesThanWithoutThem(t *testing.T) {
	const blocks, inABlock = 8, 10
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": onlyHolds}, map[string]string{
		"hold": "if [ $SATELLE_ITEM = sto_held ]; then\n" + heldOpen + "else\ndate +%s%N > $stage/$SATELLE_ITEM\nfi\n"})
	a := fl.hosts[0]
	fl.ready()
	a.raise("sto_held")
	a.until("the prime has a step of its own", func() bool { return a.runs("sto_held") == "host 1" && exists(filepath.Join(fl.stage, "sto_held")) })
	took := map[bool][]time.Duration{}
	for block := range blocks {
		notices := block%2 == 0
		fl.hears(notices)
		for i := range inABlock {
			id := fmt.Sprintf("sto_%d", block*inABlock+i)
			a.raise(id)
			a.until(id+" ends", func() bool { return a.ended(id) })
			at := slices.IndexFunc(a.events0(), func(e ledger.Event) bool { return e.Subject == id && e.Operation == engine.OpStarted })
			started, err := time.Parse(time.RFC3339Nano, a.events0()[at].At)
			must(t, err)
			begun, err := strconv.ParseInt(strings.TrimSpace(read(t, fl.stage, id)), 10, 64)
			must(t, err)
			if who := a.did(id, engine.OpStarted); len(who) != 1 || who[0].Worker != "host 2" {
				t.Fatalf("%s was started as %+v", id, who)
			}
			took[notices] = append(took[notices], time.Unix(0, begun).Sub(started))
		}
	}
	write(t, filepath.Join(fl.stage, "open-sto_held"), "")
	for _, percent := range []int{50, 95} {
		with, without := part(took[true], percent), part(took[false], percent)
		t.Logf("%d of 100 steps begin within %s with notices, and within %s without them", percent, with, without)
		if with > without {
			t.Errorf("%d of 100 steps begin within %s with notices, and within %s without them", percent, with, without)
		}
	}
}

var ofMachines = regexp.MustCompile(`(?m)^satelle_database_statements_total\{service="[^"]*",route="([^"]*)",kind="machine"\} (\S+)$`)

func statementsOf(t *testing.T, r http.Handler) map[string]float64 {
	t.Helper()
	rec, found := httptest.NewRecorder(), map[string]float64{}
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, m := range ofMachines.FindAllStringSubmatch(rec.Body.String(), -1) {
		n, err := strconv.ParseFloat(m[2], 64)
		must(t, err)
		found[m[1]] = n
	}
	return found
}

type costs struct{ prime, others, statements float64 }

func TestWhatTheCallsOfTwentyMachinesCost(t *testing.T) {
	lasts := 2 * time.Minute
	if set := os.Getenv("COSTS_FOR"); set != "" {
		var err error
		lasts, err = time.ParseDuration(set)
		must(t, err)
	}
	const few, many, wanted = 10, 20, 120
	found := map[string]map[int]costs{}
	kinds := []string{"at rest after", "at rest before", "at work before", "at work after"}
	for _, kind := range kinds {
		found[kind] = map[int]costs{}
	}
	for _, n := range []int{few, many} {
		t.Run(fmt.Sprintf("%d machines", n), func(t *testing.T) {
			s := newSite(t, cloudtest.Migrated(t))
			s.hub = s.StartServer(cloudtest.Ann, "").URL
			report := s.Report
			fl := s.fleet(n, fmt.Sprintf("[parallel]\nlimit = %d\n", n), map[string]string{"small.toml": onlyHolds}, map[string]string{"hold": "sleep $((15 + ${SATELLE_ITEM#sto_} * 7 % 11))\n"})
			a, calls := fl.hosts[0], []<-chan struct{}{}
			fl.ready()
			for _, m := range fl.hosts {
				calls = append(calls, m.calls())
			}
			raised := 0
			fills := func() {
				left := 0
				for i := range raised {
					if !a.ended(fmt.Sprintf("sto_%d", i)) {
						left++
					}
				}
				for ; left < 2*n; left++ {
					a.raise(fmt.Sprintf("sto_%d", raised))
					raised++
				}
			}
			working := func() (at int) {
				for _, held := range a.held() {
					if len(held) != 0 {
						at++
					}
				}
				return at
			}
			for _, kind := range kinds {
				fl.hears(strings.HasSuffix(kind, "after"))
				works := strings.HasPrefix(kind, "at work")
				if works {
					a.until("every machine works", func() bool { fills(); return working() == n })
				}
				a.sentAll()
				for settled := time.Now().Add(2 * again); time.Now().Before(settled); time.Sleep(time.Second) {
					if works {
						fills()
					}
				}
				began, before, was := time.Now(), statementsOf(t, report), make([]int, n)
				for i := range calls {
					was[i] = len(calls[i])
				}
				busy, looks := 0, 0
				for time.Since(began) < lasts {
					if works {
						fills()
					}
					busy, looks = busy+working(), looks+1
					time.Sleep(time.Second)
				}
				minutes := time.Since(began).Minutes()
				var c costs
				for i := range calls {
					if made := float64(len(calls[i])-was[i]) / minutes; i == 0 {
						c.prime = made
					} else {
						c.others += made / float64(n-1)
					}
				}
				var routes []string
				after := statementsOf(t, report)
				for _, route := range slices.Sorted(maps.Keys(after)) {
					if ran := (after[route] - before[route]) / minutes; ran != 0 {
						c.statements += ran
						routes = append(routes, fmt.Sprintf("%s %.0f", route, ran))
					}
				}
				found[kind][n] = c
				t.Logf("%d machines %s this story, %.1f of them with a step: in a minute the prime calls %.1f times and each other %.1f times, and the server runs %.0f statements, %.1f for each machine: %s",
					n, kind, float64(busy)/float64(looks), c.prime, c.others, c.statements, c.statements/float64(n), strings.Join(routes, ", "))
			}
		})
	}
	for _, kind := range kinds {
		less, more := found[kind][few], found[kind][many]
		to := func(less, more float64) float64 { return more + (more-less)*(wanted-many)/(many-few) }
		prime, others, statements := to(less.prime, more.prime), more.others, to(less.statements, more.statements)
		t.Logf("%d machines %s this story, calculated: in a minute the prime calls %.1f times and each other %.1f times, %.1f calls a second in all, and the server runs %.0f statements, %.1f for each machine",
			wanted, kind, prime, others, (prime+others*(wanted-1))/60, statements, statements/wanted)
	}
	before, after := found["at work before"][many], found["at work after"][many]
	if after.others >= before.others || after.statements >= before.statements {
		t.Errorf("%d machines at work cost %+v before this story, and %+v after it", many, before, after)
	}
}
