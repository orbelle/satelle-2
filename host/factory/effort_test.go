package factory_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

var flagOf = map[string]string{"claude": "--effort", "grok": "--reasoning-effort", "agy": "--effort"}

func TestTheLevelIsTheKeyOrMediumAndIsAlwaysPassedOn(t *testing.T) {
	w := hosttest.NewTrial(t)
	told := hosttest.StandIns(t, nil)
	var text []string
	want := map[string][2]string{}
	for program := range factory.Adapters {
		for _, level := range []string{"", "xhigh"} {
			for _, fallback := range []string{"", "writer"} {
				name, more := program+level+fallback, ""
				if level != "" {
					more += "effort = \"" + level + "\"\n"
				}
				if fallback != "" {
					more += "fallback = \"" + fallback + "\"\n"
				}
				text = append(text, hosttest.AgentText(name, program, "m", more))
				want[name] = [2]string{program, level}
			}
		}
	}
	w.Hires(text...)
	w.ApplyNow()
	for name, c := range want {
		level := c[1]
		if level == "" {
			level = "medium"
		}
		r := w.Asks(name)
		args := told(c[0])
		at := slices.Index(args, flagOf[c[0]])
		if r.Verdict != engine.Passed || r.Effort != level || at < 2 || args[at+1] != level || args[at-2] != "--model" {
			t.Errorf("%s: %+v, started with %q", name, r, args)
		}
	}
}

func TestTheVariableOfAPersonDoesNotReachClaude(t *testing.T) {
	w := hosttest.NewTrial(t)
	told := hosttest.StandIns(t, nil)
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "low")
	for program, want := range map[string]string{"claude": "variable", "grok": "variable low", "agy": "variable low"} {
		w.AskAgent(t.Context(), factory.Agent{Program: program, Model: "m", Effort: "high", Limit: engine.Duration(time.Minute)},
			factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, []string{"CLAUDE_CODE_EFFORT_LEVEL=low"})
		if got := told(program); strings.TrimSpace(got[len(got)-1]) != want {
			t.Errorf("%s has %q", program, got[len(got)-1])
		}
	}
}

func TestCheckRefusesALevelInTheNameOfAModelAndAWrongLevel(t *testing.T) {
	w := hosttest.NewTrial(t)
	for _, c := range []struct{ program, model, more, want string }{
		{"agy", "gemini-helium-high", "", `agents.toml: agents.planner.model is "gemini-helium-high", which ends in the level high: write model = "gemini-helium" with effort = "high"`},
		{"agy", "gemini-helium-high", `effort = "medium"`, `write model = "gemini-helium" with effort = "high"`},
		{"agy", "x-none", "", `write model = "x" with effort = "none"`},
		{"claude", "opus-max", "", `write model = "opus" with effort = "max"`},
		{"grok", "grok-low", "", `write model = "grok" with effort = "low"`},
		{"claude", "x-none", "", ""},
		{"agy", "gemini-helium", `effort = "high"`, ""},
		{"agy", "high", "", ""},
		{"agy", "gemini-high-fast", "", ""},
		{"claude", "m", `effort = "none"`, `agents.toml: agents.planner.effort is "none", and claude takes low, medium, high, xhigh or max`},
		{"grok", "m", `effort = "none"`, `agents.toml: agents.planner.effort is "none", and grok takes low, medium, high, xhigh or max`},
		{"agy", "m", `effort = "huge"`, `agents.toml: agents.planner.effort is "huge", and agy takes none, low, medium, high, xhigh or max`},
	} {
		w.Hires(hosttest.AgentText("planner", c.program, c.model, c.more))
		_, err := factory.Check(w.Root)
		if c.want == "" {
			hosttest.Must(t, err)
			w.ApplyNow()
		} else {
			hosttest.Holds(t, err, c.want)
		}
	}
}

