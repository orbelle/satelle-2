package factory_test

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/staff"
)

func TestAStartedMachineHandsTheRoleOfPrimeBack(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	t.Setenv("PATH", os.Getenv("PATH"))
	w := hosttest.NewSmall(t)
	w.Remote("")
	w.Put(map[string]string{"workflows/rules.toml": hosttest.RoleList + hosttest.OnlyRule})
	a, b := s.Member(w, false), s.Member(w.Clone(), false)
	_, err := a.Join(t.Context(), a.Server, "")
	hosttest.Must(t, err)
	start := factory.Start{Server: b.Server, Root: b.Root, Type: engine.Server, MaxStories: 1}
	hosttest.Must(t, start.Join(t.Context()))
	hosttest.Must(t, os.RemoveAll(b.Child))
	hosttest.Must(t, start.Equip(t.Context(), func(string) {}))
	hosttest.Must(t, b.Close())
	b.Factory, err = host.Open(b.Root)
	hosttest.Must(t, err)
	if why := b.Begun.Repositories["child"]; !b.Role.Started || !strings.Contains(why, "repositories.child.url") {
		t.Errorf("AC2: a repository with no address is not named: %+v", b.Begun)
	}
	if o := b.OfferNow(); o.Type != engine.Server || b.ReadConfig().Machine.Type != engine.Server {
		t.Errorf("a machine that began as a server says %q and is %s", o.Type, b.ReadConfig().Machine.Type)
	}
	if o := b.OfferNow(); o.MaxStories != 1 {
		t.Errorf("a machine that said 1 at its start offers %d as its most", o.MaxStories)
	}
	b.ServeNow()
	b.Says("this machine is prime under number")
	a.ServeNow()
	a.Says("this machine is prime under number")
	a.RaiseAt("sto_1")
	a.Until("the person's machine works", func() bool { return a.Ended("sto_1") })
	keyed, _ := s.WithKey(w.Clone(), false)
	leads, works, bare := s.Member(w.Clone(), false), s.Member(w.Clone(), false), s.Member(w.Clone(), false)
	s.WithOneKey(true, leads, works, bare)
	for _, c := range []struct {
		name  string
		m     *hosttest.Member
		start factory.Start
		hands bool
	}{
		{"one of a person that can orchestrate", s.Member(w.Clone(), false), factory.Start{CanRun: []string{"worker", staff.Lead}}, false},
		{"one that cannot orchestrate", s.Member(w.Clone(), false), factory.Start{CanRun: []string{"worker"}}, true},
		{"one with the key of a person that can orchestrate", keyed, factory.Start{CanRun: []string{engine.Orchestrator}}, false},
		{"one with a key for work that can orchestrate", leads, factory.Start{CanRun: []string{staff.Lead}}, false},
		{"one with a key for work that cannot orchestrate", works, factory.Start{CanRun: []string{"worker"}}, true},
		{"one with a key for work and no roles", bare, factory.Start{}, true},
	} {
		c.start.Server, c.start.Root = c.m.Server, c.m.Root
		hosttest.Must(t, c.start.Join(t.Context()))
		hosts, err := c.m.AskHosts(t.Context(), c.m.Server, "trial")
		hosttest.Must(t, err)
		if me := factory.ThisOf(hosts); me.HandedBack != c.hands {
			t.Errorf("%s has handed the role back: %v", c.name, me.HandedBack)
		}
	}
}

