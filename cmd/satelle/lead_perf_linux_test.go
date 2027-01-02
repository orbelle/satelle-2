//go:build perf

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	largeLedger   = 1_200_000_000
	largeEvidence = 4 << 10
	openLarge     = 400
	restsLarge    = 200
	waitLarge     = 135
	kindsLarge    = 5
	farMachines   = 7
	placesEach    = 2
	pairsOfSteps  = 20
	heldFor       = 80 * time.Second
	measuredFor   = 10 * time.Minute
	leastEvents   = 361
	leastMoves    = 49
	smallSpeed    = 2800.0
	mostToReach   = 5 * time.Second
	mostToFinish  = 15 * time.Second
	largeReady    = 15 * time.Minute
)

type handedOut struct {
	id, step, worker  string
	revision          engine.Revision
	started, finished time.Time
}

type largeFactory struct {
	*world
	worker  *world
	server  string
	hub     string
	browser *browsertest.Browser

	mu      sync.Mutex
	store   *host.Store
	read    uint64
	events  []ledger.Event
	given   map[uint64]*handedOut
	open    map[string]uint64
	least   int
	reached map[uint64]time.Time
	offer   *offers.Offer
	first   ledger.Event
	lead    int64
	real    int64
	fault   error
}

func largeFlow(name string) string {
	var flow strings.Builder
	fmt.Fprintf(&flow, "name = %q\nstart = \"hold1\"\n", name)
	for i := 1; i <= pairsOfSteps; i++ {
		next := fmt.Sprintf("hold%d", i+1)
		if i == pairsOfSteps {
			next = "last"
		}
		fmt.Fprintf(&flow, "[steps.hold%d]\ncommand = \"hold\"\npass = \"say%d\"\n[steps.say%d]\ncommand = \"say\"\nno_place = true\npass = %q\n", i, i, i, next)
	}
	flow.WriteString("[steps.last]\nend = true\n")
	return flow.String()
}

func (w *world) signsIn(f *largeFactory) {
	w.t.Helper()
	p := testutil.Start(w.t, w.command("login", f.server))
	word := ""
	w.until("satelle shows a code", func() bool {
		word = regexp.MustCompile(`\b[A-Z]{4}-[A-Z]{4}\b`).FindString(p.Said())
		return word != ""
	})
	if _, done := cloudtest.Confirm(f.browser, f.server, word, "approve"); done.Status != http.StatusOK {
		w.t.Fatalf("the page answers %d", done.Status)
	}
	w.must(p.Wait())
}

func (f *largeFactory) post(path string, body, into any) {
	f.t.Helper()
	text, err := json.Marshal(body)
	f.must(err)
	answer, err := http.Post(f.server+path, "application/json", bytes.NewReader(text))
	f.must(err)
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		f.t.Fatalf("%s is answered with %d", path, answer.StatusCode)
	}
	f.must(json.NewDecoder(answer.Body).Decode(into))
}

func (f *largeFactory) grows(database string) {
	f.t.Helper()
	store, err := host.OpenStore(f.path("runtime/ledger.db"))
	f.must(err)
	defer store.Close()
	all, err := store.Read(0)
	f.must(err)
	evidence, err := json.Marshal(map[string]any{"Added": []string{}, "Reason": strings.Repeat("It is so. ", largeEvidence/10)})
	f.must(err)
	f.first = all[0]
	cloudtest.Exec(f.t, database, "INSERT INTO cloud.factories (account, name) SELECT id, 'large' FROM cloud.accounts")
	cloudtest.Hold(f.t, database, 1, all)
	cloudtest.Exec(f.t, database, "INSERT INTO cloud.described (factory, sequence, roles, people) SELECT factory, sequence, set->'Roles', set->'People' FROM (SELECT factory, sequence, (event::json->>'Evidence')::json->'Set' AS set FROM cloud.events WHERE sequence = 1) first")
	head := all[len(all)-1]
	for size := 0; size < largeLedger; {
		more := []ledger.Event{head}
		for i := range 2000 {
			more = ledger.Append(more, ledger.Event{At: head.At, Actor: "ann", ActorKind: ledger.KindPerson, Host: "before", Operation: engine.OpTagged,
				Subject: fmt.Sprintf("sto_%08d", i%1000), Station: "last", Evidence: string(evidence)})
			size += len(evidence)
		}
		f.must(store.Append(more[1:]))
		cloudtest.Hold(f.t, database, 1, more[1:])
		head = more[len(more)-1]
	}
	f.read = head.Sequence
}

