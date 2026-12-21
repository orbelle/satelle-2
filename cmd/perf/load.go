package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
)

const loadUsage = "usage: perf load (-hub URL -token-file PATH | -scratch) [-hosts N] [-sessions N] [-duration D] [-member M] [-workflow W] [-fly-app APP -fly-token-file PATH]"

type Mix struct {
	Work        time.Duration
	Renew       time.Duration
	Pushes      int
	Observe     time.Duration
	Batch       int
	Wait        int
	Sync        time.Duration
	DriverRenew time.Duration
}

var ProductionMix = Mix{
	Work:        4 * time.Minute,
	Renew:       factory.LeaseSeconds * time.Second / 3,
	Pushes:      4,
	Observe:     30 * time.Second,
	Batch:       8,
	Wait:        int(replica.PollWait / time.Second),
	Sync:        15 * time.Second,
	DriverRenew: factory.LeaseSeconds * time.Second / 3,
}

type LoadConfig struct {
	Hub        string
	Token      string
	Hosts      int
	Sessions   int
	Duration   time.Duration
	Member     string
	Workflow   string
	Mix        Mix
	CommandP95 time.Duration
	Fly        *FlyConfig
}

type routeStats struct {
	took   []time.Duration
	errors int
	status map[int]int
	first  string
}

type Recorder struct {
	mu     sync.Mutex
	routes map[string]*routeStats
}

func newRecorder() *Recorder { return &Recorder{routes: map[string]*routeStats{}} }

func (r *Recorder) note(route string, took time.Duration, status int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.routes[route]
	if s == nil {
		s = &routeStats{status: map[int]int{}}
		r.routes[route] = s
	}
	s.took = append(s.took, took)
	s.status[status]++
	if err != nil {
		s.errors++
		if s.first == "" {
			s.first = err.Error()
		}
	}
}

type RouteReport struct {
	Route   string
	Count   int
	P50     time.Duration
	P95     time.Duration
	Errors  int
	Status5 int
	First   string
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted))*p+0.999999) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

func (r *Recorder) Routes() []RouteReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []RouteReport
	for _, name := range sortedKeys(r.routes) {
		s := r.routes[name]
		took := slices.Clone(s.took)
		slices.Sort(took)
		rep := RouteReport{Route: name, Count: len(took), P50: percentile(took, 0.50), P95: percentile(took, 0.95), Errors: s.errors, First: s.first}
		for code, n := range s.status {
			if code >= 500 {
				rep.Status5 += n
			}
		}
		out = append(out, rep)
	}
	return out
}

type LoadResult struct {
	Config    LoadConfig
	Began     time.Time
	Ended     time.Time
	Elapsed   time.Duration
	Events    uint64
	PerHour   float64
	Routes    []RouteReport
	Stories   int64
	Presented int64
	CPU       *FlyCPU
	Failures  []string
}

type hubClient struct {
	base, token string
	http        *http.Client
	rec         *Recorder
}

type httpError struct {
	Status  int
	Message string
}

func (e *httpError) Error() string { return fmt.Sprintf("%d %s", e.Status, e.Message) }

func (c *hubClient) do(ctx context.Context, route, method, path string, body []byte, contentType string) (hub.Reply, error) {
	var rep hub.Reply
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return rep, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if method == "POST" {
		req.Header.Set(hub.IdempotencyKey, randomHex(16))
	}
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		c.rec.note(route, time.Since(start), 0, err)
		return rep, err
	}
	data, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	took := time.Since(start)
	if readErr != nil && ctx.Err() != nil {
		return rep, ctx.Err()
	}
	if readErr == nil && len(data) > 0 {
		readErr = json.Unmarshal(data, &rep)
	}
	switch {
	case resp.StatusCode/100 != 2:
		msg := rep.Error
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		err = &httpError{resp.StatusCode, msg}
	case readErr != nil:
		err = fmt.Errorf("reading the reply: %w", readErr)
	}
	c.rec.note(route, took, resp.StatusCode, err)
	return rep, err
}

func (c *hubClient) command(ctx context.Context, cmd hub.Command) (hub.Reply, error) {
	b, err := json.Marshal(cmd)
	if err != nil {
		return hub.Reply{}, err
	}
	return c.do(ctx, "POST /v1/command "+cmd.Op, "POST", "/v1/command", b, "application/json")
}

