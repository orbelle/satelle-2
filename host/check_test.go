package host_test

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
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const noDatabase = "#!/bin/sh\necho no database here\n"

func TestEveryMachineChecksTheSameParts(t *testing.T) {
	testutil.Beside(t)
	want := []string{"a git remote of repository child", "a git remote of repository factory", "agent coder", "repository child", "repository factory", "script fit", "tool quill 1.2"}
	for name, is := range map[string]func(*hosttest.Member){
		"it is alone":              func(*hosttest.Member) {},
		"a person joined it":       func(m *hosttest.Member) { m.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true}, {ID: 2}}) },
		"it stands by":             func(m *hosttest.Member) { m.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2, Prime: true}}) },
		"it was started by script": func(m *hosttest.Member) { m.Trial.Starts(factory.Begun{}) },
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			m := hosttest.Alone(t, map[string]string{factory.ToolsFile: hosttest.ListOf("quill", "1.2"), factory.AgentsFile: hosttest.Coder})
			m.Gets("quill", "1.2")
			bare := m.Remote("")
			m.Published()
			m.ChecksWith("#!/bin/sh\n", "")
			is(m)
			hosttest.Must(t, m.Learn(t.Context()))
			c := m.CheckNow()
			var names []string
			for _, p := range c.Parts {
				names = append(names, p.Name)
			}
			if c.State != cloud.CheckPassed || !slices.Equal(names, want) {
				t.Errorf("its check is %+v", c)
			}
			for _, dir := range []string{m.Child, m.Root} {
				if got := hosttest.Git(t, dir, "ls-remote", "origin", "refs/heads/satelle/*"); got != "" {
					t.Errorf("the check left a branch at the git remote of %s: %s", dir, got)
				}
			}
			m.OnlyReads(bare)
			m.Able.Forget(factory.RemoteOf("child"))
			hosttest.Must(t, m.Learn(t.Context()))
			c = m.CheckNow()
			if p := hosttest.PartOf(t, c, factory.RemoteOf("child")); c.State != cloud.CheckPassed || p.Passed || !p.Narrow || !strings.Contains(p.Why, "the remote origin takes no push") {
				t.Errorf("where git takes no push its check is %+v", c)
			}
		})
	}
}

func TestTheScriptOfTheFactoryDecidesItsPart(t *testing.T) {
	testutil.Beside(t)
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
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ChecksWith(c.script, c.more)
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			p := hosttest.PartOf(t, now, "script fit")
			named := hosttest.NewSmall(t)
			named.NamesChecks("[checks.\"a database\"]\nscript = \"fit\"\nsteps = { small = [\"first\"] }\n", c.more, map[string]string{"scripts/fit": strings.Replace(c.script, "#!/bin/sh\n", "#!/bin/sh\necho it was looked for\n", 1)})
			hosttest.Must(t, named.Learn(t.Context()))
			of := named.CheckNow()
			n := hosttest.PartOf(t, of, "a database")
			if n.Passed != c.passed || of.State != cloud.CheckPassed || !strings.HasPrefix(n.Why, "it was looked for") && !strings.HasPrefix(n.Why, "fit took longer than 1s. it was looked for") {
				t.Errorf("as a named check its part is %+v, and the check %s", n, of.State)
			}
			if c.passed && n.Why != "it was looked for\nno database here" {
				t.Errorf("a named check that passed says %q", n.Why)
			}
			one, other := w.Able.Found["script fit"], named.Able.Found["check a database"]
			if lasts := func(f factory.Found) [2]time.Duration {
				return [2]time.Duration{f.Until.Sub(f.At).Round(time.Minute), f.Until.Sub(f.Again).Round(time.Second)}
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

func TestANamedCheckThatCannotWorkIsRefused(t *testing.T) {
	testutil.Beside(t)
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
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.Edit(factory.ConfigFile, "[machine]\n", c.checks+"[machine]\ncheck_time = \"1m\"\n")
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), "[gates.seen]\ncommand = \"small\"\n"+hosttest.OnlyRule)
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "plain"), "#!/bin/sh\n")
			_, err := factory.Check(w.Root)
			hosttest.Holds(t, err, c.want)
			if !c.applied {
				return
			}
			hosttest.Git(t, w.Root, "add", "--all")
			hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Name a check")
			_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
			hosttest.Holds(t, err, c.want)
		})
	}
	w := hosttest.NewSmall(t)
	w.NamesChecks(runs+"[checks.\"a scanner of ours\"]\nscript = \"small\"\nsteps = { small = [\"first\"] }\nrepositories = [\"child\"]\n", "check_time = \"1m\"\n", nil)
}

const fourSteps = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"pushes\"\n" +
	"[steps.pushes]\ncommand = \"small\"\nbefore_push = [\"clean\"]\npass = \"writes\"\nfail = \"first\"\n" +
	"[steps.writes]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ncommands = [\"small\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func TestANamedCheckKeepsAwayOnlyTheWorkThatItNames(t *testing.T) {
	testutil.Beside(t)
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
					testutil.Beside(t)
					w := hosttest.NewSmall(t)
					w.NamesChecks("[checks.\"a database\"]\nscript = \"has-database\"\n"+named+limit, "", map[string]string{
						"scripts/has-database": noDatabase + "exit 1\n", "workflows/small.toml": fourSteps, "skills/do.md": "Do it.\n", factory.AgentsFile: hosttest.Coder,
						"workflows/rules.toml": hosttest.Cleanly + "[gates.seen]\ncommand = \"small\"\n", "scripts/clean": "#!/bin/sh\n"})
					hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
					hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "factory"}, hosttest.Ann))
					applied, err := w.Book.Applied()
					hosttest.Must(t, err)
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
						text, err := hosttest.OfferText(factory.Offer{Items: 1, Lacks: lacks, Has: append(has, factory.RepositoryOf("child"), factory.RemoteOf("child"), factory.RepositoryOf("factory"), factory.RemoteOf("factory"), factory.AgentOf("coder"))})
						hosttest.Must(t, err)
						w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: text}})
					}
					all := func(when, to string, because ...string) {
						t.Helper()
						for id, limited := range map[string]bool{"sto_1": true, "sto_2": limit == ""} {
							for what, a := range works(id) {
								if !limited || !slices.Contains(kept, what) {
									w.GoesAs(when+": "+what+" of "+id, a, w.Me(), "")
									continue
								}
								for _, why := range because {
									w.GoesAs(when+": "+what+" of "+id, a, to, why)
								}
							}
						}
					}
					other(nil, nil)
					hosttest.Must(t, w.Learn(t.Context()))
					w.Able.Forget(need)
					all("before its first result", "", "it has not said that it has "+need)
					other(nil, map[string]string{need: "it is gone there"})
					hosttest.Must(t, w.Learn(t.Context()))
					if c := w.CheckNow(); c.State != cloud.CheckPassed || hosttest.PartOf(t, c, "a database").Passed {
						t.Errorf("its check is %+v", c)
					}
					because := []string{factory.Nobody, "it has not got " + need + ": no database here"}
					if joined {
						because = append(because, "it has not got "+need+": it is gone there")
					}
					all("after it failed", "", because...)
					if joined {
						other([]string{need}, nil)
						all("with the check passed on the other machine", "host 2", "")
					}
					w.Put(map[string]string{"scripts/has-database": noDatabase})
					hosttest.Must(t, w.Learn(t.Context()))
					other(nil, map[string]string{need: "it is gone there"})
					all("after it passed", w.Me(), "")
				})
			}
		}
	}
}

