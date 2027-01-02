package host

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const enough = testutil.Patience

func newNotes(t *testing.T) *trial {
	t.Helper()
	w := newLetters(t)
	at := filepath.Join(w.Root, folder, "workflows")
	write(t, filepath.Join(at, "note.toml"), "name = \"note\"\nstart = \"held\"\n[steps.held]\nqueue = \"shelf\"\npass = \"kept\"\n[steps.kept]\nend = true\n[queues.shelf]\nworkflow = \"small\"\nstart = \"person\"\nmin = 1\n")
	write(t, filepath.Join(at, "rules.toml"), "[workflows]\ndefault = \"letters\"\n[[workflows.rule]]\nworkflow = \"note\"\ncategory = \"note\"\n[requests]\nworkflow = \"note\"\n")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Notes")
	w.apply()
	return w
}

func notes(t *testing.T) (s *site, a, b *member) {
	t.Helper()
	s = memorySite(t)
	a, b = s.pairOf(newNotes(t))
	return s, a, b
}

func standing(t *testing.T) (s *site, a, b *member) {
	t.Helper()
	s, a, b = notes(t)
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("and this machine stands by")
	b.whenOrdering(a, func() {})
	return s, a, b
}

func (m *member) whenOrdering(prime *member, then func()) {
	asked := func(r *http.Request) {
		if r.URL.Path == cloud.OrdersPath {
			prime.share.hurry.Store(true)
			then()
		}
	}
	m.asked.Store(&asked)
}

func wordsIn(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "story.toml")
	write(t, file, text)
	return file
}

func noted(t *testing.T, title string) string {
	t.Helper()
	return wordsIn(t, "title = \""+title+"\"\ntext = \"a text\"\ncategory = \"note\"\nrepository = \"child\"\n")
}

func (m *member) runNew(item, file string) (string, error) {
	return m.fromScript(m.t.Context(), item, "story new", "", file, enough)
}

func (m *member) runRevise(item, id, file string) error {
	_, err := m.fromScript(m.t.Context(), item, "story revise", id, file, enough)
	return err
}

func byOthers(events []ledger.Event) []ledger.Event {
	return slices.DeleteFunc(events, func(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "trouble.") })
}

func byScripts(events []ledger.Event) (found []ledger.Event) {
	for _, e := range events {
		if strings.HasPrefix(e.Session, "run_") {
			found = append(found, e)
		}
	}
	return found
}

func TestAScriptOnAHostThatStandsByRaisesAndRevisesAStory(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		_, a, b := standing(t)
		one, two := noted(t, "one"), noted(t, "two")
		for name, m := range map[string]*member{"a host that stands by": b, "the prime": a} {
			id, err := m.runNew("sto_of_"+m.Root, one)
			must(t, err)
			it, err := a.item(id)
			if err != nil || !strings.HasPrefix(id, "sto_") || it.Title != "one" || it.Text != "a text" || it.Workflow != "note" || it.Repository != "child" {
				t.Fatalf("AC1: from %s the prime has %q %+v %v", name, id, it, err)
			}
			must(t, m.runRevise("sto_of_"+m.Root, id, two))
			if it, _ := a.item(id); it.Title != "two" {
				t.Errorf("AC1: from %s the story is revised to %q", name, it.Title)
			}
			const said = "title = \"three\"\ncategory = \"note\"\nrepository = \"child\"\nsource = \"slack\"\nsource_name = \"#shop\"\n"
			id, err = m.runNew("sto_of_"+m.Root, wordsIn(t, said))
			must(t, err)
			must(t, m.runRevise("sto_of_"+m.Root, id, two))
			if it, _ := a.item(id); it.Title != "two" || it.Origin != (engine.Origin{Source: "slack", Name: "#shop"}) {
				t.Errorf("from %s the revised story is %q and came from %+v", name, it.Title, it.Origin)
			}
			wish := Story{Text: "\nA lamp for " + name + "\nplease", Source: "mail", Link: "https://mail.example/" + url.PathEscape(name)}
			id, err = m.requestFromScript(t.Context(), "sto_of_"+m.Root, wish, nil, false, enough)
			must(t, err)
			if it, err := a.item(id); err != nil || it.Workflow != "note" || it.Text != wish.Text || it.Title != "A lamp for "+name {
				t.Errorf("from %s the request is %+v %v", name, it, err)
			}
			wish.Text = "the same again"
			if again, err := m.requestFromScript(t.Context(), "sto_later", wish, nil, false, enough); err != nil || again != id {
				t.Errorf("from %s the same link gives %q %v, and not %s", name, again, err, id)
			}
		}
	})
}