func (f *largeFactory) raises() {
	f.t.Helper()
	tip := f.git(f.factory, "rev-parse", "HEAD")
	f.growAt(time.Now, func(g *grown, b *engine.Book) {
		for i := range openLarge {
			id, category := fmt.Sprintf("sto_9%07d", i), "rests"
			if i >= restsLarge {
				category = fmt.Sprintf("flow%d", i%kindsLarge)
			}
			f.must(b.Create(id, engine.Created{Title: "an open story", Text: "It is to be done.", Category: category, Repository: "own",
				Revision: engine.Revision{ID: tip, Base: tip}}, g.by))
		}
	})
}

func newLargeFactory(t *testing.T) *largeFactory {
	t.Helper()
	w := newWorld(t)
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		w.program = other
	}
	stage := cloudtest.New(t)
	stage.Idle = true
	hub := stage.StartHub().URL
	server := stage.StartServer(cloudtest.Ann, hub).URL
	rules := "[can_run.roles]\nbuilder = [\"rests\", \"small\""
	var categories strings.Builder
	files := []string{"satelle.toml", "name = \"large\"\n[machine]\n[secrets.ONE]\ncommand = \"one\"\n[pool]\ncommand = \"pool\"\nsecret = \"ONE\"\nidle = \"1h\"\n[repositories.own]\npath = \".\"\nbranch = \"main\"\n",
		"machines.toml", fmt.Sprintf("max_stories = %d\n", placesEach), "workflows/rests.toml", rests}
	for i := range kindsLarge {
		name := fmt.Sprintf("flow%d", i)
		rules += fmt.Sprintf(", %q", name)
		files = append(files, "workflows/"+name+".toml", largeFlow(name))
		fmt.Fprintf(&categories, "[[workflows.rule]]\ncategory = %q\nworkflow = %q\n", name, name)
	}
	files = append(files, "workflows/rules.toml", rules+"]\n"+categories.String()+"[[workflows.rule]]\ncategory = \"rests\"\nworkflow = \"rests\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	small := w.small("large", oneCommand, files...)
	note := "echo \"$SATELLE_STEP $(date +%s.%N)\" >> \"$STAGE/noted-$SATELLE_ITEM\"\n"
	small.script(small.path("scripts/hold"), note+fmt.Sprintf("sleep %d\n", int(heldFor.Seconds())))
	small.script(small.path("scripts/say"), note+"echo it is so\n")
	small.script(small.path("scripts/one"), "echo a-secret\n")
	small.script(small.path("scripts/pool"), `echo '{"roles":{"builder":{"fewest":0,"most":0}},"machines":[],"used":"nothing"}'`+"\n")
	small.commit(small.factory, "A large factory")
	remote := filepath.Join(small.stage, "large.git")
	small.git(small.stage, "clone", "--quiet", "--bare", small.factory, remote)
	small.git(small.factory, "remote", "add", "origin", remote)
	small.ok("apply")
	small.agesTo(12000)

	f := &largeFactory{world: small, server: server, hub: hub, browser: stage.SignIn(server, cloudtest.Ann), given: map[uint64]*handedOut{}, open: map[string]uint64{}, reached: map[uint64]time.Time{}}
	other := *small
	other.stage, other.factory = filepath.Join(filepath.Dir(small.stage), "stage-of-worker"), filepath.Join(filepath.Dir(small.stage), "worker", "large")
	f.must(os.MkdirAll(other.stage, 0o755))
	other.env = append(slices.Clone(small.env), "HOME="+other.stage, "STAGE="+other.stage)
	other.write(filepath.Join(other.stage, ".gitconfig"), small.read(".gitconfig"))
	f.worker = &other

	small.signsIn(f)
	f.raises()
	f.grows(stage.Server)
	small.ok("join", "--as", "lead", "--no-service")
	info, err := os.Stat(small.path("runtime/ledger.db"))
	f.must(err)
	if info.Size() < largeLedger {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	f.must(os.MkdirAll(filepath.Dir(other.factory), 0o755))
	small.git(small.stage, "clone", "--quiet", remote, other.factory)
	f.must(os.MkdirAll(other.path("runtime"), 0o700))
	small.ok("status")
	if !small.keepsState() {
		t.Fatal("the state of the ledger is not kept")
	}
	kept, err := filepath.Glob(small.path("runtime/*.db*"))
	f.must(err)
	if out, err := exec.Command("cp", append(kept, other.path("runtime"))...).CombinedOutput(); err != nil {
		t.Fatalf("the ledger is not copied: %v\n%s", err, out)
	}
	other.hadPlaces()
	return f
}

func (f *largeFactory) tails() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	more, err := f.store.Read(f.read)
	if err != nil {
		return err
	}
	for _, e := range more {
		f.read = e.Sequence
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			return err
		}
		var said engine.Action
		switch e.Operation {
		case engine.OpStarted:
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return err
			}
			f.given[e.Sequence] = &handedOut{id: e.Subject, step: e.Station, worker: said.Worker, revision: said.Revision, started: at}
			f.open[e.Subject] = e.Sequence
		case engine.OpFinished:
			if g := f.given[f.open[e.Subject]]; g != nil {
				g.finished = at
			}
			delete(f.open, e.Subject)
		case engine.OpLapsed:
			delete(f.open, e.Subject)
		}
		e.Evidence = ""
		f.events = append(f.events, e)
	}
	f.least = min(f.least, openLarge-restsLarge-len(f.open))
	return nil
}