func TestACheckThatNamesNoWorkOnlyShowsWhatItFound(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.NamesChecks("[checks.\"a database\"]\nscript = \"fit\"\n[checks.\"a scanner\"]\nscript = \"fit\"\ngates = [\"asked\"]\n", "", map[string]string{
		"scripts/fit": noDatabase + "exit 1\n", "workflows/rules.toml": "[gates.asked]\ncommand = \"small\"\n" + hosttest.OnlyRule})
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Learn(t.Context()))
	c := w.CheckNow()
	if p := hosttest.PartOf(t, c, "a database"); c.State != cloud.CheckPassed || p.Passed || p.Why != "no database here" {
		t.Errorf("its check is %+v", c)
	}
	for what, a := range hosttest.WorkOf("sto_1", "small") {
		if a.Gate != "asked" {
			w.GoesAs(what, a, w.Me(), "")
		}
	}
	if lacks := w.Lacking(); len(lacks) != 1 || lacks[0].What != "check a scanner" {
		t.Errorf("as missing these are listed: %+v", lacks)
	}
	hosttest.Must(t, w.NoteTroubles(t.Context(), []cloud.Host{{ID: 1, Machine: "nut", This: true}}))
	if open := w.OpenTroubles(); len(open) != 1 || !strings.HasPrefix(open[0].Title, "check a scanner") {
		t.Errorf("these are raised: %+v", open)
	}
}

func TestACheckScriptThatIsNotThereIsRefused(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\ncheck = \"fit\"\n")
	refused := func(want string) {
		t.Helper()
		hosttest.Git(t, w.Root, "add", "--all")
		hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Name a check")
		_, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
		hosttest.Holds(t, err, want)
	}
	refused(`satelle.toml: machine.check names script "fit", and scripts/ does not hold it`)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "fit"), "#!/bin/sh\n")
	hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", "fit"), 0o644))
	refused(`satelle.toml: machine.check names script "fit", which is not executable`)
}

func barePath(t *testing.T, agents ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range append(agents, "claude", "agent.sh") {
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
}

func agentLike(name, program, model, more string) string {
	return "[agents." + name + "]\nprogram = \"" + program + "\"\nmodel = \"" + model + "\"\nfamily = \"" + name + "\"\nlimit = \"5m\"\n" + more
}

func TestAnAgentThatFailsDoesNotFailTheMachineCheck(t *testing.T) {
	barePath(t)
	hosttest.RunsAs(t, "signed-out", hosttest.Fails("Not logged in"))
	hosttest.RunsAs(t, "at-its-end", hosttest.Fails("You've hit your 5-hour limit"))
	hosttest.RunsAs(t, "broken", hosttest.Fails("API Error: 500"))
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
			w := hosttest.NewSmall(t)
			agents := agentLike("coder", c.program, c.model, "")
			if c.fallback != "" {
				agents = agentLike("coder", c.program, c.model, "fallback = \"spare\"\n") + agentLike("spare", "claude", c.fallback, "")
			}
			files := map[string]string{factory.AgentsFile: agents}
			if c.program == "grok" {
				files[factory.ToolsFile] = hosttest.ListOf("grok", "1.2")
			}
			w.Put(files)
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			p := hosttest.PartOf(t, now, "agent coder")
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
			if p := hosttest.PartOf(t, now, "tool grok 1.2"); p.Passed || !p.Narrow || !strings.HasPrefix(p.Why, "grok is not on the PATH") || strings.Contains(p.Why, "agent") {
				t.Errorf("the part of its program is %+v", p)
			}
		})
	}
}

