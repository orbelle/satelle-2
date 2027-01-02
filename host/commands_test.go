package host

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func newNote(title string) cloud.Command {
	return cloud.Command{Act: "story new", Args: []string{title}, By: "laptop", Kind: ledger.KindPerson}
}

func (m *member) carries(then func()) *atomic.Int32 {
	ran := new(atomic.Int32)
	m.Carry = func(_ context.Context, _ *Factory, c Carried) (cloud.Answer, error) {
		by, err := m.CallerOf(c)
		if err != nil {
			return cloud.Answer{}, err
		}
		id, err := m.NewID("sto")
		if err == nil {
			err = m.Book.Create(id, engine.Created{Title: c.Args[0], Category: "note", Repository: "child"}, by.Actor)
		}
		if err != nil {
			return cloud.Answer{}, err
		}
		ran.Add(1)
		then()
		return cloud.Answer{Out: []byte(id + "\n"), Exit: new(int)}, nil
	}
	return ran
}

func (m *member) whenAsking(do func(r *http.Request)) { m.asked.Store(&do) }

func hurry(all ...*member) {
	for _, m := range all {
		m.share.hurry.Store(true)
	}
}

func (m *member) titled(title string) (found []string) {
	m.t.Helper()
	m.Book.View(func(_ engine.Applied, state engine.State) {
		for id, it := range state.Items {
			if it.Title == title {
				found = append(found, id)
			}
		}
	})
	return found
}

func TestACommandWithoutAnAnswerIsWithdrawnAndSaysWhatIsKnown(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pairOf(newNotes(t))
		started, release := make(chan struct{}, 1), make(chan struct{})
		waits := atomic.Bool{}
		ran := a.carries(func() {
			if waits.Load() {
				started <- struct{}{}
				select {
				case <-release:
				case <-t.Context().Done():
				}
			}
		})
		stoppedOnceStarted := func() context.Context {
			ctx, stop := context.WithCancel(t.Context())
			go func() {
				defer stop()
				select {
				case <-started:
				case <-ctx.Done():
				}
			}()
			return ctx
		}
		says := func(err error, later bool, wants ...string) {
			t.Helper()
			if is := errors.As(err, new(NotNow)); err == nil || is != later {
				t.Fatalf("it ended with %v, and to be tried again is %v", err, is)
			}
			for _, want := range wants {
				holds(t, err, want)
			}
		}
		cutsPrime := func() {
			t.Helper()
			a.cut.Store(true)
			a.until("the prime asks nothing more", func() bool { return a.under.Load() == 0 })
			s.memory.LeadEnds(func(now, _ time.Time) time.Time { return now.Add(time.Hour) })
		}
		const unknown = "whether it is carried out is not known"

		_, err := b.commandWithin(t.Context(), newNote("nobody"), time.Hour)
		says(err, false, "no machine leads now", "was not carried out")

		a.serve()
		a.says("this machine is prime under number")
		cutsPrime()
		_, err = b.commandWithin(t.Context(), newNote("early"), 12*time.Second)
		says(err, true, "the prime did not answer within 12s", "withdrawn before the prime had it, and is never carried out")
		a.cut.Store(false)

		waits.Store(true)
		_, err = b.commandWithin(stoppedOnceStarted(), newNote("slow"), time.Hour)
		says(err, false, "it was stopped before the prime had answered", unknown)
		release <- struct{}{}
		a.until("the prime has carried it out", func() bool { return ran.Load() == 1 })

		beats := atomic.Int32{}
		a.whenAsking(func(r *http.Request) {
			if r.URL.Path == cloud.PrimePath {
				beats.Add(1)
			}
		})
		var answer cloud.Answer
		ended := make(chan error, 1)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go func() {
			var err error
			answer, err = b.commandWithin(ctx, newNote("just in time"), time.Hour)
			ended <- err
		}()
		a.until("the prime carries it out", func() bool { return len(started) == 1 })
		<-started
		var withdrawals atomic.Int32
		b.whenAsking(func(r *http.Request) {
			if r.URL.Path != cloud.CommandsPath {
				return
			}
			if r.Method != http.MethodDelete {
				panic(http.ErrAbortHandler)
			}
			withdrawals.Add(1)
		})
		b.until("the other machine reads no answer", func() bool { return b.under.Load() == 0 })
		s.memory.OrdersEnd(time.Now().Add(time.Hour))
		release <- struct{}{}
		a.until("the server has the answer", s.memory.Answered)
		stop()
		err = <-ended
		if withdrawals.Load() == 0 {
			t.Error("the command ended without a withdrawal")
		}
		if made := a.titled("just in time"); err != nil || len(made) != 1 || string(answer.Out) != made[0]+"\n" {
			t.Errorf("an answer that came with the withdrawal is %q %v, for %v", answer.Out, err, made)
		}

		waits.Store(false)
		b.whenAsking(func(r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == cloud.CommandsPath {
				b.cut.Store(true)
			}
		})
		cutsPrime()
		_, err = b.commandWithin(t.Context(), newNote("cut off"), 12*time.Second)
		says(err, false, "the server did not answer within 12s", unknown)

		a.cut.Store(false)
		b.cut.Store(false)
		n := beats.Load()
		a.until("the prime leads on", func() bool {
			hurry(a)
			hosts, err := b.askHosts(t.Context(), b.at().Server, b.at().Name)
			return beats.Load() >= n+2 && err == nil && led(hosts)
		})
		cutsPrime()
		var asks atomic.Bool
		gone := make(chan struct{})
		b.whenAsking(func(r *http.Request) {
			if r.URL.Path == cloud.HostsPath {
				asks.Store(true)
				select {
				case <-gone:
				case <-r.Context().Done():
				}
			}
		})
		go func() {
			_, err := b.commandWithin(t.Context(), newNote("left alone"), 12*time.Second)
			ended <- err
		}()
		b.until("the other machine asks who is prime", func() bool { return asks.Load() || len(ended) == 1 })
		s.memory.LeadEnds(func(now, _ time.Time) time.Time { return now })
		close(gone)
		says(<-ended, true, "no machine is prime now", "withdrawn before the prime had it, and is never carried out")

		if made := slices.Concat(a.titled("nobody"), a.titled("early"), a.titled("left alone")); len(made) != 0 {
			t.Errorf("a command that is never carried out raised %v", made)
		}
	})
}

