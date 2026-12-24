package pages_test

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const standing = home + "status"

var (
	aDot   = regexp.MustCompile(`<span class="dot (tone-[a-z]+)" role="img" aria-label="([^"]*)"`)
	aBadge = regexp.MustCompile(`<span class="badge (tone-[a-z]+)">([^<]*)</span>`)
)

func markOf(row string) (dot, badge string) {
	if m := aDot.FindStringSubmatch(row); m != nil {
		dot = m[1] + " " + m[2]
	}
	if m := aBadge.FindStringSubmatch(row); m != nil {
		badge = m[1] + " " + m[2]
	}
	return dot, badge
}

func (w *world) dotted(key, dot, want string) {
	w.t.Helper()
	row := w.line(standing, key)
	if got, _ := markOf(row); got != dot || words(row) != want {
		w.t.Errorf("%s has the dot %q and says %q, and not %q and %q", key, got, words(row), dot, want)
	}
}

func TestStatusShowsEachMachineAndThenEachAgentWithWhatItCanDo(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[0].Seen = time.Now().Add(-2*time.Hour - 10*time.Minute - 10*time.Second)
	until := time.Now().Add(26 * time.Hour)
	agent := func(name, state string) cloud.Agent {
		a := cloud.Agent{Name: name, Program: "quill", Model: "goose", State: state, Checked: beaten}
		if state == cloud.AtLimit {
			a.Until = until
		}
		return a
	}
	hosts := w.source.hosts
	hosts[0].Machine, hosts[1].Machine = "ann-nuc", "ann-attic"
	hosts[0].Offer = offers("2.3.32", "0123abcd", 3, 6, "")
	hosts[0].Agents = []cloud.Agent{agent("scribe", cloud.Working), agent("critic", cloud.Working), agent("spare", cloud.Unchecked), agent("grumbler", cloud.AtLimit)}
	hosts[1].Agents = []cloud.Agent{agent("scribe", cloud.Working), agent("critic", cloud.Unchecked), agent("spare", cloud.Unchecked), agent("grumbler", cloud.AtLimit)}
	body := w.page(standing)
	w.equal("the lists", headsOf(body), "Machines 2", "Agents 4")
	w.equal("the rows", entriesOf(body), "machine-4", "machine-7", "agent-grumbler", "agent-scribe", "agent-critic", "agent-spare")
	w.dotted("machine-4", "tone-running seen", "nuc of ann, takes 3 of 6, limited by processors 2.3.32 prime █ ░░░░░ 1 / 6 2h 10m")
	w.dotted("machine-7", "tone-running seen", "attic of ann, takes 2 of 2 2.3.32 lead ░░ 0 / 2 3h 4m")
	w.dotted("agent-scribe", "tone-running works", "scribe works nuc , attic quill goose")
	w.dotted("agent-critic", "tone-waiting works on some", "critic works on some nuc , attic quill goose")
	w.dotted("agent-spare", "tone-parked not checked yet", "spare not checked yet nuc , attic quill goose")
	if got, want := words(w.line(standing, "agent-grumbler")), "grumbler at its limit until "+until.UTC().Format("2 Jan 15:04")+" UTC nuc , attic quill goose"; got != want {
		t.Errorf("an agent at its limit says %q, and not %q", got, want)
	}
	if strings.Contains(between(body, `<div class="entries">`, `<nav class="labels"`), `method="post"`) {
		t.Error("Status has a form that sets something")
	}
	w.source.hosts = nil
	w.shows(standing, "Machines 0 No machine has been seen yet. Agents 0 No agent is known yet.")
}

