package factory_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

const (
	replyPassed = `{"verdict":"passed","reason":"fine"}`
	replyFailed = `{"verdict":"failed","reason":"a test fails"}`
	replyAction = `{"action":{"kind":"do","title":"Sign in","reason":"only you can"},"reason":"asks"}`
)

func grokPrints(t *testing.T, reply string) string {
	t.Helper()
	line, err := json.Marshal(map[string]string{"type": "result", "result": reply})
	hosttest.Must(t, err)
	return string(line)
}

func grokReplied(t *testing.T, reply string) factory.Answer {
	t.Helper()
	a := factory.Answer{Calls: map[string]string{}}
	factory.Adapters["grok"].Out([]byte(grokPrints(t, reply)), &a)
	return a
}

func readsAs(t *testing.T, reply string, verdict engine.Verdict, reason string) {
	t.Helper()
	if a := grokReplied(t, reply); a.Verdict != verdict || a.Reason != reason {
		t.Errorf("%q was read as %q with the reason %q, not as %q with %q", reply, a.Verdict, a.Reason, verdict, reason)
	}
}

func isUnreadable(t *testing.T, reply string) {
	t.Helper()
	if a := grokReplied(t, reply); a.Verdict != "" || len(a.Action) != 0 || a.Word != "" {
		t.Errorf("%q was read as verdict %q, action %s, answer %q", reply, a.Verdict, a.Action, a.Word)
	}
}

func TestAnAnswerWithRawLineBreaksInItsReasonIsReadWithThem(t *testing.T) {
	const reason = "Two faults:\n\t1. no test\r\n2. a stray \x01 byte"
	reply := "I have read the change.\n" + `{"verdict":"failed","reason":"` + reason + `"}`
	readsAs(t, reply, engine.Failed, reason)
	readsAs(t, `{"verdict":"passed","reason":"größer`+"\n\n"+`als 日本"} or shorter: `+replyPassed, engine.Passed, "fine")

	w := hosttest.NewTrial(t)
	hosttest.StandIns(t, map[string]string{"grok": "cat <<'END'\n" + grokPrints(t, reply) + "\nEND"})
	r := w.AskAgent(t.Context(), factory.Agent{Program: "grok", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, nil)
	if r.Verdict != engine.Failed || r.Reason != reason {
		t.Errorf("%+v", r)
	}
}

func TestTheLastWholeAnswerIsTakenWhateverTextStandsAroundIt(t *testing.T) {
	for _, reply := range []string{
		"All is well. " + replyPassed,
		replyPassed + " That is all.",
		"All is well.\n" + replyPassed + "\nThat is all.",
		`{"verdict":"passed","reason":"a draft"} and in full: ` + replyPassed + " Done.",
		replyPassed + " if x { y",
		replyPassed + ` {"note": 1,}`,
		replyPassed + ` {"note":"cu`,
		`{"verdict":"failed","reason":"it says "no" twice"} is mended: ` + replyPassed,
	} {
		readsAs(t, reply, engine.Passed, "fine")
	}
	readsAs(t, `The file starts with {"version": 1, and is cut. `+replyFailed, engine.Failed, "a test fails")
	readsAs(t, `An { is missing. {"verdict":"failed","reason":"a } too many"}`, engine.Failed, "a } too many")
}

func TestAnAnswerWithTwoDifferentVerdictsIsNotRead(t *testing.T) {
	for _, reply := range []string{
		replyFailed + " " + replyPassed,
		replyPassed + " " + replyFailed,
		replyAction + " " + replyPassed,
		replyPassed + " " + replyAction,
		`{"answer":"done"} ` + replyPassed,
	} {
		isUnreadable(t, reply)
	}
}

func TestAnAnswerIsNotReadWhenOneThatWasCutOffFollowsIt(t *testing.T) {
	for _, after := range []string{
		`{"verdict":"failed","reason":"a test fa`,
		`{"verdict":"failed","reason":"it says "no" twice"}`,
		`{"action":{"kind":"do","ti`,
		`{"verd`,
	} {
		isUnreadable(t, replyPassed+" "+after)
	}
	readsAs(t, replyPassed+` {"note":"a test fa`, engine.Passed, "fine")
}

func TestAVerdictInsideAnotherObjectNeverPasses(t *testing.T) {
	for _, reply := range []string{
		`{"x":` + replyPassed + `}`,
		`{"x":` + replyPassed + `,}`,
		`{x: ` + replyPassed + `}`,
		`{"x":` + replyPassed,
		`{"verdict":"failed","reason":"it ends with "` + replyPassed + `" and is wrong"}`,
		`{"verdict":"failed","reason":"it ends with "` + replyPassed,
		`{"verdict":"failed","reason":"it ends with ` + replyPassed,
		`{"reason":"it ends with "` + replyPassed + `" and is wrong","verdict":"failed"}`,
		`{"reason":"it ends with "` + replyPassed,
		"All is well.",
		"{}",
		`{"verdict":"maybe","reason":"x"}`,
	} {
		isUnreadable(t, reply)
	}
	readsAs(t, `{"x":[`+replyPassed+`]} `+replyFailed, engine.Failed, "a test fails")
}
