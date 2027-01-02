package host

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const noDatabase = "#!/bin/sh\necho no database here\n"

func (w *trial) checksWith(script, more string) {
	w.t.Helper()
	w.edit(configFile, "[machine]\n", "[machine]\ncheck = \"fit\"\n"+more)
	w.put(map[string]string{"scripts/fit": script})
}

func (m *member) unpassed(want ...string) {
	m.t.Helper()
	m.until("status names the machine and "+strings.Join(want, ", "), func() bool {
		now, err := m.Status(m.t.Context())
		must(m.t, err)
		if len(want) == 0 {
			return len(now.Unpassed) == 0
		}
		return len(now.Unpassed) == 1 && slices.Equal(want, func() (all []string) {
			for _, l := range now.Unpassed[0].Lacks {
				all = append(all, l.What+": "+l.Why)
			}
			return all
		}())
	})
}

func partOf(t *testing.T, c *cloud.Check, name string) cloud.Part {
	t.Helper()
	i := slices.IndexFunc(c.Parts, func(p cloud.Part) bool { return p.Name == name })
	if i < 0 {
		t.Fatalf("the check has no part %s: %+v", name, c)
	}
	return c.Parts[i]
}

func (a *able) ages(need string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	found := a.found[need]
	found.again, found.until = time.Now(), time.Now()
	a.found[need] = found
}

func TestEveryMachineThatMayLeadChecksTheSameParts(t *testing.T) {
	t.Parallel()
	want := []string{"a git remote of repository child", "a git remote of repository factory", "agent coder", "repository child", "repository factory", "script fit", "tool quill 1.2"}
	for name, is := range map[string]func(*member){
		"it is alone":              func(*member) {},
		"a person joined it":       func(m *member) { m.role.know([]cloud.Host{{ID: 1, This: true, Prime: true}, {ID: 2}}) },
		"it stands by":             func(m *member) { m.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2, Prime: true}}) },
		"it was started by script": func(m *member) { m.trial.starts(begun{}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := alone(t, map[string]string{toolsFile: listOf("quill", "1.2"), agentsFile: coder})
			m.gets("quill", "1.2")
			bare := m.remote("")
			m.published()
			m.checksWith("#!/bin/sh\n", "")
			is(m)
			must(t, m.learn(t.Context()))
			c := m.checkNow()
			var names []string
			for _, p := range c.Parts {
				names = append(names, p.Name)
			}
			if c.State != cloud.CheckPassed || !slices.Equal(names, want) {
				t.Errorf("its check is %+v", c)
			}
			for _, dir := range []string{m.child, m.Root} {
				if got := git(t, dir, "ls-remote", "origin", "refs/heads/satelle/*"); got != "" {
					t.Errorf("the check left a branch at the git remote of %s: %s", dir, got)
				}
			}
			m.onlyReads(bare)
			m.able.forget(remoteOf("child"))
			must(t, m.learn(t.Context()))
			c = m.checkNow()
			if p := partOf(t, c, remoteOf("child")); c.State != cloud.CheckPassed || p.Passed || !p.Narrow || !strings.Contains(p.Why, "the remote origin takes no push") {
				t.Errorf("where git takes no push its check is %+v", c)
			}
		})
	}
}

func TestTheScriptOfTheFactoryDecidesItsPart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		script, more string
		passed       bool
		why          []string
	}{
		"it passes":                 {noDatabase, "", true, nil},
		"it fails":                  {noDatabase + "exit 1\n", "", false, []string{"no database here"}},
		"it says that it cannot":    {noDatabase + "exit 75\n", "", false, []string{"no database here"}},
		"it does not end in time":   {noDatabase + "sleep 300\n", "check_time = \"1s\"\n", false, []string{"fit took longer than 1s", "no database here"}},
		"it fails and says nothing": {"#!/bin/sh\nexit 1\n", "", false, []string{"1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.checksWith(c.script, c.more)
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			p := partOf(t, now, "script fit")
			named := newSmall(t)
			named.namesChecks("[checks.\"a database\"]\nscript = \"fit\"\nsteps = { small = [\"first\"] }\n", c.more, map[string]string{"scripts/fit": strings.Replace(c.script, "#!/bin/sh\n", "#!/bin/sh\necho it was looked for\n", 1)})
			must(t, named.learn(t.Context()))
			of := named.checkNow()
			n := partOf(t, of, "a database")
			if n.Passed != c.passed || of.State != cloud.CheckPassed || !strings.HasPrefix(n.Why, "it was looked for") && !strings.HasPrefix(n.Why, "fit took longer than 1s. it was looked for") {
				t.Errorf("as a named check its part is %+v, and the check %s", n, of.State)
			}
			if c.passed && n.Why != "it was looked for\nno database here" {
				t.Errorf("a named check that passed says %q", n.Why)
			}
			one, other := w.able.found["script fit"], named.able.found["check a database"]
			if lasts := func(f finding) [2]time.Duration {
				return [2]time.Duration{f.until.Sub(f.at).Round(time.Minute), f.until.Sub(f.again).Round(time.Second)}
			}; lasts(one) != lasts(other) {
				t.Errorf("the script of the factory is run again after %v, and as a named check after %v", lasts(one), lasts(other))
			}
			if p.Passed != c.passed || (now.State == cloud.CheckPassed) != c.passed || c.passed && p.Why != "" {
				t.Errorf("its part is %+v, and the check %s", p, now.State)
			}
			for _, want := range c.why {
				if !strings.Contains(p.Why, want) {
					t.Errorf("the reason does not hold %q: %q", want, p.Why)
				}
			}
		})
	}
}

func (w *trial) namesChecks(checks, more string, files map[string]string) {
	w.t.Helper()
	w.edit(configFile, "[machine]\n", checks+"[machine]\n"+more)
	w.put(files)
}

func TestANamedCheckThatCannotWorkIsRefused(t *testing.T) {
	t.Parallel()
	const table, runs = "[checks.\"a database\"]\n", "[checks.\"a database\"]\nscript = \"small\"\n"
	const at = "satelle.toml: checks.\"a database\""
	for name, c := range map[string]struct {
		checks, want string
		applied      bool
	}{
		"no script":                      {table + "gates = [\"seen\"]\n", at + ".script is missing", false},
		"a script that is not there":     {table + "script = \"gone\"\n", at + ` names script "gone", and scripts/ does not hold it`, true},
		"a script that cannot run":       {table + "script = \"plain\"\n", at + ` names script "plain", which is not executable`, true},
		"an unknown workflow":            {runs + "steps = { big = [\"first\"] }\n", at + ` names workflow "big", and workflows/ does not hold it`, false},
		"an unknown step":                {runs + "steps = { small = [\"frist\"] }\n", at + ` names step "frist", and workflow small does not hold it`, true},
		"an unknown gate":                {runs + "gates = [\"sene\"]\n", at + ` names gate "sene", and the factory does not hold it`, true},
		"an unknown repository":          {runs + "gates = [\"seen\"]\nrepositories = [\"shop\"]\n", at + ` names repository "shop", and satelle.toml does not hold it`, true},
		"no workflow in steps":           {runs + "steps = {}\n", at + ".steps is empty", false},
		"no step of a workflow":          {runs + "steps = { small = [] }\n", at + ".steps.small is empty", false},
		"no gate in gates":               {runs + "gates = []\n", at + ".gates is empty", false},
		"an empty name":                  {runs + "gates = [\"\"]\n", at + ".gates holds an empty name", false},
		"no repository in repositories":  {runs + "gates = [\"seen\"]\nrepositories = []\n", at + ".repositories is empty", false},
		"repositories of no work":        {runs + "repositories = [\"child\"]\n", at + ".repositories limits the steps and gates that need the check, and it names none", false},
		"a name like that of an agent":   {"[checks.\"agent coder\"]\nscript = \"small\"\n", `satelle.toml: checks."agent coder" has a name that begins with "agent "`, false},
		"a blank name":                   {"[checks.\" \"]\nscript = \"small\"\n", `satelle.toml: checks." " has a name that is blank`, false},
		"a time without a script for it": {"", "satelle.toml: machine.check_time is 1m", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.edit(configFile, "[machine]\n", c.checks+"[machine]\ncheck_time = \"1m\"\n")
			write(t, filepath.Join(w.Root, folder, "workflows", "rules.toml"), "[gates.seen]\ncommand = \"small\"\n"+onlyRule)
			write(t, filepath.Join(w.Root, folder, "scripts", "plain"), "#!/bin/sh\n")
			_, err := Check(w.Root)
			holds(t, err, c.want)
			if !c.applied {
				return
			}
			git(t, w.Root, "add", "--all")
			git(t, w.Root, "commit", "--quiet", "-m", "Name a check")
			_, err = w.Apply(t.Context(), Caller{Actor: ann}, Exception{})
			holds(t, err, c.want)
		})
	}
	w := newSmall(t)
	w.namesChecks(runs+"[checks.\"a scanner of ours\"]\nscript = \"small\"\nsteps = { small = [\"first\"] }\nrepositories = [\"child\"]\n", "check_time = \"1m\"\n", nil)
}

