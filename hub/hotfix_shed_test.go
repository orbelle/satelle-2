package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// shedStore is a ledger whose line for the factory's lock is always longer
// than the request's deadline: every command is shed before it runs.
type shedStore struct {
	factory.LedgerStore
	ran atomic.Int64
}

func (s *shedStore) SerializeContext(ctx context.Context, fn func() error) error {
	return &factory.ShedError{RetryAfter: 3 * time.Second}
}

func (s *shedStore) Serialize(fn func() error) error { s.ran.Add(1); return fn() }

// Hub root cause story 1, AC2: a command the store sheds is answered 503
// with Retry-After, and nothing runs or is committed.
func TestAShedCommandIsAnswered503WithRetryAfterAndRunsNothing(t *testing.T) {
	x := newDriverHub(t)
	before := head(t, x.f)
	g := *x.f
	store := &shedStore{LedgerStore: factory.NewFileStore(x.f.Dir)}
	g.Store = store
	srv := httptest.NewServer(Server{Factory: &g, Auth: x.auth})
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Command(context.Background(), Command{Op: "story.new", Story: &factory.StoryFile{Title: "shed"}, Origin: factory.Origin{Host: "nuc"}})
	after, ok := RetryAfter(err)
	if !ok || after != 3*time.Second || !Busy(err) || Unreachable(err) {
		t.Fatalf("AC2: a shed command was answered %v, want busy and not unreachable", err)
	}
	if store.ran.Load() != 0 || head(t, x.f) != before {
		t.Fatalf("AC2: a shed command ran (%d) or committed (head %d, was %d)", store.ran.Load(), head(t, x.f), before)
	}
}