func TestASubstrateFromBeforeGoesOnAsItsNamesSay(t *testing.T) {
	w := hosttest.NewTrial(t)
	told := hosttest.StandIns(t, nil)
	w.Hires(hosttest.AgentText("planner", "agy", "gemini-helium-high", ""))
	commit := hosttest.Git(t, w.Root, "rev-parse", "HEAD")
	set, _, err := w.Load(t.Context(), commit)
	hosttest.Must(t, err)
	_, err = w.Book.Apply(set, hosttest.Ann)
	hosttest.Must(t, err)
	r := w.Asks("planner")
	if args := told("agy"); r.Verdict != engine.Passed || r.Effort != "high" || slices.Contains(args, "--effort") || !slices.Contains(args, "gemini-helium-high") {
		t.Errorf("%+v, started with %q", r, args)
	}
	w.ApplyNow()
	const change = `model = "gemini-helium" with effort = "high"`
	s, err := w.Status(t.Context())
	hosttest.Must(t, err)
	for _, a := range s.Agents {
		if want := map[bool][2]string{true: {"high", change}, false: {"medium", ""}}[a.Name == "planner"]; a.Effort != want[0] || a.Change != want[1] {
			t.Errorf("status says %+v", a)
		}
	}
	said := func() (found []factory.Finding) {
		d := &factory.Examination{F: w.Base()}
		d.Substrate(t.Context(), hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
		for _, n := range d.Findings {
			if strings.HasPrefix(n.What, "level of ") {
				found = append(found, n)
			}
		}
		return found
	}
	if found := said(); len(found) != 1 || found[0] != (factory.Finding{What: "level of agent planner", Works: true, Note: "in agents.toml write " + change}) {
		t.Errorf("doctor says %+v", found)
	}
	w.Hires(hosttest.AgentText("planner", "agy", "gemini-helium", `effort = "high"`))
	w.ApplyNow()
	if found := said(); len(found) != 0 {
		t.Errorf("doctor still says %+v", found)
	}
}

func TestAModelThatTakesNoLevelIsToldApart(t *testing.T) {
	w := hosttest.NewTrial(t)
	const prefix = "the model small does not take the level high: "
	for _, c := range []struct {
		said string
		told bool
	}{
		{"This model does not support the effort parameter.", true},
		{"400: reasoning_effort is not supported", true},
		{"Argument not supported on this model: reasoningEffort", true},
		{"error: unknown option --effort", false},
		{"error: unexpected argument '--reasoning-effort' found", false},
		{"flag provided but not defined: -effort", false},
		{"API Error: 500", false},
		{"You've hit your 5-hour limit, whatever the effort", false},
	} {
		result, err := json.Marshal(map[string]any{"type": "result", "is_error": true, "result": c.said})
		hosttest.Must(t, err)
		for how, end := range map[string]string{
			"in its output": "cat <<'END'\n" + string(result) + "\nEND\nexit 1",
			"as last words": "cat >&2 <<'END'\n" + c.said + "\nEND\nexit 1",
		} {
			hosttest.StandIns(t, map[string]string{"claude": end})
			w.Hires(hosttest.AgentText("planner", "claude", "small", `effort = "high"`))
			w.ApplyNow()
			a, err := w.Agent(t.Context(), "", "planner")
			hosttest.Must(t, err)
			_, err = w.QuestionAgent(t.Context(), "planner", a, factory.Config{}, false)
			hosttest.Must(t, err)
			reason := w.KeptOf("planner").Reason
			if !strings.Contains(reason, c.said) || strings.Contains(reason, prefix+c.said) != c.told || strings.Contains(reason, "does not take the level") != c.told {
				t.Errorf("%q %s: the check says %q", c.said, how, reason)
			}
		}
	}
	hosttest.StandIns(t, map[string]string{"claude": "echo 'no effort here' >&2; exit 1"})
	d := &factory.Examination{F: w.Base()}
	d.Substrate(t.Context(), hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
	if !slices.ContainsFunc(d.Findings, func(n factory.Finding) bool {
		return n.What == "agent coder in child" && strings.Contains(n.Fault, "the model coder-model does not take the level medium: no effort here")
	}) {
		t.Errorf("doctor says %+v", d.Findings)
	}
}

func TestAFallbackHasItsOwnLevel(t *testing.T) {
	for more, want := range map[string]string{`effort = "low"`: "low", "": "medium"} {
		w := hosttest.NewTrial(t)
		w.Hires(hosttest.AgentText("coder", "claude", "m", "effort = \"max\"\nfallback = \"writer\""), hosttest.AgentText("writer", "agy", "other", more))
		w.ApplyNow()
		w.Story("sto_1", "child")
		a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder"}
		who, err := w.Author(t.Context(), a)
		if err != nil || who.Agent != "coder" || who.Effort != "max" {
			t.Errorf("%+v %v", who, err)
		}
		w.Book.View(func(_ engine.Applied, state engine.State) {
			account := engine.Account{Agent: "coder", Program: "claude", Model: "m"}
			state.Limits[account] = engine.Limit{Account: account, Until: time.Now().Add(time.Hour)}
		})
		who, err = w.Author(t.Context(), a)
		if err != nil || who.Agent != "writer" || who.Model != "other" || who.Effort != want {
			t.Errorf("%q: %+v %v", more, who, err)
		}
	}
}

func TestTheModelThatReallyRanIsRead(t *testing.T) {
	w := hosttest.NewTrial(t)
	const spoke = `echo '{"type":"assistant","message":{"model":"%s","content":[]}}'` + "\n"
	const passed = `echo '{"type":"result","structured_output":{"verdict":"passed","reason":"ok"}}'`
	const inWords = `echo '{"type":"result","result":"{\"verdict\":\"passed\",\"reason\":\"ok\"}"}'`
	hosttest.StandIns(t, map[string]string{
		"claude": fmt.Sprintf(spoke, "claude-opus-5-6") + fmt.Sprintf(spoke, "<synthetic>") + passed,
		"grok":   fmt.Sprintf(spoke, "grok-9-fast") + inWords,
	})
	for program, want := range map[string]string{"claude": "claude-opus-5-6", "grok": "grok-9-fast", "agy": ""} {
		r := w.AskAgent(t.Context(), factory.Agent{Program: program, Model: "opus", Effort: "low", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root}, nil)
		if r.Verdict != engine.Passed || r.Model != "opus" || r.Effort != "low" || r.Ran != want {
			t.Errorf("%s: %+v", program, r)
		}
	}
	c := &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: "claude", Effort: "high"}, Exited: true, Answer: factory.Answer{Ran: "claude-opus-5-6"}}
	hosttest.Must(t, os.MkdirAll(w.SessionDir(c.Session), 0o755))
	p, err := c.Recorded(w.Base(), &factory.Loans{})
	hosttest.Must(t, err)
	text, err := json.Marshal(p)
	hosttest.Must(t, err)
	var kept factory.Process
	hosttest.Must(t, json.Unmarshal(text, &kept))
	again, err := kept.Child(w.Base())
	hosttest.Must(t, err)
	defer again.Log.Close()
	if again.Answer.Ran != "claude-opus-5-6" || again.Agent.Effort != "high" {
		t.Errorf("after a handover: %+v %+v", again.Answer, again.Agent)
	}
}

