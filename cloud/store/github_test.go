package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const browser = "the secret of a session"

func (d *desk) installs(factory string, installation int64) {
	d.t.Helper()
	held := d.server.GitHub()
	must(d.t, held.Offer(d.t.Context(), d.ann.ID, factory, browser, []cloud.GitHubInstallation{{ID: installation, Account: "acme"}}))
	must(d.t, held.Connect(d.t.Context(), d.ann.ID, factory, browser, nil, installation, nil))
}

func (d *desk) repositoriesOf(factory string) (names []string) {
	d.t.Helper()
	l, err := d.server.GitHub().Link(d.t.Context(), d.ann.ID, factory, browser)
	must(d.t, err)
	for _, r := range l.Repositories {
		names = append(names, r.Name)
	}
	return names
}

func repositories(names ...string) (all []cloud.GitHubRepository) {
	for _, name := range names {
		all = append(all, cloud.GitHubRepository{ID: int64(name[len(name)-1]), Name: name})
	}
	return all
}

func TestARepositoryBelongsToOneFactoryAlsoWhenTwoAskAtOnce(t *testing.T) {
	t.Parallel()
	d := manned(t)
	_, err := d.hub.Join(t.Context(), d.prime, "other", cloudtest.Ledger(1, `{"another":true}`)[0], "")
	must(t, err)
	held := d.server.GitHub()
	must(t, held.Offer(t.Context(), d.ann.ID, "trial", browser, []cloud.GitHubInstallation{{ID: 7, Account: "acme"}}))
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.github_offers SET until = clock_timestamp() - interval '1 second'")
	says(t, held.Connect(t.Context(), d.ann.ID, "trial", browser, nil, 7, nil), "has not named this installation")
	d.installs("trial", 7)
	d.installs("other", 7)

	wants := map[string][]cloud.GitHubRepository{"trial": repositories("acme/a", "acme/c", "acme/d"), "other": repositories("acme/d", "acme/b", "acme/a")}
	before := map[string][]cloud.GitHubRepository{"trial": repositories("acme/x"), "other": repositories("acme/y")}
	for range 10 {
		for _, factory := range []string{"trial", "other"} {
			must(t, held.Choose(t.Context(), d.ann.ID, factory, 7, nil))
		}
		done := map[string]chan error{"trial": make(chan error, 1), "other": make(chan error, 1)}
		for factory := range done {
			must(t, held.Choose(t.Context(), d.ann.ID, factory, 7, before[factory]))
		}
		for factory, end := range done {
			go func() { end <- held.Choose(t.Context(), d.ann.ID, factory, 7, wants[factory]) }()
		}
		won := 0
		for factory, end := range done {
			want := wants[factory]
			if err := <-end; err != nil {
				says(t, err, "belongs to another factory")
				want = before[factory]
			} else {
				won++
			}
			var names []string
			for _, r := range want {
				names = append(names, r.Name)
			}
			slices.Sort(names)
			if got := d.repositoriesOf(factory); !slices.Equal(got, names) {
				t.Errorf("%s holds %q, and not %q", factory, got, names)
			}
		}
		if won != 1 {
			t.Fatalf("%d of two factories got the repositories that both want", won)
		}
	}
}

func TestTwoFactoriesThatAddTheSameRepositoriesAtOnceShareThemOut(t *testing.T) {
	t.Parallel()
	d := manned(t)
	_, err := d.hub.Join(t.Context(), d.prime, "other", cloudtest.Ledger(1, `{"another":true}`)[0], "")
	must(t, err)
	d.installs("trial", 7)
	d.installs("other", 7)
	held := d.server.GitHub()
	wants := map[string][]cloud.GitHubRepository{"trial": repositories("acme/a", "acme/c", "acme/d"), "other": repositories("acme/d", "acme/b", "acme/a")}
	for range 10 {
		done := make(chan error, len(wants))
		for factory := range wants {
			must(t, held.Choose(t.Context(), d.ann.ID, factory, 7, nil))
		}
		for factory, chosen := range wants {
			go func() {
				done <- held.Add(t.Context(), store.Holder{Account: d.ann}, factory, cloud.GitHubInstallation{ID: 7, Account: "acme"}, chosen)
			}()
		}
		for range wants {
			must(t, <-done)
		}
		trial, other := d.repositoriesOf("trial"), d.repositoriesOf("other")
		all := slices.Sorted(slices.Values(slices.Concat(trial, other)))
		if !slices.Equal(all, []string{"acme/a", "acme/b", "acme/c", "acme/d"}) || !slices.Contains(trial, "acme/c") || !slices.Contains(other, "acme/b") {
			t.Fatalf("trial holds %q, and other %q", trial, other)
		}
	}
}

