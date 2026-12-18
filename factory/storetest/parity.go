package storetest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	revA = "1111111111111111111111111111111111111111"
	revB = "2222222222222222222222222222222222222222"
	revC = "3333333333333333333333333333333333333333"
	revD = "4444444444444444444444444444444444444444"
)

func process(members map[string]kernel.Member, flows ...kernel.Flow) kernel.Process {
	p := kernel.Process{Workflows: map[string]kernel.Flow{}}
	p.Members = members
	for _, f := range flows {
		p.Workflows[f.Name] = f
	}
	return p
}

func policy(p kernel.Process, rev string) factory.PolicySource {
	return func(kernel.Authority, string) (kernel.Process, string, error) { return p, rev, nil }
}

// entropy is a deterministic byte stream: SHA-256 of a counter.
type entropy struct {
	n   uint64
	buf []byte
}

func (e *entropy) Read(p []byte) (int, error) {
	for i := range p {
		if len(e.buf) == 0 {
			sum := sha256.Sum256(fmt.Appendf(nil, "storetest-%d", e.n))
			e.n++
			e.buf = sum[:]
		}
		p[i], e.buf = e.buf[0], e.buf[1:]
	}
	return len(p), nil
}

// side is one store under the parity run.
type side struct {
	name  string
	store factory.LedgerStore
	cache *factory.CachedLedger
	f     *factory.Factory
}

// run applies each command to every side and compares the sides after it.
type run struct {
	t     *testing.T
	sides []*side
	now   time.Time
}

