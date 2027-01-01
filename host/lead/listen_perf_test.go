//go:build perf

package lead_test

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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const onlyHolds = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAQuietConnectionKeepsThePrimeAndEveryLeaseForFiveMinutes(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	calls := map[*hosttest.Member]<-chan struct{}{}
	for _, m := range fl.Hosts {
		m.Wire.Goes(hosttest.StandsIn)
		m.Listens()
		calls[m] = m.Calls()
	}
	for _, m := range fl.Hosts {
		settles(t, calls[m])
	}
	leases := func() string {
		return strings.Join(hosttest.Column(t, s.Owner, "SELECT 'lease ' || id || ' of machine ' || host || ' for event ' || event FROM cloud.leases WHERE until > clock_timestamp() ORDER BY id"), ", ")
	}
	lead, held, before := s.Lead(), leases(), map[*hosttest.Member]int{}
	if lead == "" || held == "" {
		t.Fatalf("the prime is %q, and the leases are %q", lead, held)
	}
	for _, m := range fl.Hosts {
		before[m] = len(calls[m])
	}
	for over := time.After(keepsFor); over != nil; {
		s.StillLeads(lead, a)
		if now := leases(); now != held {
			t.Fatalf("the leases were %s, and now they are %s", held, now)
		}
		select {
		case <-over:
			over = nil
		case <-time.After(time.Second):
		}
	}
	for i, m := range fl.Hosts {
		m.Listens()
		if asked, _ := m.Wire.Now(); asked != 1 {
			t.Errorf("machine %d opened its connection %d times", i+1, asked)
		}
		n := len(calls[m]) - before[m]
		if t.Logf("machine %d made %d calls in %s", i+1, n, keepsFor); n > int(keepsFor/factory.Again)+1 {
			t.Errorf("machine %d made %d calls in %s", i+1, n, keepsFor)
		}
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		if lapsed := a.Did(id, engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("%s lapsed as %+v", id, lapsed)
		}
	}
	a.Opens("sto_1")
	b.Opens("sto_2")
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") })
}

func part(all []time.Duration, percent int) time.Duration {
	slices.Sort(all)
	return all[(len(all)*percent+99)/100-1]
}

func TestWorkBeginsNoLaterWithNoticesThanWithoutThem(t *testing.T) {
	const blocks, inABlock = 8, 10
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": onlyHolds}, map[string]string{
		"hold": "if [ $SATELLE_ITEM = sto_held ]; then\n" + heldOpen + "else\ndate +%s%N > $stage/$SATELLE_ITEM\nfi\n"})
	a := fl.Hosts[0]
	fl.Ready()
	a.RaiseAt("sto_held")
	a.Until("the prime has a step of its own", func() bool {
		return a.Runs("sto_held") == "host 1" && factory.Exists(filepath.Join(fl.Folder, "sto_held"))
	})
	took := map[bool][]time.Duration{}
	for block := range blocks {
		notices := block%2 == 0
		fl.Hears(notices)
		for i := range inABlock {
			id := fmt.Sprintf("sto_%d", block*inABlock+i)
			a.RaiseAt(id)
			a.Until(id+" ends", func() bool { return a.Ended(id) })
			at := slices.IndexFunc(a.Events0(), func(e ledger.Event) bool { return e.Subject == id && e.Operation == engine.OpStarted })
			started, err := time.Parse(time.RFC3339Nano, a.Events0()[at].At)
			hosttest.Must(t, err)
			begun, err := strconv.ParseInt(strings.TrimSpace(hosttest.Read(t, fl.Folder, id)), 10, 64)
			hosttest.Must(t, err)
			if who := a.Did(id, engine.OpStarted); len(who) != 1 || who[0].Worker != "host 2" {
				t.Fatalf("%s was started as %+v", id, who)
			}
			took[notices] = append(took[notices], time.Unix(0, begun).Sub(started))
		}
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_held"), "")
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
		hosttest.Must(t, err)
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
		hosttest.Must(t, err)
	}
	const few, many, wanted = 10, 20, 120
	found := map[string]map[int]costs{}
	kinds := []string{"at rest after", "at rest before", "at work before", "at work after"}
	for _, kind := range kinds {
		found[kind] = map[int]costs{}
	}
	for _, n := range []int{few, many} {
		t.Run(fmt.Sprintf("%d machines", n), func(t *testing.T) {
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			s.Address = s.StartServer(cloudtest.Ann, "").URL
			report := s.Report
			fl := s.Fleet(n, fmt.Sprintf("[parallel]\nlimit = %d\n", n), map[string]string{"small.toml": onlyHolds}, map[string]string{"hold": "sleep $((15 + ${SATELLE_ITEM#sto_} * 7 % 11))\n"})
			a, calls := fl.Hosts[0], []<-chan struct{}{}
			fl.Ready()
			for _, m := range fl.Hosts {
				calls = append(calls, m.Calls())
			}
			raised := 0
			fills := func() {
				left := 0
				for i := range raised {
					if !a.Ended(fmt.Sprintf("sto_%d", i)) {
						left++
					}
				}
				for ; left < 2*n; left++ {
					a.RaiseAt(fmt.Sprintf("sto_%d", raised))
					raised++
				}
			}
			working := func() (at int) {
				for _, held := range a.Held() {
					if len(held) != 0 {
						at++
					}
				}
				return at
			}
			for _, kind := range kinds {
				fl.Hears(strings.HasSuffix(kind, "after"))
				works := strings.HasPrefix(kind, "at work")
				if works {
					a.Until("every machine works", func() bool { fills(); return working() == n })
				}
				a.SentAll()
				for settled := time.Now().Add(2 * factory.Again); time.Now().Before(settled); time.Sleep(time.Second) {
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
		calls := to(less.prime+less.others*(few-1), more.prime+more.others*(many-1))
		statements := to(less.statements, more.statements)
		t.Logf("%d machines %s this story, calculated: %.1f calls a second in all, %.1f in a minute for each machine, and the server runs %.0f statements in a minute, %.1f for each machine",
			wanted, kind, calls/60, calls/wanted, statements, statements/wanted)
	}
	before, after := found["at work before"][many], found["at work after"][many]
	if after.others >= before.others || after.statements >= before.statements {
		t.Errorf("%d machines at work cost %+v before this story, and %+v after it", many, before, after)
	}
}
