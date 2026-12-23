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
	"github.com/orbelle/satelle/v2/engine"
)

var flagOf = map[string]string{"claude": "--effort", "grok": "--reasoning-effort", "agy": "--effort"}

func standIns(t *testing.T, ends map[string]string) (told func(program string) []string) {
	t.Helper()
	bin := t.TempDir()
	for program := range adapters {
		end := ends[program]
		if end == "" {
			end = map[string]string{
				"claude": `echo '{"type":"result","structured_output":{"verdict":"passed","reason":"ok"}}'`,
				"grok":   `echo '{"type":"result","result":"{\"verdict\":\"passed\",\"reason\":\"ok\"}"}'`,
				"agy":    `echo '{"event":"result","result":{"structured_output":{"verdict":"passed","reason":"ok"}}}'`,
			}[program]
		}
		path := filepath.Join(bin, program)
		write(t, path, "#!/bin/sh\n{ printf '%s\\n' \"$@\"; echo \"variable $CLAUDE_CODE_EFFORT_LEVEL\"; } > \"$0.told\"\ncat > /dev/null\n"+end+"\n")
		must(t, os.Chmod(path, 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func(program string) []string {
		return strings.Split(strings.TrimSpace(read(t, bin, program+".told")), "\n")
	}
}

func agentText(name, program, model, more string) string {
	return fmt.Sprintf("[agents.%s]\nprogram = %q\nmodel = %q\nfamily = %q\nlimit = \"50s\"\n%s\n", name, program, model, program, more)
}

func (w *trial) hires(more ...string) {
	w.t.Helper()
	text := strings.Join(more, "")
	for _, name := range []string{"planner", "coder", "writer", "reviewer"} {
		if !strings.Contains(text, "[agents."+name+"]") {
			text += agentText(name, "claude", name+"-model", "")
		}
	}
	write(w.t, filepath.Join(w.Root, folder, agentsFile), text)
	git(w.t, w.Root, "commit", "--quiet", "--allow-empty", "-am", "Agents")
}

func (w *trial) asks(name string) engine.Report {
	w.t.Helper()
	a, err := w.agent(w.t.Context(), "", name)
	must(w.t, err)
	return w.ask(w.t.Context(), a, session{id: newUUID(), dir: w.Root, prompt: question}, nil)
}

func TestAC1TheLevelIsTheKeyOrMediumAndIsAlwaysPassedOn(t *testing.T) {
	w := newTrial(t)
	told := standIns(t, nil)
	var text []string
	want := map[string][2]string{}
	for program := range adapters {
		for _, level := range []string{"", "xhigh"} {
			for _, fallback := range []string{"", "writer"} {
				name, more := program+level+fallback, ""
				if level != "" {
					more += "effort = \"" + level + "\"\n"
				}
				if fallback != "" {
					more += "fallback = \"" + fallback + "\"\n"
				}
				text = append(text, agentText(name, program, "m", more))
				want[name] = [2]string{program, level}
			}
		}
	}
	w.hires(text...)
	w.apply()
	for name, c := range want {
		level := c[1]
		if level == "" {
			level = "medium"
		}
		r := w.asks(name)
		args := told(c[0])
		at := slices.Index(args, flagOf[c[0]])
		if r.Verdict != engine.Passed || r.Effort != level || at < 2 || args[at+1] != level || args[at-2] != "--model" {
			t.Errorf("%s: %+v, started with %q", name, r, args)
		}
	}
}

func TestAC1TheVariableOfAPersonDoesNotReachClaude(t *testing.T) {
	w := newTrial(t)
	told := standIns(t, nil)
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "low")
	for program, want := range map[string]string{"claude": "variable", "grok": "variable low", "agy": "variable low"} {
		w.ask(t.Context(), Agent{Program: program, Model: "m", Effort: "high", Limit: engine.Duration(time.Minute)},
			session{id: newUUID(), dir: w.Root, prompt: question}, []string{"CLAUDE_CODE_EFFORT_LEVEL=low"})
		if got := told(program); strings.TrimSpace(got[len(got)-1]) != want {
			t.Errorf("%s has %q", program, got[len(got)-1])
		}
	}
}

func TestAC2CheckAndApplyRefuseALevelInTheNameOfAModel(t *testing.T) {
	w := newTrial(t)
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
	} {
		w.hires(agentText("planner", c.program, c.model, c.more))
		_, checked := Check(w.Root)
		_, applied := w.Apply(t.Context(), ann)
		for what, err := range map[string]error{"check": checked, "apply": applied} {
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("%s of %s with %q: %v", what, c.model, c.more, err)
			}
		}
	}
}

