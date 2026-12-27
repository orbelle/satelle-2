package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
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

func TestEveryMachineChecksTheSameParts(t *testing.T) {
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
			if p := partOf(t, c, remoteOf("child")); c.State != cloud.CheckFailed || p.Passed || !strings.Contains(p.Why, "the remote origin takes no push") {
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

func TestAnAgentPassesWhereItsFallbackAnswers(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude", "agent.sh"} {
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
	runsAs(t, "signed-out", fails("Not logged in"))
	runsAs(t, "at-its-end", fails("You've hit your 5-hour limit"))
	runsAs(t, "broken", fails("API Error: 500"))
	agent := func(name, program, model, more string) string {
		return "[agents." + name + "]\nprogram = \"" + program + "\"\nmodel = \"" + model + "\"\nfamily = \"" + name + "\"\nlimit = \"5m\"\n" + more
	}
	const grokTool = "tool grok 1.2"
	for name, c := range map[string]struct {
		program, model, fallback string
		passed                   bool
		why                      []string
	}{
		"it answers":          {"claude", "well", "", true, nil},
		"it is at its limit":  {"claude", "at-its-end", "", true, nil},
		"it is not signed in": {"claude", "signed-out", "", false, []string{"Not logged in"}},
		"it is not signed in, and its fallback answers":         {"claude", "signed-out", "well", true, []string{"not signed in; its fallback spare answers"}},
		"it is not signed in, and its fallback is at its limit": {"claude", "signed-out", "at-its-end", true, []string{"not signed in; its fallback spare answers"}},
		"it is not signed in, and its fallback fails":           {"claude", "signed-out", "broken", false, []string{"Not logged in", "its fallback spare does not answer", "API Error: 500"}},
		"it is not installed":                                   {"grok", "well", "", false, []string{"grok is not installed on this machine"}},
		"it is not installed, and its fallback answers":         {"grok", "well", "well", true, []string{"not installed; its fallback spare answers"}},
		"it fails otherwise, and its fallback answers":          {"claude", "broken", "well", false, []string{"API Error: 500"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSmall(t)
			agents := agent("coder", c.program, c.model, "")
			if c.fallback != "" {
				agents = agent("coder", c.program, c.model, "fallback = \"spare\"\n") + agent("spare", "claude", c.fallback, "")
			}
			files := map[string]string{agentsFile: agents}
			if c.program == "grok" {
				files[toolsFile] = listOf("grok", "1.2")
			}
			w.put(files)
			must(t, w.learn(t.Context()))
			now := w.checkNow()
			p := partOf(t, now, "agent coder")
			if p.Passed != c.passed || c.passed && (p.Why != "") != (c.why != nil) {
				t.Errorf("its part is %+v", p)
			}
			for _, want := range c.why {
				if !strings.Contains(p.Why, want) {
					t.Errorf("it does not say %q: %q", want, p.Why)
				}
			}
			if (now.State == cloud.CheckPassed) != c.passed {
				t.Errorf("the check is %+v", now)
			}
			if c.program != "grok" {
				return
			}
			if p := partOf(t, now, grokTool); p.Passed != c.passed || !strings.Contains(p.Why, "grok is not on the PATH") {
				t.Errorf("the part of its program is %+v", p)
			}
		})
	}
	t.Run("it is not installed, its fallback answers, and another agent of its program is at its limit", func(t *testing.T) {
		w := newSmall(t)
		w.put(map[string]string{toolsFile: listOf("grok", "1.2"),
			agentsFile: agent("coder", "grok", "well", "fallback = \"spare\"\n") + agent("spare", "claude", "well", "") + agent("tired", "grok", "tired", "")})
		limit := engine.Limit{Account: engine.Account{Agent: "tired", Program: "grok", Model: "tired"}, Until: time.Now().Add(time.Hour)}
		w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
		must(t, w.learn(t.Context()))
		now := w.checkNow()
		if p := partOf(t, now, grokTool); now.State != cloud.CheckPassed || !p.Passed || !strings.Contains(p.Why, "agent coder: not installed; its fallback spare answers") || strings.Contains(p.Why, "tired") {
			t.Errorf("the part of its program is %+v, and the check %+v", p, now)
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
	fl := s.fleet(2, "", map[string]string{"../agents.toml": coder, "../tools.toml": listOf("quill", "1.2")}, nil)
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
		return &joined{Hosts: []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "attic"}, {ID: 3, Machine: "shed", Serves: true, Offer: json.RawMessage(`{"items":1}`)}}}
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
