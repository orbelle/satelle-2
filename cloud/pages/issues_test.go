package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

func issuesOf(body string) (keys []string) {
	return slices.DeleteFunc(entriesOf(body), func(key string) bool { return !strings.HasPrefix(key, "issue-") })
}

var anID = regexp.MustCompile(`^<tr class="row" id="[^"]+"><td class="id"><span data-id="(iss_[0-9a-f]{8})">`)

func issueIn(row string) string {
	if m := anID.FindStringSubmatch(row); m != nil {
		return m[1]
	}
	return ""
}

func (w *world) issue(when, key, tone, want string) {
	w.t.Helper()
	row := w.line(home, key)
	if got := w.ageless(when, row); got != issueIn(row)+" "+want || issueIn(row) == "" {
		w.t.Errorf("%s: %s says %q, and not %q", when, key, got, want)
	}
	if !strings.Contains(row, `<span class="word tone-`+tone+`"`) {
		w.t.Errorf("%s: %s has not the colour %s: %s", when, key, tone, row)
	}
}

func working(id int64, name string) cloud.Host {
	return cloud.Host{ID: id, Machine: name, Prime: id == 4, Serves: true, Seen: time.Now(), Offer: offers("2.3.32", "0123abcd", 12, 12, "")}
}

func TestActiveSaysWhichMachinesAreInTroubleAndWhatFollows(t *testing.T) {
	t.Parallel()
	w := layout(t)
	home4, attic := working(4, "home"), working(7, "attic")
	menu := func(body string) []string {
		return slices.DeleteFunc(textsOf(viewsOf(body)), func(text string) bool {
			return strings.HasPrefix(text, "Machines") || strings.HasPrefix(text, "Agents")
		})
	}
	before := menu(w.page(home))
	offer := func(more string) json.RawMessage { return json.RawMessage(`{"items":2` + more + `}`) }
	for _, c := range []struct {
		when, kind  string
		change      func(h *cloud.Host)
		with, alone string
		tone, mends string
	}{
		{"gone", "away", func(h *cloud.Host) {
			h.Gone, h.Serves, h.Seen = true, false, time.Now().Add(-3*time.Hour-4*time.Minute-10*time.Second)
		}, "no answer operator nuc: Takes no work, it goes on at home, attic",
			"no answer operator nuc: No machine takes work", "held", "Who can mend it the operator Why the machine or its serve is off, or it does not reach the server"},
		{"with no serve", "away", func(h *cloud.Host) { h.Serves = false }, "not serving orchestrator nuc: Takes no work, it goes on at home, attic",
			"not serving orchestrator nuc: No machine takes work", "held", "Who can mend it the orchestrator Why its serve does not run"},
		{"unable", "away", func(h *cloud.Host) { h.Offer = offer(`,"cannot":"the commit is away"`) }, "cannot work orchestrator nuc: Takes no work, it goes on at home, attic",
			"cannot work orchestrator nuc: No machine takes work", "held", "Who can mend it the orchestrator Why cannot work: the commit is away"},
		{"without a program", "lacks", func(h *cloud.Host) { h.Offer = offer(`,"lacks":{"tool quill":"it is not installed"}`) },
			"lacks something orchestrator nuc: Has not got tool quill, other machines have it", "lacks something orchestrator nuc: Has not got tool quill, no other machine has it", "held", "Who can mend it the orchestrator Why it has not got tool quill: it is not installed"},
		{"without two secrets", "lacks", func(h *cloud.Host) { h.Offer = offer(`,"lacks":{"secret ONE":"it is gone","secret TWO":"it is old"}`) },
			"lacks something operator nuc: Has not got secret ONE, secret TWO, other machines have them", "lacks something operator nuc: Has not got secret ONE, secret TWO, no other machine has them", "held", "Who can mend it the operator Why it has not got secret ONE: it is gone it has not got secret TWO: it is old"},
	} {
		nuc := working(5, "nuc")
		c.change(&nuc)
		key := "issue-" + c.kind + "-5"
		w.source.hosts = []cloud.Host{home4, nuc, attic}
		w.issue(c.when+" beside others", key, "waiting", c.with)
		w.has(c.when, w.opened(key), c.mends)
		body := w.page(home)
		w.equal(c.when+", the issues", issuesOf(body), key)
		if heads := headsOf(body); !slices.Equal(heads, []string{"Issues 1", "Actions 3", "Running 1", "Next 2"}) {
			t.Errorf("%s: the groups of Active are %q", c.when, heads)
		}
		w.equal(c.when+", the views", menu(body), before...)
		w.source.hosts = []cloud.Host{nuc}
		w.issue(c.when+" alone", key, c.tone, c.alone)
	}

	lacks := working(5, "nuc")
	lacks.Offer = offer(`,"lacks":{"secret ONE":"it is gone","tool quill":"it is not installed"}`)
	home4.Offer = offer(`,"lacks":{"tool quill":"it is broken"}`)
	attic.Gone = true
	w.source.hosts = []cloud.Host{home4, lacks, attic}
	w.equal("what stops work is first", issuesOf(w.page(home)), "issue-lacks-4", "issue-lacks-5", "issue-away-7")
	w.issue("without a thing that nobody has", "issue-lacks-5", "held", "lacks something operator nuc: Has not got secret ONE, tool quill, no other machine has tool quill")

	w = newWorld(t)
	w.source.hosts = []cloud.Host{lacks}
	w.shows("/f/", "Actions 0 Issues 1 Running 0")
	w.equal("the views of a factory with an issue", textsOf(viewsOf(w.page(home))), "Active 0 / 0 / 0", "Actions 0", "Inbox 0", "Stories 0", "Performance 1", "Machines 1", "Members", "Scriptorium 0")
	if row := w.line(opens(home, "issue-lacks-5"), "issue-lacks-5"); !strings.Contains(row, `class="detail"`) || strings.Contains(row, "<form") || w.source.about != 0 {
		t.Errorf("an open issue asks for an answer, or for %d acts: %s", w.source.about, row)
	}
}

