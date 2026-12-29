//go:build perf

package web_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	liveFactory  = 1
	plainFactory = 2
	eventsAtOnce = 500
	liveLoads    = 100
	liveSearches = 20
	liveSchema   = 1
	nowhereFound = "a word that no story holds"
)

const liveTables = `
CREATE SCHEMA trial;
CREATE TABLE trial.live (
	factory bigint PRIMARY KEY,
	sequence bigint NOT NULL,
	hash text NOT NULL,
	at timestamptz NOT NULL,
	version text NOT NULL,
	places bigint NOT NULL,
	placed integer NOT NULL,
	worked bigint NOT NULL,
	crowd bigint NOT NULL,
	state jsonb NOT NULL,
	filled timestamptz,
	written_by integer NOT NULL,
	stopped bigint,
	fault text,
	program text
) WITH (fillfactor = 50);
CREATE TABLE trial.live_items (
	factory bigint NOT NULL,
	id text NOT NULL,
	place bigint NOT NULL,
	open boolean NOT NULL,
	asks boolean NOT NULL,
	ended boolean NOT NULL,
	finished boolean NOT NULL,
	closed bigint,
	step text NOT NULL,
	flow text NOT NULL,
	version text NOT NULL,
	category text NOT NULL,
	repository text NOT NULL,
	carrier text NOT NULL,
	revision text NOT NULL,
	revised bigint,
	worded bigint NOT NULL,
	entered timestamptz NOT NULL,
	raised timestamptz NOT NULL,
	first timestamptz,
	work boolean NOT NULL,
	task boolean NOT NULL,
	nothing boolean NOT NULL,
	lands boolean NOT NULL,
	breached boolean NOT NULL,
	talks boolean NOT NULL,
	title text NOT NULL,
	source text NOT NULL,
	schedule text NOT NULL,
	alert text NOT NULL,
	homes text[] NOT NULL,
	tags text[] NOT NULL,
	people text[] NOT NULL,
	writers text[] NOT NULL,
	words text,
	state jsonb NOT NULL,
	trail jsonb,
	event bigint NOT NULL,
	written_by integer NOT NULL,
	stopped bigint,
	fault text,
	program text,
	PRIMARY KEY (factory, id)
) WITH (fillfactor = 70);
CREATE UNIQUE INDEX ON trial.live_items (factory, place);
CREATE INDEX ON trial.live_items (factory) WHERE open;
CREATE INDEX ON trial.live_items (factory) WHERE asks;
CREATE INDEX ON trial.live_items (factory, closed) WHERE ended;
CREATE INDEX ON trial.live_items (factory, entered) WHERE ended;
CREATE INDEX ON trial.live_items (factory, flow, place);
CREATE INDEX ON trial.live_items (factory, schedule, place) WHERE schedule <> '';
CREATE INDEX ON trial.live_items (factory, alert, place) WHERE alert <> '';
CREATE INDEX ON trial.live_items USING gin (people);
CREATE INDEX ON trial.live_items USING gin (tags);
CREATE TABLE trial.live_revisions (
	factory bigint NOT NULL,
	item text NOT NULL,
	event bigint NOT NULL,
	id text NOT NULL,
	base text NOT NULL,
	change text NOT NULL,
	paths text[] NOT NULL,
	PRIMARY KEY (factory, item, event, id)
);
CREATE TABLE trial.live_steps (
	factory bigint NOT NULL,
	item text NOT NULL,
	event bigint NOT NULL,
	step text NOT NULL,
	stands boolean NOT NULL,
	visit integer NOT NULL,
	by_hand boolean NOT NULL,
	skipped boolean NOT NULL,
	at timestamptz NOT NULL,
	until timestamptz,
	PRIMARY KEY (factory, item, event)
);
CREATE INDEX ON trial.live_steps (factory, until);
CREATE TABLE trial.live_events (
	factory bigint NOT NULL,
	item text NOT NULL,
	event bigint NOT NULL,
	at timestamptz NOT NULL,
	act text,
	names bigint[],
	PRIMARY KEY (factory, item, event)
);
CREATE INDEX ON trial.live_events (factory, act) WHERE act IS NOT NULL;
CREATE TABLE trial.live_checks (
	factory bigint NOT NULL,
	item text NOT NULL,
	event bigint NOT NULL,
	gate text NOT NULL,
	step text NOT NULL,
	at timestamptz NOT NULL,
	worded bigint NOT NULL,
	PRIMARY KEY (factory, item, event)
);
CREATE INDEX ON trial.live_checks (factory, at);
CREATE TABLE trial.live_schedules (
	factory bigint NOT NULL,
	name text NOT NULL,
	state jsonb NOT NULL,
	event bigint NOT NULL,
	PRIMARY KEY (factory, name)
) WITH (fillfactor = 70);
CREATE TABLE trial.live_troubles (
	factory bigint NOT NULL,
	id bigint NOT NULL,
	kind text NOT NULL,
	since timestamptz NOT NULL,
	ended timestamptz,
	items text[] NOT NULL,
	turns jsonb NOT NULL,
	state jsonb NOT NULL,
	PRIMARY KEY (factory, id)
);
CREATE INDEX ON trial.live_troubles (factory, ended);
CREATE TABLE trial.live_strays (
	factory bigint NOT NULL,
	event bigint NOT NULL,
	reached timestamptz NOT NULL,
	said boolean NOT NULL,
	explained text NOT NULL,
	PRIMARY KEY (factory, event)
);
CREATE INDEX ON trial.live_strays (factory, reached);
CREATE TABLE trial.live_sets (
	factory bigint NOT NULL,
	version text NOT NULL,
	event bigint NOT NULL,
	source text NOT NULL,
	commit text NOT NULL,
	PRIMARY KEY (factory, version)
);
CREATE TABLE trial.worked_out (factory bigint PRIMARY KEY, actions jsonb NOT NULL);
CREATE TABLE trial.live_sections (
	factory bigint NOT NULL,
	section text NOT NULL,
	version bigint NOT NULL,
	event bigint NOT NULL,
	at timestamptz NOT NULL,
	PRIMARY KEY (factory, section)
) WITH (fillfactor = 50);`