const fourSteps = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"pushes\"\n" +
	"[steps.pushes]\ncommand = \"small\"\nbefore_push = [\"clean\"]\npass = \"writes\"\nfail = \"first\"\n" +
	"[steps.writes]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ncommands = [\"small\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func TestANamedCheckKeepsAwayOnlyTheWorkThatItNames(t *testing.T) {
	t.Parallel()
	const need = "check a database"
	for named, kept := range map[string][]string{
		"steps = { small = [\"first\"] }\n":                      {"a step"},
		"gates = [\"seen\"]\n":                                   {"a gate"},
		"gates = [\"clean\"]\n":                                  {"a step with a gate before its push"},
		"steps = { small = [\"writes\"] }\n":                     {"a step of an agent with commands"},
		"steps = { small = [\"writes\"] }\ngates = [\"seen\"]\n": {"a gate", "a step of an agent with commands"},
	} {
		for _, limit := range []string{"", "repositories = [\"child\"]\n"} {
			for name, joined := range map[string]bool{"a machine that is alone": false, "a prime that has joined": true} {
				t.Run(name+", "+named+limit, func(t *testing.T) {
					t.Parallel()
					w := newSmall(t)
					w.namesChecks("[checks.\"a database\"]\nscript = \"has-database\"\n"+named+limit, "", map[string]string{
						"scripts/has-database": noDatabase + "exit 1\n", "workflows/small.toml": fourSteps, "skills/do.md": "Do it.\n", agentsFile: coder,
						"workflows/rules.toml": cleanly + "[gates.seen]\ncommand = \"small\"\n", "scripts/clean": "#!/bin/sh\n"})
					must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
					must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "factory"}, ann))
					applied, err := w.Book.Applied()
					must(t, err)
					works := func(id string) map[string]engine.Action {
						at := engine.Action{Item: id, Workflow: "small", Version: applied.Current, Step: "first", Kind: engine.KindCommand}
						gate, pushes, writes := at, at, at
						gate.Gate, pushes.Step = "seen", "pushes"
						writes.Step, writes.Kind, writes.Agent, writes.Writes, writes.Commands = "writes", engine.KindAgent, "coder", []string{"**"}, []string{"small"}
						return map[string]engine.Action{"a step": at, "a gate": gate, "a step with a gate before its push": pushes, "a step of an agent with commands": writes}
					}
					other := func(has []string, lacks map[string]string) {
						if !joined {
							return
						}
						text, err := offerText(offer{Items: 1, Lacks: lacks, Has: append(has, repositoryOf("child"), remoteOf("child"), repositoryOf("factory"), remoteOf("factory"), agentOf("coder"))})
						must(t, err)
						w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: text}})
					}
					all := func(when, to string, because ...string) {
						t.Helper()
						for id, limited := range map[string]bool{"sto_1": true, "sto_2": limit == ""} {
							for what, a := range works(id) {
								if !limited || !slices.Contains(kept, what) {
									w.goes(when+": "+what+" of "+id, a, w.me(), "")
									continue
								}
								for _, why := range because {
									w.goes(when+": "+what+" of "+id, a, to, why)
								}
							}
						}
					}
					other(nil, nil)
					must(t, w.learn(t.Context()))
					w.able.forget(need)
					all("before its first result", "", "it has not said that it has "+need)
					other(nil, map[string]string{need: "it is gone there"})
					must(t, w.learn(t.Context()))
					if c := w.checkNow(); c.State != cloud.CheckPassed || partOf(t, c, "a database").Passed {
						t.Errorf("its check is %+v", c)
					}
					because := []string{nobody, "it has not got " + need + ": no database here"}
					if joined {
						because = append(because, "it has not got "+need+": it is gone there")
					}
					all("after it failed", "", because...)
					if joined {
						other([]string{need}, nil)
						all("with the check passed on the other machine", "host 2", "")
					}
					w.put(map[string]string{"scripts/has-database": noDatabase})
					must(t, w.learn(t.Context()))
					other(nil, map[string]string{need: "it is gone there"})
					all("after it passed", w.me(), "")
				})
			}
		}
	}
}

func TestACheckThatNamesNoWorkOnlyShowsWhatItFound(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.namesChecks("[checks.\"a database\"]\nscript = \"fit\"\n[checks.\"a scanner\"]\nscript = \"fit\"\ngates = [\"asked\"]\n", "", map[string]string{
		"scripts/fit": noDatabase + "exit 1\n", "workflows/rules.toml": "[gates.asked]\ncommand = \"small\"\n" + onlyRule})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	must(t, w.learn(t.Context()))
	c := w.checkNow()
	if p := partOf(t, c, "a database"); c.State != cloud.CheckPassed || p.Passed || p.Why != "no database here" {
		t.Errorf("its check is %+v", c)
	}
	for what, a := range workOf("sto_1", "small") {
		if a.Gate != "asked" {
			w.goes(what, a, w.me(), "")
		}
	}
	if lacks := w.lacking(); len(lacks) != 1 || lacks[0].What != "check a scanner" {
		t.Errorf("as missing these are listed: %+v", lacks)
	}
	must(t, w.noteTroubles(t.Context(), []cloud.Host{{ID: 1, Machine: "nut", This: true}}))
	if open := w.openTroubles(); len(open) != 1 || !strings.HasPrefix(open[0].Title, "check a scanner") {
		t.Errorf("these are raised: %+v", open)
	}
}

func TestACheckScriptThatIsNotThereIsRefused(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.edit(configFile, "[machine]\n", "[machine]\ncheck = \"fit\"\n")
	refused := func(want string) {
		t.Helper()
		git(t, w.Root, "add", "--all")
		git(t, w.Root, "commit", "--quiet", "-m", "Name a check")
		_, err := w.Apply(t.Context(), Caller{Actor: ann}, Exception{})
		holds(t, err, want)
	}
	refused(`satelle.toml: machine.check names script "fit", and scripts/ does not hold it`)
	write(t, filepath.Join(w.Root, folder, "scripts", "fit"), "#!/bin/sh\n")
	must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts", "fit"), 0o644))
	refused(`satelle.toml: machine.check names script "fit", which is not executable`)
}

func fails(result string) string {
	return "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":true,\"result\":\"'\"" + result + "\"'\"}'\nexit 1\n"
}

func barePath(t *testing.T, agents ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range append(agents, "claude", "agent.sh") {
		at, err := filepath.Abs(filepath.Join(stage, "bin", name))
		must(t, err)
		must(t, os.Symlink(at, filepath.Join(bin, name)))
	}
	for _, name := range []string{"sh", "git", "sed", "cat", "sleep", "grep", "ps"} {
		at, err := exec.LookPath(name)
		must(t, err)
		must(t, os.Symlink(at, filepath.Join(bin, name)))
	}
	t.Setenv("PATH", bin)
}

func agentLike(name, program, model, more string) string {
	return "[agents." + name + "]\nprogram = \"" + program + "\"\nmodel = \"" + model + "\"\nfamily = \"" + name + "\"\nlimit = \"5m\"\n" + more
}