func TestAnAgentThatFailsKeepsAwayOnlyItsOwnWork(t *testing.T) {
	barePath(t)
	hosttest.RunsAs(t, "broken", hosttest.Fails("API Error: 500"))
	begin := func(t *testing.T, known []cloud.Host, files map[string]string) *hosttest.Trial {
		w := hosttest.NewSmall(t)
		w.Put(files)
		w.Role.Know(known)
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		hosttest.Must(t, w.Learn(t.Context()))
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
			w := begin(t, known, map[string]string{factory.ToolsFile: hosttest.ListOf("grok", "1.2"),
				factory.AgentsFile: agentLike("coder", "claude", "broken", "") + agentLike("reader", "claude", "well", "fallback = \"coder\"\n") +
					agentLike("writer", "claude", "broken", "fallback = \"spare\"\n") + agentLike("spare", "claude", "well", "") + agentLike("drawer", "grok", "well", "")})
			does := func(agent, by string) {
				t.Helper()
				a := of(agent)
				w.GoesAs("the work of "+agent, a, w.Me(), "")
				who, err := w.Author(t.Context(), a)
				hosttest.Must(t, err)
				if who, err = w.AuthorAt(t.Context(), a, w.Me(), who); err != nil || who.Agent != by || (who.For != "") != (by != agent) {
					t.Errorf("the work of %s is done by %+v: %v", agent, who, err)
				}
			}
			all := func(when string) {
				t.Helper()
				for what, a := range hosttest.WorkOf("sto_1", "small") {
					w.GoesAs(when+": "+what, a, w.Me(), "")
				}
				does("reader", "reader")
				does("writer", "spare")
				for agent, why := range map[string]string{"coder": "API Error: 500", "drawer": "grok is not installed on this machine"} {
					who, said, _ := w.Assign(t.Context(), of(agent))
					if who != "" || !strings.HasPrefix(said, factory.Nobody) || !strings.Contains(said, "it has not got agent "+agent+": ") || !strings.Contains(said, why) {
						t.Errorf("%s: the work of %s goes to %q: %s", when, agent, who, said)
					}
				}
			}
			all("after the check")
			hosttest.Ages(&w.Able, factory.AgentOf("coder"))
			all("while the agent that failed is to be asked again")
		})
	}
	for name, slow := range map[string]bool{"the program is removed after its agent answered": false, "the program is removed while its agent is to be asked once more": true} {
		t.Run(name, func(t *testing.T) {
			real, err := filepath.Abs(filepath.Join(hosttest.Stage, "bin", "grok"))
			hosttest.Must(t, err)
			w := hosttest.NewSmall(t)
			at := filepath.Join(w.ToolsDir(), "bin", "grok")
			hosttest.Write(t, at, "#!/bin/sh\ntest \"$1\" != --version || { echo grok 1.2; exit; }\nexec "+real+" \"$@\"\n")
			hosttest.Must(t, os.Chmod(at, 0o755))
			w.Put(map[string]string{factory.ToolsFile: hosttest.ListOf("grok", "1.2"), factory.AgentsFile: agentLike("drawer", "grok", "well", "")})
			hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
			hosttest.Must(t, w.Learn(t.Context()))
			w.GoesAs("the work of the agent", of("drawer"), w.Me(), "")
			if slow {
				w.Able.Awaits("drawer", w.KeptOf("drawer").Checked)
			}
			hosttest.Must(t, os.Remove(at))
			hosttest.Ages(&w.Able, factory.ToolOf("grok", "1.2"))
			hosttest.Must(t, w.Learn(t.Context()))
			hosttest.Must(t, w.Learn(t.Context()))
			w.GoesAs("without its program the work of the agent", of("drawer"), "", factory.Nobody+"it has not got agent drawer: ")
			for what, a := range hosttest.WorkOf("sto_1", "small") {
				w.GoesAs("without it "+what, a, w.Me(), "")
			}
		})
	}
}

func TestAToolOfARepositoryOrAWorkflowKeepsAwayOnlyTheirWork(t *testing.T) {
	testutil.Beside(t)
	tool := factory.ToolOf("quill", "1.2")
	for key, of := range map[string]struct{ repository, workflow, scope string }{
		"repositories = [\"child\"]\n": {"child", "small", "repository child"},
		"workflows = [\"plain\"]\n":    {"factory", "plain", "workflow plain"},
	} {
		for state, version := range map[string]string{"missing": "", "of another version": "1.1"} {
			for name, joined := range map[string]bool{"a machine that is alone": false, "a prime that has joined": true} {
				t.Run(of.scope+", "+state+", "+name, func(t *testing.T) {
					testutil.Beside(t)
					w := hosttest.NewSmall(t)
					w.Put(map[string]string{"workflows/plain.toml": hosttest.PlainWork, factory.ToolsFile: hosttest.ListOf("quill", "1.2") + key})
					if version != "" {
						w.Gets("quill", version)
					}
					hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: of.repository, Workflow: of.workflow}, hosttest.Ann))
					hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "factory", Workflow: "small"}, hosttest.Ann))
					other := func(has bool) {
						o := factory.Offer{Items: 1, Has: []string{factory.RepositoryOf("child"), factory.RemoteOf("child"), factory.RepositoryOf("factory"), factory.RemoteOf("factory")}}
						if has {
							o.Has = append(o.Has, tool)
						} else {
							o.Lacks = map[string]string{tool: "it is gone there"}
						}
						text, err := hosttest.OfferText(o)
						hosttest.Must(t, err)
						w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: text}})
					}
					if joined {
						other(false)
					}
					hosttest.Must(t, w.Learn(t.Context()))
					c := w.CheckNow()
					if c.State != cloud.CheckPassed || slices.ContainsFunc(c.Parts, func(p cloud.Part) bool { return p.Name == tool }) {
						t.Errorf("its check is %+v", c)
					}
					for what, a := range hosttest.WorkOf("sto_1", of.workflow) {
						who, why, _ := w.Assign(t.Context(), a)
						if who != "" || !strings.HasPrefix(why, factory.Nobody) || !strings.Contains(why, "it has not got "+tool+": ") || !strings.Contains(why, "it is for "+of.scope) || strings.Contains(why, "it is gone there") != joined {
							t.Errorf("%s that needs the tool goes to %q: %s", what, who, why)
						}
					}
					for what, a := range hosttest.WorkOf("sto_2", "small") {
						w.GoesAs(what+" that does not need the tool", a, w.Me(), "")
					}
					if joined {
						other(true)
						for what, a := range hosttest.WorkOf("sto_1", of.workflow) {
							w.GoesAs(what+" with the tool on another machine", a, "host 2", "")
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

func TestARepositoryThatAMachineCannotUseKeepsAwayOnlyItsOwnWork(t *testing.T) {
	testutil.Beside(t)
	address := func(w *hosttest.Trial, to string) { hosttest.Git(w.T, w.Child, "remote", "set-url", "origin", to) }
	for state, c := range map[string]struct {
		breaks, mends func(w *hosttest.Trial, bare string)
		part, why     string
	}{
		"it is not there": {func(w *hosttest.Trial, _ string) { hosttest.Must(w.T, os.Rename(w.Child, w.Child+".away")) },
			func(w *hosttest.Trial, _ string) { hosttest.Must(w.T, os.Rename(w.Child+".away", w.Child)) }, factory.RepositoryOf("child"), "child"},
		"its remote cannot be read": {func(w *hosttest.Trial, bare string) { address(w, bare+".gone") }, address, factory.RemoteOf("child"), "branch main of the remote origin cannot be read"},
		"its remote takes no push":  {(*hosttest.Trial).OnlyReads, address, factory.RemoteOf("child"), "the remote origin takes no push"},
	} {
		for name, known := range aloneAndJoined() {
			t.Run(state+", "+name, func(t *testing.T) {
				testutil.Beside(t)
				w := hosttest.NewSmall(t)
				w.ApplyNow()
				w.Role.Know(known)
				w.RaisesInEach()
				bare := w.Remote("")
				c.breaks(w, bare)
				hosttest.Must(t, w.Learn(t.Context()))
				now := w.CheckNow()
				if p := hosttest.PartOf(t, now, c.part); now.State != cloud.CheckPassed || p.Passed || !strings.Contains(p.Why, c.why) {
					t.Errorf("its check is %+v", now)
				}
				w.GoesNowhere("while it fails", "sto_child", "it has not got "+c.part+": ")
				w.GoesHere("while it fails", "sto_factory", "sto_none")
				c.mends(w, bare)
				hosttest.Ages(&w.Able, factory.RepositoryOf("child"))
				hosttest.Ages(&w.Able, factory.RemoteOf("child"))
				hosttest.Must(t, w.Learn(t.Context()))
				w.GoesHere("once it works", "sto_child", "sto_factory", "sto_none")
			})
		}
	}
}

func TestTheRepositoryOfTheFactoryIsNeededForAllWork(t *testing.T) {
	testutil.Beside(t)
	for name, known := range aloneAndJoined() {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			w.Role.Know(known)
			w.RaisesInEach()
			w.FactoryOnlyReads()
			hosttest.Must(t, os.Rename(w.Child, w.Child+".away"))
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			if lacks := now.Lacks(); now.State != cloud.CheckFailed || len(lacks) != 1 || lacks[0].Name != factory.RemoteOf("factory") {
				t.Errorf("its check is %+v", now)
			}
			for _, id := range []string{"sto_child", "sto_factory", "sto_none"} {
				w.GoesNowhere("while it fails", id, "its machine check has not passed: "+factory.RemoteOf("factory")+": the remote origin takes no push")
			}
		})
	}
}