// Hub root cause story 1, AC1: a command whose client's request has ended
// before it reaches the lock is not run, on any store.
func TestACommandWhoseRequestEndedIsNotRun(t *testing.T) {
	x := newDriverHub(t)
	before := head(t, x.f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g := *x.f
	g.Context = ctx
	if err := g.AddPrincipal("bob", "late", kernel.Principal{Roles: []string{"developer"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("AC1: %v", err)
	}
	if head(t, x.f) != before {
		t.Fatal("AC1: a command whose client had gone was committed")
	}
}

// Hub root cause story 2, AC3: story new is answered after its one write,
// and its intake runs after the answer.
func TestStoryNewIsAnsweredAfterItsOneWriteAndIntakeRunsAfterTheAnswer(t *testing.T) {
	x := newDriverHub(t)
	entered, release, done := make(chan string, 4), make(chan struct{}), make(chan struct{}, 4)
	intake := func(ctx context.Context, f *factory.Factory, id string) error {
		entered <- id
		<-release
		done <- struct{}{}
		return nil
	}
	x.srv.Close()
	x.srv = httptest.NewServer(Server{Factory: x.f, Auth: x.auth, Intake: intake})
	t.Cleanup(x.srv.Close)
	t.Cleanup(func() { close(release) })
	before := head(t, x.f)
	code, raised, err := x.send("b", Command{Op: "story.new", Story: &factory.StoryFile{Title: "answered first"}})
	if code != 200 || raised.Committed == nil {
		t.Fatalf("story.new: %d %v", code, err)
	}
	if raised.Committed.Seq != before+1 || head(t, x.f) != before+1 {
		t.Fatalf("AC3: story new wrote %d events before its answer, want one", head(t, x.f)-before)
	}
	answered := make(chan Reply, 1)
	go func() {
		_, rep, _ := x.send("b", Command{Op: factory.OpStoryConfirm, Item: raised.Result.ID})
		answered <- rep
	}()
	var rep Reply
	select {
	case rep = <-answered:
	case <-time.After(10 * time.Second):
		t.Fatal("AC3: the answer waited for intake")
	}
	if rep.Result == nil || rep.Result.Item == nil || rep.Result.Item.Station == "" {
		t.Fatalf("AC3: the confirm placed nothing: %+v", rep.Result)
	}
	select {
	case id := <-entered:
		if id != raised.Result.ID {
			t.Fatalf("AC3: intake ran for %s, want %s", id, raised.Result.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("AC3: intake did not run after the answer")
	}
	select {
	case <-done:
		t.Fatal("AC3: intake finished before the answer was read")
	default:
	}
}

// countingStore counts the store's head reads, and holds a lock as the
// Postgres store holds the factory's.
type countingStore struct {
	factory.LedgerStore
	reads atomic.Int64
	lock  sync.Mutex
}

func (c *countingStore) ProbeHead() (factory.Head, error) {
	c.reads.Add(1)
	h, _, err := c.LedgerStore.LoadHead()
	return h, err
}

func (c *countingStore) LoadHead() (factory.Head, *factory.State, error) {
	c.reads.Add(1)
	return c.LedgerStore.LoadHead()
}

func (c *countingStore) HeadMovesWithState() bool { return true }

func (c *countingStore) Serialize(fn func() error) error {
	c.lock.Lock()
	defer c.lock.Unlock()
	return fn()
}

// Hub root cause story 2, AC4: GET /v1/hub and an authenticated read,
// served while a command holds the factory's lock, read nothing from the
// store and answer within 100 ms; a change announced reads the head once.
func TestReadsWhileACommandHoldsTheLockDoNoStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, err := factory.InitOwned(dir, "x", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	// The file ledger read as a database is: a head probe, then the events.
	store := &countingStore{LedgerStore: factory.NewFileStore(dir)}
	f := &factory.Factory{Dir: dir, Store: store}
	var changed atomic.Pointer[chan struct{}]
	first := make(chan struct{})
	changed.Store(&first)
	srv := httptest.NewServer(Server{Factory: f, Auth: bearers{"b": "bob"}, Changes: func() <-chan struct{} { return *changed.Load() }})
	t.Cleanup(srv.Close)
	// A client that gives up after 100 ms: every read must answer within it.
	client := &http.Client{Timeout: 100 * time.Millisecond}
	get := func(path, bearer string) {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("AC4: GET %s while a command held the lock: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s: %d", path, resp.StatusCode)
		}
	}
	get(InfoPath, "") // the first read loads the head
	release, held := make(chan struct{}), make(chan struct{})
	go func() { _ = store.Serialize(func() error { close(held); <-release; return nil }) }()
	<-held
	defer close(release)
	reads := store.reads.Load()
	for range 10 {
		get(InfoPath, "")
		get("/v1/whoami", "b")
	}
	if n := store.reads.Load() - reads; n != 0 {
		t.Fatalf("AC4: 20 reads while the lock was held made %d round trips to the store", n)
	}
	next := make(chan struct{})
	changed.Store(&next)
	close(first) // a commit announced by another machine
	get(InfoPath, "")
	if n := store.reads.Load() - reads; n == 0 {
		t.Fatal("AC4: a read after an announced change did not read the head")
	}
}

// countingAuth counts the authentications a request makes.
type countingAuth struct {
	bearers
	n atomic.Int64
}

func (c *countingAuth) Authenticate(bearer string) (string, error) {
	c.n.Add(1)
	return c.bearers.Authenticate(bearer)
}

// Hub root cause story 2 (duplicate processing, row 6): a command
// authenticates its bearer once, at its entry, never again under the
// factory's lock.
func TestACommandAuthenticatesItsBearerOnce(t *testing.T) {
	x := newDriverHub(t)
	auth := &countingAuth{bearers: bearers{"d": "driver"}}
	x.srv.Close()
	x.srv = httptest.NewServer(Server{Factory: x.f, Auth: auth})
	t.Cleanup(x.srv.Close)
	limit := 1
	code, _, err := x.send("d", Command{Op: factory.OpDriverReport, Driver: &factory.DriverClaim{Host: "machine-a", MaxParallel: &limit}})
	if code != 200 {
		t.Fatalf("driver.report: %d %v", code, err)
	}
	if n := auth.n.Load(); n != 1 {
		t.Fatalf("one command authenticated its bearer %d times", n)
	}
}

// Review of d590ab1f, finding 2: a client's deadline is capped at 30 s, so
// a command never waits for the lock (honouring a token authenticated only
// at entry) longer, and a long-deadline client is shed like any other.
// Finding 4: the hub's deadline ends a transit margin before the client's
// (10%, at least 500 ms, at most half), so it never commits for a client
// that has already given up.
func TestTheClientsDeadlineIsCappedAt30SecondsLessATransitMargin(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"":        DefaultCommandDeadline - time.Second,
		"x":       DefaultCommandDeadline - time.Second,
		"2000":    1500 * time.Millisecond,
		"800":     400 * time.Millisecond,
		"5000":    4500 * time.Millisecond,
		"10000":   9 * time.Second,
		"30000":   27 * time.Second,
		"600000":  27 * time.Second,
		"9999999": 27 * time.Second,
	} {
		r := httptest.NewRequest("POST", "/v1/command", nil)
		if header != "" {
			r.Header.Set(TimeoutHeader, header)
		}
		if got := commandDeadline(r); got != want {
			t.Errorf("%s %q: a deadline of %v, want %v", TimeoutHeader, header, got, want)
		}
	}
}

// Review of d590ab1f, finding 1, at the hub: a driver report from a client
// that does not say it reads rows (a host still on 2.2.198) is appended
// every time; the same unchanged report from a client that does is kept in
// place.
func TestTheHubAppendsAnOlderClientsReportAndKeepsANewerOnesInPlace(t *testing.T) {
	x := newDriverHub(t)
	limit := 1
	report := Command{Op: factory.OpDriverReport, Driver: &factory.DriverClaim{Host: "machine-a", MaxParallel: &limit}, Origin: factory.Origin{Host: "machine-a"}}
	if code, _, err := x.send("d", report); code != 200 { // first report: a change, appended
		t.Fatalf("driver.report: %d %v", code, err)
	}
	from := head(t, x.f)
	x.now.Add(int64(factory.HostReportEvery / time.Millisecond))
	if code, _, err := x.send("d", report); code != 200 || head(t, x.f) != from {
		t.Fatalf("an unchanged report from a client that reads rows: %d %v, head %d from %d", code, err, head(t, x.f), from)
	}
	x.now.Add(int64(factory.HostReportEvery / time.Millisecond))
	old := report
	old.Key = "older-client"
	code, _ := sendKeyedAs(t, x, "d", "older-client", old) // no Satelle-Reads header
	if code != 200 || head(t, x.f) != from+1 {
		t.Fatalf("an older client's unchanged report was not appended: %d, head %d from %d", code, head(t, x.f), from)
	}
}

// Review of d590ab1f, finding 3: a hub process whose cached head lags a
// commit another process made reads the head again before it tells a
// replica it has diverged.
func TestACachedHeadThatLagsAnotherProcessesCommitDoesNotAnswerDiverged(t *testing.T) {
	dir := t.TempDir()
	owner, err := factory.InitOwned(dir, "x", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	// Process A: its own view of the ledger and a change announcer that has
	// not yet heard of B's commit.
	a := &factory.Factory{Dir: dir, Store: &countingStore{LedgerStore: factory.NewFileStore(dir)}}
	quiet := make(chan struct{})
	srv := httptest.NewServer(Server{Factory: a, Auth: bearers{"b": "bob"}, Changes: func() <-chan struct{} { return quiet }})
	t.Cleanup(srv.Close)
	get := func(path string) (int, Reply) {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer b")
		req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var rep Reply
		_ = json.NewDecoder(resp.Body).Decode(&rep)
		return resp.StatusCode, rep
	}
	if code, _ := get("/v1/whoami"); code != 200 { // A caches the head
		t.Fatalf("whoami: %d", code)
	}
	// Process B commits.
	if err := owner.AddPrincipal("bob", "ada", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	moved := head(t, owner)
	code, rep := get(fmt.Sprintf("/v1/events?after=%d&wait=0", moved))
	if code != 200 || rep.Head.Seq != moved {
		t.Fatalf("a replica at another process's new head %d was answered %d %q at %d", moved, code, rep.Error, rep.Head.Seq)
	}
}

// Review of d590ab1f, finding 7: a 503 with Retry-After is busy only when
// the hub itself answered it; a proxy's 503 in front of a hub that is down
// is still the hub unreachable.
func TestA503WithRetryAfterIsBusyOnlyWhenTheHubAnsweredIt(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		busy, unrch bool
	}{
		{"the hub", `{"protocol":2,"error":"the hub is busy"}`, true, false},
		{"a proxy", "<html>service unavailable</html>", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(srv.URL, "b")
			if err != nil {
				t.Fatal(err)
			}
			c.Retry = 0
			_, err = c.Command(context.Background(), Command{Op: "story.new", Story: &factory.StoryFile{Title: "shed"}})
			if _, ok := RetryAfter(err); !ok || Busy(err) != tc.busy || Unreachable(err) != tc.unrch {
				t.Fatalf("%s's 503: %v: busy %v unreachable %v, want %v %v", tc.name, err, Busy(err), Unreachable(err), tc.busy, tc.unrch)
			}
		})
	}
}