func TestActiveSaysWhichAgentsAreInTroubleAndWhoTakesOver(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	noon := time.Now().Add(26 * time.Hour)
	agent := func(name, fallback, state string) cloud.Agent {
		a := cloud.Agent{Name: name, Program: "quill", Model: "goose", Fallback: fallback, State: state, Checked: time.Now()}
		switch state {
		case cloud.AtLimit:
			a.Until, a.Reason = noon, "enough for this week"
		case cloud.Failing:
			a.Reason = "nobody is signed in"
		}
		return a
	}
	const works, limit, fails, unknown = cloud.Working, cloud.AtLimit, cloud.Failing, cloud.Unchecked
	type crew []cloud.Agent
	type want struct{ key, tone, says string }
	for _, c := range []struct {
		when      string
		home, nuc crew
		want      []want
	}{
		{"all at work", crew{agent("scribe", "spare", works), agent("spare", "", works)}, crew{agent("scribe", "spare", works), agent("spare", "", works)}, nil},
		{"not checked", crew{agent("scribe", "", unknown)}, crew{agent("scribe", "", unknown)}, nil},
		{"one limit on two machines", crew{agent("scribe", "spare", limit), agent("spare", "", works)}, crew{agent("scribe", "spare", limit), agent("spare", "", works)},
			[]want{{"issue-limit-scribe", "parked", "at its limit nobody home, nuc: scribe: the fallback spare takes over"}}},
		{"a stand-in at its limit too", crew{agent("scribe", "spare", limit), agent("spare", "", limit)}, nil,
			[]want{{"issue-limit-scribe", "held", "at its limit nobody home: scribe: no other agent can do its work now"},
				{"issue-limit-spare", "parked", "at its limit nobody home: spare: no work waits for it"}}},
		{"a stand-in that nobody checked", crew{agent("scribe", "spare", limit), agent("spare", "", unknown)}, nil,
			[]want{{"issue-limit-scribe", "held", "at its limit nobody home: scribe: no other agent can do its work now"}}},
		{"no stand-in", crew{agent("grumbler", "", limit)}, crew{agent("grumbler", "", limit)},
			[]want{{"issue-limit-grumbler", "held", "at its limit nobody home, nuc: grumbler: no other agent can do its work now"}}},
		{"out of reach, where a stand-in does not help", crew{agent("scribe", "spare", fails), agent("spare", "", works)}, nil,
			[]want{{"issue-fails-scribe", "held", "unreachable operator home: scribe: no other agent can do its work now"}}},
		{"out of reach on one of two machines", crew{agent("scribe", "", works)}, crew{agent("scribe", "", fails)},
			[]want{{"issue-fails-scribe", "waiting", "unreachable operator nuc: scribe still works at home"}}},
		{"at its limit on one and out of reach on the other", crew{agent("scribe", "spare", limit), agent("spare", "", works)}, crew{agent("scribe", "spare", fails), agent("spare", "", works)},
			[]want{{"issue-fails-scribe", "waiting", "unreachable operator nuc: scribe: the fallback spare takes over"},
				{"issue-limit-scribe", "parked", "at its limit nobody home: scribe: the fallback spare takes over"}}},
	} {
		first, second := working(4, "home"), working(5, "nuc")
		first.Agents, second.Agents = c.home, c.nuc
		w.source.hosts = []cloud.Host{first, second}
		var keys []string
		for _, i := range c.want {
			keys = append(keys, i.key)
			w.issue(c.when, i.key, i.tone, i.says)
			mends := []string{"Who can mend it nobody ", ": enough for this week"}
			if strings.HasPrefix(i.key, "issue-fails-") {
				mends = []string{"Who can mend it the operator ", ": nobody is signed in"}
			}
			w.has(c.when, w.opened(i.key), mends...)
		}
		w.equal(c.when, issuesOf(w.page(home)), keys...)
	}
	first, second := working(4, "home"), working(5, "nuc")
	first.Agents, second.Agents = crew{agent("scribe", "", fails)}, crew{agent("scribe", "", works)}
	second.Gone = true
	w.source.hosts = []cloud.Host{first, second}
	w.issue("when the machine where it worked is gone", "issue-fails-scribe", "held", "unreachable operator home: scribe: no other agent can do its work now")
}

func TestAnIssueOpensToItsWholeReasonAndLeadsToItsPage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	long := "nobody is signed in. " + strings.Repeat("Sign in there and run it again, ", 20) + "to the end"
	at := time.Now().Add(time.Hour)
	first, second, third := working(4, "home"), working(5, "nuc"), working(7, "attic")
	first.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: "spare", State: cloud.AtLimit, Reason: long, Until: at}}
	second.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: "spare", State: cloud.AtLimit, Reason: "the week is full", Until: at}}
	second.Offer = json.RawMessage(`{"items":2,"lacks":{"secret ONE":"` + long + `"}}`)
	third.Gone = true
	w.source.hosts = []cloud.Host{first, second, third}
	until := "at its limit until " + at.UTC().Format("2006-01-02 15:04") + " UTC: "
	for _, c := range []struct {
		key, to, row, text string
		where, badge       string
		says               []string
	}{
		{"issue-limit-scribe", home + "agents?open=agent-scribe", "agent-scribe", "Open the agent scribe", "home, nuc", "at its limit", []string{"home " + until + long, "nuc " + until + "the week is full", "Fallback spare"}},
		{"issue-lacks-5", home + "status?open=machine-5", "machine-5", "Open the machine nuc", "nuc", "lacks something", []string{"Why it has not got secret ONE: " + long, "Load not reported", "Last answered 20"}},
		{"issue-away-7", home + "status?open=machine-7", "machine-7", "Open the machine attic", "attic", "no answer", []string{"Why the machine or its serve is off, or it does not reach the server", "Last answered 20"}},
	} {
		if closed := w.closed(c.key); strings.Contains(closed, "to the end") {
			t.Errorf("the closed row %s holds the whole reason: %s", c.key, closed)
		}
		w.has(c.key, w.opened(c.key), append(c.says, "Kind a", "Where "+c.where, "Says "+c.badge, "Costs ", "Began 20")...)
		row := w.line(opens(home, c.key), c.key)
		id := issueIn(row)
		if links := linksOf(between(row, `class="opened"`, "</tr>")); !slices.Equal(links, []link{{id, home + "issues/" + id}}) {
			t.Errorf("%s of the ID %q has the plain links %v", c.key, id, links)
		}
		to := regexp.MustCompile(`<a class="open-story" href="([^"]*)">([^<]*)</a>`).FindStringSubmatch(row)
		if to == nil || to[1] != c.to || to[2] != c.text {
			t.Fatalf("%s leads to %q, and not to %s", c.key, to, c.to)
		}
		if opened := w.line(to[1], c.row); !strings.Contains(opened, `class="detail"`) {
			t.Errorf("%s does not open %s", to[1], c.row)
		}
	}
	w.source.beat(w.source.hosts...)
	w.clears("ann", "issue-away-7")
	second.Gone = true
	w.source.beat(first, second, third)
	first.Agents = limited("spare", at)
	w.source.beat(first, second, third)
	w.notes()
	first.Agents = limited("", at)
	first.Agents[0].Fallback = "spare"
	w.source.beat(first, second, third)
	w.has("one that others cleared", words(between(w.pageOf("bo", opens(home, "issue-away-7")), `class="opened"`, "</tr>")), "Since then cleared by ann 20")
	w.has("one that got worse", w.opened("issue-limit-scribe"), "Since then got better: it costs nothing now 20", "got worse: it stops the work 20")
}