const (
	takesTheLock = "SELECT pg_advisory_xact_lock($1)"
	readsTheHead = `SELECT clock_timestamp(), coalesce(e.sequence, 0), coalesce(e.hash, ''), coalesce(p.term, 0), coalesce(l.offer->>'can_run', '')
		FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id LEFT JOIN cloud.primes p ON p.factory = f.id LEFT JOIN cloud.hosts l ON l.factory = f.id AND l.host = p.host
		LEFT JOIN LATERAL (SELECT sequence, hash FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e ON true WHERE f.id = $1`
	putsEvents = "INSERT INTO cloud.events (factory, sequence, hash, event) SELECT $1, * FROM unnest($2::bigint[], $3::text[], $4::text[])"

	readsLive      = "SELECT sequence, hash, at, version, places, placed, worked, crowd, state FROM trial.live WHERE factory = $1"
	readsItems     = "SELECT id, state, trail FROM trial.live_items WHERE factory = $1 AND id = ANY($2)"
	readsRevisions = `SELECT r.item, r.event, r.id, r.base, r.change, r.paths FROM trial.live_items i JOIN trial.live_revisions r ON r.factory = i.factory AND r.item = i.id
		AND (r.event = i.revised OR r.event IN (SELECT ltrim(y #>> '{Revision,Base}', '@')::bigint FROM jsonb_path_query(i.state, '$.Yes.*') y WHERE y #>> '{Revision,Base}' LIKE '@%')) WHERE i.factory = $1 AND `
	readsAsking = "SELECT id, state->'Call' FROM trial.live_items WHERE factory = $1 AND asks"
	readsNarrow = "SELECT id, place, ended, step, flow, version, category, repository, tags, revision, carrier, entered FROM trial.live_items WHERE factory = $1 AND "
	readsOpen   = "SELECT id, place, state FROM trial.live_items WHERE factory = $1 AND open ORDER BY place"

	putsLive = `INSERT INTO trial.live AS l (factory, sequence, hash, at, version, places, placed, worked, crowd, state, written_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (factory) DO UPDATE SET (sequence, hash, at, version, places, placed, worked, crowd, written_by) =
		(excluded.sequence, excluded.hash, excluded.at, excluded.version, excluded.places, excluded.placed, excluded.worked, excluded.crowd, excluded.written_by),
		state = CASE WHEN excluded.state = '{}' THEN l.state ELSE l.state || excluded.state END`
	putsItem = `INSERT INTO trial.live_items AS i (factory, id, place, open, asks, ended, finished, closed, step, flow, version, category, repository, carrier, revision, revised, worded, entered, raised, first,
		work, task, nothing, lands, breached, talks, title, source, schedule, alert, homes, tags, people, writers, words, state, trail, event, written_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, $39)
		ON CONFLICT (factory, id) DO UPDATE SET (open, asks, ended, finished, closed, step, flow, version, category, repository, carrier, revision, revised, worded, entered, first,
		work, task, nothing, lands, breached, talks, title, source, schedule, alert, homes, tags, people, writers, event, written_by) =
		(excluded.open, excluded.asks, excluded.ended, excluded.finished, excluded.closed, excluded.step, excluded.flow, excluded.version, excluded.category, excluded.repository, excluded.carrier, excluded.revision, excluded.revised, excluded.worded, excluded.entered, excluded.first,
		excluded.work, excluded.task, excluded.nothing, excluded.lands, excluded.breached, excluded.talks, excluded.title, excluded.source, excluded.schedule, excluded.alert, excluded.homes, excluded.tags, excluded.people, excluded.writers, excluded.event, excluded.written_by),
		words = coalesce(excluded.words, i.words), state = i.state || excluded.state, trail = coalesce(excluded.trail, i.trail)`
	putsRevision = "INSERT INTO trial.live_revisions VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING"
	endsStep     = "UPDATE trial.live_steps SET until = $3, skipped = $4 WHERE factory = $1 AND item = $2 AND until IS NULL"
	putsStep     = "INSERT INTO trial.live_steps VALUES ($1, $2, $3, $4, $5, $6, $7, false, $8)"
	putsNoted    = "INSERT INTO trial.live_events (factory, item, event, at, act) SELECT $1, * FROM unnest($2::text[], $3::bigint[], $4::timestamptz[], $5::text[])"
	putsCheck    = "INSERT INTO trial.live_checks VALUES ($1, $2, $3, $4, $5, $6, $7)"
	putsSchedule = "INSERT INTO trial.live_schedules VALUES ($1, $2, $3, $4) ON CONFLICT (factory, name) DO UPDATE SET (state, event) = (excluded.state, excluded.event)"
	putsTrouble  = `INSERT INTO trial.live_troubles VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (factory, id) DO UPDATE SET (kind, ended, items, state) = (excluded.kind, excluded.ended, excluded.items, excluded.state)`
	endsTrouble  = "UPDATE trial.live_troubles SET ended = $3 WHERE factory = $1 AND id = $2"
	putsStray    = "INSERT INTO trial.live_strays VALUES ($1, $2, $3, $4, $5) ON CONFLICT (factory, event) DO UPDATE SET (said, explained) = (excluded.said, excluded.explained)"
	putsSet      = "INSERT INTO trial.live_sets VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING"
	putsSections = `INSERT INTO trial.live_sections AS s SELECT $1, section, 1, $3, $4 FROM unnest($2::text[]) section
		ON CONFLICT (factory, section) DO UPDATE SET version = s.version + 1, event = excluded.event, at = excluded.at`
	tellsSections = "SELECT pg_notify('live', $1)"
)

type pairOf[K comparable, V any] struct {
	Key   K
	Value V
}

func pairsOf[K comparable, V any](of map[K]V) (all []pairOf[K, V]) {
	for k, v := range of {
		all = append(all, pairOf[K, V]{k, v})
	}
	slices.SortFunc(all, func(a, b pairOf[K, V]) int { return cmp.Compare(fmt.Sprint(a.Key), fmt.Sprint(b.Key)) })
	return all
}

func mapOf[K comparable, V any](all []pairOf[K, V]) map[K]V {
	of := map[K]V{}
	for _, p := range all {
		of[p.Key] = p.Value
	}
	return of
}

type wholeFactory struct {
	Limits        []pairOf[engine.Account, engine.Limit]
	Moved         []pairOf[engine.Spot, time.Time]
	Questions     []pairOf[engine.Posed, string]
	Finished      map[string]int
	Pace          engine.Pace
	Line          []string
	Troubles      []engine.Trouble
	Removed       map[string]string
	Asks          []engine.Asked
	Orchestrating []engine.Begun
	Orchestrated  time.Time
}

func wholeOf(s engine.State) wholeFactory {
	return wholeFactory{pairsOf(s.Limits), pairsOf(s.Moved), pairsOf(s.Questions), s.Finished, s.Pace, s.Line, s.Troubles, s.Removed, s.Asks, s.Orchestrating, s.Orchestrated}
}

func (w wholeFactory) state() engine.State {
	return engine.State{Items: map[string]*engine.Item{}, Limits: mapOf(w.Limits), Moved: mapOf(w.Moved), Questions: mapOf(w.Questions), Finished: w.Finished, Pace: w.Pace, Line: w.Line,
		Schedules: map[string]*engine.Timetable{}, Troubles: w.Troubles, Removed: w.Removed, Asks: w.Asks, Orchestrating: w.Orchestrating, Orchestrated: w.Orchestrated}
}

const ofSchedule = "schedule "

func (c *liveTrial) partsOf(s engine.State) map[string]any {
	w := wholeOf(s)
	of := map[string]any{"Limits": w.Limits, "Moved": w.Moved, "Questions": w.Questions, "Finished": w.Finished, "Pace": w.Pace, "Line": w.Line, "Troubles": w.Troubles, "Removed": w.Removed,
		"Asks": w.Asks, "Orchestrating": w.Orchestrating, "Orchestrated": w.Orchestrated}
	for name, table := range s.Schedules {
		of[ofSchedule+name] = table
	}
	return of
}