func TestAnAgentThatFailsDoesNotFailTheMachineCheck(t *testing.T) {
	barePath(t)
	runsAs(t, "signed-out", fails("Not logged in"))
	runsAs(t, "at-its-end", fails("You've hit your 5-hour limit"))
	runsAs(t, "broken", fails("API Error: 500"))
	const answers, not = "; its fallback spare answers", "; its fallback spare does not answer: "
	for name, c := range map[string]struct {
		program, model, fallback string
		why                      []string
	}{
		"it answers":          {"claude", "well", "", nil},
		"it is at its limit":  {"claude", "at-its-end", "", nil},
		"it is not signed in": {"claude", "signed-out", "", []string{"Not logged in"}},
		"it is not signed in, and its fallback answers":         {"claude", "signed-out", "well", []string{"Not logged in", answers}},
		"it is not signed in, and its fallback is at its limit": {"claude", "signed-out", "at-its-end", []string{"Not logged in", answers}},
		"it is not signed in, and its fallback fails":           {"claude", "signed-out", "broken", []string{"Not logged in", not, "API Error: 500"}},
		"it is not installed":                                   {"grok", "well", "", []string{"grok is not installed on this machine"}},
		"it is not installed, and its fallback answers":         {"grok", "well", "well", []string{"grok is not installed on this machine", answers}},
		"it fails otherwise, and its fallback answers":          {"claude", "broken", "well", []string{"API Error: 500", answers}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSmall(t)
			agents := agentLike("coder", c.program, c.model, "")
			if c.fallback != "" {
				agents = agentLike("coder", c.program, c.model, "fallback = \"spare\"\n") + agentLike("spare", "claude", c.fallback, "")
			}
			files := map[string]string{agentsFile: agents}
			if c.program == "grok" {
				files[toolsFile] = listOf("grok", "1.2")
			}
			w.put(files)
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			p := partOf(t, now, "agent coder")
			if p.Passed != (c.why == nil) || p.Narrow == p.Passed || (p.Why == "") != p.Passed {
				t.Errorf("its part is %+v", p)
			}
			for _, want := range c.why {
				if !strings.Contains(p.Why, want) {
					t.Errorf("it does not say %q: %q", want, p.Why)
				}
			}
			if now.State != cloud.CheckPassed || len(now.Lacks()) != 0 {
				t.Errorf("the check is %+v", now)
			}
			if c.program != "grok" {
				return
			}
			if p := partOf(t, now, "tool grok 1.2"); p.Passed || !p.Narrow || !strings.HasPrefix(p.Why, "grok is not on the PATH") || strings.Contains(p.Why, "agent") {
				t.Errorf("the part of its program is %+v", p)
			}
		})
	}
}

func TestAnAgentThatFailsKeepsAwayOnlyItsOwnWork(t *testing.T) {
	barePath(t)
	runsAs(t, "broken", fails("API Error: 500"))
	begin := func(t *testing.T, known []cloud.Host, files map[string]string) *trial {
		w := newSmall(t)
		w.put(files)
		w.role.know(known)
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		must(t, w.learn(t.Context()))
		return w
	}
	of := func(agent string) engine.Action {
		return engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindAgent, Agent: agent, Writes: []string{"**"}}
	}
	for name, known := range map[string][]cloud.Host{
		"a machine that is alone": nil,
		"a prime that has joined": {{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := begin(t, known, map[string]string{toolsFile: listOf("grok", "1.2"),
				agentsFile: agentLike("coder", "claude", "broken", "") + agentLike("reader", "claude", "well", "fallback = \"coder\"\n") +
					agentLike("writer", "claude", "broken", "fallback = \"spare\"\n") + agentLike("spare", "claude", "well", "") + agentLike("drawer", "grok", "well", "")})
			does := func(agent, by string) {
				t.Helper()
				a := of(agent)
				w.goes("the work of "+agent, a, w.me(), "")
				who, err := w.author(t.Context(), a)
				must(t, err)
				if who, err = w.authorAt(t.Context(), a, w.me(), who); err != nil || who.Agent != by || (who.For != "") != (by != agent) {
					t.Errorf("the work of %s is done by %+v: %v", agent, who, err)
				}
			}
			all := func(when string) {
				t.Helper()
				for what, a := range workOf("sto_1", "small") {
					w.goes(when+": "+what, a, w.me(), "")
				}
				does("reader", "reader")
				does("writer", "spare")
				for agent, why := range map[string]string{"coder": "API Error: 500", "drawer": "grok is not installed on this machine"} {
					who, said, _ := w.assign(t.Context(), of(agent))
					if who != "" || !strings.HasPrefix(said, nobody) || !strings.Contains(said, "it has not got agent "+agent+": ") || !strings.Contains(said, why) {
						t.Errorf("%s: the work of %s goes to %q: %s", when, agent, who, said)
					}
				}
			}
			all("after the check")
			w.able.ages(agentOf("coder"))
			all("while the agent that failed is to be asked again")
		})
	}
	for name, slow := range map[string]bool{"the program is removed after its agent answered": false, "the program is removed while its agent is to be asked once more": true} {
		t.Run(name, func(t *testing.T) {
			real, err := filepath.Abs(filepath.Join(stage, "bin", "grok"))
			must(t, err)
			w := newSmall(t)
			at := filepath.Join(w.toolsDir(), "bin", "grok")
			write(t, at, "#!/bin/sh\ntest \"$1\" != --version || { echo grok 1.2; exit; }\nexec "+real+" \"$@\"\n")
			must(t, os.Chmod(at, 0o755))
			w.put(map[string]string{toolsFile: listOf("grok", "1.2"), agentsFile: agentLike("drawer", "grok", "well", "")})
			must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
			must(t, w.learn(t.Context()))
			w.goes("the work of the agent", of("drawer"), w.me(), "")
			if slow {
				w.able.awaits("drawer", w.keptOf("drawer").Checked)
			}
			must(t, os.Remove(at))
			w.able.ages(toolOf("grok", "1.2"))
			must(t, w.learn(t.Context()))
			must(t, w.learn(t.Context()))
			w.goes("without its program the work of the agent", of("drawer"), "", nobody+"it has not got agent drawer: ")
			for what, a := range workOf("sto_1", "small") {
				w.goes("without it "+what, a, w.me(), "")
			}
		})
	}
}

func TestAToolOfARepositoryOrAWorkflowKeepsAwayOnlyTheirWork(t *testing.T) {
	t.Parallel()
	tool := toolOf("quill", "1.2")
	for key, of := range map[string]struct{ repository, workflow, scope string }{
		"repositories = [\"child\"]\n": {"child", "small", "repository child"},
		"workflows = [\"plain\"]\n":    {"factory", "plain", "workflow plain"},
	} {
		for state, version := range map[string]string{"missing": "", "of another version": "1.1"} {
			for name, joined := range map[string]bool{"a machine that is alone": false, "a prime that has joined": true} {
				t.Run(of.scope+", "+state+", "+name, func(t *testing.T) {
					t.Parallel()
					w := newSmall(t)
					w.put(map[string]string{"workflows/plain.toml": plainWork, toolsFile: listOf("quill", "1.2") + key})
					if version != "" {
						w.gets("quill", version)
					}
					must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: of.repository, Workflow: of.workflow}, ann))
					must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "factory", Workflow: "small"}, ann))
					other := func(has bool) {
						o := offer{Items: 1, Has: []string{repositoryOf("child"), remoteOf("child"), repositoryOf("factory"), remoteOf("factory")}}
						if has {
							o.Has = append(o.Has, tool)
						} else {
							o.Lacks = map[string]string{tool: "it is gone there"}
						}
						text, err := offerText(o)
						must(t, err)
						w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: text}})
					}
					if joined {
						other(false)
					}
					must(t, w.learn(t.Context()))
					c := w.checkNow()
					if c.State != cloud.CheckPassed || slices.ContainsFunc(c.Parts, func(p cloud.Part) bool { return p.Name == tool }) {
						t.Errorf("its check is %+v", c)
					}
					for what, a := range workOf("sto_1", of.workflow) {
						who, why, _ := w.assign(t.Context(), a)
						if who != "" || !strings.HasPrefix(why, nobody) || !strings.Contains(why, "it has not got "+tool+": ") || !strings.Contains(why, "it is for "+of.scope) || strings.Contains(why, "it is gone there") != joined {
							t.Errorf("%s that needs the tool goes to %q: %s", what, who, why)
						}
					}
					for what, a := range workOf("sto_2", "small") {
						w.goes(what+" that does not need the tool", a, w.me(), "")
					}
					if joined {
						other(true)
						for what, a := range workOf("sto_1", of.workflow) {
							w.goes(what+" with the tool on another machine", a, "host 2", "")
						}
					}
				})
			}
		}
	}
}

func aloneAndJoined() map[string][]cloud.Host {
	return map[string][]cloud.Host{
		"a machine that is alone": nil,
		"a prime that has joined": {{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic"}},
	}
}

func (w *trial) raisesInEach() {
	w.t.Helper()
	for id, repository := range map[string]string{"sto_child": "child", "sto_factory": "factory", "sto_none": ""} {
		must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: repository}, ann))
	}
}

func (w *trial) goesNowhere(when, id, because string) {
	w.t.Helper()
	for what, a := range workOf(id, "small") {
		w.goes(when+": "+what+" of "+id, a, "", because)
		if _, why, _ := w.assign(w.t.Context(), a); !strings.HasPrefix(why, nobody) {
			w.t.Errorf("%s: %s of %s waits because %q", when, what, id, why)
		}
	}
}