func TestAContainerStartedToLeadTakesTheRoleFromOneThatHandedItBackAndHandsWorkOut(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	stage := t.TempDir()
	w := hosttest.NewSmall(t)
	bare := w.Remote("")
	w.Edit(factory.MachinesFile, "max_stories = 2", "max_stories = 1")
	w.Put(map[string]string{"workflows/rules.toml": hosttest.RoleList + hosttest.OnlyRule, "workflows/small.toml": strings.Replace(hosttest.OneStep, "\"small\"\npass", "\"hold\"\npass", 1), "scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hosttest.Hold})
	w.Published()
	back := s.Member(w, false)
	of := w.Clone()
	hosttest.Git(t, of.Child, "remote", "set-url", "origin", bare)
	leads := s.Member(of, false)
	_, err := back.Join(t.Context(), back.Server, "")
	hosttest.Must(t, err)
	s.WithOneKey(true, back, leads)
	hosttest.Must(t, factory.Start{Server: back.Server, Root: back.Root}.Join(t.Context()))
	back.Trial.Starts(factory.Begun{})
	back.ServeNow()
	back.Until("it leads as the last resort", back.Orchestrates)

	roles := []string{engine.Orchestrator, "worker"}
	hosttest.Must(t, factory.Start{Server: leads.Server, Root: leads.Root, CanRun: roles}.Join(t.Context()))
	leads.Trial.Starts(factory.Begun{CanRun: roles})
	leads.ServeNow()
	leads.Until("it leads", leads.Orchestrates)
	back.IsRefusedForThePrime()
	leads.RaisesByCommand("sto_1")
	leads.RaisesByCommand("sto_2")
	leads.Until("each machine works on a story", func() bool {
		one, two := leads.Runs("sto_1"), leads.Runs("sto_2")
		return one != "" && two != "" && one != two
	})
	hosttest.Write(t, filepath.Join(stage, "open-sto_1"), "")
	hosttest.Write(t, filepath.Join(stage, "open-sto_2"), "")
	leads.Until("both stories end", func() bool { return leads.Ended("sto_1") && leads.Ended("sto_2") })
}

const unended = "its machine check has not ended"

var unendedGate = engine.Action{Item: "sto_1", Step: "first", Gate: "seen", Kind: engine.KindCommand, Command: "look"}

func answersLate(t *testing.T, model string) (agents string, holdsUp, answers func()) {
	held := filepath.Join(os.Getenv("STAGE"), "hold", model)
	t.Cleanup(func() { os.Remove(held) })
	return strings.Replace(hosttest.Coder, "model = \"coder\"", "model = \""+model+"\"", 1), func() { hosttest.Write(t, held, "") }, func() { hosttest.Must(t, os.Remove(held)) }
}

func TestNothingIsTakenBeforeTheFirstChecksHaveEnded(t *testing.T) {
	agents, holdsUp, answers := answersLate(t, "slow-to-answer")
	slow := map[string]string{factory.AgentsFile: agents, "workflows/rules.toml": hosttest.Seen, "scripts/look": "#!/bin/sh\n",
		"workflows/small.toml": strings.Replace(hosttest.OneStep, "pass =", "gates = [\"seen\"]\npass =", 1)}
	for name, starts := range map[string]func(*testing.T) *hosttest.Member{
		"a script started it": func(t *testing.T) *hosttest.Member {
			m := hosttest.NewSite(t, cloudtest.Migrated(t)).Lone(slow, factory.Begun{})
			m.Remote("")
			return m
		},
		"a person started it": func(t *testing.T) *hosttest.Member { return hosttest.Alone(t, slow) },
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.AtHome(t)
			holdsUp()
			m := starts(t)
			m.ServeNow()
			m.RaiseAt("sto_1")
			m.Waits("sto_1", unended)
			o := m.Offer(t.Context()).Said()
			if o.Items != 0 || len(m.Did("sto_1", engine.OpStarted)) != 0 {
				t.Errorf("AC4: before its checks have ended it offers %d places, or has started work", o.Items)
			}
			if who, why, _ := m.Assign(t.Context(), unendedGate); who != "" || !strings.HasSuffix(why, unended) {
				t.Errorf("a gate is given to %q: %s", who, why)
			}
			answers()
			m.Until("it works", func() bool { return m.Ended("sto_1") })
		})
	}
}

func TestAMachineThatJoinsGetsNoWorkBeforeItsFirstCheckHasEnded(t *testing.T) {
	testutil.Beside(t)
	agents, holdsUp, answers := answersLate(t, "slow-to-join")
	fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Fleet(1, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen, "../" + factory.AgentsFile: agents}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	a := fl.Hosts[0]
	a.Until("the check of the first one passes", func() bool { return a.CheckNow().State == cloud.CheckPassed })
	a.RaiseAt("sto_1")
	a.Until("the first one is full", a.Started("sto_1"))
	holdsUp()
	b := fl.Joins()
	a.RaiseAt("sto_2")
	a.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, unended)
	joins := a.Role.Known()[slices.IndexFunc(a.Role.Known(), func(h cloud.Host) bool { return !h.This })]
	if why, _ := a.Unfit(t.Context(), joins, unendedGate, "child", a.Held()[joins.Worker()]); why != unended || a.Runs("sto_2") != "" {
		t.Errorf("it is given a step, or a gate waits because %q", why)
	}
	answers()
	a.Until("the one that joined works", func() bool { return a.Runs("sto_2") == "host 2" })
	b.Stop()
}

func TestAMissingToolKeepsAllWorkAwayUntilItIsThere(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	hosttest.AtHome(t)
	ran := filepath.Join(t.TempDir(), "ran")
	wrong, right := "#!/bin/sh\ntouch "+ran+"\necho quill 1.2\n", "#!/bin/sh\necho quill 1.2\n"
	var mended atomic.Bool
	from := shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
		if mended.Load() {
			w.Write([]byte(right))
			return
		}
		w.Write([]byte(wrong))
	})
	m := s.Lone(hosttest.AgentWork("workflows/scripted.toml", strings.Replace(hosttest.OneStep, "\"small\"", "\"scripted\"", 1), factory.ToolsFile, hosttest.ListAt("quill", "1.2", from+"quill", hosttest.Summed(right))), factory.Begun{})
	m.Remote("")
	m.ServeNow()
	hosttest.Must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Workflow: "scripted"}, hosttest.Ann))
	lack := "tool quill 1.2: quill is not on the PATH; the last attempt to install it failed: the sha256 of " + from + "quill is " + hosttest.Summed(wrong) + ", and tools.toml says " + hosttest.Summed(right) + "; this machine installs quill 1.2 by itself while satelle serve runs"
	m.RaiseAt("sto_2")
	for _, id := range []string{"sto_1", "sto_2"} {
		m.Waits(id, "its machine check has not passed: "+lack)
	}
	m.Lacking(lack)
	if len(m.Did("sto_1", engine.OpStarted))+len(m.Did("sto_2", engine.OpStarted)) != 0 {
		t.Error("work started on a machine that lacks a tool")
	}
	mended.Store(true)
	m.Until("both stories end once the tool can be had", func() bool { return m.Ended("sto_1") && m.Ended("sto_2") })
	if factory.Exists(ran) {
		t.Error("a file with another sum was run")
	}
}

