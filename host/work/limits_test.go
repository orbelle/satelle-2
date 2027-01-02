package work_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestWhenAnAgentAtItsLimitIsAskedAgainAndWhere(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	a := factory.Agent{Program: "claude", Model: "m", Limit: engine.Duration(20 * time.Minute), Again: engine.Duration(time.Hour)}
	until := time.Now().Add(100 * time.Hour)
	account := func(name string) engine.Account {
		return engine.Account{Agent: name, Program: "claude", Model: "m"}
	}
	limited := func(name string, named bool) {
		t.Helper()
		hosttest.Must(t, w.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: engine.AtMachine{Account: account(name)}, Until: until, Named: named}, factory.Satelle))
	}
	at := func(id int64, name string, change func(*work.Hearing)) work.Hearing {
		h := work.Hearing{Host: cloud.Host{ID: id, Machine: "box", Serves: true}, Offer: factory.Offer{Items: 1, Has: []string{factory.AgentOf(name)}, Lacks: map[string]string{}}}
		if change != nil {
			change(&h)
		}
		return h
	}
	says := func(name string, head cloud.Head, state string, end time.Time) func(*work.Hearing) {
		return func(h *work.Hearing) {
			n := factory.Lately{Agent: cloud.Agent{Name: name, Program: "claude", Model: "m", State: state, Until: end, Checked: time.Now().Add(time.Hour)}, Named: true, Head: head, Answered: state == cloud.Working}
			h.Offer.Heard = []factory.Lately{n}
		}
	}
	look := func(name string, a factory.Agent, after time.Duration, all ...work.Hearing) (asked []int64) {
		t.Helper()
		before := len(w.OfLimit(engine.OpLimitAsked, name))
		hosttest.Must(t, w.NoteLimit(name, a, all, time.Now().Add(after)))
		for _, n := range w.OfLimit(engine.OpLimitAsked, name)[before:] {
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
	hosttest.Must(t, w.NoteAgents(t.Context(), nil, false))
	hosttest.Must(t, w.NoteAgent(factory.Health{ID: 2, Host: "box", Agent: "reported", Program: "claude", Model: "m", State: cloud.AtLimit, Until: until}))
	is("only a machine reports it, before its time", look("reported", a, 59*time.Minute, reports))
	if n := w.OfLimit(engine.OpLimitSaid, "reported"); len(n) != 0 {
		t.Errorf("before its time this is recorded: %+v", n)
	}
	is("only a machine reports it, after its time", look("reported", a, 61*time.Minute, reports), 2)
	if n := w.OfLimit(engine.OpLimitSaid, "reported"); len(n) != 1 || !n[0].Until.Equal(until) || !n[0].Named {
		t.Errorf("this is recorded: %+v", n)
	}

	limited("placed", true)
	never := []work.Hearing{
		at(2, "placed", func(h *work.Hearing) { h.Host.Serves = false }),
		at(3, "placed", func(h *work.Hearing) { h.Host.Does = "watch" }),
		at(4, "placed", func(h *work.Hearing) { h.Offer.Has = nil }),
		at(5, "placed", func(h *work.Hearing) { h.Offer.Lacks[factory.AgentOf("placed")] = "cannot: Not logged in" }),
		at(6, "placed", func(h *work.Hearing) { h.Host.Offer = offertest.Of(`{"cannot":"it has no factory"}`) }),
		at(7, "placed", func(h *work.Hearing) { h.Offer.Absent = []string{"placed"} }),
	}
	is("where none can", look("placed", a, 61*time.Minute, never...))
	all := append(never, at(8, "placed", nil), at(9, "placed", says("placed", w.HeadNow(), cloud.AtLimit, until)), at(10, "placed", says("placed", w.HeadNow(), cloud.AtLimit, until)))
	for range 3 {
		if asked := look("placed", a, 61*time.Minute, all...); len(asked) != 1 || asked[0] < 8 {
			t.Errorf("one machine that can is to ask, and not %v", asked)
		}
	}

	early := w.HeadNow()
	limited("ordered", true)
	ends := func(what string, want int, of work.Hearing) {
		t.Helper()
		hosttest.Must(t, w.NoteLimit("ordered", a, []work.Hearing{of}, time.Now()))
		if n := len(w.OfLimit(engine.OpLimitEnded, "ordered")); n != want {
			t.Errorf("%s: %d ends are recorded, and not %d", what, n, want)
		}
	}
	late := w.HeadNow()
	ends("an answer to a question from before the limit", 0, at(2, "ordered", says("ordered", early, cloud.Working, time.Time{})))
	ends("an answer by another ledger", 0, at(2, "ordered", says("ordered", cloud.Head{Sequence: late.Sequence, Hash: "sha256:other"}, cloud.Working, time.Time{})))
	ends("an answer", 1, at(2, "ordered", says("ordered", late, cloud.Working, time.Time{})))
	hosttest.Must(t, w.NoteAgent(factory.Health{ID: 3, Host: "box", Agent: "ordered", Program: "claude", Model: "m", State: cloud.AtLimit, Until: until}))
	old := at(3, "ordered", says("ordered", late, cloud.AtLimit, until))
	for _, after := range []time.Duration{0, 61 * time.Minute, 3 * time.Hour} {
		is("a report from before the end", look("ordered", a, after, old))
	}
	if n := len(w.OfLimit(engine.OpLimitSaid, "ordered")); n != 1 {
		t.Errorf("a report from before the end is recorded: %d", n)
	}
	is("a report from after the end", look("ordered", a, 61*time.Minute, at(3, "ordered", says("ordered", w.HeadNow(), cloud.AtLimit, until))), 3)
}

func atEnd(until time.Time) string {
	return fmt.Sprintf(`echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d}}'`+"\n", until.Unix()) + hosttest.Fails("You've hit your 5-hour limit")
}

func TestAMachineWithoutTheProgramOfAnAgentAtItsLimitIsNotToAskIt(t *testing.T) {
	path, bin := os.Getenv("PATH"), t.TempDir()
	for _, name := range []string{"claude", "agent.sh"} {
		at, err := filepath.Abs(filepath.Join(hosttest.Stage, "bin", name))
		hosttest.Must(t, err)
		hosttest.Must(t, os.Symlink(at, filepath.Join(bin, name)))
	}
	for _, name := range []string{"sh", "git", "sed", "cat", "sleep", "grep", "ps"} {
		at, err := exec.LookPath(name)
		hosttest.Must(t, err)
		hosttest.Must(t, os.Symlink(at, filepath.Join(bin, name)))
	}
	t.Setenv("PATH", bin)
	w := hosttest.NewSmall(t)
	agent := func(name, program string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = %q\nmodel = \"m\"\nfamily = %q\nlimit = \"5m\"\n", name, program, name)
	}
	w.Put(map[string]string{factory.AgentsFile: agent("here", "claude") + agent("lost", "grok")})
	w.ApplyNow()
	for name, program := range map[string]string{"here": "claude", "lost": "grok"} {
		of := engine.AtMachine{Account: engine.Account{Agent: name, Program: program, Model: "m"}}
		hosttest.Must(t, w.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: of, Until: time.Now().Add(100 * time.Hour), Named: true}, factory.Satelle))
	}
	hosttest.Must(t, w.Learn(t.Context()))
	sent := w.Offer(t.Context())
	o := sent.Said()
	if !slices.Contains(o.Has, factory.AgentOf("here")) || !slices.Contains(o.Has, factory.AgentOf("lost")) {
		t.Fatalf("at their limit the machine offers %v", o.Has)
	}
	is := func(where string, h cloud.Host, want int) {
		t.Helper()
		hosttest.Must(t, w.NoteLimits(t.Context(), []cloud.Host{h}, time.Now().Add(time.Hour)))
		if here, lost := len(w.OfLimit(engine.OpLimitAsked, "here")), len(w.OfLimit(engine.OpLimitAsked, "lost")); here != want || lost != 0 {
			t.Errorf("%s: the agent that is installed was to be asked %d times, and the other one %d times", where, here, lost)
		}
	}
	is("this machine", cloud.Host{Machine: "nut", This: true}, 1)
	t.Setenv("PATH", path)
	is("another machine", cloud.Host{ID: 2, Machine: "box", Serves: true, Offer: sent}, 2)
}

