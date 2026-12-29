package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) ofLimit(operation, agent string) (found []engine.LimitSaid) {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	for _, e := range events {
		if e.Operation != operation {
			continue
		}
		var said engine.LimitSaid
		must(w.t, json.Unmarshal([]byte(e.Evidence), &said))
		if said.Agent == agent {
			found = append(found, said)
		}
	}
	return found
}

func (w *trial) headNow() (head cloud.Head) {
	head.Sequence, head.Hash = w.Book.Head()
	return head
}

func TestWhenAnAgentAtItsLimitIsAskedAgainAndWhere(t *testing.T) {
	w := newSmall(t)
	w.apply()
	a := Agent{Program: "claude", Model: "m", Limit: engine.Duration(20 * time.Minute), Again: engine.Duration(time.Hour)}
	until := time.Now().Add(100 * time.Hour)
	account := func(name string) engine.Account {
		return engine.Account{Agent: name, Program: "claude", Model: "m"}
	}
	limited := func(name string, named bool) {
		t.Helper()
		must(t, w.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: engine.AtMachine{Account: account(name)}, Until: until, Named: named}, satelle))
	}
	at := func(id int64, name string, change func(*hearing)) hearing {
		h := hearing{cloud.Host{ID: id, Machine: "box", Serves: true}, offer{Items: 1, Has: []string{agentOf(name)}, Lacks: map[string]string{}}}
		if change != nil {
			change(&h)
		}
		return h
	}
	says := func(name string, head cloud.Head, state string, end time.Time) func(*hearing) {
		return func(h *hearing) {
			n := lately{Agent: cloud.Agent{Name: name, Program: "claude", Model: "m", State: state, Until: end, Checked: time.Now().Add(time.Hour)}, Named: true, Head: head, Answered: state == cloud.Working}
			h.offer.Heard = []lately{n}
		}
	}
	look := func(name string, a Agent, after time.Duration, all ...hearing) (asked []int64) {
		t.Helper()
		before := len(w.ofLimit(engine.OpLimitAsked, name))
		must(t, w.noteLimit(name, a, all, time.Now().Add(after)))
		for _, n := range w.ofLimit(engine.OpLimitAsked, name)[before:] {
			asked = append(asked, n.ID)
		}
		return asked
	}
	is := func(what string, got []int64, want ...int64) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: the machines %v are to ask, and not %v", what, got, want)
		}
	}

	limited("timed", true)
	one := at(1, "timed", nil)
	is("before its time", look("timed", a, 59*time.Minute, one))
	is("after its time", look("timed", a, 61*time.Minute, one), 1)
	is("in the same time", look("timed", a, 59*time.Minute, one))
	is("after the time since the last question", look("timed", a, 61*time.Minute, one), 1)
	bare := a
	bare.Again = 0
	is("without the key, before the limit of a session", look("timed", bare, 19*time.Minute, one))
	is("without the key, after the limit of a session", look("timed", bare, 21*time.Minute, one), 1)
	is("after the end", look("timed", a, 101*time.Hour, one))

	limited("unnamed", false)
	is("no end is named", look("unnamed", a, 61*time.Minute, at(1, "unnamed", nil)))

	reports := at(2, "reported", says("reported", cloud.Head{}, cloud.AtLimit, until))
	is("no time of the report is known", look("reported", a, 61*time.Minute, reports))
	must(t, w.noteAgents(t.Context(), nil, false))
	must(t, w.noteAgent(health{ID: 2, Host: "box", Agent: "reported", Program: "claude", Model: "m", State: cloud.AtLimit, Until: until}))
	is("only a machine reports it, before its time", look("reported", a, 59*time.Minute, reports))
	if n := w.ofLimit(engine.OpLimitSaid, "reported"); len(n) != 0 {
		t.Errorf("before its time this is recorded: %+v", n)
	}
	is("only a machine reports it, after its time", look("reported", a, 61*time.Minute, reports), 2)
	if n := w.ofLimit(engine.OpLimitSaid, "reported"); len(n) != 1 || !n[0].Until.Equal(until) || !n[0].Named {
		t.Errorf("this is recorded: %+v", n)
	}

	limited("placed", true)
	never := []hearing{
		at(2, "placed", func(h *hearing) { h.host.Serves = false }),
		at(3, "placed", func(h *hearing) { h.host.Does = "watch" }),
		at(4, "placed", func(h *hearing) { h.offer.Has = nil }),
		at(5, "placed", func(h *hearing) { h.offer.Lacks[agentOf("placed")] = "cannot: Not logged in" }),
		at(6, "placed", func(h *hearing) { h.host.Offer = json.RawMessage(`{"cannot":"it has no factory"}`) }),
		at(7, "placed", func(h *hearing) { h.offer.Absent = []string{"placed"} }),
	}
	is("where none can", look("placed", a, 61*time.Minute, never...))
	all := append(never, at(8, "placed", nil), at(9, "placed", says("placed", w.headNow(), cloud.AtLimit, until)), at(10, "placed", says("placed", w.headNow(), cloud.AtLimit, until)))
	is("one that has asked before comes first", look("placed", a, 61*time.Minute, all...), 9)
	is("the next one", look("placed", a, 61*time.Minute, all...), 10)
	is("the first again", look("placed", a, 61*time.Minute, all...), 9)

	named := map[string]Agent{"placed": a}
	if names := w.absentOf(named); len(names) != 0 {
		t.Errorf("these are named as not installed: %v", names)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	if names := w.absentOf(named); !slices.Equal(names, []string{"placed"}) {
		t.Errorf("without its program these are named as not installed: %v", names)
	}
	t.Setenv("PATH", path)

	early := w.headNow()
	limited("ordered", true)
	ends := func(what string, want int, of hearing) {
		t.Helper()
		must(t, w.noteLimit("ordered", a, []hearing{of}, time.Now()))
		if n := len(w.ofLimit(engine.OpLimitEnded, "ordered")); n != want {
			t.Errorf("%s: %d ends are recorded, and not %d", what, n, want)
		}
	}
	late := w.headNow()
	ends("an answer to a question from before the limit", 0, at(2, "ordered", says("ordered", early, cloud.Working, time.Time{})))
	ends("an answer by another ledger", 0, at(2, "ordered", says("ordered", cloud.Head{Sequence: late.Sequence, Hash: "sha256:other"}, cloud.Working, time.Time{})))
	ends("an answer", 1, at(2, "ordered", says("ordered", late, cloud.Working, time.Time{})))
	must(t, w.noteAgent(health{ID: 3, Host: "box", Agent: "ordered", Program: "claude", Model: "m", State: cloud.AtLimit, Until: until}))
	old := at(3, "ordered", says("ordered", late, cloud.AtLimit, until))
	for _, after := range []time.Duration{0, 61 * time.Minute, 3 * time.Hour} {
		is("a report from before the end", look("ordered", a, after, old))
	}
	if n := len(w.ofLimit(engine.OpLimitSaid, "ordered")); n != 1 {
		t.Errorf("a report from before the end is recorded: %d", n)
	}
	is("a report from after the end", look("ordered", a, 61*time.Minute, at(3, "ordered", says("ordered", w.headNow(), cloud.AtLimit, until))), 3)
}