func TestAMachineThatWasSwitchedOffOrTakenOutIsNoIssue(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	satelle := engine.Actor{Name: "satelle", Kind: machine.Kind}
	w.apply(func(set *engine.Set) { set.Remotes = map[string]engine.Remote{"far": {Most: 3, Tries: 1}} })
	nuc := working(5, "nuc")
	nuc.Gone, nuc.Serves = true, false
	check := func(when string, hosts []cloud.Host, want ...string) {
		t.Helper()
		w.source.hosts = hosts
		body := w.page(home)
		w.equal(when, issuesOf(body), want...)
		if shown := strings.Contains(body, "<h2>Issues"); shown != (len(want) != 0) {
			t.Errorf("%s: Active has a group Issues: %t", when, shown)
		}
	}
	check("a machine that does not answer", []cloud.Host{working(4, "home"), nuc}, "issue-away-5")
	stopped := nuc
	stopped.Offer = offers("2.3.32", "0123abcd", 2, 12, `,"stops":true`)
	check("a machine that was switched off", []cloud.Host{working(4, "home"), stopped})
	stopped.Gone = false
	check("a machine that was switched off just now", []cloud.Host{working(4, "home"), stopped})
	check("a machine that was taken out", []cloud.Host{working(4, "home")})

	w.must(w.book.StartRemote("rem_1", "far", "sto_1 waits", satelle))
	check("a remote that is coming", []cloud.Host{working(4, "home")})
	w.must(w.book.JoinRemote("rem_1", "host 5", satelle))
	nuc.Offer = json.RawMessage(`{"items":1,"remote":"rem_1"}`)
	check("a remote that does not answer", []cloud.Host{working(4, "home"), nuc}, "issue-away-5")
	w.must(w.book.EndRemote("rem_1", engine.Ending{Reason: "it has no work", Idle: true}, satelle))
	check("a remote that is being stopped", []cloud.Host{working(4, "home"), nuc})
}

func roomIn(offer json.RawMessage, room string) json.RawMessage {
	return json.RawMessage(strings.TrimSuffix(string(offer), "}") + `,"room":` + room + `}`)
}