func withRevisions(it *engine.Item, as func(engine.Revision) engine.Revision) engine.Item {
	of := *it
	action := func(a engine.Action) engine.Action {
		a.Revision, a.Carries = as(a.Revision), slices.Clone(a.Carries)
		for i := range a.Carries {
			a.Carries[i].Revision = as(a.Carries[i].Revision)
		}
		return a
	}
	outcome := func(o *engine.Outcome) *engine.Outcome {
		if o == nil {
			return nil
		}
		n := *o
		n.Revision = as(n.Revision)
		return &n
	}
	of.Text, of.Revision, of.Last = "", as(of.Revision), action(of.Last)
	of.Work, of.Queued = outcome(of.Work), outcome(of.Queued)
	if of.Request != nil {
		request := action(*of.Request)
		of.Request = &request
	}
	of.Open = maps.Clone(of.Open)
	for k, open := range of.Open {
		open.Action = action(open.Action)
		of.Open[k] = open
	}
	of.Results = maps.Clone(of.Results)
	for k, r := range of.Results {
		of.Results[k] = *outcome(&r)
	}
	of.Yes = maps.Clone(of.Yes)
	for k, yes := range of.Yes {
		yes.Outcome = *outcome(&yes.Outcome)
		of.Yes[k] = yes
	}
	of.Carries = slices.Clone(of.Carries)
	for i := range of.Carries {
		of.Carries[i].Revision = as(of.Carries[i].Revision)
	}
	of.Messages = slices.Clone(of.Messages)
	for i := range of.Messages {
		of.Messages[i].Text = ""
	}
	of.Wishes = slices.Clone(of.Wishes)
	for i := range of.Wishes {
		of.Wishes[i].Text = ""
	}
	return of
}

func unpatched(r engine.Revision) engine.Revision {
	r.Files = nil
	return r
}

var noZero = regexp.MustCompile(`((?:^|[^\\])(?:\\\\)*)\\u0000`)

func (c *liveTrial) json(v any) string {
	c.t.Helper()
	text, err := json.Marshal(v)
	c.must(err)
	for bytes.Contains(text, []byte(`\u0000`)) && noZero.Match(text) {
		text = noZero.ReplaceAll(text, []byte("$1"))
	}
	return string(text)
}

type standsAt struct {
	visit int
	step  string
	still bool
}

type liveRow struct {
	item  *engine.Item
	state string
	trail *string
	words *string
}

type liveChange struct {
	events    []ledger.Event
	touched   map[string]bool
	rows      []liveRow
	revisions [][]any
	steps     [][]any
	noted     []noted
	checks    [][]any
	troubles  map[uint64]engine.Trouble
	over      map[uint64]time.Time
	strays    []engine.Stray
	sets      [][]any
	parts     []string
	state     string
	schedules map[string]string
}

type noted struct {
	item  string
	event int64
	at    time.Time
	act   *string
}

type liveTrial struct {
	t           *testing.T
	ctx         context.Context
	plain, live *pgx.Conn
	applied     engine.Applied

	version       string
	last          time.Time
	placed        int
	worked, crowd int64
	place         map[string]int
	stands        map[string]standsAt
	bodies        map[string]string
	worded        map[string]string
	closed        map[string]uint64
	revisions     map[string]map[string]uint64
	ids           map[string]bool
	again         int
	trails        map[string]*engine.Trail
	trailed       map[string]string
	troubles      map[uint64]string
	parts         map[string]string
	pending       *liveChange
}

func (c *liveTrial) must(err error) {
	c.t.Helper()
	if err != nil {
		c.t.Fatal(err)
	}
}

func newChange() *liveChange {
	return &liveChange{touched: map[string]bool{}, troubles: map[uint64]engine.Trouble{}, over: map[uint64]time.Time{}}
}

func startLive(t *testing.T, applied engine.Applied) *liveTrial {
	t.Helper()
	d := cloudtest.Migrated(t)
	cloudtest.Exec(t, d.Owner, `INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('trial', 'trial', 'trial', 'trial')`,
		`INSERT INTO cloud.factories (account, name) SELECT a.id, n FROM cloud.accounts a, unnest(ARRAY['live', 'plain']) WITH ORDINALITY u (n, i) WHERE a.namespace = 'trial' ORDER BY i`, liveTables)
	c := &liveTrial{t: t, ctx: t.Context(), plain: cloudtest.Connect(t, d.Owner), live: cloudtest.Connect(t, d.Owner), applied: applied,
		place: map[string]int{}, stands: map[string]standsAt{}, bodies: map[string]string{}, worded: map[string]string{}, closed: map[string]uint64{}, revisions: map[string]map[string]uint64{}, ids: map[string]bool{},
		trails: map[string]*engine.Trail{}, trailed: map[string]string{}, troubles: map[uint64]string{}, parts: map[string]string{}, pending: newChange()}
	t.Cleanup(func() {
		c.plain.Close(context.Background())
		c.live.Close(context.Background())
	})
	return c
}

func (c *liveTrial) keeps(item string, event uint64, r engine.Revision) engine.Revision {
	if len(r.Paths) == 0 && len(r.Files) == 0 {
		return r
	}
	of, key := c.revisions[item], revisionKey(r)
	if of == nil {
		of = map[string]uint64{}
		c.revisions[item] = of
	}
	at, known := of[key]
	if !known {
		at = event
		of[key] = at
		if name := item + " " + r.ID; c.ids[name] {
			c.again++
		} else {
			c.ids[name] = true
		}
		c.pending.revisions = append(c.pending.revisions, []any{liveFactory, item, int64(at), r.ID, r.Base, r.Change, append([]string{}, r.Paths...)})
	}
	return engine.Revision{ID: r.ID, Base: "@" + strconv.FormatUint(at, 10)}
}

func (c *liveTrial) kept(it *engine.Item, event uint64) string {
	return c.json(withRevisions(it, func(r engine.Revision) engine.Revision { return c.keeps(it.ID, event, r) }))
}

func revisionKey(r engine.Revision) string {
	sum := sha256.Sum256([]byte(strings.Join(append([]string{r.ID, r.Base, r.Change}, r.Paths...), "\x00")))
	return string(sum[:])
}

func (c *liveTrial) trail(e ledger.Event, it *engine.Item) {
	if it.IsTask() || it.Trial != nil {
		return
	}
	of := c.trails[it.ID]
	if of == nil {
		of = engine.NewTrail(it.ID)
		c.trails[it.ID] = of
	}
	of.Follow(c.applied, e, false)
}

func (c *liveTrial) bare(e ledger.Event) ledger.Event {
	var v map[string]any
	d := json.NewDecoder(strings.NewReader(e.Evidence))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return e
	}
	var bares func(any)
	bares = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if _, is := v["ID"]; is {
				delete(v, "Paths")
				delete(v, "Files")
			}
			for _, one := range v {
				bares(one)
			}
		case []any:
			for _, one := range v {
				bares(one)
			}
		}
	}
	bares(v)
	text, err := json.Marshal(v)
	c.must(err)
	e.Evidence = string(text)
	return e
}

