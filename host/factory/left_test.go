package factory_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func leaving(t *testing.T) (home string) {
	t.Helper()
	home = hosttest.AtHome(t)
	hosttest.Write(t, filepath.Join(home, ".leaves"), "")
	for _, use := range factory.Adapters {
		if use.Stores.Variable != "" {
			t.Setenv(use.Stores.Variable, "")
		}
	}
	return home
}

func filesOf(t *testing.T, home string) map[string]string {
	t.Helper()
	found := map[string]string{}
	hosttest.Must(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() || d.Name() == ".leaves" {
			return err
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		found[strings.TrimPrefix(path, home+"/")] = string(data)
		return err
	}))
	return found
}

func sessionsOf(t *testing.T, home string) (ids, kinds []string) {
	t.Helper()
	for line := range strings.Lines(hosttest.Read(t, home, ".leaves")) {
		id, kind, _ := strings.Cut(strings.TrimSpace(line), " ")
		ids, kinds = append(ids, id), append(kinds, kind)
	}
	return ids, kinds
}

func namedIn(files map[string]string, id string) (paths []string) {
	for path, text := range files {
		if strings.Contains(path, id) || strings.Contains(text, id) {
			paths = append(paths, path)
		}
	}
	return paths
}

func TestWhatEachProgramLeftGoesWhenItsTimeHasPassed(t *testing.T) {
	for program := range factory.Adapters {
		t.Run(program, func(t *testing.T) {
			home := leaving(t)
			agents := strings.ReplaceAll(hosttest.Coder+hosttest.Adviser+strings.ReplaceAll(hosttest.Coder, "coder", "judge"), `"claude"`, `"`+program+`"`)
			m := hosttest.Alone(t, hosttest.AgentWork("workflows/small.toml", strings.Replace(hosttest.Works, "pass = \"last\"", "gates = [\"judged\"]\npass = \"last\"", 1),
				"workflows/wish.toml", hosttest.Wishes, "workflows/rules.toml", "[gates.judged]\nreview = \"do\"\nagents = [\"judge\"]\n"+hosttest.WishRules,
				"skills/advise.md", "Help them.\n", factory.AgentsFile, agents, "scripts/split", "#!/bin/sh\n"))
			m.Edit(factory.ConfigFile, "[machine]", hosttest.Roster+"[machine]")
			m.Put(nil)
			m.ServeNow()
			m.RaiseAt("sto_left")
			m.Wishes("sto_talk", hosttest.Cy, "A bell")
			hosttest.Must(t, m.Book.Say("sto_talk", "answer It could ring.", hosttest.Cy))
			m.TalkAnswered("sto_talk", 2)
			m.Until("the story ends", func() bool { return m.Ended("sto_left") })
			m.Until("its worktree is gone", func() bool { return !factory.Exists(m.Runtime("work", "sto_left")) })
			for _, name := range []string{"coder", "adviser", "judge"} {
				m.Until("the questions to "+name+" have ended", func() bool {
					defer m.OnlyAsker(name)()
					return m.KeptOf(name).State == cloud.Working
				})
			}
			m.Stop()
			c, err := m.Config(t.Context())
			hosttest.Must(t, err)
			judge, err := m.Agent(t.Context(), "", "judge")
			hosttest.Must(t, err)
			_, err = m.QuestionAgent(t.Context(), "judge", judge, c, false)
			hosttest.Must(t, err)
			ids, kinds := sessionsOf(t, home)
			for _, kind := range []string{"step", "gate", "talk", "question"} {
				if !slices.Contains(kinds, kind) {
					t.Errorf("no %s was started: %v", kind, kinds)
				}
			}
			before := filesOf(t, home)
			first := slices.MinFunc(m.RecordsLeft(), func(a, b *factory.Left) int { return a.Began.Compare(b.Began) })
			if said := m.DropsLeftAt(first.Began.Add(hosttest.Week - 10*time.Minute)); len(said) != 0 || !maps.Equal(before, filesOf(t, home)) {
				t.Errorf("before the time something is removed: %q", said)
			}
			for _, id := range ids {
				if len(namedIn(before, id)) < 4 {
					t.Errorf("%s left only %v", id, namedIn(before, id))
				}
			}
			if said := m.DropsLeft(hosttest.Week); len(said) != 0 {
				t.Errorf("%q", said)
			}
			if after := filesOf(t, home); len(after) != 0 {
				t.Errorf("after the time there is still %v", slices.Sorted(maps.Keys(after)))
			}
			if logs, _ := filepath.Glob(m.Runtime("sessions", "*", factory.AgyLog)); len(logs) != 0 {
				t.Errorf("after the time there is still %v", logs)
			}
			if left := m.RecordsLeft(); len(left) != 0 {
				t.Errorf("%d records stay", len(left))
			}
			for _, dir := range []string{".claude/projects", ".grok/sessions", ".grok/agent-host/projects"} {
				entries, _ := os.ReadDir(filepath.Join(home, dir))
				for _, e := range entries {
					if strings.Contains(e.Name(), "runtime") {
						t.Errorf("%s keeps the empty folder %s", dir, e.Name())
					}
				}
			}
		})
	}
}

