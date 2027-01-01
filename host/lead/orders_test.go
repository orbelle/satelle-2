package lead_test

import (
	"context"
	"crypto/rand"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func notes(t *testing.T) (s *hosttest.Site, a, b *hosttest.Member) {
	t.Helper()
	s = hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b = s.PairOf(hosttest.NewNotes(t))
	return s, a, b
}

func standing(t *testing.T) (s *hosttest.Site, a, b *hosttest.Member) {
	t.Helper()
	s, a, b = notes(t)
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	b.WhenOrdering(a, func() {})
	return s, a, b
}

func wordsIn(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "story.toml")
	hosttest.Write(t, file, text)
	return file
}

func noted(t *testing.T, title string) string {
	t.Helper()
	return wordsIn(t, "title = \""+title+"\"\ntext = \"a text\"\ncategory = \"note\"\nrepository = \"child\"\n")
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
	testutil.Beside(t)
	_, a, b := standing(t)
	one, two := noted(t, "one"), noted(t, "two")
	for name, m := range map[string]*hosttest.Member{"a host that stands by": b, "the prime": a} {
		id, err := m.RunNew("sto_of_"+m.Root, one)
		hosttest.Must(t, err)
		it, err := a.Item(id)
		if err != nil || !strings.HasPrefix(id, "sto_") || it.Title != "one" || it.Text != "a text" || it.Workflow != "note" || it.Repository != "child" {
			t.Fatalf("AC1: from %s the prime has %q %+v %v", name, id, it, err)
		}
		hosttest.Must(t, m.RunRevise("sto_of_"+m.Root, id, two))
		if it, _ := a.Item(id); it.Title != "two" {
			t.Errorf("AC1: from %s the story is revised to %q", name, it.Title)
		}
		const said = "title = \"three\"\ncategory = \"note\"\nrepository = \"child\"\nsource = \"slack\"\nsource_name = \"#shop\"\n"
		id, err = m.RunNew("sto_of_"+m.Root, wordsIn(t, said))
		hosttest.Must(t, err)
		hosttest.Must(t, m.RunRevise("sto_of_"+m.Root, id, two))
		if it, _ := a.Item(id); it.Title != "two" || it.Origin != (engine.Origin{Source: "slack", Name: "#shop"}) {
			t.Errorf("from %s the revised story is %q and came from %+v", name, it.Title, it.Origin)
		}
		wish := factory.Story{Text: "\nA lamp for " + name + "\nplease", Source: "mail", Link: "https://mail.example/" + url.PathEscape(name)}
		id, err = m.RequestWithin(t.Context(), "sto_of_"+m.Root, wish, nil, false, hosttest.Enough)
		hosttest.Must(t, err)
		if it, err := a.Item(id); err != nil || it.Workflow != "note" || it.Text != wish.Text || it.Title != "A lamp for "+name {
			t.Errorf("from %s the request is %+v %v", name, it, err)
		}
		wish.Text = "the same again"
		if again, err := m.RequestWithin(t.Context(), "sto_later", wish, nil, false, hosttest.Enough); err != nil || again != id {
			t.Errorf("from %s the same link gives %q %v, and not %s", name, again, err, id)
		}
	}
}