func (c *liveTrial) follows(e, bare ledger.Event, s engine.State) {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	c.must(err)
	p := c.pending
	p.events = append(p.events, e)
	if past := at.Sub(c.last); !c.last.IsZero() && past > 0 {
		c.worked += int64(past)
		c.crowd += int64(past) * int64(c.placed)
	}
	c.last = at
	ids := []string{e.Subject}
	if takes := engine.TakenBy(e); takes != nil {
		ids = append(ids, takes.Requests...)
	}
	for _, id := range ids {
		it := s.Items[id]
		if it == nil {
			continue
		}
		if _, known := c.place[id]; !known {
			c.place[id] = len(c.place)
		}
		p.touched[id] = true
		c.keeps(id, e.Sequence, it.Revision)
		n := noted{item: id, event: int64(e.Sequence), at: at}
		if cloud.ActID(e.Session) {
			n.act = &e.Session
		}
		p.noted = append(p.noted, n)
		if it.Ended && c.closed[id] == 0 {
			c.closed[id] = e.Sequence
		} else if !it.Ended {
			delete(c.closed, id)
		}
		now := standsAt{it.Visit, it.Step, it.Ended || it.Paused != nil}
		if was, known := c.stands[id]; !known || was != now {
			p.steps = append(p.steps, []any{id, e.Sequence, it.Step, !now.still, it.Visit, e.ActorKind == ledger.KindPerson, at, known, it.Last.Cause == engine.CauseSkip})
			c.stands[id] = now
		}
	}
	if it := s.Items[e.Subject]; it != nil && e.Operation == engine.OpFinished {
		var r engine.Result
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && len(r.Criteria) != 0 {
			p.checks = append(p.checks, []any{liveFactory, it.ID, int64(e.Sequence), r.Gate, e.Station, at, int64(it.Worded)})
		}
	}
	if e.Operation == engine.OpApplied || e.Operation == engine.OpTried {
		var v struct {
			Version string
			Set     *struct{ Source string }
		}
		c.must(json.Unmarshal([]byte(e.Evidence), &v))
		if e.Operation == engine.OpApplied {
			c.version = v.Version
		}
		if v.Set != nil {
			p.sets = append(p.sets, []any{liveFactory, v.Version, int64(e.Sequence), v.Set.Source, v.Set.Source})
		}
	}
	if strings.HasPrefix(e.Operation, "trouble.") {
		open := map[uint64]bool{}
		for _, t := range s.Troubles {
			open[t.ID] = true
			if now := c.json(t); c.troubles[t.ID] != now {
				c.troubles[t.ID], p.troubles[t.ID] = now, t
			}
		}
		for id := range c.troubles {
			if !open[id] {
				delete(c.troubles, id)
				p.over[id] = at
			}
		}
	}
	if strings.HasPrefix(e.Operation, "branch.") {
		p.strays = append(p.strays, s.Strays()...)
	}
	if it := s.Items[e.Subject]; it != nil {
		c.trail(bare, it)
	}
}

func (c *liveTrial) row(it *engine.Item, event uint64) (r liveRow) {
	r = liveRow{item: it, state: c.kept(it, event)}
	if of := c.trails[it.ID]; of != nil {
		held := *of
		held.Applied = engine.Applied{}
		data, err := whole.Write(held)
		c.must(err)
		text := `{"held":"` + base64.StdEncoding.EncodeToString(data) + `"}`
		r.trail = &text
	}
	words := strings.ReplaceAll(strings.ToLower(strings.Join(append([]string{it.ID, it.Title, it.Text, it.Category, it.Repository}, it.Tags...), "\n")), "\x00", "")
	r.words = &words
	return r
}

func (c *liveTrial) changes(s engine.State, event uint64) (all []*engine.Item) {
	ids := maps.Clone(c.pending.touched)
	for _, id := range s.Live {
		ids[id] = true
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		it := s.Items[id]
		if c.kept(it, event) != c.bodies[id] || c.pending.touched[id] {
			all = append(all, it)
		}
	}
	c.pending.parts = nil
	for name, part := range c.partsOf(s) {
		if c.json(part) != c.parts[name] {
			c.pending.parts = append(c.pending.parts, name)
		}
	}
	return all
}

func (c *liveTrial) works(items []*engine.Item, s engine.State, event uint64) {
	p := c.pending
	p.rows = nil
	for _, it := range items {
		r := c.row(it, event)
		if r.trail != nil && *r.trail == c.trailed[it.ID] {
			r.trail = nil
		}
		if *r.words == c.worded[it.ID] {
			r.words = nil
		}
		p.rows = append(p.rows, r)
	}
	of, some := c.partsOf(s), map[string]any{}
	p.schedules = map[string]string{}
	for _, name := range p.parts {
		if schedule, is := strings.CutPrefix(name, ofSchedule); is {
			p.schedules[schedule] = c.json(of[name])
		} else {
			some[name] = of[name]
		}
	}
	p.state = c.json(some)
}

func (c *liveTrial) wrote(s engine.State) {
	for _, r := range c.pending.rows {
		c.bodies[r.item.ID] = r.state
		if r.trail != nil {
			c.trailed[r.item.ID] = *r.trail
		}
		if r.words != nil {
			c.worded[r.item.ID] = *r.words
		}
	}
	for name, part := range c.partsOf(s) {
		c.parts[name] = c.json(part)
	}
	c.placed = 0
	for _, id := range s.Live {
		if s.Items[id].Place != "" {
			c.placed++
		}
	}
	c.pending = newChange()
}

