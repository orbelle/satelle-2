package frame

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	SortActivity = "activity"
	SortID       = "id"
	SortRaised   = "raised"
)

var Sorts = []string{SortActivity, SortID, SortRaised}

const (
	DefaultLimit = 50
	MaxLimit     = 200
)

var (
	ErrLimit  = fmt.Errorf("limit must be 1 to %d", MaxLimit)
	ErrCursor = errors.New("cursor is not one this list gave: start again from the first page")
)

type Query struct {
	State    string   `json:"state,omitempty"`
	Station  string   `json:"station,omitempty"`
	Member   string   `json:"member,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Tags     []string `json:"tag,omitempty"`
	Category string   `json:"category,omitempty"`
	RaisedBy string   `json:"raised_by,omitempty"`
	Mine     string   `json:"mine,omitempty"`
	Q        string   `json:"q,omitempty"`
	ID       string   `json:"id,omitempty"`
	Sort     string   `json:"sort,omitempty"`
	Limit    int      `json:"limit,omitempty"`
	Cursor   string   `json:"cursor,omitempty"`
}

func ParseQuery(v url.Values, me string) (Query, error) {
	q := Query{State: v.Get("state"), Station: v.Get("station"), Member: v.Get("member"), Kind: v.Get("kind"),
		Tags: given(v["tag"]), Category: v.Get("category"), RaisedBy: v.Get("raised_by"), Q: v.Get("q"), ID: v.Get("id"),
		Sort: v.Get("sort"), Limit: DefaultLimit, Cursor: v.Get("cursor")}
	if mine := v.Get("mine"); mine != "" && mine != "0" {
		q.Mine = me
	}
	if raw := v.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxLimit {
			return Query{}, ErrLimit
		}
		q.Limit = n
	}
	return q, q.check()
}

func given(values []string) []string {
	var out []string
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (q Query) Values() url.Values {
	v := url.Values{}
	set := func(key, value string) {
		if value != "" {
			v.Set(key, value)
		}
	}
	set("state", q.State)
	set("station", q.Station)
	set("member", q.Member)
	set("kind", q.Kind)
	for _, t := range q.Tags {
		v.Add("tag", t)
	}
	set("category", q.Category)
	set("raised_by", q.RaisedBy)
	if q.Mine != "" {
		v.Set("mine", "1")
	}
	set("q", q.Q)
	set("id", q.ID)
	if q.Sort != SortActivity {
		set("sort", q.Sort)
	}
	if q.Limit != DefaultLimit && q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	return v
}

func (q Query) check() error {
	if q.State != "" {
		if err := CheckState(q.State); err != nil {
			return err
		}
	}
	if q.Sort != "" && !slices.Contains(Sorts, q.Sort) {
		return fmt.Errorf("unknown sort %q; sorts: %s", q.Sort, strings.Join(Sorts, ", "))
	}
	if q.Limit < 0 || q.Limit > MaxLimit {
		return ErrLimit
	}
	return nil
}

type Row struct {
	Story
	Kind     string  `json:"kind"`
	RaisedBy string  `json:"raised_by"`
	Raised   string  `json:"raised"`
	Activity string  `json:"activity"`
	Priority string  `json:"priority"`
	Visits   []Visit `json:"visits"`
}

type Visit struct {
	Station    string `json:"station"`
	Visits     int    `json:"visits"`
	Rejections int    `json:"rejections"`
	Current    bool   `json:"current,omitempty"`
}

var moves = []string{"item.place", factory.OpAdvance, factory.OpReturn}

type StateCount struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

type Page struct {
	Seq    uint64       `json:"seq"`
	Sort   string       `json:"sort"`
	Limit  int          `json:"limit"`
	Total  int          `json:"total"`
	Counts []StateCount `json:"counts"`
	Rows   []Row        `json:"rows"`
	Next   string       `json:"next,omitempty"`
}

func List(s *factory.State, q Query, now time.Time) (Page, error) {
	var x Index
	x.Sync(s, now)
	return x.List(q, now)
}

type Index struct {
	mu      sync.Mutex
	state   *factory.State
	hub     string
	seq     uint64
	head    string
	entries map[string]*entry

	builds, updates atomic.Uint64
}

type entry struct {
	row      Row
	seqs     []uint64
	raisedBy string
	raised   int64
	activity int64
	refusals int
	claim    uint64
	visits   []Visit
	until    int64
	title    string
	named    bool
	shown    bool
}

func (x *Index) Builds() uint64  { return x.builds.Load() }
func (x *Index) Updates() uint64 { return x.updates.Load() }

func (x *Index) Sync(s *factory.State, now time.Time) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.sync(s, now)
}

func (x *Index) sync(s *factory.State, now time.Time) {
	if x.state == s {
		return
	}
	seq, head := s.Head()
	at, ok := s.IndexAt(x.seq)
	extends := x.state != nil && s.HubID == x.hub && seq >= x.seq && (x.seq == 0 || ok && at.Hash == x.head)
	if !extends {
		x.builds.Add(1)
		x.entries = map[string]*entry{}
		x.state, x.hub, x.seq, x.head = s, s.HubID, seq, head
		for _, r := range s.IndexSince(0) {
			x.note(s, r)
		}
		for id := range s.Items {
			x.refresh(id, now)
		}
		return
	}
	x.updates.Add(1)
	touched := map[string]bool{}
	every := false
	for _, r := range s.IndexSince(x.seq) {
		x.note(s, r)
		if it, ok := s.Items[r.Item]; ok {
			touched[r.Item] = true
			if it.Andon != nil && it.Andon.Item != "" {
				touched[it.Andon.Item] = true
			}
		} else {
			every = true
		}
	}
	x.state, x.seq, x.head = s, seq, head
	for id, it := range s.Items {
		if it.FollowUpOf != "" && touched[it.FollowUpOf] {
			touched[id] = true
		}
	}
	if every {
		for id := range s.Items {
			x.refresh(id, now)
		}
		return
	}
	for id := range touched {
		x.refresh(id, now)
	}
}

func (x *Index) note(s *factory.State, r factory.IndexRow) {
	if r.Item == "" {
		return
	}
	e := x.entries[r.Item]
	if e == nil {
		e = &entry{raisedBy: r.Actor, raised: millis(r.At)}
		x.entries[r.Item] = e
	}
	if (r.Operation == "story.new" || r.Operation == "submit" || r.Operation == factory.OpStoryImport) && !e.named {
		e.raisedBy, e.raised, e.named = r.Actor, millis(r.At), true
	}
	e.seqs = append(e.seqs, r.Sequence)
	e.activity = millis(r.At)
	switch r.Operation {
	case factory.OpWouldRefuse:
		e.refusals++
	case factory.OpClaim:
		e.claim = r.Sequence
	}
	if slices.Contains(moves, r.Operation) && !s.Reduced() {
		e.visit(eventAt(s, r.Item, r.Sequence).Station)
	}
}

func (e *entry) visit(station string) {
	if station == "" {
		return
	}
	for i := range e.visits {
		if e.visits[i].Station == station {
			e.visits[i].Visits++
			return
		}
	}
	e.visits = append(e.visits, Visit{Station: station, Visits: 1})
}

func visitsOf(it *factory.Item, e *entry, current string) []Visit {
	out := make([]Visit, 0, len(e.visits))
	for _, v := range e.visits {
		v.Rejections, v.Current = it.Rejections[v.Station], v.Station == current
		out = append(out, v)
	}
	for _, station := range slices.Sorted(maps.Keys(it.Rejections)) {
		if !slices.ContainsFunc(out, func(v Visit) bool { return v.Station == station }) && it.Rejections[station] > 0 {
			out = append(out, Visit{Station: station, Rejections: it.Rejections[station], Current: station == current})
		}
	}
	return out
}

func (x *Index) refresh(id string, now time.Time) {
	s := x.state
	it := s.Items[id]
	e := x.entries[id]
	if e == nil {
		return
	}
	e.shown, e.until = it != nil && listable(it), 0
	if !e.shown {
		return
	}
	var claim factory.Event
	if live(it, now) {
		e.until = it.Lease.Until
		if e.claim > 0 {
			claim = eventAt(s, id, e.claim)
		}
	}
	if parent := s.Items[it.FollowUpOf]; it.FollowUpOf != "" && parent != nil && live(parent, now) && (e.until == 0 || parent.Lease.Until < e.until) {
		e.until = parent.Lease.Until
	}
	row := Row{Story: story(s, it, claim, now), Kind: it.Kind, RaisedBy: e.raisedBy,
		Raised: stamp(e.raised), Activity: stamp(e.activity), Priority: factory.PriorityName(s.PriorityOf(it))}
	row.WouldRefuse = e.refusals
	current := ""
	if row.State != Done && row.State != Cancelled {
		current = it.Station
	}
	row.Visits = visitsOf(it, e, current)
	e.row, e.title = row, strings.ToLower(row.Title)
}

func listable(it *factory.Item) bool {
	return it.Kind != factory.RequestKind && it.Train == nil
}

func eventAt(s *factory.State, id string, seq uint64) factory.Event {
	if !s.Reduced() && seq <= uint64(len(s.Events)) && s.Events[seq-1].Sequence == seq {
		return s.Events[seq-1]
	}
	for _, e := range s.ItemEvents(id) {
		if e.Sequence == seq {
			return e
		}
	}
	return factory.Event{}
}

func millis(at string) int64 {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

func stamp(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

type cursor struct {
	Sort string `json:"s"`
	At   uint64 `json:"a"`
	Key  int64  `json:"k"`
	ID   string `json:"i"`
}

func (c cursor) encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(raw, sort string, head uint64) (cursor, error) {
	var c cursor
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(b, &c) != nil || c.Sort != sort || c.At > head || c.ID == "" {
		return cursor{}, ErrCursor
	}
	return c, nil
}

type match struct {
	e   *entry
	key int64
}

func (x *Index) List(q Query, now time.Time) (Page, error) {
	if err := q.check(); err != nil {
		return Page{}, err
	}
	q.Sort = cmp.Or(q.Sort, SortActivity)
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.state == nil {
		return Page{}, errors.New("the story index holds no ledger")
	}
	at := x.seq
	var after *cursor
	if q.Cursor != "" {
		c, err := decodeCursor(q.Cursor, q.Sort, x.seq)
		if err != nil {
			return Page{}, err
		}
		at, after = c.At, &c
	}
	counts := map[string]int{}
	var matches []match
	for id, e := range x.entries {
		if !e.shown || e.seqs[0] > at {
			continue
		}
		if e.until != 0 && e.until <= now.UnixMilli() {
			x.refresh(id, now)
		}
		if !q.matches(e) {
			continue
		}
		counts[e.row.State]++
		if q.State != "" && e.row.State != q.State {
			continue
		}
		matches = append(matches, match{e, x.key(e, q.Sort, at)})
	}
	slices.SortFunc(matches, func(a, b match) int { return order(q.Sort, a.key, a.e.row.ID, b.key, b.e.row.ID) })
	p := Page{Seq: x.seq, Sort: q.Sort, Limit: q.Limit, Total: len(matches), Rows: []Row{}}
	for _, st := range States {
		p.Counts = append(p.Counts, StateCount{State: st, Count: counts[st]})
	}
	if after != nil {
		from, _ := slices.BinarySearchFunc(matches, after, func(m match, c *cursor) int {
			if order(q.Sort, m.key, m.e.row.ID, c.Key, c.ID) <= 0 {
				return -1
			}
			return 1
		})
		matches = matches[from:]
	}
	shown := matches
	if q.Limit > 0 && len(shown) > q.Limit {
		shown = shown[:q.Limit]
		last := shown[len(shown)-1]
		p.Next = cursor{Sort: q.Sort, At: at, Key: last.key, ID: last.e.row.ID}.encode()
	}
	for _, m := range shown {
		p.Rows = append(p.Rows, m.e.row)
	}
	return p, nil
}

func (x *Index) key(e *entry, sort string, at uint64) int64 {
	switch sort {
	case SortRaised:
		return e.raised
	case SortActivity:
		last := e.seqs[len(e.seqs)-1]
		if last <= at {
			return e.activity
		}
		i, _ := slices.BinarySearch(e.seqs, at+1)
		if i == 0 {
			return 0
		}
		r, ok := x.state.IndexAt(e.seqs[i-1])
		if !ok {
			return e.activity
		}
		return millis(r.At)
	}
	return 0
}

func order(sort string, aKey int64, aID string, bKey int64, bID string) int {
	switch {
	case aKey == bKey || sort == SortID:
	case sort == SortActivity && aKey > bKey, sort == SortRaised && aKey < bKey:
		return -1
	default:
		return 1
	}
	return strings.Compare(aID, bID)
}

func (q Query) matches(e *entry) bool {
	r := &e.row
	switch {
	case q.Station != "" && r.Station != q.Station,
		q.Member != "" && r.Member != q.Member,
		q.Kind != "" && r.Kind != q.Kind,
		q.Category != "" && r.Category != q.Category,
		q.RaisedBy != "" && e.raisedBy != q.RaisedBy,
		q.ID != "" && !strings.HasPrefix(r.ID, q.ID),
		q.Q != "" && !strings.Contains(e.title, strings.ToLower(q.Q)):
		return false
	}
	if q.Mine != "" && e.raisedBy != q.Mine && (r.Who == nil || r.Who.Agent != q.Mine && r.Who.Person != q.Mine) {
		return false
	}
	for _, t := range q.Tags {
		if !slices.Contains(r.Tags, t) {
			return false
		}
	}
	return true
}
