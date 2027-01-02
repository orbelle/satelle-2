package work_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

func TestASessionThatDidRealWorkCountsAsACheck(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	began := time.Now()
	is := func(want bool, state string) {
		t.Helper()
		kept, err := w.Checked()
		hosttest.Must(t, err)
		if n := w.AgentNow("coder", coder, kept["coder"], time.Now()); w.Due("coder", coder, kept["coder"], began, time.Now()) != want || n.State != state || n.Checked.Before(began) != want {
			t.Errorf("that the agent is due is not %t: %+v", want, n)
		}
	}
	work := func(id, text string, want engine.Verdict) {
		t.Helper()
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: "a story", Text: text, Repository: "child"}, hosttest.Ann))
		_, err := w.Made(t.Context(), id)
		hosttest.Must(t, err)
		r := w.Runner(w.Perform).Run(t.Context(), engine.Action{Item: id, Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
			Attempt: 1, Revision: w.RevisionOf(id), Writes: []string{"parts"}, Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")})
		if r.Verdict != want {
			t.Fatalf("%+v", r)
		}
	}
	is(true, cloud.Unchecked)
	work("sto_1", "behave silent", engine.Cannot)
	is(true, cloud.Unchecked)
	work("sto_2", "a text", engine.Passed)
	is(false, cloud.Working)
}

