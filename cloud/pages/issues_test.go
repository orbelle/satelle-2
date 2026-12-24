package pages_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func issuesOf(body string) (keys []string) {
	return slices.DeleteFunc(entriesOf(body), func(key string) bool { return !strings.HasPrefix(key, "issue-") })
}

func (w *world) issue(when, key, tone, want string) {
	w.t.Helper()
	row := w.line(home, key)
	if got := words(row); got != want {
		w.t.Errorf("%s: %s says %q, and not %q", when, key, got, want)
	}
	if !strings.Contains(row, `<span class="dot tone-`+tone+`"`) || !strings.Contains(row, `<span class="badge tone-`+tone+`"`) {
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
		tone        string
	}{
		{"gone", "away", func(h *cloud.Host) {
			h.Gone, h.Serves, h.Seen = true, false, time.Now().Add(-3*time.Hour-4*time.Minute-10*time.Second)
		}, "no answer nuc Takes no work, it goes on at home, attic the machine or its serve is off, or it does not reach the server for 3h 4m",
			"no answer nuc No machine takes work the machine or its serve is off, or it does not reach the server for 3h 4m", "held"},
		{"with no serve", "away", func(h *cloud.Host) { h.Serves = false }, "not serving nuc Takes no work, it goes on at home, attic its serve does not run —",
			"not serving nuc No machine takes work its serve does not run —", "held"},
		{"unable", "away", func(h *cloud.Host) { h.Offer = offer(`,"cannot":"the commit is away"`) }, "cannot work nuc Takes no work, it goes on at home, attic the commit is away —",
			"cannot work nuc No machine takes work the commit is away —", "held"},
		{"without a program", "lacks", func(h *cloud.Host) { h.Offer = offer(`,"lacks":{"tool quill":"it is not installed"}`) },
			"lacks something nuc Has not got tool quill, other machines have it it is not installed —", "lacks something nuc Has not got tool quill, no other machine has it it is not installed —", "held"},
		{"without two secrets", "lacks", func(h *cloud.Host) { h.Offer = offer(`,"lacks":{"secret ONE":"it is gone","secret TWO":"it is old"}`) },
			"lacks something nuc Has not got secret ONE, secret TWO, other machines have them it is gone —", "lacks something nuc Has not got secret ONE, secret TWO, no other machine has them it is gone —", "held"},
	} {
		nuc := working(5, "nuc")
		c.change(&nuc)
		key := "issue-" + c.kind + "-5"
		w.source.hosts = []cloud.Host{home4, nuc, attic}
		w.issue(c.when+" beside others", key, "waiting", c.with)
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
	w.issue("without a thing that nobody has", "issue-lacks-5", "held", "lacks something nuc Has not got secret ONE, tool quill, no other machine has tool quill it is gone —")

	w = newWorld(t)
	w.source.hosts = []cloud.Host{lacks}
	w.shows("/f/", "Actions 0 Issues 1 Running 0")
	w.equal("the views of a factory with an issue", textsOf(viewsOf(w.page(home))), "Active 0 / 0 / 0", "Actions 0", "Stories 0", "Performance 1", "Machines 1", "Members")
	if row := w.line(opens(home, "issue-lacks-5"), "issue-lacks-5"); !strings.Contains(row, `class="detail"`) || strings.Contains(row, "<form") || w.source.about != 0 {
		t.Errorf("an open issue asks for an answer, or for %d acts: %s", w.source.about, row)
	}
}

func TestActiveSaysWhichAgentsAreInTroubleAndWhoTakesOver(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	noon := time.Now().Add(26 * time.Hour)
	until := "until " + noon.UTC().Format("2 Jan 15:04") + " UTC"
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
			[]want{{"issue-limit-scribe", "waiting", "at its limit home , nuc scribe: the fallback spare takes over enough for this week " + until}}},
		{"a stand-in at its limit too", crew{agent("scribe", "spare", limit), agent("spare", "", limit)}, nil,
			[]want{{"issue-limit-scribe", "held", "at its limit home scribe: no other agent can do its work now enough for this week " + until},
				{"issue-limit-spare", "waiting", "at its limit home spare: no work waits for it enough for this week " + until}}},
		{"a stand-in that nobody checked", crew{agent("scribe", "spare", limit), agent("spare", "", unknown)}, nil,
			[]want{{"issue-limit-scribe", "held", "at its limit home scribe: no other agent can do its work now enough for this week " + until}}},
		{"no stand-in", crew{agent("grumbler", "", limit)}, crew{agent("grumbler", "", limit)},
			[]want{{"issue-limit-grumbler", "held", "at its limit home , nuc grumbler: no other agent can do its work now enough for this week " + until}}},
		{"out of reach, where a stand-in does not help", crew{agent("scribe", "spare", fails), agent("spare", "", works)}, nil,
			[]want{{"issue-fails-scribe", "held", "unreachable home scribe: no other agent can do its work now nobody is signed in —"}}},
		{"out of reach on one of two machines", crew{agent("scribe", "", works)}, crew{agent("scribe", "", fails)},
			[]want{{"issue-fails-scribe", "waiting", "unreachable nuc scribe still works at home nobody is signed in —"}}},
		{"at its limit on one and out of reach on the other", crew{agent("scribe", "spare", limit), agent("spare", "", works)}, crew{agent("scribe", "spare", fails), agent("spare", "", works)},
			[]want{{"issue-limit-scribe", "waiting", "at its limit home scribe: the fallback spare takes over enough for this week " + until},
				{"issue-fails-scribe", "waiting", "unreachable nuc scribe: the fallback spare takes over nobody is signed in —"}}},
	} {
		first, second := working(4, "home"), working(5, "nuc")
		first.Agents, second.Agents = c.home, c.nuc
		w.source.hosts = []cloud.Host{first, second}
		var keys []string
		for _, i := range c.want {
			keys = append(keys, i.key)
			w.issue(c.when, i.key, i.tone, i.says)
		}
		w.equal(c.when, issuesOf(w.page(home)), keys...)
	}
	first, second := working(4, "home"), working(5, "nuc")
	first.Agents, second.Agents = crew{agent("scribe", "", fails)}, crew{agent("scribe", "", works)}
	second.Gone = true
	w.source.hosts = []cloud.Host{first, second}
	w.issue("when the machine where it worked is gone", "issue-fails-scribe", "held", "unreachable home scribe: no other agent can do its work now nobody is signed in —")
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
		says               []string
	}{
		{"issue-limit-scribe", home + "agents?open=agent-scribe", "agent-scribe", "Open the agent scribe", []string{"home " + until + long, "nuc " + until + "the week is full", "Fallback spare"}},
		{"issue-lacks-5", home + "machines?open=machine-5", "machine-5", "Open the machine nuc", []string{"Why it has not got secret ONE: " + long, "Load not reported", "Last answered 20"}},
		{"issue-away-7", home + "machines?open=machine-7", "machine-7", "Open the machine attic", []string{"Why the machine or its serve is off, or it does not reach the server", "Last answered 20"}},
	} {
		if closed := w.closed(c.key); strings.Contains(closed, "to the end") {
			t.Errorf("the closed row %s holds the whole reason: %s", c.key, closed)
		}
		w.has(c.key, w.opened(c.key), c.says...)
		row := w.line(opens(home, c.key), c.key)
		if links := linksOf(between(row, `class="opened"`, "</tr>")); len(links) != 0 {
			t.Errorf("%s has the plain links %v", c.key, links)
		}
		to := regexp.MustCompile(`<a class="open-story" href="([^"]*)">([^<]*)</a>`).FindStringSubmatch(row)
		if to == nil || to[1] != c.to || to[2] != c.text {
			t.Fatalf("%s leads to %q, and not to %s", c.key, to, c.to)
		}
		if opened := w.line(to[1], c.row); !strings.Contains(opened, `class="detail"`) {
			t.Errorf("%s does not open %s", to[1], c.row)
		}
	}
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
	since := time.Now().Add(-25*time.Minute - 10*time.Second).UTC().Truncate(time.Second)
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
	w.issue("two full machines", "issue-room", "waiting", "short of room home , nuc 3 items wait for a place, the first since "+at+" Full: home by its disk, nuc by its processors 25m 10s")
	w.has("the open row", w.opened("issue-room"), "Full home by its disk nuc by its processors", "What goes on Work goes on", "Nothing has to be done.", "What would help Another machine or a remote would let more run at once.")
	row := w.line(opens(home, "issue-room"), "issue-room")
	if strings.Contains(row, "<form") || !strings.Contains(row, `<a class="open-story" href="`+home+`machines">Open the machines</a>`) {
		t.Errorf("the open row asks for something, or does not lead to the machines: %s", row)
	}

	third := working(7, "attic")
	third.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"full":"under pressure","pressed":"memory"`)
	old := working(9, "shed")
	old.Offer = json.RawMessage(`{"items":8,"load":{"number":8,"most":12,"why":"it is hot"}}`)
	first.Offer = roomIn(offers("2.3.32", "0123abcd", 12, 12, ""), room(1, "[4,7,9]"))
	w.source.hosts = []cloud.Host{first, second, third, old}
	w.has("the row of one item", words(w.line(home, "issue-room")), "1 item waits for a place, since "+at, "Full: home with all its 12 places, attic by its memory, shed by its load")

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
	w.issue("while no machine can do it", key, "held", "cannot be done — Title of sto_waits waits at inking "+why+" —")
	w.has("the open issue", w.opened(key), "Why "+why)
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
		w.issue("a message that waits", key, "waiting", "not sent — A message to whoever asked for A lamp waits "+reason+" 3h 4m")
		if row := w.line(opens(home, key), key); !strings.Contains(row, `href="`+home+`stories/sto_90"`) {
			t.Errorf("the issue does not lead to the request: %s", row)
		}
		w.shows(home+"stories/sto_90", ": waits", reason)
	}
	becomes(limited, engine.MessageSent, "")
	w.equal("after one was sent, the issues", issuesOf(w.page(home)), fmt.Sprint("issue-message-", short))
}