func TestAnApplyThatOutlastsItsCommandIsCarriedOutOnce(t *testing.T) {
	t.Parallel()
	_, a, b := notes(t)
	write(t, filepath.Join(b.Root, folder, "skills", "more.md"), "Do more.\n")
	git(t, b.Root, "add", "--all")
	git(t, b.Root, "commit", "--quiet", "-m", "More")
	git(t, b.Root, "push", "--quiet", "origin", "HEAD:refs/heads/side")
	commit := git(t, b.Root, "rev-parse", "HEAD")
	release, ran := make(chan struct{}), atomic.Int32{}
	a.Carry = func(ctx context.Context, _ *Factory, c Carried) (cloud.Answer, error) {
		ran.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return cloud.Answer{}, ctx.Err()
		}
		by, err := a.CallerOf(c)
		if err == nil {
			_, err = a.Apply(ctx, by, Exception{Commit: c.Commit})
		}
		return cloud.Answer{Exit: new(int)}, err
	}
	b.whenAsking(func(*http.Request) { hurry(a) })
	a.serve()
	a.says("this machine is prime under number")

	_, err := b.commandWithin(t.Context(), cloud.Command{Act: "apply", Commit: commit, By: "laptop", Kind: ledger.KindPerson}, 10*time.Second)
	for _, want := range []string{"the prime did not answer within 10s", "whether it is carried out is not known, and satelle log shows it"} {
		holds(t, err, want)
	}
	if errors.As(err, new(NotNow)) {
		t.Errorf("it is to be tried again, though the prime has it: %v", err)
	}

	applied := func() (n int) {
		for _, e := range a.events0() {
			if e.Operation == engine.OpApplied && strings.Contains(e.Evidence, commit) {
				n++
			}
		}
		return n
	}
	if n := applied(); n != 0 {
		t.Errorf("before the prime went on it has %d entries", n)
	}
	close(release)
	a.until("the prime has applied it", func() bool { return applied() != 0 })
	beats := atomic.Int32{}
	a.whenAsking(func(r *http.Request) {
		if r.URL.Path == cloud.PrimePath {
			beats.Add(1)
		}
	})
	a.until("the prime leads on", func() bool { hurry(a); return beats.Load() > 2 })
	if source, _ := a.source(); ran.Load() != 1 || applied() != 1 || source != commit {
		t.Errorf("it ran %d times, with %d entries, and %s is applied", ran.Load(), applied(), source)
	}
}