func instantOf(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

func isOpen(it *engine.Item) bool { return !it.Ended || len(it.Open) != 0 || it.Call != nil }

func (c *liveTrial) writes(s engine.State) *pgx.Batch {
	p, b := c.pending, &pgx.Batch{}
	last := p.events[len(p.events)-1]
	b.Queue("SAVEPOINT live")
	b.Queue(putsLive, liveFactory, int64(last.Sequence), last.Hash, c.last, c.version, int64(len(c.place)), c.placed, c.worked, c.crowd, p.state, liveSchema)
	for _, r := range p.rows {
		it := r.item
		var closed, revised *int64
		if n := int64(c.closed[it.ID]); n != 0 {
			closed = &n
		}
		if n := int64(c.revisions[it.ID][revisionKey(it.Revision)]); n != 0 {
			revised = &n
		}
		schedule, people := "", []string{it.Raised.By}
		if it.Run != nil {
			schedule = it.Run.Schedule
		}
		if it.Raised.For != "" {
			people = append(people, it.Raised.For)
		}
		b.Queue(putsItem, liveFactory, it.ID, int64(c.place[it.ID]), isOpen(it), it.Call != nil, it.Ended, it.Finished(), closed, it.Step, it.Workflow, it.Version, it.Category, it.Repository, it.Task, it.Revision.ID, revised,
			int64(it.Worded), it.Entered, it.Raised.At, instantOf(it.First), !it.IsTask() && it.Trial == nil, it.IsTask(), it.Run.Nothing(), it.Queue != "", false, len(it.Messages)+len(it.Wishes) != 0,
			strings.ReplaceAll(it.Title, "\x00", ""), it.Origin.Source, schedule, "", []string{it.Repository}, append([]string{}, it.Tags...), people, append([]string{}, it.Contributors()...), r.words, r.state, r.trail, int64(last.Sequence), liveSchema)
	}
	for _, r := range p.revisions {
		b.Queue(putsRevision, r...)
	}
	for _, r := range p.steps {
		if r[7].(bool) {
			b.Queue(endsStep, liveFactory, r[0], r[6], r[8])
		}
		b.Queue(putsStep, append([]any{liveFactory}, r[:7]...)...)
	}
	if len(p.noted) != 0 {
		var ids []string
		var events []int64
		var at []time.Time
		var acts []*string
		for _, n := range p.noted {
			ids, events, at, acts = append(ids, n.item), append(events, n.event), append(at, n.at), append(acts, n.act)
		}
		b.Queue(putsNoted, liveFactory, ids, events, at, acts)
	}
	for _, r := range p.checks {
		b.Queue(putsCheck, r...)
	}
	for name, state := range p.schedules {
		b.Queue(putsSchedule, liveFactory, name, state, int64(last.Sequence))
	}
	for id, t := range p.troubles {
		b.Queue(putsTrouble, liveFactory, int64(id), t.Kind, t.Since, nil, append([]string{}, t.Items...), "[]", c.json(t))
	}
	for id, at := range p.over {
		b.Queue(endsTrouble, liveFactory, int64(id), at)
	}
	for _, s := range p.strays {
		b.Queue(putsStray, liveFactory, int64(s.Event), s.Reached, s.Said, s.Explained)
	}
	for _, r := range p.sets {
		b.Queue(putsSet, r...)
	}
	sections := []string{"history"}
	if len(p.rows) != 0 {
		sections = append(sections, "stories", "active")
	}
	if len(p.troubles)+len(p.over) != 0 {
		sections = append(sections, "troubles")
	}
	b.Queue(putsSections, liveFactory, sections, int64(last.Sequence), c.last)
	b.Queue(tellsSections, fmt.Sprint(liveFactory, " ", strings.Join(sections, " ")))
	b.Queue("RELEASE SAVEPOINT live")
	return b
}

func (c *liveTrial) sends(tx pgx.Tx, b *pgx.Batch) (statements int) {
	c.t.Helper()
	c.must(tx.SendBatch(c.ctx, b).Close())
	return b.Len()
}

func (c *liveTrial) puts(tx pgx.Tx, factory int, events []ledger.Event) {
	c.t.Helper()
	var numbers []int64
	var hashes, texts []string
	for _, e := range events {
		text, err := json.Marshal(e)
		c.must(err)
		numbers, hashes, texts = append(numbers, int64(e.Sequence)), append(hashes, e.Hash), append(texts, string(text))
	}
	_, err := tx.Exec(c.ctx, putsEvents, factory, numbers, hashes, texts)
	c.must(err)
}

func (c *liveTrial) begins(conn *pgx.Conn, factory int, more ...func(*pgx.Batch)) (tx pgx.Tx, from time.Time, statements int) {
	c.t.Helper()
	tx, err := conn.Begin(c.ctx)
	c.must(err)
	b := &pgx.Batch{}
	b.Queue(takesTheLock, factory)
	b.Queue(readsTheHead, factory)
	for _, reads := range more {
		reads(b)
	}
	from = time.Now()
	return tx, from, c.sends(tx, b)
}

func (c *liveTrial) storesPlain(e ledger.Event) time.Duration {
	c.t.Helper()
	tx, from, _ := c.begins(c.plain, plainFactory)
	c.puts(tx, plainFactory, []ledger.Event{e})
	c.must(tx.Commit(c.ctx))
	return time.Since(from)
}

func refersTo(it *engine.Item) (ids []string) {
	ids = slices.Concat([]string{it.Task, it.Raised.Item}, it.Stories, it.From)
	for _, carried := range it.Carries {
		ids = append(ids, carried.Item)
	}
	for _, tag := range it.Tags {
		if _, id, ok := strings.Cut(tag, ":"); ok {
			ids = append(ids, id)
		}
	}
	return slices.DeleteFunc(ids, func(id string) bool { return id == "" })
}

func (c *liveTrial) looksAround(it *engine.Item) bool {
	set := c.applied.Sets[it.Version]
	if it.Place == "" || set == nil {
		return false
	}
	return set.Workflows[it.Workflow].Look != nil || slices.ContainsFunc(slices.Collect(maps.Values(set.Gates)), func(g engine.Gate) bool { return g.Room != 0 })
}

func scansAll(rows pgx.Rows, read *int) error {
	defer rows.Close()
	for rows.Next() {
		if _, err := rows.Values(); err != nil {
			return err
		}
		*read++
	}
	return rows.Err()
}

func (c *liveTrial) storesLive(e ledger.Event, items []*engine.Item, s engine.State) (took time.Duration, statements, read, wrote int) {
	c.t.Helper()
	ids := []string{e.Subject}
	for _, it := range items {
		if it.ID != e.Subject {
			ids = append(ids, it.ID)
		}
	}
	var opened []engine.Item
	reads := func(b *pgx.Batch) {
		count := func(rows pgx.Rows) error { return scansAll(rows, &read) }
		b.Queue(readsLive, liveFactory).Query(count)
		b.Queue(readsItems, liveFactory, ids).Query(func(rows pgx.Rows) error {
			defer rows.Close()
			for rows.Next() {
				var id string
				var state, trail []byte
				var it engine.Item
				if err := rows.Scan(&id, &state, &trail); err != nil {
					return err
				}
				if err := json.Unmarshal(state, &it); err != nil {
					return err
				}
				opened = append(opened, it)
				read++
			}
			return rows.Err()
		})
		b.Queue(readsRevisions+"i.id = ANY($2)", liveFactory, ids).Query(count)
		b.Queue(readsAsking, liveFactory).Query(count)
	}
	tx, from, statements := c.begins(c.live, liveFactory, reads)
	var around []string
	open := false
	for i := range opened {
		around, open = append(around, refersTo(&opened[i])...), open || c.looksAround(&opened[i])
	}
	if len(around) != 0 || open {
		b := &pgx.Batch{}
		b.Queue(readsNarrow+"(id = ANY($2) OR $3 AND open)", liveFactory, around, open).Query(func(rows pgx.Rows) error { return scansAll(rows, &read) })
		statements += c.sends(tx, b)
	}
	c.works(items, s, e.Sequence)
	c.puts(tx, liveFactory, []ledger.Event{e})
	b := c.writes(s)
	wrote = b.Len() - 3
	statements += c.sends(tx, b)
	c.must(tx.Commit(c.ctx))
	return time.Since(from), statements + 3, read, wrote
}

type liveLoad struct {
	state      engine.State
	statements int
	rows       int
}

type revisionAt struct {
	item  string
	event uint64
	id    string
}

type heldRevisions map[revisionAt]engine.Revision

func (h heldRevisions) of(item string, r engine.Revision) (at revisionAt, refers bool) {
	number, refers := strings.CutPrefix(r.Base, "@")
	event, _ := strconv.ParseUint(number, 10, 64)
	return revisionAt{item, event, r.ID}, refers
}

func (h heldRevisions) lacks(it *engine.Item, all bool) (some []revisionAt) {
	add := func(r engine.Revision) engine.Revision {
		if at, refers := h.of(it.ID, r); refers {
			if _, there := h[at]; !there {
				some = append(some, at)
			}
		}
		return r
	}
	if all {
		withRevisions(it, add)
		return some
	}
	add(it.Revision)
	for _, yes := range it.Yes {
		add(yes.Revision)
	}
	return some
}

func (c *liveTrial) loads(tx pgx.Tx, held heldRevisions, all bool) (l liveLoad) {
	c.t.Helper()
	b := &pgx.Batch{}
	b.Queue("SELECT state FROM trial.live WHERE factory = $1", liveFactory).QueryRow(func(row pgx.Row) error {
		var w wholeFactory
		var text []byte
		err := row.Scan(&text)
		if err == nil {
			err = json.Unmarshal(text, &w)
		}
		l.state = w.state()
		l.rows++
		return err
	})
	b.Queue("SELECT name, state FROM trial.live_schedules WHERE factory = $1", liveFactory).Query(func(rows pgx.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var name string
			var text []byte
			table := &engine.Timetable{}
			if err := rows.Scan(&name, &text); err != nil {
				return err
			}
			if err := json.Unmarshal(text, table); err != nil {
				return err
			}
			l.state.Schedules[name] = table
			l.rows++
		}
		return rows.Err()
	})
	b.Queue(readsOpen, liveFactory).Query(func(rows pgx.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var id string
			var place int
			var text []byte
			it := &engine.Item{}
			if err := rows.Scan(&id, &place, &text); err != nil {
				return err
			}
			if err := json.Unmarshal(text, it); err != nil {
				return err
			}
			l.state.Items[id] = it
			l.state.Order = append(l.state.Order, id)
			if !it.Ended {
				l.state.Live = append(l.state.Live, id)
			}
			l.rows++
		}
		return rows.Err()
	})
	l.statements = c.sends(tx, b)
	around := slices.Clone(l.state.Line)
	var items, ids []string
	var events []int64
	for _, it := range l.state.Items {
		around = append(around, refersTo(it)...)
		for _, at := range held.lacks(it, all) {
			items, events, ids = append(items, at.item), append(events, int64(at.event)), append(ids, at.id)
		}
	}
	for _, t := range l.state.Troubles {
		around = append(around, t.Items...)
	}
	b = &pgx.Batch{}
	if len(items) != 0 {
		b.Queue("SELECT DISTINCT r.item, r.event, r.id, r.base, r.change, r.paths FROM unnest($2::text[], $3::bigint[], $4::text[]) AS of (item, event, id) JOIN trial.live_revisions r USING (item, event, id) WHERE r.factory = $1",
			liveFactory, items, events, ids).Query(func(rows pgx.Rows) error {
			defer rows.Close()
			for rows.Next() {
				var at revisionAt
				var r engine.Revision
				if err := rows.Scan(&at.item, &at.event, &r.ID, &r.Base, &r.Change, &r.Paths); err != nil {
					return err
				}
				at.id = r.ID
				held[at] = r
				l.rows++
			}
			return rows.Err()
		})
	}
	b.Queue(readsNarrow+"NOT open AND id = ANY($2)", liveFactory, around).Query(func(rows pgx.Rows) error {
		defer rows.Close()
		for rows.Next() {
			it := &engine.Item{}
			var place int
			if err := rows.Scan(&it.ID, &place, &it.Ended, &it.Step, &it.Workflow, &it.Version, &it.Category, &it.Repository, &it.Tags, &it.Revision.ID, &it.Task, &it.Entered); err != nil {
				return err
			}
			l.state.Items[it.ID] = it
			l.rows++
		}
		return rows.Err()
	})
	l.statements += c.sends(tx, b)
	for id, it := range l.state.Items {
		whole := withRevisions(it, func(r engine.Revision) engine.Revision {
			if at, refers := held.of(id, r); refers {
				if of, there := held[at]; there {
					return of
				}
			}
			return r
		})
		l.state.Items[id] = &whole
	}
	l.state.Line = slices.DeleteFunc(slices.Clone(l.state.Line), func(id string) bool { return l.state.Items[id] == nil })
	return l
}