func TestAChangeOfGitHubWaitsForAPrimeThatKnowsIt(t *testing.T) {
	t.Parallel()
	d := manned(t)
	held := d.server.GitHub()
	d.installs("trial", 7)
	must(t, held.Choose(t.Context(), d.ann.ID, "trial", 7, repositories("acme/a", "acme/b")))
	must(t, held.Choose(t.Context(), d.ann.ID, "trial", 7, repositories("acme/a", "acme/b")))
	must(t, held.Choose(t.Context(), d.ann.ID, "trial", 7, repositories("acme/b", "acme/c")))
	must(t, held.Disconnect(t.Context(), d.ann.ID, "trial"))
	b := cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true, Mail: true, Letters: true, Slack: true}
	if given := d.with(t, d.prime, b).Acts; len(given) != 0 {
		t.Errorf("a prime that does not know GitHub is given %+v", given)
	}
	b.GitHub = true
	var what []string
	for _, a := range d.with(t, d.prime, b).Acts {
		what = append(what, strings.Join([]string{a.What, a.To, a.At, "by", a.By}, " "))
	}
	if want := []string{"github connected acme by ann", "github added acme/a, acme/b by ann", "github added acme/c by ann", "github removed acme/a by ann", "github disconnected acme: acme/b, acme/c by ann"}; !slices.Equal(what, want) {
		t.Errorf("a prime that knows GitHub is given %q, and not %q", what, want)
	}
}

func TestOnlyAMachineOfWhoeverMayLeadOrWorkReadsTheConnectionOfAFactory(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.describes(table{"admin": roles["admin"], "leader": {"manage"}, "worker": {"change"}, "helper": {"contribute"}, "seer": {"see"}, "user": {"ask", "follow"}}, table{"ann": {"admin"}})
	d.installs("trial", 7)
	must(t, d.server.GitHub().Choose(t.Context(), d.ann.ID, "trial", 7, repositories("acme/a", "acme/b")))
	reads := func(who store.Account, only, factory string) error {
		t.Helper()
		l, err := d.server.GitHub().Connected(t.Context(), store.Holder{Account: who, Factory: only}, factory)
		if err != nil && (l.Installation != 0 || len(l.Repositories) != 0) {
			t.Errorf("a refusal gives %+v", l)
		}
		if err == nil && (l.Installation != 7 || len(l.Repositories) != 2 || l.Repositories[0].Name != "acme/a") {
			t.Errorf("the connection is read as %+v", l)
		}
		return err
	}
	leader, _ := d.joins("lea", "leader")
	worker, _ := d.joins("wim", "worker")
	for _, who := range []store.Account{d.ann, leader, worker} {
		must(t, reads(who, "", "trial"))
		must(t, reads(who, "trial", "trial"))
		says(t, reads(who, "other", "trial"), "for the factory other only")
	}
	for _, role := range []string{"helper", "seer"} {
		who, _ := d.joins("a-"+role, role)
		says(t, reads(who, "", "trial"), "may not lead or work")
	}
	user, _ := d.joins("uma", "user")
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "wim"))
	for what, err := range map[string]error{"who may only ask": reads(user, "", "trial"), "who was taken out": reads(worker, "", "trial"), "a factory that is not there": reads(d.ann, "", "nothing")} {
		if !errors.Is(err, cloud.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestAnIssueWaitsForAPrimeThatTakesIssues(t *testing.T) {
	t.Parallel()
	d := manned(t)
	held := d.server.GitHub()
	d.installs("trial", 7)
	must(t, held.Choose(t.Context(), d.ann.ID, "trial", 7, repositories("acme/a")))
	b := cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true, Mail: true, Letters: true, Slack: true, GitHub: true}
	if d.with(t, d.prime, cloud.Beat{Term: d.term, Leaves: true}).Prime {
		t.Fatal("the machine is still prime")
	}
	issue := cloud.Act{ID: "act_issue", What: cloud.ActIssue, Story: &cloud.Story{Title: "A leak", Text: "It rains in.", Source: cloud.GitHub, Link: "https://github.example/1"}}
	must(t, held.Raise(t.Context(), 7, repositories("acme/a")[0].ID, issue))
	b.Term = d.with(t, d.prime, cloud.Beat{}).Term
	issues := func() []cloud.Act {
		return slices.DeleteFunc(d.with(t, d.prime, b).Acts, func(a cloud.Act) bool { return a.What == cloud.ActGitHub })
	}
	if given := issues(); len(given) != 0 {
		t.Errorf("a prime that does not take issues is given %+v", given)
	}
	b.Issues = true
	given := issues()
	if len(given) != 1 || given[0].ID != issue.ID || given[0].What != cloud.ActIssue || given[0].By != "satelle" || given[0].Story == nil || given[0].Story.Title != "A leak" {
		t.Errorf("a prime that takes issues is given %+v", given)
	}
}
