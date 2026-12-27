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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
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

func (s *site) lone(files map[string]string, b begun) *member {
	s.t.Helper()
	w := newSmall(s.t)
	w.put(files)
	m := s.member(w, false)
	_, err := m.Join(s.t.Context(), m.server, "")
	must(s.t, err)
	w.starts(b)
	return m
}

func (m *member) checksEnd() {
	m.t.Helper()
	m.until("its first checks end", func() bool { return !m.unchecked() })
}

func (m *member) lacking(want string) {
	m.t.Helper()
	m.until("status names "+want, func() bool {
		now, err := m.Status(m.t.Context())
		must(m.t, err)
		return slices.ContainsFunc(now.Lacks, func(l cloud.Lack) bool { return strings.Contains(l.What+": "+l.Why, want) })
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
	start := Start{Server: b.server, Root: b.Root, Type: engine.Dedicated}
	must(t, start.join(t.Context()))
	must(t, os.RemoveAll(b.child))
	must(t, start.equip(t.Context(), func(string) {}))
	must(t, b.Close())
	b.Factory, err = Open(b.Root)
	must(t, err)
	if why := b.begun.Repositories["child"]; !b.role.started || !strings.Contains(why, "repositories.child.url") {
		t.Errorf("AC2: a repository with no address is not named: %+v", b.begun)
	}
	if o := b.offers(); o.Type != engine.Dedicated || b.settings().Machine.Type != engine.Dedicated {
		t.Errorf("a machine that began as a dedicated one says %q and is %s", o.Type, b.settings().Machine.Type)
	}
	b.serve()
	b.says("this machine is prime under number")
	a.serve()
	a.says("this machine is prime under number")
	a.raise("sto_1")
	a.until("the person's machine works", func() bool { return a.ended("sto_1") })
	work, _ := s.forWork(w.clone())
	for _, c := range []struct {
		name  string
		m     *member
		start Start
		hands bool
	}{
		{"one of a person that can orchestrate", s.member(w.clone(), false), Start{CanRun: []string{"worker", engine.Orchestrator}}, false},
		{"one that is told to lead and cannot orchestrate", s.member(w.clone(), false), Start{Lead: true, CanRun: []string{"worker"}}, true},
		{"one that can orchestrate and is signed in only for work", work, Start{CanRun: []string{engine.Orchestrator}}, true},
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
	w.put(map[string]string{"workflows/small.toml": strings.Replace(oneStep, "\"small\"\npass", "\"hold\"\npass", 1), "scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hold})
	back := s.member(w, false)
	of := w.clone()
	git(t, of.child, "remote", "set-url", "origin", bare)
	leads, _ := s.withKey(of, false)
	must(t, Start{Server: back.server, Root: back.Root}.join(t.Context()))
	back.trial.starts(begun{})
	back.serve()
	back.says("this machine is prime under number")

	must(t, Start{Server: leads.server, Root: leads.Root, Lead: true}.join(t.Context()))
	leads.trial.starts(begun{})
	leads.serve()
	leads.says("this machine is prime under number")
	leads.raise("sto_1")
	leads.raise("sto_2")
	leads.until("each machine works on a story", func() bool {
		one, two := leads.runs("sto_1"), leads.runs("sto_2")
		return one != "" && two != "" && one != two
	})
	write(t, filepath.Join(stage, "open-sto_1"), "")
	write(t, filepath.Join(stage, "open-sto_2"), "")
	leads.until("both stories end", func() bool { return leads.ended("sto_1") && leads.ended("sto_2") })
}

func TestAContainerSignedInOnlyForWorkSaysThatItCannotLeadAndDoesNotJoin(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	person := s.member(w, false)
	_, err := person.Join(t.Context(), person.server, "")
	must(t, err)
	work, _ := s.forWork(w.clone())
	err = Start{Server: work.server, Root: work.Root, Lead: true}.join(t.Context())
	holds(t, err, "this sign-in is only for work and cannot lead")
	if j, err := work.Joined(); j != nil || err != nil {
		t.Errorf("a join that was refused is kept: %+v %v", j, err)
	}
	if hosts, err := person.askHosts(t.Context(), person.server, "trial"); err != nil || len(hosts) != 1 {
		t.Errorf("the machines of the factory are %+v %v", hosts, err)
	}
}

func TestNothingIsTakenBeforeTheFirstChecksHaveEnded(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	held := filepath.Join(os.Getenv("STAGE"), "hold", "slow-to-answer")
	write(t, held, "")
	t.Cleanup(func() { os.Remove(held) })
	m := s.lone(map[string]string{agentsFile: strings.Replace(coder, "model = \"coder\"", "model = \"slow-to-answer\"", 1)}, begun{})
	m.remote("")
	m.serve()
	m.says("this machine is prime under number")
	m.raise("sto_1")
	m.waits("sto_1", "its first checks have not ended")
	var o offer
	must(t, json.Unmarshal(m.offer(t.Context()), &o))
	if o.Items != 0 || len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Errorf("AC4: before its checks have ended it offers %d places, or has started work", o.Items)
	}
	must(t, os.Remove(held))
	m.until("it works", func() bool { return m.ended("sto_1") })
}

func TestAMissingToolKeepsAwayOnlyTheWorkThatNeedsIt(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	m := s.lone(agentWork("workflows/scripted.toml", strings.Replace(oneStep, "\"small\"", "\"scripted\"", 1), toolsFile, listOf("quill", "1.2")), begun{Tools: map[string]string{"quill": "its sum is another"}})
	m.remote("")
	m.serve()
	must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Workflow: "scripted"}, ann))
	const lack = "tool quill 1.2: quill is not on the PATH; when it was started: its sum is another; start this machine again"
	m.waits("sto_1", "it has not got "+lack)
	m.lacking(lack)
	m.raise("sto_2")
	m.until("the work of the agent ends", func() bool { return m.ended("sto_2") })
	if len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("AC4: a script ran without its tool")
	}
}