func TestAResultCountsOnlyForItsLevelAndALimitForAll(t *testing.T) {
	now := time.Now()
	high := factory.Agent{Program: "claude", Model: "m", Effort: "high", Limit: engine.Duration(time.Minute)}
	low := high
	low.Effort = "low"
	works := factory.ResultOf("coder", high, engine.Report{Verdict: engine.Passed}, now)
	limited := factory.ResultOf("coder", high, engine.Report{Verdict: engine.Cannot, Limit: &engine.Limit{Until: now.Add(time.Hour)}}, now)
	for _, c := range []struct {
		name  string
		agent factory.Agent
		kept  cloud.Agent
		state string
		fault string
	}{
		{"the same level", high, works, cloud.Working, ""},
		{"another level", low, works, cloud.Unchecked, "it is not checked yet"},
		{"a limit at another level", low, limited, cloud.AtLimit, ""},
	} {
		if n := factory.StateOf("coder", c.agent, c.kept, engine.Limit{}, now); n.State != c.state || n.Effort != c.agent.Effort {
			t.Errorf("%s: %+v", c.name, n)
		}
		var said []host.Step
		w := &host.NewWorker{Steps: host.Steps{Say: func(s host.Step) { said = append(said, s) }}, Home: t.TempDir()}
		w.Judge("coder", c.agent, c.kept, true, "")
		if len(said) != 1 || (said[0].Fault != "") != (c.fault != "") || !strings.Contains(said[0].Fault, c.fault) {
			t.Errorf("%s: it says %+v", c.name, said)
		}
	}
}