func TestARepositoryThatIsAddedGetsNoWorkBeforeItWasLookedAt(t *testing.T) {
	testutil.Beside(t)
	for name, known := range aloneAndJoined() {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			w.Role.Know(known)
			hosttest.Must(t, w.Learn(t.Context()))
			w.Edit(factory.ConfigFile, "[machine]\n", "[repositories.moon]\npath = \"../moon\"\nbranch = \"main\"\n[machine]\n")
			w.Put(nil)
			hosttest.Must(t, w.Book.Create("sto_moon", engine.Created{Title: "moon", Repository: "moon"}, hosttest.Ann))
			hosttest.Must(t, w.Book.Create("sto_child", engine.Created{Title: "child", Repository: "child"}, hosttest.Ann))
			for what, a := range hosttest.WorkOf("sto_moon", "small") {
				w.GoesAs("before the look "+what, a, "", "its machine check waits for what is checked again")
			}
			hosttest.Must(t, w.Learn(t.Context()))
			w.GoesNowhere("after the look", "sto_moon", "it has not got repository moon: ")
			w.GoesHere("after the look", "sto_child")
		})
	}
}

func TestOnlyAMachineWithWorkOfAnAgentIsCheckedForAgents(t *testing.T) {
	testutil.Beside(t)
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
			testutil.Beside(t)
			asked := filepath.Join(t.TempDir(), "asked")
			model, tried := "out-"+strings.ReplaceAll(name, " ", "-"), "tried-"+strings.ReplaceAll(name, " ", "-")
			for _, as := range []string{model, tried} {
				hosttest.RunsAs(t, as, "echo "+as+" >> "+asked+"\n"+hosttest.Fails("Not logged in"))
			}
			w := hosttest.NewSmall(t)
			w.Put(hosttest.SomeAgentWork(model))
			if c.file != nil {
				w.CanRunByFile(c.file...)
			}
			w.Begun.CanRun = c.start
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			s, err := w.Status(t.Context())
			hosttest.Must(t, err)
			if c.calls {
				if p := hosttest.PartOf(t, now, "agent coder"); now.State != cloud.CheckPassed || p.Passed || !strings.Contains(p.Why, "Not logged in") || len(s.Agents) != 1 {
					t.Errorf("its check is %+v, and status shows the agents %+v", now, s.Agents)
				}
				return
			}
			passes := func(when string) {
				t.Helper()
				now := w.CheckNow()
				if now.State != cloud.CheckPassed || slices.ContainsFunc(now.Parts, func(p cloud.Part) bool { return strings.HasPrefix(p.Name, cloud.OfAgent) }) {
					t.Errorf("%s its check is %+v", when, now)
				}
				if factory.Exists(asked) {
					t.Errorf("%s these were asked:\n%s", when, hosttest.Read(t, filepath.Dir(asked), "asked"))
				}
			}
			passes("at first")
			w.Round(time.Now())
			passes("after a round of questions")
			if s, err = w.Status(t.Context()); err != nil || len(s.Agents) != 0 {
				t.Errorf("status shows the agents %+v: %v", s.Agents, err)
			}
			w.Allows("first", "")
			w.Tried(w.Beside(func() { w.Edit(factory.AgentsFile, model, tried) }))
			w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
			hosttest.Must(t, w.Learn(t.Context()))
			passes("beside a trial with another agent")
		})
	}
}