func TestAStartedMachineInstallsAnAppliedToolWhileItsWorkGoesOnAndItLeads(t *testing.T) {
	const uses = "#!/bin/sh\nquill\n"
	for name, files := range map[string]map[string]string{
		"a step runs": {"workflows/small.toml": hosttest.OneStep, "scripts/small": uses},
		"a gate runs": {"workflows/small.toml": strings.Replace(hosttest.OneStep, "pass =", "gates = [\"seen\"]\npass =", 1), "workflows/rules.toml": hosttest.Seen, "scripts/look": uses},
	} {
		t.Run(name, func(t *testing.T) {
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			stage := t.TempDir()
			at := func(name string) string { return filepath.Join(stage, name) }
			packed := func(version string) string {
				return packedTool(t, map[string]string{"README": "the words of " + version + "\n", "quill": "#!/bin/sh\ntest \"${1-}\" != --version || { echo quill " + version + "; exit; }\nstage=" + stage + "\nat=$(dirname \"$(readlink -f \"$0\")\")\n" +
					"echo start >> $stage/$SATELLE_ITEM\nwhile [ ! -e $stage/open-$SATELLE_ITEM ]; do sleep 0.1; done\ncat \"$at/README\" > $stage/said-$SATELLE_ITEM\n"})
			}
			older, newer := packed("1.2"), packed("1.3")
			letGo := make(chan struct{})
			from := shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/older" {
					w.Write([]byte(older))
					return
				}
				select {
				case <-letGo:
					w.Write([]byte(newer))
				case <-r.Context().Done():
				}
			})
			files[factory.ToolsFile] = hosttest.ListAt("quill", "1.2", from+"older", hosttest.Summed(older)) + "bin = [\"quill\"]\n"
			m := s.Lone(files, factory.Begun{})
			m.Remote("")
			m.ServeNow()
			m.RaiseAt("sto_1")
			m.Until("the first story works", func() bool { return factory.Exists(at("sto_1")) })
			m.Put(map[string]string{factory.ToolsFile: hosttest.ListAt("quill", "1.3", from+"newer", hosttest.Summed(newer)) + "bin = [\"quill\"]\n"})
			m.RaiseAt("sto_2")
			m.Lacking("quill --version does not say 1.3: quill 1.2; this machine installs quill 1.3 by itself while satelle serve runs")
			m.Waits("sto_2", "its machine check has not passed: tool quill 1.3: ")
			hosts, err := m.AskHosts(t.Context(), m.Server, "trial")
			hosttest.Must(t, err)
			if me := factory.ThisOf(hosts); !me.Prime || !me.Serves || me.Gone {
				t.Errorf("while it installs, the hub knows it as %+v", me)
			}
			hosttest.Write(t, at("open-sto_2"), "")
			close(letGo)
			m.Until("the second story ends", func() bool { return m.Ended("sto_2") })
			if m.Ended("sto_1") {
				t.Error("the first story ended while its tool still ran")
			}
			hosttest.Write(t, at("open-sto_1"), "")
			m.Until("the first story ends", func() bool { return m.Ended("sto_1") })
			for id, want := range map[string]string{"sto_1": "the words of 1.2\n", "sto_2": "the words of 1.3\n"} {
				if said, starts := hosttest.Read(t, stage, "said-"+id), hosttest.Read(t, stage, id); said != want || starts != "start\n" {
					t.Errorf("the tool of %s said %q, and was started so: %q", id, said, starts)
				}
				if lapsed := m.Did(id, engine.OpLapsed); len(lapsed) != 0 {
					t.Errorf("work of %s lapsed: %+v", id, lapsed)
				}
			}
			if said := m.Said.String(); strings.Count(said, "this machine is prime under number") != 1 || strings.Contains(said, "this machine was prime") {
				t.Errorf("it did not stay prime under one number:\n%s", said)
			}
		})
	}
}

func countedShelf(t *testing.T, text string) (address string, fetched *atomic.Int32) {
	t.Helper()
	fetched = &atomic.Int32{}
	return shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
		fetched.Add(1)
		w.Write([]byte(text))
	}), fetched
}

