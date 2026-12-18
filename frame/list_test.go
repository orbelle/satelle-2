package frame

import (
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

type clock struct {
	mu   sync.Mutex
	at   time.Time
	step time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(c.step)
	return c.at
}

func (c *clock) hold(step time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.step = step
}

func listFactory(t *testing.T) (*factory.Factory, *clock) {
	t.Helper()
	c := &clock{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), step: time.Second}
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.EventClock = c.now
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{factory.IntakeRole, factory.OperatorRole}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dave", kernel.Principal{Person: true, Roles: []string{"operator", "developer"}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Role: "developer", Agent: "claude", Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Name, p.Mode = "app", kernel.Observe
		p.Members = map[string]kernel.Member{"self": {}, "app": {}}
		p.Policies = map[string]struct {
			Mode, Role string
			Version    int
		}{"paid-service": {Mode: "decision", Role: "operator", Version: 1}}
		p.Screening.OpenCap = 3
		return p, strings.Repeat("c0", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f, c
}

func raiseStory(t *testing.T, f *factory.Factory, actor string, st factory.StoryFile) string {
	t.Helper()
	r, err := f.NewStory(actor, st)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory(actor, r.ID); err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func snapshot(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ids(rows []Row) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func sorted(v ...string) []string {
	out := append([]string{}, v...)
	slices.Sort(out)
	return out
}

type labelled struct {
	f                             *factory.Factory
	c                             *clock
	login, ledger, chips, claimed string
}

func labelledFactory(t *testing.T) labelled {
	t.Helper()
	f, c := listFactory(t)
	l := labelled{f: f, c: c}
	l.login = raiseStory(t, f, "bob", factory.StoryFile{Title: "Fix the login page", Tags: []string{"web", "cli"}, Category: "feature"})
	l.ledger = raiseStory(t, f, "carol", factory.StoryFile{Title: "Ledger speed", Member: "app", Tags: []string{"cli"}, Category: "fix"})
	l.chips = raiseStory(t, f, "bob", factory.StoryFile{Title: "Web chips", Tags: []string{"web"}, Category: "feature"})
	l.claimed = raiseStory(t, f, "bob", factory.StoryFile{Title: "Claimed work", Category: "fix"})
	if err := f.Park("bob", l.chips, "later"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("dave", factory.Claim{Item: l.claimed, Interactive: true}); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestListFiltersCombineAndLiveInTheQueryStringAC2(t *testing.T) {
	l := labelledFactory(t)
	s := snapshot(t, l.f)
	now := time.Now()
	for _, tt := range []struct {
		query, me string
		want      []string
	}{
		{"", "", sorted(l.login, l.ledger, l.chips, l.claimed)},
		{"state=parked", "", []string{l.chips}},
		{"state=running", "", []string{l.claimed}},
		{"station=backlog", "", sorted(l.login, l.ledger, l.chips, l.claimed)},
		{"station=code", "", []string{}},
		{"member=app", "", []string{l.ledger}},
		{"kind=story", "", sorted(l.login, l.ledger, l.chips, l.claimed)},
		{"kind=bug", "", []string{}},
		{"tag=web", "", sorted(l.login, l.chips)},
		{"tag=web&tag=cli", "", []string{l.login}},
		{"tag=", "", sorted(l.login, l.ledger, l.chips, l.claimed)},
		{"tag=&tag=web&tag=", "", sorted(l.login, l.chips)},
		{"category=fix", "", sorted(l.ledger, l.claimed)},
		{"raised_by=carol", "", []string{l.ledger}},
		{"mine=1", "dave", []string{l.claimed}},
		{"mine=1", "carol", []string{l.ledger}},
		{"q=LEDGER", "", []string{l.ledger}},
		{"id=" + l.login[:len(l.login)-1], "", []string{l.login}},
		{"member=self&category=feature&tag=web", "", sorted(l.login, l.chips)},
		{"member=self&category=feature&tag=web&state=queued", "", []string{l.login}},
	} {
		v, err := url.ParseQuery(tt.query + "&sort=id")
		if err != nil {
			t.Fatal(err)
		}
		q, err := ParseQuery(v, tt.me)
		if err != nil {
			t.Fatalf("%s: %v", tt.query, err)
		}
		p, err := List(s, q, now)
		if err != nil {
			t.Fatalf("%s: %v", tt.query, err)
		}
		if got := ids(p.Rows); !slices.Equal(got, tt.want) {
			t.Errorf("AC2 %s: %v, want %v", tt.query, got, tt.want)
		}
		again, err := ParseQuery(q.Values(), tt.me)
		if err != nil || !reflect.DeepEqual(again, q) {
			t.Errorf("AC2 %s: the query string %q does not carry the list (%+v, %v)", tt.query, q.Values().Encode(), again, err)
		}
	}
}

func TestOneStateVocabularyAC3(t *testing.T) {
	l := labelledFactory(t)
	s := snapshot(t, l.f)
	now := time.Now()
	p, err := List(s, Query{}, now)
	if err != nil {
		t.Fatal(err)
	}
	fr := Build(s, Settings{Now: now})
	built := map[string]string{}
	for _, st := range fr.Stories {
		built[st.ID] = st.State
	}
	for _, r := range p.Rows {
		if !slices.Contains(States, r.State) || built[r.ID] != r.State || StateOf(s, s.Items[r.ID], now) != r.State {
			t.Errorf("AC3: %s is %q in the list, %q in the frame, %q by StateOf", r.ID, r.State, built[r.ID], StateOf(s, s.Items[r.ID], now))
		}
	}
	if built[l.chips] != Parked || built[l.claimed] != Running || built[l.login] != Queued {
		t.Errorf("AC3: frame states %v", built)
	}
	if !slices.Equal(States, []string{"queued", "unconfirmed", "unplaced", "running", "gates", "waiting", "held", "parked", "done", "cancelled"}) {
		t.Errorf("AC3: States %v", States)
	}
	for _, bad := range []string{"approval", "escaped", "inbox", "starved"} {
		err := CheckState(bad)
		if err == nil || !strings.Contains(err.Error(), strings.Join(States, ", ")) {
			t.Errorf("AC3: state %q: %v", bad, err)
		}
		if _, err := ParseQuery(url.Values{"state": {bad}}, ""); err == nil || !strings.Contains(err.Error(), strings.Join(States, ", ")) {
			t.Errorf("AC3: ?state=%s: %v", bad, err)
		}
		if _, err := List(s, Query{State: bad}, now); err == nil {
			t.Errorf("AC3: List state %q was not refused", bad)
		}
	}
	blank, err := factory.InitOwned(testutil.TempDir(t), "blank", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	id := raiseStory(t, blank, "bob", factory.StoryFile{Title: "Before any policy"})
	bs := snapshot(t, blank)
	if got := StateOf(bs, bs.Items[id], now); got != Unplaced {
		t.Errorf("AC3: a story on no station is %q", got)
	}
}

func TestStateCountsForTheFilterAC4(t *testing.T) {
	l := labelledFactory(t)
	s := snapshot(t, l.f)
	counts := func(q Query) map[string]int {
		p, err := List(s, q, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		var order []string
		for _, c := range p.Counts {
			order = append(order, c.State)
			if c.Count > 0 {
				out[c.State] = c.Count
			}
		}
		if !slices.Equal(order, States) {
			t.Errorf("AC4: counts in order %v", order)
		}
		return out
	}
	if got := counts(Query{Tags: []string{"web"}}); !reflect.DeepEqual(got, map[string]int{Queued: 1, Parked: 1}) {
		t.Errorf("AC4: tag web counts %v", got)
	}
	if got := counts(Query{Tags: []string{"web"}, State: Parked}); !reflect.DeepEqual(got, map[string]int{Queued: 1, Parked: 1}) {
		t.Errorf("AC4: the state filter changed the counts: %v", got)
	}
	if got := counts(Query{Category: "fix"}); !reflect.DeepEqual(got, map[string]int{Queued: 1, Running: 1}) {
		t.Errorf("AC4: category fix counts %v", got)
	}
}

func TestSortOrdersAndTiesByIDAC5(t *testing.T) {
	f, c := listFactory(t)
	first := raiseStory(t, f, "bob", factory.StoryFile{Title: "first"})
	c.hold(time.Minute)
	second := raiseStory(t, f, "bob", factory.StoryFile{Title: "second"})
	c.hold(time.Minute)
	third := raiseStory(t, f, "bob", factory.StoryFile{Title: "third"})
	c.now()
	c.hold(0)
	tieA := raiseStory(t, f, "bob", factory.StoryFile{Title: "tie a"})
	tieB := raiseStory(t, f, "bob", factory.StoryFile{Title: "tie b"})
	c.hold(time.Hour)
	if err := f.Park("bob", first, "touch it"); err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	list := func(sort string) []string {
		p, err := List(s, Query{Sort: sort}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return ids(p.Rows)
	}
	ties := sorted(tieA, tieB)
	if got, want := list(""), append(append([]string{first}, ties...), third, second); !slices.Equal(got, want) {
		t.Errorf("AC5: activity (default) %v, want %v", got, want)
	}
	if got, want := list(SortActivity), list(""); !slices.Equal(got, want) {
		t.Errorf("AC5: sort=activity %v is not the default %v", got, want)
	}
	if got, want := list(SortRaised), append([]string{first, second, third}, ties...); !slices.Equal(got, want) {
		t.Errorf("AC5: raised %v, want %v", got, want)
	}
	if got, want := list(SortID), sorted(first, second, third, tieA, tieB); !slices.Equal(got, want) {
		t.Errorf("AC5: id %v, want %v", got, want)
	}
	if _, err := List(s, Query{Sort: "title"}, time.Now()); err == nil || !strings.Contains(err.Error(), "activity, id, raised") {
		t.Errorf("AC5: an unknown sort: %v", err)
	}
}

func TestCursorPagingSkipsNoneAndRepeatsNoneAC6(t *testing.T) {
	for _, sort := range Sorts {
		t.Run(sort, func(t *testing.T) {
			f, _ := listFactory(t)
			var existed []string
			for i := range 7 {
				existed = append(existed, raiseStory(t, f, "bob", factory.StoryFile{Title: "story " + string(rune('a'+i))}))
			}
			x := &Index{}
			read := func(cursor string) Page {
				s := snapshot(t, f)
				x.Sync(s, time.Now())
				p, err := x.List(Query{Sort: sort, Limit: 3, Cursor: cursor}, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			p := read("")
			seen := ids(p.Rows)
			parked := map[string]bool{}
			if len(p.Rows) != 3 || p.Next == "" || p.Total != 7 {
				t.Fatalf("AC6: first page %v next %q total %d", seen, p.Next, p.Total)
			}
			for p.Next != "" {
				raiseStory(t, f, "bob", factory.StoryFile{Title: "added before page " + string(rune('a'+len(seen)))})
				for _, id := range existed {
					if !slices.Contains(seen, id) && !parked[id] {
						parked[id] = true
						if err := f.Park("bob", id, "active between pages"); err != nil {
							t.Fatal(err)
						}
						break
					}
				}
				p = read(p.Next)
				seen = append(seen, ids(p.Rows)...)
			}
			if got, want := sorted(seen...), sorted(existed...); !slices.Equal(got, want) {
				t.Errorf("AC6: paged %v, want each of %v once", seen, existed)
			}
		})
	}
	f, _ := listFactory(t)
	s := snapshot(t, f)
	if _, err := ParseQuery(url.Values{"limit": {"201"}}, ""); !errors.Is(err, ErrLimit) {
		t.Errorf("AC6: limit 201: %v", err)
	}
	if q, err := ParseQuery(url.Values{"limit": {"200"}}, ""); err != nil || q.Limit != 200 {
		t.Errorf("AC6: limit 200: %+v %v", q, err)
	}
	if q, err := ParseQuery(url.Values{}, ""); err != nil || q.Limit != DefaultLimit || DefaultLimit != 50 {
		t.Errorf("AC6: default limit: %+v %v", q, err)
	}
	if _, err := List(s, Query{Limit: 201}, time.Now()); !errors.Is(err, ErrLimit) {
		t.Errorf("AC6: List limit 201: %v", err)
	}
	if _, err := List(s, Query{Cursor: "not-a-cursor"}, time.Now()); !errors.Is(err, ErrCursor) {
		t.Errorf("AC6: a forged cursor: %v", err)
	}
}

func TestIndexUpdatesFromAppendedEventsAC10(t *testing.T) {
	f, _ := listFactory(t)
	a := raiseStory(t, f, "bob", factory.StoryFile{Title: "a"})
	raiseStory(t, f, "bob", factory.StoryFile{Title: "b"})
	x := &Index{}
	x.Sync(snapshot(t, f), time.Now())
	if x.Builds() != 1 || x.Updates() != 0 {
		t.Fatalf("AC10: builds %d updates %d", x.Builds(), x.Updates())
	}
	if err := f.Park("bob", a, "appended"); err != nil {
		t.Fatal(err)
	}
	c := raiseStory(t, f, "carol", factory.StoryFile{Title: "c"})
	s := snapshot(t, f)
	x.Sync(s, time.Now())
	if x.Builds() != 1 || x.Updates() != 1 {
		t.Fatalf("AC10: the appended events refolded the index: builds %d updates %d", x.Builds(), x.Updates())
	}
	p, err := x.List(Query{Sort: SortID}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	state := map[string]string{}
	for _, r := range p.Rows {
		state[r.ID] = r.State
	}
	if state[a] != Parked || state[c] != Queued || len(p.Rows) != 3 {
		t.Fatalf("AC10: the list does not reflect the appended events: %v", state)
	}
	agrees := func(step string) {
		t.Helper()
		s := snapshot(t, f)
		x.Sync(s, time.Now())
		got, err := x.List(Query{Sort: SortID}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		want, err := List(s, Query{Sort: SortID}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Rows, want.Rows) {
			t.Fatalf("AC10 AC1: after %s the index serves %+v, frame.List %+v", step, got.Rows, want.Rows)
		}
	}
	ask, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay?", Item: c,
		Options: []factory.AndonOption{{ID: "pay"}, {ID: "stop"}}})
	if err != nil {
		t.Fatal(err)
	}
	agrees("request.new linking " + c)
	if err := f.Answer("dave", ask.ID, "pay", ""); err != nil {
		t.Fatal(err)
	}
	agrees("request.answered linking " + c)
	builds := x.Builds()
	other, _ := listFactory(t)
	raiseStory(t, other, "bob", factory.StoryFile{Title: "another ledger"})
	x.Sync(snapshot(t, other), time.Now())
	if x.Builds() != builds+1 {
		t.Fatalf("AC10: another ledger was not indexed whole: builds %d", x.Builds())
	}
}