func TestAnAgentOnAMachineThatStandsByRaisesOneActionHoweverOftenItAsks(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const secret = "the-word-of-the-agent"
		conceal(secret)
		s := memorySite(t)
		fl := s.fleet(2, "", agentsAt(), nil)
		a, b := fl.hosts[0], fl.hosts[1]
		fl.able("coder")
		id := "sto_" + newUUID()
		defer a.paused(id)()
		a.raise(id)
		a.until("an agent works on it", func() bool { return len(began(id)) != 0 })
		b.whenOrdering(a, func() {})
		said := cloud.Raise{Kind: engine.KindLimit, Wrong: "No quill\n" + secret, Mends: "a quill", Agent: "coder", Session: "one"}
		raises := func(r cloud.Raise) (string, error) { return b.raiseFromAgent(t.Context(), id, r, enough) }
		first, err := raises(said)
		must(t, err)
		again, err := raises(said)
		must(t, err)
		open := a.openTroubles()
		i := slices.IndexFunc(open, func(o engine.Trouble) bool { return strconv.FormatUint(o.ID, 10) == first })
		if i < 0 || again != first || len(open[i].Raised) != 1 || open[i].Raised[0].By != "coder" || open[i].Raised[0].Item != id || open[i].Raised[0].Step != "first" {
			t.Errorf("the prime has %+v for %s and then %s", open, first, again)
		}
		said.Kind = "wish"
		_, err = raises(said)
		holds(t, err, `"wish" is neither`)
		said.Kind, said.Agent = engine.KindLimit, "clerk"
		_, err = raises(said)
		holds(t, err, "agent clerk does no work on "+id)
		made := byScripts(a.events0())
		if len(made) != 1 || made[0].Actor != "coder" || made[0].Operation != engine.OpTroubleRaised || strings.Contains(made[0].Evidence, secret) {
			t.Errorf("the ledger holds %+v", made)
		}
	})
}

func TestAReviewerOnAMachineThatStandsByWritesOneEntryHoweverOftenItAsks(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const secret = "the-word-of-the-reviewer"
		conceal(secret)
		s := memorySite(t)
		flows := agents("[gates.liked]\nreview = \"do\"\nagents = [\"coder\"]\nsatelle = true\n")
		flows["small.toml"] = strings.Replace(askedFlow, "asked", "liked", 1)
		fl := s.fleet(2, "", flows, map[string]string{"small": "true\n"})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.able("coder")
		one, two := "sto_"+newUUID(), "sto_"+newUUID()
		goOn := []func(){a.paused(one), a.paused(two)}
		for _, id := range []string{one, two} {
			a.raise(id)
			a.atWork(id)
		}
		it, err := a.item(two)
		must(t, err)
		var review engine.Attempt
		for _, open := range it.Open {
			review = open
		}
		if review.Kind != engine.KindCold || review.Worker != b.me() || review.Session == "" {
			t.Fatalf("the machine that stands by does not review it: %+v", it.Open)
		}
		b.whenOrdering(a, func() {})
		said := cloud.Finding{Kind: engine.FindingFound, Text: "no test for " + secret, Agent: "coder", Session: review.Session}
		writes := func(n cloud.Finding) (string, error) { return b.findingFromAgent(t.Context(), two, n, enough) }
		first, err := writes(said)
		must(t, err)
		again, err := writes(said)
		must(t, err)
		unchecked := said
		unchecked.Kind = engine.FindingUnchecked
		second, err := writes(unchecked)
		must(t, err)
		other := said
		other.Session = "another"
		_, err = writes(other)
		holds(t, err, "session another of agent coder does not judge "+two)
		made := byScripts(a.events0())
		if len(made) != 2 || again != first || strconv.FormatUint(made[0].Sequence, 10) != first || strconv.FormatUint(made[1].Sequence, 10) != second {
			t.Fatalf("for %s, %s and %s the ledger holds %+v", first, again, second, made)
		}
		for _, e := range made {
			if e.Operation != engine.OpFinding || e.Subject != two || e.Actor != "coder" || strings.Contains(e.Evidence, secret) || !strings.Contains(e.Evidence, "no test for "+hidden) || !strings.Contains(e.Evidence, `"liked"`) {
				t.Errorf("the ledger holds %+v", e)
			}
		}
		if open := a.openTroubles(); len(open) != 0 {
			t.Errorf("the entries opened %+v", open)
		}
		for _, let := range goOn {
			let()
		}
		a.once(two)
		said.Text = "one more"
		_, err = writes(said)
		holds(t, err, two+" ended at last")
	})
}