func TestWhatASessionLeftGoesAfterTheTimeThatTheFactorySets(t *testing.T) {
	home := leaving(t)
	w := hosttest.NewSmall(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\nsessions_kept = \"2d\"\n")
	w.Put(nil)
	id := w.AsksIn("claude", w.Root)
	for _, c := range []struct {
		after time.Duration
		stays bool
	}{{47 * time.Hour, true}, {48 * time.Hour, false}} {
		if said := w.DropsLeft(c.after); len(said) != 0 || (len(namedIn(filesOf(t, home), id)) != 0) != c.stays {
			t.Errorf("after %s there is %v: %q", c.after, namedIn(filesOf(t, home), id), said)
		}
	}
}

func TestWhatARunLeftInAHomeThatAPersonHasSetGoes(t *testing.T) {
	for program, c := range map[string]struct{ variable, theirs string }{
		"claude": {"CLAUDE_CONFIG_DIR", "file-history/theirs/a"},
		"grok":   {"GROK_HOME", "agent-host/sessions/theirs/meta.json"},
	} {
		t.Run(program, func(t *testing.T) {
			home, set := leaving(t), t.TempDir()
			t.Setenv(c.variable, set)
			hosttest.Write(t, filepath.Join(set, c.theirs), "x")
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			id := w.AsksIn(program, w.Root)
			if there, usual := namedIn(filesOf(t, set), id), namedIn(filesOf(t, home), id); len(there) < 4 || len(usual) != 0 {
				t.Fatalf("it left %v in the home that is set, and %v in the usual one", there, usual)
			}
			if said := w.DropsLeft(hosttest.Week); len(said) != 0 {
				t.Errorf("%q", said)
			}
			if after := filesOf(t, set); !maps.Equal(after, map[string]string{c.theirs: "x"}) {
				t.Errorf("after the time there is %v", after)
			}
		})
	}
}