func TestAResultThatIsTooOldIsRecordedOnceAsNotCheckedLately(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit(factory.AgentsFile, "[agents.coder]", "[agents.coder]\ncheck = \"1m\"")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Check")
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	var want []factory.Health
	is := func(state, reason string, until time.Time) {
		t.Helper()
		want = append(want, factory.Health{Host: "nut", Agent: "coder", Program: "claude", Model: "coder-model", State: state, Reason: reason, Until: until})
		for range 3 {
			hosttest.Must(t, w.NoteAgents(t.Context(), []cloud.Host{{Machine: "nut", This: true}}, false))
		}
		events, err := w.Store.Read(0)
		hosttest.Must(t, err)
		var got []factory.Health
		for _, e := range events {
			if e.Operation == factory.OpChecked {
				var said factory.Health
				hosttest.Must(t, json.Unmarshal([]byte(e.Evidence), &said))
				got = append(got, said)
			}
		}
		if !slices.EqualFunc(got, want, func(a, b factory.Health) bool {
			same := a.Until.Equal(b.Until)
			a.Until, b.Until = time.Time{}, time.Time{}
			return same && a == b
		}) {
			t.Fatalf("these are recorded: %+v\nand not %+v", got, want)
		}
	}
	age := func(by time.Duration) {
		t.Helper()
		kept, err := w.Checked()
		hosttest.Must(t, err)
		n := kept["coder"]
		n.Checked = n.Checked.Add(-by)
		data, err := json.Marshal(map[string]cloud.Agent{"coder": n})
		hosttest.Must(t, err)
		hosttest.Must(t, factory.WriteFile(w.Runtime(factory.ChecksFile), string(data)))
	}
	hosttest.Must(t, w.Heard("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: "a\x00 fault\n" + strings.Repeat("x", 400)}))
	is(cloud.Failing, "a fault "+strings.Repeat("x", 292), time.Time{})
	age(2 * time.Minute)
	hosttest.Must(t, w.NoteAgents(t.Context(), []cloud.Host{{Machine: "nut", This: true}}, false))
	age(time.Minute)
	is(cloud.Unchecked, "", time.Time{})
	until := time.Now().Add(2 * time.Second)
	hosttest.Must(t, w.Heard("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: "enough", Limit: &engine.Limit{Until: until}}))
	is(cloud.AtLimit, "enough", until)
	time.Sleep(time.Until(until))
	is(cloud.Unchecked, "", time.Time{})
}

func TestWhatAHostLearnsOfAnAgentIsACheckAndItsOwnLookAsksNothingAtALimit(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	is := func(state string) time.Time {
		t.Helper()
		w.Able.Forget(factory.AgentOf("coder"))
		hosttest.Must(t, w.Learn(t.Context()))
		kept, err := w.Checked()
		hosttest.Must(t, err)
		if n := w.AgentNow("coder", coder, kept["coder"], time.Now()); n.State != state || !slices.Contains(w.Able.Offer(nil).Has, factory.AgentOf("coder")) {
			t.Errorf("the agent is not %s, or the host does not offer it: %+v %+v", state, n, w.Able.Offer(nil))
		}
		return kept["coder"].Checked
	}
	if is(cloud.Working).IsZero() {
		t.Error("the answer does not count as a check")
	}
	hosttest.Must(t, w.Heard("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: "enough", Limit: &engine.Limit{Until: time.Now().Add(time.Hour)}}))
	before, err := w.Checked()
	hosttest.Must(t, err)
	if !is(cloud.AtLimit).Equal(before["coder"].Checked) {
		t.Error("the agent was asked at its limit")
	}
}

func TestAnAgentThatNoStepUsesIsAskedBeforeItsResultIsOld(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	if coder.Check != 0 {
		t.Fatal("the agent has an interval of its own")
	}
	began := time.Now()
	passed := engine.Report{Verdict: engine.Passed}
	kept := factory.ResultOf("coder", coder, passed, began)
	var asked []time.Duration
	for at := time.Duration(0); at <= 24*time.Hour; at += time.Minute {
		now := began.Add(at)
		if n := w.AgentNow("coder", coder, kept, now); n.State != cloud.Working {
			t.Fatalf("after %s the agent is shown as %+v", at, n)
		}
		if w.Due("coder", coder, kept, began, now) {
			asked = append(asked, at)
			kept = factory.ResultOf("coder", coder, passed, now)
		}
	}
	if want := []time.Duration{6 * time.Hour, 12 * time.Hour, 18 * time.Hour, 24 * time.Hour}; !slices.Equal(asked, want) {
		t.Errorf("the agent was asked after %v and not after %v", asked, want)
	}
	first := func(a factory.Agent, r engine.Report, want time.Duration) {
		t.Helper()
		kept := factory.ResultOf("coder", a, r, began)
		if w.Due("coder", a, kept, began, began.Add(want-time.Minute)) || !w.Due("coder", a, kept, began, began.Add(want)) {
			t.Errorf("after %+v the agent is not due at %s", r, want)
		}
	}
	failed := engine.Report{Verdict: engine.Cannot, Reason: "no sign-in"}
	first(coder, failed, 15*time.Minute)
	coder.Check = engine.Duration(time.Hour)
	first(coder, passed, time.Hour)
	first(coder, failed, time.Hour)
}

func TestTheLaterOfTwoLimitsStands(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	a := factory.Agent{Program: "claude", Model: "m", Limit: engine.Duration(30 * time.Minute)}
	soon, late := now.Add(time.Hour), now.Add(2*time.Hour)
	for _, c := range []struct {
		kept, ledger time.Time
		reason       string
	}{{late, soon, "kept"}, {soon, late, "ledger"}} {
		kept := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Cannot, Reason: "kept", Limit: &engine.Limit{Until: c.kept}}, now)
		if n := factory.StateOf("coder", a, kept, engine.Limit{Until: c.ledger, Reason: "ledger"}, now); n.State != cloud.AtLimit || !n.Until.Equal(late) || n.Reason != c.reason {
			t.Errorf("of %v and %v this stands: %+v", c.kept, c.ledger, n)
		}
	}
}

func TestAnOldAnswerOfAnAgentIsShownAsNotChecked(t *testing.T) {
	start := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	a := factory.Agent{Program: "claude", Model: "m", Limit: engine.Duration(30 * time.Minute)}
	passed := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Passed, Reason: "ok"}, start)
	failed := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Cannot, Reason: "no sign-in"}, start)
	limited := factory.ResultOf("coder", a, engine.Report{Verdict: engine.Cannot, Reason: "enough", Limit: &engine.Limit{Until: start.Add(time.Hour)}}, start)
	const good, bad = 12*time.Hour + 30*time.Minute, time.Hour
	for _, c := range []struct {
		name    string
		kept    cloud.Agent
		after   time.Duration
		state   string
		reason  string
		checked time.Time
	}{
		{"works", passed, time.Minute, cloud.Working, "", start},
		{"works, at the last moment", passed, good - 1, cloud.Working, "", start},
		{"an old result", passed, good, cloud.Unchecked, "", start},
		{"failed", failed, time.Minute, cloud.Failing, "no sign-in", start},
		{"failed, at the last moment", failed, bad - 1, cloud.Failing, "no sign-in", start},
		{"an old failure", failed, bad, cloud.Unchecked, "", start},
		{"not checked yet", cloud.Agent{}, time.Minute, cloud.Unchecked, "", time.Time{}},
		{"a limit that has ended", limited, time.Hour, cloud.Unchecked, "", start},
	} {
		n := factory.StateOf("coder", a, c.kept, engine.Limit{}, start.Add(c.after))
		if n.State != c.state || n.Reason != c.reason || !n.Checked.Equal(c.checked) || !n.Until.IsZero() {
			t.Errorf("%s: %+v", c.name, n)
		}
	}
}

