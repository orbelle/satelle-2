package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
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
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/staff"
)

const oneStep = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"

func (w *trial) starts(b begun) {
	w.t.Helper()
	data, err := json.Marshal(b)
	must(w.t, err)
	must(w.t, w.Close())
	write(w.t, w.runtime(startedFile), string(data))
	w.Factory, err = Open(w.Root)
	must(w.t, err)
}

func (w *trial) remote(address string) string {
	w.t.Helper()
	bare := filepath.Join(w.t.TempDir(), "child.git")
	git(w.t, w.child, "clone", "--quiet", "--bare", w.child, bare)
	git(w.t, bare, "config", "http.receivepack", "true")
	if address == "" {
		address = bare
	}
	git(w.t, w.child, "remote", "add", "origin", address)
	return bare
}

func (w *trial) published() {
	w.t.Helper()
	bare := filepath.Join(w.t.TempDir(), "factory.git")
	git(w.t, w.Root, "clone", "--quiet", "--bare", "--single-branch", "--branch", "main", w.Root, bare)
	git(w.t, w.Root, "remote", "add", "origin", bare)
}

func (s *site) lone(files map[string]string, b begun) *member {
	s.t.Helper()
	w := newSmall(s.t)
	w.put(files)
	m := s.member(w, false)
	w.published()
	_, err := m.Join(s.t.Context(), m.server, "")
	must(s.t, err)
	w.starts(b)
	return m
}

func (m *member) checksEnd() {
	m.t.Helper()
	m.until("its first checks end", func() bool { return m.checkNow().Parts != nil && m.checkNow().State != cloud.CheckRuns })
}

func (m *member) lacking(want string) {
	m.t.Helper()
	m.until("status names "+want, func() bool {
		now, err := m.Status(m.t.Context())
		must(m.t, err)
		lacks := now.Lacks
		for _, u := range now.Unpassed {
			lacks = append(lacks, u.Lacks...)
		}
		return slices.ContainsFunc(lacks, func(l cloud.Lack) bool { return strings.Contains(l.What+": "+l.Why, want) })
	})
}

func atHome(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func TestAStartedMachineHandsTheRoleOfPrimeBack(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	t.Setenv("PATH", os.Getenv("PATH"))
	w := newSmall(t)
	w.remote("")
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule})
	a, b := s.member(w, false), s.member(w.clone(), false)
	_, err := a.Join(t.Context(), a.server, "")
	must(t, err)
	start := Start{Server: b.server, Root: b.Root, Type: engine.Server, MaxStories: 1}
	must(t, start.join(t.Context()))
	must(t, os.RemoveAll(b.child))
	must(t, start.equip(t.Context(), func(string) {}))
	must(t, b.Close())
	b.Factory, err = Open(b.Root)
	must(t, err)
	if why := b.begun.Repositories["child"]; !b.role.started || !strings.Contains(why, "repositories.child.url") {
		t.Errorf("AC2: a repository with no address is not named: %+v", b.begun)
	}
	if o := b.offers(); o.Type != engine.Server || b.settings().Machine.Type != engine.Server {
		t.Errorf("a machine that began as a server says %q and is %s", o.Type, b.settings().Machine.Type)
	}
	if o := b.offers(); o.MaxStories != 1 {
		t.Errorf("a machine that said 1 at its start offers %d as its most", o.MaxStories)
	}
	b.serve()
	b.says("this machine is prime under number")
	a.serve()
	a.says("this machine is prime under number")
	a.raise("sto_1")
	a.until("the person's machine works", func() bool { return a.ended("sto_1") })
	keyed, _ := s.withKey(w.clone(), false)
	leads, works, bare := s.member(w.clone(), false), s.member(w.clone(), false), s.member(w.clone(), false)
	s.withOneKey(true, leads, works, bare)
	for _, c := range []struct {
		name  string
		m     *member
		start Start
		hands bool
	}{
		{"one of a person that can orchestrate", s.member(w.clone(), false), Start{CanRun: []string{"worker", staff.Lead}}, false},
		{"one that cannot orchestrate", s.member(w.clone(), false), Start{CanRun: []string{"worker"}}, true},
		{"one with the key of a person that can orchestrate", keyed, Start{CanRun: []string{engine.Orchestrator}}, false},
		{"one with a key for work that can orchestrate", leads, Start{CanRun: []string{staff.Lead}}, false},
		{"one with a key for work that cannot orchestrate", works, Start{CanRun: []string{"worker"}}, true},
		{"one with a key for work and no roles", bare, Start{}, true},
	} {
		c.start.Server, c.start.Root = c.m.server, c.m.Root
		must(t, c.start.join(t.Context()))
		hosts, err := c.m.askHosts(t.Context(), c.m.server, "trial")
		must(t, err)
		if me := thisOf(hosts); me.HandedBack != c.hands {
			t.Errorf("%s has handed the role back: %v", c.name, me.HandedBack)
		}
	}
}