func TestAMachineWithoutWorkOfAnAgentStillNeedsEveryOtherPart(t *testing.T) {
	hosttest.RunsAs(t, "signed-out-of-all", hosttest.Fails("Not logged in"))
	for name, c := range map[string]struct {
		change    func(*testing.T, *hosttest.Trial)
		part, why string
	}{
		"a tool": {func(_ *testing.T, w *hosttest.Trial) {
			w.Put(map[string]string{factory.ToolsFile: hosttest.ListOf("quill", "1.2")})
		}, "tool quill 1.2", "quill is not on the PATH"},
		"a push":     {func(_ *testing.T, w *hosttest.Trial) { w.FactoryOnlyReads() }, factory.RemoteOf("factory"), "the remote origin takes no push"},
		"the script": {func(_ *testing.T, w *hosttest.Trial) { w.ChecksWith(noDatabase+"exit 1\n", "") }, "script fit", "no database here"},
	} {
		t.Run(name, func(t *testing.T) {
			w := hosttest.NewSmall(t)
			w.Put(hosttest.SomeAgentWork("signed-out-of-all"))
			w.Begun.CanRun = []string{"tester", "checker"}
			c.change(t, w)
			hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			if lacks := now.Lacks(); now.State != cloud.CheckFailed || len(lacks) != 1 || lacks[0].Name != c.part || !strings.Contains(lacks[0].Why, c.why) {
				t.Errorf("its check is %+v", now)
			}
			for what, a := range hosttest.WorkOf("sto_1", "small") {
				w.GoesAs(what, a, "", factory.Nobody+"its machine check has not passed: "+c.part)
			}
		})
	}
	t.Run("but not the program of an agent", func(t *testing.T) {
		barePath(t)
		w := hosttest.NewSmall(t)
		w.Put(hosttest.SomeAgentWork("signed-out-of-all"))
		w.Put(map[string]string{factory.ToolsFile: hosttest.ListOf("grok", "1.2"), factory.AgentsFile: strings.Replace(hosttest.Coder, "\"claude\"", "\"grok\"", 1)})
		w.Begun.CanRun = []string{"tester", "checker"}
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		hosttest.Must(t, w.Learn(t.Context()))
		if p := hosttest.PartOf(t, w.CheckNow(), "tool grok 1.2"); p.Passed || !strings.HasPrefix(p.Why, "grok is not on the PATH") {
			t.Errorf("the part of the program is %+v", p)
		}
		for what, a := range hosttest.WorkOf("sto_1", "small") {
			w.GoesAs(what, a, w.Me(), "")
		}
	})
}

func TestAMachineWhoseRolesComeToNeedAnAgentWaitsForItsCheck(t *testing.T) {
	testutil.Beside(t)
	hosttest.RunsAs(t, "signed-out-later", hosttest.Fails("Not logged in"))
	for name, c := range map[string]struct {
		workflow string
		change   func(*hosttest.Trial)
	}{
		"the machine gets another role": {"written", func(w *hosttest.Trial) { w.CanRunByFile("tester", "writer") }},
		"its role lists another workflow": {"written", func(w *hosttest.Trial) {
			w.Put(map[string]string{"workflows/rules.toml": strings.Replace(hosttest.SomeAgent, "[\"small\"]", "[\"small\", \"written\"]", 1)})
		}},
		"a step of its workflow has an agent": {"small", func(w *hosttest.Trial) { w.Put(map[string]string{"workflows/small.toml": hosttest.Works}) }},
	} {
		for model, answers := range map[string]bool{"well": true, "signed-out-later": false} {
			t.Run(name+", and the agent is "+model, func(t *testing.T) {
				testutil.Beside(t)
				w := hosttest.NewSmall(t)
				w.Put(hosttest.SomeAgentWork(model))
				w.CanRunByFile("tester")
				hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
				hosttest.Must(t, w.Learn(t.Context()))
				if now := w.CheckNow(); now.State != cloud.CheckPassed {
					t.Fatalf("before the change its check is %+v", now)
				}
				a := engine.Action{Item: "sto_1", Workflow: c.workflow, Step: "first", Kind: engine.KindAgent, Agent: "coder", Writes: []string{"**"}}
				c.change(w)
				w.GoesAs("before its agent was asked the work", a, "", "its machine check")
				if n := w.KeptOf("coder"); !n.Checked.IsZero() {
					t.Fatalf("the agent was asked before the next look: %+v", n)
				}
				hosttest.Must(t, w.Learn(t.Context()))
				if w.KeptOf("coder").Checked.IsZero() {
					t.Error("the agent was not asked")
				}
				if answers {
					w.GoesAs("once its agent answered the work", a, w.Me(), "")
				} else {
					w.GoesAs("once its agent did not answer the work", a, "", factory.Nobody+"it has not got agent coder: ")
				}
			})
		}
	}
	t.Run("another machine whose last check is older than its role", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.Put(hosttest.SomeAgentWork("well"))
		w.Put(map[string]string{factory.MachinesFile: "max_stories = 2\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"writer\"]\n"})
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		a := engine.Action{Item: "sto_1", Workflow: "written", Step: "first", Kind: engine.KindAgent, Agent: "coder", Writes: []string{"**"}}
		w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9}})
		w.GoesAs("before its agent was asked the work", a, "", "m2: it has not said that it has agent coder")
		w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, Has: []string{factory.AgentOf("coder")}}})
		w.GoesAs("once its agent answered the work", a, "host 2", "")
	})
}