func TestAnAgentIsCheckedAgainWhenAskedFor(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	began := time.Now()
	w.Round(began)
	first := w.KeptOf("coder").Checked
	w.Round(began)
	if again := w.KeptOf("coder").Checked; first.IsZero() || !again.Equal(first) {
		t.Fatalf("with nothing asked for it is checked at %v and %v", first, again)
	}
	asked, err := w.AskAgents()
	hosttest.Must(t, err)
	if host.Answers("coder", coder, w.KeptOf("coder"), asked, time.Now()) {
		t.Error("a result from before counts as the answer")
	}
	w.Round(began)
	second := w.KeptOf("coder")
	if !second.Checked.After(asked) || !host.Answers("coder", coder, second, asked, time.Now()) {
		t.Errorf("it was not asked again: %+v", second)
	}
	w.Round(began)
	if third := w.KeptOf("coder").Checked; !third.Equal(second.Checked) {
		t.Error("it is asked twice for one file")
	}
	hosttest.Must(t, factory.WriteFile(w.Runtime(work.AskedFile), time.Now().Add(time.Hour).Format(time.RFC3339Nano)))
	c, err := w.Config(t.Context())
	hosttest.Must(t, err)
	_, err = w.QuestionAgent(t.Context(), "coder", coder, c, true)
	hosttest.Must(t, err)
	if n := w.KeptOf("coder"); !n.Checked.Equal(second.Checked) {
		t.Errorf("a question that began before the file is kept: %+v", n)
	}
}

