package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func TestACheckKnowsByTheCommandWhetherAnAgentCanRunOne(t *testing.T) {
	const called = "step-" + ownName
	for name, c := range map[string]struct {
		does     string
		commands bool
		sessions int
		state    string
		why      string
	}{
		"it runs the command":                   {called + " > /dev/null 2>&1 || exit 1\n", true, 1, cloud.Working, ""},
		"it only says that it ran":              {"", true, 1, cloud.Working, called + " was not started"},
		"it says that a program is missing":     {"", true, 1, cloud.Working, called + cloud.NotInstalled("")},
		"it does not find it":                   {"(PATH=/usr/bin:/bin; " + called + " 2> /dev/null)\n", true, 1, cloud.Working, called + " was not started"},
		"it ends without a verdict at commands": {"if command -v " + called + " > /dev/null; then exit 0; fi\n", true, 2, cloud.Working, "ended with no verdict"},
		"it fails at every question":            {"exit 1\n", true, 2, cloud.Failing, ""},
		"no step has commands":                  {"", false, 1, cloud.Working, ""},
	} {
		for program := range adapters {
			t.Run(name+", "+program, func(t *testing.T) {
				virtually(t, func(t *testing.T) {
					w, out := newSmall(t), t.TempDir()
					flow := works
					if c.commands {
						flow = strings.Replace(works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1)
					}
					w.put(agentWork("workflows/small.toml", flow, agentsFile, strings.Replace(coder, "\"claude\"", "\""+program+"\"", 1)))
					said := "ok"
					if strings.HasSuffix(c.why, cloud.NotInstalled("")) {
						said = c.why
					}
					told := standIns(t, map[string]string{program: "echo >> '" + out + "/sessions'\ncat '" + w.runtime("sessions") + "'/$SATELLE_SESSION/prompt.md > '" + out + "/prompt'\n" +
						c.does + strings.Replace(saysPassed[program], "ok", said, 1)})
					must(t, w.learn(t.Context()))
					if n := w.keptOf("coder"); n.State != c.state {
						t.Errorf("the agent is %+v", n)
					}
					if n := strings.Count(read(t, out, "sessions"), "\n"); n != c.sessions {
						t.Errorf("it was asked in %d sessions", n)
					}
					now := w.checkNow()
					if now.State != cloud.CheckPassed {
						t.Errorf("the check is %+v", now)
					}
					part := partOf(t, now, "agent coder")
					if part.Passed != (c.state == cloud.Working) {
						t.Errorf("its part is %+v", part)
					}
					for where, why := range map[string]string{"offer": w.ownOffer().Lacks[commandsOf("coder")], "check": part.Why} {
						if where == "check" && c.state == cloud.Failing {
							continue
						}
						if !strings.Contains(why, c.why) || (why == "") != (c.why == "") || c.why != "" && !strings.HasPrefix(why, runsNone) {
							t.Errorf("the %s says %q", where, why)
						}
					}
					given := strings.Contains(strings.Join(told(program), "\n"), called)
					if c.sessions == 1 && given != c.commands {
						t.Errorf("that it may run the command is %v", given)
					}
					if prompt := read(t, out, "prompt"); !c.commands && !strings.HasPrefix(prompt, question) {
						t.Errorf("it was asked %q", prompt)
					}
				})
			})
		}
	}
}

func TestAnAgentThatIsSlowAtTheCommandUnderLoadKeepsItsStepsUntilItIsAskedOnceMore(t *testing.T) {
	const once = "if grep -q step-" + ownName + "; then\n"
	for name, io := range map[string]int{"under load": 90, "without load": 0} {
		t.Run(name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				w := slowAtTimes(t, io)
				w.put(map[string]string{"workflows/small.toml": strings.Replace(works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1), "scripts/small": "#!/bin/sh\n"})
				lacks := func(when string, want bool) {
					t.Helper()
					must(t, w.learn(t.Context()))
					now := w.checkNow()
					why := w.ownOffer().Lacks[commandsOf("coder")]
					if p := partOf(t, now, "agent coder"); now.State != cloud.CheckPassed || !p.Passed || strings.Contains(why, slowLogin) != want || (why != "") != want {
						t.Errorf("%s the check is %+v, and of its commands it says %q", when, now, why)
					}
				}
				lacks("at first", false)
				runsAs(t, slowModel, once+fails(slowLogin)+"fi\n"+saysPassed["claude"])
				w.later("coder", 7*time.Hour)
				lacks("after the slow answer", io == 0)
				w.later("coder", time.Minute)
				lacks("after a minute", true)
			})
		})
	}
}

func TestTheCommandThatIsTriedIsJudgedAsOneOfAStep(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w, out := newSmall(t), t.TempDir()
		w.put(agentWork(ownsFile, pressOwns, "workflows/small.toml", strings.Replace(works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1)))
		standIns(t, map[string]string{"claude": "line=$(sed -n 's/^{\"hooks\".*\"command\":\"\\([^\"]* may-change [^\"]*\\)\".*/\\1/p' \"$0.told\")\n" +
			"echo '{\"tool_input\":{\"command\":\"step-" + ownName + "\"}}' | CLAUDE_PROJECT_DIR=$PWD sh -c \"${line:-exit 3}\" > '" + out + "/said' 2>&1 && step-" + ownName + " > /dev/null\n" + saysPassed["claude"]})
		must(t, w.learn(t.Context()))
		if said := read(t, out, "said"); said != "" {
			t.Errorf("the hook says %q", said)
		}
		if lacks := w.ownOffer().Lacks; lacks[commandsOf("coder")] != "" {
			t.Errorf("this machine lacks %v", lacks)
		}
		if _, err := os.Stat(filepath.Join(w.Root, folder, "scripts", ownCommands)); err == nil {
			t.Error("the command is written beside the scripts of the factory")
		}
	})
}
