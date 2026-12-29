package host

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func TestZZDiag(t *testing.T) {
	for i := range 40 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			s.items, s.grace = 2, noGrace
			fl := outageOf(s, "")
			fl.ready()
			fl.works(fl.hosts[0], "sto_1")
			a, b := fl.handsBack()
			need := func(what string, done func() bool) {
				t.Helper()
				for end := time.Now().Add(80 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
					if time.Now().Before(end) {
						continue
					}
					for _, e := range a.events0() {
						if e.Subject == "sto_1" || e.Subject == "sto_2" {
							t.Logf("EV %s #%d %s %s %s host=%s %.1500s", e.At[11:], e.Sequence, e.Subject, e.Operation, e.Station, e.Host, e.Evidence)
						}
					}
					a.share.mu.Lock()
					t.Logf("SHARE errands=%d leases=%+v tasks=%d running=%d expected=%+v", len(a.share.errands), a.share.leases, len(a.share.tasks), len(a.share.running), a.share.expected)
					for _, h := range a.share.hands {
						t.Logf("HAND %s %s lease=%+v taken=%v phase=%s", h.action.Item, h.action.Step, h.lease, h.taken, h.phase)
					}
					a.share.mu.Unlock()
					l, err := a.Factory.offers()
					now, _ := a.Status(t.Context())
					t.Logf("OFFERS %d %v; PLACES %+v; WAITS %+v; CHECK %+v", len(l), err, now.Places, now.Waits, a.checkNow().State)
					for _, id := range []string{"sto_1", "sto_2"} {
						t.Logf("OPEN %s stage=%q opened=%v", id, read(t, fl.stage, id), exists(a.runtime("work", "open-"+id)))
					}
					t.Logf("SAID %s", a.said.String())
					t.Fatalf("HANG at %s", what)
				}
			}
			b.raise("sto_2")
			need("new work", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) && b.runs("sto_2") == "host 2" })
			need("one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
			b.cutOff()
			s.silent(2*time.Minute, 2)
			s.namesAnother(a)
			need("prime again", func() bool { return strings.Count(a.said.String(), "this machine is prime under number") == 2 })
			a.opens("sto_2")
			need("sto_2 ends", func() bool { return a.ended("sto_2") })
			a.opens("sto_1")
			need("sto_1 ends", func() bool { return a.ended("sto_1") })
			var course []string
			for _, e := range a.events0() {
				if e.Subject == "sto_1" && (e.Operation == "engine.started" || e.Operation == "engine.lapsed" || e.Operation == "engine.finished") {
					course = append(course, e.Operation[7:]+" "+e.Station)
				}
			}
			t.Logf("WELL %s", strings.Join(course, ", "))
		})
	}
}