func (w *trial) goesHere(when string, ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		for what, a := range workOf(id, "small") {
			w.goes(when+": "+what+" of "+id, a, w.me(), "")
		}
	}
}

func TestARepositoryThatAMachineCannotUseKeepsAwayOnlyItsOwnWork(t *testing.T) {
	t.Parallel()
	address := func(w *trial, to string) { git(w.t, w.child, "remote", "set-url", "origin", to) }
	for state, c := range map[string]struct {
		breaks, mends func(w *trial, bare string)
		part, why     string
	}{
		"it is not there": {func(w *trial, _ string) { must(w.t, os.Rename(w.child, w.child+".away")) },
			func(w *trial, _ string) { must(w.t, os.Rename(w.child+".away", w.child)) }, repositoryOf("child"), "child"},
		"its remote cannot be read": {func(w *trial, bare string) { address(w, bare+".gone") }, address, remoteOf("child"), "branch main of the remote origin cannot be read"},
		"its remote takes no push":  {(*trial).onlyReads, address, remoteOf("child"), "the remote origin takes no push"},
	} {
		for name, known := range aloneAndJoined() {
			t.Run(state+", "+name, func(t *testing.T) {
				t.Parallel()
				w := newSmall(t)
				w.apply()
				w.role.know(known)
				w.raisesInEach()
				bare := w.remote("")
				c.breaks(w, bare)
				must(t, w.learn(t.Context()))
				now := w.checkNow()
				if p := partOf(t, now, c.part); now.State != cloud.CheckPassed || p.Passed || !strings.Contains(p.Why, c.why) {
					t.Errorf("its check is %+v", now)
				}
				w.goesNowhere("while it fails", "sto_child", "it has not got "+c.part+": ")
				w.goesHere("while it fails", "sto_factory", "sto_none")
				c.mends(w, bare)
				w.able.ages(repositoryOf("child"))
				w.able.ages(remoteOf("child"))
				must(t, w.learn(t.Context()))
				w.goesHere("once it works", "sto_child", "sto_factory", "sto_none")
			})
		}
	}
}

func TestTheRepositoryOfTheFactoryIsNeededForAllWork(t *testing.T) {
	t.Parallel()
	for name, known := range aloneAndJoined() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.apply()
			w.role.know(known)
			w.raisesInEach()
			w.factoryOnlyReads()
			must(t, os.Rename(w.child, w.child+".away"))
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			if lacks := now.Lacks(); now.State != cloud.CheckFailed || len(lacks) != 1 || lacks[0].Name != remoteOf("factory") {
				t.Errorf("its check is %+v", now)
			}
			for _, id := range []string{"sto_child", "sto_factory", "sto_none"} {
				w.goesNowhere("while it fails", id, "its machine check has not passed: "+remoteOf("factory")+": the remote origin takes no push")
			}
		})
	}
}

func TestARepositoryThatIsAddedGetsNoWorkBeforeItWasLookedAt(t *testing.T) {
	t.Parallel()
	for name, known := range aloneAndJoined() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.apply()
			w.role.know(known)
			must(t, w.learn(t.Context()))
			w.edit(configFile, "[machine]\n", "[repositories.moon]\npath = \"../moon\"\nbranch = \"main\"\n[machine]\n")
			w.put(nil)
			must(t, w.Book.Create("sto_moon", engine.Created{Title: "moon", Repository: "moon"}, ann))
			must(t, w.Book.Create("sto_child", engine.Created{Title: "child", Repository: "child"}, ann))
			for what, a := range workOf("sto_moon", "small") {
				w.goes("before the look "+what, a, "", "its machine check waits for what is checked again")
			}
			must(t, w.learn(t.Context()))
			w.goesNowhere("after the look", "sto_moon", "it has not got repository moon: ")
			w.goesHere("after the look", "sto_child")
		})
	}
}

const someAgent = "[can_run.roles]\norchestrator = []\ntester = [\"small\"]\nchecker = [{ gate = \"seen\" }]\nwriter = [\"written\"]\n[gates.seen]\ncommand = \"small\"\n" + onlyRule

func someAgentWork(model string) map[string]string {
	return map[string]string{"workflows/rules.toml": someAgent, "workflows/written.toml": strings.Replace(works, "\"small\"", "\"written\"", 1), "skills/do.md": "Do it.\n",
		agentsFile: strings.Replace(coder, "model = \"coder\"", "model = \""+model+"\"", 1)}
}

func (w *trial) canRunByFile(roles ...string) {
	w.t.Helper()
	list, err := json.Marshal(roles)
	must(w.t, err)
	w.put(map[string]string{machinesFile: fmt.Sprintf("max_stories = 2\n[machines.%q]\ncan_run = %s\n", w.fullName(), list)})
}

func TestOnlyAMachineWithWorkOfAnAgentIsCheckedForAgents(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, start []string
		calls       bool
	}{
		"a role of the file":                        {file: []string{"tester"}},
		"a role from its start":                     {start: []string{"tester"}},
		"a role with only a gate":                   {start: []string{"checker"}},
		"no role":                                   {calls: true},
		"one of two roles has a step of an agent":   {start: []string{"tester", "writer"}, calls: true},
		"a role that is not in the table":           {start: []string{"smth"}, calls: true},
		"a role of the file before that from start": {file: []string{"writer"}, start: []string{"tester"}, calls: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			asked := filepath.Join(t.TempDir(), "asked")
			model, tried := "out-"+strings.ReplaceAll(name, " ", "-"), "tried-"+strings.ReplaceAll(name, " ", "-")
			for _, as := range []string{model, tried} {
				runsAs(t, as, "echo "+as+" >> "+asked+"\n"+fails("Not logged in"))
			}
			w := newSmall(t)
			w.put(someAgentWork(model))
			if c.file != nil {
				w.canRunByFile(c.file...)
			}
			w.begun.CanRun = c.start
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			s, err := w.Status(t.Context())
			must(t, err)
			if c.calls {
				if p := partOf(t, now, "agent coder"); now.State != cloud.CheckPassed || p.Passed || !strings.Contains(p.Why, "Not logged in") || len(s.Agents) != 1 {
					t.Errorf("its check is %+v, and status shows the agents %+v", now, s.Agents)
				}
				return
			}
			passes := func(when string) {
				t.Helper()
				now := w.checkNow()
				if now.State != cloud.CheckPassed || slices.ContainsFunc(now.Parts, func(p cloud.Part) bool { return strings.HasPrefix(p.Name, cloud.OfAgent) }) {
					t.Errorf("%s its check is %+v", when, now)
				}
				if exists(asked) {
					t.Errorf("%s these were asked:\n%s", when, read(t, filepath.Dir(asked), "asked"))
				}
			}
			passes("at first")
			w.round(time.Now())
			passes("after a round of questions")
			if s, err = w.Status(t.Context()); err != nil || len(s.Agents) != 0 {
				t.Errorf("status shows the agents %+v: %v", s.Agents, err)
			}
			w.allows("first", "")
			w.tried(w.beside(func() { w.edit(agentsFile, model, tried) }))
			w.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
			must(t, w.learn(t.Context()))
			passes("beside a trial with another agent")
		})
	}
}

func TestAMachineWithoutWorkOfAnAgentStillNeedsEveryOtherPart(t *testing.T) {
	runsAs(t, "signed-out-of-all", fails("Not logged in"))
	for name, c := range map[string]struct {
		change    func(*testing.T, *trial)
		part, why string
	}{
		"a tool":     {func(_ *testing.T, w *trial) { w.put(map[string]string{toolsFile: listOf("quill", "1.2")}) }, "tool quill 1.2", "quill is not on the PATH"},
		"a push":     {func(_ *testing.T, w *trial) { w.factoryOnlyReads() }, remoteOf("factory"), "the remote origin takes no push"},
		"the script": {func(_ *testing.T, w *trial) { w.checksWith(noDatabase+"exit 1\n", "") }, "script fit", "no database here"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSmall(t)
			w.put(someAgentWork("signed-out-of-all"))
			w.begun.CanRun = []string{"tester", "checker"}
			c.change(t, w)
			must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			if lacks := now.Lacks(); now.State != cloud.CheckFailed || len(lacks) != 1 || lacks[0].Name != c.part || !strings.Contains(lacks[0].Why, c.why) {
				t.Errorf("its check is %+v", now)
			}
			for what, a := range workOf("sto_1", "small") {
				w.goes(what, a, "", nobody+"its machine check has not passed: "+c.part)
			}
		})
	}
	t.Run("but not the program of an agent", func(t *testing.T) {
		barePath(t)
		w := newSmall(t)
		w.put(someAgentWork("signed-out-of-all"))
		w.put(map[string]string{toolsFile: listOf("grok", "1.2"), agentsFile: strings.Replace(coder, "\"claude\"", "\"grok\"", 1)})
		w.begun.CanRun = []string{"tester", "checker"}
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		must(t, w.learn(t.Context()))
		if p := partOf(t, w.checkNow(), "tool grok 1.2"); p.Passed || !strings.HasPrefix(p.Why, "grok is not on the PATH") {
			t.Errorf("the part of the program is %+v", p)
		}
		for what, a := range workOf("sto_1", "small") {
			w.goes(what, a, w.me(), "")
		}
	})
}

