package pages_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
	"github.com/orbelle/satelle/v2/web/assets"
)

var (
	machine = engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	patron  = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"patron"}}
)

type source struct {
	mu        sync.Mutex
	factories []pages.Factory
	events    map[string][]ledger.Event
	hosts     []cloud.Host
	calls     int
	listed    int
	about     int
	read      int
	after     uint64
	asked     int
	stopAt    int
	acts      []cloud.Act
	settles   func()
	stop      func()
	person    string
	looked    int
	others    int
	seen      []cloud.Host
	unseen    error
	closed    string
	staffed   bool
	rights    []string
	crew      cloud.Crew
	changed   []cloud.CrewChange
	slack     *cloud.SlackLink
	github    *cloud.GitHubLink
	issues    []troubled
	turn      int64
}

type personKey struct{}

type passedKey struct{}

func (s *source) of(ctx context.Context) string {
	person, _ := ctx.Value(personKey{}).(string)
	return cmp.Or(person, s.person, "ann")
}

func (s *source) Account(ctx context.Context) string { return s.of(ctx) }

func (s *source) Access(ctx context.Context, factory string) pages.Access {
	if s.rights != nil {
		return pages.Access{Rights: s.rights}
	}
	if !s.staffed {
		return pages.Access{Rights: staff.Rights()}
	}
	s.mu.Lock()
	events := s.events[factory]
	s.mu.Unlock()
	applied, _, err := engine.Fold(events)
	set := applied.Sets[applied.Current]
	if err != nil || set == nil {
		return pages.Access{}
	}
	return pages.Access{Rights: applied.StaffOf(set).Rights(s.of(ctx))}
}

func (s *source) HeldSender(context.Context, string, int64) (string, error) {
	return "", cloud.ErrNotFound
}

func (s *source) Crew(context.Context, string) (cloud.Crew, error) { return s.crew, nil }

func (s *source) ChangeCrew(_ context.Context, _ string, c cloud.CrewChange) (secret string, err error) {
	s.changed = append(s.changed, c)
	if c.Do == pages.DoService || c.Do == pages.DoRekey {
		return "the-key-of-" + c.Name, nil
	}
	if c.Do != pages.DoInvite {
		return "", nil
	}
	s.crew.Invitations = append(s.crew.Invitations, cloud.Invitation{ID: int64(len(s.changed)), Name: c.Name, Role: c.Role, By: "ann", Address: c.Address, Expires: beaten.Add(7 * 24 * time.Hour)})
	return "http://satelle.example/invitation/" + strings.Repeat("a-secret-word-", 4), nil
}

func (s *source) Slack(context.Context, string) (cloud.SlackLink, error) {
	if s.slack == nil {
		return cloud.SlackLink{}, cloud.ErrNotFound
	}
	return *s.slack, nil
}

func (s *source) ChangeSlack(_ context.Context, _ string, c cloud.SlackChange) error {
	if c.Do == pages.DoLeave {
		s.slack.Channels = slices.DeleteFunc(s.slack.Channels, func(on cloud.SlackChannel) bool { return on.ID == c.Channel })
	}
	return nil
}

func (s *source) GitHub(context.Context, string) (cloud.GitHubLink, error) {
	if s.github == nil {
		return cloud.GitHubLink{}, cloud.ErrNotFound
	}
	return *s.github, nil
}

func (s *source) ChangeGitHub(context.Context, string, cloud.GitHubChange) error { return nil }

func (s *source) Factories(context.Context) ([]pages.Factory, error) {
	s.listed++
	s.others++
	return s.factories, nil
}

func (s *source) Events(ctx context.Context, factory string, after uint64, each func(ledger.Event) error) error {
	s.mu.Lock()
	events, ok := s.events[factory]
	ok = ok && factory != s.closed
	s.calls++
	s.after = after
	s.mu.Unlock()
	if !ok {
		return errors.New("there is no such ledger")
	}
	for _, e := range events[after:] {
		s.mu.Lock()
		s.read++
		if s.read == s.stopAt {
			s.stop()
		}
		s.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		e.Evidence = strings.Clone(e.Evidence)
		if err := each(e); err != nil {
			return err
		}
	}
	return nil
}

func (s *source) Ledger(_ context.Context, factory string, span ledger.Span, most int, each func(ledger.Event) bool) error {
	s.mu.Lock()
	events := slices.DeleteFunc(slices.Clone(s.events[factory]), func(e ledger.Event) bool { return e.Sequence < span.From || e.Sequence > span.To })
	s.mu.Unlock()
	if span.Newest {
		slices.Reverse(events)
	}
	for _, e := range events[:min(most, len(events))] {
		if !each(e) {
			return nil
		}
	}
	return nil
}

func (s *source) Hosts(context.Context, string) ([]cloud.Host, error) {
	s.asked++
	return s.hosts, nil
}

func (s *source) Look(ctx context.Context, factory string) func(context.Context) (pages.Seen, error) {
	return func(context.Context) (pages.Seen, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.looked++
		return pages.Seen{Head: uint64(len(s.events[factory])), Hosts: s.seen}, s.unseen
	}
}

type troubled struct {
	cloud.Issue
	clearers map[string]bool
}

func (s *source) Issues(ctx context.Context, _ string) (open []cloud.Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range s.issues {
		if i.Ended.IsZero() {
			i.Cleared = i.clearers[s.of(ctx)]
			open = append(open, i.Issue)
		}
	}
	return open
}

func (s *source) Issue(_ context.Context, _, id string) (cloud.Issue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range s.issues {
		if i.ID == id {
			return i.Issue, nil
		}
	}
	return cloud.Issue{}, cloud.ErrNotFound
}

func (s *source) Ended(_ context.Context, _ string, skip, most int) (all []cloud.Issue, _ error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range s.issues {
		if !i.Ended.IsZero() {
			all = append(all, i.Issue)
		}
	}
	slices.SortStableFunc(all, func(a, b cloud.Issue) int { return b.Ended.Compare(a.Ended) })
	all = all[min(skip, len(all)):]
	return all[:min(most, len(all))], nil
}

