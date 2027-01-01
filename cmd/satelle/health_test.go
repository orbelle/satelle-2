package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *world) checks(model string) int {
	return strings.Count(w.read("checks"), " "+model+"\n")
}

func (w *world) checkedAgain(model string, times int) {
	w.t.Helper()
	most := w.checks(model) + times
	w.until(model+" is checked again", func() bool { return w.checks(model) >= most })
}

func (w *world) breaks(model, text string) {
	w.t.Helper()
	w.write(filepath.Join(w.stage, "broken", model), text)
}

func (w *world) repair(model string) {
	w.t.Helper()
	w.must(os.Remove(filepath.Join(w.stage, "broken", model)))
}

type record struct{ Agent, Program, Model, State, Reason string }

func (w *world) records(agent string) (found []record) {
	w.t.Helper()
	for _, e := range w.entries("", "host.checked") {
		var said record
		w.must(json.Unmarshal(e.Evidence, &said))
		if said.Agent == agent {
			found = append(found, said)
		}
	}
	return found
}

func (w *world) agent(name string) cloud.Agent {
	w.t.Helper()
	agents := w.status().Agents
	i := slices.IndexFunc(agents, func(a cloud.Agent) bool { return a.Name == name })
	if i < 0 {
		w.t.Fatalf("status has no agent %s: %+v", name, agents)
	}
	return agents[i]
}

func TestServeAsksEachAgentWhenItStartsAndThenAtItsInterval(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", "[agents.coder]\ncheck = \"2s\"")
	w.serve()
	w.until("the coder is asked again and again", func() bool { return w.checks("coder-model") >= 3 })
	for _, model := range []string{"planner-model", "writer-model", "reviewer-model"} {
		if n := w.checks(model); n != 1 {
			t.Errorf("%s was asked %d times", model, n)
		}
	}
	w.stop()
}

func TestACheckTakesNoPlaceFromAStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1",
		"agents.toml", "limit = \"60s\"", mayBeHeld+"\nat_once = 1\ncheck = \"1s\"",
		"agents.toml", "[agents.writer]", "[agents.writer]\ncheck = \"1s\"")
	hold := filepath.Join(w.stage, "hold", "coder-model")
	planning, coding := filepath.Join(w.stage, "pause-plan"), filepath.Join(w.stage, "pause-code")
	w.write(planning, "")
	w.write(coding, "")
	w.serve()
	w.until("the machine has passed its check", func() bool { return w.checks("coder-model") != 0 && len(w.status().Unpassed) == 0 })
	var id string
	beside := func(what, session string, starts func()) {
		t.Helper()
		w.write(hold, "")
		w.checkedAgain("coder-model", 1)
		last := w.agent("coder").Checked
		starts()
		w.until(what, func() bool { return strings.Contains(w.read("notes"), "begin "+id+" "+session+" ") })
		if !w.agent("coder").Checked.Equal(last) {
			t.Fatalf("it came to this only after the open check had ended: %s", what)
		}
		w.must(os.Remove(hold))
		w.until("the open check has ended", func() bool { return !w.agent("coder").Checked.Equal(last) })
	}
	beside("the story gets the one place", "agy", func() { id = w.story("Part one", part("one", "2", "2")) })
	beside("the agent works on the story", "claude", func() { w.must(os.Remove(planning)) })
	before := w.checks("coder-model")
	w.checkedAgain("writer-model", 3)
	if n := w.checks("coder-model"); n != before {
		t.Errorf("the agent was asked %d times while all the sessions that it may have were open", n-before)
	}
	w.must(os.Remove(coding))
	w.at("done", id)
	w.checkedAgain("coder-model", 1)
	w.stop()
}