func TestWhatIsNotSeenOrCannotWorkStandsFirstOnStatusAsIssuesMarksIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, last := working(4, "home"), working(5, "nuc")
	gone := func(h *cloud.Host) { h.Gone, h.Serves = true, false }
	unable := func(h *cloud.Host) { h.Offer = json.RawMessage(`{"items":2,"cannot":"the commit is away"}`) }
	lacks := func(h *cloud.Host) {
		h.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"lacks":{"tool quill":"it is not installed"}`)
	}
	same := func(when, key, issue, want string) {
		t.Helper()
		dot, badge := markOf(w.line(standing, key))
		theirs, stage := markOf(w.line(home, issue))
		if dot != want || badge != want || theirs != want || stage != want {
			t.Errorf("%s: Status marks it with %q and %q, Issues with %q and %q, and not %q", when, dot, badge, theirs, stage, want)
		}
	}
	for _, c := range []struct {
		when, issue, with, alone string
		change                   func(h *cloud.Host)
	}{
		{"gone", "issue-away-5", "tone-waiting no answer", "tone-held no answer", gone},
		{"unable", "issue-away-5", "tone-waiting cannot work", "tone-held cannot work", unable},
		{"with no serve", "issue-away-5", "tone-waiting not serving", "tone-held not serving", func(h *cloud.Host) { h.Serves = false }},
		{"without a program", "issue-lacks-5", "tone-waiting lacks something", "tone-held lacks something", lacks},
	} {
		h := last
		c.change(&h)
		w.source.hosts = []cloud.Host{first, h}
		w.equal(c.when, entriesOf(w.page(standing)), "machine-5", "machine-4")
		same(c.when+" beside another", "machine-5", c.issue, c.with)
		w.source.hosts = []cloud.Host{h}
		same(c.when+" alone", "machine-5", c.issue, c.alone)
	}

	short, off, away := working(7, "attic"), working(9, "shed"), working(11, "loft")
	lacks(&short)
	gone(&off)
	off.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"stops":true`)
	gone(&away)
	w.source.hosts = []cloud.Host{first, short, off, away}
	w.equal("what is not seen is before what lacks something", entriesOf(w.page(standing)), "machine-9", "machine-11", "machine-7", "machine-4")
	if dot, badge := markOf(w.line(standing, "machine-9")); dot != "tone-parked switched off" || badge != dot {
		t.Errorf("a machine that was switched off has the marks %q and %q", dot, badge)
	}

	satelle := engine.Actor{Name: "satelle", Kind: machine.Kind}
	w.apply(func(set *engine.Set) { set.Remotes = map[string]engine.Remote{"far": {Most: 3, Tries: 1}} })
	w.source.hosts = []cloud.Host{first}
	remote := func(when, want string) {
		t.Helper()
		keys := entriesOf(w.page(standing))
		key := keys[slices.IndexFunc(keys, func(key string) bool { return key != "machine-4" })]
		if dot, badge := markOf(w.line(standing, key)); dot != want || badge != want {
			t.Errorf("%s has the marks %q and %q, and not %q", when, dot, badge, want)
		}
	}
	w.must(w.book.StartRemote("rem_1", "far", "sto_1 waits", satelle))
	remote("a remote that is on its way", "tone-waiting coming")
	w.must(w.book.JoinRemote("rem_1", "host 5", satelle))
	last.Offer = json.RawMessage(`{"items":1,"remote":"rem_1"}`)
	w.source.hosts = []cloud.Host{first, last}
	w.must(w.book.EndRemote("rem_1", engine.Ending{Reason: "it has no work", Idle: true}, satelle))
	remote("a remote that is being stopped", "tone-waiting being stopped")

	agent := func(name, fallback, state string) cloud.Agent {
		a := cloud.Agent{Name: name, Program: "quill", Model: "goose", Fallback: fallback, State: state, Checked: beaten}
		if state == cloud.AtLimit {
			a.Until = time.Now().Add(time.Hour)
		}
		return a
	}
	spare := agent("spare", "", cloud.Working)
	w = newWorld(t)
	for _, c := range []struct {
		when, issue, want string
		scribe            cloud.Agent
	}{
		{"at its limit with a stand-in", "issue-limit-scribe", "tone-parked at its limit", agent("scribe", "spare", cloud.AtLimit)},
		{"at its limit with none", "issue-limit-scribe", "tone-held at its limit", agent("scribe", "", cloud.AtLimit)},
		{"out of reach", "issue-fails-scribe", "tone-held unreachable", agent("scribe", "spare", cloud.Failing)},
	} {
		first, second := working(4, "home"), working(5, "nuc")
		first.Agents = []cloud.Agent{spare, c.scribe}
		w.source.hosts = []cloud.Host{first}
		w.equal(c.when, entriesOf(w.page(standing)), "machine-4", "agent-scribe", "agent-spare")
		same(c.when, "agent-scribe", c.issue, c.want)
		if shown := strings.Contains(words(w.line(standing, "agent-scribe")), " until "); shown != (c.scribe.State == cloud.AtLimit) {
			t.Errorf("%s: it says until when: %t", c.when, shown)
		}
		second.Agents = []cloud.Agent{spare, agent("scribe", "", cloud.Working)}
		w.source.hosts = []cloud.Host{first, second}
		w.equal(c.when+" on one of two machines", entriesOf(w.page(standing)), "machine-4", "machine-5", "agent-spare", "agent-scribe")
		w.has(c.when+" on one of two machines", words(w.line(standing, "agent-scribe")), "scribe works on some home , nuc")
	}
}

func TestARowOfStatusOpensAsOnThePageOfItsKind(t *testing.T) {
	t.Parallel()
	w := busy(t)
	if got, want := w.openedAt(standing, "agent-scribe"), w.openedAt(home+"agents", "agent-scribe"); got != want || got == "" {
		t.Errorf("an agent opens on Status as %q, and on its page as %q", got, want)
	}
	w.source.hosts[0].Machine, w.source.hosts[1].Machine = "ann-nuc", "ann-attic"
	detail := w.line(opens(standing, "machine-4"), "machine-4")
	w.showsField("under its short name", detail, "Name", "ann-nuc")
}