func (s *source) Clear(ctx context.Context, _, id string, level int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.issues {
		if i := &s.issues[n]; i.ID == id && i.Ended.IsZero() && i.Level <= level {
			i.clearers[s.of(ctx)] = true
			i.Entries = append(i.Entries, cloud.IssueEntry{At: time.Now(), What: cloud.IssueCleared, Level: i.Level, Who: s.of(ctx)})
		}
	}
	return nil
}

func (s *source) Watched(ctx context.Context, each func(ctx context.Context, factory string)) error {
	for _, f := range s.factories {
		each(ctx, f.ID)
	}
	if passed, ok := ctx.Value(passedKey{}).(context.CancelFunc); ok {
		passed()
	}
	return nil
}

func (s *source) Noting(ctx context.Context, factory string) ([]cloud.Issue, int64, error) {
	s.mu.Lock()
	turn := s.turn
	s.mu.Unlock()
	return s.Issues(ctx, factory), turn, nil
}

func (s *source) Note(_ context.Context, _ string, turn int64, begun, changed, ended []cloud.Issue) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if turn != s.turn {
		return false, nil
	}
	s.turn++
	for _, c := range changed {
		i := &s.issues[slices.IndexFunc(s.issues, func(i troubled) bool { return i.ID == c.ID })]
		i.Place, i.Words, i.Level = c.Place, c.Words, c.Level
		for _, e := range c.Entries {
			e.At = time.Now()
			if i.Entries = append(i.Entries, e); e.What == cloud.IssueWorse {
				clear(i.clearers)
			}
		}
	}
	for _, e := range ended {
		s.issues[slices.IndexFunc(s.issues, func(i troubled) bool { return i.ID == e.ID })].Ended = time.Now()
	}
	for _, i := range begun {
		i.ID, i.Began = fmt.Sprintf("iss_%08x", len(s.issues)+1), time.Now()
		s.issues = append(s.issues, troubled{i, map[string]bool{}})
	}
	return true, nil
}

func (s *source) LookAll(context.Context) func(context.Context) (pages.Seen, error) {
	return func(context.Context) (pages.Seen, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.looked++
		return pages.Seen{Factories: slices.Clone(s.factories)}, s.unseen
	}
}

func (s *source) beat(hosts ...cloud.Host) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hosts, s.seen = hosts, hosts
}

func (s *source) Acts(_ context.Context, _ string, about ...string) (found []cloud.Act, _ error) {
	s.about++
	s.others++
	if settles := s.settles; settles != nil {
		s.settles = nil
		settles()
	}
	newest := map[string]string{}
	for _, a := range s.acts {
		newest[a.About] = a.ID
	}
	for _, a := range s.acts {
		if slices.Contains(about, a.ID) || slices.Contains(about, a.About) && (a.Event == 0 || newest[a.About] == a.ID) {
			found = append(found, a)
		}
	}
	return found, nil
}

func (s *source) Who(ctx context.Context, _ string) (client, person string) {
	return "Claude for " + s.of(ctx), s.of(ctx)
}

func (s *source) SendFor(ctx context.Context, _ string, a cloud.Act, proposed bool) error {
	if !slices.ContainsFunc(s.acts, func(o cloud.Act) bool { return o.ID == a.ID }) {
		a.By, a.Person = s.Who(ctx, "")
		if a.Made = time.Now(); proposed {
			a.Proposed = a.By
		}
		s.acts = append(s.acts, a)
	}
	return nil
}

func (s *source) Post(context.Context, uint64, func([]cloud.Act, bool) (cloud.Act, error)) (string, time.Duration, error) {
	return "", 0, errors.New("nobody posts here")
}

func (s *source) Posts(context.Context, string) ([]cloud.Act, error) { return nil, nil }

func (s *source) TakeBackFor(ctx context.Context, factory, act string) error {
	return s.TakeBack(ctx, factory, act)
}

func (s *source) Send(_ context.Context, _ string, a cloud.Act) error {
	if i := slices.IndexFunc(s.acts, func(o cloud.Act) bool { return o.ID == a.ID && o.Waiting() }); i >= 0 {
		a.Proposed = s.acts[i].Proposed
		s.acts = slices.Delete(s.acts, i, i+1)
	}
	if !slices.ContainsFunc(s.acts, func(o cloud.Act) bool { return o.ID == a.ID }) {
		a.By, a.Made = "ann", time.Now()
		s.acts = append(s.acts, a)
	}
	return nil
}

func (s *source) TakeBack(ctx context.Context, factory, act string) error {
	i := slices.IndexFunc(s.acts, func(a cloud.Act) bool { return a.ID == act })
	if i < 0 {
		return nil
	}
	a := &s.acts[i]
	_, by := s.Who(ctx, "")
	taken := a.Handed || slices.ContainsFunc(s.events[factory], func(e ledger.Event) bool { return e.Session == act })
	switch back := cloud.BackOf(act); {
	case a.Back:
	case a.What != cloud.ActReply || !taken:
		a.Back, a.BackBy, a.BackAt = true, by, time.Now()
	case !slices.ContainsFunc(s.acts, func(a cloud.Act) bool { return a.ID == back }):
		s.acts = append(s.acts, cloud.Act{ID: back, By: by, What: cloud.ActTakeBack, About: a.About, To: act, Made: time.Now()})
	}
	return nil
}

type store struct {
	source  *source
	factory string
}

func (s store) Read(after uint64) ([]ledger.Event, error) {
	return s.source.events[s.factory][after:], nil
}

func (s store) Append(events []ledger.Event) error {
	s.source.mu.Lock()
	defer s.source.mu.Unlock()
	s.source.events[s.factory] = append(s.source.events[s.factory], events...)
	return nil
}

type world struct {
	t       *testing.T
	source  *source
	book    *engine.Book
	handler http.Handler

	still bool
}

var site = pages.Site{
	Layout: func(r *http.Request) assets.Layout {
		who := cmp.Or(r.Header.Get("Person"), "ann")
		return assets.Layout{Home: "/", Styles: []string{"css/pages.css"}, Account: &assets.Account{Name: who, Email: who + "@example.com", Settings: "/settings", Clients: "/clients", SignOut: "/auth/logout", Form: "token"}}
	},
	Fault: func(w http.ResponseWriter, _ *http.Request, err error) {
		status := http.StatusInternalServerError
		var refused cloud.Fault
		if errors.As(err, &refused) {
			status = refused.Status
		}
		if errors.Is(err, pages.ErrNotFound) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
	},
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldAt(t, time.Now)
}