func TestAMachineThatTakesFewerItemsThanItsMostIsNoIssue(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	less, nothing := working(4, "home"), working(5, "nuc")
	less.Offer = offers("2.3.32", "0123abcd", 5, 12, "")
	nothing.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"full":"this machine is under pressure","pressed":"io"`)
	w.source.hosts = []cloud.Host{less, nothing}
	body := w.page(home)
	w.equal("machines that are well used", issuesOf(body))
	if strings.Contains(body, "<h2>Issues") {
		t.Errorf("Active has a group Issues: %s", body)
	}
}

func TestNowSaysInOneRowThatReadyWorkWaitsForAPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	since := time.Now().Add(-3*time.Hour - 4*time.Minute - 10*time.Second).UTC().Truncate(time.Second)
	at := since.Format("2 Jan 15:04") + " UTC"
	room := func(items int, full string) string {
		return fmt.Sprintf(`{"items":%d,"since":%q,"full":%s}`, items, since.Format(time.RFC3339), full)
	}
	loaded := func(by string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"items":8,"load":{"number":8,"most":12,"why":"it is hot","by":%q}}`, by))
	}
	first, second := working(4, "home"), working(5, "nuc")
	first.Offer, second.Offer = roomIn(loaded("io pressure"), room(3, "[4,5]")), loaded("cpu use")
	w.source.hosts = []cloud.Host{first, second}
	w.equal("one row for the factory", issuesOf(w.page(home)), "issue-room")
	w.issue("two full machines", "issue-room", "waiting", "short of room nobody home, nuc: 3 items wait for a place, the first since "+at)
	w.has("the open row", w.opened("issue-room"), "Who can mend it nobody Why Full: home by its disk, nuc by its processors Full home by its disk nuc by its processors", "What goes on Work goes on", "Nothing has to be done.", "What would help Another machine or a remote would let more run at once.")
	row := w.line(opens(home, "issue-room"), "issue-room")
	if strings.Count(row, "<form") != strings.Count(row, "/clear\">") || !strings.Contains(row, `<a class="open-story" href="`+home+`machines">Open the machines</a>`) {
		t.Errorf("the open row asks for something, or does not lead to the machines: %s", row)
	}

	third := working(7, "attic")
	third.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"full":"under pressure","pressed":"memory"`)
	old := working(9, "shed")
	old.Offer = json.RawMessage(`{"items":8,"load":{"number":8,"most":12,"why":"it is hot"}}`)
	first.Offer = roomIn(offers("2.3.32", "0123abcd", 12, 12, ""), room(1, "[4,7,9]"))
	w.source.hosts = []cloud.Host{first, second, third, old}
	w.has("the row of one item", words(w.line(home, "issue-room")), "nobody home, attic, shed: 1 item waits for a place, since "+at)
	w.has("the opened row of one item", w.opened("issue-room"), "Full: home with all its 12 places, attic by its memory, shed by its load")

	for when, change := range map[string]func(h *cloud.Host){
		"a machine that is not prime": func(h *cloud.Host) { h.Prime = false },
		"a prime that is gone":        func(h *cloud.Host) { h.Gone = true },
		"a prime that does not serve": func(h *cloud.Host) { h.Serves = false },
	} {
		h := first
		change(&h)
		w.source.hosts = []cloud.Host{h, second}
		if slices.Contains(issuesOf(w.page(home)), "issue-room") {
			t.Errorf("%s says that the factory is short of room", when)
		}
	}
}

func TestAnIssueLeavesActiveOnceTheTroubleIsOver(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	loaded := working(4, "nuc")
	loaded.Offer = roomIn(loaded.Offer, `{"items":1,"since":"2026-12-24T11:02:00Z","full":[4]}`)
	w.source.beat(loaded)
	d := w.desk(home)
	d.is("while an item waits for a place", "document.querySelector('#issue-room') && document.querySelector('.group h2').textContent.startsWith('Issues')")
	d.change(func() { w.source.beat(working(4, "nuc")) })
	if got := d.tick(10 * time.Second); got != "changes page" {
		t.Errorf("once no item waits the page asks for %q", got)
	}
	d.is("once no item waits", "!document.querySelector('#issue-room') && !document.querySelector('#main').innerText.includes('Issues')")
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("with nothing new the page asks for %q", got)
	}
}

func TestAStepThatNoMachineCanDoIsAnIssue(t *testing.T) {
	t.Parallel()
	w := layout(t)
	const why = "no machine can do it: nuc (host 5): it has not got tool quill 1.2: quill is not on the PATH"
	prime, other := working(4, "home"), working(5, "nuc")
	says := func(nowhere string) {
		prime.Offer = json.RawMessage(`{"items":2,"waits":{"sto_waits":"` + why + `","sto_gone":"` + why + `"}` + nowhere + `}`)
		w.source.hosts = []cloud.Host{prime, other}
	}
	says(`,"nowhere":["sto_waits","sto_gone"]`)
	const key = "issue-step-sto_waits"
	w.equal("while no machine can do it, the issues", issuesOf(w.page(home)), key)
	w.issue("while no machine can do it", key, "held", "cannot be done orchestrator sto_waits: Title of sto_waits waits at inking")
	w.has("the open issue", w.opened(key), "Who can mend it the orchestrator Why "+why)
	row := w.line(opens(home, key), key)
	if !strings.Contains(row, `<a class="open-story" href="`+home+`stories?open=sto_waits">Open sto_waits</a>`) {
		t.Errorf("the issue does not lead to its story: %s", row)
	}
	says("")
	w.equal("once a machine can do it, the issues", issuesOf(w.page(home)))
	says(`,"nowhere":["sto_waits"]`)
	w.equal("when it waits again, the issues", issuesOf(w.page(home)), key)
	w.must(w.book.Move("sto_waits", "binned", "", "no", patron))
	w.equal("once the story has ended, the issues", issuesOf(w.page(home)))
}

func TestAFullBacklogIsAnIssueWhileStoriesWaitToGetIn(t *testing.T) {
	t.Parallel()
	w := walled(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.passes("sto_1", "room", "")
	w.equal("with nobody waiting to get in", issuesOf(w.page(home)))
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.finish(w.start("sto_2"), engine.Failed, "one is enough", machine)
	w.issue("with one that waits", "issue-full", "waiting", "full orchestrator idea: 1 story waits to get in at idea, and room comes when one there starts or ends")
	w.create("sto_3", engine.Created{Title: "Haiku"})
	w.issue("with two that wait", "issue-full", "waiting", "full orchestrator idea: 2 stories wait to get in at idea, and room comes when one there starts or ends")
	w.has("the open row", w.opened("issue-full"), "Who can mend it the orchestrator Why one is enough", "What makes room A story at idea starts, ends or is put on hold, or a story finishes.", "First in line Elegy Haiku", "Open the machines")
	w.must(w.book.Move("sto_1", "binned", "", "no", patron))
	w.passes("sto_2", "room", "")
	w.equal("once there was room", issuesOf(w.page(home)))
}

func slowed(t *testing.T, change func(set *engine.Set)) *world {
	t.Helper()
	return laid(t, func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.IssueAfter = engine.Duration(2 * time.Hour)
		set.Queues["monday"] = monday
		steps := set.Workflows["essay"].Steps
		attic := steps["attic"]
		attic.IssueAfter = engine.Duration(3 * time.Hour)
		steps["attic"] = attic
		if change != nil {
			change(set)
		}
	})
}

func TestAQueueOrAParkedStepThatStandsStillIsAnIssueAfterTheTimeTheFactoryGives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := slowed(t, func(set *engine.Set) {
			monday, steps := set.Queues["monday"], set.Workflows["essay"].Steps
			monday.Min = 5
			set.Queues["monday"] = monday
			cellar := steps["cellar"]
			cellar.IssueAfter = engine.Duration(3 * time.Hour)
			steps["cellar"] = cellar
		})
		at := time.Now().UTC().Format("2 Jan 15:04") + " UTC"
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
			w.raise(id)
		}
		w.raise("sto_both", "after:sto_1", "after:sto_2")
		w.raise("sto_next", "after:sto_both")
		w.queued("sto_1", "sto_2")
		w.must(w.book.Move("sto_3", "cellar", "", "no ink", patron))
		w.must(w.book.Move("sto_4", "attic", "", "not now", patron))
		w.equal("at first", issuesOf(w.page(home)))
		time.Sleep(2*time.Hour - time.Second)
		w.equal("a second before the time", issuesOf(w.page(home)))
		time.Sleep(time.Second)
		w.equal("after the time of the queue", issuesOf(w.page(home)), "issue-queue-monday")
		w.issue("two in the queue", "issue-queue-monday", "waiting", "nothing moves operator monday: 2 wait in queue monday, none has moved on since "+at+", and they hold 2 others back")
		w.has("the open queue", w.opened("issue-queue-monday"), "What waits Title of sto_1 Title of sto_2", "Listed after 2h", "Open the queue")
		time.Sleep(time.Hour)
		w.equal("after the time of the step", issuesOf(w.page(home)), "issue-parked-essay-cellar", "issue-queue-monday")
		w.issue("one that is parked", "issue-parked-essay-cellar", "waiting", "nothing moves nobody cellar: 1 waits at cellar of essay, none has moved on since "+at+", and it holds no others back")
		for key, row := range map[string]string{"issue-queue-monday": "queue-monday", "issue-parked-essay-cellar": "s-sto_3"} {
			to := regexp.MustCompile(`<a class="open-story" href="([^"]*)">`).FindStringSubmatch(w.line(opens(home, key), key))
			if to == nil || !strings.Contains(w.line(strings.ReplaceAll(to[1], "&amp;", "&"), row), `class="detail"`) {
				t.Errorf("%s leads to %q, which does not open %s", key, to, row)
			}
		}
		w.apply(func(set *engine.Set) {
			set.People = map[string][]string{"ann": {"patron"}}
			essay := set.Workflows["essay"]
			essay.Steps["porch"] = engine.Step{Gates: [][]string{{"worthy"}}, Pass: "idea"}
			for _, name := range []string{"attic", "cellar"} {
				essay.Steps[name] = engine.Step{Park: true}
			}
		})
		w.equal("without the key", issuesOf(w.page(home)))
		time.Sleep(time.Hour)
	})
}

