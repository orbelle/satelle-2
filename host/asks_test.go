package host

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const otherKey = "key-of-north-1"

type north struct {
	*httptest.Server
	mu     sync.Mutex
	key    string
	status int
	fault  string
	wait   int
	loses  bool
	became cloud.Became
	posts  []cloud.Post
	reads  int
}

func newNorth(t *testing.T) *north {
	t.Helper()
	o := &north{key: otherKey, became: cloud.Became{State: "open"}}
	o.Server = httptest.NewServer(o)
	t.Cleanup(o.Close)
	return o
}

func (o *north) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	answers := func(status int, v any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	asks := r.Method == http.MethodPost
	if asks {
		var p cloud.Post
		json.NewDecoder(r.Body).Decode(&p)
		o.posts = append(o.posts, p)
	} else {
		o.reads++
	}
	switch {
	case o.loses:
		panic(http.ErrAbortHandler)
	case r.Header.Get("Authorization") != "Bearer "+o.key:
		answers(http.StatusUnauthorized, cloud.Posted{Fault: "this is not the key of a service"})
	case o.status != 0:
		if o.wait != 0 {
			w.Header().Set("Retry-After", strconv.Itoa(o.wait))
		}
		answers(o.status, cloud.Posted{Request: "sto_notice", Fault: o.fault, Wait: o.wait})
	case asks:
		answers(http.StatusOK, cloud.Posted{Request: "sto_there"})
	default:
		answers(http.StatusOK, o.became)
	}
}

func (o *north) set(change func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	change()
}

func (o *north) got() (posts []cloud.Post, reads int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append(posts, o.posts...), o.reads
}

func (w *trial) names(o *north) (key string) {
	w.t.Helper()
	key = filepath.Join(w.t.TempDir(), "key")
	write(w.t, key, otherKey+"\n")
	w.edit(configFile, "[machine]\n", "[machine]\n[secrets.NORTH]\ncommand = \"north\"\n[factories.north]\naddress = \""+o.URL+"\"\nsecret = \"NORTH\"\n")
	script := filepath.Join(w.Root, folder, "scripts/north")
	write(w.t, script, "#!/bin/sh\ncat '"+key+"'\n")
	must(w.t, os.Chmod(script, 0o755))
	git(w.t, w.Root, "add", "--all")
	git(w.t, w.Root, "commit", "--quiet", "-m", "Name another factory")
	return key
}

type inquirer struct {
	*trial
	other *north
	key   string
	now   time.Time
	said  strings.Builder
}

func newInquirer(t *testing.T) *inquirer {
	t.Helper()
	q := &inquirer{trial: newSmall(t), other: newNorth(t), now: time.Now()}
	q.key = q.names(q.other)
	q.apply()
	return q
}

func (w *trial) asksNorth(text string) uint64 {
	w.t.Helper()
	n, err := w.AskFactory(w.t.Context(), "north", text, writer)
	must(w.t, err)
	return n
}

func (q *inquirer) after(d time.Duration) engine.Asked {
	q.t.Helper()
	q.now = q.now.Add(d)
	must(q.t, q.askAround(q.t.Context(), q.now, once(func(s string) { q.said.WriteString(s + "\n") })))
	return q.onlyAsk()
}

func (w *trial) onlyAsk() engine.Asked {
	w.t.Helper()
	s, err := w.Status(w.t.Context())
	must(w.t, err)
	if len(s.Asks) != 1 {
		w.t.Fatalf("status lists %d questions and not one: %+v", len(s.Asks), s.Asks)
	}
	return s.Asks[0]
}

func TestCheckRefusesAnotherFactoryWithoutAddressOrKey(t *testing.T) {
	w := newSmall(t)
	w.names(newNorth(t))
	if _, err := Check(w.Root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.Root, folder, configFile)
	whole, err := os.ReadFile(path)
	must(t, err)
	at := string(whole)[strings.Index(string(whole), "address = "):]
	address, _, _ := strings.Cut(at, "\n")
	for _, x := range []struct{ from, to, want string }{
		{address, "", "satelle.toml: factories.north has no address, which is that of its server"},
		{address, `address = "north"`, `satelle.toml: factories.north.address is "north": it is not the address of a server`},
		{`secret = "NORTH"`, "", "satelle.toml: factories.north has no secret, which is the one that holds the key it gave this factory"},
		{`secret = "NORTH"`, `secret = "SOUTH"`, `satelle.toml: factories.north names secret "SOUTH", and satelle.toml does not hold it`},
	} {
		write(t, path, strings.Replace(string(whole), x.from, x.to, 1))
		_, err := Check(w.Root)
		holds(t, err, x.want)
	}
}

func TestAQuestionToAFactoryThatIsNotNamedIsRefused(t *testing.T) {
	q := newInquirer(t)
	_, err := q.AskFactory(t.Context(), "south", "Which lamp?", writer)
	holds(t, err, `factory "south" is not named`)
	if s, err := q.Status(t.Context()); err != nil || len(s.Asks) != 0 {
		t.Errorf("a refused question is kept: %+v %v", s.Asks, err)
	}
	q.asksNorth("Which lamp?")
	q.edit(configFile, "[factories.north]", "[factories.west]")
	git(t, q.Root, "commit", "--quiet", "-am", "Take the name out")
	q.apply()
	if a := q.after(0); !strings.Contains(a.Reason, `factory "north" is not named`) {
		t.Errorf("status says of a factory that is no longer named: %+v", a)
	}
	if posts, reads := q.other.got(); len(posts)+reads != 0 {
		t.Errorf("a factory that is no longer named got %+v and was read %d times", posts, reads)
	}
}