func atEnd(until time.Time) string {
	return fmt.Sprintf(`echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d}}'`+"\n", until.Unix()) + fails("You've hit your 5-hour limit")
}

func limitedAgents(model, again string) string {
	agent := func(name, model, more string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = %q\nfamily = %q\nlimit = \"5m\"\n%s", name, model, name, more)
	}
	return agent("coder", model, fmt.Sprintf("again = %q\nfallback = \"spare\"\n", again)) + agent("spare", "spare", "")
}

func (w *trial) doneByNow(name string) string {
	w.t.Helper()
	who, err := w.author(w.t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: name})
	must(w.t, err)
	return who.Agent
}

func TestALimitStandsWhenTheAgentDoesNotAnswer(t *testing.T) {
	t.Parallel()
	until := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	signedOut := fails("Not logged in")
	for name, c := range map[string]struct {
		script string
		want   time.Time
	}{
		"the same end":        {atEnd(until), until},
		"an earlier end":      {atEnd(until.Add(-time.Hour)), until},
		"a later end":         {atEnd(until.Add(time.Hour)), until.Add(time.Hour)},
		"another fault":       {fails("API Error: 500"), until},
		"it is not signed in": {signedOut, until},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			model := "stands-" + strings.ReplaceAll(name, " ", "-")
			asked := filepath.Join(t.TempDir(), "asked")
			runsAs(t, model, "echo asked >> "+asked+"\n"+c.script)
			w := newSmall(t)
			w.put(map[string]string{agentsFile: limitedAgents(model, "100ms")})
			w.story("sto_1", "child")
			coder, err := w.agent(t.Context(), "", "coder")
			must(t, err)
			must(t, w.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: engine.AtMachine{Account: engine.Account{Agent: "coder", Program: "claude", Model: model}}, Until: until, Named: true}, satelle))
			here := []cloud.Host{{Machine: "nut", This: true}}
			turn := func() {
				t.Helper()
				must(t, w.learn(t.Context()))
				time.Sleep(2 * coder.again())
				must(t, w.noteAgents(t.Context(), here, false))
				must(t, w.noteLimits(t.Context(), here))
				w.round(time.Now())
				must(t, w.noteLimits(t.Context(), here))
			}
			turn()
			if n := w.agentNow("coder", coder, w.keptOf("coder"), time.Now()); n.State != cloud.AtLimit || !n.Until.Equal(c.want) {
				t.Errorf("it is %+v", n)
			}
			if limit, _ := w.limit("coder", coder); !limit.Until.Equal(c.want) || w.doneByNow("coder") != "spare" {
				t.Errorf("the limit is %+v, and %s does the work", limit, w.doneByNow("coder"))
			}
			times := func() int {
				said, err := os.ReadFile(asked)
				must(t, err)
				return strings.Count(string(said), "asked")
			}
			if n := times(); n != 1 {
				t.Errorf("it was asked %d times", n)
			}
			if c.script != signedOut {
				return
			}
			if o := w.able.offer(nil); !strings.Contains(o.Lacks[agentOf("coder")], "Not logged in") {
				t.Errorf("the machine offers the agent: %+v", o)
			}
			turn()
			if n := times(); n != 1 {
				t.Errorf("where it is not signed in it was asked again: %d", n)
			}
			runsAs(t, model, "echo asked >> "+asked+"\ncat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
			w.able.hears(map[string]bool{"a check": true}, time.Now())
			must(t, w.learn(t.Context()))
			must(t, w.noteLimits(t.Context(), here))
			if who := w.doneByNow("coder"); who != "coder" || !slices.Contains(w.able.offer(nil).Has, agentOf("coder")) {
				t.Errorf("after a check of the machine %s does the work", who)
			}
		})
	}
}