func TestAnAgentAtItsLimitIsAskedAgainBeforeTheEndThatItNamed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		limit, more string
		again       time.Duration
	}{
		"with a time for it": {"60s", "\nagain = \"3s\"", 3 * time.Second},
		"without one":        {"4s", "", 4 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "agents.toml", "limit = \"60s\"", "limit = \""+c.limit+"\"\ncheck = \"1s\""+c.more)
			until := time.Now().Add(time.Hour).Truncate(time.Second)
			w.limit("coder-model", fmt.Sprint(until.Unix()))
			w.serve()
			w.until("the agent is asked twice more", func() bool { return w.checks("coder-model") >= 3 })
			asked := w.checks("coder-model")
			var last time.Time
			for _, e := range w.entries("", "") {
				var said struct{ Agent string }
				if e.Did != "host.checked" && e.Did != "limit.asked" {
					continue
				}
				w.must(json.Unmarshal(e.Evidence, &said))
				if said.Agent != "coder" {
					continue
				}
				at, err := time.Parse(time.RFC3339Nano, e.At)
				w.must(err)
				if e.Did == "limit.asked" {
					if asked--; at.Before(last.Add(c.again)) {
						t.Errorf("it is to be asked at %s, and the time before was %s", at, last)
					}
				}
				last = at
			}
			if asked > 1 {
				t.Errorf("it was asked %d times more than the ledger says", asked-1)
			}
			if got := w.agent("coder"); got.State != cloud.AtLimit || !got.Until.Equal(until) || !strings.Contains(got.Reason, "You've hit your 5-hour limit") {
				t.Errorf("the limit is shown as %+v", got)
			}
			w.unlimit("coder-model")
			w.until("the agent works", func() bool { return w.agent("coder").State == cloud.Working })
			if !time.Now().Before(until) {
				t.Error("that was after the end that it named")
			}
			w.stop()
		})
	}
}

func TestOnlyAChangeOfStateIsRecorded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", "[agents.coder]\ncheck = \"1s\"")
	recorded := func(n int) {
		t.Helper()
		w.until(fmt.Sprintf("%d changes are recorded", n), func() bool { return len(w.records("coder")) >= n })
		w.checkedAgain("coder-model", 2)
	}
	w.serve()
	recorded(1)
	w.breaks("coder-model", "the first fault")
	recorded(2)
	w.breaks("coder-model", "the second fault")
	w.checkedAgain("coder-model", 2)
	w.repair("coder-model")
	recorded(3)
	w.stop()
	w.serve()
	w.checkedAgain("coder-model", 2)
	time.Sleep(time.Second)
	got := w.records("coder")
	if len(got) != 3 || got[0].State != cloud.Working || got[1].State != cloud.Failing || got[2].State != cloud.Working ||
		!strings.Contains(got[1].Reason, "the first fault") || got[1].Program != "claude" || got[1].Model != "coder-model" {
		t.Errorf("these are recorded: %+v", got)
	}
	if out := w.ok("log"); !strings.Contains(out, "machine.checked coder on ") || !strings.Contains(out, " "+cloud.Failing+" ") {
		t.Errorf("the log does not say what was recorded:\n%s", out)
	}
	w.stop()
}

func TestNoSecretIsInTheResultOfACheck(t *testing.T) {
	t.Parallel()
	const value = "ann-and-her-long-phrase"
	w := newWorld(t, "agents.toml", "[agents.coder]", "[agents.coder]\nsign_in = [\"TRIAL_LOGIN\"]")
	w.env = append(w.env, "TRIAL_LOGIN="+value)
	w.breaks("coder-model", "refused "+value)
	w.serve()
	w.until("the fault is recorded", func() bool { return len(w.records("coder")) == 1 })
	if got := w.records("coder")[0].Reason; !strings.Contains(got, "refused [hidden]") {
		t.Errorf("the reason is %q", got)
	}
	w.stop()
	for _, at := range []string{w.path("runtime"), filepath.Join(w.stage, "serve.log")} {
		w.must(filepath.WalkDir(at, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), value) {
				t.Errorf("%s holds the secret", path)
			}
			return err
		}))
	}
}