func newWorldAt(t *testing.T, now func() time.Time) *world {
	t.Helper()
	s := &source{factories: []pages.Factory{{ID: "fac_1", Name: "Scriptorium"}}, events: map[string][]ledger.Event{"fac_1": nil, "fac_2": nil}}
	book, err := engine.Open(store{s, "fac_1"}, "desk", now)
	if err != nil {
		t.Fatal(err)
	}
	set, err := engine.Load("testdata/factory")
	if err != nil {
		t.Fatal(err)
	}
	set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
	w := &world{t: t, source: s, book: book, handler: pages.New(s, site, pages.Kept)}
	_, err = book.Apply(set, patron)
	w.must(err)
	return w
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) create(id string, c engine.Created) {
	w.t.Helper()
	c.Revision = engine.Revision{ID: "rev-" + id}
	w.must(w.book.Create(id, c, patron))
}

func (w *world) next(id string) engine.Action {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait })
	if i < 0 {
		w.t.Fatalf("nothing is due for %s: %+v", id, due)
	}
	return due[i]
}

func (w *world) start(id string) engine.Action {
	w.t.Helper()
	a := w.next(id)
	w.must(w.book.Do(a, machine, "desk"))
	return a
}

type revisions struct{ *engine.Book }

func (r revisions) Revision(_ context.Context, id string) (engine.Revision, error) {
	it, _, err := r.Item(id)
	return it.Revision, err
}

type runs func()

func (r runs) Run(context.Context, engine.Action) engine.Report {
	r()
	return engine.Report{}
}

func (w *world) startsAt(id, worker, name string, by engine.Actor) engine.Action {
	w.t.Helper()
	a := w.next(id)
	ctx, cancel := context.WithCancel(w.t.Context())
	defer cancel()
	loop := engine.Loop{Book: w.book, By: by, Every: time.Millisecond, Revisions: revisions{w.book}, Names: func(string) string { return name },
		Take: func(due engine.Action) (string, []string) {
			if due.Item != id {
				return "", nil
			}
			return worker, nil
		},
		Runners: map[engine.Kind]engine.Runner{a.Kind: runs(cancel)}}
	if err := loop.Settle(ctx); !errors.Is(err, context.Canceled) {
		w.t.Fatalf("%s does not start at %s: %v", id, name, err)
	}
	return a
}

func (w *world) finish(a engine.Action, v engine.Verdict, reason string, by engine.Actor) {
	w.t.Helper()
	r := a.Answer(v, reason)
	r.Session, r.Family = "ses-"+a.Gate, "bards"
	if by.Kind == ledger.KindPerson {
		r.Session, r.Family = "", ""
	}
	w.must(w.book.Finish(r, by))
}

func (w *world) work(id string) {
	w.t.Helper()
	w.finish(w.start(id), engine.Passed, "", machine)
}

func (w *world) toInking(id string) {
	w.t.Helper()
	w.work(id)
	w.start(id)
}

func (w *world) toPatron(id string) engine.Action {
	w.t.Helper()
	w.toInking(id)
	w.work(id)
	critic := w.start(id)
	w.finish(critic, engine.Passed, "it scans well", machine)
	return w.start(id)
}

func (w *world) get(path string, header ...string) *httptest.ResponseRecorder {
	w.t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	if person := r.Header.Get("Person"); person != "" {
		r = r.WithContext(context.WithValue(r.Context(), personKey{}, person))
	}
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r)
	return rec
}

var markup = regexp.MustCompile(`(?s)<[^>]*>`)

func words(body string) string {
	return strings.Join(strings.Fields(html.UnescapeString(markup.ReplaceAllString(body, " "))), " ")
}

func (w *world) lands(path string, header ...string) *httptest.ResponseRecorder {
	w.t.Helper()
	rec := w.get(path, header...)
	for range 3 {
		if rec.Code == http.StatusFound {
			rec = w.get(rec.Header().Get("Location"), header...)
		}
	}
	return rec
}

func (w *world) notes() {
	h, ok := w.handler.(*pages.Pages)
	if !ok || w.still {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.Run(context.WithValue(ctx, passedKey{}, cancel), log.New(w.t.Output(), "", 0))
}

func (w *world) page(path string) string {
	w.t.Helper()
	if !strings.Contains(path, "/changes") {
		w.notes()
	}
	return w.alone(path)
}

func (w *world) alone(path string) string {
	w.t.Helper()
	rec := w.lands(path)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%s answered %d: %s", path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func (w *world) shows(path string, want ...string) {
	w.t.Helper()
	text := words(w.page(path))
	for _, s := range want {
		if !strings.Contains(text, s) {
			w.t.Errorf("%s does not show %q:\n%s", path, s, text)
		}
	}
}

func (w *world) hides(path string, unwanted ...string) {
	w.t.Helper()
	text := words(w.page(path))
	for _, s := range unwanted {
		if strings.Contains(text, s) {
			w.t.Errorf("%s shows %q:\n%s", path, s, text)
		}
	}
}

func filled(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode to rain", Text: "It *pours*.\n<script>alert(1)</script><img src=\"http://elsewhere.example/x\">", Category: "verse", Tags: []string{"mood:wet", "long"}})
	w.create("sto_2", engine.Created{Title: "Sonnet of dust", Text: "Dry.", Category: "prose", Tags: []string{"mood:dry"}})
	w.create("sto_3", engine.Created{Title: "Lost limerick", Category: "verse"})
	w.create("sto_4", engine.Created{Title: "Ballad", Category: "verse"})
	w.create("sto_5", engine.Created{Title: "Untouched haiku"})
	w.toPatron("sto_1")
	w.toInking("sto_2")
	w.start("sto_2")
	w.toInking("sto_3")
	w.finish(w.start("sto_3"), engine.Failed, "the ink ran dry", machine)
	w.start("sto_3")
	w.finish(w.toPatron("sto_4"), engine.Passed, "I like it", patron)
	w.start("sto_4")
	return w
}