func TestAToolThatNoAgentUsesIsNamedAlsoWhenItIsAnAgentProgram(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	atHome(t)
	m := s.lone(agentWork(toolsFile, listOf("claude", "7.1")+listOf("grok", "7.1")), begun{Tools: map[string]string{"claude": "its sum is another", "grok": "its address is gone"}})
	m.remote("")
	m.serve()
	m.lacking("its address is gone")
	m.lacking("its sum is another")
	m.checksEnd()
	if needs, err := m.toolNeeds(t.Context(), engine.Action{Command: "small"}); err != nil || !slices.Equal(needs, []string{"tool grok 7.1"}) {
		t.Errorf("a script needs the tools %q, %v", needs, err)
	}
	c, err := m.agent(t.Context(), "", "coder")
	must(t, err)
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty"))
	if r := m.ask(t.Context(), c, session{id: newUUID(), dir: m.Root}, nil); r.Reason != "claude is not installed on this machine: its sum is another" {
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
	m.until("the work of the other agent ends", func() bool { return m.ended("sto_2") })
	m.waits("sto_1", "it has not got agent coder: ", "Invalid API key")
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
		t.Error("AC4: it took the work of an agent that cannot sign in")
	}
}

func gitHost(t *testing.T, dir string) (address string, refuse *atomic.Pointer[string]) {
	t.Helper()
	at, err := exec.Command("git", "--exec-path").Output()
	must(t, err)
	refuse = &atomic.Pointer[string]{}
	serve := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(at)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"}}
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
	m.waits("sto_1", "it has not got a git remote of repository child: "+want, "403")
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

func (w *trial) onlyReads(bare string) {
	w.t.Helper()
	address, refuse := gitHost(w.t, filepath.Dir(bare))
	git(w.t, w.child, "remote", "set-url", "origin", address+"/"+filepath.Base(bare))
	push := "git-receive-pack"
	refuse.Store(&push)
}

func TestAMachineThatOnlyReadsSaysSoAndWhichWorkItDoesNotGet(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(map[string]string{"workflows/small.toml": strings.Replace(oneStep, "command = \"small\"\n", "command = \"small\"\nwrites = [\"**\"]\n", 1)}, begun{})
	m.onlyReads(m.remote(""))
	m.serve()
	m.raise("sto_1")
	const reads, without = "it only reads: the remote origin takes no push", "no step of an agent and no command with writes"
	m.waits("sto_1", reads, without)
	m.lacking("a git remote of repository child: " + reads)
	m.lacking(without)
	m.until("the hub tells the others", func() bool {
		return slices.ContainsFunc(m.role.known(), func(h cloud.Host) bool {
			return slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool {
				return l.What == remoteOf("child") && strings.Contains(l.Why, reads) && strings.Contains(l.Why, without)
			})
		})
	})
	if len(m.did("sto_1", engine.OpStarted)) != 0 {
		t.Error("a machine that only reads was given a command with writes")
	}
}

func TestAMachineThatIsAloneAndOnlyReadsDoesAStoryThatCommitsNothing(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	stage := t.TempDir()
	m := s.lone(map[string]string{
		"workflows/small.toml": strings.Replace(twoSteps, "command = \"hold\"\n", "command = \"small\"\ngates = [\"seen\"]\n", 1),
		"workflows/rules.toml": seen,
		"scripts/look":         "#!/bin/sh\nset -e\ntouch " + stage + "/looks\nwhile [ ! -e " + stage + "/go ]; do sleep 0.1; done\n",
	}, begun{})
	bare := m.remote("")
	m.onlyReads(bare)
	tip := lands(t, bare, "main", "before")
	m.serve()
	m.raise("sto_1")
	m.until("the gate runs", func() bool { return exists(filepath.Join(stage, "looks")) })
	lands(t, bare, "main", "between")
	write(t, filepath.Join(stage, "go"), "")
	m.until("the story ends", func() bool { return m.ended("sto_1") })
	it, err := m.item("sto_1")
	must(t, err)
	git(t, bare, "merge-base", "--is-ancestor", tip, it.Revision.ID)
	if lost := m.did("sto_1", engine.OpLapsed); len(lost) != 0 {
		t.Errorf("work that committed nothing was given back: %+v", lost)
	}
}