func agentsAt() map[string]string {
	return map[string]string{"small.toml": works, "../skills/do.md": "Do it.\n", "../" + agentsFile: coder}
}

func TestOnlyThePrimeWritesWhatAScriptElsewhereAsks(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s, a, b := standing(t)
		id, err := b.runNew("sto_caller", noted(t, "one"))
		must(t, err)
		must(t, b.runRevise("sto_caller", id, noted(t, "two")))
		b.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
		events := b.events0()
		must(t, ledger.Verify(events))
		made := byScripts(events)
		if len(made) != 2 || made[0].Operation != engine.OpCreated || made[1].Operation != engine.OpReworded || made[0].Subject != id || made[1].Subject != id || made[0].Actor != "satelle" {
			t.Errorf("AC2: the acts are recorded as %+v", made)
		}
		if wrote := s.memory.Wrote(`"run_`); !slices.Equal(wrote, []int64{1}) {
			t.Errorf("AC2: hosts %v wrote them", wrote)
		}
		for _, m := range []*member{a, b} {
			if files, _ := filepath.Glob(m.runtime(asideFile + "*")); len(files) != 0 {
				t.Errorf("AC2: events were set aside in %v", files)
			}
		}
	})
}

func TestARefusalOfThePrimeReachesTheScriptWithItsReason(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		_, a, b := standing(t)
		for _, id := range []string{"sto_asked", "sto_aside", "sto_ended"} {
			a.raise(id)
			a.asks(id)
		}
		must(t, a.Book.Move("sto_aside", "aside", "", "stop", ann))
		editor := ann
		editor.Roles = []string{"editor"}
		must(t, a.Book.Move("sto_ended", "burnt", "", "stop", editor))
		refused := func(act, id, text, want string) {
			t.Helper()
			file, n := wordsIn(t, text), len(byScripts(a.events0()))
			_, there := b.fromScript(t.Context(), "sto_caller", act, id, file, enough)
			_, here := a.fromScript(t.Context(), "sto_caller", act, id, file, enough)
			var refusal engine.Refusal
			if !errors.As(there, &refusal) || !strings.Contains(there.Error(), want) || here == nil || there.Error() != here.Error() {
				t.Errorf("AC3: %s %s says %v on a host that stands by and %v on the prime, and not %q", act, id, there, here, want)
			}
			if now := len(byScripts(a.events0())); now != n {
				t.Errorf("AC3: %s %s was refused and made %d events", act, id, now-n)
			}
		}
		const same = "title = \"sto_asked\"\nrepository = \"child\"\n"
		refused("story new", "", "text = \"no title\"\n", "title is missing")
		refused("story new", "", "title = \"far\"\nrepository = \"moon\"\n", `repository "moon" is not in satelle.toml`)
		refused("story revise", "sto_aside", "text = \"no title\"\n", "title is missing")
		refused("story revise", "sto_aside", "title = \"far\"\nrepository = \"moon\"\n", `repository "moon" is not in satelle.toml`)
		refused("story revise", "sto_none", same, "there is no item sto_none")
		refused("story revise", "", same, "there is no item")
		refused("story revise", "sto_ended", same, "sto_ended ended at burnt")
		refused("story revise", "sto_asked", same, "sto_asked cannot be revised while gate liked is under way")
		refused("story revise", "sto_aside", "title = \"moved\"\nrepository = \"factory\"\n", "only a story that has not left step draft is given another")
		must(t, a.Book.Move("sto_asked", "aside", "", "stop", ann))
		if err := b.runRevise("sto_caller", "sto_asked", wordsIn(t, same)); err != nil || len(byScripts(a.events0())) != 1 {
			t.Errorf("AC3: once the cause is gone the same order is refused: %v", err)
		}

		a.edit("workflows/rules.toml", "[workflows]", "[waiting]\nmin = 1\nmax = 1\nlast = \"2d\"\nwindow = \"1d\"\n[workflows]")
		git(t, a.Root, "commit", "--quiet", "-am", "Limit the backlog")
		a.apply()
		id, err := b.runNew("sto_caller", noted(t, "one"))
		must(t, err)
		refused("story new", "", "title = \"two\"\n", "no new story is taken: ")
		_, err = a.Start("shelf", ann)
		must(t, err)
		a.until("the story that waits has ended", func() bool { return a.ended(id) })
		_, err = b.runNew("sto_caller", wordsIn(t, "title = \"two\"\n"))
		must(t, err)
	})
}