func TestATraceOfGrokGoesWhenTheTimeOfItsLogIsASecondBehind(t *testing.T) {
	home := leaving(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.AsksIn("grok", w.Root)
	logs, err := filepath.Glob(filepath.Join(home, ".grok/agent-host/daemon-logs/*.log"))
	hosttest.Must(t, err)
	traces, err := filepath.Glob(filepath.Join(home, ".grok/memtrace/*.jsonl"))
	hosttest.Must(t, err)
	if len(logs) != 1 || len(traces) != 1 {
		t.Fatalf("it left the logs %v and the traces %v", logs, traces)
	}
	info, err := os.Stat(logs[0])
	hosttest.Must(t, err)
	_, pid, _ := strings.Cut(filepath.Base(traces[0]), "-")
	trace := func(after int64) string {
		return fmt.Sprintf(".grok/memtrace/%d-%s", info.ModTime().Unix()+after, pid)
	}
	hosttest.Must(t, os.Rename(traces[0], filepath.Join(home, trace(1))))
	hosttest.Write(t, filepath.Join(home, trace(2)), "later")
	if said := w.DropsLeft(hosttest.Week); len(said) != 0 {
		t.Errorf("%q", said)
	}
	if after := filesOf(t, home); !maps.Equal(after, map[string]string{trace(2): "later"}) {
		t.Errorf("after the time there is %v", after)
	}
}

func TestWhatACutOffRunLeftGoesAfterTheNextStart(t *testing.T) {
	for _, program := range []string{"claude", "agy"} {
		t.Run(program, func(t *testing.T) {
			home := leaving(t)
			m := hosttest.Alone(t, hosttest.AgentWork(factory.AgentsFile, strings.Replace(hosttest.Coder, `"claude"`, `"`+program+`"`, 1)))
			id := "sto_cutoff" + program
			goOn := m.Paused(id)
			m.ServeNow()
			m.RaiseAt(id)
			first := ""
			m.Until("the step has left something", func() bool {
				ids, kinds := sessionsOf(t, home)
				if at := slices.Index(kinds, "step"); at >= 0 {
					first = ids[at]
				}
				return first != "" && slices.ContainsFunc(m.RecordsLeft(), func(l *factory.Left) bool { return l.Session == first })
			})
			m.Stop()
			if len(namedIn(filesOf(t, home), first)) < 4 {
				t.Fatalf("it left %v", filesOf(t, home))
			}
			m.AgesLeft()
			goOn()
			m.ServeNow()
			m.Until("what it left goes", func() bool { return len(namedIn(filesOf(t, home), first)) == 0 })
			m.Until("the story ends", func() bool { return m.Ended(id) })
		})
	}
}

func TestWhatASessionThatWasAskedOnceMoreLeftGoes(t *testing.T) {
	home := leaving(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	item := "left_" + factory.NewUUID()
	goOn := w.Paused("again-" + item)
	s := factory.AgentSession{ID: factory.NewUUID(), Item: item, Dir: w.Root, Prompt: "behave silent\nagain passed it is done\n- item: " + item + "\n- step: s\n- files that may be written: **\n"}
	ended := make(chan engine.Report, 1)
	go func() {
		ended <- w.AnswerOf(t.Context(), factory.Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, s, nil)
	}()
	testutil.Until(t, 20*time.Millisecond, "the session is asked", func() bool {
		return strings.Contains(hosttest.Read(t, os.Getenv("STAGE"), "notes"), "again claude "+item+" ")
	}, func() string { return "" })
	before := filesOf(t, home)
	if said := w.DropsLeft(hosttest.Week); len(said) != 0 || len(namedIn(before, s.ID)) < 4 || !maps.Equal(before, filesOf(t, home)) {
		t.Errorf("while it is asked something is removed: %q", said)
	}
	goOn()
	if r := <-ended; r.Verdict != engine.Passed || r.Session != s.ID {
		t.Fatalf("%+v", r)
	}
	if said := w.DropsLeft(hosttest.Week); len(said) != 0 || len(filesOf(t, home)) != 0 || len(w.RecordsLeft()) != 0 {
		t.Errorf("after the time there is still %v: %q", slices.Sorted(maps.Keys(filesOf(t, home))), said)
	}
}

func TestOnlyWhatARunOfSatelleLeftIsRemoved(t *testing.T) {
	const old, theirs = "0ld0ld00-0000-4000-8000-000000000001", "7he1r500-0000-4000-8000-000000000002"
	for program := range factory.Adapters {
		t.Run(program, func(t *testing.T) {
			home := leaving(t)
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			tree := w.Runtime("work", "sto_1", "child")
			hosttest.Must(t, os.MkdirAll(tree, 0o700))
			mixed := fmt.Sprintf("{\"session_id\":%q,\"prompt\":\"one\"}\nno JSON\n{\"session_id\":%q}\n", old, theirs)
			kept := map[string]string{".claude/.credentials.json": "{}", ".claude.json": `{"projects":{}}`, ".claude/settings.json": "{}",
				".grok/auth.json": "{}", ".grok/config.toml": "a = 1\n", ".grok/trusted_folders.toml": "[folders]\n", factory.Agy.Trust.File: "{}",
				".gemini/antigravity-cli/implicit/x.pb": "x", ".grok/memtrace/100-7.jsonl": "x",
				".grok/agent-host/daemon-logs/daemon-7-b.log": "[hostStorage] seeded host-native storage for session " + theirs + " (0 piece(s) copied)\n",
				".claude/sessions/7.json":                     `{"sessionId":"` + theirs + `"}`, ".claude/sessions/7.a.key": "x"}
			for _, dir := range []string{w.Root, tree} {
				kept[".grok/sessions/"+url.PathEscape(dir)+"/prompt_history.jsonl"] = mixed
				kept[".grok/agent-host/projects/"+strings.Trim(factory.GrokNames.ReplaceAllString(dir, "-"), "-")+"/agent-tools/a.txt"] = "x"
				for _, id := range []string{old, theirs} {
					kept[".claude/projects/"+factory.ClaudeNames.ReplaceAllString(dir, "-")+"/"+id+".jsonl"] = "x"
				}
			}
			for _, id := range []string{old, theirs} {
				for _, path := range []string{".claude/file-history/ID/a", ".claude/session-env/ID/a.sh", ".grok/agent-host/sessions/ID/meta.json", ".grok/agent-host/session-leases/ID.lock",
					".gemini/antigravity-cli/conversations/ID.db", ".gemini/antigravity-cli/brain/ID/a"} {
					kept[strings.Replace(path, "ID", id, 1)] = "x"
				}
			}
			for path, text := range kept {
				hosttest.Write(t, filepath.Join(home, path), text)
			}
			for _, dir := range []string{w.Root, tree} {
				id := w.AsksIn(program, dir)
				if len(namedIn(filesOf(t, home), id)) < 4 {
					t.Fatalf("%s left nothing", id)
				}
				if program == "grok" {
					var log string
					for _, path := range namedIn(filesOf(t, home), id) {
						if strings.Contains(path, "daemon-logs") {
							log = filepath.Base(path)
						}
					}
					shared := "[hostStorage] seeded host-native storage for session " + id + " \n[hostStorage] seeded host-native storage for session " + theirs + " \n"
					kept[".grok/agent-host/daemon-logs/daemon-8-"+id+".log"] = shared
					hosttest.Write(t, filepath.Join(home, ".grok/agent-host/daemon-logs/daemon-8-"+id+".log"), shared)
					trace := ".grok/memtrace/100-" + strings.Split(log, "-")[1] + ".jsonl"
					kept[trace] = "earlier"
					hosttest.Write(t, filepath.Join(home, trace), "earlier")
				}
			}
			unsaid := &factory.Left{Program: "agy", Home: filepath.Join(home, ".gemini/antigravity-cli"), Dir: tree, Began: time.Now(), Path: w.LeftFile(factory.NewUUID())}
			hosttest.Must(t, unsaid.Write())
			hosttest.Must(t, os.RemoveAll(w.Runtime("work", "sto_1")))
			if said := w.DropsLeft(hosttest.Week); len(said) != 0 {
				t.Errorf("%q", said)
			}
			after := filesOf(t, home)
			for path, text := range kept {
				if after[path] != text {
					t.Errorf("%s was %q and is %q", path, text, after[path])
				}
				delete(after, path)
			}
			if len(after) != 0 {
				t.Errorf("what a run left stays: %v", after)
			}
		})
	}
}

func TestAPromptWrittenWhileAHistoryIsClearedStays(t *testing.T) {
	testutil.Beside(t)
	of := func(id string) string { return fmt.Sprintf("{\"session_id\":%q}\n", id) }
	for name, c := range map[string]struct{ before, begun string }{
		"beside others":   {of("theirs"), ""},
		"alone":           {"", ""},
		"in half a write": {of("theirs"), `{"session`},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			path := filepath.Join(t.TempDir(), "prompt_history.jsonl")
			hosttest.Write(t, path, c.before+of("ours")+c.begun)
			open, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			hosttest.Must(t, err)
			defer open.Close()
			rest, err := factory.DropLines(path, map[string]bool{"ours": true})
			hosttest.Must(t, err)
			_, err = open.WriteString(strings.TrimPrefix(of("late"), c.begun))
			hosttest.Must(t, err)
			hosttest.Must(t, rest())
			if got, want := hosttest.Read(t, filepath.Dir(path), filepath.Base(path)), c.before+of("late"); got != want {
				t.Errorf("the history is %q and not %q", got, want)
			}
		})
	}
}