func TestTheOverviewShowsWhatStatusPrintsAC1(t *testing.T) {
	w := filled(t)
	w.shows(home, "Scriptorium", "sto_2 inking scribe @ desk Sonnet of dust", "Actions 3")
	w.shows(home+"machines", "Atelier", "2 of 4, busy")
	w.shows(home+"start/idea", "sto_5 idea backlog Untouched haiku")
	w.has("what sto_5 waits for", w.openedAt(home+"start/idea", "s-sto_5"), "Why it waits gate worthy has no result that stands for this revision")
	w.shows(filter("queues/monday"), "queue monday holds 1 and waits to be started by person", "sto_4 shelf next Ballad")
	w.has("what sto_4 waits for", w.openedAt(filter("queues/monday"), "s-sto_4"), "Why it waits waits in queue monday")
	w.shows(home+"needs",
		"sto_1 inking operator Ode to rain: patron is asked to pass it",
		"sto_3 ! limbo orchestrator Lost limerick: the ink ran dry",
		"Queue waits operator queue monday holds 1 and waits to be started by person")
	w.shows("/f/", "Scriptorium no machine last event", "Actions 3")
	w.shows(listed+"/sto_3", "Last move the ink ran dry")
	w.hides(listed+"/sto_3", "Needs a person")

	w.must(w.book.Do(w.offer(), patron, ""))
	w.shows("/f/fac_1/stories?kind=task", "tsk_1", "rolling")
	w.shows("/f/fac_1/stories/tsk_1", "workflow :press", "Carries 1 Ballad")
	w.shows("/f/fac_1/stories/sto_4", "Carried by tsk_1")
}

func (w *world) offer() engine.Action {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Kind == engine.KindOffer })
	if i < 0 {
		w.t.Fatal("no queue is offered")
	}
	a := due[i]
	a.Item = "tsk_1"
	return a
}

func TestStoriesAreFilteredByTheAddressAC2(t *testing.T) {
	w := filled(t)
	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	titles := map[string]string{"sto_1": "Ode to rain", "sto_2": "Sonnet of dust", "sto_3": "Lost limerick", "sto_4": "Ballad", "sto_5": "Untouched haiku"}
	for query, want := range map[string][]string{
		"":                         {"sto_1", "sto_2", "sto_3", "sto_4"},
		"?ended=1":                 {"sto_1", "sto_2", "sto_3", "sto_4", "sto_5"},
		"?q=POURS+rain":            {"sto_1"},
		"?q=rain+dust":             {},
		"?workflow=essay&q=sonnet": {"sto_2"},
		"?workflow=press":          {},
		"?step=limbo":              {"sto_3"},
		"?step=binned&ended=1":     {"sto_5"},
		"?category=verse":          {"sto_1", "sto_3", "sto_4"},
		"?tag=mood%3Adry":          {"sto_2"},
		"?category=verse&tag=long": {"sto_1"},
	} {
		body := w.page("/f/fac_1/stories" + query)
		for id, title := range titles {
			if got := strings.Contains(body, `id="s-`+id+`"`) && strings.Contains(body, ">"+title); got != slices.Contains(want, id) {
				t.Errorf("AC2: %q shows %s: %t", query, id, got)
			}
		}
	}
	body := w.page("/f/fac_1/stories?q=x+y&tag=mood%3Adry&step=limbo&ended=1")
	for _, want := range []string{`name="q" value="x y"`, `type="hidden" name="tag" value="mood:dry"`, `type="hidden" name="step" value="limbo"`, `type="hidden" name="ended" value="1"`, `method="get"`} {
		if !strings.Contains(body, want) {
			t.Errorf("AC2: the form does not hold %s", want)
		}
	}
}

func TestALongListIsCutAndKeepsItsFilterAC2(t *testing.T) {
	w := newWorld(t)
	for i := range 101 {
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{Category: "verse"})
	}
	b, page := w.browse("/f/fac_1/stories?category=verse")
	if strings.Contains(page.Body, "sto_100") || !strings.Contains(page.Body, "sto_000") {
		t.Error("AC2: the first page does not hold the first stories only")
	}
	older := b.Click(page, "Older")
	if !strings.Contains(older.Body, "sto_100") || strings.Contains(older.Body, "sto_000") || !strings.Contains(older.Body, `type="hidden" name="category" value="verse"`) {
		t.Errorf("AC2: the older page is wrong: %s", older.URL)
	}
}

func TestAStoryShowsItsGatesAndItsLedgerAC3(t *testing.T) {
	w := filled(t)
	w.shows("/f/fac_1/stories/sto_4",
		"Ballad", "critic grumbler (bards) passed", "patron ann passed I like it", "worthy weigh (bards) passed",
		"moved to shelf")
	w.shows("/f/fac_1/stories/sto_1", "patron patron under way", "Needs a person gate patron asks patron who :operator kind :decide story : sto_1", "Reason Needed for No Yes No")
	w.shows("/f/fac_1/stories/sto_3", "the ink ran dry", "limbo")
	w.shows("/f/fac_1/stories/sto_4", "Ballad step :shelf 3 of 4 next :printed")

	body := w.page("/f/fac_1/stories/sto_1")
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img") || !strings.Contains(body, "It <em>pours</em>.") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("AC3: the text is not shown as Markdown with its markup as text:\n%s", body)
	}
	if strings.Contains(body, "&#34;Workflow&#34;") {
		t.Error("AC3: an event shows its detail before it is asked for")
	}
	b, page := w.browse("/f/fac_1/stories/sto_1")
	opened := b.Click(page, "2")
	if !strings.Contains(opened.Body, "&#34;Workflow&#34;: &#34;essay&#34;") || strings.Contains(opened.Body, "<script>alert") {
		t.Errorf("AC3: the opened event does not show its detail:\n%s", opened.Body)
	}
	if closed := b.Click(opened, "2"); strings.Contains(closed.Body, "&#34;Workflow&#34;") {
		t.Error("AC3: the event is not closed again")
	}
	if w.get("/f/fac_1/stories/sto_9").Code != http.StatusNotFound {
		t.Error("AC3: a story that does not exist is found")
	}
}