func TestAContainerStartedToLeadTakesTheRoleFromOneThatHandedItBackAndHandsWorkOut(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	stage := t.TempDir()
	w := newSmall(t)
	bare := w.remote("")
	w.edit(machinesFile, "max_stories = 2", "max_stories = 1")
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule, "workflows/small.toml": strings.Replace(oneStep, "\"small\"\npass", "\"hold\"\npass", 1), "scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hold})
	w.published()
	back := s.member(w, false)
	of := w.clone()
	git(t, of.child, "remote", "set-url", "origin", bare)
	leads := s.member(of, false)
	_, err := back.Join(t.Context(), back.server, "")
	must(t, err)
	s.withOneKey(true, back, leads)
	must(t, Start{Server: back.server, Root: back.Root}.join(t.Context()))
	back.trial.starts(begun{})
	back.serve()
	back.until("it leads as the last resort", back.orchestrates)

	roles := []string{engine.Orchestrator, "worker"}
	must(t, Start{Server: leads.server, Root: leads.Root, CanRun: roles}.join(t.Context()))
	leads.trial.starts(begun{CanRun: roles})
	leads.serve()
	leads.until("it leads", leads.orchestrates)
	back.isRefusedForThePrime()
	leads.raisesByCommand("sto_1")
	leads.raisesByCommand("sto_2")
	leads.until("each machine works on a story", func() bool {
		one, two := leads.runs("sto_1"), leads.runs("sto_2")
		return one != "" && two != "" && one != two
	})
	write(t, filepath.Join(stage, "open-sto_1"), "")
	write(t, filepath.Join(stage, "open-sto_2"), "")
	leads.until("both stories end", func() bool { return leads.ended("sto_1") && leads.ended("sto_2") })
}

const unended = "its machine check has not ended"

var unendedGate = engine.Action{Item: "sto_1", Step: "first", Gate: "seen", Kind: engine.KindCommand, Command: "look"}

func answersLate(t *testing.T, model string) (agents string, holdsUp, answers func()) {
	held := filepath.Join(os.Getenv("STAGE"), "hold", model)
	t.Cleanup(func() { os.Remove(held) })
	return strings.Replace(coder, "model = \"coder\"", "model = \""+model+"\"", 1), func() { write(t, held, "") }, func() { must(t, os.Remove(held)) }
}

func TestNothingIsTakenBeforeTheFirstChecksHaveEnded(t *testing.T) {
	agents, holdsUp, answers := answersLate(t, "slow-to-answer")
	slow := map[string]string{agentsFile: agents, "workflows/rules.toml": seen, "scripts/look": "#!/bin/sh\n",
		"workflows/small.toml": strings.Replace(oneStep, "pass =", "gates = [\"seen\"]\npass =", 1)}
	for name, starts := range map[string]func(*testing.T) *member{
		"a script started it": func(t *testing.T) *member {
			m := newSite(t, cloudtest.Migrated(t)).lone(slow, begun{})
			m.remote("")
			return m
		},
		"a person started it": func(t *testing.T) *member { return alone(t, slow) },
	} {
		t.Run(name, func(t *testing.T) {
			atHome(t)
			holdsUp()
			m := starts(t)
			m.serve()
			m.raise("sto_1")
			m.waits("sto_1", unended)
			o := m.offer(t.Context()).Said()
			if o.Items != 0 || len(m.did("sto_1", engine.OpStarted)) != 0 {
				t.Errorf("AC4: before its checks have ended it offers %d places, or has started work", o.Items)
			}
			if who, why, _ := m.assign(t.Context(), unendedGate); who != "" || !strings.HasSuffix(why, unended) {
				t.Errorf("a gate is given to %q: %s", who, why)
			}
			answers()
			m.until("it works", func() bool { return m.ended("sto_1") })
		})
	}
}

func TestAMachineThatJoinsGetsNoWorkBeforeItsFirstCheckHasEnded(t *testing.T) {
	t.Parallel()
	agents, holdsUp, answers := answersLate(t, "slow-to-join")
	fl := newSite(t, cloudtest.Migrated(t)).fleet(1, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen, "../" + agentsFile: agents}, map[string]string{"hold": hold, "look": "true\n"})
	a := fl.hosts[0]
	a.until("the check of the first one passes", func() bool { return a.checkNow().State == cloud.CheckPassed })
	a.raise("sto_1")
	a.until("the first one is full", a.started("sto_1"))
	holdsUp()
	b := fl.joins()
	a.raise("sto_2")
	a.lists("sto_2", func(s Status) []Line { return s.Places }, unended)
	joins := a.role.known()[slices.IndexFunc(a.role.known(), func(h cloud.Host) bool { return !h.This })]
	if why, _ := a.unfit(t.Context(), joins, unendedGate, "child", a.held()[joins.Worker()]); why != unended || a.runs("sto_2") != "" {
		t.Errorf("it is given a step, or a gate waits because %q", why)
	}
	answers()
	a.until("the one that joined works", func() bool { return a.runs("sto_2") == "host 2" })
	b.stop()
}

