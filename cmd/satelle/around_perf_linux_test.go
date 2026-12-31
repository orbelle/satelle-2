//go:build perf

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	aroundLedger = 120000
	openItems    = 150
	chain        = 20
	rounds       = 6
	manySteps    = 500
	mostAround   = 5 * time.Second
	mostGrowth   = 1.2
	rests        = "name = \"rests\"\nstart = \"wait\"\n[steps.wait]\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"last\"\n"
	noteTimes    = `began=$(date +%s.%N)
placed=$(stat -c %.9Y "$SATELLE_STORY")
echo "$SATELLE_STEP $placed $began $(date +%s.%N)" >> "$STAGE/noted-$SATELLE_ITEM"`
)

type timed struct{ files, starts, script, after time.Duration }

func (s timed) around() time.Duration { return s.files + s.starts + s.after }

func quickFlow() string {
	var flow strings.Builder
	flow.WriteString("name = \"quick\"\nstart = \"quick1\"\n")
	for i := range chain {
		next := fmt.Sprintf("quick%d", i+2)
		if i == chain-1 {
			next = "last"
		}
		fmt.Fprintf(&flow, "[steps.quick%d]\ncommand = \"note\"\nno_place = true\npass = %q\n", i+1, next)
	}
	flow.WriteString("[steps.last]\nend = true\n")
	return flow.String()
}

func (w *world) opens() (events int) {
	w.t.Helper()
	var ids []string
	w.growAt(time.Now, func(g *grown, b *engine.Book) {
		for i := range openItems {
			id, repository := fmt.Sprintf("sto_9%07d", i), "own"
			if i%3 == 0 {
				repository = ""
			}
			w.must(b.Create(id, engine.Created{Title: "an open story", Text: "It waits.", Category: "rests", Repository: repository}, g.by))
			ids = append(ids, id)
		}
		events = len(g.events)
	})
	w.serve()
	w.t.Cleanup(w.kill)
	for i, id := range ids {
		dir := w.path("runtime/work/" + id)
		w.until("the folder of "+id+" is made", func() bool {
			said, err := os.ReadFile(dir + ".ready")
			return err == nil && len(said) != 0
		})
		for n := range 5 {
			w.write(filepath.Join(dir, fmt.Sprintf("paper%d", n)), id+"\n")
		}
		if i%3 != 0 {
			w.commit(dir, "Papers")
		}
	}
	for _, id := range ids {
		w.until("the files of "+id+" are recorded", func() bool {
			return slices.ContainsFunc(w.entries(id, "revised"), func(e entry) bool { return strings.Contains(string(e.Evidence), "paper4") })
		})
	}
	return events
}

func (w *world) timesSteps(more ...string) (steps []timed) {
	w.t.Helper()
	id := w.story("Quick", "a text", append(more, `category = "quick"`)...)
	noted := func() string { return w.read("noted-" + id) }
	w.goesOn("the scripts of "+id+" have run", noted, func() bool { return strings.Count(noted(), "\n") == chain })
	w.end(id)
	at := map[string]time.Time{}
	for _, e := range w.entries(id, "") {
		if e.Did == "started" || e.Did == "finished" {
			said, err := time.Parse(time.RFC3339Nano, e.At)
			w.must(err)
			at[e.Did+e.Step] = said
		}
	}
	for line := range strings.Lines(noted()) {
		fields := strings.Fields(line)
		var times []time.Time
		for _, field := range fields[1:] {
			whole, part, _ := strings.Cut(field, ".")
			seconds, err := strconv.ParseInt(whole, 10, 64)
			w.must(err)
			nanos, err := strconv.ParseInt(part, 10, 64)
			w.must(err)
			times = append(times, time.Unix(seconds, nanos))
		}
		started, finished := at["started"+fields[0]], at["finished"+fields[0]]
		if started.IsZero() || finished.IsZero() {
			w.t.Fatalf("%s of %s has no start or no end in the ledger", fields[0], id)
		}
		steps = append(steps, timed{times[0].Sub(started), times[1].Sub(times[0]), times[2].Sub(times[1]), finished.Sub(times[2])})
	}
	return steps
}