func TestAMachineWhoseRolesComeToNeedAnAgentWaitsForItsCheck(t *testing.T) {
	t.Parallel()
	runsAs(t, "signed-out-later", fails("Not logged in"))
	for name, c := range map[string]struct {
		workflow string
		change   func(*trial)
	}{
		"the machine gets another role": {"written", func(w *trial) { w.canRunByFile("tester", "writer") }},
		"its role lists another workflow": {"written", func(w *trial) {
			w.put(map[string]string{"workflows/rules.toml": strings.Replace(someAgent, "[\"small\"]", "[\"small\", \"written\"]", 1)})
		}},
		"a step of its workflow has an agent": {"small", func(w *trial) { w.put(map[string]string{"workflows/small.toml": works}) }},
	} {
		for model, answers := range map[string]bool{"well": true, "signed-out-later": false} {
			t.Run(name+", and the agent is "+model, func(t *testing.T) {
				t.Parallel()
				w := newSmall(t)
				w.put(someAgentWork(model))
				w.canRunByFile("tester")
				must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
				must(t, w.learn(t.Context()))
				if now := w.checkNow(); now.State != cloud.CheckPassed {
					t.Fatalf("before the change its check is %+v", now)
				}
				a := engine.Action{Item: "sto_1", Workflow: c.workflow, Step: "first", Kind: engine.KindAgent, Agent: "coder", Writes: []string{"**"}}
				c.change(w)
				w.goes("before its agent was asked the work", a, "", "its machine check")
				if n := w.keptOf("coder"); !n.Checked.IsZero() {
					t.Fatalf("the agent was asked before the next look: %+v", n)
				}
				must(t, w.learn(t.Context()))
				if w.keptOf("coder").Checked.IsZero() {
					t.Error("the agent was not asked")
				}
				if answers {
					w.goes("once its agent answered the work", a, w.me(), "")
				} else {
					w.goes("once its agent did not answer the work", a, "", nobody+"it has not got agent coder: ")
				}
			})
		}
	}
	t.Run("another machine whose last check is older than its role", func(t *testing.T) {
		t.Parallel()
		w := newSmall(t)
		w.put(someAgentWork("well"))
		w.put(map[string]string{machinesFile: "max_stories = 2\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"writer\"]\n"})
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		a := engine.Action{Item: "sto_1", Workflow: "written", Step: "first", Kind: engine.KindAgent, Agent: "coder", Writes: []string{"**"}}
		w.joinedBy(map[string]offer{"attic": {Items: 9}})
		w.goes("before its agent was asked the work", a, "", "m2: it has not said that it has agent coder")
		w.joinedBy(map[string]offer{"attic": {Items: 9, Has: []string{agentOf("coder")}}})
		w.goes("once its agent answered the work", a, "host 2", "")
	})
}

const onlyLooks = "[can_run.roles]\norchestrator = []\ntester = [\"small\"]\nwriter = [\"written\"]\n[gates.seen]\ncommand = \"small\"\nonly_reads = true\n[gates.asked]\nask = \"small\"\nanswer = \"small\"\nonly_reads = true\n" + onlyRule

const looksOnce = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nonly_reads = true\ngates = [\"seen\", \"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n"

const inWritten = "name = \"written\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"

func rolesOf(attic string) string {
	return "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [" + attic + "]\n"
}

func newAttic(t *testing.T, roles string) *trial {
	t.Helper()
	w := newSmall(t)
	w.put(map[string]string{"workflows/rules.toml": onlyLooks, "workflows/small.toml": looksOnce, "workflows/written.toml": inWritten, machinesFile: rolesOf(roles)})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	w.isAttic()
	return w
}

func (w *trial) isAttic() {
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", Prime: true, Serves: true}, {ID: 2, Machine: "attic", This: true, Serves: true}})
}

func (w *trial) goesToAttic(what string, a engine.Action, want, because string) {
	w.t.Helper()
	w.offersIt(what, a, w.offer(w.t.Context()), want, because)
	w.isAttic()
}

func (w *trial) offersIt(what string, a engine.Action, text offers.Received, want, because string) {
	w.t.Helper()
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: text}})
	applied, err := w.Book.Applied()
	must(w.t, err)
	a.Version = applied.Current
	w.goes(what, a, want, because)
}

func TestAMachineWithoutWorkThatPushesPassesWithATokenThatOnlyReads(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		roles  string
		prime  bool
		pushes bool
	}{
		"a role that only reads":           {roles: `"tester"`},
		"a role with a script that pushes": {roles: `"tester", "writer"`, pushes: true},
		"the role that leads":              {roles: `"orchestrator", "tester"`, pushes: true},
		"a machine that leads":             {roles: `"tester"`, prime: true, pushes: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newAttic(t, c.roles)
			w.onlyReads(w.remote(""))
			w.factoryOnlyReads()
			if c.prime {
				w.role.know([]cloud.Host{{ID: 1, Machine: "nut"}, {ID: 2, Machine: "attic", This: true, Prime: true, Serves: true}})
			}
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			if c.pushes {
				if lacks := now.Lacks(); now.State != cloud.CheckFailed || len(lacks) != 1 || lacks[0].Name != remoteOf("factory") {
					t.Errorf("its check is %+v", now)
				}
				return
			}
			var names []string
			for _, p := range now.Parts {
				names = append(names, p.Name)
			}
			if want := []string{readOf("child"), readOf("factory"), repositoryOf("child"), repositoryOf("factory")}; now.State != cloud.CheckPassed || !slices.Equal(names, want) {
				t.Errorf("its check is %+v", now)
			}
			if lacks := w.lacking(); len(lacks) != 0 {
				t.Errorf("it lacks %+v", lacks)
			}
			for what, a := range workOf("sto_1", "small") {
				w.goesToAttic(what, a, "host 2", "")
			}
		})
	}
	t.Run("a machine that is alone", func(t *testing.T) {
		t.Parallel()
		w := newAttic(t, `"tester"`)
		w.role.know(nil)
		w.factoryOnlyReads()
		must(t, w.learn(t.Context()))
		if now := w.checkNow(); now.State != cloud.CheckFailed || partOf(t, now, remoteOf("factory")).Passed {
			t.Errorf("its check is %+v", now)
		}
	})
}

func TestAMachineThatCanOnlyReadARepositoryGetsItsReadingWorkAlone(t *testing.T) {
	t.Parallel()
	const reads = "the remote origin takes no push, and it can be read: only work that pushes is kept away: "
	for name, joined := range map[string]bool{"a machine that is alone": false, "a machine that stands by": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newAttic(t, `"tester", "writer"`)
			goes, to := w.goesToAttic, "host 2"
			if !joined {
				w.put(map[string]string{machinesFile: "max_stories = 9\n"})
				w.role.know(nil)
				applied, err := w.Book.Applied()
				must(t, err)
				goes, to = func(what string, a engine.Action, want, because string) {
					t.Helper()
					a.Version = applied.Current
					w.goes(what, a, want, because)
				}, w.me()
			}
			w.published()
			w.onlyReads(w.remote(""))
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			if p := partOf(t, now, remoteOf("child")); now.State != cloud.CheckPassed || p.Passed || !p.Narrow || !strings.HasPrefix(p.Why, reads) {
				t.Errorf("its check is %+v", now)
			}
			if lacks := w.lacking(); len(lacks) != 1 || lacks[0].What != remoteOf("child") || !strings.HasPrefix(lacks[0].Why, reads) {
				t.Errorf("it lacks %+v", lacks)
			}
			for what, a := range workOf("sto_1", "small") {
				goes(what+" that only reads", a, to, "")
			}
			writes := engine.Action{Item: "sto_1", Workflow: "written", Step: "first", Kind: engine.KindCommand}
			goes("a step that pushes", writes, "", "it has not got "+remoteOf("child")+": "+reads)
		})
	}
}