func TestAC2ASubstrateFromBeforeGoesOnAsItsNamesSay(t *testing.T) {
	w := newTrial(t)
	told := standIns(t, nil)
	w.hires(agentText("planner", "agy", "gemini-helium-high", ""))
	commit := git(t, w.Root, "rev-parse", "HEAD")
	set, _, err := w.load(t.Context(), commit)
	must(t, err)
	_, err = w.Book.Apply(set, ann)
	must(t, err)
	r := w.asks("planner")
	if args := told("agy"); r.Verdict != engine.Passed || r.Effort != "high" || slices.Contains(args, "--effort") || !slices.Contains(args, "gemini-helium-high") {
		t.Errorf("%+v, started with %q", r, args)
	}
	if a, err := w.Apply(t.Context(), ann); err != nil || !a.Already {
		t.Errorf("applied again: %+v %v", a, err)
	}
	const change = `model = "gemini-helium" with effort = "high"`
	s, err := w.Status(t.Context())
	must(t, err)
	for _, a := range s.Agents {
		if want := map[bool][2]string{true: {"high", change}, false: {"medium", ""}}[a.Name == "planner"]; a.Effort != want[0] || a.Change != want[1] {
			t.Errorf("status says %+v", a)
		}
	}
	said := func() (found []Finding) {
		d := &doctor{f: w.Factory}
		d.substrate(t.Context(), git(t, w.Root, "rev-parse", "HEAD"))
		for _, n := range d.findings {
			if strings.HasPrefix(n.What, "level of ") {
				found = append(found, n)
			}
		}
		return found
	}
	if found := said(); len(found) != 1 || found[0] != (Finding{What: "level of agent planner", Works: true, Note: "in agents.toml write " + change}) {
		t.Errorf("doctor says %+v", found)
	}
	w.hires(agentText("planner", "agy", "gemini-helium", `effort = "high"`))
	w.apply()
	if found := said(); len(found) != 0 {
		t.Errorf("doctor still says %+v", found)
	}
}

func TestAC3CheckRefusesAWrongLevelAndNamesTheRightOnes(t *testing.T) {
	w := newTrial(t)
	for program, c := range map[string][2]string{
		"claude": {"none", "claude takes low, medium, high, xhigh or max"},
		"grok":   {"none", "grok takes low, medium, high, xhigh or max"},
		"agy":    {"huge", "agy takes none, low, medium, high, xhigh or max"},
	} {
		w.hires(agentText("planner", program, "m", "effort = \""+c[0]+"\""))
		_, err := Check(w.Root)
		holds(t, err, `agents.toml: agents.planner.effort is "`+c[0]+`", and `+c[1])
		_, err = w.Apply(t.Context(), ann)
		holds(t, err, c[1])
	}
}

func TestAC3AModelThatTakesNoLevelIsToldApart(t *testing.T) {
	w := newTrial(t)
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
		must(t, err)
		for how, end := range map[string]string{
			"in its output": "cat <<'END'\n" + string(result) + "\nEND\nexit 1",
			"as last words": "cat >&2 <<'END'\n" + c.said + "\nEND\nexit 1",
		} {
			standIns(t, map[string]string{"claude": end})
			w.hires(agentText("planner", "claude", "small", `effort = "high"`))
			w.apply()
			a, err := w.agent(t.Context(), "", "planner")
			must(t, err)
			_, err = w.question(t.Context(), "planner", a, Config{})
			must(t, err)
			reason := w.keptOf("planner").Reason
			if !strings.Contains(reason, c.said) || strings.Contains(reason, prefix+c.said) != c.told || strings.Contains(reason, "does not take the level") != c.told {
				t.Errorf("%q %s: the check says %q", c.said, how, reason)
			}
		}
	}
	standIns(t, map[string]string{"claude": "echo 'no effort here' >&2; exit 1"})
	d := &doctor{f: w.Factory}
	d.substrate(t.Context(), git(t, w.Root, "rev-parse", "HEAD"))
	if !slices.ContainsFunc(d.findings, func(n Finding) bool {
		return n.What == "agent coder in child" && strings.Contains(n.Fault, "the model coder-model does not take the level medium: no effort here")
	}) {
		t.Errorf("doctor says %+v", d.findings)
	}
}