func TestAStartedMachineInstallsAToolOnceItCanReadItsSecret(t *testing.T) {
	const program = "#!/bin/sh\necho quill 1.2\n"
	from, fetched := countedShelf(t, program)
	m := hosttest.NewSite(t, cloudtest.Migrated(t)).Lone(map[string]string{
		factory.ConfigFile:     hosttest.HasOne + hasNone,
		"workflows/small.toml": hosttest.UsesOne,
		"workflows/plain.toml": hosttest.PlainWork,
		"scripts/one":          "#!/bin/sh\n" + hosttest.ReadsOne,
		"scripts/none":         readsNone,
		"scripts/use":          "#!/bin/sh\nquill\n",
	}, factory.Begun{})
	m.Remote("")
	m.ServeNow()
	m.ChecksEnd()
	m.Put(map[string]string{factory.ToolsFile: hosttest.ListAt("quill", "1.2", from+"quill", hosttest.Summed(program)) + forEither})
	m.Lacking("secret ONE: secret ONE cannot be read")
	m.RaiseAt("sto_1")
	m.RaiseAs("sto_plain", "child", "plain")
	m.Until("a story without the secret ends", func() bool { return m.Ended("sto_plain") })
	m.Equips(t.Context(), func(said string) { t.Errorf("it says %s", said) }, func(do func()) { do() })
	link := filepath.Join(m.ToolsDir(), "bin", "quill")
	if n := fetched.Load(); n != 0 || factory.Exists(link) {
		t.Errorf("a machine that cannot read the secret fetched its tool %d times, or has it", n)
	}
	hosttest.Write(t, m.VaultOne(), "a-value-of-one-4718\n")
	hosttest.Ages(&m.Able, factory.SecretOf("ONE"))
	m.Until("the story ends with the tool", func() bool { return m.Ended("sto_1") })
	if started, lapsed := len(m.Did("sto_1", engine.OpStarted)), len(m.Did("sto_1", engine.OpLapsed)); started != 1 || lapsed != 0 || !factory.Exists(link) {
		t.Errorf("the step was started %d times and lapsed %d times, or the tool is not installed", started, lapsed)
	}
	hosttest.Must(t, os.RemoveAll(m.ToolsDir()))
	hosttest.Ages(&m.Able, factory.SecretOf("ONE"))
	m.Until("the tool that is gone is installed again", func() bool { return factory.Exists(link) })
}

func TestAStartedMachineRemovesAToolThatItHasNoUseFor(t *testing.T) {
	const program = "#!/bin/sh\necho quill 1.2\n"
	from, fetched := countedShelf(t, program)
	own := filepath.Join(t.TempDir(), "quill")
	hosttest.Write(t, own, program)
	hosttest.Must(t, os.Chmod(own, 0o755))
	t.Setenv("PATH", filepath.Dir(own)+":"+os.Getenv("PATH"))
	m := hosttest.NewSite(t, cloudtest.Migrated(t)).Lone(map[string]string{
		factory.ConfigFile: hosttest.HasOne,
		"scripts/one":      "#!/bin/sh\n" + hosttest.ReadsOne,
		factory.ToolsFile:  hosttest.ListAt("quill", "1.2", from+"quill", hosttest.Summed(program)) + forOne,
	}, factory.Begun{})
	m.Remote("")
	m.Gets("quill", "1.2")
	hosttest.Must(t, factory.Start{Server: m.Server, Root: m.Root}.Equip(t.Context(), func(string) {}))
	hosttest.Must(t, m.Close())
	var err error
	m.Factory, err = host.Open(m.Root)
	hosttest.Must(t, err)
	m.ServeNow()
	m.ChecksEnd()
	m.Lacking("secret ONE: secret ONE cannot be read")
	m.Equips(t.Context(), func(said string) { t.Errorf("it says %s", said) }, func(do func()) { do() })
	if n := fetched.Load(); n != 0 || factory.Exists(filepath.Join(m.ToolsDir(), "bin", "quill")) {
		t.Errorf("the copy is still there, or the tool was fetched %d times", n)
	}
	if got := hosttest.Read(t, filepath.Dir(own), "quill"); got != program {
		t.Errorf("the program of the owner is now %q", got)
	}
}

func TestAnInstallThatFailsKeepsAwayOnlyTheWorkOfItsTool(t *testing.T) {
	const wrong, right = "#!/bin/sh\necho another\n", "#!/bin/sh\necho quill 1.2\n"
	var mended atomic.Bool
	from := shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
		if mended.Load() {
			w.Write([]byte(right))
			return
		}
		w.Write([]byte(wrong))
	})
	t.Setenv("PATH", os.Getenv("PATH"))
	m := hosttest.NewSite(t, cloudtest.Migrated(t)).Lone(map[string]string{
		"workflows/plain.toml": hosttest.PlainWork,
		factory.ToolsFile:      hosttest.ListAt("quill", "1.2", from+"quill", hosttest.Summed(right)) + "workflows = [\"plain\"]\n",
	}, factory.Begun{})
	m.Remote("")
	hosttest.Must(t, factory.Start{Server: m.Server, Root: m.Root}.Equip(t.Context(), func(string) {}))
	hosttest.Must(t, m.Close())
	var err error
	m.Factory, err = host.Open(m.Root)
	hosttest.Must(t, err)
	m.ServeNow()
	m.RaiseAs("sto_needs", "child", "plain")
	m.RaiseAt("sto_other")
	m.Waits("sto_needs", "it has not got tool quill 1.2: quill is not on the PATH; it is for workflow plain; the last attempt to install it failed: the sha256 of "+from+"quill is "+hosttest.Summed(wrong))
	m.Until("the story of the other workflow ends", func() bool { return m.Ended("sto_other") })
	if n := len(m.Did("sto_needs", engine.OpStarted)); n != 0 {
		t.Errorf("the step was started %d times without its tool", n)
	}
	mended.Store(true)
	m.Until("the story ends once the tool can be had", func() bool { return m.Ended("sto_needs") })
	if !factory.Exists(filepath.Join(m.ToolsDir(), "bin", "quill")) {
		t.Error("the tool is not installed")
	}
}