func TestThePrimeVeilsWhatAnOrderHolds(t *testing.T) {
	t.Parallel()
	const value = "the-word-of-the-order"
	conceal(value)
	w := newNotes(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Category: "note", Repository: "child"}, ann))
	story := &cloud.Story{Title: "Dear " + value, Text: value, Category: "note", Tags: []string{"for:" + value}, Repository: "child"}
	answers, err := w.orders(t.Context(), nil, []cloud.Order{{ID: "run_far", What: cloud.ActNew, Story: &cloud.Story{Title: "far", Repository: value}}})
	must(t, err)
	if len(answers) != 1 || strings.Contains(answers[0].Refused, value) || !strings.Contains(answers[0].Refused, hidden) {
		t.Errorf("AC3: the answer is %+v", answers)
	}
	for _, o := range []cloud.Order{{ID: "run_new", What: cloud.ActNew, Story: story}, {ID: "run_change", What: cloud.ActChange, About: "sto_1", Story: story}} {
		_, _, err := w.do(t.Context(), o)
		must(t, err)
	}
	events, err := w.store.Read(0)
	must(t, err)
	made := byScripts(events)
	for _, e := range made {
		if strings.Contains(e.Evidence, value) || !strings.Contains(e.Evidence, "Dear "+hidden) {
			t.Errorf("AC3: the ledger holds %s", e.Evidence)
		}
	}
	if len(made) != 2 {
		t.Errorf("AC3: %d events were made", len(made))
	}
}

func TestAnOrderWhoseAnswerWasLostIsDoneOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		_, a, b := standing(t)
		a.raise("sto_caller")
		a.asks("sto_caller")
		asks := func(m *member, act, id, file string) (string, error) {
			return m.fromScript(t.Context(), "sto_caller", act, id, file, testutil.Patience)
		}
		losing := func(act, id, file string) {
			t.Helper()
			n, end := len(byScripts(a.events0())), time.Now().Add(testutil.Patience)
			done := func() bool { return len(byScripts(a.events0())) == n+1 }
			b.whenOrdering(a, func() { b.cut.Store(true) })
			lost := false
			for limit := 3 * time.Second; !done(); limit = min(2*limit, enough) {
				left := time.Until(end)
				if left <= 0 {
					t.Fatalf("it never came to this: the prime has done it\n%s", a.said.String())
				}
				b.cut.Store(false)
				_, err := b.fromScript(t.Context(), "sto_caller", act, id, file, min(limit, left))
				var later NotNow
				if !errors.As(err, &later) && (err != nil || !lost) {
					t.Fatalf("AC4: %s with a lost answer: %v", act, err)
				}
				lost = lost || b.cut.Load()
				for lapsed := time.Now().Add(2 * cloud.LeaseLife); b.cut.Load() && !done() && time.Now().Before(lapsed); {
					time.Sleep(20 * time.Millisecond)
				}
			}
			b.whenOrdering(a, func() {})
			b.cut.Store(false)
		}
		one, two := noted(t, "one"), noted(t, "two")
		losing("story new", "", one)
		id := byScripts(a.events0())[0].Subject
		again := func(m *member, when string) {
			t.Helper()
			got, err := asks(m, "story new", "", one)
			if err != nil || got != id {
				t.Errorf("AC4: %s it is %q %v, and not %s", when, got, err, id)
			}
		}
		revises := func(m *member) {
			t.Helper()
			_, err := asks(m, "story revise", id, two)
			must(t, err)
		}
		again(b, "when the script runs again")
		again(b, "when the answer was given and lost")
		losing("story revise", id, two)
		must(t, a.Book.Reword(id, engine.Created{Title: "of a person", Category: "note", Repository: "child"}, ann))
		revises(b)
		again(a, "on the prime")
		revises(a)
		must(t, a.Book.Move("sto_caller", "aside", "", "it could not be done", ann))
		must(t, a.Book.Move("sto_caller", "draft", "", "again", ann))
		again(b, "after the item was resumed")
		_, err := a.Start("shelf", ann)
		must(t, err)
		a.until("the story ends", func() bool { return a.ended(id) })
		revises(b)
		b.until("all of it is on the other host", func() bool { return slices.Equal(a.events0(), b.events0()) })
		a.stop()
		b.says("this machine is prime under number")
		again(b, "under the next prime")
		revises(b)
		made := byScripts(b.events0())
		if len(made) != 2 || made[0].Operation != engine.OpCreated || made[1].Operation != engine.OpReworded {
			t.Errorf("AC4: the acts are recorded as %+v", made)
		}
		if it, _ := b.item(id); it.Title != "of a person" {
			t.Errorf("AC4: the words of the person became %q", it.Title)
		}
	})
}