func TestStatusShowsAnAgentThatIsNotWorkingAndDoctorChecksAll(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	w.breaks("coder-model", "nobody is signed in")
	w.serve()
	w.until("every agent is checked", func() bool {
		return !slices.ContainsFunc(w.status().Agents, func(a cloud.Agent) bool { return a.State == cloud.Unchecked })
	})
	_, shown, _ := strings.Cut(w.ok("status"), "agents not working\n")
	line, _, _ := strings.Cut(shown, "\n")
	for _, want := range []string{"coder", cloud.Failing, "nobody is signed in", "checked 2", "satelle doctor"} {
		if !strings.Contains(line, want) {
			t.Errorf("status does not say %q: %s", want, shown)
		}
	}
	for _, name := range []string{"planner", "writer", "reviewer"} {
		if strings.Contains(shown, name) {
			t.Errorf("status names %s, which works:\n%s", name, shown)
		}
	}
	w.repair("coder-model")
	before := w.checks("coder-model")
	var found []factory.Finding
	w.json(&found, "doctor")
	for _, name := range []string{"planner", "coder", "writer", "reviewer"} {
		if !slices.ContainsFunc(found, func(f factory.Finding) bool { return f.What == "agent "+name+" in child" && f.Works }) {
			t.Errorf("doctor does not say that %s works: %+v", name, found)
		}
	}
	if n := w.checks("coder-model"); n != before+2 || w.agent("coder").State != cloud.Failing {
		t.Errorf("the agent was asked %d times, and not by doctor alone in two repositories", n-before)
	}
	w.stop()
}

func (w *world) doctor() (found map[string]factory.Finding, text string) {
	w.t.Helper()
	out, _ := w.command("doctor", "--json").Output()
	var all []factory.Finding
	w.must(json.Unmarshal(out, &all))
	found = map[string]factory.Finding{}
	for _, n := range all {
		found[n.What] = n
	}
	text, _ = w.run("doctor")
	return found, text
}

func TestDoctorAndStatusUseTheSameWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.breaks("planner-model", "nobody is signed in")
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	w.limit("coder-model", fmt.Sprint(until.Unix()))
	w.serve()
	w.until("every agent is checked", func() bool {
		return !slices.ContainsFunc(w.status().Agents, func(a cloud.Agent) bool { return a.State == cloud.Unchecked })
	})
	w.stop()
	found, text := w.doctor()
	status := w.ok("status")
	words := map[string]string{"planner": cloud.Failing, "coder": cloud.AtLimit + " until " + clock(until), "writer": cloud.Working, "reviewer": cloud.Working}
	for _, a := range w.status().Agents {
		n := found["agent "+a.Name+" in child"]
		if n.State != a.State || !n.Until.Equal(a.Until) || n.Works != (a.State == cloud.Working) {
			t.Errorf("status says %+v, and doctor %+v", a, n)
		}
		if want := "agent " + a.Name + " in child: " + words[a.Name]; !strings.Contains(text, want) {
			t.Errorf("doctor does not say %q:\n%s", want, text)
		}
		if a.State != cloud.Working && !strings.Contains(status, words[a.Name]) {
			t.Errorf("status does not say %q:\n%s", words[a.Name], status)
		}
	}
}

func TestDoctorDoesNotAskAnAgentAtItsLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	w.limit("coder-model", fmt.Sprint(until.Unix()))
	is := func(when string, asked int) {
		t.Helper()
		before := w.checks("coder-model")
		out, err := w.run("doctor")
		if n := w.checks("coder-model") - before; err == nil || n != asked {
			t.Errorf("%s doctor asked the agent %d times and not %d: %v", when, n, asked, err)
		}
		for _, where := range []string{"child", "factory"} {
			want := "fault  agent coder in " + where + ": at its limit until " + clock(until) + ": claude: You've hit your 5-hour limit"
			_, after, ok := strings.Cut(out, want)
			_, fix, _ := strings.Cut(after, "\n")
			if !ok || !strings.HasPrefix(fix, "       fix: satelle doctor, once that time has passed") {
				t.Errorf("%s doctor does not say %q with its repair:\n%s", when, want, out)
			}
		}
	}
	is("before serve", 1)
	w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.until("the limit is in the ledger", func() bool { return len(w.entries("", "limited")) == 1 })
	w.until("the check is kept", func() bool { return w.checks("coder-model") == 2 && strings.Contains(w.kept(), "coder-model") })
	w.stop()
	is("after serve", 0)
	w.must(os.Remove(w.path("runtime/agents.json")))
	is("by the ledger alone", 0)
}