func (c *liveTrial) agrees(s engine.State) {
	c.t.Helper()
	tx, err := c.live.Begin(c.ctx)
	c.must(err)
	defer tx.Rollback(c.ctx)
	l := c.loads(tx, heldRevisions{}, true)
	open := 0
	for id, it := range s.Items {
		if !isOpen(it) {
			continue
		}
		open++
		got := l.state.Items[id]
		if got == nil {
			c.t.Fatalf("an open item is not in the live rows, after %d that are", open-1)
		}
		if was, is := c.json(withRevisions(it, unpatched)), c.json(*got); was != is {
			var a, b map[string]json.RawMessage
			c.must(json.Unmarshal([]byte(was), &a))
			c.must(json.Unmarshal([]byte(is), &b))
			var differs []string
			for name := range a {
				if string(a[name]) != string(b[name]) {
					differs = append(differs, name)
				}
			}
			slices.Sort(differs)
			c.t.Fatalf("the live row of an open item differs from the ledger in %v", differs)
		}
	}
	if n := len(l.state.Order); n != open {
		c.t.Fatalf("the live rows hold %d open items, and the ledger %d", n, open)
	}
	if was, is := c.json(c.partsOf(s)), c.json(c.partsOf(l.state)); was != is {
		c.t.Fatal("the live row of the factory differs from the ledger")
	}
}

func agreeing(ledger, rows []engine.Action, begun map[string]bool) (same, differ, others int) {
	of := map[string]int{}
	named := func(a engine.Action) string {
		return fmt.Sprintf("%q", []string{a.Item, string(a.Kind), a.Gate, strconv.Itoa(a.Part), a.To, a.Queue, a.Step})
	}
	for _, a := range rows {
		of[named(a)]++
	}
	for _, a := range ledger {
		switch name := named(a); {
		case of[name] > 0:
			of[name]--
			same++
		case begun[a.Item]:
			differ++
		default:
			others++
		}
	}
	return same, differ, others
}

func (c *liveTrial) decides(s engine.State, now time.Time) []engine.Action {
	due := engine.Decide(c.applied, s, now)
	engine.Holding(c.applied, s, now)
	engine.WhatNext(c.applied, s, now)
	return due
}