func (f *largeFactory) givenAs(event uint64) (g handedOut, known bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at := f.given[event]; at != nil {
		return *at, true
	}
	return g, false
}

func (f *largeFactory) hears(id int64, hosts []cloud.Host) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range hosts {
		said := h.Offer.Said()
		switch {
		case h.Prime:
			f.lead = h.ID
		case h.Serves && h.ID == f.real && said.Check != nil && said.Check.State == cloud.CheckPassed && slices.Contains(said.Has, "repository own"):
			f.offer = &offers.Offer{Items: placesEach, Has: said.Has, Check: said.Check, Runs: said.Runs, Type: said.Type, MaxStories: placesEach}
		}
	}
}

type station struct {
	client.SignIn
	id     int64
	leases []cloud.Lease
	ends   map[int64]time.Time
}

func (f *largeFactory) beats(ctx context.Context, m *station) error {
	b := host.Says()
	b.Version = "2.0.0"
	f.mu.Lock()
	offer := f.offer
	f.mu.Unlock()
	var err error
	if offer == nil {
		offer = &offers.Offer{}
	}
	if b.Offer, err = offers.Write(*offer); err != nil {
		return err
	}
	b.Holds = m.leases
	n, err := m.Beat(ctx, "large", b)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, h := range n.Hosts {
		if h.This {
			m.id = h.ID
		}
	}
	f.hears(m.id, n.Hosts)
	var leases []cloud.Lease
	for _, l := range n.Leases {
		if l.Host != m.id || l.Milliseconds <= 0 {
			continue
		}
		f.mu.Lock()
		if _, there := f.reached[l.Event]; !there {
			f.reached[l.Event] = now
		}
		f.mu.Unlock()
		g, known := f.givenAs(l.Event)
		if _, begun := m.ends[l.ID]; !begun && known {
			m.ends[l.ID] = now
			if strings.HasPrefix(g.step, "hold") {
				m.ends[l.ID] = now.Add(heldFor + time.Duration(l.Event%9-4)*5*time.Second)
			}
		}
		held := cloud.Lease{ID: l.ID, Result: l.Result}
		if end, begun := m.ends[l.ID]; begun && !now.Before(end) && held.Result == "" {
			text, err := json.Marshal(struct {
				Report engine.Report
				Now    *engine.Revision
			}{engine.Report{Verdict: engine.Passed, Reason: "it is so"}, &g.revision})
			if err != nil {
				return err
			}
			held.Result = string(text)
		}
		leases = append(leases, held)
	}
	m.leases = leases
	return nil
}