func TestALimitOfThisMachineAnswersAndOneOfTheLedgerDoesNot(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	began := time.Now()
	limit := engine.Limit{Account: engine.Account{Agent: "coder", Program: coder.Program, Model: coder.Model}, Until: time.Now().Add(time.Hour), Reason: "enough"}
	hosttest.Must(t, w.Heard("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: "enough", Limit: &limit}))
	before := w.KeptOf("coder")
	asked, err := w.AskAgents()
	hosttest.Must(t, err)
	w.Round(began)
	if n := w.KeptOf("coder"); !n.Checked.Equal(before.Checked) || !host.Answers("coder", coder, n, asked, time.Now()) {
		t.Errorf("at its limit here it is asked, or that is no answer: %+v", n)
	}

	w = hosttest.NewTrial(t)
	w.ApplyNow()
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
	if n := w.AgentNow("coder", coder, cloud.Agent{}, time.Now()); n.State != cloud.AtLimit {
		t.Fatalf("the ledger does not hold the limit: %+v", n)
	}
	w.Round(time.Now())
	if n := w.KeptOf("coder"); !n.Checked.IsZero() {
		t.Fatalf("it is asked at a limit of the ledger with nothing asked for: %+v", n)
	}
	broken := filepath.Join(os.Getenv("STAGE"), "broken")
	hosttest.Write(t, filepath.Join(broken, coder.Model), "please sign in\n")
	defer os.RemoveAll(broken)
	asked, err = w.AskAgents()
	hosttest.Must(t, err)
	w.Round(time.Now())
	n := w.KeptOf("coder")
	if n.State != cloud.Failing || !strings.Contains(n.Reason, "please sign in") || !host.Answers("coder", coder, n, asked, time.Now()) {
		t.Errorf("the fault of this machine is not found: %+v", n)
	}
	w.Round(time.Now())
	if again := w.KeptOf("coder"); !again.Checked.Equal(n.Checked) {
		t.Error("it is asked twice for one file")
	}
}

func TestAnAgentThatSaysNothingUntilItsTimeRunsOutIsAskedOnceMoreUnderLoad(t *testing.T) {
	for name, c := range map[string]struct {
		io   int
		more bool
	}{"under load": {90, true}, "without load": {0, false}} {
		t.Run(name, func(t *testing.T) {
			w := hosttest.SlowAtTimes(t, c.io)
			hosttest.RunsAs(t, hosttest.SlowModel, "exec sleep 300\n")
			agent, err := w.Agent(t.Context(), "", "coder")
			hosttest.Must(t, err)
			config, err := w.Config(t.Context())
			hosttest.Must(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err = w.Factory.Answers(ctx, "coder", agent, config, map[string]factory.Agent{"coder": agent}, time.Now())
			if err == nil || errors.As(err, new(factory.Slowly)) != c.more {
				t.Errorf("that it is asked once more is not %t: %v", c.more, err)
			}
		})
	}
}

func TestAnAgentThatCouldNotRunACommandIsTriedAgainWhileItDoesOtherWork(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	coder, err := w.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	unrun := filepath.Join(os.Getenv("STAGE"), "unrun")
	hosttest.Write(t, filepath.Join(unrun, coder.Model), "")
	defer os.RemoveAll(unrun)
	began := time.Now()
	is := func(when string, lacks bool) {
		t.Helper()
		hosttest.Must(t, w.Learn(t.Context()))
		w.Round(began)
		hosttest.Must(t, w.NoteLacks())
		kept, err := w.Results()
		hosttest.Must(t, err)
		if found := slices.ContainsFunc(w.Lacking(), func(l cloud.Lack) bool { return l.What == factory.CommandsOf("coder") }); found != lacks || kept["coder"].State != cloud.Working {
			t.Errorf("%s the agent is %+v, and this machine lacks %v", when, kept["coder"], w.Lacking())
		}
	}
	reviews := func(after time.Duration) {
		t.Helper()
		kept, err := w.Results()
		hosttest.Must(t, err)
		kept["coder"].Ran.At = kept["coder"].Ran.At.Add(-after)
		data, err := json.Marshal(kept)
		hosttest.Must(t, err)
		hosttest.Must(t, factory.WriteFile(w.Runtime(factory.ChecksFile), string(data)))
		hosttest.Must(t, w.Heard("coder", coder, engine.Report{Verdict: engine.Passed}))
	}
	is("at first", true)
	hosttest.Must(t, os.RemoveAll(unrun))
	reviews(14 * time.Minute)
	is("before its time", true)
	reviews(time.Minute)
	is("once it is mended", false)
	hosttest.Write(t, filepath.Join(unrun, coder.Model), "")
	reviews(5 * time.Hour)
	is("before a good result is old", false)
	reviews(time.Hour)
	is("once a good result is old", true)
}
