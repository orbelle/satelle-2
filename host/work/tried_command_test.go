package work_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

func TestACheckKnowsByTheCommandWhetherAnAgentCanRunOne(t *testing.T) {
	const called = "step-" + work.OwnName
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
		for program := range factory.Adapters {
			t.Run(name+", "+program, func(t *testing.T) {
				w, out := hosttest.NewSmall(t), t.TempDir()
				flow := hosttest.Works
				if c.commands {
					flow = strings.Replace(hosttest.Works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1)
				}
				w.Put(hosttest.AgentWork("workflows/small.toml", flow, factory.AgentsFile, strings.Replace(hosttest.Coder, "\"claude\"", "\""+program+"\"", 1)))
				said := "ok"
				if strings.HasSuffix(c.why, cloud.NotInstalled("")) {
					said = c.why
				}
				told := hosttest.StandIns(t, map[string]string{program: "echo >> '" + out + "/sessions'\ncat '" + w.Runtime("sessions") + "'/$SATELLE_SESSION/prompt.md > '" + out + "/prompt'\n" +
					c.does + strings.Replace(hosttest.SaysPassed[program], "ok", said, 1)})
				hosttest.Must(t, w.Learn(t.Context()))
				if n := w.KeptOf("coder"); n.State != c.state {
					t.Errorf("the agent is %+v", n)
				}
				if n := strings.Count(hosttest.Read(t, out, "sessions"), "\n"); n != c.sessions {
					t.Errorf("it was asked in %d sessions", n)
				}
				now := w.CheckNow()
				if now.State != cloud.CheckPassed {
					t.Errorf("the check is %+v", now)
				}
				part := hosttest.PartOf(t, now, "agent coder")
				if part.Passed != (c.state == cloud.Working) {
					t.Errorf("its part is %+v", part)
				}
				for where, why := range map[string]string{"offer": w.OwnOffer().Lacks[factory.CommandsOf("coder")], "check": part.Why} {
					if where == "check" && c.state == cloud.Failing {
						continue
					}
					if !strings.Contains(why, c.why) || (why == "") != (c.why == "") || c.why != "" && !strings.HasPrefix(why, work.RunsNone) {
						t.Errorf("the %s says %q", where, why)
					}
				}
				given := strings.Contains(strings.Join(told(program), "\n"), called)
				if c.sessions == 1 && given != c.commands {
					t.Errorf("that it may run the command is %v", given)
				}
				if prompt := hosttest.Read(t, out, "prompt"); !c.commands && !strings.HasPrefix(prompt, factory.Question) {
					t.Errorf("it was asked %q", prompt)
				}
			})
		}
	}
}

func TestAnAgentThatIsSlowAtTheCommandUnderLoadKeepsItsStepsUntilItIsAskedOnceMore(t *testing.T) {
	const once = "if grep -q step-" + work.OwnName + "; then\n"
	for name, io := range map[string]int{"under load": 90, "without load": 0} {
		t.Run(name, func(t *testing.T) {
			w := hosttest.SlowAtTimes(t, io)
			w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.Works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1), "scripts/small": "#!/bin/sh\n"})
			lacks := func(when string, want bool) {
				t.Helper()
				hosttest.Must(t, w.Learn(t.Context()))
				now := w.CheckNow()
				why := w.OwnOffer().Lacks[factory.CommandsOf("coder")]
				if p := hosttest.PartOf(t, now, "agent coder"); now.State != cloud.CheckPassed || !p.Passed || strings.Contains(why, hosttest.SlowLogin) != want || (why != "") != want {
					t.Errorf("%s the check is %+v, and of its commands it says %q", when, now, why)
				}
			}
			lacks("at first", false)
			hosttest.RunsAs(t, hosttest.SlowModel, once+hosttest.Fails(hosttest.SlowLogin)+"fi\n"+hosttest.SaysPassed["claude"])
			w.Later("coder", 7*time.Hour)
			lacks("after the slow answer", io == 0)
			w.Later("coder", time.Minute)
			lacks("after a minute", true)
		})
	}
}

func TestTheCommandThatIsTriedIsJudgedAsOneOfAStep(t *testing.T) {
	w, out := hosttest.NewSmall(t), t.TempDir()
	w.Put(hosttest.AgentWork(factory.OwnsFile, hosttest.PressOwns, "workflows/small.toml", strings.Replace(hosttest.Works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"small\"]", 1)))
	hosttest.StandIns(t, map[string]string{"claude": "line=$(sed -n 's/^{\"hooks\".*\"command\":\"\\([^\"]* may-change [^\"]*\\)\".*/\\1/p' \"$0.told\")\n" +
		"echo '{\"tool_input\":{\"command\":\"step-" + work.OwnName + "\"}}' | CLAUDE_PROJECT_DIR=$PWD sh -c \"${line:-exit 3}\" > '" + out + "/said' 2>&1 && step-" + work.OwnName + " > /dev/null\n" + hosttest.SaysPassed["claude"]})
	hosttest.Must(t, w.Learn(t.Context()))
	if said := hosttest.Read(t, out, "said"); said != "" {
		t.Errorf("the hook says %q", said)
	}
	if lacks := w.OwnOffer().Lacks; lacks[factory.CommandsOf("coder")] != "" {
		t.Errorf("this machine lacks %v", lacks)
	}
	if _, err := os.Stat(filepath.Join(w.Root, factory.Folder, "scripts", work.OwnCommands)); err == nil {
		t.Error("the command is written beside the scripts of the factory")
	}
}