func limitedAgents(model string) string {
	agent := func(name, model, more string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = %q\nfamily = %q\nlimit = \"5m\"\n%s", name, model, name, more)
	}
	return agent("coder", model, "again = \"1h\"\nfallback = \"spare\"\n") + agent("spare", "spare", "")
}

func TestALimitStandsWhenTheAgentDoesNotAnswer(t *testing.T) {
	testutil.Beside(t)
	until := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	signedOut := hosttest.Fails("Not logged in")
	for name, c := range map[string]struct {
		script string
		want   time.Time
	}{
		"the same end":        {atEnd(until), until},
		"an earlier end":      {atEnd(until.Add(-time.Hour)), until},
		"a later end":         {atEnd(until.Add(time.Hour)), until.Add(time.Hour)},
		"another fault":       {hosttest.Fails("API Error: 500"), until},
		"it is not signed in": {signedOut, until},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			hosttest.Virtually(t, func(t *testing.T) {
				model := "stands-" + strings.ReplaceAll(name, " ", "-")
				asked := filepath.Join(t.TempDir(), "asked")
				hosttest.RunsAs(t, model, "echo asked >> "+asked+"\n"+c.script)
				w := hosttest.NewSmall(t)
				w.Put(map[string]string{factory.AgentsFile: limitedAgents(model)})
				w.Story("sto_1", "child")
				coder, err := w.Agent(t.Context(), "", "coder")
				hosttest.Must(t, err)
				hosttest.Must(t, w.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: engine.AtMachine{Account: engine.Account{Agent: "coder", Program: "claude", Model: model}}, Until: until, Named: true}, factory.Satelle))
				here := []cloud.Host{{Machine: "nut", This: true}}
				turn := func() {
					t.Helper()
					hosttest.Must(t, w.Learn(t.Context()))
					hosttest.Must(t, w.NoteAgents(t.Context(), here, false))
					hosttest.Must(t, w.NoteLimits(t.Context(), here, time.Now().Add(coder.AgainAfter())))
					w.Round(time.Now())
					hosttest.Must(t, w.NoteLimits(t.Context(), here, time.Now()))
				}
				turn()
				if n := w.AgentNow("coder", coder, w.KeptOf("coder"), time.Now()); n.State != cloud.AtLimit || !n.Until.Equal(c.want) {
					t.Errorf("it is %+v", n)
				}
				if limit, _ := w.Limit("coder", coder); !limit.Until.Equal(c.want) || w.DoneByNow("coder") != "spare" {
					t.Errorf("the limit is %+v, and %s does the work", limit, w.DoneByNow("coder"))
				}
				times := func() int {
					said, err := os.ReadFile(asked)
					hosttest.Must(t, err)
					return strings.Count(string(said), "asked")
				}
				if n := times(); n != 1 {
					t.Errorf("it was asked %d times", n)
				}
				if c.script != signedOut {
					return
				}
				if o := w.Able.Offer(nil); !strings.Contains(o.Lacks[factory.AgentOf("coder")], "Not logged in") {
					t.Errorf("the machine offers the agent: %+v", o)
				}
				turn()
				if n := times(); n != 1 {
					t.Errorf("where it is not signed in it was asked again: %d", n)
				}
				hosttest.RunsAs(t, model, "echo asked >> "+asked+"\ncat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
				time.Sleep(time.Millisecond)
				w.Able.Hears(map[string]bool{"a check": true}, time.Now())
				hosttest.Must(t, w.Learn(t.Context()))
				hosttest.Must(t, w.NoteLimits(t.Context(), here, time.Now()))
				if who := w.DoneByNow("coder"); who != "coder" || !slices.Contains(w.Able.Offer(nil).Has, factory.AgentOf("coder")) {
					t.Errorf("after a check of the machine %s does the work", who)
				}
			})
		})
	}
}

