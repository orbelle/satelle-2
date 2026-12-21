package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/pool"
)

type cutFirstOfEachKey struct {
	next http.Handler
	mu   sync.Mutex
	sent map[string]int
}

func (c *cutFirstOfEachKey) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get(IdempotencyKey)
	if r.URL.Path != "/v1/command" || key == "" {
		c.next.ServeHTTP(w, r)
		return
	}
	c.mu.Lock()
	c.sent[key]++
	first := c.sent[key] == 1
	c.mu.Unlock()
	if !first {
		c.next.ServeHTTP(w, r)
		return
	}
	c.next.ServeHTTP(discard{header: http.Header{}}, r)
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		conn.Close()
	}
}

func (c *cutFirstOfEachKey) resent() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, sent := range c.sent {
		if sent == 2 {
			n++
		}
	}
	return n
}

func TestAC3EveryCommandWhoseReplyWasCutIsAnsweredOnRetryWithTheReplyOfItsOneCommit(t *testing.T) {
	x := newDriverHub(t)
	cut := &cutFirstOfEachKey{next: Server{Factory: x.f, Auth: x.auth}, sent: map[string]int{}}
	x.srv = httptest.NewServer(cut)
	t.Cleanup(x.srv.Close)

	commits := 0
	replayed := func(name, bearer string, c Command) Reply {
		t.Helper()
		from := head(t, x.f)
		code, rep, err := x.send(bearer, c)
		if code != 200 {
			t.Fatalf("AC3: %s whose reply was cut failed on retry: %d %v", name, code, err)
		}
		commits++
		if cut.resent() != commits {
			t.Fatalf("AC3: %s was not sent again with its key", name)
		}
		if !rep.Replayed || rep.Committed == nil || rep.Result == nil {
			t.Fatalf("AC3: the retry of %s names no committed event: %+v", name, rep)
		}
		if to := head(t, x.f); to != rep.Committed.Seq || to <= from {
			t.Fatalf("AC3: %s committed up to %d from %d, and its reply names event %d", name, to, from, rep.Committed.Seq)
		}
		if rep.Result.Warning != "" {
			t.Fatalf("AC3: the retry of %s warns %q", name, rep.Result.Warning)
		}
		return rep
	}

	raised := replayed("story.new", "b", Command{Op: "story.new", Story: &factory.StoryFile{Title: "replayed"}})
	if raised.Result.ID == "" || raised.Result.Item == nil || raised.Result.Item.ID != raised.Result.ID {
		t.Fatalf("AC3: the replayed story.new names no story: %+v", raised.Result)
	}
	id := raised.Result.ID
	if confirmed := replayed("story.confirm", "b", Command{Op: factory.OpStoryConfirm, Item: id}); confirmed.Result.Item == nil || confirmed.Result.Item.Station != "code" {
		t.Fatalf("AC3: the replayed story.confirm names no placed story: %+v", confirmed.Result)
	}
	lease := replayed("driver.claim", "d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}})
	if lease.Result.DriverLease == nil || lease.Result.DriverLease.Epoch != 1 || lease.Result.DriverLease.Holder != "driver" {
		t.Fatalf("AC3: the replayed driver.claim names no driver lease: %+v", lease.Result.DriverLease)
	}
	claimed := replayed("claim", "d", Command{Op: factory.OpClaim, Item: id, For: "both", Selection: `{"agent":"both"}`})
	if claimed.Result.ID != id || claimed.Result.Item == nil || claimed.Result.Item.Lease == nil || claimed.Result.LeaseSeconds == 0 {
		t.Fatalf("AC3: the replayed claim names no lease: %+v", claimed.Result)
	}
	n := claimed.Result.Item.Lease.Epoch
	base, tip := strings.Repeat("d", 40), strings.Repeat("e", 40)
	if err := x.f.RecordWorktree("driver", id, n, "story/"+id, base); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Push("both", id, n, "", tip); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushConfirmed("both", id, n, tip); err != nil {
		t.Fatal(err)
	}
	presented := replayed("present", "both", Command{Op: factory.OpPresent, Item: id, Epoch: n, Revision: tip})
	if presented.Result.Presented == nil || presented.Result.Presented.Revision != tip {
		t.Fatalf("AC3: the replayed present names no presentation: %+v", presented.Result.Presented)
	}

	history, err := x.f.PutBlob([]byte(`{"format":1,"v1_id":"PRJ-9"}`))
	if err != nil {
		t.Fatal(err)
	}
	imported := replayed("story.import", "b", Command{Op: factory.OpStoryImport,
		Imports: []factory.Import{{V1ID: "PRJ-9", Title: "from 1.x", Member: "self", Status: "done", History: history}}})
	if len(imported.Result.Imported) != 1 || imported.Result.Imported[0].ID == "" {
		t.Fatalf("AC3: the replayed story.import names no imported story: %+v", imported.Result.Imported)
	}

}

func TestAC3APolicyApplyWhoseReplyWasCutIsAnsweredOnRetryWithItsApplyReport(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	cut := &cutFirstOfEachKey{next: Server{Factory: f, Auth: bearers{"b": "bob"}}, sent: map[string]int{}}
	srv := httptest.NewServer(cut)
	t.Cleanup(srv.Close)
	owner, err := NewClient(srv.URL, "b")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tree, err := owner.UploadPolicy(ctx, map[string][]byte{"satelle.toml": []byte("name='test'\n[members.self]\n")})
	if err != nil {
		t.Fatal(err)
	}
	from := head(t, f)
	revision := strings.Repeat("f", 40)
	rep, err := owner.Command(ctx, Command{Op: "policy.apply", Revision: revision, Branch: "main", Tree: tree})
	if err != nil {
		t.Fatalf("AC3: policy.apply whose reply was cut failed on retry: %v", err)
	}
	if cut.resent() != 1 || !rep.Replayed || rep.Committed == nil || head(t, f) != rep.Committed.Seq || rep.Committed.Seq <= from {
		t.Fatalf("AC3: the retry of policy.apply does not name its one commit: %+v, head %d", rep, head(t, f))
	}
	if rep.Result == nil || rep.Result.Applied == nil || rep.Result.Applied.Revision != revision {
		t.Fatalf("AC3: the replayed policy.apply names no apply report: %+v", rep.Result)
	}
}

func TestAC3ATokenAddWhoseReplyWasCutIsRefusedOnRetryNamingItsOneCommitAndNoSecret(t *testing.T) {
	x := newDriverHub(t)
	cut := &cutFirstOfEachKey{next: Server{Factory: x.f, Auth: x.auth}, sent: map[string]int{}}
	x.srv = httptest.NewServer(cut)
	t.Cleanup(x.srv.Close)
	from := head(t, x.f)
	code, rep, err := x.send("b", Command{Op: "token.add", Item: "agent"})
	var remote pool.RemoteError
	if code != 409 || !errors.As(err, &remote) || !strings.Contains(remote.Message, "shown once") {
		t.Fatalf("AC3: a token.add whose reply was cut: %d %v", code, err)
	}
	if rep.Committed == nil || !rep.Replayed || head(t, x.f) != rep.Committed.Seq || rep.Committed.Seq <= from {
		t.Fatalf("AC3: the refusal does not name the token.add's one commit: %+v, head %d", rep, head(t, x.f))
	}
	if rep.Result != nil && rep.Result.Token != "" {
		t.Fatal("AC3: the retry repeated a token's secret")
	}
}

type cutMidReply struct {
	next http.Handler
	mu   sync.Mutex
	cut  int
}

func (c *cutMidReply) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	first := r.URL.Path == "/v1/command" && c.cut == 0
	if first {
		c.cut++
	}
	c.mu.Unlock()
	if !first {
		c.next.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	c.next.ServeHTTP(rec, r)
	conn, buf, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	body := rec.Body.Bytes()
	fmt.Fprintf(buf, "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", rec.Code, http.StatusText(rec.Code), len(body))
	buf.Write(body[:len(body)/2])
	buf.Flush()
}

func TestAC3ACommandWhoseReplyIsCutAfterItsHeadersIsSentAgainAndAnsweredWithItsOneCommit(t *testing.T) {
	x := newDriverHub(t)
	cut := &cutMidReply{next: Server{Factory: x.f, Auth: x.auth}}
	x.srv = httptest.NewServer(cut)
	t.Cleanup(x.srv.Close)
	from := head(t, x.f)
	code, rep, err := x.send("b", Command{Op: "story.new", Story: &factory.StoryFile{Title: "cut mid reply"}})
	if code != 200 || cut.cut != 1 {
		t.Fatalf("AC3: a command whose reply was cut after its headers failed: %d %v", code, err)
	}
	if !rep.Replayed || rep.Committed == nil || head(t, x.f) != rep.Committed.Seq || rep.Committed.Seq <= from || rep.Result.ID == "" {
		t.Fatalf("AC3: the retry does not answer with the one commit: %+v", rep)
	}
}

func TestAC3AHubRestartedOnItsLocalLedgerStillAnswersACommandSentAgainWithItsOneCommit(t *testing.T) {
	stores(t, func(t *testing.T, owned func(*testing.T, string) *factory.Factory) {
		f := owned(t, "owner")
		token, err := AddToken(f, "owner", "owner")
		if err != nil {
			t.Fatal(err)
		}
		send := func(h http.Handler) (int, Reply) {
			req := httptest.NewRequest("POST", "/v1/command", strings.NewReader(`{"op":"principal.add","item":"restarted","grant":{"Roles":["worker"]}}`))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(IdempotencyKey, "across-a-restart")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			var rep Reply
			_ = json.Unmarshal(w.Body.Bytes(), &rep)
			return w.Code, rep
		}
		status, first := send(NewHandler(f))
		if status != 200 || first.Committed == nil || first.Replayed {
			t.Fatalf("AC3: %d %+v", status, first)
		}
		restarted, err := factory.Open(f.Dir)
		if err != nil {
			t.Fatal(err)
		}
		status, again := send(NewHandler(restarted))
		if status != 200 || !again.Replayed || again.Committed == nil || *again.Committed != *first.Committed || again.Result == nil {
			t.Fatalf("AC3: the restarted hub answered the command sent again with %d %+v", status, again)
		}
		if seq := head(t, restarted); seq != first.Committed.Seq {
			t.Fatalf("AC3: the command sent again after a restart moved the ledger from %d to %d", first.Committed.Seq, seq)
		}
	})
}

type cutWhileRunning struct {
	next http.Handler
	// committed, when set, is closed once the first request has committed:
	// its client goes only then (a client gone before the command takes the
	// factory's lock has it dropped, never run).
	committed <-chan struct{}
	retried   chan struct{}
	once      sync.Once
	mu        sync.Mutex
	sent      map[string]int
	running   sync.WaitGroup
}

func (c *cutWhileRunning) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get(IdempotencyKey)
	if r.URL.Path != "/v1/command" || key == "" {
		c.next.ServeHTTP(w, r)
		return
	}
	c.mu.Lock()
	c.sent[key]++
	sent := c.sent[key]
	c.mu.Unlock()
	if sent == 2 {
		c.once.Do(func() { close(c.retried) })
	}
	if sent != 1 {
		c.next.ServeHTTP(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	body, err := io.ReadAll(r.Body)
	if err != nil {
		cancel()
		return
	}
	first := r.Clone(ctx)
	first.Body = io.NopCloser(bytes.NewReader(body))
	c.running.Add(1)
	go func() {
		defer c.running.Done()
		c.next.ServeHTTP(discard{header: http.Header{}}, first)
	}()
	if c.committed != nil {
		<-c.committed
	}
	cancel()
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		conn.Close()
	}
}

// heldKeep holds the next command's reply before the hub keeps it, after
// its commit: the point where its client may have gone and a retry finds a
// committed command with no kept reply yet.
type heldKeep struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func holdKeep(t *testing.T) *heldKeep {
	h := &heldKeep{entered: make(chan struct{}), release: make(chan struct{})}
	pause := pauseBeforeKeep
	t.Cleanup(func() { pauseBeforeKeep = pause })
	pauseBeforeKeep = func(d time.Duration) {
		if d == 0 {
			h.once.Do(func() { close(h.entered) })
			<-h.release
		}
	}
	return h
}

func raisedStory(t *testing.T, x *driverHub) string {
	t.Helper()
	code, rep, err := x.send("b", Command{Op: "story.new", Story: &factory.StoryFile{Title: "held before its reply is kept"}})
	if code != 200 || rep.Result == nil || rep.Result.ID == "" {
		t.Fatalf("story.new: %d %v", code, err)
	}
	return rep.Result.ID
}

func TestAC3ARetryThatArrivesWhileTheFirstRequestIsStillKeepingItsReplyIsAnsweredWithThatReplyAfterItsClientWentAway(t *testing.T) {
	x := newDriverHub(t)
	cut := &cutWhileRunning{next: Server{Factory: x.f, Auth: x.auth, ReplyGrace: time.Minute}, retried: make(chan struct{}), sent: map[string]int{}}
	x.srv = httptest.NewServer(cut)
	t.Cleanup(x.srv.Close)
	t.Cleanup(cut.running.Wait)
	id := raisedStory(t, x)
	held := holdKeep(t)
	cut.committed = held.entered
	go func() {
		<-held.entered
		<-cut.retried
		time.Sleep(50 * time.Millisecond)
		close(held.release)
	}()
	from := head(t, x.f)
	code, rep, err := x.send("b", Command{Op: factory.OpStoryConfirm, Item: id})
	if code != 200 {
		t.Fatalf("AC3: a confirm retried while its first request was still at intake failed: %d %v", code, err)
	}
	if !rep.Replayed || rep.Committed == nil || rep.Committed.Seq <= from || head(t, x.f) != rep.Committed.Seq {
		t.Fatalf("AC3: the retry does not name the confirm's one commit: %+v, from %d to %d", rep, from, head(t, x.f))
	}
	if rep.Result == nil || rep.Result.ID != id || rep.Result.Item == nil || rep.Result.Item.Station != "code" {
		t.Fatalf("AC3: the retry does not repeat the confirm's reply: %+v", rep.Result)
	}
	if rep.Result.Warning != "" {
		t.Fatalf("AC3: the first request's client going away reached its kept reply: %q", rep.Result.Warning)
	}
}

func TestAC2ARetryOfACommandWhoseHubStoppedBeforeKeepingItsReplyIsAnsweredWithAReplyRebuiltFromItsOneCommit(t *testing.T) {
	x := newDriverHub(t)
	cut := &cutWhileRunning{next: Server{Factory: x.f, Auth: x.auth, ReplyGrace: 200 * time.Millisecond}, retried: make(chan struct{}), sent: map[string]int{}}
	x.srv = httptest.NewServer(cut)
	t.Cleanup(x.srv.Close)
	t.Cleanup(cut.running.Wait)
	id := raisedStory(t, x)
	held := holdKeep(t)
	cut.committed = held.entered
	t.Cleanup(func() { close(held.release) })
	from := head(t, x.f)
	code, rep, err := x.send("b", Command{Op: factory.OpStoryConfirm, Item: id})
	if code != 200 {
		t.Fatalf("AC2: a confirm whose hub kept no reply failed on retry: %d %v", code, err)
	}
	if !rep.Replayed || rep.Committed == nil || rep.Committed.Seq <= from || head(t, x.f) != rep.Committed.Seq {
		t.Fatalf("AC3: the retry does not name the confirm's one commit: %+v, from %d to %d", rep, from, head(t, x.f))
	}
	if rep.Result == nil || rep.Result.ID != id || rep.Result.Item == nil || rep.Result.Item.Station != "code" {
		t.Fatalf("AC2: the rebuilt reply names no placed story: %+v", rep.Result)
	}
	if !strings.Contains(rep.Result.Warning, "rebuilt from the ledger") {
		t.Fatalf("AC2: the rebuilt reply does not say it was rebuilt: %q", rep.Result.Warning)
	}
}

type obstructedRecord struct {
	t     *testing.T
	path  string
	aside string
}

func (o *obstructedRecord) obstruct(ctx context.Context, f *factory.Factory, id string) error {
	dir := filepath.Join(f.Dir, factory.CommandsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	at, err := f.Head()
	if err != nil {
		return err
	}
	for _, e := range entries {
		var rec struct{ Committed factory.Head }
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil && json.Unmarshal(b, &rec) == nil && rec.Committed == at {
			o.path = filepath.Join(dir, e.Name())
		}
	}
	if o.path == "" {
		return fmt.Errorf("no command record under %s", dir)
	}
	o.aside = o.path + ".aside"
	if err := os.Rename(o.path, o.aside); err != nil {
		return err
	}
	return os.Mkdir(o.path, 0o700)
}

func (o *obstructedRecord) clear() {
	o.t.Helper()
	if err := os.Remove(o.path); err != nil {
		o.t.Fatal(err)
	}
}

func sendKeyed(t *testing.T, x *driverHub, key string, c Command) (int, Reply) {
	t.Helper()
	return sendKeyedAs(t, x, "b", key, c)
}

func sendKeyedAs(t *testing.T, x *driverHub, bearer, key string, c Command) (int, Reply) {
	t.Helper()
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", x.srv.URL+"/v1/command", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(IdempotencyKey, key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rep Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return resp.StatusCode, rep
}

func TestAC3AReplyWhoseFirstKeepFailsIsKeptOnItsNextTryAndRepeatedToTheRetry(t *testing.T) {
	x := newDriverHub(t)
	o := &obstructedRecord{t: t}
	pauses, pause := keepReplyPauses, pauseBeforeKeep
	t.Cleanup(func() { keepReplyPauses, pauseBeforeKeep = pauses, pause })
	keepReplyPauses = []time.Duration{0, time.Millisecond}
	x.srv.Close()
	x.srv = httptest.NewServer(Server{Factory: x.f, Auth: x.auth, ReplyGrace: time.Minute})
	id := raisedStory(t, x)
	tries := 0
	pauseBeforeKeep = func(d time.Duration) {
		tries++
		if d == 0 {
			if err := o.obstruct(context.Background(), x.f, id); err != nil {
				t.Error(err)
			}
		} else {
			o.clear()
		}
	}
	confirm := Command{Op: factory.OpStoryConfirm, Item: id, Origin: factory.Origin{Host: "nuc"}}
	code, first := sendKeyed(t, x, "keep-retried", confirm)
	if code != 200 || first.Result == nil || first.Committed == nil {
		t.Fatalf("AC3: the confirm failed: %d %+v", code, first)
	}
	if tries != 2 || first.Result.Warning != "" {
		t.Fatalf("AC3: a keep that failed once was not kept on its next try: %d tries, warning %q", tries, first.Result.Warning)
	}
	code, again := sendKeyed(t, x, "keep-retried", confirm)
	if code != 200 || !again.Replayed || again.Committed == nil || *again.Committed != *first.Committed || head(t, x.f) != first.Committed.Seq {
		t.Fatalf("AC3: the retry does not name the confirm's one commit: %d %+v", code, again)
	}
	if again.Result == nil || again.Result.ID != id || again.Result.Item == nil || again.Result.Item.Station != "code" || again.Result.Warning != "" {
		t.Fatalf("AC3: the retry is not answered with the kept reply: %+v", again.Result)
	}
}

func TestAC3AReplyThatCannotBeKeptSaysSoAndItsRetryIsRebuiltFromItsOneCommit(t *testing.T) {
	x := newDriverHub(t)
	o := &obstructedRecord{t: t}
	pauses, pause := keepReplyPauses, pauseBeforeKeep
	t.Cleanup(func() { keepReplyPauses, pauseBeforeKeep = pauses, pause })
	keepReplyPauses = []time.Duration{0, time.Millisecond}
	x.srv.Close()
	x.srv = httptest.NewServer(Server{Factory: x.f, Auth: x.auth, ReplyGrace: 50 * time.Millisecond})
	id := raisedStory(t, x)
	pauseBeforeKeep = func(d time.Duration) {
		if d == 0 {
			if err := o.obstruct(context.Background(), x.f, id); err != nil {
				t.Error(err)
			}
		}
	}
	confirm := Command{Op: factory.OpStoryConfirm, Item: id, Origin: factory.Origin{Host: "nuc"}}
	code, first := sendKeyed(t, x, "keep-failed", confirm)
	if code != 200 || first.Result == nil || first.Committed == nil || first.Result.ID != id {
		t.Fatalf("AC3: a confirm whose reply could not be kept failed: %d %+v", code, first)
	}
	if !strings.Contains(first.Result.Warning, "kept no reply to repeat") {
		t.Fatalf("AC3: a reply the hub could not keep does not say so: %q", first.Result.Warning)
	}
	o.clear()
	if err := os.Rename(o.aside, o.path); err != nil {
		t.Fatal(err)
	}
	code, again := sendKeyed(t, x, "keep-failed", confirm)
	if code != 200 || !again.Replayed || again.Committed == nil || *again.Committed != *first.Committed || head(t, x.f) != first.Committed.Seq {
		t.Fatalf("AC3: the retry of a confirm with no kept reply does not name its one commit: %d %+v", code, again)
	}
	if again.Result == nil || again.Result.ID != id || !strings.Contains(again.Result.Warning, "rebuilt from the ledger") {
		t.Fatalf("AC3: the retry is not rebuilt from the ledger: %+v", again.Result)
	}
}

func TestAC3ARetryWaitsForAnUnkeptReplyForItsGraceOnItsOwnClockWhateverTimeTheCommittingHubStamped(t *testing.T) {
	x := newDriverHub(t)
	const grace = 200 * time.Millisecond
	for _, skew := range []time.Duration{-time.Hour, time.Hour} {
		r := factory.CommandRequest{Hub: "hub-a", Actor: "bob", Key: fmt.Sprintf("skewed-%d", skew/time.Hour), Committed: factory.Head{Seq: 1}, At: time.Now().Add(skew)}
		if err := x.f.KeepReply(r); err != nil {
			t.Fatal(err)
		}
		graceOver := time.After(grace)
		done := make(chan bool, 1)
		go func() {
			_, ok := Server{Factory: x.f, ReplyGrace: grace}.keptReply(context.Background(), r)
			done <- ok
		}()
		select {
		case ok := <-done:
			if ok {
				t.Fatalf("AC3: a commit stamped %v from this hub's clock was answered with a kept reply it never had", skew)
			}
			select {
			case <-graceOver:
			default:
				t.Fatalf("AC3: a commit stamped %v from this hub's clock was rebuilt before its grace of %v", skew, grace)
			}
		case <-time.After(time.Minute):
			t.Fatalf("AC3: a commit stamped %v from this hub's clock still waits for its reply a minute on, past its grace of %v", skew, grace)
		}
	}
}

func TestAC3ADriverActRetriedAfterItsDriverLeaseMovedOnIsAnsweredWithItsOneCommitAndANewActIsStillFenced(t *testing.T) {
	x := newDriverHub(t)
	if code, _, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}}); code != 200 {
		t.Fatalf("the first claim: %d %v", code, err)
	}
	wait := Command{Op: OpDriverWait, Item: x.id, Act: &Act{Station: "code", Cause: "primary act"}, DriverEpoch: 1, Origin: factory.Origin{Host: "nuc"}}
	code, first := sendKeyedAs(t, x, "d", "driver-wait", wait)
	if code != 200 || first.Committed == nil {
		t.Fatalf("AC3: the primary's act at its epoch: %d %+v", code, first)
	}
	x.now.Add(factory.LeaseSeconds*1000 + 1000)
	if code, _, err := x.send("d2", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-b"}}); code != 200 {
		t.Fatalf("the standby's claim after 300s: %d %v", code, err)
	}
	from := head(t, x.f)
	code, again := sendKeyedAs(t, x, "d", "driver-wait", wait)
	if code != 200 || !again.Replayed || again.Committed == nil || *again.Committed != *first.Committed {
		t.Fatalf("AC3: the retry of an act committed before its driver lease moved on is not answered with its one commit: %d %+v", code, again)
	}
	if head(t, x.f) != from {
		t.Fatal("AC3: the retry of a committed act committed again")
	}
	if code, _ := sendKeyedAs(t, x, "d", "driver-wait-new", wait); code != 409 || head(t, x.f) != from {
		t.Fatalf("AC3: a new act at the old driver epoch was not fenced: %d", code)
	}
}