func TestOneMachineAsksAnAgentAtItsLimitAndItsAnswerEndsTheLimitOnAll(t *testing.T) {
	t.Parallel()
	const model, again = "answers-early", 2 * time.Second
	dir := t.TempDir()
	limit, asked := filepath.Join(dir, "limit"), filepath.Join(dir, "asked")
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	write(t, limit, "")
	runsAs(t, model, "pwd >> "+asked+"\nif test -e "+limit+"; then\n"+atEnd(until)+"fi\ncat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.put(map[string]string{agentsFile: limitedAgents(model, again.String())})
	a, b := s.pairOf(w)
	a.serve()
	a.until("the limit is in the ledger", func() bool { return len(a.ofLimit(engine.OpLimitSaid, "coder")) != 0 })
	b.serve()
	b.until("the other machine knows of it", func() bool { return len(b.ofLimit(engine.OpLimitSaid, "coder")) != 0 })
	a.raise("sto_1")
	questions := func() (on []string) {
		data, err := os.ReadFile(asked)
		must(t, err)
		return strings.Fields(string(data))
	}
	settled := func() (asks []engine.LimitSaid, on []string) {
		a.until("what is to be asked is asked", func() bool {
			asks, on = a.ofLimit(engine.OpLimitAsked, "coder"), questions()
			_, _, p := a.probe("coder", Agent{Program: "claude", Model: model})
			n, err := a.Factory.results()
			must(t, err)
			return p.Asked != 0 && n["coder"].Head.Sequence >= p.Asked
		})
		return asks, questions()
	}
	asks, before := settled()
	first := len(asks)
	a.until("it is asked again and again", func() bool { return len(a.ofLimit(engine.OpLimitAsked, "coder")) >= first+2 })
	asks, on := settled()
	if len(on)-len(before) != len(asks)-first {
		t.Errorf("after %d more events it was asked %d more times", len(asks)-first, len(on)-len(before))
	}
	for i, n := range asks[first:] {
		if want := map[int64]string{1: a.Root, 2: b.Root}[n.ID]; on[len(before)+i] != want {
			t.Errorf("machine %d is to ask, and it was asked in %s", n.ID, on[len(before)+i])
		}
	}

	other := lately{Agent: cloud.Agent{Name: "coder", Program: "claude", Model: model, State: cloud.AtLimit, Reason: "enough", Until: until, Checked: time.Now().Add(time.Hour)}, Named: true, Head: b.headNow()}
	text, err := json.Marshal(map[string]lately{"coder": other})
	must(t, err)
	must(t, replaceFile(b.runtime(checksFile), string(text)))
	must(t, os.Remove(limit))
	for _, m := range []*member{a, b} {
		m.until("the limit has ended here", func() bool {
			agents, err := m.agentsNow(t.Context())
			must(t, err)
			return len(m.ofLimit(engine.OpLimitEnded, "coder")) == 1 && !slices.ContainsFunc(agents, func(n cloud.Agent) bool { return n.Name == "coder" && n.State == cloud.AtLimit })
		})
	}
	if who := a.doneByNow("coder"); who != "coder" {
		t.Errorf("%s does the work", who)
	}
	said := len(a.ofLimit(engine.OpLimitSaid, "coder"))
	time.Sleep(again + 2*every)
	if n := len(a.ofLimit(engine.OpLimitSaid, "coder")); n != said || len(a.ofLimit(engine.OpLimitEnded, "coder")) != 1 {
		t.Errorf("the limit is back: it was said %d times, and then %d", said, n)
	}
}