func TestAC3TheStoryPageNamesABranchThatIsNotTheDefault(t *testing.T) {
	w := newWorld(t)
	for id, name := range map[string]string{"sto_1": "quarto/2", "sto_2": ""} {
		w.create(id, engine.Created{Title: "Ballad"})
		w.toInking(id)
		a := w.start(id)
		r := a.Answer(engine.Passed, "")
		r.Session, r.Family = "ses-"+id, "bards"
		if name != "" {
			r.Branch = &engine.Chosen{Name: name, Reason: "it <mends> the second"}
		}
		w.must(w.book.Finish(r, machine))
	}
	if body := w.page("/f/fac_1/stories/sto_1"); !strings.Contains(body, "<dt>Branch</dt><dd>quarto/2: it &lt;mends&gt; the second</dd>") {
		t.Errorf("the page does not name the branch:\n%s", body)
	}
	if body := w.page("/f/fac_1/stories/sto_2"); strings.Contains(body, "<dt>Branch</dt>") {
		t.Errorf("the page names the default branch:\n%s", body)
	}
}

func header(body string) string {
	head, _, _ := strings.Cut(body, "</header>")
	_, head, _ = strings.Cut(head, "<header")
	return "<header" + head
}

func TestEachPageOfAFactoryNamesItAC3(t *testing.T) {
	w := filled(t)
	w.source.acts = append(w.source.acts, cloud.Act{ID: "act_" + strings.Repeat("a", 32), By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}, Made: time.Now()})
	for _, path := range []string{"/f/fac_1/", "/f/fac_1/needs", "/f/fac_1/stories", "/f/fac_1/stories/sto_1", "/f/fac_1/machines", "/f/fac_1/acts/act_" + strings.Repeat("a", 32)} {
		head := header(w.page(path))
		if !strings.Contains(words(head), "satelle - Scriptorium ") || !strings.Contains(head, `<a class="factory" href="/f/fac_1/" title="Scriptorium">Scriptorium</a>`) || strings.Contains(head, `popovertarget="factories"`) {
			t.Errorf("AC3: the header of %s does not name its factory:\n%s", path, head)
		}
	}
	if head := header(w.page("/f/")); strings.Contains(head, "Scriptorium") || strings.Contains(words(head), "satelle -") {
		t.Errorf("AC3: the list of factories names one in its header:\n%s", head)
	}
}

func TestOnlyNewEventsAreReadAC5(t *testing.T) {
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	for i := len(w.source.events["fac_1"]); i < 50_000; i++ {
		w.must(w.book.Describe("sto_1", "verse", []string{fmt.Sprint(i)}, patron))
	}
	w.page("/f/fac_1/")
	if w.source.read != 50_000 {
		t.Fatalf("AC5: the first page read %d events", w.source.read)
	}
	w.source.read, w.source.calls = 0, 0
	first := w.get("/f/fac_1/stories/sto_1")
	if w.source.read != 0 || w.source.calls != 1 || w.source.after != 50_000 {
		t.Errorf("AC5: the second page read %d events in %d calls, after %d", w.source.read, w.source.calls, w.source.after)
	}
	if n := strings.Count(first.Body.String(), `<tr id="e`); n != 100 {
		t.Errorf("AC5: the page of a story with a long ledger shows %d events at once", n)
	}
	tag := first.Header().Get("ETag")
	if again := w.get("/f/fac_1/stories/sto_1", "If-None-Match", tag); tag == "" || again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("AC5: a page that has not changed answered %d with %d bytes", again.Code, again.Body.Len())
	}
	w.must(w.book.Describe("sto_1", "prose", nil, patron))
	changed := w.get("/f/fac_1/stories/sto_1", "If-None-Match", tag)
	if w.source.read != 1 || changed.Code != http.StatusOK || !strings.Contains(words(changed.Body.String()), "category :prose") {
		t.Errorf("AC5: after one event %d were read and the page answered %d", w.source.read, changed.Code)
	}
}

func TestAPageIsUnchangedByAnEventItDoesNotShowAC5(t *testing.T) {
	w := filled(t)
	tag := w.get("/f/fac_1/stories/sto_2").Header().Get("ETag")
	w.must(w.book.Reword("sto_5", engine.Created{Title: "Untouched haiku", Text: "It is long."}, patron))
	if code := w.get("/f/fac_1/stories/sto_2", "If-None-Match", tag).Code; code != http.StatusNotModified {
		t.Errorf("AC5: the page of another story answered %d", code)
	}
}

func TestAFactoryIsForgottenWhenNobodyReadsItAC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		all := len(w.source.events["fac_1"])
		for _, step := range []struct {
			wait time.Duration
			read int
		}{{0, all}, {20 * time.Minute, 0}, {20 * time.Minute, 0}, {31 * time.Minute, all}} {
			time.Sleep(step.wait)
			synctest.Wait()
			w.source.read = 0
			w.shows("/f/fac_1/", "Actions 3")
			if w.source.read != step.read {
				t.Errorf("AC13: a page that is read %s after the last one read %d events, and not %d", step.wait, w.source.read, step.read)
			}
		}
		time.Sleep(time.Hour)
	})
}

func (w *world) browse(path string) (*browsertest.Browser, *browsertest.Page) {
	w.t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/f/", w.handler)
	mux.Handle(assets.Prefix, assets.Handler())
	ts := httptest.NewServer(mux)
	w.t.Cleanup(ts.Close)
	b := browsertest.New(w.t, nil)
	return b, b.Open(ts.URL + path)
}