func TestAMachineWhoseWorkComesToPushWaitsUntilThePushWasTried(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		workflow string
		change   func(*trial)
	}{
		"the machine gets another role": {"written", func(w *trial) { w.put(map[string]string{machinesFile: rolesOf(`"tester", "writer"`)}) }},
		"its role lists another workflow": {"written", func(w *trial) {
			w.put(map[string]string{"workflows/rules.toml": strings.Replace(onlyLooks, "[\"small\"]", "[\"small\", \"written\"]", 1)})
		}},
		"a script does not only read any more": {"small", func(w *trial) {
			w.put(map[string]string{"workflows/small.toml": strings.Replace(looksOnce, "only_reads = true\n", "", 1)})
		}},
	} {
		for push, takes := range map[string]bool{"the push is taken": true, "the push is refused": false} {
			t.Run(name+", and "+push, func(t *testing.T) {
				t.Parallel()
				w := newAttic(t, `"tester"`)
				bare := w.remote("")
				w.published()
				if !takes {
					w.onlyReads(bare)
				}
				must(t, w.learn(t.Context()))
				if now := w.checkNow(); now.State != cloud.CheckPassed {
					t.Fatalf("before the change its check is %+v", now)
				}
				a := engine.Action{Item: "sto_1", Workflow: c.workflow, Step: "first", Kind: engine.KindCommand}
				c.change(w)
				w.goesToAttic("before the push was tried the step", a, "", "its machine check")
				must(t, w.learn(t.Context()))
				if takes {
					w.goesToAttic("once the push was taken the step", a, "host 2", "")
				} else {
					w.goesToAttic("once the push was refused the step", a, "", "it has not got "+remoteOf("child")+": the remote origin takes no push")
				}
			})
		}
	}
	t.Run("the machine comes to lead", func(t *testing.T) {
		t.Parallel()
		w := newAttic(t, `"tester"`)
		w.remote("")
		w.factoryOnlyReads()
		must(t, w.learn(t.Context()))
		w.role.know([]cloud.Host{{ID: 1, Machine: "nut"}, {ID: 2, Machine: "attic", This: true, Prime: true, Serves: true}})
		if now := w.checkNow(); now.State != cloud.CheckAgain || !partOf(t, now, readOf("factory")).Due {
			t.Errorf("before the push was tried its check is %+v", now)
		}
		must(t, w.learn(t.Context()))
		if now := w.checkNow(); now.State != cloud.CheckFailed || partOf(t, now, remoteOf("factory")).Passed {
			t.Errorf("after the push was refused its check is %+v", now)
		}
	})
	t.Run("a story began before its script was said to only read", func(t *testing.T) {
		t.Parallel()
		w := newAttic(t, `"tester"`)
		w.onlyReads(w.remote(""))
		w.factoryOnlyReads()
		w.put(map[string]string{"workflows/small.toml": strings.Replace(looksOnce, "only_reads = true\n", "", 1)})
		w.withRevision("sto_2")
		must(t, w.Book.Create("sto_3", engine.Created{Title: "three", Repository: "factory", Revision: engine.Revision{ID: "r1"}}, ann))
		w.begin("sto_2", "host 2")
		w.begin("sto_3", "host 2")
		w.put(map[string]string{"workflows/small.toml": looksOnce})
		must(t, w.learn(t.Context()))
		now := w.checkNow()
		if p := partOf(t, now, remoteOf("child")); now.State != cloud.CheckPassed || p.Passed || !p.Narrow || partOf(t, now, remoteOf("factory")).Passed {
			t.Errorf("its check is %+v", now)
		}
		w.goesToAttic("a step of the new version", workOf("sto_1", "small")["a step"], "host 2", "")
	})
	t.Run("another machine", func(t *testing.T) {
		t.Parallel()
		w := newAttic(t, `"tester", "writer"`)
		reads, writes := workOf("sto_1", "small")["a step"], engine.Action{Item: "sto_1", Workflow: "written", Step: "first", Kind: engine.KindCommand}
		const refused = "it takes no push"
		for said, c := range map[string]struct {
			o           offer
			reads       string
			why, writes string
		}{
			"it can be read": {offer{Has: []string{readOf("child")}}, "host 2", "it has not said that it has " + remoteOf("child"), ""},
			"it takes a push, from an earlier release":  {offer{Has: []string{remoteOf("child")}}, "host 2", "", "host 2"},
			"it takes no push, from an earlier release": {offer{Lacks: map[string]string{remoteOf("child"): refused}}, "", refused, ""},
			"it can be read, and takes no push":         {offer{Has: []string{readOf("child")}, Lacks: map[string]string{remoteOf("child"): refused}}, "host 2", refused, ""},
			"it cannot be read":                         {offer{Lacks: map[string]string{readOf("child"): "it is gone"}}, "", "it has not said that it has " + remoteOf("child"), ""},
		} {
			c.o.Items, c.o.Has = 9, append(c.o.Has, repositoryOf("child"))
			text, err := offerText(c.o)
			must(t, err)
			w.offersIt(said+": a step that only reads", reads, text, c.reads, "")
			w.offersIt(said+": a step that pushes", writes, text, c.writes, c.why)
		}
	})
}

func TestWorkWaitsUntilAPartPastItsTimeIsCheckedAgain(t *testing.T) {
	t.Parallel()
	const script = "#!/bin/sh\nstage=STAGE\nwhile [ -e $stage/held ]; do sleep 0.05; done\n[ ! -e $stage/bad ] || { echo no database here; exit 1; }\n"
	for name, fails := range map[string]bool{"it passes": false, "it fails": true} {
		t.Run("a machine that is alone, and "+name, func(t *testing.T) {
			t.Parallel()
			stage := t.TempDir()
			m := alone(t, nil)
			m.checksWith(strings.Replace(script, "STAGE", stage, 1), "")
			m.serve()
			m.until("its check passes", func() bool { return m.checkNow().State == cloud.CheckPassed })
			write(t, filepath.Join(stage, "held"), "")
			m.able.ages("script fit")
			m.raise("sto_1")
			m.waits("sto_1", "its machine check waits for what is checked again: script fit")
			if n := len(m.did("sto_1", engine.OpStarted)); n != 0 {
				t.Errorf("it was started %d times on an old result", n)
			}
			if fails {
				write(t, filepath.Join(stage, "bad"), "")
			}
			must(t, os.Remove(filepath.Join(stage, "held")))
			if !fails {
				m.until("the story ends", func() bool { return m.ended("sto_1") })
				return
			}
			m.waits("sto_1", "its machine check has not passed: script fit: no database here")
			if n := len(m.did("sto_1", engine.OpStarted)); n != 0 {
				t.Errorf("it was started %d times", n)
			}
		})
	}
	t.Run("a machine that was given it", func(t *testing.T) {
		t.Parallel()
		stage := t.TempDir()
		w := newSmall(t)
		w.checksWith(strings.Replace(script, "STAGE", stage, 1), "")
		must(t, w.learn(t.Context()))
		write(t, filepath.Join(stage, "held"), "")
		w.able.ages("script fit")
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		held, cancel := context.WithTimeout(t.Context(), every)
		defer cancel()
		if why := w.awaitsCheck(held); why != "" || held.Err() == nil {
			t.Fatalf("work does not wait while a part is checked again: %q", why)
		}
		w.Factory.carry(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		if c := w.checkNow(); c.State != cloud.CheckAgain {
			t.Errorf("its check is %+v", c)
		}
		write(t, filepath.Join(stage, "bad"), "")
		must(t, os.Remove(filepath.Join(stage, "held")))
		must(t, w.learn(t.Context()))
		w.share.all.Wait()
		var p parcel
		must(t, json.Unmarshal([]byte(w.share.tasks[7].result), &p))
		if !p.Unfit || p.Lost != "its machine check has not passed: script fit: no database here" {
			t.Errorf("it gives back %+v", p)
		}
	})
	t.Run("a machine that was given work before a check that the work needs has ended", func(t *testing.T) {
		t.Parallel()
		ran, stage := false, t.TempDir()
		write(t, filepath.Join(stage, "held"), "")
		write(t, filepath.Join(stage, "bad"), "")
		w := newSmall(t)
		w.runners = map[engine.Kind]engine.Runner{engine.KindCommand: w.runner(func(context.Context, engine.Action) (engine.Report, error) {
			ran = true
			return engine.Report{Verdict: engine.Passed}, nil
		})}
		w.namesChecks("[checks.\"a database\"]\nscript = \"fit\"\nsteps = { small = [\"first\"] }\n", "", map[string]string{"scripts/fit": strings.Replace(script, "STAGE", stage, 1)})
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		looked := make(chan error, 1)
		go func() { looked <- w.learn(t.Context()) }()
		testutil.Until(t, 20*time.Millisecond, "all but the named check has passed", func() bool { return w.checkNow().State == cloud.CheckPassed }, func() string { return "" })
		a := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindCommand, Command: "small"}
		held, cancel := context.WithTimeout(t.Context(), every)
		defer cancel()
		if why := w.lostSince(held, a); why != "" || held.Err() == nil {
			t.Errorf("the work does not wait for the check: %q", why)
		}
		w.Factory.carry(t.Context(), cloud.Lease{ID: 7}, a)
		must(t, os.Remove(filepath.Join(stage, "held")))
		must(t, <-looked)
		w.share.all.Wait()
		var p parcel
		must(t, json.Unmarshal([]byte(w.share.tasks[7].result), &p))
		if !p.Unfit || p.Lost != "it has not got check a database: no database here" || ran {
			t.Errorf("it gives back %+v, and the script ran: %v", p, ran)
		}
	})
	t.Run("a machine that was given work of an agent that fails there now", func(t *testing.T) {
		t.Parallel()
		runsAs(t, "broken-since", fails("API Error: 500"))
		w := newSmall(t)
		w.put(map[string]string{agentsFile: strings.Replace(coder, "model = \"coder\"", "model = \"broken-since\"", 1)})
		must(t, w.learn(t.Context()))
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		w.Factory.carry(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "coder"})
		w.share.all.Wait()
		var p parcel
		must(t, json.Unmarshal([]byte(w.share.tasks[7].result), &p))
		if !p.Unfit || !strings.HasPrefix(p.Lost, "it has not got agent coder: ") || !strings.Contains(p.Lost, "API Error: 500") {
			t.Errorf("it gives back %+v", p)
		}
	})
	t.Run("a machine that was given work of a repository that fails there now", func(t *testing.T) {
		t.Parallel()
		w := newSmall(t)
		w.apply()
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		must(t, os.Rename(w.child, w.child+".away"))
		must(t, w.learn(t.Context()))
		w.Factory.carry(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		w.share.all.Wait()
		var p parcel
		must(t, json.Unmarshal([]byte(w.share.tasks[7].result), &p))
		if !p.Unfit || !strings.HasPrefix(p.Lost, "it has not got repository child: ") {
			t.Errorf("it gives back %+v", p)
		}
	})
	t.Run("a machine that was given work whose tool is gone there now", func(t *testing.T) {
		t.Parallel()
		ran := false
		w := newSmall(t)
		w.put(map[string]string{toolsFile: listOf("quill", "1.2") + "workflows = [\"small\"]\n"})
		w.runners = map[engine.Kind]engine.Runner{engine.KindCommand: w.runner(func(context.Context, engine.Action) (engine.Report, error) {
			ran = true
			return engine.Report{Verdict: engine.Passed}, nil
		})}
		must(t, w.learn(t.Context()))
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		w.Factory.carry(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindCommand, Command: "small"})
		w.share.all.Wait()
		var p parcel
		must(t, json.Unmarshal([]byte(w.share.tasks[7].result), &p))
		if !p.Unfit || !strings.HasPrefix(p.Lost, "it has not got tool quill 1.2: quill is not on the PATH") || ran {
			t.Errorf("it gives back %+v, and the script ran: %v", p, ran)
		}
	})
}