func (f *largeFactory) joins(i int) *station {
	f.t.Helper()
	var asked cloud.Device
	var got cloud.Credential
	f.post(cloud.DevicePath, cloud.Asked{Machine: fmt.Sprintf("far-%d", i+1)}, &asked)
	if _, done := cloudtest.Confirm(f.browser, f.server, asked.Word, "approve"); done.Status != http.StatusOK {
		f.t.Fatalf("the page answers %d", done.Status)
	}
	f.post(cloud.TokenPath, cloud.Redeem{Code: asked.Code}, &got)
	m := &station{SignIn: client.SignIn{Server: f.server, Hub: f.hub, Principal: got.Principal, Token: got.Token}, ends: map[int64]time.Time{}}
	_, err := m.Join(f.t.Context(), "large", f.first, "work")
	f.must(err)
	f.must(f.beats(f.t.Context(), m))
	return m
}

func (w *world) within(limit time.Duration, what string, done func() bool) {
	w.t.Helper()
	for end := time.Now().Add(limit); !done(); time.Sleep(time.Second) {
		if time.Now().After(end) {
			w.t.Fatalf("%s is not so after %s", what, limit)
		}
	}
}

func (w *world) servesThrough(line ...string) {
	w.t.Helper()
	w.serving = w.command("serve")
	if len(line) != 0 {
		at, err := exec.LookPath(line[0])
		w.must(err)
		w.serving.Path, w.serving.Args = at, slices.Concat(line, []string{w.program, "serve"})
	}
	var err error
	w.log, err = os.OpenFile(filepath.Join(w.stage, "serve.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	w.must(err)
	w.serving.Stderr = w.log
	w.must(w.serving.Start())
	w.t.Cleanup(func() {
		w.serving.Process.Signal(syscall.SIGTERM)
		late := time.AfterFunc(time.Minute, func() { w.serving.Process.Kill() })
		w.serving.Wait()
		late.Stop()
		w.log.Close()
		if w.t.Failed() {
			said, _ := os.ReadFile(w.log.Name())
			w.t.Logf("serve in %s said:\n%s", w.factory, said[max(0, len(said)-4000):])
		}
	})
}

func asSmall(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		t.Fatal(err)
	}
	speed := 0.0
	for _, said := range regexp.MustCompile(`(?m)^cpu MHz\s*: ([0-9.]+)$`).FindAllStringSubmatch(string(data), -1) {
		one, err := strconv.ParseFloat(said[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		speed = max(speed, one)
	}
	if most, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq"); err == nil {
		one, err := strconv.ParseFloat(strings.TrimSpace(string(most)), 64)
		if err != nil {
			t.Fatal(err)
		}
		speed = max(speed, one/1000)
	}
	if speed == 0 {
		t.Fatal("this machine lacks a speed of its processor in /proc/cpuinfo, so the lead cannot be held to 2.8 GHz")
	}
	name := regexp.MustCompile(`(?m)^model name\s*: (.+)$`).FindStringSubmatch(string(data))
	line := []string{"taskset", "-c", "0"}
	share := min(1, smallSpeed/speed)
	if share < 0.99 {
		line = append([]string{"systemd-run", "--user", "--scope", "--quiet", "-p", fmt.Sprintf("CPUQuota=%.0f%%", 100*share)}, line...)
	}
	if out, err := exec.Command(line[0], append(slices.Clone(line[1:]), "true")...).CombinedOutput(); err != nil {
		t.Fatalf("this machine cannot hold the lead to one thread of 2.8 GHz with %q: %v\n%s", line, err, out)
	}
	t.Logf("%d processors %s with %.0f MHz, and the lead has %.0f%% of one", runtime.NumCPU(), strings.Join(name[min(1, len(name)):], ""), speed, 100*share)
	return line
}

func (w *world) noted(id, step string) (at time.Time) {
	w.t.Helper()
	for line := range strings.Lines(w.read("noted-" + id)) {
		if said, time, _ := strings.Cut(strings.TrimSpace(line), " "); said == step {
			return secondsAt(w.t, time)
		}
	}
	return at
}

func secondsAt(t *testing.T, said string) time.Time {
	t.Helper()
	whole, part, _ := strings.Cut(said, ".")
	seconds, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	nanos, err := strconv.ParseInt(part, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return time.Unix(seconds, nanos)
}

func TestALeadOnASmallMachineHandsOutWorkWithinSecondsInALargeFactory(t *testing.T) {
	line := asSmall(t)
	f := newLargeFactory(t)
	f.worker.signsIn(f)
	f.worker.ok("join", "--as", "work", "--no-service")
	var err error
	f.store, err = host.OpenStore(f.path("runtime/ledger.db"))
	f.must(err)
	f.least = openLarge

	f.servesThrough(line...)
	f.worker.servesThrough()
	var s host.Status
	f.worker.json(&s, "status")
	this, known := thisHost(s.Joined)
	if !known {
		t.Fatal("the worker is no machine of the factory")
	}
	f.real = this.ID
	var all []*station
	for i := range farMachines {
		all = append(all, f.joins(i))
	}
	ctx, stop := context.WithCancel(t.Context())
	var running sync.WaitGroup
	t.Cleanup(func() {
		stop()
		running.Wait()
		f.store.Close()
	})
	again := func(often time.Duration, do func() error) {
		running.Go(func() {
			for ctx.Err() == nil {
				if err := do(); err != nil && ctx.Err() == nil {
					f.mu.Lock()
					f.fault = errors.Join(f.fault, err)
					f.mu.Unlock()
				}
				select {
				case <-ctx.Done():
				case <-time.After(often):
				}
			}
		})
	}
	again(time.Second/2, f.tails)
	for _, m := range all {
		again(time.Second, func() error { return f.beats(ctx, m) })
	}
	remote := filepath.Join(f.stage, "large.git")
	f.within(largeReady, "every machine has work, and the git remote has the commits of all that waits", func() bool {
		f.mu.Lock()
		at := map[string]bool{}
		for _, event := range f.open {
			at[f.given[event].worker] = true
		}
		f.mu.Unlock()
		return len(at) == farMachines+2 && strings.Count(f.git(remote, "for-each-ref", "refs/heads/satelle"), "\n") >= openLarge-restsLarge
	})

	f.mu.Lock()
	from := time.Now()
	f.least = openLarge
	f.mu.Unlock()
	time.Sleep(measuredFor)
	to := time.Now()
	f.mu.Lock()
	least := f.least
	f.mu.Unlock()
	time.Sleep(mostToFinish + time.Second)
	stop()
	running.Wait()
	f.must(f.tails())
	if f.fault != nil {
		t.Errorf("a machine far away was not answered: %v", f.fault)
	}

	events, moves := 0, 0
	for _, e := range f.events {
		if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil && !at.Before(from) && at.Before(to) {
			events++
			if e.Operation == engine.OpMoved {
				moves++
			}
		}
	}
	t.Logf("in %s: %d events, %d moves, and at least %d pieces of work that waited for a place", measuredFor, events, moves, least)
	if events < leastEvents || moves < leastMoves || least < waitLarge {
		t.Errorf("the factory did less than one of real size: %d events, %d moves and %d pieces of work that waited, and not %d, %d and %d", events, moves, least, leastEvents, leastMoves, waitLarge)
	}
	took := map[string][]time.Duration{}
	for event, g := range f.given {
		if g.started.Before(from) || !g.started.Before(to) {
			continue
		}
		h, _ := cloud.Recorded(g.worker)
		leads, works := h.ID == f.lead, h.ID == f.real
		reached := f.reached[event]
		if works {
			reached = f.worker.noted(g.id, g.step)
		}
		until := func(at time.Time) time.Duration { return cmp.Or(at, time.Now()).Sub(g.started) }
		switch {
		case works:
			took["until the script begins on the other machine with a satelle"] = append(took["until the script begins on the other machine with a satelle"], until(reached))
		case !leads:
			took["until a machine far away has it"] = append(took["until a machine far away has it"], until(reached))
		}
		if strings.HasPrefix(g.step, "say") && (leads || works) {
			what := "from started to finished on the lead"
			if works {
				what = "from started to finished on the other machine"
			}
			took[what] = append(took[what], until(g.finished))
		}
	}
	if len(took) != 4 {
		t.Errorf("only %q were measured", slices.Sorted(maps.Keys(took)))
	}
	for _, what := range slices.Sorted(maps.Keys(took)) {
		times, most := took[what], mostToReach
		if strings.HasPrefix(what, "from") {
			most = mostToFinish
		}
		slices.Sort(times)
		longest := times[len(times)-1]
		t.Logf("%s: %d times, %s at the median and %s at the longest", what, len(times), times[len(times)/2].Round(time.Millisecond), longest.Round(time.Millisecond))
		if longest > most {
			t.Errorf("%s: %s, and more than %s", what, longest, most)
		}
	}
}