func TestAMissingToolKeepsAllWorkAwayUntilItIsThere(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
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
	m := s.lone(agentWork("workflows/scripted.toml", strings.Replace(oneStep, "\"small\"", "\"scripted\"", 1), toolsFile, listAt("quill", "1.2", from+"quill", summed(right))), begun{})
	m.remote("")
	m.serve()
	must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Workflow: "scripted"}, ann))
	lack := "tool quill 1.2: quill is not on the PATH; the last attempt to install it failed: the sha256 of " + from + "quill is " + summed(wrong) + ", and tools.toml says " + summed(right) + "; this machine installs quill 1.2 by itself while satelle serve runs"
	m.raise("sto_2")
	for _, id := range []string{"sto_1", "sto_2"} {
		m.waits(id, "its machine check has not passed: "+lack)
	}
	m.lacking(lack)
	if len(m.did("sto_1", engine.OpStarted))+len(m.did("sto_2", engine.OpStarted)) != 0 {
		t.Error("work started on a machine that lacks a tool")
	}
	mended.Store(true)
	m.until("both stories end once the tool can be had", func() bool { return m.ended("sto_1") && m.ended("sto_2") })
	if exists(ran) {
		t.Error("a file with another sum was run")
	}
}

func TestAStartedMachineInstallsAnAppliedToolWhileItsWorkGoesOnAndItLeads(t *testing.T) {
	const uses = "#!/bin/sh\nquill\n"
	for name, files := range map[string]map[string]string{
		"a step runs": {"workflows/small.toml": oneStep, "scripts/small": uses},
		"a gate runs": {"workflows/small.toml": strings.Replace(oneStep, "pass =", "gates = [\"seen\"]\npass =", 1), "workflows/rules.toml": seen, "scripts/look": uses},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, cloudtest.Migrated(t))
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
			files[toolsFile] = listAt("quill", "1.2", from+"older", summed(older)) + "bin = [\"quill\"]\n"
			m := s.lone(files, begun{})
			m.remote("")
			m.serve()
			m.raise("sto_1")
			m.until("the first story works", func() bool { return exists(at("sto_1")) })
			m.put(map[string]string{toolsFile: listAt("quill", "1.3", from+"newer", summed(newer)) + "bin = [\"quill\"]\n"})
			m.raise("sto_2")
			m.lacking("quill --version does not say 1.3: quill 1.2; this machine installs quill 1.3 by itself while satelle serve runs")
			m.waits("sto_2", "its machine check has not passed: tool quill 1.3: ")
			hosts, err := m.askHosts(t.Context(), m.server, "trial")
			must(t, err)
			if me := thisOf(hosts); !me.Prime || !me.Serves || me.Gone {
				t.Errorf("while it installs, the hub knows it as %+v", me)
			}
			write(t, at("open-sto_2"), "")
			close(letGo)
			m.until("the second story ends", func() bool { return m.ended("sto_2") })
			if m.ended("sto_1") {
				t.Error("the first story ended while its tool still ran")
			}
			write(t, at("open-sto_1"), "")
			m.until("the first story ends", func() bool { return m.ended("sto_1") })
			for id, want := range map[string]string{"sto_1": "the words of 1.2\n", "sto_2": "the words of 1.3\n"} {
				if said, starts := read(t, stage, "said-"+id), read(t, stage, id); said != want || starts != "start\n" {
					t.Errorf("the tool of %s said %q, and was started so: %q", id, said, starts)
				}
				if lapsed := m.did(id, engine.OpLapsed); len(lapsed) != 0 {
					t.Errorf("work of %s lapsed: %+v", id, lapsed)
				}
			}
			if said := m.said.String(); strings.Count(said, "this machine is prime under number") != 1 || strings.Contains(said, "this machine was prime") {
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
	m := newSite(t, cloudtest.Migrated(t)).lone(map[string]string{
		configFile:             hasOne + hasNone,
		"workflows/small.toml": usesOne,
		"workflows/plain.toml": plainWork,
		"scripts/one":          "#!/bin/sh\n" + readsOne,
		"scripts/none":         readsNone,
		"scripts/use":          "#!/bin/sh\nquill\n",
	}, begun{})
	m.remote("")
	m.serve()
	m.checksEnd()
	m.put(map[string]string{toolsFile: listAt("quill", "1.2", from+"quill", summed(program)) + forEither})
	m.lacking("secret ONE: secret ONE cannot be read")
	m.raise("sto_1")
	m.raiseAs("sto_plain", "child", "plain")
	m.until("a story without the secret ends", func() bool { return m.ended("sto_plain") })
	m.equips(t.Context(), func(said string) { t.Errorf("it says %s", said) }, func(do func()) { do() })
	link := filepath.Join(m.toolsDir(), "bin", "quill")
	if n := fetched.Load(); n != 0 || exists(link) {
		t.Errorf("a machine that cannot read the secret fetched its tool %d times, or has it", n)
	}
	write(t, m.vaultOne(), "a-value-of-one-4718\n")
	m.able.ages(secretOf("ONE"))
	m.until("the story ends with the tool", func() bool { return m.ended("sto_1") })
	if started, lapsed := len(m.did("sto_1", engine.OpStarted)), len(m.did("sto_1", engine.OpLapsed)); started != 1 || lapsed != 0 || !exists(link) {
		t.Errorf("the step was started %d times and lapsed %d times, or the tool is not installed", started, lapsed)
	}
	must(t, os.RemoveAll(m.toolsDir()))
	m.able.ages(secretOf("ONE"))
	m.until("the tool that is gone is installed again", func() bool { return exists(link) })
}

func TestAStartedMachineRemovesAToolThatItHasNoUseFor(t *testing.T) {
	const program = "#!/bin/sh\necho quill 1.2\n"
	from, fetched := countedShelf(t, program)
	own := filepath.Join(t.TempDir(), "quill")
	write(t, own, program)
	must(t, os.Chmod(own, 0o755))
	t.Setenv("PATH", filepath.Dir(own)+":"+os.Getenv("PATH"))
	m := newSite(t, cloudtest.Migrated(t)).lone(map[string]string{
		configFile:    hasOne,
		"scripts/one": "#!/bin/sh\n" + readsOne,
		toolsFile:     listAt("quill", "1.2", from+"quill", summed(program)) + forOne,
	}, begun{})
	m.remote("")
	m.gets("quill", "1.2")
	must(t, Start{Server: m.server, Root: m.Root}.equip(t.Context(), func(string) {}))
	must(t, m.Close())
	var err error
	m.Factory, err = Open(m.Root)
	must(t, err)
	m.serve()
	m.checksEnd()
	m.lacking("secret ONE: secret ONE cannot be read")
	m.equips(t.Context(), func(said string) { t.Errorf("it says %s", said) }, func(do func()) { do() })
	if n := fetched.Load(); n != 0 || exists(filepath.Join(m.toolsDir(), "bin", "quill")) {
		t.Errorf("the copy is still there, or the tool was fetched %d times", n)
	}
	if got := read(t, filepath.Dir(own), "quill"); got != program {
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
	m := newSite(t, cloudtest.Migrated(t)).lone(map[string]string{
		"workflows/plain.toml": plainWork,
		toolsFile:              listAt("quill", "1.2", from+"quill", summed(right)) + "workflows = [\"plain\"]\n",
	}, begun{})
	m.remote("")
	must(t, Start{Server: m.server, Root: m.Root}.equip(t.Context(), func(string) {}))
	must(t, m.Close())
	var err error
	m.Factory, err = Open(m.Root)
	must(t, err)
	m.serve()
	m.raiseAs("sto_needs", "child", "plain")
	m.raise("sto_other")
	m.waits("sto_needs", "it has not got tool quill 1.2: quill is not on the PATH; it is for workflow plain; the last attempt to install it failed: the sha256 of "+from+"quill is "+summed(wrong))
	m.until("the story of the other workflow ends", func() bool { return m.ended("sto_other") })
	if n := len(m.did("sto_needs", engine.OpStarted)); n != 0 {
		t.Errorf("the step was started %d times without its tool", n)
	}
	mended.Store(true)
	m.until("the story ends once the tool can be had", func() bool { return m.ended("sto_needs") })
	if !exists(filepath.Join(m.toolsDir(), "bin", "quill")) {
		t.Error("the tool is not installed")
	}
}

func TestAnAgentIsAskedAtOnceWhenItsProgramWasInstalled(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	real, err := filepath.Abs(stage + "/bin/claude")
	must(t, err)
	bin := t.TempDir()
	write(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho an older claude\n")
	must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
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
	m := s.lone(agentWork(), begun{})
	m.remote("")
	m.serve()
	m.until("the agent fails", func() bool { return m.able.misses(agentOf("coder")) })
	m.put(map[string]string{toolsFile: listAt("claude", "7.2", from+"claude", summed(program))})
	m.raise("sto_1")
	m.until("the agent fails under the new list", func() bool {
		return m.able.misses(toolOf("claude", "7.2")) && m.able.misses(agentOf("coder"))
	})
	close(letGo)
	m.until("the story ends", func() bool { return m.ended("sto_1") })
}

func TestAToolThatNoAgentUsesIsNamedAlsoWhenItIsAnAgentProgram(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	const other = "another file"
	from := shelfOfTools(t, map[string]string{"claude": other})
	m := s.lone(agentWork(toolsFile, listAt("claude", "7.1", from+"claude", summed("claude"))+listAt("grok", "7.1", from+"grok", summed("grok"))), begun{})
	m.remote("")
	m.serve()
	anotherSum := "the sha256 of " + from + "claude is " + summed(other) + ", and tools.toml says " + summed("claude")
	m.lacking("404")
	m.lacking(anotherSum)
	m.checksEnd()
	c, err := m.agent(t.Context(), "", "coder")
	must(t, err)
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty"))
	if r := m.ask(t.Context(), c, session{id: newUUID(), dir: m.Root}, nil); r.Reason != "claude is not installed on this machine: "+anotherSum {
		t.Errorf("AC4: an agent whose program is missing says %q", r.Reason)
	}
}

func TestAWrongKeyOfAnAgentIsNamedAndOnlyItsWorkWaits(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	broken := filepath.Join(os.Getenv("STAGE"), "broken", "with-a-wrong-key")
	write(t, broken, "Invalid API key")
	t.Cleanup(func() { os.Remove(broken) })
	reader := strings.NewReplacer("coder", "reader", "claude", "grok", "one", "two").Replace(coder)
	m := s.lone(agentWork(agentsFile, strings.Replace(coder, "model = \"coder\"", "model = \"with-a-wrong-key\"", 1)+reader,
		"workflows/read.toml", strings.NewReplacer("small", "read", "coder", "reader").Replace(works)), begun{})
	m.remote("")
	m.serve()
	m.raise("sto_1")
	must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "read"}, ann))
	m.waits("sto_1", nobody, "it has not got agent coder: ", "Invalid API key")
	m.until("the story of the other agent ends", func() bool { return m.ended("sto_2") })
	named := func(agents []cloud.Agent) bool {
		is := func(name, state, reason string) bool {
			return slices.ContainsFunc(agents, func(a cloud.Agent) bool {
				return a.Name == name && a.State == state && strings.Contains(a.Reason, reason)
			})
		}
		return is("coder", cloud.Failing, "Invalid API key") && is("reader", cloud.Working, "")
	}
	m.until("status names the agent and what it said", func() bool {
		now, err := m.Status(t.Context())
		must(t, err)
		return named(now.Agents)
	})
	m.until("the hub knows the agent and what it said", func() bool {
		return slices.ContainsFunc(m.role.known(), func(h cloud.Host) bool { return h.This && named(h.Agents) })
	})
	if len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("it took work of the agent that cannot sign in")
	}
}