func TestAnAgentIsAskedAtOnceWhenItsProgramWasInstalled(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	hosttest.AtHome(t)
	real, err := filepath.Abs(hosttest.Stage + "/bin/claude")
	hosttest.Must(t, err)
	bin := t.TempDir()
	hosttest.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho an older claude\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	program := "#!/bin/sh\ntest \"$1\" != --version || { echo claude 7.2; exit; }\nexec " + real + " \"$@\"\n"
	letGo := make(chan struct{})
	from := shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-letGo:
			w.Write([]byte(program))
		case <-r.Context().Done():
		}
	})
	m := s.Lone(hosttest.AgentWork(), factory.Begun{})
	m.Remote("")
	m.ServeNow()
	m.Until("the agent fails", func() bool { return m.Able.Misses(factory.AgentOf("coder")) })
	m.Put(map[string]string{factory.ToolsFile: hosttest.ListAt("claude", "7.2", from+"claude", hosttest.Summed(program))})
	m.RaiseAt("sto_1")
	m.Until("the agent fails under the new list", func() bool {
		return m.Able.Misses(factory.ToolOf("claude", "7.2")) && m.Able.Misses(factory.AgentOf("coder"))
	})
	close(letGo)
	m.Until("the story ends", func() bool { return m.Ended("sto_1") })
}

func TestAToolThatNoAgentUsesIsNamedAlsoWhenItIsAnAgentProgram(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	hosttest.AtHome(t)
	const other = "another file"
	from := shelfOfTools(t, map[string]string{"claude": other})
	m := s.Lone(hosttest.AgentWork(factory.ToolsFile, hosttest.ListAt("claude", "7.1", from+"claude", hosttest.Summed("claude"))+hosttest.ListAt("grok", "7.1", from+"grok", hosttest.Summed("grok"))), factory.Begun{})
	m.Remote("")
	m.ServeNow()
	anotherSum := "the sha256 of " + from + "claude is " + hosttest.Summed(other) + ", and tools.toml says " + hosttest.Summed("claude")
	m.Lacking("404")
	m.Lacking(anotherSum)
	m.ChecksEnd()
	c, err := m.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty"))
	if r := m.AskAgent(t.Context(), c, factory.AgentSession{ID: factory.NewUUID(), Dir: m.Root}, nil); r.Reason != "claude is not installed on this machine: "+anotherSum {
		t.Errorf("AC4: an agent whose program is missing says %q", r.Reason)
	}
}

func TestAWrongKeyOfAnAgentIsNamedAndOnlyItsWorkWaits(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	hosttest.AtHome(t)
	broken := filepath.Join(os.Getenv("STAGE"), "broken", "with-a-wrong-key")
	hosttest.Write(t, broken, "Invalid API key")
	t.Cleanup(func() { os.Remove(broken) })
	reader := strings.NewReplacer("coder", "reader", "claude", "grok", "one", "two").Replace(hosttest.Coder)
	m := s.Lone(hosttest.AgentWork(factory.AgentsFile, strings.Replace(hosttest.Coder, "model = \"coder\"", "model = \"with-a-wrong-key\"", 1)+reader,
		"workflows/read.toml", strings.NewReplacer("small", "read", "coder", "reader").Replace(hosttest.Works)), factory.Begun{})
	m.Remote("")
	m.ServeNow()
	m.RaiseAt("sto_1")
	hosttest.Must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "read"}, hosttest.Ann))
	m.Waits("sto_1", factory.Nobody, "it has not got agent coder: ", "Invalid API key")
	m.Until("the story of the other agent ends", func() bool { return m.Ended("sto_2") })
	named := func(agents []cloud.Agent) bool {
		is := func(name, state, reason string) bool {
			return slices.ContainsFunc(agents, func(a cloud.Agent) bool {
				return a.Name == name && a.State == state && strings.Contains(a.Reason, reason)
			})
		}
		return is("coder", cloud.Failing, "Invalid API key") && is("reader", cloud.Working, "")
	}
	m.Until("status names the agent and what it said", func() bool {
		now, err := m.Status(t.Context())
		hosttest.Must(t, err)
		return named(now.Agents)
	})
	m.Until("the hub knows the agent and what it said", func() bool {
		return slices.ContainsFunc(m.Role.Known(), func(h cloud.Host) bool { return h.This && named(h.Agents) })
	})
	if len(m.Did("sto_1", engine.OpStarted)) != 0 {
		t.Error("it took work of the agent that cannot sign in")
	}
}