type lengths []time.Duration

func (r lengths) at(share float64) time.Duration {
	if len(r) == 0 {
		return 0
	}
	all := slices.Sorted(slices.Values(r))
	return all[min(len(all)-1, int(share*float64(len(all))))]
}

func (r lengths) String() string {
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	return fmt.Sprintf("%8.2f %8.2f", ms(r.at(0.5)), ms(r.at(0.95)))
}

func (r lengths) sum() (whole time.Duration) {
	for _, one := range r {
		whole += one
	}
	return whole
}

func numbersOf(all []int) string {
	of := slices.Sorted(slices.Values(all))
	if len(of) == 0 {
		return "none"
	}
	return fmt.Sprintf("%8d %8d", of[len(of)/2], of[min(len(of)-1, len(of)*95/100)])
}

func ownProcessor(t *testing.T) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func (c *liveTrial) databaseProcessor(conn *pgx.Conn) (time.Duration, bool) {
	name, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", conn.PgConn().PID()))
	if err != nil || !strings.HasPrefix(string(name), "postgres") {
		return 0, false
	}
	text, err := os.ReadFile(fmt.Sprintf("/proc/%d/schedstat", conn.PgConn().PID()))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.Fields(string(text))[0], 10, 64)
	return time.Duration(n), err == nil
}

func busiestHour(events []ledger.Event) (from, to int) {
	of, best := map[string]int{}, ""
	for _, e := range events {
		of[e.At[:13]]++
	}
	for _, hour := range slices.Sorted(maps.Keys(of)) {
		if of[hour] > of[best] {
			best = hour
		}
	}
	from = slices.IndexFunc(events, func(e ledger.Event) bool { return e.At[:13] == best })
	for i, e := range events {
		if e.At[:13] == best {
			to = i + 1
		}
	}
	return from, to
}