func TestThePagesWorkInABrowserWithoutScriptAC6(t *testing.T) {
	w := filled(t)
	b, page := w.browse("/f/")
	loads := regexp.MustCompile(`<(?:link|script|img|iframe)\b[^>]*(?:href|src)="([^"]*)"`)
	sheets := map[string]bool{}
	visit := func(page *browsertest.Page) *browsertest.Page {
		if page.Status != http.StatusOK {
			t.Fatalf("AC6: %s answered %d", page.URL, page.Status)
		}
		for _, want := range []string{`name="viewport" content="width=device-width, initial-scale=1"`, `<a class="skip" href="#main">`, `<main id="main"`} {
			if !strings.Contains(page.Body, want) {
				t.Errorf("AC6: %s lacks %s", page.URL, want)
			}
		}
		if regexp.MustCompile(`\son[a-z]+="|style="|<script>`).MatchString(page.Body) {
			t.Errorf("AC6: %s holds script or style of its own", page.URL)
		}
		if policy := page.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") || strings.Contains(policy, "http") {
			t.Errorf("AC6: %s may load from elsewhere: %q", page.URL, policy)
		}
		for _, m := range loads.FindAllStringSubmatch(page.Body, -1) {
			if !strings.HasPrefix(m[1], assets.Prefix) {
				t.Errorf("AC6: %s loads %s", page.URL, m[1])
				continue
			}
			got := b.Open(page.URL.Scheme + "://" + page.URL.Host + m[1])
			if got.Status != http.StatusOK {
				t.Errorf("AC6: %s answered %d", m[1], got.Status)
			}
			if strings.HasSuffix(m[1], ".css") {
				sheets[got.Body] = true
			}
		}
		return page
	}
	visit(page)
	home := visit(b.Click(page, "Scriptorium"))
	visit(b.Click(home, "Actions 3"))
	visit(b.Click(visit(b.Click(home, "Sonnet of dust")), "←"))
	visit(b.Open(home.URL.String() + "stories?q=ode"))
	var css strings.Builder
	for sheet := range sheets {
		css.WriteString(sheet)
	}
	for _, want := range []string{"@media (max-width: 640px) {\n  .stack, ", ":focus-visible", "@media (prefers-color-scheme: dark) {\n  :root:not([data-theme]) {"} {
		if !strings.Contains(css.String(), want) {
			t.Errorf("AC6: the styles lack %q", want)
		}
	}
}

func TestAHiddenFactoryAnswersAsOneThatDoesNotExistAC7(t *testing.T) {
	w := filled(t)
	for _, path := range []string{"", "/", "/needs", "/queues/monday", "/machines", "/status", "/performance", "/stories", "/stories/sto_1", "/to/machines"} {
		hidden, missing := w.get("/f/fac_2"+path), w.get("/f/fac_9"+path)
		if path == "" {
			if hidden.Code != missing.Code || strings.ReplaceAll(hidden.Body.String(), "fac_2", "fac_9") != missing.Body.String() {
				t.Errorf("AC7: without a slash the hidden factory answers %d and a missing one %d", hidden.Code, missing.Code)
			}
			continue
		}
		if hidden.Code != http.StatusNotFound || hidden.Body.String() != missing.Body.String() || fmt.Sprint(hidden.Header()) != fmt.Sprint(missing.Header()) {
			t.Errorf("AC7: %s of a hidden factory answers %d %v, and of a missing one %d %v", path, hidden.Code, hidden.Header(), missing.Code, missing.Header())
		}
	}
	if w.source.calls != 0 {
		t.Error("AC7: the ledger of a hidden factory was read")
	}
	w.hides("/f/", "fac_2")
	tag := w.get("/f/fac_1/").Header().Get("ETag")
	w.source.factories = nil
	if code := w.get("/f/fac_1/", "If-None-Match", tag).Code; code != http.StatusNotFound {
		t.Errorf("AC7: a factory that is no longer seen answers %d", code)
	}
}

func TestThePackageHoldsNoNameOfAWorkflowAC8(t *testing.T) {
	w := filled(t)
	for path, want := range map[string][]string{
		"/f/fac_1/":              {"inking", "monday"},
		"/f/fac_1/machines":      {"Atelier"},
		"/f/fac_1/stories":       {"inking", "limbo", "shelf", "idea"},
		"/f/fac_1/stories/sto_4": {"essay", "critic", "worthy", "patron", "printed"},
	} {
		w.shows(path, want...)
	}
	ours, err := engine.Load("../../engine/testdata/factory")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for name, flow := range ours.Workflows {
		names[name] = true
		for step := range flow.Steps {
			names[step] = true
		}
	}
	for name := range ours.Gates {
		names[name] = true
	}
	for name := range ours.Queues {
		names[name] = true
	}
	var held strings.Builder
	for _, file := range []string{"pages.go", "kept.go", "list.go", "epics.go", "rows.go", "figures.go", "story.go", "views.go", "acts.go", "action.go", "draft.go", "answers.go", "client.go", "markdown.go", "watch.go", "tiles.go", "inbox.go", "own.go", "talk.go", "handin.go", "process.go", "../web/factory.go", "pages.html"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(file, ".html") {
			held.WriteString(words(string(data)) + "\n")
			continue
		}
		for _, m := range regexp.MustCompile("\"([^\"\n]*)\"").FindAllStringSubmatch(string(data), -1) {
			if !strings.Contains(m[1], "/") && m[1] != "Delivery" && m[1] != "Backlog" {
				held.WriteString(strings.NewReplacer("done in 24 hours", "", "of %d done", "").Replace(m[1]) + "\n")
			}
		}
	}
	said := strings.NewReplacer("}}done{{", "}}{{", "}}waits for a release{{", "}}{{", "%d done, %d open", "").Replace(held.String())
	for name := range names {
		if regexp.MustCompile(`(?i)(^|[^\w-])` + regexp.QuoteMeta(name) + `([^\w-]|$)`).MatchString(said) {
			t.Errorf("AC8: the package holds %q, a name of this factory's workflows", name)
		}
	}
}

var beaten = time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)

func TestAC1TheStoryPageNamesTheMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	alone, both := []cloud.Host{{ID: 7, Machine: "attic"}}, []cloud.Host{{ID: 7, Machine: "attic"}, {ID: 9, Machine: "attic"}}
	for id, c := range map[string]struct{ place, gone, name, was string }{"sto_1": {"host 7", "machine 7", "", "machine 7"}, "sto_2": {"attic (host 7)", "attic", "", "machine 7"}, "sto_3": {"attic (host 7)", "attic", "attic (host 7)", "attic"}} {
		w.source.hosts = alone
		w.create(id, engine.Created{Title: "One"})
		w.startsAt(id, "host 7", c.name, engine.Actor{Name: "satelle", Kind: ledger.KindSatelle, Place: c.place})
		events := w.source.events["fac_1"]
		page := fmt.Sprintf("/f/fac_1/stories/%s?event=%d", id, events[len(events)-1].Sequence)
		if body := w.page(page); !strings.Contains(words(body), "Runs now gate worthy: weigh Checks 0 of 1 passed, worthy waits for the command weigh Next waits for gate worthy Who worthy @ attic Machine attic, since") || !strings.Contains(body, "<dt>Machine</dt><dd>attic</dd>") || strings.Contains(body, "<dt>Host</dt>") {
			t.Errorf("AC1: the page of %s says\n%s", id, body)
		}
		w.source.hosts = both
		w.shows(page, "Who worthy @ attic (machine 7) Machine attic (machine 7), since", "Machine attic (machine 7) Hash")
		w.source.hosts = nil
		w.shows(page, "Who worthy @ "+c.was+" Machine "+c.was+", since", "Machine "+c.gone+" Hash")
	}
}

func TestTheOverviewShowsTheLimitOfWaitingStoriesAC6(t *testing.T) {
	t.Parallel()
	w := filled(t)
	says := func(want string) {
		t.Helper()
		if got := w.overview().Intake; got != want {
			t.Errorf("AC6: the overview says %q, and not %q", got, want)
		}
	}
	says("")
	set, err := engine.Load("testdata/factory")
	w.must(err)
	day := engine.Duration(24 * time.Hour)
	set.Waiting = &engine.Waiting{Min: 1, Max: 9, Last: 3 * day, Window: day}
	_, err = w.book.Apply(set, patron)
	w.must(err)
	says("1 story waits to start, and at most 1 may. 0 finished in the last 24h.")
	w.must(w.book.Do(w.offer(), patron, ""))
	w.work("tsk_1")
	w.start("tsk_1")
	w.start("sto_4")
	says("1 story waits to start, and at most 3 may. 1 finished in the last 24h.")
}

func TestAC9ThePagesShowTheAppliedCommitAndMarkStoriesOnAnother(t *testing.T) {
	w := newWorld(t)
	apply := func(source, title string) *engine.Set {
		set, err := engine.Load("testdata/factory")
		w.must(err)
		set.Source, set.Trial = source, &engine.Trials{Ends: []string{"inking"}}
		set.Commit = engine.Commit{Title: title, Date: time.Date(2026, 12, 3, 4, 5, 6, 0, time.UTC)}
		if title != "" {
			_, err = w.book.Apply(set, patron)
			w.must(err)
		}
		return set
	}
	apply(strings.Repeat("a", 40), "The first one")
	w.create("sto_1", engine.Created{Title: "Ode to rain"})
	w.must(w.book.Try("sto_2", engine.Created{Title: "Sonnet of dust", Revision: engine.Revision{ID: "rev-2"}}, apply(strings.Repeat("b", 40), ""), patron))
	w.shows(home+"machines", "applied aaaaaaaaaaaa of ", ": The first one")
	w.hides("/f/fac_1/stories", "on aaaaaaaaaaaa", "on commit aaaaaaaaaaaa")
	apply(strings.Repeat("c", 40), "The next one")
	w.create("sto_3", engine.Created{Title: "Ballad"})
	w.shows(home+"machines", "applied cccccccccccc of ", ": The next one", "2026")
	w.shows("/f/fac_1/stories?open=sto_1", "Factory on commit aaaaaaaaaaaa")
	w.shows("/f/fac_1/stories?open=sto_2", "Factory trial of bbbbbbbbbbbb")
	w.hides("/f/fac_1/stories?open=sto_3", "Factory", "commit cccccccccccc")
	w.shows("/f/fac_1/stories/sto_1", "Factory on commit aaaaaaaaaaaa")
	w.shows("/f/fac_1/stories/sto_2", "Factory trial of bbbbbbbbbbbb by ann")
	w.hides("/f/fac_1/stories/sto_3", "on commit")
}

func atWork(body string) string {
	_, body, _ = strings.Cut(body, "<h2>Now</h2>")
	body, _, _ = strings.Cut(body, "</section>")
	return words(body)
}

func TestAC3TheStoryPageShowsWhoWorksAndWhere(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		together(set)
		set.Workflows["essay"].Steps["inking"].Gates[0] = []string{"critic", "rhyme"}
	})
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "ann-nuc"}, {ID: 7, Machine: "ann-attic"}}
	w.create("sto_1", engine.Created{Title: "One"})
	w.toInking("sto_1")
	a := w.next("sto_1")
	w.must(w.book.Do(a, machine, "host 4"))
	path := "/f/fac_1/stories/sto_1"
	if said := atWork(w.page(path)); !strings.HasPrefix(said, "Runs now step inking") || !strings.Contains(said, "Who scribe @ nuc Machine ann-nuc, since") {
		t.Errorf("AC3: the page of a story that is worked on says %q", said)
	}
	w.finish(a, engine.Passed, "", machine)
	for _, place := range []string{"host 4", "host 7"} {
		w.must(w.book.Do(w.next("sto_1"), machine, place))
	}
	said := atWork(w.page(path))
	for _, want := range []string{"Runs now gate critic; gate rhyme", "Who grumbler @ nuc , rhyme @ attic", "Machine ann-nuc, since", "Machine ann-attic, since"} {
		if !strings.Contains(said, want) {
			t.Errorf("AC3: with two at work the page does not say %q: %q", want, said)
		}
	}
	w.create("sto_2", engine.Created{Title: "Two"})
	if said := atWork(w.page("/f/fac_1/stories/sto_2")); said == "" || strings.Contains(said, "@") {
		t.Errorf("AC3: the page of a story that waits says %q", said)
	}
}

func TestTheStoryPageWritesItsLabelsWithTheirTopics(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode", Category: "verse", Repository: "attic", Tags: []string{"mood:wet", "long"}})
	about := func() map[string]string { return fieldsOf(w.page(listed + "/sto_1")) }
	w.shows(listed+"/sto_1", "Ode step :idea 1 of 4 next :inking")
	if got := words(about()["Tags"]); got != "category :verse repository :attic workflow :essay mood :wet tag :long" {
		t.Errorf("the labels of the story are %q", got)
	}
	for _, bare := range []string{"Step", "Workflow", "Category", "Repository"} {
		if _, there := about()[bare]; there {
			t.Errorf("the page says the %s a second time", bare)
		}
	}
	w.toInking("sto_1")
	w.finish(w.start("sto_1"), engine.Failed, "the ink ran dry", machine)
	w.start("sto_1")
	if got := words(between(w.page(listed+"/sto_1"), `<div class="where">`, "</div>")); got != "step :! limbo" {
		t.Errorf("a story beside the way stands at %q", got)
	}
}

