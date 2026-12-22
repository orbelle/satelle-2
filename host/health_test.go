package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func TestAC1ASessionThatDidRealWorkCountsAsACheck(t *testing.T) {
	w := newTrial(t)
	w.apply()
	coder, err := w.agent(t.Context(), "coder")
	must(t, err)
	began := time.Now()
	is := func(want bool, state string) {
		t.Helper()
		kept, err := w.checked()
		must(t, err)
		if n := w.agentNow("coder", coder, kept["coder"]); w.due("coder", coder, kept["coder"], began) != want || n.State != state || n.Checked.Before(began) != want {
			t.Errorf("that the agent is due is not %t: %+v", want, n)
		}
	}
	work := func(id, text string, want engine.Verdict) {
		t.Helper()
		must(t, w.Book.Create(id, engine.Created{Title: "a story", Text: text, Repository: "child"}, ann))
		_, err := w.made(t.Context(), id)
		must(t, err)
		r := w.runner(w.perform).Run(t.Context(), engine.Action{Item: id, Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
			Attempt: 1, Revision: w.revision(id), Writes: []string{"parts"}, Source: git(t, w.Root, "rev-parse", "HEAD")})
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

func TestAC2AResultThatIsTooOldIsRecordedOnceAsNotCheckedLately(t *testing.T) {
	w := newTrial(t)
	w.edit(agentsFile, "[agents.coder]", "[agents.coder]\ncheck = \"1m\"")
	git(t, w.Root, "commit", "--quiet", "-am", "Check")
	w.apply()
	coder, err := w.agent(t.Context(), "coder")
	must(t, err)
	var want []checked
	is := func(state, reason string, until time.Time) {
		t.Helper()
		want = append(want, checked{Host: "nuc", Agent: "coder", Program: "claude", Model: "coder-model", State: state, Reason: reason, Until: until})
		for range 3 {
			must(t, w.noteAgents(t.Context(), []cloud.Host{{Machine: "nuc", This: true}}, false))
		}
		events, err := w.store.Read(0)
		must(t, err)
		var got []checked
		for _, e := range events {
			if e.Operation == OpChecked {
				var said checked
				must(t, json.Unmarshal([]byte(e.Evidence), &said))
				got = append(got, said)
			}
		}
		if !slices.EqualFunc(got, want, func(a, b checked) bool {
			same := a.Until.Equal(b.Until)
			a.Until, b.Until = time.Time{}, time.Time{}
			return same && a == b
		}) {
			t.Fatalf("these are recorded: %+v\nand not %+v", got, want)
		}
	}
	age := func(by time.Duration) {
		t.Helper()
		kept, err := w.checked()
		must(t, err)
		n := kept["coder"]
		n.Checked = n.Checked.Add(-by)
		data, err := json.Marshal(map[string]cloud.Agent{"coder": n})
		must(t, err)
		must(t, writeFile(w.runtime(checksFile), string(data)))
	}
	must(t, w.heard("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: "a\x00 fault\n" + strings.Repeat("x", 400)}))
	is(cloud.Failing, "a fault "+strings.Repeat("x", 292), time.Time{})
	age(2 * time.Minute)
	must(t, w.noteAgents(t.Context(), []cloud.Host{{Machine: "nuc", This: true}}, false))
	age(time.Minute)
	is(cloud.Unchecked, "", time.Time{})
	until := time.Now().Add(2 * time.Second)
	must(t, w.heard("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: "enough", Limit: &engine.Limit{Until: until}}))
	is(cloud.AtLimit, "enough", until)
	time.Sleep(time.Until(until))
	is(cloud.Unchecked, "", time.Time{})
}