func TestTheLiveRowsOfABusyHourAreMeasured(t *testing.T) {
	events := []ledger.Event(nil)
	if path := os.Getenv("MEASURED_LEDGER"); path != "" {
		var err error
		if events, err = host.ReadCopy(path); err != nil {
			t.Fatalf("the copy of the ledger cannot be read: %v", err)
		}
	} else {
		events = madeUp(t)
	}
	if len(events) == 0 {
		t.Fatal("the ledger holds no event")
	}
	applied, err := engine.AppliedBy(events...)
	if err != nil {
		t.Fatal("the versions of the workflows cannot be read")
	}
	for _, e := range events {
		if e.Operation == engine.OpTried {
			var v struct {
				Version string
				Set     *engine.Set
			}
			if json.Unmarshal([]byte(e.Evidence), &v) == nil && v.Set != nil {
				applied.Sets[v.Version] = v.Set
			}
		}
	}
	c := startLive(t, applied)
	from, to := busiestHour(events)
	var plain, live, rules, added, batches, inserts lengths
	var statements, read, wrote, changed, opened []int
	var own, database, databasePlain time.Duration
	var counted bool
	var databaseAtStart, plainAtStart time.Duration
	var ofRules, rulesOfJoin, joined time.Duration
	joinedEvents := 0
	flush := func(s engine.State) {
		if len(c.pending.events) == 0 {
			return
		}
		last := c.pending.events[len(c.pending.events)-1].Sequence
		items := c.changes(s, last)
		began := time.Now()
		tx, _, _ := c.begins(c.live, liveFactory)
		at := time.Now()
		c.puts(tx, liveFactory, c.pending.events)
		inserts = append(inserts, time.Since(at))
		c.works(items, s, last)
		c.sends(tx, c.writes(s))
		c.must(tx.Commit(c.ctx))
		took := time.Since(began)
		if len(c.pending.events) == eventsAtOnce {
			batches = append(batches, took+ofRules)
		}
		joined, rulesOfJoin, joinedEvents = joined+took, rulesOfJoin+ofRules, joinedEvents+len(c.pending.events)
		ofRules = 0
		c.wrote(s)
	}
	at := 0
	back := time.Now()
	_, state, err := engine.Replay(events, func(e ledger.Event, s engine.State) error {
		took := time.Since(back)
		defer func() { back = time.Now() }()
		i := at
		at++
		if i == from {
			cloudtest.Exec(t, c.live.Config().ConnString(), "VACUUM ANALYZE")
			databaseAtStart, counted = c.databaseProcessor(c.live)
			plainAtStart, _ = c.databaseProcessor(c.plain)
		}
		bare := c.bare(e)
		began := time.Now()
		c.follows(e, bare, s)
		took += time.Since(began)
		if i < from || i >= to {
			ofRules += took
			if len(c.pending.events) == eventsAtOnce || i == from-1 || i == len(events)-1 {
				flush(s)
			}
			return nil
		}
		items := c.changes(s, e.Sequence)
		one := func() {
			before := ownProcessor(t)
			lasted, asked, got, put := c.storesLive(e, items, s)
			own += ownProcessor(t) - before
			live, statements, read, wrote = append(live, lasted), append(statements, asked), append(read, got), append(wrote, put)
		}
		if i%2 == 0 {
			plain = append(plain, c.storesPlain(e))
			one()
		} else {
			one()
			plain = append(plain, c.storesPlain(e))
		}
		n := len(live) - 1
		rules, added = append(rules, took), append(added, live[n]-plain[n]+took)
		changed, opened = append(changed, len(items)), append(opened, len(s.Live))
		c.wrote(s)
		if i == to-1 {
			now, _ := c.databaseProcessor(c.live)
			nowPlain, _ := c.databaseProcessor(c.plain)
			database, databasePlain = now-databaseAtStart, nowPlain-plainAtStart
			c.agrees(s)
		}
		return nil
	})
	if err != nil {
		t.Fatal("the copy is not the whole ledger of a factory that this program can read")
	}
	c.agrees(state)
	cloudtest.Exec(t, c.live.Config().ConnString(), "VACUUM ANALYZE")

	hour := len(live)
	each := func(d time.Duration, n int) float64 {
		return float64(d) / float64(time.Millisecond) / float64(max(1, n))
	}
	t.Logf("the ledger: %d events, %d items, %d of them open; the busiest hour: %d events", len(events), len(state.Items), len(state.Live), hour)
	t.Logf("%-58s %8s %8s", "one event of the busiest hour, in ms", "median", "95th")
	t.Logf("%-58s %s", "lock to commit, the event alone", plain)
	t.Logf("%-58s %s", "lock to commit, with the live rows and without the rules", live)
	t.Logf("%-58s %s", "the rules", rules)
	t.Logf("%-58s %s", "added in all", added)
	t.Logf("%-58s %s", "statements, with begin and commit", numbersOf(statements))
	t.Logf("%-58s %s", "rows read for the live rows", numbersOf(read))
	t.Logf("%-58s %s", "statements that write live rows", numbersOf(wrote))
	t.Logf("%-58s %s", "items written", numbersOf(changed))
	t.Logf("%-58s %s", "items open", numbersOf(opened))
	t.Logf("%-58s %8.2f", "processor of the program for an event, mean, with the rules", each(own+rules.sum(), hour))
	if counted {
		t.Logf("%-58s %8.2f", "processor of Postgres for an event, mean", each(database, hour))
		t.Logf("%-58s %8.2f", "processor of Postgres for the event alone, mean", each(databasePlain, hour))
	} else {
		t.Log("the processor of Postgres cannot be read here, because it is not a process of this machine")
	}

	t.Logf("%-58s %8s %8s", "a ledger that joins, in ms", "median", "95th")
	t.Logf("%-58s %s", fmt.Sprintf("a batch of %d events, with the rules", eventsAtOnce), batches)
	t.Logf("%-58s %s", "of it, storing the events", inserts)
	t.Logf("%-58s %8.2f", "for each event, mean", each(joined+rulesOfJoin, joinedEvents))
	t.Logf("%-58s %8.2f", "of it, storing the event, mean", each(inserts.sum(), joinedEvents))
	t.Logf("%-58s %8.1f", "the ledger but for the hour, in s", (joined + rulesOfJoin).Seconds())

	now := time.Now()
	byLedger, begun := engine.Decide(c.applied, state, now), map[string]bool{}
	results := 0
	for id, it := range state.Items {
		if begun[id] = it.Begun(); isOpen(it) {
			results += len(it.Results)
		}
	}
	t.Logf("the open items hold %d results of gates; %d revisions came with an id that their item had, and with another base or other paths", results, c.again)
	events, state = nil, engine.State{}
	c.trails, c.bodies, c.worded, c.trailed, c.revisions, c.pending = nil, nil, nil, nil, nil, nil
	runtime.GC()

	var loads, readings, first, stored lengths
	var ofFirst, ofLoads, ofStored, postgresOfFirst, postgresOfLoads, postgresOfStored time.Duration
	var l liveLoad
	var due []engine.Action
	measure := func(all *lengths, own, database *time.Duration, do func()) {
		before := ownProcessor(t)
		was, _ := c.databaseProcessor(c.live)
		began := time.Now()
		do()
		*all = append(*all, time.Since(began))
		*own += ownProcessor(t) - before
		is, _ := c.databaseProcessor(c.live)
		*database += is - was
	}
	held := heldRevisions{}
	for range liveLoads {
		measure(&first, &ofFirst, &postgresOfFirst, func() {
			tx, err := c.live.BeginTx(c.ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			c.must(err)
			held = heldRevisions{}
			l = c.loads(tx, held, false)
			c.must(tx.Commit(c.ctx))
			c.decides(l.state, now)
		})
		measure(&loads, &ofLoads, &postgresOfLoads, func() {
			tx, err := c.live.BeginTx(c.ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			c.must(err)
			began := time.Now()
			l = c.loads(tx, held, false)
			readings = append(readings, time.Since(began))
			c.must(tx.Commit(c.ctx))
			due = c.decides(l.state, now)
		})
		measure(&stored, &ofStored, &postgresOfStored, func() {
			tx, _, _ := c.begins(c.live, liveFactory)
			due := c.decides(c.loads(tx, held, false).state, now)
			for i := range due {
				due[i].Revision = engine.Revision{ID: due[i].Revision.ID}
				due[i].Carries = slices.Clone(due[i].Carries)
				for n := range due[i].Carries {
					due[i].Carries[n].Revision = engine.Revision{ID: due[i].Carries[n].Revision.ID}
				}
			}
			_, err := tx.Exec(c.ctx, "INSERT INTO trial.worked_out VALUES ($1, $2) ON CONFLICT (factory) DO UPDATE SET actions = excluded.actions", liveFactory, c.json(due))
			c.must(err)
			c.must(tx.Commit(c.ctx))
		})
	}
	same, differ, others := agreeing(byLedger, due, begun)
	t.Logf("%-58s %8s %8s", "what is next and why something waits, in ms", "median", "95th")
	t.Logf("%-58s %s", "at the first load of a copy, which reads each revision", first)
	t.Logf("%-58s %s", "at a load", loads)
	t.Logf("%-58s %s", "of it, reading the rows", readings)
	t.Logf("%-58s %s", "stored: load, work out, write, from the lock to commit", stored)
	t.Logf("%-58s %8d", "statements of a load, without begin and commit", l.statements)
	t.Logf("%-58s %8d", "rows of a load", l.rows)
	t.Logf("%-58s %8.2f", "processor of the program for a first load, mean", each(ofFirst, liveLoads))
	t.Logf("%-58s %8.2f", "processor of the program for a load, mean", each(ofLoads, liveLoads))
	t.Logf("%-58s %8.2f", "processor of the program for storing it, mean", each(ofStored, liveLoads))
	if counted {
		t.Logf("%-58s %8.2f", "processor of Postgres for a first load, mean", each(postgresOfFirst, liveLoads))
		t.Logf("%-58s %8.2f", "processor of Postgres for a load, mean", each(postgresOfLoads, liveLoads))
		t.Logf("%-58s %8.2f", "processor of Postgres for storing it, mean", each(postgresOfStored, liveLoads))
	}
	t.Logf("of %d actions by the ledger the rows give %d; %d differ at an item that has begun, and %d elsewhere", len(byLedger), same, differ, others)

	search := func(statement string) (all lengths) {
		for range liveSearches {
			began := time.Now()
			var n int
			c.must(c.live.QueryRow(c.ctx, statement, liveFactory, nowhereFound).Scan(&n))
			all = append(all, time.Since(began))
		}
		return all
	}
	t.Logf("%-58s %8s %8s", "a search through every item, in ms", "median", "95th")
	t.Logf("%-58s %s", "in words", search("SELECT count(*) FROM trial.live_items WHERE factory = $1 AND strpos(words, $2) <> 0"))
	t.Logf("%-58s %s", "in the ledger", search(`SELECT count(*) FROM trial.live_items i JOIN cloud.events e ON e.factory = i.factory AND e.sequence = i.worded
		WHERE i.factory = $1 AND strpos(lower((e.event::json->>'Evidence')::json->>'Text'), $2) <> 0`))

	rows, err := c.live.Query(c.ctx, `SELECT relname, n_live_tup, pg_table_size(relid) >> 10, pg_indexes_size(relid) >> 10, CASE WHEN n_tup_upd = 0 THEN 0 ELSE 100 * n_tup_hot_upd / n_tup_upd END
		FROM pg_stat_user_tables WHERE schemaname = 'trial' AND relname <> 'worked_out' OR schemaname = 'cloud' AND relname = 'events' ORDER BY relname`)
	c.must(err)
	t.Logf("%-20s %10s %10s %10s %10s", "table", "rows", "KiB", "indexes", "in place %")
	for rows.Next() {
		var name string
		var n, size, indexes, hot int64
		c.must(rows.Scan(&name, &n, &size, &indexes, &hot))
		t.Logf("%-20s %10d %10d %10d %10d", name, n, size, indexes, hot)
	}
	c.must(rows.Err())
}