func TestAMachineThatIsAloneTakesNoWorkOfARepositoryItCannotRead(t *testing.T) {
	testutil.Beside(t)
	hosttest.NewSite(t, cloudtest.Migrated(t)).Refused("git-upload-pack", "branch main of the remote origin cannot be read")
}

func TestAMachineThatOnlyReadsARepositoryGetsNoWorkOfItAndSaysWhy(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	m := s.Lone(nil, factory.Begun{})
	m.OnlyReads(m.Remote(""))
	m.ServeNow()
	m.RaiseAt("sto_1")
	const reads = "the remote origin takes no push"
	m.Waits("sto_1", "it has not got a git remote of repository child: "+reads)
	m.Lacking("a git remote of repository child: " + reads)
	m.Until("the hub tells the others", func() bool {
		return slices.ContainsFunc(m.Role.Known(), func(h cloud.Host) bool {
			return slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool {
				return l.What == factory.RemoteOf("child") && strings.Contains(l.Why, reads)
			})
		})
	})
	if len(m.Did("sto_1", engine.OpStarted)) != 0 {
		t.Error("a machine that only reads was given work")
	}
}

func TestAMachineThatIsAloneTakesNoWorkWhileTheHubDoesNotAnswer(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	m := s.Lone(nil, factory.Begun{})
	m.Remote("")
	m.Cut.Store(true)
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Lacking("the hub: ")
	m.Lacking("502")
	m.ChecksEnd()
	time.Sleep(3 * factory.Every)
	if len(m.Did("sto_1", engine.OpStarted)) != 0 {
		t.Error("AC4: it works without the hub")
	}
	m.Cut.Store(false)
	m.Until("it works when the hub answers", func() bool { return m.Ended("sto_1") })
	now, err := m.Status(t.Context())
	hosttest.Must(t, err)
	if slices.ContainsFunc(now.Lacks, func(l cloud.Lack) bool { return l.What == "the hub" }) {
		t.Errorf("AC4: it still names %+v", now.Lacks)
	}
}

