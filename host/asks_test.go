package host_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func newNorth(t *testing.T) *hosttest.North {
	t.Helper()
	o := &hosttest.North{Key: hosttest.OtherKey, Became: cloud.Became{State: "open"}}
	o.Server = httptest.NewServer(o)
	t.Cleanup(o.Close)
	return o
}

type inquirer struct {
	*hosttest.Trial
	other *hosttest.North
	key   string
	now   time.Time
	said  strings.Builder
}

func newInquirer(t *testing.T) *inquirer {
	t.Helper()
	q := &inquirer{Trial: hosttest.NewSmall(t), other: newNorth(t), now: time.Now()}
	q.key = q.Names(q.other)
	q.ApplyNow()
	return q
}

func (q *inquirer) after(d time.Duration) engine.Asked {
	q.T.Helper()
	q.now = q.now.Add(d)
	hosttest.Must(q.T, q.AskAround(q.T.Context(), q.now, factory.Once(func(s string) { q.said.WriteString(s + "\n") })))
	return q.OnlyAsk()
}

func TestCheckRefusesAnotherFactoryWithoutAddressOrKey(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.Names(newNorth(t))
	if _, err := factory.Check(w.Root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.Root, factory.Folder, factory.ConfigFile)
	whole, err := os.ReadFile(path)
	hosttest.Must(t, err)
	at := string(whole)[strings.Index(string(whole), "address = "):]
	address, _, _ := strings.Cut(at, "\n")
	for _, x := range []struct{ from, to, want string }{
		{address, "", "satelle.toml: factories.north has no address, which is that of its server"},
		{address, `address = "north"`, `satelle.toml: factories.north.address is "north": it is not the address of a server`},
		{`secret = "NORTH"`, "", "satelle.toml: factories.north has no secret, which is the one that holds the key it gave this factory"},
		{`secret = "NORTH"`, `secret = "SOUTH"`, `satelle.toml: factories.north names secret "SOUTH", and satelle.toml does not hold it`},
	} {
		hosttest.Write(t, path, strings.Replace(string(whole), x.from, x.to, 1))
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, x.want)
	}
}

func TestAQuestionToAFactoryThatIsNotNamedIsRefused(t *testing.T) {
	q := newInquirer(t)
	_, err := q.AskFactory(t.Context(), "south", "Which lamp?", hosttest.Writer)
	hosttest.Holds(t, err, `factory "south" is not named`)
	if s, err := q.Status(t.Context()); err != nil || len(s.Asks) != 0 {
		t.Errorf("a refused question is kept: %+v %v", s.Asks, err)
	}
	q.AsksNorth("Which lamp?")
	q.Edit(factory.ConfigFile, "[factories.north]", "[factories.west]")
	hosttest.Git(t, q.Root, "commit", "--quiet", "-am", "Take the name out")
	q.ApplyNow()
	if a := q.after(0); !strings.Contains(a.Reason, `factory "north" is not named`) {
		t.Errorf("status says of a factory that is no longer named: %+v", a)
	}
	if posts, reads := q.other.Got(); len(posts)+reads != 0 {
		t.Errorf("a factory that is no longer named got %+v and was read %d times", posts, reads)
	}
}

func TestAQuestionIsSentAgainAsTheSameOne(t *testing.T) {
	q := newInquirer(t)
	q.AsksNorth("Which lamp?\nThe red\x1b one?")
	q.other.Set(func() { q.other.Loses = true })
	if a := q.after(0); a.Request != "" || !strings.Contains(q.said.String(), "is tried again") {
		t.Fatalf("without an answer it is %+v, and serve says %q", a, q.said.String())
	}
	q.other.Set(func() { q.other.Loses, q.other.Became.State = false, "ended" })
	if a := q.after(host.AskingPace); a.Request != "sto_there" || a.State != "ended" {
		t.Errorf("sent again it is %+v", a)
	}
	q.after(host.AskingPace)
	posts, reads := q.other.Got()
	if len(posts) != 2 || posts[0] != posts[1] || posts[0].Mark == "" || posts[0].Kind != cloud.KindQuestion || posts[0].Title != "Which lamp?" || reads != 2 {
		t.Errorf("the other factory was read %d times and got %+v", reads, posts)
	}
}