func TestAScriptWaitsForAPrimeUpToALimit(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		_, a, b := notes(t)
		file := noted(t, "one")
		var asked atomic.Int32
		b.whenOrdering(a, func() { asked.Add(1) })
		ctx, leave := context.WithCancel(t.Context())
		defer leave()
		waits := make(chan error, 1)
		go func() {
			_, err := b.fromScript(ctx, "sto_caller", "story new", "", file, enough)
			waits <- err
		}()
		b.until("it asks again or ends", func() bool { return asked.Load() >= 2 || len(waits) == 1 })
		leave()
		if err := <-waits; !errors.Is(err, context.Canceled) {
			t.Fatalf("AC5: it asked %d times and did not wait: %v", asked.Load(), err)
		}
		short := func(want string) {
			t.Helper()
			for limit := 2 * time.Second; ; limit *= 2 {
				_, err := b.fromScript(t.Context(), "sto_caller", "story new", "", file, limit)
				var later NotNow
				if !errors.As(err, &later) {
					t.Fatalf("AC5: %v", err)
				}
				if limit < 20*time.Second && !strings.Contains(err.Error(), want) {
					t.Logf("within %s: %v", limit, err)
					continue
				}
				holds(t, err, want)
				return
			}
		}
		short("no machine is prime now")
		b.cut.Store(true)
		short("502 Bad Gateway")
		b.cut.Store(false)
		done := make(chan error, 1)
		var id string
		go func() {
			var err error
			id, err = b.runNew("sto_caller", file)
			done <- err
		}()
		time.Sleep(2 * time.Second)
		a.serve()
		must(t, <-done)
		if _, err := a.item(id); err != nil {
			t.Errorf("AC5: when a prime came: %v", err)
		}
	})
}

func TestAScriptOnAHostWithoutTheAppliedCommitFetchesItOrIsTriedAgain(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		_, a, b := standing(t)
		origin := git(t, b.Root, "remote", "get-url", "origin")
		git(t, b.Root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
		applies := func(files, size int) (now string) {
			t.Helper()
			large := make([]byte, size)
			for i := range files {
				rand.Read(large)
				write(t, filepath.Join(a.Root, folder, "more", strconv.Itoa(i)), string(large))
			}
			git(t, a.Root, "add", "--all")
			git(t, a.Root, "commit", "--quiet", "-m", "More")
			a.apply()
			now, err := a.source()
			must(t, err)
			b.until("the other host knows what is applied", func() bool { source, _ := b.source(); return source == now })
			return now
		}
		applies(1, 5)
		file := noted(t, "one")
		_, err := b.runNew("sto_caller", file)
		var later NotNow
		if !errors.As(err, &later) {
			t.Errorf("AC5: without the applied commit it ends with %v", err)
		}
		reads := 0
		err = b.afterSupply(t.Context(), func() error {
			_, err := b.Config(t.Context())
			if reads++; reads == 1 {
				if err == nil {
					t.Error("AC5: the applied commit was there before it was fetched")
				}
				git(t, b.Root, "remote", "set-url", "origin", origin)
				git(t, b.Root, "fetch", "--quiet", "origin")
			}
			return err
		})
		if err != nil {
			t.Errorf("AC5: when the commit arrives just after it was missed, it ends with %v", err)
		}
		if _, err := b.runNew("sto_caller", file); err != nil {
			t.Errorf("AC1: once the commit can be fetched it ends with %v", err)
		}
		git(t, b.Root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
		now := applies(40, 200_000)
		git(t, b.Root, "remote", "set-url", "origin", origin)
		fetched := make(chan error, 1)
		go func() { fetched <- b.hold(t.Context(), now) }()
		b.until("another fetch brings the commit", func() bool { return b.tree().commit(t.Context(), now) != "" })
		_, err = b.runNew("sto_caller", noted(t, "two"))
		must(t, <-fetched)
		if err != nil {
			t.Errorf("AC1: while another fetch brings the commit it ends with %v", err)
		}
		reads = 0
		err = b.afterSupply(t.Context(), func() error {
			if reads++; reads == 1 {
				return errors.New("the commit was not there yet")
			}
			return nil
		})
		if err != nil {
			t.Errorf("when serve fetches the commit just after it was missed it ends with %v", err)
		}
	})
}