func TestAC4AFallbackHasItsOwnLevel(t *testing.T) {
	for more, want := range map[string]string{`effort = "low"`: "low", "": "medium"} {
		w := newTrial(t)
		w.hires(agentText("coder", "claude", "m", "effort = \"max\"\nfallback = \"writer\""), agentText("writer", "agy", "other", more))
		w.apply()
		w.story("sto_1", "child")
		a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder"}
		who, err := w.author(t.Context(), a)
		if err != nil || who.Agent != "coder" || who.Effort != "max" {
			t.Errorf("%+v %v", who, err)
		}
		w.Book.View(func(_ engine.Applied, state engine.State) {
			account := engine.Account{Agent: "coder", Program: "claude", Model: "m"}
			state.Limits[account] = engine.Limit{Account: account, Until: time.Now().Add(time.Hour)}
		})
		who, err = w.author(t.Context(), a)
		if err != nil || who.Agent != "writer" || who.Model != "other" || who.Effort != want {
			t.Errorf("%q: %+v %v", more, who, err)
		}
	}
}

func TestAC5TheModelThatReallyRanIsRead(t *testing.T) {
	w := newTrial(t)
	const spoke = `echo '{"type":"assistant","message":{"model":"%s","content":[]}}'` + "\n"
	const passed = `echo '{"type":"result","structured_output":{"verdict":"passed","reason":"ok"}}'`
	const inWords = `echo '{"type":"result","result":"{\"verdict\":\"passed\",\"reason\":\"ok\"}"}'`
	standIns(t, map[string]string{
		"claude": fmt.Sprintf(spoke, "claude-opus-5-6") + fmt.Sprintf(spoke, "<synthetic>") + passed,
		"grok":   fmt.Sprintf(spoke, "grok-9-fast") + inWords,
	})
	for program, want := range map[string]string{"claude": "claude-opus-5-6", "grok": "grok-9-fast", "agy": ""} {
		r := w.ask(t.Context(), Agent{Program: program, Model: "opus", Effort: "low", Limit: engine.Duration(time.Minute)}, session{id: newUUID(), dir: w.Root}, nil)
		if r.Verdict != engine.Passed || r.Model != "opus" || r.Effort != "low" || r.Ran != want {
			t.Errorf("%s: %+v", program, r)
		}
	}
	c := &child{session: newUUID(), agent: Agent{Program: "claude", Effort: "high"}, exited: true, answer: answer{ran: "claude-opus-5-6"}}
	must(t, os.MkdirAll(w.sessionDir(c.session), 0o755))
	p, err := c.recorded(w.Factory, &loans{})
	must(t, err)
	text, err := json.Marshal(p)
	must(t, err)
	var kept process
	must(t, json.Unmarshal(text, &kept))
	again, err := kept.child(w.Factory)
	must(t, err)
	defer again.log.Close()
	if again.answer.ran != "claude-opus-5-6" || again.agent.Effort != "high" {
		t.Errorf("after a handover: %+v %+v", again.answer, again.agent)
	}
}

func TestAC3AResultCountsOnlyForItsLevelAndALimitForAll(t *testing.T) {
	now := time.Now()
	high := Agent{Program: "claude", Model: "m", Effort: "high", Limit: engine.Duration(time.Minute)}
	low := high
	low.Effort = "low"
	works := resultOf("coder", high, engine.Report{Verdict: engine.Passed}, now)
	limited := resultOf("coder", high, engine.Report{Verdict: engine.Cannot, Limit: &engine.Limit{Until: now.Add(time.Hour)}}, now)
	for _, c := range []struct {
		name  string
		agent Agent
		kept  cloud.Agent
		state string
		fault string
	}{
		{"the same level", high, works, cloud.Working, ""},
		{"another level", low, works, cloud.Unchecked, "it is not checked yet"},
		{"a limit at another level", low, limited, cloud.AtLimit, ""},
	} {
		if n := stateOf("coder", c.agent, c.kept, engine.Limit{}, now); n.State != c.state || n.Effort != c.agent.Effort {
			t.Errorf("%s: %+v", c.name, n)
		}
		var said []Step
		w := &newWorker{steps: steps{say: func(s Step) { said = append(said, s) }}, home: t.TempDir()}
		w.judge("coder", c.agent, c.kept, true)
		if len(said) != 1 || (said[0].Fault != "") != (c.fault != "") || !strings.Contains(said[0].Fault, c.fault) {
			t.Errorf("%s: it says %+v", c.name, said)
		}
	}
}
