//go:build perf

package web_test

import (
	"cmp"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

func TestZZSweep(t *testing.T) {
	dir := os.Getenv("SWEEP")
	events, err := host.ReadCopy(os.Getenv("MEASURED_LEDGER"))
	if err != nil {
		t.Fatal("no copy")
	}
	_, state, err := engine.Fold(events)
	if err != nil {
		t.Fatal("no state")
	}
	about := map[string]int{}
	for _, e := range events {
		about[e.Subject]++
	}
	var open, ended []string
	for id, it := range state.Items {
		if it.Ended {
			ended = append(ended, id)
		} else {
			open = append(open, id)
		}
	}
	slices.SortFunc(ended, func(a, b string) int { return cmp.Compare(about[b], about[a]) })
	slices.Sort(open)
	ended = ended[:300]
	l := placed(t, events)
	last := events[len(events)-1].Sequence
	events, state = nil, engine.State{}
	l.events = nil
	l.Stop()
	for i := range 12 {
		l.machine(fmt.Sprint("nut-", i), "")
	}
	say := func(format string, args ...any) {
		f, _ := os.OpenFile(dir+"/out", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintf(f, format+"\n", args...)
		f.Close()
	}
	first := true
	for {
		folder, err := os.ReadFile(dir + "/go")
		if err != nil {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		os.Remove(dir + "/go")
		if strings.TrimSpace(string(folder)) == "end" {
			return
		}
		c := &crowd{large: l, server: &pinned{t: t, name: cloud.ServerName, quiet: true}}
		c.server.begins(strings.TrimSpace(string(folder)), 0, l.settings(l.Database.Server)...)
		for !l.reached(last) {
			time.Sleep(500 * time.Millisecond)
		}
		if first {
			cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
			first = false
		}
		cost := func(path, route string) float64 {
			before := metricIn(t, c.metrics(), "satelle_database_statements_total", route)
			status, _, _, _ := c.opens(path)
			if status != http.StatusOK && !strings.HasSuffix(path, "process") {
				say("status %d of %s", status, route)
			}
			for range 200 {
				if now := metricIn(t, c.metrics(), "satelle_database_statements_total", route); now != before {
					return now - before
				}
				time.Sleep(time.Millisecond)
			}
			return -1
		}
		for _, name := range []string{"{$}", "needs", "inbox", "process", "machines", "agents", "epics", "performance", "workflows", "tasks", "status", "stories"} {
			path := "/f/north/" + strings.TrimPrefix(name, "{$}")
			cost(path, "GET /f/{factory}/"+name)
			say("%s %v", name, cost(path, "GET /f/{factory}/"+name))
		}
		for kind, ids := range map[string][]string{"open": open, "ended": ended} {
			spread, worst, most := map[float64]int{}, "", 0.0
			for _, id := range ids {
				n := cost("/f/north/stories/"+id, "GET /f/{factory}/stories/{item}")
				if spread[n]++; n > most {
					worst, most = id, n
				}
			}
			say("%s items by statements %v", kind, spread)
			if most > 10 {
				cloudtest.Exec(t, l.Owner, "ALTER SYSTEM SET log_statement = 'all'", "ALTER SYSTEM SET log_parameter_max_length = 0", "SELECT pg_reload_conf()")
				time.Sleep(time.Second)
				cloudtest.Exec(t, l.Owner, "SELECT 'BEGIN "+kind+"'")
				c.opens("/f/north/stories/" + worst)
				cloudtest.Exec(t, l.Owner, "SELECT 'END "+kind+"'", "ALTER SYSTEM RESET log_statement", "SELECT pg_reload_conf()")
				time.Sleep(time.Second)
			}
		}
		c.server.ends()
		say("swept")
	}
}