func TestAnAgentOnAMachineThatStandsByRaisesOneActionHoweverOftenItAsks(t *testing.T) {
	testutil.Beside(t)
	const secret = "the-word-of-the-agent"
	factory.Conceal(secret)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", agentsAt(), nil)
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Able("coder")
	id := "sto_" + factory.NewUUID()
	defer a.Paused(id)()
	a.RaiseAt(id)
	a.Until("an agent works on it", func() bool { return len(hosttest.Began(id)) != 0 })
	b.WhenOrdering(a, func() {})
	said := cloud.Raise{Kind: engine.KindLimit, Wrong: "No quill\n" + secret, Mends: "a quill", Agent: "coder", Session: "one"}
	raises := func(r cloud.Raise) (string, error) { return b.RaiseWithin(t.Context(), id, r, hosttest.Enough) }
	first, err := raises(said)
	hosttest.Must(t, err)
	again, err := raises(said)
	hosttest.Must(t, err)
	open := a.OpenTroubles()
	i := slices.IndexFunc(open, func(o engine.Trouble) bool { return strconv.FormatUint(o.ID, 10) == first })
	if i < 0 || again != first || len(open[i].Raised) != 1 || open[i].Raised[0].By != "coder" || open[i].Raised[0].Item != id || open[i].Raised[0].Step != "first" {
		t.Errorf("the prime has %+v for %s and then %s", open, first, again)
	}
	said.Kind = "wish"
	_, err = raises(said)
	hosttest.Holds(t, err, `"wish" is neither`)
	said.Kind, said.Agent = engine.KindLimit, "clerk"
	_, err = raises(said)
	hosttest.Holds(t, err, "agent clerk does no work on "+id)
	made := byScripts(a.Events0())
	if len(made) != 1 || made[0].Actor != "coder" || made[0].Operation != engine.OpTroubleRaised || strings.Contains(made[0].Evidence, secret) {
		t.Errorf("the ledger holds %+v", made)
	}
}