func TestACommandIsCarriedOutOnceWhenItsAnswerIsLostOrThePrimeChanges(t *testing.T) {
	t.Parallel()
	s, a, b := notes(t)
	type ending struct {
		answer cloud.Answer
		err    error
	}
	hurries := func(r *http.Request) {
		if r.URL.Path == cloud.CommandsPath {
			hurry(a, b)
		}
	}
	b.whenAsking(hurries)
	gives := func(title string) chan ending {
		done := make(chan ending, 1)
		go func() {
			answer, err := b.commandWithin(t.Context(), newNote(title), 2*time.Minute)
			done <- ending{answer, err}
		}()
		return done
	}
	ends := func(done chan ending) string {
		t.Helper()
		got := <-done
		if got.err != nil || got.answer.Exit == nil || *got.answer.Exit != 0 {
			t.Fatalf("the command ended with %+v %v\n%s\n%s", got.answer, got.err, a.said.String(), b.said.String())
		}
		return string(got.answer.Out) + string(got.answer.Err)
	}
	once := func(m *member, title string) string {
		t.Helper()
		made := m.titled(title)
		if len(made) != 1 {
			t.Fatalf("%q was raised as %v", title, made)
		}
		return made[0]
	}
	var lost atomic.Int32
	loses := func(alsoEvents bool) {
		lost.Store(0)
		a.whenAsking(func(r *http.Request) {
			answers := false
			if r.URL.Path == cloud.PrimePath {
				data, _ := io.ReadAll(r.Body)
				var beat cloud.Beat
				json.Unmarshal(data, &beat)
				answers, r.Body = len(beat.Answers) != 0, io.NopCloser(strings.NewReader(string(data)))
			}
			if answers || alsoEvents && r.Method == http.MethodPost && r.URL.Path == cloud.EventsPath {
				lost.Add(1)
				panic(http.ErrAbortHandler)
			}
		})
	}
	isLost := func() {
		t.Helper()
		a.until("what the prime did is lost on its way", func() bool { return lost.Load() != 0 })
	}
	reaches := func() { a.whenAsking(func(*http.Request) {}) }

	onA, onB := a.carries(func() {}), b.carries(func() {})
	a.serve()
	a.says("this machine is prime under number")

	loses(false)
	done := gives("one")
	isLost()
	reaches()
	if said := ends(done); said != once(a, "one")+"\n" {
		t.Errorf("after a lost answer it prints %q", said)
	}

	loses(false)
	done = gives("two")
	isLost()
	a.stop()
	reaches()
	a.serve()
	if said := ends(done); said != once(a, "two")+"\n" {
		t.Errorf("after serve started again it prints %q", said)
	}

	var posts atomic.Int32
	b.whenAsking(func(r *http.Request) {
		hurries(r)
		if r.Method == http.MethodPost && r.URL.Path == cloud.CommandsPath && posts.Add(1) == 1 {
			passed := r.Clone(r.Context())
			passed.RequestURI, passed.URL.Scheme, passed.URL.Host = "", "http", strings.TrimPrefix(s.hub, "http://")
			if answer, err := http.DefaultTransport.RoundTrip(passed); err != nil || answer.StatusCode != http.StatusOK {
				t.Errorf("the server does not take the command: %+v %v", answer, err)
			} else {
				answer.Body.Close()
			}
			panic(http.ErrAbortHandler)
		}
	})
	if said := ends(gives("sent again")); said != once(a, "sent again")+"\n" || posts.Load() != 2 {
		t.Errorf("a command that was sent %d times, for its first answer was lost, prints %q", posts.Load(), said)
	}
	b.whenAsking(hurries)

	first, second := ends(gives("twice")), ends(gives("twice"))
	if made := a.titled("twice"); len(made) != 2 || first == second {
		t.Errorf("the same command given twice raised %v, and printed %q and %q", made, first, second)
	}
	if n := onA.Load(); n != 5 {
		t.Errorf("the prime ran %d commands for five", n)
	}

	b.serve()
	b.says("and this machine stands by")
	loses(false)
	done = gives("three")
	isLost()
	b.until("the entry is on the other machine", func() bool { hurry(a, b); return len(b.titled("three")) == 1 })
	a.stop()
	said := ends(done)
	if id := once(b, "three"); !strings.Contains(said, "story new was carried out: it is entry ") || !strings.Contains(said, id) || onB.Load() != 0 {
		t.Errorf("under the next prime, which ran %d, it prints %q", onB.Load(), said)
	}
	reaches()
	a.serve()
	a.until("the first machine stands by", func() bool { hurry(a, b); return strings.Contains(a.said.String(), "and this machine stands by") })
	b.stop()
	a.until("the first machine leads again", func() bool { hurry(a, b); _, may := a.role.may(); return may })
	b.serve()
	b.until("the other machine stands by again", func() bool { hurry(a, b); return strings.Count(b.said.String(), "and this machine stands by") > 1 })

	loses(true)
	done = gives("four")
	isLost()
	a.stop()
	if said := ends(done); said != once(b, "four")+"\n" || onB.Load() != 1 {
		t.Errorf("when the first prime could not tell of it, the next ran %d and it prints %q", onB.Load(), said)
	}
	reaches()
	a.serve()
	a.until("the first machine has the ledger of the next prime", func() bool {
		hurry(a, b)
		made := a.titled("four")
		return len(made) == 1 && made[0] == once(b, "four")
	})
}