func TestWhatCostsNothingNowStandsLastInTheOneListOfIssues(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := working(4, "home"), working(5, "nuc")
	second.Serves = false
	crew := func(spare string) []cloud.Agent {
		until := time.Now().Add(time.Hour)
		return []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: "spare", State: cloud.AtLimit, Until: until}, {Name: "spare", Program: "quill", Model: "goose", State: spare, Until: until}}
	}
	check := func(when, issues, last string, rows ...string) {
		t.Helper()
		body := w.page(home)
		w.equal(when+", the groups", headsOf(body), issues, "Actions 0", "Running 0", "Next 0")
		w.equal(when+", the rows", issuesOf(body), rows...)
		w.equal(when+", the tile", countsOf(w.tiles()["Scriptorium"])[1:2], issues)
		if _, tone := markOf(rowsOf(body)[rows[len(rows)-1]]); !strings.HasPrefix(tone, last) {
			t.Errorf("%s: the last row has the mark %q, and not %s", when, tone, last)
		}
	}
	first.Agents = crew(cloud.Working)
	w.source.hosts = []cloud.Host{first, second}
	check("below what slows the work", "Issues 2", "tone-parked", "issue-away-5", "issue-limit-scribe")
	w.source.hosts = []cloud.Host{first}
	check("alone", "Issues 1", "tone-parked", "issue-limit-scribe")
	first.Agents = crew(cloud.AtLimit)
	w.source.hosts = []cloud.Host{first}
	check("once the fallback is at its limit too", "Issues 2", "tone-parked", "issue-limit-scribe", "issue-limit-spare")
	first.Agents, second = crew(cloud.Failing), working(5, "nuc")
	second.Agents, second.Principal = crew(cloud.Working), "bo"
	for does, tone := range map[string]string{"own": "tone-waiting", "work": "tone-parked"} {
		second.Does = does
		w.source.hosts = []cloud.Host{first, second}
		check("while the fallback works only at a machine that does "+does, "Issues 2", "tone-parked", "issue-limit-scribe", "issue-fails-spare")
		if _, badge := markOf(w.line(home, "issue-limit-scribe")); !strings.HasPrefix(badge, tone) {
			t.Errorf("while the fallback works only at a machine that does %s, the limit has the mark %q, and not %s", does, badge, tone)
		}
	}
}

func TestEachIssueSaysWhoCanMendIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const operator, orchestrator, nobody = "the operator", "the orchestrator", "nobody"
		says := func(w *world, when, key, who string) {
			t.Helper()
			closed, detail, _ := strings.Cut(w.line(opens(home, key), key), `<tr class="detail">`)
			w.showsField(when, detail, "Who can mend it", who)
			if got := "the " + whoIn(closed); got != who && whoIn(closed) != who {
				t.Errorf("%s: under Who the closed row of %s says %q, and not %q", when, key, whoIn(closed), who)
			}
		}
		offer := func(more string) json.RawMessage { return json.RawMessage(`{"items":2,` + more + `}`) }
		agent := func(state string) []cloud.Agent {
			return []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: state, Until: time.Now().Add(time.Hour)}}
		}
		w := newWorld(t)
		w.create("sto_1", engine.Created{})
		for _, c := range []struct {
			when, key, who string
			change         func(h *cloud.Host)
		}{
			{"a machine that does not answer", "issue-away-4", operator, func(h *cloud.Host) { h.Gone = true }},
			{"a machine that does not serve", "issue-away-4", orchestrator, func(h *cloud.Host) { h.Serves = false }},
			{"a machine that cannot work", "issue-away-4", orchestrator, func(h *cloud.Host) { h.Offer = offer(`"cannot":"the commit is away"`) }},
			{"without a secret", "issue-lacks-4", operator, func(h *cloud.Host) { h.Offer = offer(`"lacks":{"secret ONE":"it is gone"}`) }},
			{"without a git remote", "issue-lacks-4", operator, func(h *cloud.Host) { h.Offer = offer(`"lacks":{"a git remote of repository loft":"it takes no push"}`) }},
			{"without a secret and a tool", "issue-lacks-4", operator, func(h *cloud.Host) { h.Offer = offer(`"lacks":{"secret ONE":"it is gone","tool quill":"it is old"}`) }},
			{"without a tool", "issue-lacks-4", orchestrator, func(h *cloud.Host) { h.Offer = offer(`"lacks":{"tool quill":"it is old"}`) }},
			{"an agent at its limit", "issue-limit-scribe", nobody, func(h *cloud.Host) { h.Agents = agent(cloud.AtLimit) }},
			{"an agent out of reach", "issue-fails-scribe", operator, func(h *cloud.Host) { h.Agents = agent(cloud.Failing) }},
			{"a step that no machine can do", "issue-step-sto_1", orchestrator, func(h *cloud.Host) { h.Offer = offer(`"waits":{"sto_1":"no machine can do it"},"nowhere":["sto_1"]`) }},
			{"short of room", "issue-room", nobody, func(h *cloud.Host) {
				h.Offer = offer(`"room":{"items":1,"since":"1999-12-31T23:00:00Z","full":[4]}`)
			}},
		} {
			h := working(4, "home")
			c.change(&h)
			w.source.hosts = []cloud.Host{h}
			says(w, c.when, c.key, c.who)
		}

		w = walled(t)
		w.create("sto_1", engine.Created{})
		w.finish(w.start("sto_1"), engine.Failed, "it is full", machine)
		says(w, "a full backlog", "issue-full", orchestrator)

		for start, who := range map[string]string{"person": operator, "orchestrator": orchestrator, "auto": orchestrator} {
			w = slowed(t, func(set *engine.Set) {
				monday := set.Queues["monday"]
				monday.Start, monday.Min = start, 5
				set.Queues["monday"] = monday
			})
			w.raise("sto_1")
			w.queued("sto_1")
			time.Sleep(3 * time.Hour)
			says(w, "a queue with start = "+start, "issue-queue-monday", who)
		}

		waitsFor := []string{engine.ForPerson, engine.ForOrchestrator, engine.ForHold, "", "back"}
		w = slowed(t, func(set *engine.Set) {
			essay := set.Workflows["essay"]
			for _, of := range waitsFor {
				step := engine.Step{Park: true, For: of, IssueAfter: engine.Duration(time.Hour)}
				if of == "back" {
					step.For = ""
					essay.Routes = append(essay.Routes, engine.Route{From: []string{"for-back"}, To: engine.Prior})
				}
				essay.Steps["for-"+of] = step
				essay.Routes = append(essay.Routes, engine.Route{From: []string{"*"}, To: "for-" + of})
			}
			set.Workflows["essay"] = essay
		})
		for _, of := range waitsFor {
			w.raise("sto_" + of)
			w.must(w.book.Move("sto_"+of, "for-"+of, "", "stop", patron))
		}
		time.Sleep(time.Hour)
		w.equal("of the parked steps, those that nobody is asked about", issuesOf(w.page(home)), "issue-parked-essay-for-hold")
		says(w, "a parked step for a hold", "issue-parked-essay-for-hold", nobody)
		time.Sleep(time.Hour)
	})
}