func TestTheFilesOfASessionThatRunsStayAlsoUnderANewProgram(t *testing.T) {
	home := leaving(t)
	m := hosttest.Alone(t, hosttest.AgentWork())
	const id = "sto_stays"
	goOn := m.Paused(id)
	m.ServeNext(hosttest.Takes)
	m.RaiseAt(id)
	m.AtWork(id)
	ids, kinds := sessionsOf(t, home)
	runs := ids[slices.Index(kinds, "step")]
	before := len(namedIn(filesOf(t, home), runs))
	stays := func(when string) {
		t.Helper()
		if said := m.DropsLeft(hosttest.Week); len(said) != 0 || before < 4 || len(namedIn(filesOf(t, home), runs)) != before {
			t.Errorf("%s something of the running session is removed: %q", when, said)
		}
	}
	stays("before the change")
	m.HandsOver()
	m.ServeNext(hosttest.Takes)
	m.Until("the session is taken over", func() bool { return !factory.Exists(m.Runtime(factory.HandedFile)) })
	stays("after the change")
	goOn()
	m.Once(id)
	m.Stop()
	if said := m.DropsLeft(hosttest.Week); len(said) != 0 || len(namedIn(filesOf(t, home), runs)) != 0 {
		t.Errorf("after its end it left %v: %q", namedIn(filesOf(t, home), runs), said)
	}
}