func gitBackend(t *testing.T, dir string) http.Handler {
	t.Helper()
	at, err := exec.Command("git", "--exec-path").Output()
	must(t, err)
	return &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(at)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"}}
}

func gitHost(t *testing.T, dir string) (address string, refuse *atomic.Pointer[string]) {
	t.Helper()
	refuse = &atomic.Pointer[string]{}
	serve := gitBackend(t, dir)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if service := refuse.Load(); service != nil && strings.Contains(r.URL.String(), *service) {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		serve.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL, refuse
}

func (s *site) refused(service, want string) {
	t := s.t
	m := s.lone(nil, begun{})
	bare := m.remote("")
	address, refuse := gitHost(t, filepath.Dir(bare))
	git(t, m.child, "remote", "set-url", "origin", address+"/child.git")
	refuse.Store(&service)
	m.serve()
	m.raise("sto_1")
	m.waits("sto_1", "a git remote of repository child: "+want, "403")
	m.lacking("a git remote of repository child: " + want)
	m.says("this machine lacks a git remote of repository child: " + want)
	if len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Errorf("AC4: a machine that is alone works on what %s refuses", service)
	}
	refuse.Store(nil)
	m.until("it works when the remote lets it", func() bool { return m.ended("sto_1") })
}

func TestAMachineThatIsAloneTakesNoWorkOfARepositoryItCannotRead(t *testing.T) {
	t.Parallel()
	newSite(t, cloudtest.Migrated(t)).refused("git-upload-pack", "branch main of the remote origin cannot be read")
}

