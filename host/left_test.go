package host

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
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const week = 7 * 24 * time.Hour

func leaving(t *testing.T) (home string) {
	t.Helper()
	home = atHome(t)
	write(t, filepath.Join(home, ".leaves"), "")
	for _, use := range adapters {
		if use.stores.variable != "" {
			t.Setenv(use.stores.variable, "")
		}
	}
	return home
}

func filesOf(t *testing.T, home string) map[string]string {
	t.Helper()
	found := map[string]string{}
	must(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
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
	for line := range strings.Lines(read(t, home, ".leaves")) {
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

func (w *trial) recordsLeft() (all []*left) {
	w.t.Helper()
	entries, err := os.ReadDir(filepath.Dir(w.leftFile("")))
	must(w.t, err)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != leftEnd {
			continue
		}
		l, err := readLeft(filepath.Join(filepath.Dir(w.leftFile("")), e.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		must(w.t, err)
		all = append(all, l)
	}
	return all
}

func (w *trial) agesLeft() {
	w.t.Helper()
	for _, l := range w.recordsLeft() {
		l.Began = l.Began.Add(-week)
		must(w.t, l.write())
	}
}

func (w *trial) dropsLeft(after time.Duration) (said []string) {
	w.t.Helper()
	return w.dropsLeftAt(time.Now().Add(after))
}

func (w *trial) dropsLeftAt(now time.Time) (said []string) {
	w.t.Helper()
	w.dropLeft(w.t.Context(), now, func(s string) { said = append(said, s) })
	return said
}

func (w *trial) asksIn(program, dir string) string {
	w.t.Helper()
	r := w.ask(w.t.Context(), Agent{Program: program, Limit: engine.Duration(time.Minute)}, session{id: newUUID(), dir: dir, prompt: question}, nil)
	if r.Verdict != engine.Passed {
		w.t.Fatalf("%+v", r)
	}
	return r.Session
}

func TestWhatEachProgramLeftGoesWhenItsTimeHasPassed(t *testing.T) {
	testutil.OnTheRealClock(t, "the programs write the time of their own clock into the names of their files, and the host compares it with its own", testutil.Alone)
	for program := range adapters {
		t.Run(program, func(t *testing.T) {
			home := leaving(t)
			agents := strings.ReplaceAll(coder+adviser+strings.ReplaceAll(coder, "coder", "judge"), `"claude"`, `"`+program+`"`)
			m := alone(t, agentWork("workflows/small.toml", strings.Replace(works, "pass = \"last\"", "gates = [\"judged\"]\npass = \"last\"", 1),
				"workflows/wish.toml", wishes, "workflows/rules.toml", "[gates.judged]\nreview = \"do\"\nagents = [\"judge\"]\n"+wishRules,
				"skills/advise.md", "Help them.\n", agentsFile, agents, "scripts/split", "#!/bin/sh\n"))
			m.edit(configFile, "[machine]", roster+"[machine]")
			m.put(nil)
			m.serve()
			m.raise("sto_left")
			m.wishes("sto_talk", cy, "A bell")
			must(t, m.Book.Say("sto_talk", "answer It could ring.", cy))
			m.answered("sto_talk", 2)
			m.until("the story ends", func() bool { return m.ended("sto_left") })
			m.until("its worktree is gone", func() bool { return !exists(m.runtime("work", "sto_left")) })
			for _, name := range []string{"coder", "adviser", "judge"} {
				m.until("the questions to "+name+" have ended", func() bool {
					defer m.onlyAsker(name)()
					return m.keptOf(name).State == cloud.Working
				})
			}
			m.stop()
			c, err := m.Config(t.Context())
			must(t, err)
			judge, err := m.agent(t.Context(), "", "judge")
			must(t, err)
			_, err = m.question(t.Context(), "judge", judge, c, false)
			must(t, err)
			ids, kinds := sessionsOf(t, home)
			for _, kind := range []string{"step", "gate", "talk", "question"} {
				if !slices.Contains(kinds, kind) {
					t.Errorf("no %s was started: %v", kind, kinds)
				}
			}
			before := filesOf(t, home)
			first := slices.MinFunc(m.recordsLeft(), func(a, b *left) int { return a.Began.Compare(b.Began) })
			if said := m.dropsLeftAt(first.Began.Add(week - 10*time.Minute)); len(said) != 0 || !maps.Equal(before, filesOf(t, home)) {
				t.Errorf("before the time something is removed: %q", said)
			}
			for _, id := range ids {
				if len(namedIn(before, id)) < 4 {
					t.Errorf("%s left only %v", id, namedIn(before, id))
				}
			}
			if said := m.dropsLeft(week); len(said) != 0 {
				t.Errorf("%q", said)
			}
			if after := filesOf(t, home); len(after) != 0 {
				t.Errorf("after the time there is still %v", slices.Sorted(maps.Keys(after)))
			}
			if logs, _ := filepath.Glob(m.runtime("sessions", "*", agyLog)); len(logs) != 0 {
				t.Errorf("after the time there is still %v", logs)
			}
			if left := m.recordsLeft(); len(left) != 0 {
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
	virtually(t, func(t *testing.T) {
		home := leaving(t)
		w := newSmall(t)
		w.edit(configFile, "[machine]\n", "[machine]\nsessions_kept = \"2d\"\n")
		w.put(nil)
		id := w.asksIn("claude", w.Root)
		for _, c := range []struct {
			after time.Duration
			stays bool
		}{{47 * time.Hour, true}, {48 * time.Hour, false}} {
			if said := w.dropsLeft(c.after); len(said) != 0 || (len(namedIn(filesOf(t, home), id)) != 0) != c.stays {
				t.Errorf("after %s there is %v: %q", c.after, namedIn(filesOf(t, home), id), said)
			}
		}
	})
}

func TestWhatARunLeftInAHomeThatAPersonHasSetGoes(t *testing.T) {
	for program, c := range map[string]struct{ variable, theirs string }{
		"claude": {"CLAUDE_CONFIG_DIR", "file-history/theirs/a"},
		"grok":   {"GROK_HOME", "agent-host/sessions/theirs/meta.json"},
	} {
		t.Run(program, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				home, set := leaving(t), t.TempDir()
				t.Setenv(c.variable, set)
				write(t, filepath.Join(set, c.theirs), "x")
				w := newSmall(t)
				w.apply()
				id := w.asksIn(program, w.Root)
				if there, usual := namedIn(filesOf(t, set), id), namedIn(filesOf(t, home), id); len(there) < 4 || len(usual) != 0 {
					t.Fatalf("it left %v in the home that is set, and %v in the usual one", there, usual)
				}
				if said := w.dropsLeft(week); len(said) != 0 {
					t.Errorf("%q", said)
				}
				if after := filesOf(t, set); !maps.Equal(after, map[string]string{c.theirs: "x"}) {
					t.Errorf("after the time there is %v", after)
				}
			})
		})
	}
}

func TestATraceOfGrokGoesWhenTheTimeOfItsLogIsASecondBehind(t *testing.T) {
	virtually(t, func(t *testing.T) {
		home := leaving(t)
		w := newSmall(t)
		w.apply()
		w.asksIn("grok", w.Root)
		logs, err := filepath.Glob(filepath.Join(home, ".grok/agent-host/daemon-logs/*.log"))
		must(t, err)
		traces, err := filepath.Glob(filepath.Join(home, ".grok/memtrace/*.jsonl"))
		must(t, err)
		if len(logs) != 1 || len(traces) != 1 {
			t.Fatalf("it left the logs %v and the traces %v", logs, traces)
		}
		info, err := os.Stat(logs[0])
		must(t, err)
		_, pid, _ := strings.Cut(filepath.Base(traces[0]), "-")
		trace := func(after int64) string {
			return fmt.Sprintf(".grok/memtrace/%d-%s", info.ModTime().Unix()+after, pid)
		}
		must(t, os.Rename(traces[0], filepath.Join(home, trace(1))))
		write(t, filepath.Join(home, trace(2)), "later")
		if said := w.dropsLeft(week); len(said) != 0 {
			t.Errorf("%q", said)
		}
		if after := filesOf(t, home); !maps.Equal(after, map[string]string{trace(2): "later"}) {
			t.Errorf("after the time there is %v", after)
		}
	})
}

func TestWhatACutOffRunLeftGoesAfterTheNextStart(t *testing.T) {
	for _, program := range []string{"claude", "agy"} {
		t.Run(program, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				home := leaving(t)
				m := alone(t, agentWork(agentsFile, strings.Replace(coder, `"claude"`, `"`+program+`"`, 1)))
				id := "sto_cutoff" + program
				goOn := m.paused(id)
				m.serve()
				m.raise(id)
				first := ""
				m.until("the step has left something", func() bool {
					ids, kinds := sessionsOf(t, home)
					if at := slices.Index(kinds, "step"); at >= 0 {
						first = ids[at]
					}
					return first != "" && slices.ContainsFunc(m.recordsLeft(), func(l *left) bool { return l.Session == first })
				})
				m.stop()
				if len(namedIn(filesOf(t, home), first)) < 4 {
					t.Fatalf("it left %v", filesOf(t, home))
				}
				m.agesLeft()
				goOn()
				m.serve()
				m.until("what it left goes", func() bool { return len(namedIn(filesOf(t, home), first)) == 0 })
				m.until("the story ends", func() bool { return m.ended(id) })
			})
		})
	}
}

func TestWhatASessionThatWasAskedOnceMoreLeftGoes(t *testing.T) {
	virtually(t, func(t *testing.T) {
		home := leaving(t)
		w := newSmall(t)
		w.apply()
		item := "left_" + newUUID()
		goOn := w.paused("again-" + item)
		s := session{id: newUUID(), item: item, dir: w.Root, prompt: "behave silent\nagain passed it is done\n- item: " + item + "\n- step: s\n- files that may be written: **\n"}
		ended := make(chan engine.Report, 1)
		go func() {
			ended <- w.answerOf(t.Context(), Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, s, nil)
		}()
		testutil.Until(t, 20*time.Millisecond, "the session is asked", func() bool {
			return strings.Contains(read(t, os.Getenv("STAGE"), "notes"), "again claude "+item+" ")
		}, func() string { return "" })
		before := filesOf(t, home)
		if said := w.dropsLeft(week); len(said) != 0 || len(namedIn(before, s.id)) < 4 || !maps.Equal(before, filesOf(t, home)) {
			t.Errorf("while it is asked something is removed: %q", said)
		}
		goOn()
		if r := <-ended; r.Verdict != engine.Passed || r.Session != s.id {
			t.Fatalf("%+v", r)
		}
		if said := w.dropsLeft(week); len(said) != 0 || len(filesOf(t, home)) != 0 || len(w.recordsLeft()) != 0 {
			t.Errorf("after the time there is still %v: %q", slices.Sorted(maps.Keys(filesOf(t, home))), said)
		}
	})
}

func TestOnlyWhatARunOfSatelleLeftIsRemoved(t *testing.T) {
	const old, theirs = "0ld0ld00-0000-4000-8000-000000000001", "7he1r500-0000-4000-8000-000000000002"
	for program := range adapters {
		t.Run(program, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				home := leaving(t)
				w := newSmall(t)
				w.apply()
				tree := w.runtime("work", "sto_1", "child")
				must(t, os.MkdirAll(tree, 0o700))
				mixed := fmt.Sprintf("{\"session_id\":%q,\"prompt\":\"one\"}\nno JSON\n{\"session_id\":%q}\n", old, theirs)
				kept := map[string]string{".claude/.credentials.json": "{}", ".claude.json": `{"projects":{}}`, ".claude/settings.json": "{}",
					".grok/auth.json": "{}", ".grok/config.toml": "a = 1\n", ".grok/trusted_folders.toml": "[folders]\n", agy.trust.file: "{}",
					".gemini/antigravity-cli/implicit/x.pb": "x", ".grok/memtrace/100-7.jsonl": "x",
					".grok/agent-host/daemon-logs/daemon-7-b.log": "[hostStorage] seeded host-native storage for session " + theirs + " (0 piece(s) copied)\n",
					".claude/sessions/7.json":                     `{"sessionId":"` + theirs + `"}`, ".claude/sessions/7.a.key": "x"}
				for _, dir := range []string{w.Root, tree} {
					kept[".grok/sessions/"+url.PathEscape(dir)+"/prompt_history.jsonl"] = mixed
					kept[".grok/agent-host/projects/"+strings.Trim(grokNames.ReplaceAllString(dir, "-"), "-")+"/agent-tools/a.txt"] = "x"
					for _, id := range []string{old, theirs} {
						kept[".claude/projects/"+claudeNames.ReplaceAllString(dir, "-")+"/"+id+".jsonl"] = "x"
					}
				}
				for _, id := range []string{old, theirs} {
					for _, path := range []string{".claude/file-history/ID/a", ".claude/session-env/ID/a.sh", ".grok/agent-host/sessions/ID/meta.json", ".grok/agent-host/session-leases/ID.lock",
						".gemini/antigravity-cli/conversations/ID.db", ".gemini/antigravity-cli/brain/ID/a"} {
						kept[strings.Replace(path, "ID", id, 1)] = "x"
					}
				}
				for path, text := range kept {
					write(t, filepath.Join(home, path), text)
				}
				for _, dir := range []string{w.Root, tree} {
					id := w.asksIn(program, dir)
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
						write(t, filepath.Join(home, ".grok/agent-host/daemon-logs/daemon-8-"+id+".log"), shared)
						trace := ".grok/memtrace/100-" + strings.Split(log, "-")[1] + ".jsonl"
						kept[trace] = "earlier"
						write(t, filepath.Join(home, trace), "earlier")
					}
				}
				unsaid := &left{Program: "agy", Home: filepath.Join(home, ".gemini/antigravity-cli"), Dir: tree, Began: time.Now(), path: w.leftFile(newUUID())}
				must(t, unsaid.write())
				must(t, os.RemoveAll(w.runtime("work", "sto_1")))
				if said := w.dropsLeft(week); len(said) != 0 {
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
		})
	}
}

func TestAPromptWrittenWhileAHistoryIsClearedStays(t *testing.T) {
	t.Parallel()
	of := func(id string) string { return fmt.Sprintf("{\"session_id\":%q}\n", id) }
	for name, c := range map[string]struct{ before, begun string }{
		"beside others":   {of("theirs"), ""},
		"alone":           {"", ""},
		"in half a write": {of("theirs"), `{"session`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "prompt_history.jsonl")
			write(t, path, c.before+of("ours")+c.begun)
			open, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			must(t, err)
			defer open.Close()
			rest, err := dropLines(path, map[string]bool{"ours": true})
			must(t, err)
			_, err = open.WriteString(strings.TrimPrefix(of("late"), c.begun))
			must(t, err)
			must(t, rest())
			if got, want := read(t, filepath.Dir(path), filepath.Base(path)), c.before+of("late"); got != want {
				t.Errorf("the history is %q and not %q", got, want)
			}
		})
	}
}