func TestAMessageThatWaitsWithAReasonIsAnIssue(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_90", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
	writes := func() uint64 {
		t.Helper()
		n, err := w.book.WriteMessage("sto_90", "Which one?", engine.Client("ann", ""))
		w.must(err)
		w.must(w.book.GiveMessage(n, "Which one?", machine))
		return n
	}
	becomes := func(n uint64, state, reason string) {
		t.Helper()
		w.must(w.book.MessageBecomes(n, state, time.Now().Add(-3*time.Hour-4*time.Minute-10*time.Second), reason, "", machine))
	}
	limited, short := writes(), writes()
	w.equal("without a reason to wait, the issues", issuesOf(w.page(home)))
	reasons := map[uint64]string{limited: "5 mails went out in this exchange without an answer", short: "the daily quota of Resend is reached, and it is tried again after 2026-12-26 00:00 UTC"}
	for n, reason := range reasons {
		becomes(n, engine.MessageWaits, reason)
		key := fmt.Sprint("issue-message-", n)
		w.issue("a message that waits", key, "waiting", "not sent nobody sto_90: A message to whoever asked for A lamp waits")
		w.has("a message that waits", w.opened(key), "Who can mend it nobody Why "+reason)
		if row := w.line(opens(home, key), key); !strings.Contains(row, `href="`+home+`stories/sto_90"`) {
			t.Errorf("the issue does not lead to the request: %s", row)
		}
		w.shows(home+"stories/sto_90", ": waits", reason)
	}
	for _, reason := range []string{staff.WaitsSwitchedOff, staff.WaitsStopped + ": it bounced", staff.WaitsNotLet + ": the key is wrong"} {
		becomes(limited, engine.MessageWaits, reason)
		w.issue("a message that waits for a person", fmt.Sprint("issue-message-", limited), "waiting", "not sent operator sto_90: A message to whoever asked for A lamp waits")
		w.has("a message that waits for a person", w.opened(fmt.Sprint("issue-message-", limited)), "Who can mend it the operator Why "+reason)
	}
	becomes(limited, engine.MessageSent, "")
	w.equal("after one was sent, the issues", issuesOf(w.page(home)), fmt.Sprint("issue-message-", short))
}

func (w *world) pageOf(person, path string) string {
	w.t.Helper()
	w.notes()
	rec := w.get(path, "Person", person)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("%s of %s answers %d: %s", path, person, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func (w *world) clears(person, key string, seen ...string) (left string) {
	w.t.Helper()
	row := rowsOf(w.pageOf(person, opens(home, key)))[key]
	action, level := html.UnescapeString(between(row, `<form class="filters" method="post" action="`, `"`)), between(row, `name="level" value="`, `"`)
	if action == "" || !strings.Contains(row, ">Clear</button>") {
		w.t.Fatalf("%s cannot clear %s: %s", person, key, row)
	}
	to := atNow
	for _, change := range seen {
		level, to = change, atNow+"?open="+key+"&stays="+key
	}
	r := httptest.NewRequest("POST", action, strings.NewReader(url.Values{"level": {level}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), personKey{}, person)))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != to {
		w.t.Fatalf("the clear of %s is answered %d %s: %s", key, rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	return w.pageOf(person, to)
}

func (w *world) follows() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w.still = true
	go func() {
		defer close(done)
		w.handler.(*pages.Pages).Run(ctx, log.New(w.t.Output(), "", 0))
	}()
	synctest.Wait()
	w.t.Cleanup(func() {
		cancel()
		<-done
		time.Sleep(time.Hour)
	})
}

func elapse(after time.Duration) {
	time.Sleep(after)
	synctest.Wait()
}

func limited(fallback string, at time.Time) []cloud.Agent {
	crew := []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: fallback, State: cloud.AtLimit, Until: at}}
	if fallback != "" {
		crew = append(crew, cloud.Agent{Name: fallback, Program: "quill", Model: "goose", State: cloud.Working})
	}
	return crew
}

func TestWhatIsUnderActionsHasNoRowInIssues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, first := range []string{engine.ForPerson, engine.ForOrchestrator} {
			w := slowed(t, func(set *engine.Set) {
				if first == engine.ForOrchestrator {
					set.Actions = &engine.Actions{First: first}
				}
				monday, steps := set.Queues["monday"], set.Workflows["essay"].Steps
				monday.Start = first
				set.Queues["monday"] = monday
				for _, name := range []string{"attic", "cellar"} {
					steps[name] = engine.Step{Park: true, For: map[string]string{"attic": first, "cellar": engine.ForHold}[name], IssueAfter: engine.Duration(time.Hour)}
				}
			})
			for _, id := range []string{"sto_queue", "sto_attic", "sto_held", "sto_asks", "sto_step"} {
				w.raise(id)
			}
			w.queued("sto_queue")
			w.must(w.book.Move("sto_attic", "attic", "", "no ink", patron))
			w.must(w.book.Move("sto_held", "cellar", "", "not now", patron))
			w.must(w.book.Move("sto_asks", "cellar", "", "not now", patron))
			w.create("sto_mail", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
			mail, err := w.book.WriteMessage("sto_mail", "Which one?", engine.Client("ann", ""))
			w.must(err)
			w.must(w.book.GiveMessage(mail, "Which one?", machine))
			w.must(w.book.MessageBecomes(mail, engine.MessageWaits, time.Now(), "5 mails went out", "", machine))
			host := working(4, "home")
			host.Offer = json.RawMessage(`{"items":2,"waits":{"sto_step":"no machine can do it"},"nowhere":["sto_step"]}`)
			w.source.beat(host)
			time.Sleep(3 * time.Hour)
			step, message, parked := "issue-step-sto_step", fmt.Sprint("issue-message-", mail), "issue-parked-essay-cellar"
			w.equal(first+": before anything is asked", issuesOf(w.page(home)), step, message, parked)

			open := map[string]uint64{}
			for _, id := range []string{"sto_mail", "sto_step", "sto_asks"} {
				open[id], err = w.book.Ask(id, errand, keeper)
				w.must(err)
			}
			body := w.page(home)
			w.equal(first+": while each has an action", issuesOf(body), parked)
			w.has(first+": the step where one of two has an action", words(rowsOf(body)[parked]), "1 waits at cellar of essay")
			w.has(first+": what is under Actions", strings.Join(entriesOf(body), " "), "sto_mail", "sto_step", "sto_asks", "sto_attic", "queue-monday")
			w.equal(first+": the tile", countsOf(w.tiles()["Scriptorium"])[1:2], "Issues 1")

			for _, action := range open {
				w.must(w.book.Reply(action, engine.ReplyDone, "", keeper))
			}
			w.equal(first+": once each is answered", issuesOf(w.page(home)), step, message, parked)
			w.has(first+": the step where none has an action", words(w.line(home, parked)), "2 wait at cellar of essay")
		}
		time.Sleep(time.Hour)
	})
}