func medianAround(steps []timed) time.Duration {
	var all []time.Duration
	for _, s := range steps {
		all = append(all, s.around())
	}
	slices.Sort(all)
	return (all[(len(all)-1)/2] + all[len(all)/2]) / 2
}

func TestServeTakesAtMostFiveSecondsAroundTheScriptOfAStepWithALongLedger(t *testing.T) {
	w := newWorld(t)
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		w.program = other
	}
	t.Logf("%d processors", runtime.NumCPU())
	factory := func(name string, length int) *world {
		f := w.small(name, resting, "satelle.toml", fmt.Sprintf("name = %q\n[repositories.own]\npath = \".\"\nbranch = \"main\"\n", name),
			"workflows/rests.toml", rests, "workflows/quick.toml", quickFlow(),
			"workflows/rules.toml", "[[workflows.rule]]\ncategory = \"rests\"\nworkflow = \"rests\"\n[[workflows.rule]]\ncategory = \"quick\"\nworkflow = \"quick\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
		f.script(f.path("scripts/rest"), "exit 0")
		f.script(f.path("scripts/note"), noteTimes)
		f.commit(f.factory, "A step that notes its time")
		remote := filepath.Join(w.stage, name+".git")
		f.git(w.stage, "clone", "--quiet", "--bare", f.factory, remote)
		f.git(f.factory, "remote", "add", "origin", remote)
		f.ok("apply")
		f.agesTo(length)
		t.Logf("%s: %d events, %d open items", name, f.opens(), openItems)
		return f
	}
	short, long := factory("short", aroundLedger), factory("long", 2*aroundLedger)

	says := func(what string, steps []timed) time.Duration {
		t.Helper()
		var sum timed
		for _, s := range steps {
			sum = timed{sum.files + s.files, sum.starts + s.starts, sum.script + s.script, sum.after + s.after}
		}
		mean := func(d time.Duration) time.Duration {
			return (d / time.Duration(len(steps))).Round(100 * time.Microsecond)
		}
		median := medianAround(steps)
		t.Logf("%s, %d steps: around the script %s at the median; means: %s until the files are in place, %s until the script begins, %s script, %s until it is finished, %s in all", what, len(steps),
			median.Round(100*time.Microsecond), mean(sum.files), mean(sum.starts), mean(sum.script), mean(sum.after), mean(sum.around()+sum.script))
		return median
	}
	within := func(what string, median time.Duration) {
		t.Helper()
		if median > mostAround {
			t.Errorf("%s serve takes %s around the script, and more than %s", what, median, mostAround)
		}
	}
	grows := func(what string, from, to time.Duration) {
		t.Helper()
		t.Logf("%s: %.2f times", what, float64(to)/float64(from))
		if float64(to) > mostGrowth*float64(from) {
			t.Errorf("%s the time around the script goes from %s to %s, and more than %.1f times", what, from, to, mostGrowth)
		}
	}

	const own = `repository = "own"`
	var few, many []timed
	for range rounds {
		few = append(few, short.timesSteps(own)...)
		many = append(many, long.timesSteps(own)...)
	}
	fewMedian := says("short ledger, with a repository", few)
	within("with a repository", fewMedian)
	grows("with twice as many events", fewMedian, says("long ledger, with a repository", many))

	first := says("the first steps of this serve", few[:chain])
	for done := len(few); done < manySteps; done += chain {
		short.timesSteps(own)
	}
	grows(fmt.Sprintf("after %d steps", manySteps), first, says(fmt.Sprintf("after %d steps of this serve", manySteps), short.timesSteps(own)))

	within("without a repository", says("short ledger, without a repository", short.timesSteps()))
}