func TestOneMachineAsksAnAgentAtItsLimitAndItsAnswerEndsTheLimitOnAll(t *testing.T) {
	testutil.Beside(t)
	const model = "answers-early"
	dir := t.TempDir()
	limit, asked := filepath.Join(dir, "limit"), filepath.Join(dir, "asked")
	until := time.Now().Add(100 * time.Hour).Truncate(time.Second)
	hosttest.Write(t, limit, "")
	hosttest.RunsAs(t, model, "pwd >> "+asked+"\nif test -e "+limit+"; then\n"+atEnd(until)+"fi\ncat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.AgentsFile: limitedAgents(model)})
	w.ApplyNow()
	coder := engine.Account{Agent: "coder", Program: "claude", Model: model}
	hosttest.Must(t, w.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: engine.AtMachine{Account: coder}, Until: until, Named: true}, factory.Satelle))
	a := s.Member(w, false)
	_, err := a.Join(t.Context(), a.Server, "")
	hosttest.Must(t, err)
	hosttest.Must(t, a.Send(t.Context()))
	b := s.Member(w.Clone(), false)
	_, err = b.Join(t.Context(), b.Server, "")
	hosttest.Must(t, err)
	if n := len(b.OfLimit(engine.OpLimitSaid, "coder")); n != 1 {
		t.Fatalf("the other machine begins with %d limits in its ledger", n)
	}
	a.ServeNow()
	a.Until("the first machine leads", func() bool { term, may := a.Role.May(); return may && term != 0 })
	b.ServeNow()
	a.RaiseAt("sto_1")
	keptBy := func(m *hosttest.Member) factory.Lately {
		kept, err := m.Factory.Results()
		hosttest.Must(t, err)
		return kept["coder"]
	}
	asks := func(m *hosttest.Member, id int64) {
		t.Helper()
		hosttest.Must(t, a.Book.Note(engine.OpLimitAsked, "", engine.AtMachine{Account: coder, ID: id}, factory.Satelle))
		_, _, p := a.Probe("coder", factory.Agent{Program: "claude", Model: model})
		m.Until("the machine that is named has asked", func() bool { return keptBy(m).Head.Sequence >= p.Asked })
	}
	asks(b, 2)
	asks(a, 1)

	a.Factory.Kept.Lock()
	kept, err := a.Factory.Results()
	hosttest.Must(t, err)
	ahead := kept["coder"]
	ahead.Checked = time.Now().Add(time.Hour)
	kept["coder"] = ahead
	text, err := json.Marshal(kept)
	hosttest.Must(t, err)
	hosttest.Must(t, factory.ReplaceFile(a.Runtime(factory.ChecksFile), string(text)))
	a.Factory.Kept.Unlock()
	hosttest.Must(t, os.Remove(limit))
	asks(b, 2)
	for _, m := range []*hosttest.Member{a, b} {
		m.Until("the limit has ended here", func() bool {
			agents, err := m.AgentsNow(t.Context())
			hosttest.Must(t, err)
			return len(m.OfLimit(engine.OpLimitEnded, "coder")) == 1 && !slices.ContainsFunc(agents, func(n cloud.Agent) bool { return n.Name == "coder" && n.State == cloud.AtLimit })
		})
	}
	if who := a.DoneByNow("coder"); who != "coder" {
		t.Errorf("%s does the work", who)
	}
	a.Until("the agent works where its limit was seen last", func() bool { return keptBy(a).State == cloud.Working })
	on, err := os.ReadFile(asked)
	hosttest.Must(t, err)
	if got, want := strings.Fields(string(on)), []string{b.Root, a.Root, b.Root, a.Root}; !slices.Equal(got, want) {
		t.Errorf("it was asked in %v, and not in %v", got, want)
	}
}