func TestAQuestionIsSentAgainAsTheSameOne(t *testing.T) {
	q := newInquirer(t)
	q.asksNorth("Which lamp?\nThe red\x1b one?")
	q.other.set(func() { q.other.loses = true })
	if a := q.after(0); a.Request != "" || !strings.Contains(q.said.String(), "is tried again") {
		t.Fatalf("without an answer it is %+v, and serve says %q", a, q.said.String())
	}
	q.other.set(func() { q.other.loses, q.other.became.State = false, "ended" })
	if a := q.after(askingPace); a.Request != "sto_there" || a.State != "ended" {
		t.Errorf("sent again it is %+v", a)
	}
	q.after(askingPace)
	posts, reads := q.other.got()
	if len(posts) != 2 || posts[0] != posts[1] || posts[0].Mark == "" || posts[0].Kind != cloud.KindQuestion || posts[0].Title != "Which lamp?" || reads != 2 {
		t.Errorf("the other factory was read %d times and got %+v", reads, posts)
	}
}

func TestTheNextPrimeSendsTheSameQuestion(t *testing.T) {
	t.Parallel()
	s, o, w := newSite(t, cloudtest.Migrated(t)), newNorth(t), newSmall(t)
	w.names(o)
	o.set(func() { o.status, o.fault = http.StatusBadGateway, "away" })
	a, b := s.pairOf(w)
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("and this machine stands by")
	a.asksNorth("Which lamp?")
	a.until("the question was sent and not answered", func() bool { posts, _ := o.got(); return len(posts) != 0 })
	a.stop()
	before, _ := o.got()
	o.set(func() { o.status = 0 })
	b.says("this machine is prime under number")
	b.until("the next prime has the request", func() bool { return b.onlyAsk().Request == "sto_there" })
	posts, _ := o.got()
	if len(posts) != len(before)+1 || posts[len(before)] != before[0] {
		t.Errorf("the next prime sent %+v after %+v", posts[len(before):], before)
	}
}

func TestAQuestionWaitsAsLongAsTheOtherServerSays(t *testing.T) {
	q := newInquirer(t)
	q.asksNorth("Which lamp?")
	q.other.set(func() { q.other.status, q.other.fault, q.other.wait = http.StatusTooManyRequests, "too many", 600 })
	if a := q.after(0); a.Request != "" || !strings.Contains(a.Reason, "too many") || !a.Until.Equal(q.now.Add(10*time.Minute)) {
		t.Errorf("told to wait at %s it is %+v", q.now, a)
	}
	q.other.set(func() { q.other.status, q.other.wait = 0, 0 })
	q.abroad.due = nil
	q.after(599 * time.Second)
	if posts, _ := q.other.got(); len(posts) != 1 {
		t.Errorf("before that time it was sent %d times", len(posts))
	}
	if a := q.after(time.Second); a.Request != "sto_there" || a.Reason != "" || !a.Until.IsZero() {
		t.Errorf("after that time it is %+v", a)
	}
}

func TestStatusSaysWhyAQuestionIsNotTaken(t *testing.T) {
	q := newInquirer(t)
	q.asksNorth("Which lamp?")
	write(t, q.key, "key-of-nobody\n")
	if a := q.after(0); !strings.Contains(a.Reason, "this is not the key of a service") {
		t.Errorf("with a refused key it is %+v", a)
	}
	write(t, q.key, otherKey+"\n")
	q.other.set(func() { q.other.status, q.other.fault = http.StatusConflict, "this factory takes no requests" })
	if a := q.after(askingPace); !strings.Contains(a.Reason, "this factory takes no requests") {
		t.Errorf("at a factory that takes none it is %+v", a)
	}
	q.other.set(func() { q.other.status = 0 })
	if a := q.after(askingPace); a.Reason != "" || a.State != "open" {
		t.Errorf("once it is taken it is %+v", a)
	}
	q.other.set(func() { q.other.became = cloud.Became{State: "refused", Reason: "no new request is taken now"} })
	if a := q.after(askingPace); a.State != "refused" || a.Reason != "no new request is taken now" {
		t.Errorf("refused later it is %+v", a)
	}
}

func TestTheKeyOfAnotherFactoryIsShownNowhere(t *testing.T) {
	q := newInquirer(t)
	q.asksNorth("Which lamp?")
	q.other.set(func() { q.other.status, q.other.fault = http.StatusForbidden, "you sent "+otherKey })
	first := q.after(0)
	q.other.set(func() { q.other.status, q.other.fault = http.StatusBadGateway, "away with "+otherKey })
	q.after(askingPace)
	q.other.set(func() {
		q.other.status = 0
		q.other.became.Messages = []cloud.Answered{{Text: "your key is " + otherKey, At: q.now}}
	})
	last := q.after(askingPace)
	if !strings.Contains(first.Reason, "you sent "+hidden) || !strings.Contains(q.said.String(), "away with "+hidden) || len(last.Answers) != 1 || last.Answers[0].Text != "your key is "+hidden {
		t.Errorf("it shows %q, %q and %+v", first.Reason, q.said.String(), last.Answers)
	}
	events, err := q.store.Read(0)
	must(t, err)
	kept, err := json.Marshal(events)
	must(t, err)
	if strings.Contains(string(kept)+q.said.String(), otherKey) {
		t.Error("the ledger or what serve says holds the key")
	}
}