func TestAClearedIssueComesBackWhenItsTroubleBeginsAgainOrGetsWorse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		until := time.Now().Add(100 * time.Hour)
		well, silent := working(4, "home"), working(5, "nuc")
		silent.Serves = false
		works, stands, slowed := working(5, "nuc"), working(4, "home"), working(4, "home")
		works.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working}}
		stands.Agents, slowed.Agents = limited("spare", until), limited("", until)
		slows, stops := []cloud.Host{well, silent}, []cloud.Host{silent}
		slow, harmless := []cloud.Host{slowed, works}, []cloud.Host{stands}
		for when, c := range map[string]struct {
			key   string
			first []cloud.Host
			then  [][]cloud.Host
		}{
			"it ended and began again":                        {"issue-away-5", slows, [][]cloud.Host{{well, working(5, "nuc")}, slows}},
			"it stops work now":                               {"issue-away-5", slows, [][]cloud.Host{stops}},
			"it stopped work and only slows it again":         {"issue-away-5", slows, [][]cloud.Host{stops, slows}},
			"it cost nothing and slows work now":              {"issue-limit-scribe", harmless, [][]cloud.Host{slow}},
			"it slowed work, cost nothing and slows it again": {"issue-limit-scribe", slow, [][]cloud.Host{harmless, slow}},
		} {
			w := newWorld(t)
			w.source.beat(c.first...)
			w.follows()
			if left := w.clears("ann", c.key); slices.Contains(issuesOf(left), c.key) {
				t.Errorf("%s: it is not gone once it was cleared", when)
			}
			for _, hosts := range c.then {
				elapse(10 * time.Second)
				w.source.beat(hosts...)
			}
			elapse(10 * time.Second)
			if !slices.Contains(issuesOf(w.page(home)), c.key) {
				t.Errorf("%s: the cleared issue did not come back", when)
			}
		}
	})
}

func TestAClearedIssueStaysAwayWhileItsTroubleIsTheSame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.create("sto_mail", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
		mail, err := w.book.WriteMessage("sto_mail", "Which one?", engine.Client("ann", ""))
		w.must(err)
		w.must(w.book.GiveMessage(mail, "Which one?", machine))
		w.must(w.book.MessageBecomes(mail, engine.MessageWaits, time.Now(), "5 mails went out", "", machine))
		first, second := working(4, "home"), working(5, "nuc")
		calm := first
		first.Offer = roomIn(first.Offer, `{"items":1,"since":"1999-12-31T22:00:00Z","full":[4]}`)
		troubled := []cloud.Host{first, second}
		w.source.beat(troubled...)
		w.follows()
		message := fmt.Sprint("issue-message-", mail)
		w.clears("ann", message)
		w.clears("ann", "issue-room")
		stays := func(when string) {
			t.Helper()
			elapse(10 * time.Second)
			w.equal(when+", the issues", issuesOf(w.page(home)))
		}
		stays("at first")
		w.must(w.book.MessageBecomes(mail, engine.MessageWaits, time.Now(), "the daily quota is reached", "", machine))
		first.Offer = roomIn(calm.Offer, `{"items":3,"since":"1999-12-31T23:00:00Z","full":[4,5]}`)
		w.source.beat(first, second)
		stays("with other words, another number and another machine")

		away := first
		away.Prime = false
		w.source.beat(away, second)
		stays("while no machine is prime")
		w.source.beat(first, second)
		stays("once one is prime again")

		w.source.unseen = errors.New("the database is away")
		w.source.beat(calm, second)
		stays("while nothing can be read")
		w.source.beat(first, second)
		w.source.unseen = nil
		stays("once it can be read again")

		action, err := w.book.Ask("sto_mail", errand, keeper)
		w.must(err)
		stays("while an action is open")
		w.must(w.book.Reply(action, engine.ReplyDone, "", patron))
		stays("once it is answered")
		w.equal("what goes on all the time", issuesOf(w.page(home+"?cleared=1")), message, "issue-room")
	})
}

func TestAnIssueThatGotWorseSinceThePageWasShownIsNotCleared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := working(4, "home")
	first.Agents = limited("spare", time.Now().Add(time.Hour))
	w.source.beat(first)
	w.clears("ann", "issue-limit-scribe")
	w.source.issues = nil
	works := working(5, "nuc")
	works.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working}}
	first.Agents = limited("", time.Now().Add(time.Hour))
	w.source.beat(first, works)
	const stays = "scribe stays: it got worse after the page was shown."
	left := w.clears("ann", "issue-limit-scribe", "0")
	w.equal("after a clear of what cost nothing when it was shown", issuesOf(left), "issue-limit-scribe")
	w.has("the list after it", words(left), stays)
	if next := between(left, `<form id="list-issues"`, "</form>"); strings.Contains(next, "stays") {
		t.Errorf("the next click keeps the line: %s", next)
	}
	w.hides(home, stays)

	shown := w.form(opens(home, "issue-limit-scribe"), "Clear")
	works.Agents, first.Agents = nil, limited("", time.Now().Add(time.Hour))
	w.source.beat(first)
	rec := w.post(shown)
	if to := rec.Header().Get("Location"); to != atNow+"?open=issue-limit-scribe&stays=issue-limit-scribe" {
		t.Fatalf("a clear of what got worse before the server recorded it leads to %q", to)
	}
	w.has("the list after it", words(w.alone(rec.Header().Get("Location"))), stays)
}

func TestClearedIssuesCanBeShownAgainWithWhoCanMendThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, silent := working(4, "home"), working(5, "nuc")
	first.Agents, silent.Serves = limited("spare", time.Now().Add(time.Hour)), false
	w.source.beat(first, silent)
	const turned = `<a href="?cleared=1">Show `
	if body := w.page(home); strings.Contains(body, "cleared</a>") {
		t.Errorf("with nothing cleared there is a link to it: %s", body)
	}
	w.clears("ann", "issue-away-5")
	body := w.clears("ann", "issue-limit-scribe")
	w.equal("with all cleared, the first group", headsOf(body)[:1], "Issues 0")
	w.equal("with all cleared, the rows", issuesOf(body))
	if !strings.Contains(body, turned+"2 cleared</a>") {
		t.Fatalf("there is no link to the cleared issues: %s", body)
	}
	for _, path := range []string{home + "?cleared=1", opens(home+"?cleared=1", "issue-away-5")} {
		body = w.page(path)
		w.equal(path+", the rows", issuesOf(body), "issue-away-5", "issue-limit-scribe")
		w.equal(path+", the first group", headsOf(body)[:1], "Issues 0")
		for key, who := range map[string]string{"issue-away-5": "the orchestrator", "issue-limit-scribe": "nobody"} {
			row := rowsOf(body)[key]
			w.has(key, words(row), "cleared")
			w.has(key, w.openedAt(home+"?cleared=1", key), "Who can mend it "+who)
			if strings.Contains(row, ">Clear</button>") {
				t.Errorf("%s can be cleared again: %s", key, row)
			}
		}
		if !strings.Contains(between(body, `<form id="list-issues"`, "</form>"), `name="cleared" value="1"`) {
			t.Errorf("a row that is opened on %s hides the cleared issues", path)
		}
		if !strings.Contains(body, ">Hide cleared</a>") {
			t.Errorf("%s has no link that hides them again", path)
		}
	}
}