func TestAReviewerOnAMachineThatStandsByWritesOneEntryHoweverOftenItAsks(t *testing.T) {
	testutil.Beside(t)
	const secret = "the-word-of-the-reviewer"
	factory.Conceal(secret)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	flows := hosttest.Agents("[gates.liked]\nreview = \"do\"\nagents = [\"coder\"]\nsatelle = true\n")
	flows["small.toml"] = strings.Replace(hosttest.AskedFlow, "asked", "liked", 1)
	fl := s.Fleet(2, "", flows, map[string]string{"small": "true\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Able("coder")
	one, two := "sto_"+factory.NewUUID(), "sto_"+factory.NewUUID()
	goOn := []func(){a.Paused(one), a.Paused(two)}
	for _, id := range []string{one, two} {
		a.RaiseAt(id)
		a.AtWork(id)
	}
	it, err := a.Item(two)
	hosttest.Must(t, err)
	var review engine.Attempt
	for _, open := range it.Open {
		review = open
	}
	if review.Kind != engine.KindCold || review.Worker != b.Me() || review.Session == "" {
		t.Fatalf("the machine that stands by does not review it: %+v", it.Open)
	}
	b.WhenOrdering(a, func() {})
	said := cloud.Finding{Kind: engine.FindingFound, Text: "no test for " + secret, Agent: "coder", Session: review.Session}
	writes := func(n cloud.Finding) (string, error) { return b.FindingWithin(t.Context(), two, n, hosttest.Enough) }
	first, err := writes(said)
	hosttest.Must(t, err)
	again, err := writes(said)
	hosttest.Must(t, err)
	unchecked := said
	unchecked.Kind = engine.FindingUnchecked
	second, err := writes(unchecked)
	hosttest.Must(t, err)
	other := said
	other.Session = "another"
	_, err = writes(other)
	hosttest.Holds(t, err, "session another of agent coder does not judge "+two)
	made := byScripts(a.Events0())
	if len(made) != 2 || again != first || strconv.FormatUint(made[0].Sequence, 10) != first || strconv.FormatUint(made[1].Sequence, 10) != second {
		t.Fatalf("for %s, %s and %s the ledger holds %+v", first, again, second, made)
	}
	for _, e := range made {
		if e.Operation != engine.OpFinding || e.Subject != two || e.Actor != "coder" || strings.Contains(e.Evidence, secret) || !strings.Contains(e.Evidence, "no test for "+factory.Hidden) || !strings.Contains(e.Evidence, `"liked"`) {
			t.Errorf("the ledger holds %+v", e)
		}
	}
	if open := a.OpenTroubles(); len(open) != 0 {
		t.Errorf("the entries opened %+v", open)
	}
	for _, let := range goOn {
		let()
	}
	a.Once(two)
	said.Text = "one more"
	_, err = writes(said)
	hosttest.Holds(t, err, two+" ended at last")
}

func agentsAt() map[string]string {
	return map[string]string{"small.toml": hosttest.Works, "../skills/do.md": "Do it.\n", "../" + factory.AgentsFile: hosttest.Coder}
}

func TestOnlyThePrimeWritesWhatAScriptElsewhereAsks(t *testing.T) {
	testutil.Beside(t)
	s, a, b := standing(t)
	id, err := b.RunNew("sto_caller", noted(t, "one"))
	hosttest.Must(t, err)
	hosttest.Must(t, b.RunRevise("sto_caller", id, noted(t, "two")))
	b.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
	events := b.Events0()
	hosttest.Must(t, ledger.Verify(events))
	made := byScripts(events)
	if len(made) != 2 || made[0].Operation != engine.OpCreated || made[1].Operation != engine.OpReworded || made[0].Subject != id || made[1].Subject != id || made[0].Actor != "satelle" {
		t.Errorf("AC2: the acts are recorded as %+v", made)
	}
	if wrote := hosttest.Column(t, s.Owner, "SELECT DISTINCT host::text FROM cloud.events WHERE event LIKE '%\"run\\_%'"); !slices.Equal(wrote, []string{"1"}) {
		t.Errorf("AC2: hosts %v wrote them", wrote)
	}
	for _, m := range []*hosttest.Member{a, b} {
		if files, _ := filepath.Glob(m.Runtime(factory.AsideFile + "*")); len(files) != 0 {
			t.Errorf("AC2: events were set aside in %v", files)
		}
	}
}

func TestARefusalOfThePrimeReachesTheScriptWithItsReason(t *testing.T) {
	testutil.Beside(t)
	_, a, b := standing(t)
	for _, id := range []string{"sto_asked", "sto_aside", "sto_ended"} {
		a.RaiseAt(id)
		a.Asks(id)
	}
	hosttest.Must(t, a.Book.Move("sto_aside", "aside", "", "stop", hosttest.Ann))
	editor := hosttest.Ann
	editor.Roles = []string{"editor"}
	hosttest.Must(t, a.Book.Move("sto_ended", "burnt", "", "stop", editor))
	refused := func(act, id, text, want string) {
		t.Helper()
		file, n := wordsIn(t, text), len(byScripts(a.Events0()))
		_, there := b.FromScriptWithin(t.Context(), "sto_caller", act, id, file, hosttest.Enough)
		_, here := a.FromScriptWithin(t.Context(), "sto_caller", act, id, file, hosttest.Enough)
		var refusal engine.Refusal
		if !errors.As(there, &refusal) || !strings.Contains(there.Error(), want) || here == nil || there.Error() != here.Error() {
			t.Errorf("AC3: %s %s says %v on a host that stands by and %v on the prime, and not %q", act, id, there, here, want)
		}
		if now := len(byScripts(a.Events0())); now != n {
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
	hosttest.Must(t, a.Book.Move("sto_asked", "aside", "", "stop", hosttest.Ann))
	if err := b.RunRevise("sto_caller", "sto_asked", wordsIn(t, same)); err != nil || len(byScripts(a.Events0())) != 1 {
		t.Errorf("AC3: once the cause is gone the same order is refused: %v", err)
	}

	a.Edit("workflows/rules.toml", "[workflows]", "[waiting]\nmin = 1\nmax = 1\nlast = \"2d\"\nwindow = \"1d\"\n[workflows]")
	hosttest.Git(t, a.Root, "commit", "--quiet", "-am", "Limit the backlog")
	a.ApplyNow()
	id, err := b.RunNew("sto_caller", noted(t, "one"))
	hosttest.Must(t, err)
	refused("story new", "", "title = \"two\"\n", "no new story is taken: ")
	_, err = a.Start("shelf", hosttest.Ann)
	hosttest.Must(t, err)
	a.Until("the story that waits has ended", func() bool { return a.Ended(id) })
	_, err = b.RunNew("sto_caller", wordsIn(t, "title = \"two\"\n"))
	hosttest.Must(t, err)
}

func TestThePrimeVeilsWhatAnOrderHolds(t *testing.T) {
	testutil.Beside(t)
	const value = "the-word-of-the-order"
	factory.Conceal(value)
	w := hosttest.NewNotes(t)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Category: "note", Repository: "child"}, hosttest.Ann))
	story := &cloud.Story{Title: "Dear " + value, Text: value, Category: "note", Tags: []string{"for:" + value}, Repository: "child"}
	answers, err := w.Orders(t.Context(), nil, []cloud.Order{{ID: "run_far", What: cloud.ActNew, Story: &cloud.Story{Title: "far", Repository: value}}})
	hosttest.Must(t, err)
	if len(answers) != 1 || strings.Contains(answers[0].Refused, value) || !strings.Contains(answers[0].Refused, factory.Hidden) {
		t.Errorf("AC3: the answer is %+v", answers)
	}
	for _, o := range []cloud.Order{{ID: "run_new", What: cloud.ActNew, Story: story}, {ID: "run_change", What: cloud.ActChange, About: "sto_1", Story: story}} {
		_, _, err := w.Do(t.Context(), o)
		hosttest.Must(t, err)
	}
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	made := byScripts(events)
	for _, e := range made {
		if strings.Contains(e.Evidence, value) || !strings.Contains(e.Evidence, "Dear "+factory.Hidden) {
			t.Errorf("AC3: the ledger holds %s", e.Evidence)
		}
	}
	if len(made) != 2 {
		t.Errorf("AC3: %d events were made", len(made))
	}
}

func TestAnOrderWhoseAnswerWasLostIsDoneOnce(t *testing.T) {
	testutil.Beside(t)
	_, a, b := standing(t)
	a.RaiseAt("sto_caller")
	a.Asks("sto_caller")
	asks := func(m *hosttest.Member, act, id, file string) (string, error) {
		return m.FromScriptWithin(t.Context(), "sto_caller", act, id, file, testutil.Patience)
	}
	losing := func(act, id, file string) {
		t.Helper()
		n, end := len(byScripts(a.Events0())), time.Now().Add(testutil.Patience)
		done := func() bool { return len(byScripts(a.Events0())) == n+1 }
		b.WhenOrdering(a, func() { b.Cut.Store(true) })
		lost := false
		for limit := 3 * time.Second; !done(); limit = min(2*limit, hosttest.Enough) {
			left := time.Until(end)
			if left <= 0 {
				t.Fatalf("it never came to this: the prime has done it\n%s", a.Said.String())
			}
			b.Cut.Store(false)
			_, err := b.FromScriptWithin(t.Context(), "sto_caller", act, id, file, min(limit, left))
			var later factory.NotNow
			if !errors.As(err, &later) && (err != nil || !lost) {
				t.Fatalf("AC4: %s with a lost answer: %v", act, err)
			}
			lost = lost || b.Cut.Load()
			for lapsed := time.Now().Add(2 * cloud.LeaseLife); b.Cut.Load() && !done() && time.Now().Before(lapsed); {
				time.Sleep(20 * time.Millisecond)
			}
		}
		b.WhenOrdering(a, func() {})
		b.Cut.Store(false)
	}
	one, two := noted(t, "one"), noted(t, "two")
	losing("story new", "", one)
	id := byScripts(a.Events0())[0].Subject
	again := func(m *hosttest.Member, when string) {
		t.Helper()
		got, err := asks(m, "story new", "", one)
		if err != nil || got != id {
			t.Errorf("AC4: %s it is %q %v, and not %s", when, got, err, id)
		}
	}
	revises := func(m *hosttest.Member) {
		t.Helper()
		_, err := asks(m, "story revise", id, two)
		hosttest.Must(t, err)
	}
	again(b, "when the script runs again")
	again(b, "when the answer was given and lost")
	losing("story revise", id, two)
	hosttest.Must(t, a.Book.Reword(id, engine.Created{Title: "of a person", Category: "note", Repository: "child"}, hosttest.Ann))
	revises(b)
	again(a, "on the prime")
	revises(a)
	hosttest.Must(t, a.Book.Move("sto_caller", "aside", "", "it could not be done", hosttest.Ann))
	hosttest.Must(t, a.Book.Move("sto_caller", "draft", "", "again", hosttest.Ann))
	again(b, "after the item was resumed")
	_, err := a.Start("shelf", hosttest.Ann)
	hosttest.Must(t, err)
	a.Until("the story ends", func() bool { return a.Ended(id) })
	revises(b)
	b.Until("all of it is on the other host", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
	a.Stop()
	b.Says("this machine is prime under number")
	again(b, "under the next prime")
	revises(b)
	made := byScripts(b.Events0())
	if len(made) != 2 || made[0].Operation != engine.OpCreated || made[1].Operation != engine.OpReworded {
		t.Errorf("AC4: the acts are recorded as %+v", made)
	}
	if it, _ := b.Item(id); it.Title != "of a person" {
		t.Errorf("AC4: the words of the person became %q", it.Title)
	}
}

func TestAScriptWaitsForAPrimeUpToALimit(t *testing.T) {
	testutil.Beside(t)
	_, a, b := notes(t)
	file := noted(t, "one")
	var asked atomic.Int32
	b.WhenOrdering(a, func() { asked.Add(1) })
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	waits := make(chan error, 1)
	go func() {
		_, err := b.FromScriptWithin(ctx, "sto_caller", "story new", "", file, hosttest.Enough)
		waits <- err
	}()
	b.Until("it asks again or ends", func() bool { return asked.Load() >= 2 || len(waits) == 1 })
	leave()
	if err := <-waits; !errors.Is(err, context.Canceled) {
		t.Fatalf("AC5: it asked %d times and did not wait: %v", asked.Load(), err)
	}
	short := func(want string) {
		t.Helper()
		for limit := 2 * time.Second; ; limit *= 2 {
			_, err := b.FromScriptWithin(t.Context(), "sto_caller", "story new", "", file, limit)
			var later factory.NotNow
			if !errors.As(err, &later) {
				t.Fatalf("AC5: %v", err)
			}
			if limit < 20*time.Second && !strings.Contains(err.Error(), want) {
				t.Logf("within %s: %v", limit, err)
				continue
			}
			hosttest.Holds(t, err, want)
			return
		}
	}
	short("no machine is prime now")
	b.Cut.Store(true)
	short("502 Bad Gateway")
	b.Cut.Store(false)
	done := make(chan error, 1)
	var id string
	go func() {
		var err error
		id, err = b.RunNew("sto_caller", file)
		done <- err
	}()
	time.Sleep(2 * time.Second)
	a.ServeNow()
	hosttest.Must(t, <-done)
	if _, err := a.Item(id); err != nil {
		t.Errorf("AC5: when a prime came: %v", err)
	}
}

func TestAScriptOnAHostWithoutTheAppliedCommitFetchesItOrIsTriedAgain(t *testing.T) {
	testutil.Beside(t)
	_, a, b := standing(t)
	origin := hosttest.Git(t, b.Root, "remote", "get-url", "origin")
	hosttest.Git(t, b.Root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	applies := func(files, size int) (now string) {
		t.Helper()
		large := make([]byte, size)
		for i := range files {
			rand.Read(large)
			hosttest.Write(t, filepath.Join(a.Root, factory.Folder, "more", strconv.Itoa(i)), string(large))
		}
		hosttest.Git(t, a.Root, "add", "--all")
		hosttest.Git(t, a.Root, "commit", "--quiet", "-m", "More")
		a.ApplyNow()
		now, err := a.Source()
		hosttest.Must(t, err)
		b.Until("the other host knows what is applied", func() bool { source, _ := b.Source(); return source == now })
		return now
	}
	applies(1, 5)
	file := noted(t, "one")
	_, err := b.RunNew("sto_caller", file)
	var later factory.NotNow
	if !errors.As(err, &later) {
		t.Errorf("AC5: without the applied commit it ends with %v", err)
	}
	reads := 0
	err = b.AfterSupply(t.Context(), func() error {
		_, err := b.Config(t.Context())
		if reads++; reads == 1 {
			if err == nil {
				t.Error("AC5: the applied commit was there before it was fetched")
			}
			hosttest.Git(t, b.Root, "remote", "set-url", "origin", origin)
			hosttest.Git(t, b.Root, "fetch", "--quiet", "origin")
		}
		return err
	})
	if err != nil {
		t.Errorf("AC5: when the commit arrives just after it was missed, it ends with %v", err)
	}
	if _, err := b.RunNew("sto_caller", file); err != nil {
		t.Errorf("AC1: once the commit can be fetched it ends with %v", err)
	}
	hosttest.Git(t, b.Root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	now := applies(40, 200_000)
	hosttest.Git(t, b.Root, "remote", "set-url", "origin", origin)
	fetched := make(chan error, 1)
	go func() { fetched <- b.HoldCommit(t.Context(), now) }()
	b.Until("another fetch brings the commit", func() bool { return b.Tree().Commit(t.Context(), now) != "" })
	_, err = b.RunNew("sto_caller", noted(t, "two"))
	hosttest.Must(t, <-fetched)
	if err != nil {
		t.Errorf("AC1: while another fetch brings the commit it ends with %v", err)
	}
	reads = 0
	err = b.AfterSupply(t.Context(), func() error {
		if reads++; reads == 1 {
			return errors.New("the commit was not there yet")
		}
		return nil
	})
	if err != nil {
		t.Errorf("when serve fetches the commit just after it was missed it ends with %v", err)
	}
}

func TestThePrimeRefusesAnOrderThatAScriptMayNotGive(t *testing.T) {
	testutil.Beside(t)
	_, a, b := standing(t)
	a.RaiseAt("sto_1")
	a.Asks("sto_1")
	n := len(hosttest.ByOthers(a.Events0()))
	j, err := b.Membership()
	hosttest.Must(t, err)
	for _, what := range []string{cloud.ActMove, cloud.ActAnswer, cloud.ActStart, "apply", ""} {
		var got cloud.Answer
		b.Until("the prime answers "+what, func() bool {
			got, err = b.CarryOrder(t.Context(), j, cloud.Order{ID: "run_" + what, What: what, About: "sto_1", Story: &cloud.Story{Title: "one"}})
			if factory.Unanswered(factory.Answered(t.Context(), err)) {
				return false
			}
			hosttest.Must(t, err)
			return got.Refused != "" || got.Story != ""
		})
		if got.Story != "" || !strings.Contains(got.Refused, "a script may not order") {
			t.Errorf("AC6: %q is answered with %+v", what, got)
		}
	}
	if now := len(hosttest.ByOthers(a.Events0())); now != n {
		t.Errorf("AC6: orders that are refused made %d events", now-n)
	}
}

func TestAnOrderFromAMachineOfAContributorChangesOnlyTheirStories(t *testing.T) {
	testutil.Beside(t)
	s, a, b := standing(t)
	created := engine.Created{Title: "one", Repository: "child", Category: "note"}
	hosttest.Must(t, a.Book.Create("sto_ann", created, hosttest.Ann))
	hosttest.Must(t, a.Book.Create("sto_cy", created, engine.Actor{Name: "cy", Kind: ledger.KindPerson}))
	does := func(duty string) {
		t.Helper()
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.hosts SET does = '"+duty+"' WHERE host = 2")
		b.Until("the machine knows that it does "+duty, func() bool { return factory.ThisOf(b.Role.Known()).Does == duty })
	}
	refused := func(err error, want string) {
		t.Helper()
		var refusal engine.Refusal
		if !errors.As(err, &refusal) || !strings.Contains(err.Error(), want) {
			t.Errorf("the order is answered with %v, and not %q", err, want)
		}
	}
	does(staff.Own)
	refused(b.RunRevise("sto_caller", "sto_cy", noted(t, "two")), "the machine that asks changes only stories that ann contributes to, and sto_cy is none")
	hosttest.Must(t, b.RunRevise("sto_caller", "sto_ann", noted(t, "two")))
	if _, err := b.RunNew("sto_caller", noted(t, "three")); err != nil {
		t.Errorf("a machine that does own raises no story: %v", err)
	}
	if it, err := a.Item("sto_cy"); err != nil || it.Title != "one" {
		t.Errorf("a refused order changed the story: %+v %v", it, err)
	}
	does(staff.Work)
	hosttest.Must(t, b.RunRevise("sto_caller", "sto_cy", noted(t, "two")))
	does(staff.Watch)
	if _, err := b.RunNew("sto_caller", noted(t, "four")); err == nil {
		t.Error("a machine that only watches raises a story")
	}
	refused(work.MayOrder([]cloud.Host{{ID: 2, Principal: "ann", Does: staff.Watch}}, 2, "story new", nil, nil), "the machine that asks changes nothing: it does watch")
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
		if err := work.MayOrder(hosts, 2, c.act, c.items, a.Contributes); c.want != "" {
			refused(err, c.want)
		} else if err != nil {
			t.Errorf("%s %v from a machine that does own: %v", c.act, c.items, err)
		}
		refused(work.MayOrder(hosts, 3, c.act, c.items, a.Contributes), "the machine that asks changes nothing: it does watch")
		hosttest.Must(t, work.MayOrder(hosts, 4, c.act, c.items, a.Contributes))
	}
}

func TestAnOrderOfAMachineThatLeftTheListIsCarriedOut(t *testing.T) {
	testutil.Beside(t)
	s, a, b := standing(t)
	s.OnlyWorks(a, 2, "attic")
	b.Stop()
	s.Silent(11*time.Minute, 2)
	a.Until("the machine has left the list", func() bool { return !a.ListsMachine(2) })
	id, err := b.RunNew("sto_caller", noted(t, "one"))
	hosttest.Must(t, err)
	if it, err := a.Item(id); err != nil || it.Title != "one" {
		t.Errorf("the order of a machine that left raised %+v %v", it, err)
	}
	if a.ListsMachine(2) {
		t.Error("the order brought the machine back into the list")
	}
}

func TestAnOrderFromAMachineWithoutManageStartsNoChangeOfTheProcess(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGoverned(t, "orchestrator = true\n")
	hosttest.Must(t, w.Book.Create("sto_rule", engine.Created{Title: "a rule", Category: "rules"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_plain", engine.Created{Title: "a pen"}, hosttest.Ann))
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
		answers, err := w.Orders(t.Context(), hosts, []cloud.Order{c.order})
		hosttest.Must(t, err)
		_, _, done, err := w.Book.Made(c.order.ID)
		hosttest.Must(t, err)
		if done != (c.want == "") {
			t.Errorf("%s is carried out: %t, and it is answered with %+v", c.order.ID, done, answers)
		}
		if c.want != "" && (len(answers) != 1 || !strings.Contains(answers[0].Refused, c.want)) {
			t.Errorf("%s is answered with %+v, and not %q", c.order.ID, answers, c.want)
		}
	}
	if it, err := w.Item("sto_rule"); err != nil || it.Title != "a rule" {
		t.Errorf("a refused order changed the story: %+v %v", it, err)
	}
}