func TestWorkEndsWhileTheCheckFailsAndComesAgainOnceItPasses(t *testing.T) {
	t.Parallel()
	stage := t.TempDir()
	at := func(name string) string { return filepath.Join(stage, name) }
	m := alone(t, map[string]string{"scripts/small": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hold})
	m.checksWith("#!/bin/sh\n[ ! -e "+at("bad")+" ] || { echo no database here; exit 1; }\n", "")
	m.serve()
	m.raise("sto_1")
	m.until("the first story works", func() bool { return exists(at("sto_1")) })
	write(t, at("bad"), "")
	m.able.forget("script fit")
	m.unpassed("script fit: no database here")
	m.raise("sto_2")
	m.waits("sto_2", "its machine check has not passed: script fit: no database here")
	write(t, at("open-sto_2"), "")
	write(t, at("open-sto_1"), "")
	m.until("the first story ends", func() bool { return m.ended("sto_1") })
	if one, two := len(m.did("sto_1", engine.OpStarted)), len(m.did("sto_2", engine.OpStarted)); one != 1 || two != 0 {
		t.Errorf("the story that ran was started %d times, and the other %d times", one, two)
	}
	must(t, os.Remove(at("bad")))
	m.able.forget("script fit")
	m.until("the other story ends", func() bool { return m.ended("sto_2") })
	m.unpassed()
}

func TestAMachineIsCheckedWholeWhenAnotherAsks(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "[checks.\"a database\"]\nscript = \"fit\"\n", map[string]string{"../agents.toml": coder, "../tools.toml": listOf("quill", "1.2")}, map[string]string{"fit": "echo a database\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	a.gets("quill", "1.2")
	b.gets("quill", "1.2")
	for _, m := range fl.hosts {
		m.until("its check passes", func() bool { return m.checkNow().State == cloud.CheckPassed })
	}
	for name, asked := range map[string]*member{"machine 1": a, "machine 2": b} {
		began := time.Now()
		called, c, err := a.CheckMachine(t.Context(), name)
		must(t, err)
		if !strings.Contains(called, "("+name+")") || c.State != cloud.CheckPassed || len(c.Parts) < 4 {
			t.Errorf("%s has the check %+v", called, c)
		}
		if p := partOf(t, &c, "a database"); !p.Passed || p.Why != "a database" {
			t.Errorf("%s says of the named check %+v", called, p)
		}
		for _, p := range c.Parts {
			if p.At.Before(began) || !p.At.Equal(partOf(t, asked.checkNow(), p.Name).At) {
				t.Errorf("%s of %s was not checked again there: %+v", p.Name, name, p)
			}
		}
	}
	if _, _, err := a.CheckMachine(t.Context(), "attic"); !errors.As(err, new(engine.Refusal)) || !strings.Contains(err.Error(), "this factory has no machine attic") {
		t.Errorf("a machine that is not there: %v", err)
	}
}

func TestAMachineThatCannotBeCheckedIsNamedAtOnce(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	refused := func(machine, want string) {
		t.Helper()
		_, _, err := w.CheckMachine(t.Context(), machine)
		holds(t, err, want)
	}
	refused(hostname(), "no serve runs here")
	held, err := w.lock()
	must(t, err)
	defer held.Close()
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Hosts: []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "attic"}, {ID: 3, Machine: "shed", Serves: true, Offer: offertest.Of(`{"items":1}`)}}}
	}))
	refused("cellar", "this factory has no machine cellar: it has attic, nut, shed")
	refused("attic", "attic is not checked: its serve does not run")
	refused("shed", "shed is not checked: its satelle does not know the machine check: run satelle update on it")
}

func TestTheOfferHoldsTheLastCheck(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	c := cloud.Host{Offer: w.offer(t.Context())}.Check()
	if c == nil || c.State != cloud.CheckRuns {
		t.Fatalf("before the first look the server is told %+v", c)
	}
	w.checksWith(noDatabase+"exit 1\n", "")
	began := time.Now()
	must(t, w.learn(t.Context()))
	c = cloud.Host{Offer: w.offer(t.Context())}.Check()
	if c == nil || c.State != cloud.CheckFailed || c.At.Before(began) || !partOf(t, c, "repository child").Passed {
		t.Fatalf("the server is told %+v", c)
	}
	if p := partOf(t, c, "script fit"); p.Passed || p.Why != "no database here" || p.At.Before(began) {
		t.Errorf("of the part that failed it is told %+v", p)
	}
	w.put(map[string]string{"scripts/fit": noDatabase})
	must(t, w.learn(t.Context()))
	if c = (cloud.Host{Offer: w.offer(t.Context())}).Check(); c.State != cloud.CheckPassed || len(c.Lacks()) != 0 {
		t.Errorf("after it passed the server is told %+v", c)
	}
}

const (
	slowLogin = "could not hand over the login: the update_daemon_auth request to Grok's background service timed out after 30s"
	slowModel = "slow-at-times"
)

func slowAtTimes(t *testing.T, io int) *trial {
	t.Helper()
	proc(t)
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": works, "skills/do.md": "Do it.\n",
		agentsFile: strings.Replace(coder, "\"coder\"", "\""+slowModel+"\"", 1) + "check = \"1h\"\n"})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	w.pressedBy(io)
	return w
}

