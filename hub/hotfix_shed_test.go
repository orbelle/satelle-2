package hub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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
	if !ok || after != 3*time.Second || !Unreachable(err) {
		t.Fatalf("AC2: a shed command was answered %v", err)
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