func TestACommitLeftOnAMachineThatOnlyReadsIsDoneAgainByOneThatCanPush(t *testing.T) {
	t.Parallel()
	gated := strings.Replace(oneStep, "pass =", "gates = [\"seen\"]\npass =", 1)
	for name, c := range map[string]struct {
		flow, gate string
		reader     int
		person     bool
	}{
		"a step on a worker":                {strings.Replace(oneStep, "\"small\"\npass", "\"leaves\"\npass", 1), "", 1, false},
		"a gate on a worker":                {gated, "seen", 1, false},
		"a step on the prime":               {strings.Replace(oneStep, "\"small\"\npass", "\"leaves\"\npass", 1), "", 0, false},
		"a gate on the prime":               {gated, "seen", 0, false},
		"a gate on the machine of a person": {gated, "seen", 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fl := newSite(t, cloudtest.Migrated(t)).fleet(2, "", map[string]string{
				"small.toml": c.flow,
				"busy.toml":  "name = \"busy\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n",
				"rules.toml": strings.Replace(seen, "\"look\"", "\"leaves\"", 1),
			}, map[string]string{"hold": hold,
				"leaves": "[ ! -e made ] || exit 0\necho x > made\ngit add made\ngit commit --quiet -m made\ntouch $stage/left\nwhile [ ! -e $stage/go ]; do sleep 0.1; done\n"})
			prime, reads, pushes := fl.hosts[0], fl.hosts[c.reader], fl.hosts[1-c.reader]
			fl.hosts[1].stop()
			reads.stop()
			if !c.person {
				reads.trial.starts(begun{})
			}
			reads.onlyReads(fl.bare)
			if reads == prime {
				prime.serve()
				prime.until("it is prime again", func() bool { return strings.Count(prime.said.String(), "this machine is prime under number") == 2 })
			}
			fl.hosts[1].serve()
			prime.until("the prime knows what each machine can do", func() bool {
				return slices.ContainsFunc(prime.role.known(), func(h cloud.Host) bool {
					o, _ := offered(h)
					return h.This == (reads == prime) && h.Serves && slices.Contains(o.Has, readingOf("child")) != c.person
				}) && slices.ContainsFunc(prime.role.known(), func(h cloud.Host) bool {
					o, _ := offered(h)
					return h.This == (pushes == prime) && h.Serves && slices.Contains(o.Has, remoteOf("child"))
				})
			})
			reader, pusher := reads.me(), pushes.me()
			busy := func(id string) {
				must(t, prime.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "busy"}, ann))
			}
			write(t, filepath.Join(fl.stage, "open-sto_3"), "")
			busy("sto_1")
			prime.until("the machine that can push is full", func() bool { return prime.runs("sto_1") == pusher })
			prime.raise("sto_2")
			prime.until("the other one commits", func() bool { return exists(filepath.Join(fl.stage, "left")) })
			busy("sto_3")
			prime.until("the prime looked at every worktree since", func() bool {
				it, err := prime.item("sto_3")
				return err == nil && it.Revision.ID != ""
			})
			write(t, filepath.Join(fl.stage, "go"), "")
			prime.lists("sto_2", func(s Status) []Line { return s.Places }, "this work left a commit on such a machine before")
			left := git(t, reads.child, "for-each-ref", "--format=%(objectname)", "refs/satelle/left/sto_2/")
			if lost := prime.did("sto_2", engine.OpLapsed); len(lost) != 1 || lost[0].Gate != c.gate || lost[0].Worker != reader || left == "" ||
				!strings.Contains(lost[0].Reason, left) || !strings.Contains(lost[0].Reason, "takes no push") {
				t.Fatalf("commit %q is kept, and the ledger says %+v", left, lost)
			}
			write(t, filepath.Join(fl.stage, "open-sto_1"), "")
			prime.until("the story ends", func() bool { return prime.ended("sto_2") })
			var who []string
			for _, a := range prime.did("sto_2", engine.OpStarted) {
				if a.Gate == c.gate {
					who = append(who, a.Worker)
				}
			}
			if len(who) < 2 || who[0] != reader || slices.Contains(who[1:], reader) {
				t.Errorf("the work was given to %v, and %s only reads", who, reader)
			}
			it, err := prime.item("sto_2")
			must(t, err)
			if got := git(t, pushes.child, "show", it.Revision.ID+":made"); got != "x" {
				t.Errorf("the story ended with %q", got)
			}
		})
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
	git(t, w.child, "remote", "set-url", "origin", bare)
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