func TestTheNextPrimeSendsTheSameQuestion(t *testing.T) {
	testutil.Beside(t)
	s, o, w := hosttest.NewSite(t, cloudtest.Migrated(t)), newNorth(t), hosttest.NewSmall(t)
	w.Names(o)
	o.Set(func() { o.Status, o.Fault = http.StatusBadGateway, "away" })
	a, b := s.PairOf(w)
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	a.AsksNorth("Which lamp?")
	a.Until("the question was sent and not answered", func() bool { posts, _ := o.Got(); return len(posts) != 0 })
	a.Stop()
	before, _ := o.Got()
	o.Set(func() { o.Status = 0 })
	b.Says("this machine is prime under number")
	b.Until("the next prime has the request", func() bool { return b.OnlyAsk().Request == "sto_there" })
	posts, _ := o.Got()
	if len(posts) != len(before)+1 || posts[len(before)] != before[0] {
		t.Errorf("the next prime sent %+v after %+v", posts[len(before):], before)
	}
}

func TestAQuestionWaitsAsLongAsTheOtherServerSays(t *testing.T) {
	q := newInquirer(t)
	q.AsksNorth("Which lamp?")
	q.other.Set(func() { q.other.Status, q.other.Fault, q.other.Wait = http.StatusTooManyRequests, "too many", 600 })
	if a := q.after(0); a.Request != "" || !strings.Contains(a.Reason, "too many") || !a.Until.Equal(q.now.Add(10*time.Minute)) {
		t.Errorf("told to wait at %s it is %+v", q.now, a)
	}
	q.other.Set(func() { q.other.Status, q.other.Wait = 0, 0 })
	q.Abroad.Due = nil
	q.after(599 * time.Second)
	if posts, _ := q.other.Got(); len(posts) != 1 {
		t.Errorf("before that time it was sent %d times", len(posts))
	}
	if a := q.after(time.Second); a.Request != "sto_there" || a.Reason != "" || !a.Until.IsZero() {
		t.Errorf("after that time it is %+v", a)
	}
}

func TestStatusSaysWhyAQuestionIsNotTaken(t *testing.T) {
	q := newInquirer(t)
	q.AsksNorth("Which lamp?")
	hosttest.Write(t, q.key, "key-of-nobody\n")
	if a := q.after(0); !strings.Contains(a.Reason, "this is not the key of a service") {
		t.Errorf("with a refused key it is %+v", a)
	}
	hosttest.Write(t, q.key, hosttest.OtherKey+"\n")
	q.other.Set(func() { q.other.Status, q.other.Fault = http.StatusConflict, "this factory takes no requests" })
	if a := q.after(host.AskingPace); !strings.Contains(a.Reason, "this factory takes no requests") {
		t.Errorf("at a factory that takes none it is %+v", a)
	}
	q.other.Set(func() { q.other.Status = 0 })
	if a := q.after(host.AskingPace); a.Reason != "" || a.State != "open" {
		t.Errorf("once it is taken it is %+v", a)
	}
	q.other.Set(func() { q.other.Became = cloud.Became{State: "refused", Reason: "no new request is taken now"} })
	if a := q.after(host.AskingPace); a.State != "refused" || a.Reason != "no new request is taken now" {
		t.Errorf("refused later it is %+v", a)
	}
}

func TestTheKeyOfAnotherFactoryIsShownNowhere(t *testing.T) {
	q := newInquirer(t)
	q.AsksNorth("Which lamp?")
	q.other.Set(func() { q.other.Status, q.other.Fault = http.StatusForbidden, "you sent "+hosttest.OtherKey })
	first := q.after(0)
	q.other.Set(func() { q.other.Status, q.other.Fault = http.StatusBadGateway, "away with "+hosttest.OtherKey })
	q.after(host.AskingPace)
	q.other.Set(func() {
		q.other.Status = 0
		q.other.Became.Messages = []cloud.Answered{{Text: "your key is " + hosttest.OtherKey, At: q.now}}
	})
	last := q.after(host.AskingPace)
	if !strings.Contains(first.Reason, "you sent "+factory.Hidden) || !strings.Contains(q.said.String(), "away with "+factory.Hidden) || len(last.Answers) != 1 || last.Answers[0].Text != "your key is "+factory.Hidden {
		t.Errorf("it shows %q, %q and %+v", first.Reason, q.said.String(), last.Answers)
	}
	events, err := q.Store.Read(0)
	hosttest.Must(t, err)
	kept, err := json.Marshal(events)
	hosttest.Must(t, err)
	if strings.Contains(string(kept)+q.said.String(), hosttest.OtherKey) {
		t.Error("the ledger or what serve says holds the key")
	}
}