func TestTheFolderOfEachSessionIsTrustedBeforeItStarts(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	hosttest.AtHome(t)
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "seen")
	real, err := filepath.Abs(hosttest.Stage + "/bin")
	hosttest.Must(t, err)
	for program, file := range map[string]string{"claude": ".claude.json", "grok": ".grok/trusted_folders.toml", "agy": factory.Agy.Trust.File} {
		hosttest.Write(t, filepath.Join(bin, program), fmt.Sprintf("#!/bin/sh\nsaid=untrusted\ngrep -qF -e \"\\\"$PWD\\\"\" -e \"'$PWD'\" \"$HOME/%s\" && said=trusted\necho \"%s $said $PWD\" >> %s\nexec %s/%s \"$@\"\n", file, program, seen, real, program))
		hosttest.Must(t, os.Chmod(filepath.Join(bin, program), 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	reader := strings.NewReplacer("coder", "reader", "claude", "grok", "one", "two").Replace(hosttest.Coder)
	judge := strings.NewReplacer("coder", "judge", "claude", "agy", "one", "three").Replace(hosttest.Coder)
	m := s.Lone(hosttest.AgentWork("workflows/small.toml", strings.Replace(hosttest.Works, "pass = \"last\"", "gates = [\"seen\", \"judged\"]\npass = \"last\"", 1),
		"workflows/rules.toml", "[gates.seen]\nreview = \"do\"\nagents = [\"reader\"]\n[gates.judged]\nreview = \"do\"\nagents = [\"judge\"]\n[[workflows.rule]]\nworkflow = \"small\"\n", factory.AgentsFile, hosttest.Coder+reader+judge), factory.Begun{})
	m.Remote("")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Until("the story ends", func() bool { return m.Ended("sto_1") })
	said := hosttest.Read(t, filepath.Dir(seen), "seen")
	if strings.Contains(said, "untrusted") {
		t.Errorf("AC4: a session started in a folder that is not trusted:\n%s", said)
	}
	for _, program := range []string{"claude", "grok", "agy"} {
		if !strings.Contains(said, program+" trusted "+m.Root+"\n") || strings.Count(said, program+" trusted ") < 2 {
			t.Errorf("AC4: %s was not seen in the factory and in the folder of the story:\n%s", program, said)
		}
	}
	for _, program := range []string{"grok", "agy"} {
		if !regexp.MustCompile(`(?m)^` + program + ` trusted .*/sessions/[^/]+/start$`).MatchString(said) {
			t.Errorf("the reader on %s did not start in an empty folder of its run:\n%s", program, said)
		}
	}
	if strings.Contains(said, "/checkout\n") {
		t.Errorf("a reader started in the files of the change, whose hooks it then runs:\n%s", said)
	}
}

func TestWhatAMachineLacksIsNeverWrittenOverByAnOlderAnswer(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Able.Found = map[string]factory.Found{}
	for round := range 3000 {
		clear(w.Able.Found)
		var both sync.WaitGroup
		for _, side := range []string{"one", "two"} {
			both.Go(func() {
				w.Able.Learn(fmt.Sprintf("%s %d", side, round), 0, 0, func() error { return errors.New("gone") })
				if err := w.NoteLacks(); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		if got := w.Lacking(); len(got) != 2 {
			t.Fatalf("AC4: after round %d the file names only %+v", round, got)
		}
	}
}

func TestTrustIsAddedToWhatAPersonHas(t *testing.T) {
	home := hosttest.AtHome(t)
	hosttest.Write(t, filepath.Join(home, ".claude.json"), `{"count":12345678901234567890,"projects":{"/b":{"seen":1}}}`)
	hosttest.Write(t, filepath.Join(home, ".grok", "trusted_folders.toml"), "[folders.\"/b\"]\ntrusted = true\ndecided_at = 7\n")
	hosttest.Write(t, filepath.Join(home, factory.Agy.Trust.File), `{"theme":"dark","trustedWorkspaces":["/b"]}`)
	for _, program := range []string{"claude", "grok", "agy"} {
		for range 2 {
			hosttest.Must(t, factory.Adapters[program].Records("/a"))
		}
	}
	if said := hosttest.Read(t, home, ".claude.json"); !strings.Contains(said, "12345678901234567890") || !strings.Contains(said, `"seen": 1`) || strings.Count(said, `"hasTrustDialogAccepted": true`) != 1 {
		t.Errorf("AC4: %s", said)
	}
	if said := hosttest.Read(t, home, ".grok/trusted_folders.toml"); !strings.Contains(said, "decided_at = 7") || strings.Count(said, "trusted = true") != 2 {
		t.Errorf("AC4: %s", said)
	}
	if said := hosttest.Read(t, home, factory.Agy.Trust.File); said != `{"theme":"dark","trustedWorkspaces":["/b", "/a"]}` {
		t.Errorf("AC4: %s", said)
	}
	hosttest.Write(t, filepath.Join(home, ".claude.json"), "{half")
	if err := factory.Adapters["claude"].Records("/a"); err == nil || hosttest.Read(t, home, ".claude.json") != "{half" {
		t.Errorf("AC4: a file that cannot be read is written over: %v", err)
	}
}

func TestAWorktreeThatCannotBeTrustedIsShownAtItsAgent(t *testing.T) {
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	hosttest.AtHome(t)
	before := factory.Adapters["claude"]
	t.Cleanup(func() { factory.Adapters["claude"] = before })
	var full atomic.Bool
	full.Store(true)
	use := before
	m := s.Lone(hosttest.AgentWork(), factory.Begun{})
	use.Records = func(dir string) error {
		if full.Load() && dir != m.Root && dir != m.Child {
			return errors.New("the disk is full")
		}
		return before.Records(dir)
	}
	factory.Adapters["claude"] = use
	m.Remote("")
	state := func() cloud.Agent {
		t.Helper()
		all, err := m.Checked()
		hosttest.Must(t, err)
		return all["coder"]
	}
	m.ServeNow()
	m.ChecksEnd()
	if first := state(); first.State != cloud.Working {
		t.Fatalf("AC4: the first check says %+v", first)
	}
	m.RaiseAt("sto_1")
	named := func() bool {
		now := state()
		return now.State == cloud.Failing && strings.Contains(now.Reason, "sto_1") && strings.Contains(now.Reason, "cannot be recorded as trusted: the disk is full")
	}
	m.Until("the agent is failing with the folder and the cause", named)
	m.Stop()
	m.Able.Forget(factory.AgentOf("coder"))
	hosttest.Must(t, m.Learn(t.Context()))
	if !named() {
		t.Errorf("AC4: a new check hides the fault: %+v", state())
	}
	full.Store(false)
	m.Able.Forget(factory.AgentOf("coder"))
	hosttest.Must(t, m.Learn(t.Context()))
	if now := state(); now.State != cloud.Working {
		t.Errorf("AC4: the fault stays: %+v", now)
	}
	full.Store(true)
	coder, err := m.Agent(t.Context(), "", "coder")
	hosttest.Must(t, err)
	fault := m.Trusts("claude", "/away/sto_1")
	hosttest.Holds(t, fault, "the disk is full")
	m.Worked("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: fault.Error()})
	if !named() {
		t.Errorf("AC4: the fault is not shown at once: %+v", state())
	}
}

func TestTheWorkOfAMachineThatIsAloneIsAtTheRemoteBeforeItCounts(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	m := s.Lone(map[string]string{"workflows/small.toml": strings.NewReplacer("\"hold\"", "\"make\"", "gates = [\"seen\"]\n", "").Replace(hosttest.TwoSteps),
		"scripts/make":  "#!/bin/sh\nset -e\necho made > made\ngit add made\ngit commit --quiet -m made\n",
		"scripts/small": "#!/bin/sh\nset -e\ntest -e made\ngit ls-remote origin | grep \"^$(git rev-parse HEAD)\"\n"}, factory.Begun{})
	bare := m.Remote("")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Until("the story ends", func() bool { return m.Ended("sto_1") })
	it, err := m.Item("sto_1")
	hosttest.Must(t, err)
	if got := hosttest.Git(t, bare, "show", it.Revision.ID+":made"); got != "made" {
		t.Errorf("AC6: the remote has %q", got)
	}
}

func TestAStartedMachineThatLeadsWorksOnAnItemWithNoRepository(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	m := s.Lone(map[string]string{"workflows/small.toml": strings.NewReplacer("\"hold\"", "\"make\"", "gates = [\"seen\"]\n", "").Replace(hosttest.TwoSteps),
		"scripts/make":  "#!/bin/sh\necho made > paper\n",
		"scripts/small": "#!/bin/sh\nset -e\ntest -e paper\ngit -C \"$SATELLE_FACTORY\" ls-remote origin \"refs/heads/satelle/$SATELLE_ITEM.$(echo \"$SATELLE_REVISION\" | cut -c 1-12)\" | grep .\n"}, factory.Begun{})
	m.Remote("")
	m.ServeNow()
	hosttest.Must(t, m.Book.Create("sto_1", engine.Created{Title: "one"}, hosttest.Ann))
	m.Until("the item ends", func() bool { return m.Ended("sto_1") })
}

func TestAResultWhoseCommitCannotBePushedDoesNotCount(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Starts(factory.Begun{})
	bare := w.Remote("")
	hosttest.Git(t, w.Child, "remote", "set-url", "origin", bare+".away")
	p := w.Story("sto_1", "child")
	old := w.RevisionOf("sto_1")
	hosttest.Must(t, w.Book.Revise("sto_1", old, hosttest.Ann))
	made := w.Commit(p, "made")
	w.Able.Found = map[string]factory.Found{factory.RemoteOf("child"): {}}
	a := engine.Action{Item: "sto_1", Step: "first", Worker: "host 1", Revision: old}
	done := engine.Report{Verdict: engine.Passed}
	r := w.Safe(t.Context(), a, done, time.Now().Add(-factory.Stubborn))
	if r.Verdict != engine.Cannot || !strings.Contains(r.Lost, bare+".away") || r.Now != nil {
		t.Errorf("AC6: a commit that is only here counts: %+v", r)
	}
	if got := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); got != old.ID {
		t.Errorf("AC6: the worktree stays at %s and not at %s", got, old.ID)
	}
	if _, kept := w.Able.Found[factory.RemoteOf("child")]; kept {
		t.Error("AC6: the remote is not looked at again")
	}
	if _, kept := w.GaveBack.Load(share.Refusal{Item: "sto_1", Step: "first", Worker: "host 1"}); !kept {
		t.Error("AC6: the step is given to the same machine at once")
	}
	if r.Lacks != "" {
		t.Errorf("a server that is away counts as one that refuses: %s", r.Lacks)
	}
	w.GaveBack.Clear()
	hosttest.Git(t, w.Child, "remote", "set-url", "origin", bare)
	hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", made)
	hosttest.RefusesPushes(t, bare, "the token may not write a workflow")
	if r = w.Safe(t.Context(), a, done, time.Now().Add(-factory.PushesOn)); r.Lost == "" || !strings.Contains(r.Lacks, "the token may not write a workflow") {
		t.Errorf("a refusal of the git server is not told apart: %+v", r)
	}
	if _, kept := w.GaveBack.Load(share.Refusal{Item: "sto_1", Step: "first", Worker: "host 1"}); kept {
		t.Error("a refusal of the git server ends after a time")
	}
	hosttest.Must(t, os.Remove(filepath.Join(bare, "hooks", "pre-receive")))
	hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", made)
	if r = w.Safe(t.Context(), a, done, time.Now()); r.Verdict != engine.Passed || r.Now == nil || r.Now.ID != made || !strings.Contains(hosttest.Git(t, bare, "show-ref"), made) {
		t.Errorf("AC6: %+v", r)
	}
}

func TestAResultWhoseRepositoryIsNotKnownDoesNotCount(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Starts(factory.Begun{})
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "away", Workflow: "small"}, hosttest.Ann))
	a := engine.Action{Item: "sto_1", Step: "first", Worker: "host 1", Revision: engine.Revision{ID: "abc"}}
	r := w.Safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now())
	if r.Verdict != engine.Cannot || !strings.Contains(r.Lost, "targets repository away") || r.Now != nil {
		t.Errorf("AC6: a result that nobody could push counts: %+v", r)
	}
	if _, kept := w.GaveBack.Load(share.Refusal{Item: "sto_1", Step: "first", Worker: "host 1"}); !kept {
		t.Error("AC6: the step is given to the same machine at once")
	}
}