func (w *trial) onlyReads(bare string) { w.takesNoPush(w.child, bare) }

func (w *trial) factoryOnlyReads() {
	w.t.Helper()
	w.published()
	w.takesNoPush(w.Root, git(w.t, w.Root, "remote", "get-url", "origin"))
}

func (w *trial) takesNoPush(dir, bare string) {
	w.t.Helper()
	address, refuse := gitHost(w.t, filepath.Dir(bare))
	git(w.t, dir, "remote", "set-url", "origin", address+"/"+filepath.Base(bare))
	push := "git-receive-pack"
	refuse.Store(&push)
}

func TestAMachineThatOnlyReadsARepositoryGetsNoWorkOfItThatPushesAndSaysWhy(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(map[string]string{
		"workflows/looks.toml": "name = \"looks\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nonly_reads = true\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[[workflows.rule]]\ncategory = \"look\"\nworkflow = \"looks\"\n" + onlyRule,
	}, begun{})
	bare := m.remote("")
	m.onlyReads(bare)
	tip := lands(t, bare, "main", "landed")
	m.serve()
	m.raise("sto_1")
	const reads = "the remote origin takes no push, and it can be read: only work that pushes is kept away: "
	m.waits("sto_1", "it has not got a git remote of repository child: "+reads)
	m.lacking("a git remote of repository child: " + reads)
	m.until("the hub tells the others", func() bool {
		return slices.ContainsFunc(m.role.known(), func(h cloud.Host) bool {
			return slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool {
				return l.What == remoteOf("child") && strings.Contains(l.Why, reads)
			})
		})
	})
	if len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("a machine that only reads was given work that pushes")
	}
	applied, err := m.Book.Applied()
	must(t, err)
	c, err := m.Config(t.Context())
	must(t, err)
	must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Category: "look", Repository: "child"}, ann))
	looks := engine.Action{Item: "sto_2", Workflow: "looks", Version: applied.Current, Step: "first", Kind: engine.KindCommand}
	if d, _ := placing.Decide(m.fromFiles(t.Context(), c, nil, true, looks)); d.Who == "" {
		t.Errorf("status says that work which only reads waits because %q", d.Why)
	}
	m.until("the story that only reads ends", func() bool { return m.ended("sto_2") })
	if it := m.itemNow("sto_2"); it.Revision.ID != tip || len(m.did("sto_2", engine.OpLapsed)) != 0 {
		t.Errorf("it ended at %s and not at %s, and lapsed %d times", it.Revision.ID, tip, len(m.did("sto_2", engine.OpLapsed)))
	}
}