func (w *world) kept() string {
	data, _ := os.ReadFile(w.path("runtime/agents.json"))
	return string(data)
}

func TestDoctorNamesAToolThatThisMachineLacksAndHowToMendIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	bin := filepath.Join(w.stage, "bin")
	w.script(filepath.Join(bin, "quill"), "echo quill 1.2")
	w.script(filepath.Join(bin, "nib"), "echo nib 1.9")
	ink := w.path("runtime/tools/bin/ink")
	w.script(ink, "echo ink 3")
	w.env = append(w.env, "PATH="+bin+":"+w.shellPath())
	const from = "https://tools.example/"
	w.write(w.path("tools.toml"), toolOf("quill", "1.2", from+"quill", "", "")+toolOf("nib", "2.0", from+"nib", "", "")+toolOf("pen", "3", from+"pen", "", "")+toolOf("ink", "4", from+"ink", "", "")+
		toolOf("seal", "5", from+"seal", "", "secrets = [\"IMAGES\", \"PRINTS\"]")+toolOf("wax", "6", from+"wax", "", "secrets = [\"IMAGES\"]")+
		toolOf("chalk", "7", from+"chalk", "", "repositories = [\"child\"]")+toolOf("slate", "8", from+"slate", "", "workflows = [\"article\", \"delivery\"]"))
	w.namesSecrets("PRINTS")
	w.commit(w.factory, "The tools")
	w.ok("apply")
	found, text := w.doctor()
	if n := found["tool quill 1.2"]; !n.Works {
		t.Errorf("of a tool that is right doctor says %+v", n)
	}
	const run = "run satelle machine tools in the folder of this factory on that machine"
	const either = "on the PATH of its login shell, or " + run
	for what, want := range map[string][2]string{
		"tool nib 2.0": {filepath.Join(bin, "nib") + " is not the right one: nib --version does not say 2.0: nib 1.9", "install nib 2.0 from " + from + "nib " + either},
		"tool pen 3":   {"pen is not on the PATH", "install pen 3 from " + from + "pen " + either},
		"tool ink 4":   {ink + " is not the right one: ink --version does not say 4: ink 3", run},
		"tool seal 5":  {"seal is not on the PATH", "install seal 5 from " + from + "seal " + either},
		"tool chalk 7": {"chalk is not on the PATH; it is for repository child", "install chalk 7 from " + from + "chalk " + either},
		"tool slate 8": {"slate is not on the PATH; it is for workflow article and workflow delivery", "install slate 8 from " + from + "slate " + either},
	} {
		if n := found[what]; n.Works || n.Fault != want[0] || n.Fix != want[1] {
			t.Errorf("of %s doctor says %+v", what, n)
		}
		if line := "fault  " + what + ": " + want[0] + "\n       fix: " + want[1]; !strings.Contains(text, line) {
			t.Errorf("doctor does not say %q:\n%s", line, text)
		}
	}
	if n, named := found["tool wax 6"]; named {
		t.Errorf("of a tool whose secret cannot be read here doctor says %+v", n)
	}
}

func TestAMachineAloneGivesTheWorkOfAnAgentThatFailsToItsFallback(t *testing.T) {
	t.Parallel()
	for fault, away := range map[string]string{"please sign in": "not signed in", "API Error: 500": cloud.Failing} {
		t.Run(away, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "agents.toml", "[agents.coder]", fmt.Sprintf(spare, "gemini")+"\nfallback = \"spare\"")
			w.breaks("coder-model", fault)
			w.serve()
			w.until("both agents are checked", func() bool { return w.agent("coder").State == cloud.Failing && w.agent("spare").State == cloud.Working })
			id := w.story("Part one", part("one", "2", "2"))
			w.at("done", id)
			if coder, stood := len(w.asked("coder-model")), len(w.asked("spare-model")); coder != 0 || stood == 0 {
				t.Errorf("the agent was asked %d times for the work, and its fallback %d times", coder, stood)
			}
			found := false
			for _, e := range w.entries(id, "started") {
				var said struct{ Agent, For, Reason string }
				w.must(json.Unmarshal(e.Evidence, &said))
				found = found || said.Agent == "spare" && said.For == "coder" && strings.Contains(said.Reason, "agent coder is "+away+" on ") && strings.Contains(said.Reason, fault)
			}
			if !found {
				t.Error("the ledger does not say who stood in for whom and why")
			}
			_, shown, _ := strings.Cut(w.ok("status"), "agents not working\n")
			if line, _, _ := strings.Cut(shown, "\n"); !strings.Contains(line, "coder") || !strings.Contains(line, away+" here, its fallback spare does its work") {
				t.Errorf("status says %q", line)
			}
			w.stop()
		})
	}
}