func TestAnIssueKeepsItsIDUntilItsTroubleHasEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	well, silent := working(4, "home"), working(5, "nuc")
	silent.Serves = false
	const key = "issue-away-5"
	id := func(person string) string {
		t.Helper()
		row := rowsOf(w.pageOf(person, home))[key]
		if issueIn(row) == "" {
			t.Fatalf("%s sees no ID: %s", person, row)
		}
		return issueIn(row)
	}
	w.source.beat(well, silent)
	first := id("ann")
	same := func(when, person string) {
		t.Helper()
		if got := id(person); got != first {
			t.Errorf("%s the ID is %s for %s, and was %s", when, got, person, first)
		}
	}
	same("for another member", "bo")
	gone := silent
	gone.Gone = true
	w.source.beat(well, gone)
	same("with other words", "ann")
	stops := gone
	stops.Prime = true
	w.source.beat(stops)
	same("once it stops the work", "ann")
	w.restart()
	same("after a restart", "bo")
	w.source.beat(well, working(5, "nuc"))
	w.equal("once it is over", issuesOf(w.page(home)))
	w.source.beat(well, silent)
	if got := id("ann"); got == first {
		t.Errorf("the same trouble later has the ID %s of the one before", got)
	}
}

func TestAnEndedIssueIsFoundByItsIDItsAddressAndTheListOfTheEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "What iss_00000009 was about"})
	well, silent := working(4, "home"), working(5, "nuc")
	silent.Serves = false
	const list = home + "issues"
	leads := func(when string) {
		t.Helper()
		if !slices.Contains(linksOf(w.page(home)), link{"Ended issues", list}) {
			t.Errorf("%s Active does not lead to the ended issues", when)
		}
	}
	w.source.beat(well)
	leads("without an issue")
	w.shows(list, "No issue has ended in the last 90 days.")
	w.source.beat(well, silent)
	leads("with an issue")
	id := issueIn(w.line(home, "issue-away-5"))
	w.shows(list+"/"+id, "a machine takes no work", "nuc", "not serving", "slows the work", "Began 20")
	w.hides(list+"/"+id, "Ended 20")
	w.clears("ann", "issue-away-5")
	w.source.beat(well)
	w.equal("once it is over, the issues", issuesOf(w.page(home)))
	w.shows(list+"/"+id, "a machine takes no work", "nuc", "not serving", "cleared by ann", "Ended 20")
	if row := rowsOf(w.page(list))[id]; !strings.HasPrefix(words(row), id+" ended nobody nuc: ") || issueIn(row) != id || !slices.Contains(linksOf(row), link{"nuc: not serving: Takes no work, it goes on at home: its serve does not run", list + "/" + id}) {
		t.Errorf("the list of the ended ones has the row %s", row)
	}
	for _, words := range []string{id, "%20" + strings.ToUpper(id) + "+"} {
		if rec := w.get(listed + "?q=" + words); rec.Code != http.StatusFound || rec.Header().Get("Location") != list+"/"+id {
			t.Errorf("a search for %q answers %d and leads to %q", words, rec.Code, rec.Header().Get("Location"))
		}
	}
	w.equal("a search for an ID that no issue has", ids(w.page(listed+"?q=iss_00000009")), "sto_1")
	for _, unknown := range []string{"iss_00000009", "issue-away-5"} {
		if code := w.get(list + "/" + unknown).Code; code != http.StatusNotFound {
			t.Errorf("%s answers %d", unknown, code)
		}
	}
	for range 100 {
		w.source.issues = append(w.source.issues, troubled{cloud.Issue{ID: fmt.Sprintf("iss_%08x", len(w.source.issues)+100), Kind: "room", Began: beaten.Add(-time.Hour), Ended: beaten}, nil})
	}
	if all := w.walked(list); len(all) != 101 || all[0] != id {
		t.Errorf("the pages of the list hold %d issues, and first %q", len(all), all[0])
	}
}

func TestAQuestionGetsTheIssuesThatThePageShows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := slowed(t, func(set *engine.Set) {
			monday := set.Queues["monday"]
			monday.Min = 5
			set.Queues["monday"] = monday
		})
		for _, id := range []string{"sto_1", "sto_2", "sto_attic"} {
			w.raise(id)
		}
		w.queued("sto_1", "sto_2")
		w.must(w.book.Move("sto_attic", "attic", "", "no ink", patron))
		home4, nuc, shed := working(4, "home"), working(5, "nuc"), working(6, "shed")
		home4.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.AtLimit, Until: time.Now().Add(5 * time.Hour)}}
		nuc.Gone, nuc.Serves = true, false
		shed.Offer = json.RawMessage(`{"lacks":{"tool quill":"it is not installed"}}`)
		w.source.hosts = []cloud.Host{home4, nuc, shed}
		question, err := query.Read([]byte(`{"version":1,"parts":{"issues":{"give":["trouble","for"]}}}`))
		w.must(err)
		asked := func() (keys []string) {
			f := &query.Facts{At: time.Now(), Hosts: w.source.hosts, Due: w.book.Due, Reads: func(string) error { return nil }}
			w.book.View(func(applied engine.Applied, state engine.State) { f.Applied, f.State = applied, state })
			line, err := question.Tell().Whole(f)
			w.must(err)
			for _, text := range line.Parts["issues"].Rows {
				var row struct{ ID, Trouble, For string }
				w.must(json.Unmarshal(text, &row))
				if row.Trouble == "" || row.For == "" {
					t.Errorf("an issue is given as %s", text)
				}
				keys = append(keys, row.ID)
			}
			return keys
		}
		early := asked()
		w.equal("the issues at first", early, issuesOf(w.page(home))...)
		time.Sleep(4 * time.Hour)
		late := asked()
		w.equal("the issues four hours later", late, issuesOf(w.page(home))...)
		if len(early) < 3 || len(late) <= len(early) {
			t.Errorf("there are too few issues to compare: %v and %v", early, late)
		}
		time.Sleep(time.Hour)
	})
}