func TestWhatCannotBeRemovedIsToldOnceAndStopsNoWork(t *testing.T) {
	home := leaving(t)
	m := hosttest.Alone(t, hosttest.AgentWork())
	id, other := m.AsksIn("claude", m.Root), m.AsksIn("claude", m.Root)
	locked := filepath.Join(home, ".claude", "file-history")
	theirs := filepath.Join(locked, other)
	hosttest.Must(t, os.RemoveAll(theirs))
	hosttest.Must(t, os.Chmod(locked, 0o555))
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	m.AgesLeft()
	told := "what session " + id + " of claude left stays: "
	for _, item := range []string{"sto_one", "sto_two"} {
		m.ServeNow()
		m.Says(told)
		m.RaiseAt(item)
		m.Until("the story ends", func() bool { return m.Ended(item) })
		m.Stop()
		if said := m.DropsLeft(0); len(said) != 0 {
			t.Errorf("it is told again: %q", said)
		}
	}
	if said := m.Said.String(); strings.Count(said, told) != 1 || !strings.Contains(said, "permission denied") {
		t.Errorf("the log says\n%s", said)
	}
	if left := namedIn(filesOf(t, home), other); len(left) != 0 {
		t.Errorf("of the other session there is still %v", left)
	}
	hosttest.Must(t, os.Chmod(locked, 0o755))
	if said := m.DropsLeft(0); len(said) != 0 || len(namedIn(filesOf(t, home), id)) != 0 || factory.Exists(m.LeftFile(id)) {
		t.Errorf("it stays when it can be removed: %q", said)
	}
}