func TestTheFilesOfASessionThatRunsStayAlsoUnderANewProgram(t *testing.T) {
	virtually(t, func(t *testing.T) {
		home := leaving(t)
		m := alone(t, agentWork())
		const id = "sto_stays"
		goOn := m.paused(id)
		m.serveNext(takes)
		m.raise(id)
		m.atWork(id)
		ids, kinds := sessionsOf(t, home)
		runs := ids[slices.Index(kinds, "step")]
		before := len(namedIn(filesOf(t, home), runs))
		stays := func(when string) {
			t.Helper()
			if said := m.dropsLeft(week); len(said) != 0 || before < 4 || len(namedIn(filesOf(t, home), runs)) != before {
				t.Errorf("%s something of the running session is removed: %q", when, said)
			}
		}
		stays("before the change")
		m.handsOver()
		m.serveNext(takes)
		m.until("the session is taken over", func() bool { return !exists(m.runtime(handedFile)) })
		stays("after the change")
		goOn()
		m.once(id)
		m.stop()
		if said := m.dropsLeft(week); len(said) != 0 || len(namedIn(filesOf(t, home), runs)) != 0 {
			t.Errorf("after its end it left %v: %q", namedIn(filesOf(t, home), runs), said)
		}
	})
}

func TestWhatCannotBeRemovedIsToldOnceAndStopsNoWork(t *testing.T) {
	virtually(t, func(t *testing.T) {
		home := leaving(t)
		m := alone(t, agentWork())
		id, other := m.asksIn("claude", m.Root), m.asksIn("claude", m.Root)
		locked := filepath.Join(home, ".claude", "file-history")
		theirs := filepath.Join(locked, other)
		must(t, os.RemoveAll(theirs))
		must(t, os.Chmod(locked, 0o555))
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		m.agesLeft()
		told := "what session " + id + " of claude left stays: "
		for _, item := range []string{"sto_one", "sto_two"} {
			m.serve()
			m.says(told)
			m.raise(item)
			m.until("the story ends", func() bool { return m.ended(item) })
			m.stop()
			if said := m.dropsLeft(0); len(said) != 0 {
				t.Errorf("it is told again: %q", said)
			}
		}
		if said := m.said.String(); strings.Count(said, told) != 1 || !strings.Contains(said, "permission denied") {
			t.Errorf("the log says\n%s", said)
		}
		if left := namedIn(filesOf(t, home), other); len(left) != 0 {
			t.Errorf("of the other session there is still %v", left)
		}
		must(t, os.Chmod(locked, 0o755))
		if said := m.dropsLeft(0); len(said) != 0 || len(namedIn(filesOf(t, home), id)) != 0 || exists(m.leftFile(id)) {
			t.Errorf("it stays when it can be removed: %q", said)
		}
	})
}