func TestThePrimeRefusesAnOrderThatAScriptMayNotGive(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		_, a, b := standing(t)
		a.raise("sto_1")
		a.asks("sto_1")
		n := len(byOthers(a.events0()))
		j, err := b.joined()
		must(t, err)
		for _, what := range []string{cloud.ActMove, cloud.ActAnswer, cloud.ActStart, "apply", ""} {
			var got cloud.Answer
			b.until("the prime answers "+what, func() bool {
				got, err = b.order(t.Context(), j, cloud.Order{ID: "run_" + what, What: what, About: "sto_1", Story: &cloud.Story{Title: "one"}})
				if unanswered(answered(t.Context(), err)) {
					return false
				}
				must(t, err)
				return got.Refused != "" || got.Story != ""
			})
			if got.Story != "" || !strings.Contains(got.Refused, "a script may not order") {
				t.Errorf("AC6: %q is answered with %+v", what, got)
			}
		}
		if now := len(byOthers(a.events0())); now != n {
			t.Errorf("AC6: orders that are refused made %d events", now-n)
		}
	})
}

func TestAnOrderFromAMachineOfAContributorChangesOnlyTheirStories(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s, a, b := standing(t)
		created := engine.Created{Title: "one", Repository: "child", Category: "note"}
		must(t, a.Book.Create("sto_ann", created, ann))
		must(t, a.Book.Create("sto_cy", created, engine.Actor{Name: "cy", Kind: ledger.KindPerson}))
		does := func(duty string) {
			t.Helper()
			s.memory.Does(2, duty)
			b.until("the machine knows that it does "+duty, func() bool { return thisOf(b.role.known()).Does == duty })
		}
		refused := func(err error, want string) {
			t.Helper()
			var refusal engine.Refusal
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), want) {
				t.Errorf("the order is answered with %v, and not %q", err, want)
			}
		}
		does(staff.Own)
		refused(b.runRevise("sto_caller", "sto_cy", noted(t, "two")), "the machine that asks changes only stories that ann contributes to, and sto_cy is none")
		must(t, b.runRevise("sto_caller", "sto_ann", noted(t, "two")))
		if _, err := b.runNew("sto_caller", noted(t, "three")); err != nil {
			t.Errorf("a machine that does own raises no story: %v", err)
		}
		if it, err := a.item("sto_cy"); err != nil || it.Title != "one" {
			t.Errorf("a refused order changed the story: %+v %v", it, err)
		}
		does(staff.Work)
		must(t, b.runRevise("sto_caller", "sto_cy", noted(t, "two")))
		does(staff.Watch)
		if _, err := b.runNew("sto_caller", noted(t, "four")); err == nil {
			t.Error("a machine that only watches raises a story")
		}
		refused(mayOrder([]cloud.Host{{ID: 2, Principal: "ann", Does: staff.Watch}}, 2, "story new", nil, nil), "the machine that asks changes nothing: it does watch")
		hosts := []cloud.Host{{ID: 2, Principal: "ann", Does: staff.Own}, {ID: 3, Principal: "ann", Does: staff.Watch}, {ID: 4, Principal: "ann", Does: staff.Work}}
		const others, none = "the machine that asks changes only stories that ann contributes to, and sto_cy is none", "is not given from there: only story new, request and what changes nothing but stories that ann contributes to"
		for _, c := range []struct {
			act   string
			items []string
			want  string
		}{
			{"story new", nil, ""}, {"request", nil, ""}, {"hold", []string{"sto_ann"}, ""}, {"story tag", []string{"sto_ann", "sto_ann"}, ""},
			{"hold", []string{"sto_cy"}, others}, {"story tag", []string{"sto_ann", "sto_cy"}, others},
			{"setting", nil, none}, {"order", nil, none}, {"start", nil, none}, {"begin", nil, none},
		} {
			if err := mayOrder(hosts, 2, c.act, c.items, a.contributes); c.want != "" {
				refused(err, c.want)
			} else if err != nil {
				t.Errorf("%s %v from a machine that does own: %v", c.act, c.items, err)
			}
			refused(mayOrder(hosts, 3, c.act, c.items, a.contributes), "the machine that asks changes nothing: it does watch")
			must(t, mayOrder(hosts, 4, c.act, c.items, a.contributes))
		}
	})
}