func (c *hubClient) putBlob(ctx context.Context, data []byte) (string, error) {
	sum := factory.BlobDigest(data)
	_, err := c.do(ctx, "PUT /v1/blobs", "PUT", "/v1/blobs/"+sum, data, "application/octet-stream")
	return sum, err
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

type loadRun struct {
	cfg       LoadConfig
	client    *hubClient
	principal string
	gates     []string
	backlog   chan string
	driver    atomic.Uint64
	stories   atomic.Int64
	presented atomic.Int64
}

func (l *loadRun) origin(host string, session string) factory.Origin {
	return factory.Origin{Host: host, Session: session}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (l *loadRun) longPoll(ctx context.Context, host string, after uint64) {
	for ctx.Err() == nil {
		rep, err := l.client.do(ctx, "GET /v1/events wait", "GET", fmt.Sprintf("/v1/events?after=%d&wait=%d&fold=%s", after, l.cfg.Mix.Wait, hub.FoldChanges), nil, "")
		if err != nil {
			if !sleep(ctx, time.Second) {
				return
			}
			continue
		}
		if len(rep.Events) > 0 {
			after = rep.Events[len(rep.Events)-1].Seq
		} else if rep.Head.Seq > after {
			after = rep.Head.Seq
		}
	}
}

func (l *loadRun) syncPass(ctx context.Context, after uint64) {
	for sleep(ctx, l.cfg.Mix.Sync) {
		rep, err := l.client.do(ctx, "GET /v1/events sync", "GET", fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", after, hub.FoldChanges), nil, "")
		if err == nil && rep.Head.Seq > after {
			after = rep.Head.Seq
		}
	}
}

func (l *loadRun) holdDriver(ctx context.Context, host string) {
	for ctx.Err() == nil {
		epoch := l.driver.Load()
		var rep hub.Reply
		var err error
		if epoch == 0 {
			rep, err = l.client.command(ctx, hub.Command{Op: factory.OpDriverClaim, Origin: l.origin(host, ""), Driver: &factory.DriverClaim{Host: host}})
		} else {
			rep, err = l.client.command(ctx, hub.Command{Op: factory.OpDriverRenew, Epoch: epoch, Origin: l.origin(host, ""), Driver: &factory.DriverClaim{Host: host}})
		}
		switch {
		case err == nil && rep.Result != nil && rep.Result.DriverLease != nil:
			l.driver.Store(rep.Result.DriverLease.Epoch)
		case err != nil:
			l.driver.Store(0)
		}
		if !sleep(ctx, l.cfg.Mix.DriverRenew) {
			return
		}
	}
}

type session struct {
	l       *loadRun
	host    string
	name    string
	id      string
	epoch   uint64
	held    bool
	base    string
	pushed  string
	origin  factory.Origin
	counter int
}

func (s *session) cmd(ctx context.Context, c hub.Command) (hub.Reply, error) {
	c.Origin = s.origin
	whole, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return s.l.client.command(whole, c)
}

func (s *session) run(ctx context.Context) {
	defer s.release()
	for ctx.Err() == nil {
		if err := s.story(ctx); err != nil && ctx.Err() == nil {
			s.release()
			if !sleep(ctx, 5*time.Second) {
				return
			}
		}
	}
}

func (s *session) release() {
	if !s.held {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := s.cmd(ctx, hub.Command{Op: factory.OpRelease, Item: s.id, Epoch: s.epoch}); err == nil {
		s.held = false
	}
}

func (s *session) story(ctx context.Context) error {
	m := s.l.cfg.Mix
	select {
	case s.id = <-s.l.backlog:
	case <-ctx.Done():
		return ctx.Err()
	}
	rep, err := s.cmd(ctx, hub.Command{Op: factory.OpClaim, Item: s.id, For: s.l.principal, Selection: fmt.Sprintf(`{"agent":%q}`, s.l.principal), DriverEpoch: s.l.driver.Load()})
	if err != nil {
		return err
	}
	if rep.Result == nil || rep.Result.Item == nil {
		return errors.New("claim returned no item")
	}
	s.epoch, s.held = rep.Result.Item.Epoch, true
	s.origin.Session = fmt.Sprintf("%s-%d", s.id, s.epoch)
	s.base, s.pushed = randomHex(20), ""
	if _, err := s.cmd(ctx, hub.Command{Op: factory.OpWorktree, Item: s.id, Epoch: s.epoch, Branch: "story/" + s.id, Revision: s.base}); err != nil {
		return err
	}
	start := time.Now()
	nextRenew, nextObserve := start.Add(m.Renew), start.Add(m.Observe)
	pushes := 0
	for ctx.Err() == nil {
		elapsed := time.Since(start)
		if elapsed >= m.Work && pushes >= m.Pushes {
			break
		}
		now := time.Now()
		if !now.Before(nextRenew) {
			if _, err := s.cmd(ctx, hub.Command{Op: factory.OpRenew, Item: s.id, Epoch: s.epoch}); err != nil {
				return err
			}
			nextRenew = now.Add(m.Renew)
		}
		if m.Batch > 0 && !now.Before(nextObserve) {
			if err := s.observe(ctx); err != nil {
				return err
			}
			nextObserve = now.Add(m.Observe)
		}
		if m.Pushes > 0 && pushes < m.Pushes && elapsed >= m.Work*time.Duration(pushes+1)/time.Duration(m.Pushes) {
			if err := s.push(ctx); err != nil {
				return err
			}
			pushes++
		}
		wait := min(time.Until(nextRenew), time.Until(nextObserve), time.Until(start.Add(m.Work)))
		if m.Pushes > 0 && pushes < m.Pushes {
			wait = min(wait, time.Until(start.Add(m.Work*time.Duration(pushes+1)/time.Duration(m.Pushes))))
		}
		if !sleep(ctx, max(wait, 10*time.Millisecond)) {
			return ctx.Err()
		}
	}
	if s.pushed == "" {
		if err := s.push(ctx); err != nil {
			return err
		}
	}
	rep, err = s.cmd(ctx, hub.Command{Op: factory.OpPresent, Item: s.id, Epoch: s.epoch, Revision: s.pushed})
	if err != nil {
		return err
	}
	s.held = false
	s.l.presented.Add(1)
	return s.gate(ctx, rep.Head.Seq)
}

func (s *session) push(ctx context.Context) error {
	to := randomHex(20)
	if _, err := s.cmd(ctx, hub.Command{Op: factory.OpPush, Item: s.id, Epoch: s.epoch, From: s.pushed, To: to}); err != nil {
		return err
	}
	if _, err := s.cmd(ctx, hub.Command{Op: factory.OpPushed, Item: s.id, Epoch: s.epoch, To: to}); err != nil {
		return err
	}
	s.pushed = to
	return nil
}

func (s *session) observe(ctx context.Context) error {
	batch := make([]factory.LateObservation, s.l.cfg.Mix.Batch)
	for i := range batch {
		s.counter++
		batch[i] = factory.LateObservation{Origin: s.origin, Observation: factory.Observation{
			ID: randomHex(16), Op: factory.OpHookRun, Item: s.id, LeaseItem: s.id, Epoch: s.epoch, At: time.Now().UTC(),
			Evidence: json.RawMessage(fmt.Sprintf(`{"hook":"PreToolUse","n":%d}`, s.counter)),
		}}
	}
	_, err := s.cmd(ctx, hub.Command{Op: hub.OpObserveBatch, Observations: batch})
	return err
}

func (s *session) gate(ctx context.Context, at uint64) error {
	rep, err := s.l.client.do(ctx, "GET /v1/items", "GET", fmt.Sprintf("%s%s?at=%d", hub.ItemsPath, s.id, at), nil, "")
	if err != nil {
		return err
	}
	it := rep.Item
	if it == nil || it.Git == nil || it.Git.Presented == nil {
		return fmt.Errorf("%s has no presentation to gate", s.id)
	}
	p := it.Git.Presented
	output, err := s.l.client.putBlob(ctx, []byte(fmt.Sprintf("ok\tload\t%s %s\n", s.id, p.Revision)))
	if err != nil {
		return err
	}
	pre := factory.Precondition{Hub: rep.Hub, Policy: p.Policy, Epoch: it.Epoch, Presented: p.Revision, Station: it.Station, Item: factory.PreconditionItemDigest(it)}
	st := s.l.gates
	results := make([]factory.CheckResult, len(st))
	for i, g := range st {
		results[i] = factory.CheckResult{Gate: g, Kind: "check", Result: "pass", Revision: p.Revision, Base: p.Base, Policy: p.Policy,
			GateDigest: output, Command: "true", Output: output, MS: 1000, Presented: p.Seq}
	}
	_, err = s.cmd(ctx, hub.Command{Op: hub.OpGateResults, Item: s.id, Epoch: it.Epoch, DriverEpoch: s.l.driver.Load(), Act: &hub.Act{Station: it.Station, Pre: &pre, Results: results}})
	return err
}

func (l *loadRun) raise(ctx context.Context, n int) error {
	l.backlog = make(chan string, n)
	origin := l.origin("load-orchestrator", "")
	run := randomHex(4)
	for i := range n {
		rep, err := l.client.command(ctx, hub.Command{Op: "story.new", Origin: origin, Story: &factory.StoryFile{
			Title: fmt.Sprintf("load run %s: story %d of %d", run, i+1, n), Member: l.cfg.Member, Workflow: l.cfg.Workflow,
		}})
		if err != nil {
			return fmt.Errorf("raising the load's stories: %w", err)
		}
		if rep.Result == nil || rep.Result.ID == "" {
			return errors.New("raising the load's stories: story.new named no story")
		}
		if _, err := l.client.command(ctx, hub.Command{Op: factory.OpStoryConfirm, Item: rep.Result.ID, Origin: origin}); err != nil {
			return fmt.Errorf("confirming %s: %w", rep.Result.ID, err)
		}
		l.stories.Add(1)
		l.backlog <- rep.Result.ID
	}
	return nil
}

func RunLoad(ctx context.Context, cfg LoadConfig, out io.Writer) (LoadResult, error) {
	res := LoadResult{Config: cfg}
	rec := newRecorder()
	client := &hubClient{base: strings.TrimRight(cfg.Hub, "/"), token: cfg.Token, rec: newRecorder(),
		http: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4 * cfg.Hosts * (cfg.Sessions + 2)}}}
	l := &loadRun{cfg: cfg, client: client}
	who, err := client.do(ctx, "GET /v1/whoami", "GET", "/v1/whoami", nil, "")
	if err != nil {
		return res, fmt.Errorf("the hub at %s: %w", cfg.Hub, err)
	}
	l.principal = who.Principal
	first, err := client.do(ctx, "GET /v1/snapshot", "GET", "/v1/snapshot", nil, "")
	if err != nil {
		return res, err
	}
	if first.State == nil || first.State.Policy == nil {
		return res, errors.New("the hub has no applied policy, so it has no workflow to load")
	}
	flow, ok := first.State.Policy.Workflows[cfg.Workflow]
	if !ok {
		return res, fmt.Errorf("the hub's policy declares no workflow %q", cfg.Workflow)
	}
	start := flow.Stations[flow.Start]
	if !start.Worktree {
		return res, fmt.Errorf("workflow %s starts at %s, which has no worktree, so its sessions cannot claim, push and present", cfg.Workflow, flow.Start)
	}
	l.gates = start.Gates
	if err := l.raise(ctx, cfg.Hosts*cfg.Sessions*(int(cfg.Duration/max(cfg.Mix.Work, time.Second))+1)); err != nil {
		return res, err
	}
	setup, err := client.do(ctx, "GET /v1/events", "GET", fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", first.Head.Seq, hub.FoldChanges), nil, "")
	if err != nil {
		return res, err
	}
	from := setup.Head.Seq
	fmt.Fprintf(out, "load: %d host(s) x %d session(s) for %s against %s as %s, from event %d\n", cfg.Hosts, cfg.Sessions, cfg.Duration, cfg.Hub, l.principal, from)
	client.rec = rec
	runCtx, cancel := context.WithTimeout(ctx, cfg.Duration)
	defer cancel()
	res.Began = time.Now()
	var wg sync.WaitGroup
	for h := range cfg.Hosts {
		host := fmt.Sprintf("load-host-%d", h+1)
		wg.Go(func() { l.longPoll(runCtx, host, from) })
		if cfg.Mix.Sync > 0 {
			wg.Go(func() { l.syncPass(runCtx, from) })
		}
		if h == 0 {
			wg.Go(func() { l.holdDriver(runCtx, host) })
		}
		for n := range cfg.Sessions {
			s := &session{l: l, host: host, name: fmt.Sprintf("%s/s%d", host, n+1), origin: l.origin(host, "")}
			wg.Go(func() { s.run(runCtx) })
		}
	}
	wg.Wait()
	res.Ended = time.Now()
	res.Elapsed = res.Ended.Sub(res.Began)
	client.rec = newRecorder()
	last, err := client.do(ctx, "GET /v1/events", "GET", fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", from, hub.FoldChanges), nil, "")
	if err != nil {
		return res, err
	}
	res.Events = last.Head.Seq - from
	res.PerHour = float64(res.Events) / res.Elapsed.Hours()
	res.Routes = rec.Routes()
	res.Stories, res.Presented = l.stories.Load(), l.presented.Load()
	return res, nil
}

func (r *LoadResult) judge() {
	for _, rt := range r.Routes {
		if rt.Status5 > 0 {
			r.Failures = append(r.Failures, fmt.Sprintf("5xx: %s answered %d request(s) with a server error (first: %s)", rt.Route, rt.Status5, rt.First))
		}
		if n := rt.Errors - rt.Status5; n > 0 {
			r.Failures = append(r.Failures, fmt.Sprintf("failed requests: %s failed %d request(s) (first: %s)", rt.Route, n, rt.First))
		}
		if strings.HasPrefix(rt.Route, "POST /v1/command") && rt.P95 > r.Config.CommandP95 {
			r.Failures = append(r.Failures, fmt.Sprintf("p95: %s took %s at p95, over %s", rt.Route, rt.P95.Round(time.Millisecond), r.Config.CommandP95))
		}
	}
	if c := r.CPU; c != nil && c.Utilisation > c.Baseline {
		r.Failures = append(r.Failures, fmt.Sprintf("cpu: %s used %.1f%% of its CPU on average, over its baseline of %.1f%%", c.App, 100*c.Utilisation, 100*c.Baseline))
	}
}

func (r *LoadResult) Write(w io.Writer) {
	fmt.Fprintf(w, "load: %d event(s) in %s: %.0f events/h; %d stories raised, %d presented\n", r.Events, r.Elapsed.Round(time.Second), r.PerHour, r.Stories, r.Presented)
	fmt.Fprintf(w, "load: %-40s %7s %9s %9s %7s %5s\n", "route", "count", "p50", "p95", "errors", "5xx")
	for _, rt := range r.Routes {
		fmt.Fprintf(w, "load: %-40s %7d %9s %9s %7d %5d\n", rt.Route, rt.Count, rt.P50.Round(time.Millisecond), rt.P95.Round(time.Millisecond), rt.Errors, rt.Status5)
	}
	if c := r.CPU; c != nil {
		fmt.Fprintf(w, "load: cpu of %s: mean utilisation %.1f%% (baseline %.1f%%), steal %.1f%%, quota balance %s\n", c.App, 100*c.Utilisation, 100*c.Baseline, 100*c.Steal, c.BalanceText())
	}
	if len(r.Failures) == 0 {
		fmt.Fprintln(w, "load: pass")
		return
	}
	for _, f := range r.Failures {
		fmt.Fprintln(w, "load: FAIL "+f)
	}
}

func LoadMain(ctx context.Context, args []string, out io.Writer) int {
	fl := flag.NewFlagSet("perf load", flag.ContinueOnError)
	fl.SetOutput(out)
	cfg := LoadConfig{Mix: ProductionMix}
	tokenFile := fl.String("token-file", "", "a file holding the hub token of a principal with roles driver and the start station's role")
	scratch := fl.Bool("scratch", false, "serve a scratch hub in this process at the code this binary was built from, and load it")
	fl.StringVar(&cfg.Hub, "hub", "", "the hub's URL")
	fl.IntVar(&cfg.Hosts, "hosts", 2, "synthetic hosts")
	fl.IntVar(&cfg.Sessions, "sessions", 3, "sessions per host (the factory's max_parallel)")
	fl.DurationVar(&cfg.Duration, "duration", 10*time.Minute, "how long to drive the hub")
	fl.StringVar(&cfg.Member, "member", scratchMember, "the member the synthetic stories name")
	fl.StringVar(&cfg.Workflow, "workflow", scratchWorkflow, "the workflow the synthetic stories run; its start station must have a worktree")
	fl.DurationVar(&cfg.CommandP95, "command-p95", 2*time.Second, "the most a command's p95 may take")
	fl.DurationVar(&cfg.Mix.Work, "work", cfg.Mix.Work, "a session's time between claim and present")
	fl.DurationVar(&cfg.Mix.Renew, "renew", cfg.Mix.Renew, "how often a session renews its lease")
	fl.IntVar(&cfg.Mix.Pushes, "pushes", cfg.Mix.Pushes, "pushes per session before it presents")
	fl.DurationVar(&cfg.Mix.Observe, "observe", cfg.Mix.Observe, "how often a session sends a batch of hook observations")
	fl.IntVar(&cfg.Mix.Batch, "batch", cfg.Mix.Batch, "hook observations per batch")
	fl.IntVar(&cfg.Mix.Wait, "wait", cfg.Mix.Wait, "the long poll's wait in seconds")
	fl.DurationVar(&cfg.Mix.Sync, "sync", cfg.Mix.Sync, "how often each host runs a sync pass (no wait)")
	fl.DurationVar(&cfg.Mix.DriverRenew, "driver-renew", cfg.Mix.DriverRenew, "how often the first host renews its driver lease")
	fly := FlyConfig{}
	flyTokenFile := fl.String("fly-token-file", "", "a file holding a Fly token that reads the app's metrics")
	fl.StringVar(&fly.App, "fly-app", "", "the Fly app serving the hub; its CPU is read for the run")
	fl.StringVar(&fly.Org, "fly-org", "personal", "the Fly organisation of the app")
	fl.StringVar(&fly.Endpoint, "fly-metrics", FlyMetricsURL, "Fly's Prometheus endpoint; {org} is replaced by -fly-org")
	fl.Float64Var(&fly.Baseline, "baseline", SharedCPUBaseline, "the machine's CPU baseline as a fraction of its CPUs (shared-cpu-1x: 0.0625)")
	fl.DurationVar(&fly.Settle, "fly-settle", 30*time.Second, "how long to wait after the run for Fly's metrics to catch up")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 || cfg.Hosts < 1 || cfg.Sessions < 1 || cfg.Duration <= 0 || (*scratch == (cfg.Hub != "")) {
		fmt.Fprintln(out, loadUsage)
		return 2
	}
	if *scratch {
		dir, err := os.MkdirTemp("", "satelle-load-")
		if err != nil {
			fmt.Fprintf(out, "load: %v\n", err)
			return 2
		}
		defer os.RemoveAll(dir)
		h, err := startScratchHub(dir)
		if err != nil {
			fmt.Fprintf(out, "load: starting a scratch hub: %v\n", err)
			return 2
		}
		defer h.Close()
		cfg.Hub, cfg.Token, cfg.Member, cfg.Workflow = h.URL, h.Token, scratchMember, scratchWorkflow
	} else {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			fmt.Fprintf(out, "load: reading the hub token: %v\n", err)
			return 2
		}
		cfg.Token = strings.TrimSpace(string(b))
	}
	if fly.App != "" {
		b, err := os.ReadFile(*flyTokenFile)
		if err != nil {
			fmt.Fprintf(out, "load: reading the Fly metrics token: %v\n", err)
			return 2
		}
		fly.Token = strings.TrimSpace(string(b))
		cfg.Fly = &fly
	}
	res, err := LoadAndJudge(ctx, cfg, out)
	if err != nil {
		fmt.Fprintf(out, "load: %v\n", err)
		return 2
	}
	res.Write(out)
	if len(res.Failures) > 0 {
		return 1
	}
	return 0
}

func LoadAndJudge(ctx context.Context, cfg LoadConfig, out io.Writer) (LoadResult, error) {
	res, err := RunLoad(ctx, cfg, out)
	if err != nil {
		return res, err
	}
	if cfg.Fly != nil {
		if !sleep(ctx, cfg.Fly.Settle) {
			return res, ctx.Err()
		}
		cpu, err := cfg.Fly.Read(ctx, res.Began, res.Ended)
		if err != nil {
			return res, fmt.Errorf("reading %s's CPU from Fly's metrics: %w", cfg.Fly.App, err)
		}
		res.CPU = &cpu
	}
	res.judge()
	return res, nil
}