func TestAMessageTakenFromAnotherMachineIsGivenOutOnceAndThePrimeLeadsOn(t *testing.T) {
	t.Parallel()
	s, a, b := notes(t)
	for _, m := range []*member{a, b} {
		m.Carry = func(ctx context.Context, _ *Factory, c Carried) (cloud.Answer, error) {
			by, err := m.CallerOf(c)
			if err != nil {
				return cloud.Answer{}, err
			}
			taken, err := m.TakeMessage(ctx, c.Args[0], by.Actor)
			return cloud.Answer{Out: []byte(taken.Text), Exit: new(int)}, err
		}
	}
	a.serve()
	a.says("this machine is prime under number")
	must(t, a.Book.Create("sto_1", engine.Created{Title: "a wish", Category: "note", Repository: "child", Origin: eve}, ann))
	first, err := a.WriteMessage("sto_1", "one", writer)
	must(t, err)
	second, err := a.WriteMessage("sto_1", "two", writer)
	must(t, err)
	a.until("the server has the messages", func() bool { return a.at().Sent >= second })

	var held atomic.Bool
	var beats atomic.Int32
	held.Store(true)
	a.whenAsking(func(r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == cloud.EventsPath && held.Load():
			panic(http.ErrAbortHandler)
		case r.URL.Path == cloud.PrimePath:
			data, _ := io.ReadAll(r.Body)
			var beat cloud.Beat
			json.Unmarshal(data, &beat)
			r.Body = io.NopCloser(strings.NewReader(string(data)))
			if beat.Term != 0 && !beat.Leaves {
				beats.Add(1)
			}
			if len(beat.Answers) != 0 {
				panic(http.ErrAbortHandler)
			}
		}
	})
	take := func() (cloud.Answer, error) {
		return b.commandWithin(t.Context(), cloud.Command{Act: "message take", Args: []string{"mail"}, By: "laptop", Kind: ledger.KindPerson}, 2*time.Minute)
	}
	var answer cloud.Answer
	done := make(chan error, 1)
	go func() {
		var err error
		answer, err = take()
		done <- err
	}()
	a.until("the prime gives the message out", func() bool { return !a.message("sto_1", first).Given.IsZero() })
	lead := func() string {
		return strings.Join(column(t, s.Owner, "SELECT until::text FROM cloud.primes WHERE host = 1"), "")
	}
	before, n := lead(), beats.Load()
	a.until("the machine still asks the server as the prime", func() bool { return beats.Load() >= n+2 })
	if now := lead(); now == "" || now == before {
		t.Errorf("the server did not renew the lead while the prime could not send what it gave out: until %q, and before until %q", now, before)
	}
	held.Store(false)
	given := a.events0()
	a.until("the server has what the prime gave out", func() bool { return a.at().Sent >= given[len(given)-1].Sequence })
	a.stop()
	b.serve()
	must(t, <-done)
	if said := string(answer.Out) + string(answer.Err); !strings.Contains(said, "message take was carried out: it is entry ") || !strings.Contains(said, "about sto_1") {
		t.Errorf("under the next prime it prints %q", said)
	}
	if m := b.message("sto_1", first); m.State != engine.MessageWaits {
		t.Errorf("the message that was given out is %+v", m)
	}
	if m := b.message("sto_1", second); !m.Given.IsZero() {
		t.Errorf("one command gave out another message too: %+v", m)
	}
	if answer, err := take(); err != nil || string(answer.Out) != "two" {
		t.Errorf("the next command prints %q %v", answer.Out, err)
	}
}