func TestWorkWaitsUntilAPartPastItsTimeIsCheckedAgain(t *testing.T) {
	testutil.Beside(t)
	const script = "#!/bin/sh\nstage=STAGE\nwhile [ -e $stage/held ]; do sleep 0.05; done\n[ ! -e $stage/bad ] || { echo no database here; exit 1; }\n"
	for name, fails := range map[string]bool{"it passes": false, "it fails": true} {
		t.Run("a machine that is alone, and "+name, func(t *testing.T) {
			testutil.Beside(t)
			stage := t.TempDir()
			m := hosttest.Alone(t, nil)
			m.ChecksWith(strings.Replace(script, "STAGE", stage, 1), "")
			m.ServeNow()
			m.Until("its check passes", func() bool { return m.CheckNow().State == cloud.CheckPassed })
			hosttest.Write(t, filepath.Join(stage, "held"), "")
			hosttest.Ages(&m.Able, "script fit")
			m.RaiseAt("sto_1")
			m.Waits("sto_1", "its machine check waits for what is checked again: script fit")
			if n := len(m.Did("sto_1", engine.OpStarted)); n != 0 {
				t.Errorf("it was started %d times on an old result", n)
			}
			if fails {
				hosttest.Write(t, filepath.Join(stage, "bad"), "")
			}
			hosttest.Must(t, os.Remove(filepath.Join(stage, "held")))
			if !fails {
				m.Until("the story ends", func() bool { return m.Ended("sto_1") })
				return
			}
			m.Waits("sto_1", "its machine check has not passed: script fit: no database here")
			if n := len(m.Did("sto_1", engine.OpStarted)); n != 0 {
				t.Errorf("it was started %d times", n)
			}
		})
	}
	t.Run("a machine that was given it", func(t *testing.T) {
		testutil.Beside(t)
		stage := t.TempDir()
		w := hosttest.NewSmall(t)
		w.ChecksWith(strings.Replace(script, "STAGE", stage, 1), "")
		hosttest.Must(t, w.Learn(t.Context()))
		hosttest.Write(t, filepath.Join(stage, "held"), "")
		hosttest.Ages(&w.Able, "script fit")
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		held, cancel := context.WithTimeout(t.Context(), factory.Every)
		defer cancel()
		if why := w.AwaitsCheck(held); why != "" || held.Err() == nil {
			t.Fatalf("work does not wait while a part is checked again: %q", why)
		}
		w.Factory.CarryAction(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		if c := w.CheckNow(); c.State != cloud.CheckAgain {
			t.Errorf("its check is %+v", c)
		}
		hosttest.Write(t, filepath.Join(stage, "bad"), "")
		hosttest.Must(t, os.Remove(filepath.Join(stage, "held")))
		hosttest.Must(t, w.Learn(t.Context()))
		w.Share.All.Wait()
		var p factory.Parcel
		hosttest.Must(t, json.Unmarshal([]byte(w.Share.Tasks[7].Result), &p))
		if !p.Unfit || p.Lost != "its machine check has not passed: script fit: no database here" {
			t.Errorf("it gives back %+v", p)
		}
	})
	t.Run("a machine that was given work before a check that the work needs has ended", func(t *testing.T) {
		testutil.Beside(t)
		ran, stage := false, t.TempDir()
		hosttest.Write(t, filepath.Join(stage, "held"), "")
		hosttest.Write(t, filepath.Join(stage, "bad"), "")
		w := hosttest.NewSmall(t)
		w.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
			ran = true
			return engine.Report{Verdict: engine.Passed}, nil
		})}
		w.NamesChecks("[checks.\"a database\"]\nscript = \"fit\"\nsteps = { small = [\"first\"] }\n", "", map[string]string{"scripts/fit": strings.Replace(script, "STAGE", stage, 1)})
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		looked := make(chan error, 1)
		go func() { looked <- w.Learn(t.Context()) }()
		testutil.Until(t, 20*time.Millisecond, "all but the named check has passed", func() bool { return w.CheckNow().State == cloud.CheckPassed }, func() string { return "" })
		a := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindCommand, Command: "small"}
		held, cancel := context.WithTimeout(t.Context(), factory.Every)
		defer cancel()
		if why := w.LostSince(held, a); why != "" || held.Err() == nil {
			t.Errorf("the work does not wait for the check: %q", why)
		}
		w.Factory.CarryAction(t.Context(), cloud.Lease{ID: 7}, a)
		hosttest.Must(t, os.Remove(filepath.Join(stage, "held")))
		hosttest.Must(t, <-looked)
		w.Share.All.Wait()
		var p factory.Parcel
		hosttest.Must(t, json.Unmarshal([]byte(w.Share.Tasks[7].Result), &p))
		if !p.Unfit || p.Lost != "it has not got check a database: no database here" || ran {
			t.Errorf("it gives back %+v, and the script ran: %v", p, ran)
		}
	})
	t.Run("a machine that was given work of an agent that fails there now", func(t *testing.T) {
		testutil.Beside(t)
		hosttest.RunsAs(t, "broken-since", hosttest.Fails("API Error: 500"))
		w := hosttest.NewSmall(t)
		w.Put(map[string]string{factory.AgentsFile: strings.Replace(hosttest.Coder, "model = \"coder\"", "model = \"broken-since\"", 1)})
		hosttest.Must(t, w.Learn(t.Context()))
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		w.Factory.CarryAction(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "coder"})
		w.Share.All.Wait()
		var p factory.Parcel
		hosttest.Must(t, json.Unmarshal([]byte(w.Share.Tasks[7].Result), &p))
		if !p.Unfit || !strings.HasPrefix(p.Lost, "it has not got agent coder: ") || !strings.Contains(p.Lost, "API Error: 500") {
			t.Errorf("it gives back %+v", p)
		}
	})
	t.Run("a machine that was given work of a repository that fails there now", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		hosttest.Must(t, os.Rename(w.Child, w.Child+".away"))
		hosttest.Must(t, w.Learn(t.Context()))
		w.Factory.CarryAction(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"})
		w.Share.All.Wait()
		var p factory.Parcel
		hosttest.Must(t, json.Unmarshal([]byte(w.Share.Tasks[7].Result), &p))
		if !p.Unfit || !strings.HasPrefix(p.Lost, "it has not got repository child: ") {
			t.Errorf("it gives back %+v", p)
		}
	})
	t.Run("a machine that was given work whose tool is gone there now", func(t *testing.T) {
		testutil.Beside(t)
		ran := false
		w := hosttest.NewSmall(t)
		w.Put(map[string]string{factory.ToolsFile: hosttest.ListOf("quill", "1.2") + "workflows = [\"small\"]\n"})
		w.Runners = map[engine.Kind]engine.Runner{engine.KindCommand: w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
			ran = true
			return engine.Report{Verdict: engine.Passed}, nil
		})}
		hosttest.Must(t, w.Learn(t.Context()))
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		w.Factory.CarryAction(t.Context(), cloud.Lease{ID: 7}, engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindCommand, Command: "small"})
		w.Share.All.Wait()
		var p factory.Parcel
		hosttest.Must(t, json.Unmarshal([]byte(w.Share.Tasks[7].Result), &p))
		if !p.Unfit || !strings.HasPrefix(p.Lost, "it has not got tool quill 1.2: quill is not on the PATH") || ran {
			t.Errorf("it gives back %+v, and the script ran: %v", p, ran)
		}
	})
}

func TestWorkEndsWhileTheCheckFailsAndComesAgainOnceItPasses(t *testing.T) {
	testutil.Beside(t)
	stage := t.TempDir()
	at := func(name string) string { return filepath.Join(stage, name) }
	m := hosttest.Alone(t, map[string]string{"scripts/small": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hosttest.Hold})
	m.ChecksWith("#!/bin/sh\n[ ! -e "+at("bad")+" ] || { echo no database here; exit 1; }\n", "")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Until("the first story works", func() bool { return factory.Exists(at("sto_1")) })
	hosttest.Write(t, at("bad"), "")
	m.Able.Forget("script fit")
	m.Unpassed("script fit: no database here")
	m.RaiseAt("sto_2")
	m.Waits("sto_2", "its machine check has not passed: script fit: no database here")
	hosttest.Write(t, at("open-sto_2"), "")
	hosttest.Write(t, at("open-sto_1"), "")
	m.Until("the first story ends", func() bool { return m.Ended("sto_1") })
	if one, two := len(m.Did("sto_1", engine.OpStarted)), len(m.Did("sto_2", engine.OpStarted)); one != 1 || two != 0 {
		t.Errorf("the story that ran was started %d times, and the other %d times", one, two)
	}
	hosttest.Must(t, os.Remove(at("bad")))
	m.Able.Forget("script fit")
	m.Until("the other story ends", func() bool { return m.Ended("sto_2") })
	m.Unpassed()
}