func TestALabelOfAStoryThatEndedOpensAListWithThatStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode", Category: "verse", Repository: "attic", Tags: []string{"mood:wet", "long"}})
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	body := w.page(listed + "/sto_1")
	labels := regexp.MustCompile(`(?s)<a class="chip[^"]*" href="([^"]*)">(.*?)</a>`).FindAllStringSubmatch(body, -1)
	if len(labels) != 6 {
		t.Errorf("the page has %d labels", len(labels))
	}
	for _, l := range labels {
		if got := ids(w.page(html.UnescapeString(l[1]))); !slices.Equal(got, []string{"sto_1"}) {
			t.Errorf("%s opens the stories %q", words(l[2]), got)
		}
	}
}

func TestTheStoryPageTellsTheWholeWayWithItsTimes(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	w := newWorldAt(t, func() time.Time { return at })
	w.apply(func(set *engine.Set) {
		set.Workflows["letter"] = engine.Workflow{Name: "letter", Start: "draft", Steps: map[string]engine.Step{"draft": {Command: "scribble", Pass: "sent"}, "sent": {End: true}}}
		set.Rules.Rule = []engine.Rule{{Category: "letter", Workflow: "letter"}}
		set.Repositories = []string{"attic"}
		essay := set.Workflows["essay"]
		inking := essay.Steps["inking"]
		inking.When = engine.When{Tag: "ink"}
		essay.Steps["inking"] = inking
		essay.Routes = append(essay.Routes, engine.Route{From: []string{"inking"}, To: "idea"})
		set.Workflows["essay"] = essay
	})
	later := func(act func()) {
		t.Helper()
		at = at.Add(time.Hour)
		act()
	}
	way := func(when, id string, want ...string) {
		t.Helper()
		body := between(w.page(listed+"/"+id), "<h2>Way</h2>", "</table>")
		var got []string
		for _, m := range regexp.MustCompile(`(?s)<tr( aria-current="step")?><td>(.*?)</td><td data-label="When">(.*?)</td></tr>`).FindAllStringSubmatch(body, -1) {
			row := words(m[2] + " " + strings.TrimPrefix(words(m[3]), "2026-12-24 "))
			if m[1] != "" {
				row += ", here"
			}
			got = append(got, row)
		}
		w.equal(when, got, want...)
	}
	w.create("sto_1", engine.Created{Title: "Ode", Tags: []string{"ink"}})
	way("at first", "sto_1", "idea 06:00 UTC, here")
	later(func() { w.toInking("sto_1") })
	later(func() { w.finish(w.start("sto_1"), engine.Failed, "the ink ran dry", machine); w.start("sto_1") })
	later(func() { w.must(w.book.Move("sto_1", "inking", "", "there is ink", patron)) })
	later(func() { w.must(w.book.Move("sto_1", "idea", "", "from the start", patron)) })
	w.must(w.book.Describe("sto_1", "", nil, patron))
	later(func() { w.start("sto_1") })
	later(func() { w.start("sto_1") })
	way("past a step that is skipped", "sto_1", "idea 06:00 UTC", "inking 07:00 UTC", "limbo 08:00 UTC", "inking 09:00 UTC", "idea 10:00 UTC", "inking left out 11:00 UTC", "shelf 12:00 UTC, here")
	w.create("sto_2", engine.Created{Title: "Dear reader"})
	later(func() {
		w.must(w.book.Reword("sto_2", engine.Created{Title: "Dear reader", Category: "letter", Repository: "attic"}, patron))
	})
	way("in another workflow", "sto_2", "idea 12:00 UTC", "draft 13:00 UTC, here")
}

func TestTheStoryPageSaysThatItCompliedOrWhatIsMissing(t *testing.T) {
	t.Parallel()
	const complied = "Compliance complied: it passed every step and check of its workflow"
	w := measuring(t, 1, func(set *engine.Set) {
		gated(set)
		leaf := set.Workflows["leaf"]
		leaf.Routes = append(leaf.Routes, engine.Route{From: []string{"printed"}, To: "pile"})
		set.Workflows["leaf"] = leaf
	})
	w.leaf("sto_good", "leaf", "loft", 2, 0, 0, 1)
	w.stray("sto_gate", "sheet", "loft", 2, engine.CausePass)
	w.dropped("sto_dropped", "leaf", "loft", 2)
	w.create("sto_open", engine.Created{Category: "leaf"})
	w.create("sto_back", engine.Created{})
	w.finish(w.start("sto_back"), engine.Failed, "it is thin", machine)
	w.start("sto_back")
	w.finish(w.toPatron("sto_back"), engine.Passed, "", patron)
	w.start("sto_back")
	w.must(w.book.Do(w.offer(), patron, ""))
	w.work("tsk_1")
	w.start("tsk_1")
	w.start("sto_back")

	w.shows(listed+"/sto_good", complied)
	w.shows(listed+"/sto_back", complied)
	w.shows(listed+"/sto_gate", "Compliance pile: gate worthy has no pass for revision rev-sto_gate")
	for _, id := range []string{"sto_open", "sto_dropped", "tsk_1"} {
		w.hides(listed+"/"+id, "Compliance")
	}

	w.must(w.book.Move("sto_good", "pile", "", "once more", patron))
	w.hides(listed+"/sto_good", "Compliance")
	w.jumps("sto_good", "printed", engine.CausePass)
	w.shows(listed+"/sto_good", "Compliance pile: the work of the step did not pass")

	w.must(w.book.Member(staff.Left, staff.Membership{Who: patron.Name}, machine))
	w.handler = pages.New(w.source, site, pages.Kept)
	w.shows(listed+"/sto_back", complied)
}