func TestACommandSaysWhetherTheServerOrThePrimeHasToBeUpdated(t *testing.T) {
	t.Parallel()
	_, a, b := notes(t)
	a.serve()
	a.says("this machine is prime under number")
	refused := func(want string) {
		t.Helper()
		_, err := b.commandWithin(t.Context(), newNote("one"), time.Hour)
		if errors.As(err, new(NotNow)) {
			t.Errorf("it is to be tried again: %v", err)
		}
		holds(t, err, want)
		holds(t, err, "was not carried out, and nothing was changed")
	}
	refused("the lead does not carry out commands of other machines: it needs a newer satelle")
	b.whenAsking(func(r *http.Request) {
		if r.URL.Path == cloud.CommandsPath {
			r.URL.Path = "/v1/not-there-yet"
		}
	})
	refused("does not pass on commands of other machines yet, and has to be updated")
	if made := a.titled("one"); len(made) != 0 {
		t.Errorf("a command that was refused raised %v", made)
	}
}

func TestThePrimeTakesACommandOnlyFromAPersonOrAnAgentSession(t *testing.T) {
	t.Parallel()
	w := newGoverned(t)
	for _, c := range []struct {
		command cloud.Command
		may     bool
		session string
	}{
		{cloud.Command{By: "laptop", Kind: ledger.KindPerson, Account: "bo", Session: "s-1"}, true, ""},
		{cloud.Command{By: "claude", Kind: ledger.KindAgent, Account: "bo", Session: "s-1"}, true, "s-1"},
		{cloud.Command{By: "claude", Kind: ledger.KindAgent, Account: "bo", Session: "../s 1"}, true, ""},
		{cloud.Command{By: "satelle", Kind: ledger.KindSatelle, Account: "bo"}, false, ""},
		{cloud.Command{By: "laptop", Account: "bo"}, false, ""},
		{cloud.Command{Kind: ledger.KindPerson, Account: "bo"}, false, ""},
		{cloud.Command{By: "laptop", Kind: ledger.KindPerson}, false, ""},
	} {
		c.command.ID = "cmd_1"
		by, err := w.CallerOf(Carried{Command: c.command})
		if may := err == nil; may != c.may {
			t.Errorf("%+v is taken: %v, %v", c.command, may, err)
		}
		if c.may && (by.Name != c.command.By || by.Kind != c.command.Kind || by.SignedIn != "bo" || by.Act != "cmd_1" || by.Session != c.session) {
			t.Errorf("%+v is taken as %+v", c.command, by)
		}
	}
}