func TestAStoryGoesOnUntilItNeedsTheAgentThatFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.breaks("coder-model", "API Error: 500")
	w.serve()
	id := w.story("Part one", part("one", "2", "2"))
	w.until("status names the agent that the story waits for, and why", func() bool {
		return slices.ContainsFunc(w.status().Waits, func(l factory.Line) bool {
			return l.Item == id && strings.HasPrefix(l.What, "no machine can do it: it has not got agent coder: ") && strings.Contains(l.What, "API Error: 500")
		})
	})
	if n := len(w.asked("planner-model")); n == 0 {
		t.Error("the steps before that of the agent were not done")
	}
	if n := len(w.asked("coder-model")); n != 0 {
		t.Errorf("the agent that fails was given the work %d times", n)
	}
	machine, err := os.Hostname()
	w.must(err)
	if out := w.ok("machine", "check", machine); !strings.Contains(out, "agent coder: failed: ") || !strings.HasSuffix(out, "the machine check of "+machine+" has passed") {
		t.Errorf("the machine check says\n%s", out)
	}
	w.repair("coder-model")
	w.ok("machine", "check", machine)
	w.at("done", id)
	w.stop()
}

func TestAnAgentThatAnswersAndCannotStartACommandGetsNoStepWithCommandsUntilItCan(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", fmt.Sprintf(spare, "gemini")+"\nfallback = \"spare\"")
	unrun := filepath.Join(w.stage, "unrun", "coder-model")
	w.write(unrun, "")
	machine, err := os.Hostname()
	w.must(err)
	w.serve()
	w.until("serve runs", func() bool { return w.status().Serving })
	const seen = "it cannot run a command of a step: step-satelle-runs was not started: its session ended with: ok"
	if out := w.ok("machine", "check", machine); !strings.Contains("\n"+out, "\nagent coder: passed: "+seen+"\n") || !strings.HasSuffix(out, "the machine check of "+machine+" has passed") {
		t.Errorf("the machine check says\n%s", out)
	}
	w.says(w.ok("status"), `\nmachines lack\n( .*\n)*? +this machine +commands of agent coder +.*`+regexp.QuoteMeta(seen))
	did := func(id string) (agent, instead, why string) {
		t.Helper()
		w.at("done", id)
		for _, e := range w.entries(id, "started") {
			var said struct{ Step, Agent, For, Reason string }
			w.must(json.Unmarshal(e.Evidence, &said))
			if said.Agent == "coder" || said.For == "coder" {
				agent, instead, why = said.Agent, said.For, said.Reason
			}
		}
		return agent, instead, why
	}
	if agent, instead, why := did(w.story("Part one", part("one", "2", "2"))); agent != "spare" || instead != "coder" ||
		!strings.Contains(why, "agent coder cannot run a command of a step on ") || len(w.asked("coder-model")) != 0 {
		t.Errorf("the step with commands was done by %q for %q: %s", agent, instead, why)
	}
	w.must(os.Remove(unrun))
	w.ok("machine", "check", machine)
	if agent, instead, why := did(w.story("Part two", part("two", "2", "2"))); agent != "coder" || instead != "" {
		t.Errorf("once the agent can run commands the step was done by %q for %q: %s", agent, instead, why)
	}
	if out := w.ok("status"); strings.Contains(out, "commands of agent") {
		t.Errorf("status still says\n%s", out)
	}
	w.stop()
}