func TestAMachineThatIsAloneTakesNoWorkWhileTheHubDoesNotAnswer(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(nil, begun{})
	m.remote("")
	m.cut.Store(true)
	m.serve()
	m.raise("sto_1")
	m.lacking("the hub: ")
	m.lacking("502")
	m.checksEnd()
	time.Sleep(3 * every)
	if len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("AC4: it works without the hub")
	}
	m.cut.Store(false)
	m.until("it works when the hub answers", func() bool { return m.ended("sto_1") })
	now, err := m.Status(t.Context())
	must(t, err)
	if slices.ContainsFunc(now.Lacks, func(l cloud.Lack) bool { return l.What == "the hub" }) {
		t.Errorf("AC4: it still names %+v", now.Lacks)
	}
}

func TestTheFolderOfEachSessionIsTrustedBeforeItStarts(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "seen")
	real, err := filepath.Abs(stage + "/bin")
	must(t, err)
	for program, file := range map[string]string{"claude": ".claude.json", "grok": ".grok/trusted_folders.toml", "agy": agy.trust.file} {
		write(t, filepath.Join(bin, program), fmt.Sprintf("#!/bin/sh\nsaid=untrusted\ngrep -qF -e \"\\\"$PWD\\\"\" -e \"'$PWD'\" \"$HOME/%s\" && said=trusted\necho \"%s $said $PWD\" >> %s\nexec %s/%s \"$@\"\n", file, program, seen, real, program))
		must(t, os.Chmod(filepath.Join(bin, program), 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	reader := strings.NewReplacer("coder", "reader", "claude", "grok", "one", "two").Replace(coder)
	judge := strings.NewReplacer("coder", "judge", "claude", "agy", "one", "three").Replace(coder)
	m := s.lone(agentWork("workflows/small.toml", strings.Replace(works, "pass = \"last\"", "gates = [\"seen\", \"judged\"]\npass = \"last\"", 1),
		"workflows/rules.toml", "[gates.seen]\nreview = \"do\"\nagents = [\"reader\"]\n[gates.judged]\nreview = \"do\"\nagents = [\"judge\"]\n[[workflows.rule]]\nworkflow = \"small\"\n", agentsFile, coder+reader+judge), begun{})
	m.remote("")
	m.serve()
	m.raise("sto_1")
	m.until("the story ends", func() bool { return m.ended("sto_1") })
	said := read(t, filepath.Dir(seen), "seen")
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
	t.Parallel()
	w := newSmall(t)
	w.able.found = map[string]finding{}
	for round := range 3000 {
		clear(w.able.found)
		var both sync.WaitGroup
		for _, side := range []string{"one", "two"} {
			both.Go(func() {
				w.able.learn(fmt.Sprintf("%s %d", side, round), 0, 0, func() error { return errors.New("gone") })
				if err := w.noteLacks(); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		if got := w.lacking(); len(got) != 2 {
			t.Fatalf("AC4: after round %d the file names only %+v", round, got)
		}
	}
}

func TestTrustIsAddedToWhatAPersonHas(t *testing.T) {
	home := atHome(t)
	write(t, filepath.Join(home, ".claude.json"), `{"count":12345678901234567890,"projects":{"/b":{"seen":1}}}`)
	write(t, filepath.Join(home, ".grok", "trusted_folders.toml"), "[folders.\"/b\"]\ntrusted = true\ndecided_at = 7\n")
	write(t, filepath.Join(home, agy.trust.file), `{"theme":"dark","trustedWorkspaces":["/b"]}`)
	for _, program := range []string{"claude", "grok", "agy"} {
		for range 2 {
			must(t, adapters[program].records("/a"))
		}
	}
	if said := read(t, home, ".claude.json"); !strings.Contains(said, "12345678901234567890") || !strings.Contains(said, `"seen": 1`) || strings.Count(said, `"hasTrustDialogAccepted": true`) != 1 {
		t.Errorf("AC4: %s", said)
	}
	if said := read(t, home, ".grok/trusted_folders.toml"); !strings.Contains(said, "decided_at = 7") || strings.Count(said, "trusted = true") != 2 {
		t.Errorf("AC4: %s", said)
	}
	if said := read(t, home, agy.trust.file); said != `{"theme":"dark","trustedWorkspaces":["/b", "/a"]}` {
		t.Errorf("AC4: %s", said)
	}
	write(t, filepath.Join(home, ".claude.json"), "{half")
	if err := adapters["claude"].records("/a"); err == nil || read(t, home, ".claude.json") != "{half" {
		t.Errorf("AC4: a file that cannot be read is written over: %v", err)
	}
}

func TestAWorktreeThatCannotBeTrustedIsShownAtItsAgent(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	before := adapters["claude"]
	t.Cleanup(func() { adapters["claude"] = before })
	var full atomic.Bool
	full.Store(true)
	use := before
	m := s.lone(agentWork(), begun{})
	use.records = func(dir string) error {
		if full.Load() && dir != m.Root && dir != m.child {
			return errors.New("the disk is full")
		}
		return before.records(dir)
	}
	adapters["claude"] = use
	m.remote("")
	state := func() cloud.Agent {
		t.Helper()
		all, err := m.checked()
		must(t, err)
		return all["coder"]
	}
	m.serve()
	m.checksEnd()
	if first := state(); first.State != cloud.Working {
		t.Fatalf("AC4: the first check says %+v", first)
	}
	m.raise("sto_1")
	named := func() bool {
		now := state()
		return now.State == cloud.Failing && strings.Contains(now.Reason, "sto_1") && strings.Contains(now.Reason, "cannot be recorded as trusted: the disk is full")
	}
	m.until("the agent is failing with the folder and the cause", named)
	m.stop()
	m.able.forget(agentOf("coder"))
	must(t, m.learn(t.Context()))
	if !named() {
		t.Errorf("AC4: a new check hides the fault: %+v", state())
	}
	full.Store(false)
	m.able.forget(agentOf("coder"))
	must(t, m.learn(t.Context()))
	if now := state(); now.State != cloud.Working {
		t.Errorf("AC4: the fault stays: %+v", now)
	}
	full.Store(true)
	coder, err := m.agent(t.Context(), "", "coder")
	must(t, err)
	fault := m.trusts("claude", "/away/sto_1")
	holds(t, fault, "the disk is full")
	m.worked("coder", coder, engine.Report{Verdict: engine.Cannot, Reason: fault.Error()})
	if !named() {
		t.Errorf("AC4: the fault is not shown at once: %+v", state())
	}
}

func TestTheWorkOfAMachineThatIsAloneIsAtTheRemoteBeforeItCounts(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(map[string]string{"workflows/small.toml": strings.NewReplacer("\"hold\"", "\"make\"", "gates = [\"seen\"]\n", "").Replace(twoSteps),
		"scripts/make":  "#!/bin/sh\nset -e\necho made > made\ngit add made\ngit commit --quiet -m made\n",
		"scripts/small": "#!/bin/sh\nset -e\ntest -e made\ngit ls-remote origin | grep \"^$(git rev-parse HEAD)\"\n"}, begun{})
	bare := m.remote("")
	m.serve()
	m.raise("sto_1")
	m.until("the story ends", func() bool { return m.ended("sto_1") })
	it, err := m.item("sto_1")
	must(t, err)
	if got := git(t, bare, "show", it.Revision.ID+":made"); got != "made" {
		t.Errorf("AC6: the remote has %q", got)
	}
}

func TestAStartedMachineThatLeadsWorksOnAnItemWithNoRepository(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(map[string]string{"workflows/small.toml": strings.NewReplacer("\"hold\"", "\"make\"", "gates = [\"seen\"]\n", "").Replace(twoSteps),
		"scripts/make":  "#!/bin/sh\necho made > paper\n",
		"scripts/small": "#!/bin/sh\nset -e\ntest -e paper\ngit -C \"$SATELLE_FACTORY\" ls-remote origin \"refs/heads/satelle/$SATELLE_ITEM.$(echo \"$SATELLE_REVISION\" | cut -c 1-12)\" | grep .\n"}, begun{})
	m.remote("")
	m.serve()
	must(t, m.Book.Create("sto_1", engine.Created{Title: "one"}, ann))
	m.until("the item ends", func() bool { return m.ended("sto_1") })
}

func TestAResultWhoseCommitCannotBePushedDoesNotCount(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.starts(begun{})
	bare := w.remote("")
	git(t, w.child, "remote", "set-url", "origin", bare+".away")
	p := w.story("sto_1", "child")
	old := w.revision("sto_1")
	must(t, w.Book.Revise("sto_1", old, ann))
	made := w.commit(p, "made")
	w.able.found = map[string]finding{remoteOf("child"): {}}
	a := engine.Action{Item: "sto_1", Step: "first", Worker: "host 1", Revision: old}
	done := engine.Report{Verdict: engine.Passed}
	r := w.safe(t.Context(), a, done, time.Now().Add(-stubborn))
	if r.Verdict != engine.Cannot || !strings.Contains(r.Lost, bare+".away") || r.Now != nil {
		t.Errorf("AC6: a commit that is only here counts: %+v", r)
	}
	if got := git(t, p.dir, "rev-parse", "HEAD"); got != old.ID {
		t.Errorf("AC6: the worktree stays at %s and not at %s", got, old.ID)
	}
	if _, kept := w.able.found[remoteOf("child")]; kept {
		t.Error("AC6: the remote is not looked at again")
	}
	if _, kept := w.gaveBack.Load(refusal{"sto_1", "first", "host 1"}); !kept {
		t.Error("AC6: the step is given to the same machine at once")
	}
	if r.Lacks != "" {
		t.Errorf("a server that is away counts as one that refuses: %s", r.Lacks)
	}
	w.gaveBack.Clear()
	git(t, w.child, "remote", "set-url", "origin", bare)
	git(t, p.dir, "reset", "--quiet", "--hard", made)
	refusesPushes(t, bare, "the token may not write a workflow")
	if r = w.safe(t.Context(), a, done, time.Now().Add(-pushesOn)); r.Lost == "" || !strings.Contains(r.Lacks, "the token may not write a workflow") {
		t.Errorf("a refusal of the git server is not told apart: %+v", r)
	}
	if _, kept := w.gaveBack.Load(refusal{"sto_1", "first", "host 1"}); kept {
		t.Error("a refusal of the git server ends after a time")
	}
	must(t, os.Remove(filepath.Join(bare, "hooks", "pre-receive")))
	git(t, p.dir, "reset", "--quiet", "--hard", made)
	if r = w.safe(t.Context(), a, done, time.Now()); r.Verdict != engine.Passed || r.Now == nil || r.Now.ID != made || !strings.Contains(git(t, bare, "show-ref"), made) {
		t.Errorf("AC6: %+v", r)
	}
}

func TestAResultWhoseRepositoryIsNotKnownDoesNotCount(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.starts(begun{})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "away", Workflow: "small"}, ann))
	a := engine.Action{Item: "sto_1", Step: "first", Worker: "host 1", Revision: engine.Revision{ID: "abc"}}
	r := w.safe(t.Context(), a, engine.Report{Verdict: engine.Passed}, time.Now())
	if r.Verdict != engine.Cannot || !strings.Contains(r.Lost, "targets repository away") || r.Now != nil {
		t.Errorf("AC6: a result that nobody could push counts: %+v", r)
	}
	if _, kept := w.gaveBack.Load(refusal{"sto_1", "first", "host 1"}); !kept {
		t.Error("AC6: the step is given to the same machine at once")
	}
}