func newRun(t *testing.T, a, b Harness) *run {
	t.Helper()
	r := &run{t: t, now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	for i, h := range []Harness{a, b} {
		store := h.New(t)
		sd := &side{name: h.Name, store: store}
		if h.Cached {
			sd.cache = factory.NewCachedLedger(store)
			store = sd.cache
		}
		if i == 0 {
			if _, err := factory.InitOwnedIn(sd.store, "app", Owner); err != nil {
				t.Fatal(err)
			}
		} else {
			// The second store starts from the first's genesis, so both
			// carry one hub ID.
			first := r.sides[0].store
			_, sealed, err := first.LoadHead()
			if err != nil {
				t.Fatal(err)
			}
			events, err := first.ReadEvents(0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := sd.store.Commit(factory.Head{}, events, sealed); err != nil {
				t.Fatal(err)
			}
		}
		sd.f = &factory.Factory{Store: store, Dir: t.TempDir(), Origin: factory.Origin{Host: "parity", Session: "s1"},
			Clock: r.clock, EventClock: r.clock, Entropy: &entropy{}}
		r.sides = append(r.sides, sd)
	}
	r.compare("genesis")
	return r
}

func (r *run) clock() time.Time { return r.now }

// manifestMatches reports whether s's manifest is exactly its items'.
func manifestMatches(s *factory.State) bool {
	want := factory.ManifestOf(s.Items)
	if len(s.Manifest) != len(want) {
		return false
	}
	for id, d := range want {
		if s.Manifest[id] != d {
			return false
		}
	}
	return true
}

// compare checks that every side holds the same head, byte-identical
// sealed state and the same chain.
func (r *run) compare(step string) {
	r.t.Helper()
	var head factory.Head
	var state []byte
	var chain []byte
	for i, sd := range r.sides {
		h, s, err := sd.store.LoadHead()
		if err != nil {
			r.t.Fatalf("%s: %s: %v", step, sd.name, err)
		}
		b, err := json.Marshal(s)
		if err != nil {
			r.t.Fatal(err)
		}
		events, err := sd.store.ReadEvents(0, 0)
		if err != nil {
			r.t.Fatalf("%s: %s: %v", step, sd.name, err)
		}
		c, err := json.Marshal(events)
		if err != nil {
			r.t.Fatal(err)
		}
		// Seal 2 and the manifest (SPEC 7.1 decision 4), byte-identical
		// across the sides with the rest of the sealed state below.
		if s.Seal != factory.SealVersion || !manifestMatches(s) {
			r.t.Fatalf("%s: %s: seal %d, manifest %v for %d items", step, sd.name, s.Seal, s.Manifest, len(s.Items))
		}
		if i == 0 {
			head, state, chain = h, b, c
			continue
		}
		if h != head {
			r.t.Fatalf("%s: head %+v on %s, %+v on %s", step, head, r.sides[0].name, h, sd.name)
		}
		if !bytes.Equal(b, state) {
			r.t.Fatalf("%s: sealed states differ:\n%s: %s\n%s: %s", step, r.sides[0].name, state, sd.name, b)
		}
		if !bytes.Equal(c, chain) {
			r.t.Fatalf("%s: chains differ between %s and %s", step, r.sides[0].name, sd.name)
		}
	}
	var log []byte
	for i, sd := range r.sides {
		lines, err := factory.ScanAll(factory.ObservationLogOf(sd.store), factory.ObsMatch{})
		if err != nil {
			r.t.Fatalf("%s: %s: %v", step, sd.name, err)
		}
		var b []byte
		for _, o := range lines {
			raw, err := o.Canonical()
			if err != nil {
				r.t.Fatal(err)
			}
			b = append(append(b, raw...), '\n')
		}
		if i == 0 {
			log = b
			continue
		}
		if !bytes.Equal(b, log) {
			r.t.Fatalf("%s: observation logs differ:\n%s:\n%s\n%s:\n%s", step, r.sides[0].name, log, sd.name, b)
		}
	}
}

func (r *run) lines() []factory.ObsLine {
	r.t.Helper()
	lines, err := factory.ScanAll(factory.ObservationLogOf(r.sides[0].store), factory.ObsMatch{})
	if err != nil {
		r.t.Fatal(err)
	}
	return lines
}

// do runs one command on every side, its cache dropped first so that the
// command runs on a State rebuilt from the store, and requires the same
// outcome everywhere. want says whether the command must succeed.
func do[T any](r *run, step string, want bool, cmd func(f *factory.Factory) (T, error)) T {
	r.t.Helper()
	var first T
	var firstErr error
	for i, sd := range r.sides {
		if sd.cache != nil {
			sd.cache.Drop()
		}
		out, err := cmd(sd.f)
		if want != (err == nil) {
			r.t.Fatalf("%s on %s: %v", step, sd.name, err)
		}
		if i == 0 {
			first, firstErr = out, err
			continue
		}
		if fmt.Sprint(err) != fmt.Sprint(firstErr) {
			r.t.Fatalf("%s: %s answered %v, %s answered %v", step, r.sides[0].name, firstErr, sd.name, err)
		}
		a, _ := json.Marshal(first)
		b, _ := json.Marshal(out)
		if !bytes.Equal(a, b) {
			r.t.Fatalf("%s: %s returned %s, %s returned %s", step, r.sides[0].name, a, sd.name, b)
		}
	}
	r.compare(step)
	return first
}

func ok(r *run, step string, cmd func(f *factory.Factory) error) {
	r.t.Helper()
	do(r, step, true, func(f *factory.Factory) (struct{}, error) { return struct{}{}, cmd(f) })
}

func refused(r *run, step string, cmd func(f *factory.Factory) error) {
	r.t.Helper()
	do(r, step, false, func(f *factory.Factory) (struct{}, error) { return struct{}{}, cmd(f) })
}

func (r *run) state() *factory.State {
	r.t.Helper()
	s, err := r.sides[0].f.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (r *run) grant(name string, roles ...string) {
	r.t.Helper()
	ok(r, "principal.add "+name, func(f *factory.Factory) error {
		return f.AddPrincipal("bob", name, kernel.Principal{Roles: roles})
	})
}

func (r *run) apply(p kernel.Process, rev string) {
	r.t.Helper()
	ok(r, "policy.apply "+rev[:4], func(f *factory.Factory) error {
		_, err := f.ApplyPolicy("bob", "", policy(p, rev))
		return err
	})
}

func (r *run) story(title string, st factory.StoryFile) string {
	r.t.Helper()
	st.Title = title
	res := do(r, "story.new "+title, true, func(f *factory.Factory) (factory.Result, error) { return f.NewStory("bob", st) })
	do(r, "story.confirm "+title, true, func(f *factory.Factory) (factory.Result, error) { return f.ConfirmStory("bob", res.ID) })
	return res.ID
}

// present works story id at a worktree station to a presentation of rev on
// base, claimed by actor.
func (r *run) present(actor, id, base, rev string) uint64 {
	r.t.Helper()
	it := do(r, "claim "+id, true, func(f *factory.Factory) (*factory.Item, error) {
		return f.Claim(actor, factory.Claim{Item: id})
	})
	n := it.Lease.Epoch
	ok(r, "worktree", func(f *factory.Factory) error { return f.RecordWorktree(actor, id, n, "story/"+id, base) })
	ok(r, "push", func(f *factory.Factory) error { return f.Push(actor, id, n, "", rev) })
	ok(r, "pushed", func(f *factory.Factory) error { return f.PushConfirmed(actor, id, n, rev) })
	ok(r, "present", func(f *factory.Factory) error { _, err := f.Present(actor, id, n, rev); return err })
	ok(r, "advance", func(f *factory.Factory) error {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		return f.AdvanceUngated(s, id)
	})
	return n
}

// Parity runs one command sequence against a's and b's stores and requires
// byte-identical sealed states after every command (story 17 AC5). The
// sequence reaches every kernel reader of history inside a transaction,
// each on a State rebuilt from the store: Position.Check, ReviewPresentation
// and verdictEvent, lapses, countSignature and citeFaults, RecordLate and
// RecordOrphan, landedRevision and Arrived.
func Parity(t *testing.T, a, b Harness) {
	// A /v1 command carrying a base (Position.Check), satelle land and the
	// apply from the station (landedRevision).
	t.Run("base, land and apply from the station", func(t *testing.T) {
		r := newRun(t, a, b)
		storyFlow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
			Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
		ship := kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "land",
			Stations: map[string]kernel.Station{
				"land":  {Command: "land", Next: "apply"},
				"apply": {Action: "apply", Next: "done"},
				"done":  {Terminal: true}}}
		landed := func(ship kernel.Flow) kernel.Process {
			return process(map[string]kernel.Member{"self": {Commands: map[string]string{"land": "true"}}}, storyFlow, ship)
		}
		r.apply(landed(ship), revA)
		base := hub.At(r.state())
		command := func(base hub.Position, title string) func(f *factory.Factory) error {
			return func(f *factory.Factory) error {
				c := hub.Command{Op: "story.new", Base: &base, Origin: f.Origin,
					Story: &factory.StoryFile{Title: title, Workflow: "substrate"}}
				g := *f
				g.Guard = func(s *factory.State) error { return c.Base.Check(s) }
				_, err := c.Apply(g, "bob")
				return err
			}
		}
		ok(r, "story.new on a base", command(base, "process change"))
		diverged := base
		diverged.Head.Hash = "sha256:" + strings.Repeat("0", 64)
		refused(r, "story.new on a diverged base", command(diverged, "diverged"))
		beyond := hub.At(r.state())
		beyond.Head.Seq += 5
		refused(r, "story.new on a base beyond the head", command(beyond, "beyond"))
		var id string
		for sid, it := range r.state().Items {
			if it.Fields["title"] == "process change" {
				id = sid
			}
		}
		ok(r, "story.confirm process change", func(f *factory.Factory) error { _, err := f.ConfirmStory("bob", id); return err })
		ship.Version = 2
		ok(r, "satelle land", func(f *factory.Factory) error { return f.RecordLanding("bob", id, 0, revC) })
		ok(r, "policy apply from the station", func(f *factory.Factory) error {
			rep, err := f.ApplyFromStation("bob", id, 0, "", policy(landed(ship), revC))
			if err == nil && (rep.Via != id || rep.Revision != revC) {
				err = fmt.Errorf("applied %+v", rep)
			}
			return err
		})
		if s := r.state(); s.Policy.Revision != revC || !s.Items[id].Done {
			t.Fatalf("after the apply: policy %s, item %+v", s.Policy.Revision, s.Items[id])
		}
	})

	// A review that passes while a sibling gate waits, then its vote reused
	// on the retry (ReviewPresentation, verdictEvent).
	t.Run("review and a reused verdict", func(t *testing.T) {
		r := newRun(t, a, b)
		r.grant("claude", "developer")
		r.grant("gemini", "reviewer")
		r.grant("codex", "reviewer")
		flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{
				"code":     {Role: "developer", Task: "code", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "approval"},
				"approval": {Gates: []string{"review", "approve"}, Failure: "code", Rounds: 3, Next: "approved"},
				"approved": {Wait: "candidate", Next: "done"},
				"done":     {Terminal: true}}}
		p := process(map[string]kernel.Member{"self": {}}, flow)
		p.Gates = map[string]kernel.Gate{"review": {Kind: "approval", Role: "reviewer"}, "approve": {Kind: "approval", Role: "reviewer"}}
		r.apply(p, revA)
		id := r.story("reviewed", factory.StoryFile{})
		r.present("claude", id, revA, revB)
		pres, found := r.state().ReviewPresentation(id)
		if !found {
			t.Fatal("no presentation to review")
		}
		sum := factory.BlobDigest([]byte("APPROVED"))
		vote := func(gate, agent, session, result string, reused bool) factory.CheckResult {
			return factory.CheckResult{Gate: gate, Kind: "approval", Mode: kernel.Enforce, Result: result,
				Revision: revB, Base: revA, Policy: revA, GateDigest: sum, Output: sum, Presented: pres.Seq,
				Reviews: []factory.ReviewAttempt{{Agent: agent, Family: "f-" + agent, Session: session,
					Prompt: sum, Context: sum, Output: sum, Result: result, Reused: reused}}}
		}
		review := func(results ...factory.CheckResult) func(f *factory.Factory) error {
			return func(f *factory.Factory) error {
				s, err := f.Snapshot()
				if err != nil {
					return err
				}
				return f.RecordReviews(s, id, results)
			}
		}
		wait := vote("approve", "codex", "s2", "wait", false)
		wait.Cause = "codex cooling down"
		ok(r, "review passes, approve waits", review(vote("review", "gemini", "s1", "pass", false), wait))
		ok(r, "review reused, approve passes", review(vote("review", "gemini", "s1", "pass", true), vote("approve", "codex", "s3", "pass", false)))
		s := r.state()
		verdicts := 0
		for _, e := range s.Events {
			if e.Subject == id && e.Operation == factory.OpGateResult && strings.Contains(e.Evidence, `"gate":"review"`) {
				verdicts++
			}
		}
		if it := s.Items[id]; it.Station != "approved" || verdicts != 1 {
			t.Fatalf("after the reviews: at %s, %d review verdicts", it.Station, verdicts)
		}
	})

	// Two lapses to abandonment (lapses).
	t.Run("two lapses to abandonment", func(t *testing.T) {
		r := newRun(t, a, b)
		r.grant("claude", "developer")
		flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "fix",
			Stations: map[string]kernel.Station{
				"fix":  {Role: "developer", Task: "code", Worktree: true, Next: "done"},
				"done": {Terminal: true}}}
		p := process(map[string]kernel.Member{"self": {}}, flow)
		p.Name = "demo"
		r.apply(p, revA)
		id := r.story("lapsing", factory.StoryFile{})
		ok(r, "claim", func(f *factory.Factory) error {
			_, err := f.Claim("claude", factory.Claim{Item: id, Selection: `{"chosen":"claude"}`})
			return err
		})
		r.now = r.now.Add(factory.LeaseSeconds*time.Second + time.Second)
		held := do(r, "first lapse", true, func(f *factory.Factory) (bool, error) {
			return f.Lapse(id, 1, factory.LapseExpired, 1, map[string]any{"until": 1})
		})
		ok(r, "claim again", func(f *factory.Factory) error { _, err := f.Claim("claude", factory.Claim{Item: id}); return err })
		ok(r, "launch", func(f *factory.Factory) error {
			return f.RecordLaunch(id, 2, factory.Run{Session: id + "-2"}, map[string]string{"agent": "claude"})
		})
		held2 := do(r, "second lapse", true, func(f *factory.Factory) (bool, error) {
			return f.Lapse(id, 2, factory.LapseEnded, 1, nil)
		})
		s := r.state()
		if held || !held2 || s.Items[id].Hold == nil || s.Items[id].Hold.Obligation != "abandoned" || !strings.Contains(s.Items[id].Hold.Evidence, `"lapses":2`) {
			t.Fatalf("lapses: held %v then %v, hold %+v", held, held2, s.Items[id].Hold)
		}
	})

	// Repeat faults opening a correction (countSignature, citeFaults).
	t.Run("repeat faults open a correction", func(t *testing.T) {
		r := newRun(t, a, b)
		delivery := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
			Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
		correction := kernel.Flow{Name: "correction", Kind: "story", Prefix: "sto", Version: 1, Start: "propose",
			Stations: map[string]kernel.Station{"propose": {Next: "done"}, "done": {Terminal: true}}}
		p := process(map[string]kernel.Member{"self": {DefaultWorkflow: "delivery"}}, delivery, correction)
		p.Jidoka.Repeat, p.Jidoka.Window, p.Jidoka.Correction = 2, "14d", "correction"
		r.apply(p, revA)
		first, second := r.story("first", factory.StoryFile{}), r.story("second", factory.StoryFile{})
		fault := factory.FaultReport{Gate: "unit", Findings: []string{"TestHolder"}, Cause: "rounds", Evidence: "log"}
		record := func(id string) func(f *factory.Factory) (string, error) {
			return func(f *factory.Factory) (string, error) { return f.RecordFault("bob", id, fault) }
		}
		if opened := do(r, "first fault", true, record(first)); opened != "" {
			t.Fatalf("one fault opened %s", opened)
		}
		r.now = r.now.Add(time.Hour)
		opened := do(r, "second fault", true, record(second))
		corr := r.state().Items[opened]
		if opened == "" || corr == nil || !strings.Contains(corr.Fields["evidence"], first) || !strings.Contains(corr.Fields["evidence"], second) {
			t.Fatalf("the repeat fault opened %q: %+v", opened, corr)
		}
		if again := do(r, "third fault", true, record(first)); again != "" {
			t.Fatalf("an open correction was opened again: %s", again)
		}
	})

	// A late observation and an orphan (RecordLate, RecordOrphan), each
	// deduplicated against the chain on a retry.
	t.Run("late observation and orphan", func(t *testing.T) {
		r := newRun(t, a, b)
		r.grant("claude", "developer")
		flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
		r.apply(process(map[string]kernel.Member{"self": {}}, flow), revA)
		id := r.story("observed", factory.StoryFile{})
		ok(r, "claim", func(f *factory.Factory) error { _, err := f.Claim("claude", factory.Claim{Item: id}); return err })
		o := factory.Observation{ID: "obs-1", Op: factory.OpWouldRefuse, Item: id, Epoch: 1, At: r.now, Evidence: json.RawMessage(`{"tool":"Bash"}`)}
		ok(r, "late observation", func(f *factory.Factory) error { return f.RecordLate("claude", o) })
		ok(r, "late observation retried", func(f *factory.Factory) error { return f.RecordLate("claude", o) })
		r.now = r.now.Add(factory.LeaseSeconds*time.Second + time.Second)
		ok(r, "orphan", func(f *factory.Factory) error { return f.RecordOrphan("claude", id, 1, revD, "story/"+id) })
		ok(r, "orphan retried", func(f *factory.Factory) error { return f.RecordOrphan("claude", id, 1, revD, "story/"+id) })
		late, orphans := 0, 0
		for _, e := range r.state().Events {
			switch e.Operation {
			case factory.OpWouldRefuse:
				late++
			case "lease.orphan":
				orphans++
			}
		}
		if late != 1 || orphans != 1 {
			t.Fatalf("%d late observations, %d orphans, want one each", late, orphans)
		}
	})

	t.Run("hook observations, their anchors and a late refused under a lease", func(t *testing.T) {
		r := newRun(t, a, b)
		r.grant("claude", "developer")
		flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
		r.apply(process(map[string]kernel.Member{"self": {}}, flow), revA)
		id := r.story("observed", factory.StoryFile{})
		ok(r, "claim", func(f *factory.Factory) error { _, err := f.Claim("claude", factory.Claim{Item: id}); return err })
		observe := func(op, subject string, once, want bool) {
			t.Helper()
			wrote := do(r, "observe "+op, true, func(f *factory.Factory) (bool, error) {
				return f.Observe(op, subject, map[string]any{"harness": "claude", "rule": "protected-path", "epoch": 1}, once)
			})
			if wrote != want {
				t.Fatalf("observe %s wrote %v", op, wrote)
			}
		}
		observe(factory.OpWouldRefuse, id, false, true)
		observe(factory.OpHookRun, id, false, true)
		observe(factory.OpSessionSeen, "s1", true, true)
		observe(factory.OpSessionSeen, "s1", true, false)
		late := func(o factory.Observation) {
			t.Helper()
			ok(r, "late "+o.Op, func(f *factory.Factory) error { return f.RecordLate("claude", o) })
		}
		late(factory.Observation{ID: "obs-trip", Op: factory.OpTripwire, Item: id, LeaseItem: id, Epoch: 1, At: r.now,
			Evidence: json.RawMessage(`{"harness":"claude","path":"x"}`)})
		late(factory.Observation{ID: "obs-refused", Op: factory.OpRefused, Item: "remote-1", LeaseItem: id, Epoch: 1, At: r.now,
			Evidence: json.RawMessage(`{"harness":"claude","rule":"outside-scope"}`)})
		r.now = r.now.Add(16 * time.Minute)
		r.story("anchors the log", factory.StoryFile{})
		lines := r.lines()
		if len(lines) != 4 {
			t.Fatalf("%d log lines, want 4", len(lines))
		}
		ok(r, "classify by observation ID", func(f *factory.Factory) error { return f.ClassifyObservation("bob", lines[0].ID, "tp") })
		s := r.state()
		var anchor factory.Anchor
		refused := 0
		for _, e := range s.Events {
			switch e.Operation {
			case factory.OpObserveAnchor:
				if err := json.Unmarshal([]byte(e.Evidence), &anchor); err != nil {
					t.Fatal(err)
				}
			case factory.OpRefused:
				if e.Subject == id && strings.Contains(e.Evidence, `"late":true`) {
					refused++
				}
			}
		}
		if anchor.Line != 4 || anchor.Hash != lines[3].Hash || anchor.Totals[factory.OpSessionSeen] != 1 || anchor.Totals[factory.OpTripwire] != 1 {
			t.Fatalf("anchor: %+v", anchor)
		}
		if refused != 1 {
			t.Fatalf("%d late refused on %s in the chain, want 1", refused, id)
		}
	})

	// A train ordering two stories by arrival (Arrived).
	t.Run("a train orders two stories", func(t *testing.T) {
		r := newRun(t, a, b)
		r.grant("dev", "developer")
		r.grant("m1", factory.DriverRole)
		story := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Task: "code", Worktree: true, Next: "approved"},
			"approved": {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true}}}
		train := kernel.Flow{Name: "ship", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
			"gather": {Action: "select", Select: kernel.Selection{Kind: "story", Station: "approved", Max: 2}, Next: "merge"},
			"merge":  {Action: "merge", Extract: "code", Next: "land"},
			"land":   {Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "done"},
			"done":   {Terminal: true}}}
		r.apply(process(map[string]kernel.Member{"self": {Commands: map[string]string{"land": "true"}}}, story, train), revA)
		later := r.story("later", factory.StoryFile{})
		earlier := r.story("earlier", factory.StoryFile{})
		r.present("dev", earlier, revB, revC)
		r.now = r.now.Add(time.Minute)
		r.present("dev", later, revB, revD)
		type arrival struct {
			Seq uint64
			At  time.Time
		}
		arrived := do(r, "arrivals", true, func(f *factory.Factory) ([]arrival, error) {
			s, err := f.Snapshot()
			if err != nil {
				return nil, err
			}
			var out []arrival
			for _, id := range []string{earlier, later} {
				seq, at := s.Arrived(id)
				out = append(out, arrival{seq, at})
			}
			return out, nil
		})
		if arrived[0].Seq == 0 || arrived[0].Seq >= arrived[1].Seq || !arrived[0].At.Before(arrived[1].At) {
			t.Fatalf("arrivals: %+v", arrived)
		}
		c := do(r, "train.open", true, func(f *factory.Factory) (*factory.Item, error) {
			return f.OpenTrain("m1", "ship", "self", factory.TrainStep{Step: factory.StepSelect, Stories: []string{earlier, later}})
		})
		if c.Train == nil || len(c.Train.Stories) != 2 || c.Train.Stories[0] != earlier {
			t.Fatalf("train: %+v", c.Train)
		}
	})
}