func TestThePrimeTakesTheRolesOfACommandFromTheAccountAndNotFromTheUserName(t *testing.T) {
	t.Setenv("SATELLE_SESSION", "s")
	t.Setenv("CLAUDECODE", "1")
	w := newSmall(t)
	at := filepath.Join(w.Root, folder, "workflows")
	write(t, filepath.Join(at, "letters.toml"), strings.Replace(letters, "start = \"person\"\nmin = 1\n", "start = \"auto\"\nmin = 9\nby = [\"editor\"]\n", 1)+"[[route]]\nfrom = [\"draft\"]\nto = \"bag\"\n")
	write(t, filepath.Join(at, "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\ncarried = \"pass\"\n")
	write(t, filepath.Join(at, "rules.toml"), "[workflows]\ndefault = \"letters\"\n")
	w.config(`[roles]
reader = ["see", "change", "answer"]
editor = ["see", "change", "answer"]
writer = ["see", "change", "answer"]
keeper = ["ask", "follow", "see", "change", "answer", "manage"]
[people]
ann = ["reader", "editor", "keeper"]
bo = ["writer"]
cy = ["keeper"]
`)
	w.apply()
	hosts := []cloud.Host{{ID: 1, Principal: "bo"}, {ID: 2, Principal: "founder", Manages: true}, {ID: 3, Principal: "cy", Manages: true}}
	from := func(name, account string, host int64, head uint64) (Caller, error) {
		return w.CallerOf(Carried{cloud.Command{ID: "cmd_" + rand.Text(), By: name, Kind: ledger.KindPerson, Account: account, Host: host}, hosts, cloud.Head{Sequence: head}, ""})
	}
	acts := func(id, name, account string) map[string]error {
		t.Helper()
		by := func() engine.Actor {
			by, err := from(name, account, 1, 0)
			must(t, err)
			return by.Actor
		}
		for _, one := range []string{"moved", "judged", "queued"} {
			must(t, w.Book.Create(id+one, engine.Created{Title: "a letter", Repository: "child", Revision: engine.Revision{ID: "one", Change: "same"}}, ann))
		}
		must(t, w.Book.Move(id+"queued", "bag", "", "it is ready", ann))
		due, err := w.Book.Due()
		must(t, err)
		judged := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id+"judged" && a.Gate == "liked" })
		if judged < 0 {
			t.Fatalf("no gate waits: %+v", due)
		}
		must(t, w.Book.Do(due[judged], satelle, "host-1"))
		_, started := w.Start("post", by())
		return map[string]error{
			"the route": w.Book.Move(id+"moved", "burnt", "", "not needed", by()),
			"the gate":  w.Answer(id+"judged", "liked", true, "", by()),
			"the queue": started,
		}
	}
	for what, err := range acts("sto_a", "ann", "bo") {
		if err == nil {
			t.Errorf("%s is open to the user name of somebody with the role, whose account has not got it", what)
		}
	}
	for what, err := range acts("sto_b", "bo", "ann") {
		if err != nil {
			t.Errorf("%s is closed to an account with the role: %v", what, err)
		}
	}

	manages := func(name, account string, host int64) error {
		t.Helper()
		by, err := from(name, account, host, uint64(len((&member{trial: w}).events0())))
		must(t, err)
		w.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.May(by.Actor, engine.RightManage) })
		return err
	}
	must(t, manages("laptop", "founder", 2))
	must(t, manages("laptop", "cy", 3))
	if manages("founder", "bo", 1) == nil || manages("ann", "bo", 1) == nil {
		t.Error("a user name gives the right to manage")
	}
	if _, err := from("laptop", "founder", 2, 0); !errors.As(err, new(NotYet)) {
		t.Errorf("before the server has what was applied, whoever made the factory is judged: %v", err)
	}
	before := uint64(len((&member{trial: w}).events0()))
	w.edit(configFile, "cy = [\"keeper\"]\n", "")
	w.hand("Take cy out")
	w.apply()
	if _, err := from("laptop", "cy", 3, before); !errors.As(err, new(NotYet)) {
		t.Errorf("a right that the server gave before the apply still counts: %v", err)
	}
	if hosts[2].Manages = false; manages("laptop", "cy", 3) == nil {
		t.Error("somebody whom the apply took out manages the factory from another machine")
	}
}