func TestAMachineIsCheckedWholeWhenAnotherAsks(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "[checks.\"a database\"]\nscript = \"fit\"\n", map[string]string{"../agents.toml": hosttest.Coder, "../tools.toml": hosttest.ListOf("quill", "1.2")}, map[string]string{"fit": "echo a database\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.Gets("quill", "1.2")
	b.Gets("quill", "1.2")
	for _, m := range fl.Hosts {
		m.Until("its check passes", func() bool { return m.CheckNow().State == cloud.CheckPassed })
	}
	for name, asked := range map[string]*hosttest.Member{"machine 1": a, "machine 2": b} {
		began := time.Now()
		called, c, err := a.CheckMachine(t.Context(), name)
		hosttest.Must(t, err)
		if !strings.Contains(called, "("+name+")") || c.State != cloud.CheckPassed || len(c.Parts) < 4 {
			t.Errorf("%s has the check %+v", called, c)
		}
		if p := hosttest.PartOf(t, &c, "a database"); !p.Passed || p.Why != "a database" {
			t.Errorf("%s says of the named check %+v", called, p)
		}
		for _, p := range c.Parts {
			if p.At.Before(began) || !p.At.Equal(hosttest.PartOf(t, asked.CheckNow(), p.Name).At) {
				t.Errorf("%s of %s was not checked again there: %+v", p.Name, name, p)
			}
		}
	}
	if _, _, err := a.CheckMachine(t.Context(), "attic"); !errors.As(err, new(engine.Refusal)) || !strings.Contains(err.Error(), "this factory has no machine attic") {
		t.Errorf("a machine that is not there: %v", err)
	}
}

func TestAMachineThatCannotBeCheckedIsNamedAtOnce(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	refused := func(machine, want string) {
		t.Helper()
		_, _, err := w.CheckMachine(t.Context(), machine)
		hosttest.Holds(t, err, want)
	}
	refused(factory.Hostname(), "no serve runs here")
	held, err := w.Lock()
	hosttest.Must(t, err)
	defer held.Close()
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Hosts: []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "attic"}, {ID: 3, Machine: "shed", Serves: true, Offer: offertest.Of(`{"items":1}`)}}}
	}))
	refused("cellar", "this factory has no machine cellar: it has attic, nut, shed")
	refused("attic", "attic is not checked: its serve does not run")
	refused("shed", "shed is not checked: its satelle does not know the machine check: run satelle update on it")
}

func TestTheOfferHoldsTheLastCheck(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	c := cloud.Host{Offer: w.Offer(t.Context())}.Check()
	if c == nil || c.State != cloud.CheckRuns {
		t.Fatalf("before the first look the server is told %+v", c)
	}
	w.ChecksWith(noDatabase+"exit 1\n", "")
	began := time.Now()
	hosttest.Must(t, w.Learn(t.Context()))
	c = cloud.Host{Offer: w.Offer(t.Context())}.Check()
	if c == nil || c.State != cloud.CheckFailed || c.At.Before(began) || !hosttest.PartOf(t, c, "repository child").Passed {
		t.Fatalf("the server is told %+v", c)
	}
	if p := hosttest.PartOf(t, c, "script fit"); p.Passed || p.Why != "no database here" || p.At.Before(began) {
		t.Errorf("of the part that failed it is told %+v", p)
	}
	w.Put(map[string]string{"scripts/fit": noDatabase})
	hosttest.Must(t, w.Learn(t.Context()))
	if c = (cloud.Host{Offer: w.Offer(t.Context())}).Check(); c.State != cloud.CheckPassed || len(c.Lacks()) != 0 {
		t.Errorf("after it passed the server is told %+v", c)
	}
}

func answersWell(t *testing.T) {
	t.Helper()
	hosttest.Must(t, os.Remove(filepath.Join(os.Getenv("STAGE"), "as", hosttest.SlowModel)))
}