func (w *trial) pressedBy(io int) {
	w.t.Helper()
	write(w.t, filepath.Join(procDir, "pressure", "io"), fmt.Sprintf("some avg10=%d avg60=0.00 avg300=0.00 total=1\n", io))
	now := time.Now()
	w.recall(now)
	must(w.t, w.measure(w.t.Context(), now))
}

func (w *trial) later(name string, by time.Duration) {
	w.t.Helper()
	kept, err := w.results()
	must(w.t, err)
	n := kept[name]
	n.Checked = n.Checked.Add(-by)
	kept[name] = n
	data, err := json.Marshal(kept)
	must(w.t, err)
	must(w.t, writeFile(w.runtime(checksFile), string(data)))
	w.able.mu.Lock()
	defer w.able.mu.Unlock()
	if at, ok := w.able.slow[name]; ok {
		w.able.slow[name] = at.Add(-by)
	}
	found := w.able.found[agentOf(name)]
	found.at, found.again, found.until = found.at.Add(-by), found.again.Add(-by), found.until.Add(-by)
	if !found.late.IsZero() {
		found.late = found.late.Add(-by)
	}
	w.able.found[agentOf(name)] = found
}

func answersWell(t *testing.T) {
	t.Helper()
	must(t, os.Remove(filepath.Join(os.Getenv("STAGE"), "as", slowModel)))
}

func TestAnAgentThatDoesNotAnswerInTimeUnderLoadIsAskedOnceMoreBeforeItsPartFails(t *testing.T) {
	step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindAgent, Agent: "coder", Writes: []string{"**"}}
	began := time.Now().Add(-24 * time.Hour)
	const again = "the request timed out again"
	for asker, by := range map[string]struct {
		asks func(*trial)
		next time.Duration
	}{
		"the machine check":   {func(w *trial) { must(w.t, w.learn(w.t.Context())) }, 15 * time.Minute},
		"the check of agents": {func(w *trial) { w.round(began) }, time.Hour},
	} {
		for name, c := range map[string]struct {
			answers bool
			io      int
		}{
			"it answers then":                           {true, 90},
			"it does not answer then":                   {false, 90},
			"it does not answer then, without the load": {false, 0},
		} {
			t.Run(asker+" asks, and "+name, func(t *testing.T) {
				w := slowAtTimes(t, 90)
				asked := func(when string, want bool) {
					t.Helper()
					before := w.keptOf("coder").Checked
					by.asks(w)
					if is := !w.keptOf("coder").Checked.Equal(before); is != want {
						t.Fatalf("that it is asked %s is %t", when, is)
					}
				}
				goesOn := func(when string) {
					t.Helper()
					now := w.checkNow()
					if p := partOf(t, now, "agent coder"); now.State != cloud.CheckPassed || !p.Passed || !strings.Contains(p.Why, "is asked once more") || !strings.Contains(p.Why, slowLogin) {
						t.Errorf("%s its check is %+v", when, now)
					}
					w.goes(when+" the work", step, w.me(), "")
				}
				must(t, w.learn(t.Context()))
				if now := w.checkNow(); now.State != cloud.CheckPassed {
					t.Fatalf("while its agent answers its check is %+v", now)
				}
				runsAs(t, slowModel, fails(slowLogin))
				w.later("coder", 7*time.Hour)
				asked("once its answer is old", true)
				slow := w.keptOf("coder").Checked
				must(t, w.learn(t.Context()))
				if !w.keptOf("coder").Checked.Equal(slow) {
					t.Fatal("it is asked twice at once")
				}
				goesOn("after the slow answer")
				w.later("coder", 30*time.Second)
				asked("after half a minute", false)
				w.later("coder", 30*time.Second)
				goesOn("while the second answer is waited for")
				if answersWell(t); !c.answers {
					runsAs(t, slowModel, fails(again))
				}
				w.pressedBy(c.io)
				asked("after a minute", true)
				second := w.keptOf("coder").Checked
				must(t, w.learn(t.Context()))
				if !w.keptOf("coder").Checked.Equal(second) {
					t.Error("it is asked a third time")
				}
				now := w.checkNow()
				p := partOf(t, now, "agent coder")
				if c.answers {
					if now.State != cloud.CheckPassed || !p.Passed || p.Why != "" {
						t.Errorf("once it answered its check is %+v", now)
					}
					return
				}
				if now.State != cloud.CheckPassed || p.Passed || !p.Narrow || !strings.Contains(p.Why, again) {
					t.Errorf("once it did not answer again its check is %+v", now)
				}
				w.goes("once it did not answer again the work", step, "", nobody+"it has not got agent coder: ")
				w.later("coder", by.next-time.Minute)
				asked("before its next time", false)
				w.later("coder", time.Minute)
				asked("at its next time", true)
				must(t, w.learn(t.Context()))
				if p := partOf(t, w.checkNow(), "agent coder"); p.Passed || !strings.Contains(p.Why, again) {
					t.Errorf("after it failed and did not answer at its next time its part is %+v", p)
				}
				w.goes("after it failed and did not answer at its next time the work", step, "", nobody+"it has not got agent coder: ")
			})
		}
	}
	t.Run("a machine whose check had not passed", func(t *testing.T) {
		w := slowAtTimes(t, 90)
		runsAs(t, slowModel, fails(slowLogin))
		must(t, os.MkdirAll(w.runtime(asksFolder), 0o700))
		text, err := json.Marshal(ask{ID: "one", Host: w.role.this(), At: time.Now()})
		must(t, err)
		must(t, writeFile(w.runtime(asksFolder, "one.json"), string(text)))
		waits := func(when string) {
			t.Helper()
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			if p := partOf(t, now, "agent coder"); now.State != cloud.CheckRuns || p.Passed || p.Why != "" || len(now.Answered) != 0 {
				t.Errorf("%s its check is %+v", when, now)
			}
			w.goes(when+" the work", step, "", "its machine check has not ended")
		}
		waits("after the slow answer")
		w.later("coder", 30*time.Second)
		waits("after half a minute")
		answersWell(t)
		w.later("coder", 30*time.Second)
		must(t, w.learn(t.Context()))
		if now := w.checkNow(); now.State != cloud.CheckPassed || !slices.Equal(now.Answered, []string{"one"}) {
			t.Errorf("once it answered its check is %+v", now)
		}
		w.goes("once it answered the work", step, w.me(), "")
	})
	t.Run("another program takes over before the second answer", func(t *testing.T) {
		w := slowAtTimes(t, 90)
		runsAs(t, slowModel, fails(slowLogin))
		must(t, w.learn(t.Context()))
		var kept, taken handover
		var lent loans
		defer lent.close()
		must(t, w.fill(&kept, &lent))
		text, err := json.Marshal(kept)
		must(t, err)
		must(t, json.Unmarshal(text, &taken))
		w.able.found, w.able.slow, w.able.parts = map[string]finding{}, nil, nil
		w.takeKnown(t.Context(), &taken, func(what string) { t.Error(what) })
		if now := w.checkNow(); now.State != cloud.CheckRuns {
			t.Errorf("before the second answer its check is %+v", now)
		}
		w.later("coder", time.Minute)
		must(t, w.learn(t.Context()))
		if now := w.checkNow(); now.State != cloud.CheckPassed || partOf(t, now, "agent coder").Passed || !strings.Contains(partOf(t, now, "agent coder").Why, slowLogin) {
			t.Errorf("after the second answer its check is %+v", now)
		}
	})
}

func TestAnAgentFailsAtOnceWhenItWasNotSlowOrTheMachineWasNotUnderLoad(t *testing.T) {
	for name, c := range map[string]struct {
		says  string
		free  []int
		fails bool
	}{
		"it is slow under load":                  {slowLogin, []int{50, 6}, false},
		"it has another fault under load":        {"API Error: 500", []int{6}, true},
		"it is slow without load":                {slowLogin, []int{50}, true},
		"it is slow once the load has gone down": {slowLogin, []int{6, 50}, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := slowAtTimes(t, 0)
			must(t, w.learn(t.Context()))
			runsAs(t, slowModel, fails(c.says))
			at := time.Now().Add(-time.Hour)
			w.recall(at)
			for _, free := range c.free {
				write(t, filepath.Join(procDir, "meminfo"), fmt.Sprintf("MemTotal: 100 kB\nMemAvailable: %d kB\n", free))
				at = at.Add(measuring)
				must(t, w.measure(t.Context(), at))
			}
			w.later("coder", 7*time.Hour)
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			if p := partOf(t, now, "agent coder"); now.State != cloud.CheckPassed || p.Passed == c.fails || p.Narrow != c.fails || !strings.Contains(p.Why, c.says) {
				t.Errorf("its check is %+v", now)
			}
		})
	}
}