func TestAnOrderOfAMachineThatLeftTheListIsCarriedOut(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s, a, b := standing(t)
		s.onlyWorks(a, 2, "attic")
		b.stop()
		s.silent(11*time.Minute, 2)
		a.until("the machine has left the list", func() bool { return !a.listsMachine(2) })
		id, err := b.runNew("sto_caller", noted(t, "one"))
		must(t, err)
		if it, err := a.item(id); err != nil || it.Title != "one" {
			t.Errorf("the order of a machine that left raised %+v %v", it, err)
		}
		if a.listsMachine(2) {
			t.Error("the order brought the machine back into the list")
		}
	})
}

func TestAnOrderFromAMachineWithoutManageStartsNoChangeOfTheProcess(t *testing.T) {
	t.Parallel()
	w := newGoverned(t, "orchestrator = true\n")
	must(t, w.Book.Create("sto_rule", engine.Created{Title: "a rule", Category: "rules"}, ann))
	must(t, w.Book.Create("sto_plain", engine.Created{Title: "a pen"}, ann))
	hosts := []cloud.Host{{ID: 1, Principal: "ann", Does: staff.Lead, Manages: true}, {ID: 2, Principal: "bo", Does: staff.Work}, {ID: 3, Principal: "ann", Does: staff.Own}}
	rule, plain := &cloud.Story{Title: "another rule", Category: "rules"}, &cloud.Story{Title: "another pen"}
	for _, c := range []struct {
		order cloud.Order
		want  string
	}{
		{cloud.Order{ID: "run_new", Host: 2, What: cloud.ActNew, Story: rule}, "and bo is not one of them: ask for the change with satelle request --process"},
		{cloud.Order{ID: "run_change", Host: 2, What: cloud.ActChange, About: "sto_rule", Story: rule}, "are for those with the right manage"},
		{cloud.Order{ID: "run_own", Host: 3, What: cloud.ActChange, About: "sto_rule", Story: rule}, "are for those with the right manage"},
		{cloud.Order{ID: "run_ask", Host: 2, What: cloud.ActRequest, Process: true, Story: &cloud.Story{Text: "one gate less"}}, ""},
		{cloud.Order{ID: "run_plain", Host: 2, What: cloud.ActNew, Story: plain}, ""},
		{cloud.Order{ID: "run_reword", Host: 2, What: cloud.ActChange, About: "sto_plain", Story: plain}, ""},
		{cloud.Order{ID: "run_keeper", Host: 1, What: cloud.ActNew, Story: rule}, ""},
	} {
		answers, err := w.orders(t.Context(), hosts, []cloud.Order{c.order})
		must(t, err)
		_, _, done, err := w.Book.Made(c.order.ID)
		must(t, err)
		if done != (c.want == "") {
			t.Errorf("%s is carried out: %t, and it is answered with %+v", c.order.ID, done, answers)
		}
		if c.want != "" && (len(answers) != 1 || !strings.Contains(answers[0].Refused, c.want)) {
			t.Errorf("%s is answered with %+v, and not %q", c.order.ID, answers, c.want)
		}
	}
	if it, err := w.item("sto_rule"); err != nil || it.Title != "a rule" {
		t.Errorf("a refused order changed the story: %+v %v", it, err)
	}
}