func TestAnAgentThatDoesNotAnswerInTimeUnderLoadIsAskedOnceMoreBeforeItsPartFails(t *testing.T) {
	step := engine.Action{Item: "sto_1", Workflow: "small", Step: "first", Kind: engine.KindAgent, Agent: "coder", Writes: []string{"**"}}
	began := time.Now().Add(-24 * time.Hour)
	const again = "the request timed out again"
	for asker, by := range map[string]struct {
		asks func(*hosttest.Trial)
		next time.Duration
	}{
		"the machine check":   {func(w *hosttest.Trial) { hosttest.Must(w.T, w.Learn(w.T.Context())) }, 15 * time.Minute},
		"the check of agents": {func(w *hosttest.Trial) { w.Round(began) }, time.Hour},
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
				w := hosttest.SlowAtTimes(t, 90)
				asked := func(when string, want bool) {
					t.Helper()
					before := w.KeptOf("coder").Checked
					by.asks(w)
					if is := !w.KeptOf("coder").Checked.Equal(before); is != want {
						t.Fatalf("that it is asked %s is %t", when, is)
					}
				}
				goesOn := func(when string) {
					t.Helper()
					now := w.CheckNow()
					if p := hosttest.PartOf(t, now, "agent coder"); now.State != cloud.CheckPassed || !p.Passed || !strings.Contains(p.Why, "is asked once more") || !strings.Contains(p.Why, hosttest.SlowLogin) {
						t.Errorf("%s its check is %+v", when, now)
					}
					w.GoesAs(when+" the work", step, w.Me(), "")
				}
				hosttest.Must(t, w.Learn(t.Context()))
				if now := w.CheckNow(); now.State != cloud.CheckPassed {
					t.Fatalf("while its agent answers its check is %+v", now)
				}
				hosttest.RunsAs(t, hosttest.SlowModel, hosttest.Fails(hosttest.SlowLogin))
				w.Later("coder", 7*time.Hour)
				asked("once its answer is old", true)
				slow := w.KeptOf("coder").Checked
				hosttest.Must(t, w.Learn(t.Context()))
				if !w.KeptOf("coder").Checked.Equal(slow) {
					t.Fatal("it is asked twice at once")
				}
				goesOn("after the slow answer")
				w.Later("coder", 30*time.Second)
				asked("after half a minute", false)
				w.Later("coder", 30*time.Second)
				goesOn("while the second answer is waited for")
				if answersWell(t); !c.answers {
					hosttest.RunsAs(t, hosttest.SlowModel, hosttest.Fails(again))
				}
				w.PressedBy(c.io)
				asked("after a minute", true)
				second := w.KeptOf("coder").Checked
				hosttest.Must(t, w.Learn(t.Context()))
				if !w.KeptOf("coder").Checked.Equal(second) {
					t.Error("it is asked a third time")
				}
				now := w.CheckNow()
				p := hosttest.PartOf(t, now, "agent coder")
				if c.answers {
					if now.State != cloud.CheckPassed || !p.Passed || p.Why != "" {
						t.Errorf("once it answered its check is %+v", now)
					}
					return
				}
				if now.State != cloud.CheckPassed || p.Passed || !p.Narrow || !strings.Contains(p.Why, again) {
					t.Errorf("once it did not answer again its check is %+v", now)
				}
				w.GoesAs("once it did not answer again the work", step, "", factory.Nobody+"it has not got agent coder: ")
				w.Later("coder", by.next-time.Minute)
				asked("before its next time", false)
				w.Later("coder", time.Minute)
				asked("at its next time", true)
				hosttest.Must(t, w.Learn(t.Context()))
				if p := hosttest.PartOf(t, w.CheckNow(), "agent coder"); p.Passed || !strings.Contains(p.Why, again) {
					t.Errorf("after it failed and did not answer at its next time its part is %+v", p)
				}
				w.GoesAs("after it failed and did not answer at its next time the work", step, "", factory.Nobody+"it has not got agent coder: ")
			})
		}
	}
	t.Run("a machine whose check had not passed", func(t *testing.T) {
		w := hosttest.SlowAtTimes(t, 90)
		hosttest.RunsAs(t, hosttest.SlowModel, hosttest.Fails(hosttest.SlowLogin))
		hosttest.Must(t, os.MkdirAll(w.Runtime(host.AsksFolder), 0o700))
		text, err := json.Marshal(factory.Ask{ID: "one", Host: w.Role.This(), At: time.Now()})
		hosttest.Must(t, err)
		hosttest.Must(t, factory.WriteFile(w.Runtime(host.AsksFolder, "one.json"), string(text)))
		waits := func(when string) {
			t.Helper()
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			if p := hosttest.PartOf(t, now, "agent coder"); now.State != cloud.CheckRuns || p.Passed || p.Why != "" || len(now.Answered) != 0 {
				t.Errorf("%s its check is %+v", when, now)
			}
			w.GoesAs(when+" the work", step, "", "its machine check has not ended")
		}
		waits("after the slow answer")
		w.Later("coder", 30*time.Second)
		waits("after half a minute")
		answersWell(t)
		w.Later("coder", 30*time.Second)
		hosttest.Must(t, w.Learn(t.Context()))
		if now := w.CheckNow(); now.State != cloud.CheckPassed || !slices.Equal(now.Answered, []string{"one"}) {
			t.Errorf("once it answered its check is %+v", now)
		}
		w.GoesAs("once it answered the work", step, w.Me(), "")
	})
	t.Run("another program takes over before the second answer", func(t *testing.T) {
		w := hosttest.SlowAtTimes(t, 90)
		hosttest.RunsAs(t, hosttest.SlowModel, hosttest.Fails(hosttest.SlowLogin))
		hosttest.Must(t, w.Learn(t.Context()))
		var kept, taken factory.Handover
		var lent factory.Loans
		defer lent.Close()
		hosttest.Must(t, w.Fill(&kept, &lent))
		text, err := json.Marshal(kept)
		hosttest.Must(t, err)
		hosttest.Must(t, json.Unmarshal(text, &taken))
		w.Able.Found, w.Able.Slow, w.Able.Parts = map[string]factory.Found{}, nil, nil
		w.TakeKnown(t.Context(), &taken, func(what string) { t.Error(what) })
		if now := w.CheckNow(); now.State != cloud.CheckRuns {
			t.Errorf("before the second answer its check is %+v", now)
		}
		w.Later("coder", time.Minute)
		hosttest.Must(t, w.Learn(t.Context()))
		if now := w.CheckNow(); now.State != cloud.CheckPassed || hosttest.PartOf(t, now, "agent coder").Passed || !strings.Contains(hosttest.PartOf(t, now, "agent coder").Why, hosttest.SlowLogin) {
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
		"it is slow under load":                  {hosttest.SlowLogin, []int{50, 6}, false},
		"it has another fault under load":        {"API Error: 500", []int{6}, true},
		"it is slow without load":                {hosttest.SlowLogin, []int{50}, true},
		"it is slow once the load has gone down": {hosttest.SlowLogin, []int{6, 50}, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := hosttest.SlowAtTimes(t, 0)
			hosttest.Must(t, w.Learn(t.Context()))
			hosttest.RunsAs(t, hosttest.SlowModel, hosttest.Fails(c.says))
			at := time.Now().Add(-time.Hour)
			w.Recall(at)
			for _, free := range c.free {
				hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), fmt.Sprintf("MemTotal: 100 kB\nMemAvailable: %d kB\n", free))
				at = at.Add(factory.Measuring)
				hosttest.Must(t, w.Measure(t.Context(), at))
			}
			w.Later("coder", 7*time.Hour)
			hosttest.Must(t, w.Learn(t.Context()))
			now := w.CheckNow()
			if p := hosttest.PartOf(t, now, "agent coder"); now.State != cloud.CheckPassed || p.Passed == c.fails || p.Narrow != c.fails || !strings.Contains(p.Why, c.says) {
				t.Errorf("its check is %+v", now)
			}
		})
	}
}