func TestARefusalWhoseAnswerIsLostIsNotToldAsDone(t *testing.T) {
	t.Parallel()
	a := newSmall(t)
	a.apply()
	a.Carry = func(ctx context.Context, _ *Factory, c Carried) (cloud.Answer, error) {
		by, err := a.CallerOf(c)
		if err != nil {
			return cloud.Answer{}, err
		}
		a.UnknownKey(ctx, by, c.Act, engine.UnknownKey("unknown key colour"))
		code := 1
		return cloud.Answer{Exit: &code}, nil
	}
	c := Carried{Command: newNote("one")}
	c.ID, c.Account = "cmd_1", "ann"
	_, err := a.carryOnce(t.Context(), c)
	must(t, err)
	must(t, os.Remove(a.carriedFile(c.ID)))
	done, err := a.carryOnce(t.Context(), c)
	must(t, err)
	if done.Answer.Exit == nil || *done.Answer.Exit != 1 || !strings.Contains(string(done.Answer.Err), "story new was refused: it is entry ") {
		t.Errorf("it is told as %+v, with %q", done.Answer, done.Answer.Err)
	}
}

func TestAnAgentElsewhereActsAsTheOrchestratorOnlyWhileItsWorkIsOpen(t *testing.T) {
	t.Parallel()
	stage := t.TempDir()
	runsAs(t, "steers-apart", asAgent("touch "+stage+"/at\nwhile [ ! -e "+stage+"/open ]; do sleep 0.1; done\n"))
	t.Cleanup(func() { write(t, filepath.Join(stage, "open"), "") })
	s := newSite(t, cloudtest.Migrated(t))
	all := s.apart(map[string]string{
		configFile:             "name = \"trial\"\n[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n[machine]\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n",
		"workflows/small.toml": strings.Replace(works, "writes", "orchestrates = true\nwrites", 1), "skills/do.md": "Do it.\n", agentsFile: modelled("coder", "steers-apart", "one"),
		"workflows/rules.toml": strings.Replace(forgerRoles, ", \"wish\"", "", 1) + onlyRule,
	}, []string{"forger"}, nil)
	a, b, c := all[0], all[1], all[2]
	ran := a.carries(func() {})
	carry := a.Carry
	a.Carry = func(ctx context.Context, f *Factory, c Carried) (cloud.Answer, error) {
		answer, err := carry(ctx, f, c)
		if err != nil {
			return cloud.Answer{Refused: err.Error()}, nil
		}
		return answer, nil
	}
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	c.serve()
	must(t, a.Book.Create("sto_1", engine.Created{Title: "one"}, ann))
	a.until("the agent is at work elsewhere", func() bool { return exists(filepath.Join(stage, "at")) && a.lastOn("sto_1", "first") == "host 2" })
	asks := func(m *member, title, session string) error {
		command := newNote(title)
		command.By, command.Kind, command.Session = "coder", ledger.KindAgent, session
		_, err := m.ActElsewhere(t.Context(), "sto_1", command)
		return err
	}
	session := a.did("sto_1", engine.OpStarted)[0].Session
	must(t, asks(b, "by the agent", session))
	made := a.titled("by the agent")
	if len(made) != 1 {
		t.Fatalf("the prime has %v", made)
	}
	events, err := a.Log(made[0])
	must(t, err)
	if by := events[0]; by.ActorKind != ledger.KindAgent || by.Actor != "coder" {
		t.Errorf("the record names %+v", by)
	}
	const over = "that let it act as the orchestrator is over"
	holds(t, asks(b, "under another session", newUUID()), over)
	holds(t, asks(c, "from another machine", session), over)
	write(t, filepath.Join(stage, "open"), "")
	a.until("the work of the agent ends", func() bool { return a.ended("sto_1") })
	holds(t, asks(b, "too late", session), over)
	if n := ran.Load(); n != 1 {
		t.Errorf("%d acts were carried out", n)
	}
}
