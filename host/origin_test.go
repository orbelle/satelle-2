package host

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (w *trial) attempts(id, gate string, do func(dir string)) (engine.Action, engine.Report) {
	w.t.Helper()
	w.recorded(id)
	a := w.begin(id, w.me())
	for !a.Works() {
		a = w.begin(id, w.me())
	}
	if gate != "" {
		a.Gate = gate
	}
	r := w.runner(func(context.Context, engine.Action) (engine.Report, error) {
		do(w.workDir(id))
		return engine.Report{Verdict: engine.Passed, Reason: "done"}, nil
	}).Run(w.t.Context(), a)
	must(w.t, w.Book.Lapse(id, w.me(), "tried", satelle))
	return a, r
}

func commitsIn(t *testing.T, dir, name string) string {
	t.Helper()
	write(t, filepath.Join(dir, name), "x\n")
	git(t, dir, "add", "--all")
	git(t, dir, "commit", "--quiet", "-m", name)
	return git(t, dir, "rev-parse", "HEAD")
}

func (w *trial) foreign() (bare, commit string) {
	w.t.Helper()
	bare = bareOf(w.t, w.child, filepath.Join(w.t.TempDir(), "other.git"))
	return bare, lands(w.t, bare, "main", "foreign")
}

func (w *trial) logged() (said func() string) {
	var mu sync.Mutex
	var all []string
	w.tell = func(s string) {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, s)
	}
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(all, "\n")
	}
}

func TestARunThatChangesWhereItsRepositoryFetchesFromDoesNotPass(t *testing.T) {
	t.Parallel()
	const secret, query = "pw-4711", "key-4712"
	other := "https://ann:" + secret + "@host.example/other.git?token=" + query
	for name, c := range map[string]struct {
		change func(t *testing.T, w *trial, dir string)
		says   func(w *trial, bare string) []string
	}{
		"the address of origin": {func(t *testing.T, _ *trial, dir string) { git(t, dir, "remote", "set-url", "origin", other) },
			func(_ *trial, bare string) []string {
				return []string{"remote.origin.url in ", " was " + bare + " and became https://host.example/other.git"}
			}},
		"a line of insteadOf": {func(t *testing.T, w *trial, dir string) {
			git(t, dir, "config", "url."+other+".insteadOf", git(t, w.child, "config", "remote.origin.url"))
		},
			func(_ *trial, bare string) []string {
				return []string{"url.https://host.example/other.git.insteadOf in ", " was not set and became " + bare}
			}},
		"an address for pushes": {func(t *testing.T, _ *trial, dir string) {
			git(t, dir, "remote", "set-url", "--push", "origin", other)
		},
			func(*trial, string) []string {
				return []string{"remote.origin.pushurl in ", " was not set and became https://host.example/other.git"}
			}},
		"the remote of the branch": {func(t *testing.T, _ *trial, dir string) { git(t, dir, "config", "branch.main.remote", "elsewhere") },
			func(*trial, string) []string {
				return []string{"branch.main.remote in ", " was origin and became elsewhere"}
			}},
		"a line in a file that is included": {func(t *testing.T, w *trial, _ string) {
			git(t, w.child, "config", "--file", filepath.Join(w.child, ".git", "more"), "url."+other+".pushInsteadOf", "https://")
		},
			func(w *trial, _ string) []string {
				return []string{"pushInsteadOf in " + filepath.Join(w.child, ".git", "more") + " was not set and became https://"}
			}},
		"a setting that holds a secret before and after": {func(t *testing.T, w *trial, dir string) {
			git(t, dir, "config", "remote.spare.url", strings.Replace(other, secret, "pw-other", 1))
		},
			func(*trial, string) []string {
				return []string{"remote.spare.url in ", "differs in a part that is not shown"}
			}},
		"no config at all": {func(t *testing.T, w *trial, _ string) { must(t, os.Remove(filepath.Join(w.child, ".git", "config"))) },
			func(_ *trial, bare string) []string {
				return []string{"remote.origin.url in ", " was " + bare + " and became not set"}
			}},
	} {
		for _, gate := range []string{"", "review"} {
			t.Run(name+" at gate "+gate, func(t *testing.T) {
				t.Parallel()
				w := newStepped(t, manySteps)
				bare := w.upstream("origin", "main")
				git(t, w.child, "config", "include.path", "more")
				git(t, w.child, "config", "remote.spare.url", other)
				config := filepath.Join(w.child, ".git", "config")
				p := w.story("sto_1", "child")
				w.recorded("sto_1")
				log := w.logged()
				before, made := git(t, w.child, "config", "--list", "--local"), ""
				a, r := w.attempts("sto_1", gate, func(dir string) {
					if gate == "" {
						made = commitsIn(t, dir, "made")
					}
					git(t, dir, "config", "branch.own.remote", "origin")
					w.looksAtOrigins(t.Context(), func(do func()) { do() })
					c.change(t, w, dir)
				})
				want := engine.Failed
				if gate != "" {
					want = engine.Cannot
				}
				if r.Verdict != want || r.Lost != "" {
					t.Errorf("it ended %+v", r)
				}
				for _, text := range append(c.says(w, bare), "only sto_1 ran") {
					if !strings.Contains(r.Reason, text) {
						t.Errorf("the reason does not hold %q: %s", text, r.Reason)
					}
				}
				now, err := w.Status(t.Context())
				must(t, err)
				status, err := json.Marshal(now)
				must(t, err)
				for _, hidden := range []string{secret, query, "pw-other"} {
					if strings.Contains(r.Reason+log()+string(status), hidden) {
						t.Errorf("%s is shown: %s\n%s", hidden, r.Reason, log())
					}
				}
				if after := git(t, w.child, "config", "--list", "--local"); len(after) < len(before) || !strings.Contains(after, "branch.own.remote=origin") ||
					git(t, w.child, "config", "remote.origin.url") != bare || git(t, w.child, "config", "remote.spare.url") != other || git(t, w.child, "config", "branch.main.remote") != "origin" || strings.Contains(strings.ToLower(after), "insteadof") || exists(config+".lock") {
					t.Errorf("it was\n%s\nand is\n%s", before, after)
				}
				if gate != "" {
					return
				}
				kept := stoppedRef("sto_1", a.Step, "", made)
				if git(t, w.child, "rev-parse", kept) != made || !strings.Contains(r.Reason, kept) || p.commit(t.Context(), "HEAD") == made || exists(filepath.Join(p.dir, "made")) {
					t.Errorf("%s is not kept as %s, or its story goes on from it: %s", made, kept, r.Reason)
				}
			})
		}
	}
}

func TestARefFromAnotherAddressIsNamedAlsoWhenTheAddressIsAsBefore(t *testing.T) {
	t.Parallel()
	for name, fetch := range map[string]func(t *testing.T, w *trial, dir, other string){
		"an insteadOf line that was taken out again": func(t *testing.T, w *trial, dir, other string) {
			key := "url." + other + ".insteadOf"
			git(t, dir, "config", key, git(t, w.child, "config", "remote.origin.url"))
			git(t, dir, "fetch", "--quiet", "origin")
			git(t, dir, "config", "--unset", key)
		},
		"a fetch that names the address": func(t *testing.T, _ *trial, dir, other string) {
			git(t, dir, "fetch", "--quiet", other, "+refs/heads/main:refs/remotes/origin/main")
		},
	} {
		for _, packed := range []bool{false, true} {
			t.Run(fmt.Sprint(name, ", packed ", packed), func(t *testing.T) {
				t.Parallel()
				w := newStepped(t, manySteps)
				bare := w.upstream("origin", "main")
				git(t, w.child, "fetch", "--quiet", "origin")
				right := git(t, bare, "rev-parse", "main")
				other, wrong := w.foreign()
				w.story("sto_1", "child")
				_, r := w.attempts("sto_1", "", func(dir string) {
					fetch(t, w, dir, other)
					if got := git(t, dir, "rev-parse", "refs/remotes/origin/main"); got != wrong {
						t.Errorf("the ref is at %s and not at %s", got, wrong)
					}
					if packed {
						git(t, dir, "pack-refs", "--all")
					}
				})
				if want := "refs/remotes/origin/main was at " + right + " and became " + wrong; r.Verdict != engine.Failed || !strings.Contains(r.Reason, want) {
					t.Errorf("it does not fail with %q: %+v", want, r)
				}
				if got := git(t, w.child, "rev-parse", "refs/remotes/origin/main"); got != right {
					t.Errorf("the ref is left at %s", got)
				}
				if left := w.refsOf("right"); left != "" {
					t.Errorf("these refs are left: %s", left)
				}
			})
		}
	}
}

func TestAForeignCommitUnderTheNameOfASharedBranchIsNamed(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	w.upstream("origin", "main")
	other, wrong := w.foreign()
	w.story("sto_9", "child")
	w.recorded("sto_9")
	w.story("sto_1", "child")
	ref := "refs/remotes/origin/" + strings.TrimPrefix(shared("sto_9", wrong), "refs/heads/")
	_, r := w.attempts("sto_1", "", func(dir string) {
		git(t, dir, "fetch", "--quiet", other, "+refs/heads/main:"+ref)
	})
	if want := ref + " was at no commit and became " + wrong; r.Verdict != engine.Failed || !strings.Contains(r.Reason, want) {
		t.Errorf("it does not fail with %q: %+v", want, r)
	}
	if got := git(t, w.child, "for-each-ref", ref); got != "" {
		t.Errorf("the ref is left: %s", got)
	}
}

func TestTheConfigIsReadAsGitReadsIt(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "config")
	for _, text := range []string{
		"[core]\n\tbare = false\n[remote \"origin\"]\n\turl = a b  \n\tfetch = +x:y ; why\n",
		"[core][url \"b\"] insteadOf = a\n",
		"[a] x = \"[url\" \\\n[b]\n",
		"[a] x = one\\\n[url \"b\"]\n\tinsteadOf = a\n",
		"# \\\n[URL \"B\\\"c\\d\"]\r\n\tINSTEADOF = \" a#b \" # c\r\n",
		"\ufeff[include]\n\tpath = \"x\\ty\"\n\tpath\n\tpath = z",
		"[Branch.Main]\n\tremote = x\n\tremote = y\n",
		"[a]\n\tx = \"open\n",
		"[a]\n\tx = \\q\n",
		"[a\n",
		"[]\n",
		"[a] x y\n",
		"",
	} {
		write(t, file, text)
		out, fault := exec.Command("git", "config", "--file", file, "--no-includes", "--list", "-z").Output()
		want := map[string][]string{}
		for _, one := range names(string(out)) {
			key, value, _ := strings.Cut(one, "\n")
			want[key] = append(want[key], value)
		}
		got, err := settingsIn(text)
		if (err != nil) != (fault != nil) || err == nil && !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("%q is read as %q, %v, and git reads %q, %v", text, got, err, want, fault)
		}
	}
}

func TestAChangeThatTheRunPutBackItselfIsNamed(t *testing.T) {
	t.Parallel()
	key := "url.https://host.example/other.git.insteadOf"
	m := alone(t, map[string]string{"scripts/small": "#!/bin/sh\nset -e\ngit config " + key + " here\nn=0\nwhile git config " + key + " && test $n -lt 300; do n=$((n + 1)); sleep 0.1; done\ngit config --unset-all " + key + " || true\n"})
	w := m.trial
	w.upstream("origin", "main")
	m.serve()
	m.raise("sto_1")
	m.until("the step has ended", func() bool { return len(m.finished("sto_1", "first")) != 0 })
	if got := m.finished("sto_1", "first")[0]; got.Verdict != engine.Failed || !strings.Contains(got.Reason, key+" in ") {
		t.Errorf("it ended %+v", got)
	}
}

func TestNothingBeginsInARepositoryUntilItsAddressIsRightAgain(t *testing.T) {
	t.Parallel()
	const common = "common=$(git rev-parse --path-format=absolute --git-common-dir)\n"
	for name, c := range map[string]struct {
		in, free   string
		ref        bool
		heldByLock string
	}{
		"an address":                           {"child", "factory", false, "config.lock"},
		"a ref":                                {"child", "factory", true, "refs/remotes/origin/main.lock"},
		"an address of the factory's own code": {"factory", "", false, "config.lock"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := alone(t, nil)
			w := m.trial
			other, foreign := w.foreign()
			at := w.child
			if c.in == "factory" {
				at = w.Root
			}
			bare := bareOf(t, at, filepath.Join(t.TempDir(), "right.git"))
			git(t, at, "remote", "add", "origin", bare)
			git(t, at, "fetch", "--quiet", "origin")
			does := "printf '[url \"" + other + "\"]\\n\\tinsteadOf = " + bare + "\\n' >> $common/config\n"
			said := "url." + other + ".insteadOf"
			if c.ref {
				does, said = "git update-ref refs/remotes/origin/main "+foreign+"\n", "refs/remotes/origin/main was at "
				does = "git fetch --quiet " + other + " main\n" + does
			}
			m.put(map[string]string{"scripts/small": "#!/bin/sh\nset -e\ntest $SATELLE_ITEM = sto_1 || exit 0\n" + common + does + ": > $common/" + c.heldByLock + "\n"})
			if c.in == "factory" {
				git(t, at, "push", "--quiet", "origin", "main")
			}
			m.serve()
			must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: c.in}, ann))
			m.until("the step that made the change has ended", func() bool { return len(m.finished("sto_1", "first")) != 0 })
			if got := m.finished("sto_1", "first")[0]; got.Verdict == engine.Passed || !strings.Contains(got.Reason, said) {
				t.Errorf("it ended %+v", got)
			}
			must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: c.in}, ann))
			named := func() {
				t.Helper()
				for _, text := range []string{"repository " + c.in + ": the shared repository " + at + " was changed: ", said, "goes on by itself once this is as it was"} {
					m.lacking(text)
				}
				m.until("the machine check has ended, and has failed only for the factory's own code", func() bool {
					now, err := m.Status(t.Context())
					must(t, err)
					if c.in != "factory" {
						return len(now.Unpassed) == 0
					}
					return len(now.Unpassed) == 1 && now.Unpassed[0].State == cloud.CheckFailed
				})
			}
			named()
			m.waits("sto_2", "repository "+c.in)
			if c.free != "" {
				must(t, m.Book.Create("sto_3", engine.Created{Title: "three", Repository: c.free}, ann))
				m.until("the story of another repository ends", func() bool { return m.ended("sto_3") })
			}
			p, err := m.place(t.Context(), "sto_1")
			must(t, err)
			wrongBefore, rightBefore := git(t, other, "for-each-ref"), git(t, bare, "for-each-ref")
			if err := p.publish(t.Context(), git(t, at, "rev-parse", "main")); err == nil || !strings.Contains(err.Error(), said) {
				t.Errorf("a push ends with %v", err)
			}
			if err := p.repository.latest(t.Context(), "origin", "refs/satelle/asked/now"); err == nil || !strings.Contains(err.Error(), said) {
				t.Errorf("a fetch ends with %v", err)
			}
			if git(t, other, "for-each-ref") != wrongBefore || git(t, bare, "for-each-ref") != rightBefore {
				t.Error("something was pushed")
			}
			m.stop()
			m.reopens()
			m.serve()
			named()
			if begun := m.starts("sto_2", "first"); begun != 0 {
				t.Errorf("the other story was begun %d times", begun)
			}
			must(t, os.Remove(filepath.Join(at, ".git", c.heldByLock)))
			m.until("the other story ends", func() bool { return m.ended("sto_2") })
			m.lacksNothing()
			if c.ref {
				if got := git(t, at, "rev-parse", "refs/remotes/origin/main"); got == foreign {
					t.Error("the ref is as the run left it")
				}
			} else if strings.Contains(read(t, at, ".git/config"), "insteadOf") {
				t.Error("the address is as the run left it")
			}
		})
	}
}

func (w *trial) servesDirectly(item, into string) (err error) {
	w.t.Helper()
	file, through, err := w.registered(ofAgent, item)
	must(w.t, err)
	defer ended(file)
	argv := append(through, "cat")
	cmd := exec.CommandContext(w.t.Context(), argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "SATELLE_FACTORY="+w.Root)
	stdin, err := cmd.StdinPipe()
	must(w.t, err)
	must(w.t, cmd.Start())
	defer func() { stdin.Close(); cmd.Wait() }()
	testutil.Until(w.t, fileTick, "serve knows the run of the process", func() bool {
		err = w.fetchesFor(w.t.Context(), into, cmd.Process.Pid, []byte("{}"))
		return err != errNoRun
	}, func() string { return fmt.Sprint(err) })
	return err
}

func TestAStartedMachineFetchesNothingIntoARepositoryThatWasChanged(t *testing.T) {
	g, at := givesTokens(t), t.TempDir()
	var mu sync.Mutex
	asked := 0
	host := g.serves(at, func(string, *http.Request) { mu.Lock(); defer mu.Unlock(); asked++ })
	for name, change := range map[string]func(t *testing.T, w *trial, foreign string){
		"another address": func(t *testing.T, w *trial, _ string) {
			git(t, w.child, "remote", "set-url", "origin", host+"/other.git")
		},
		"an insteadOf line for the folder of the fetch": func(t *testing.T, w *trial, _ string) {
			git(t, w.child, "config", "url."+host+"/other.git.insteadOf", w.runtime(fetchFolder))
		},
		"a ref": func(t *testing.T, w *trial, foreign string) {
			git(t, w.child, "update-ref", "refs/remotes/origin/main", foreign)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTrial(t)
			w.edit(configFile, "path = \"../child\"\n", "path = \"../child\"\nurl = \""+host+"/child.git\"\n")
			git(t, w.Root, "commit", "--quiet", "-am", "Name the address")
			for _, name := range []string{"child.git", "other.git"} {
				must(t, os.RemoveAll(filepath.Join(at, name)))
				bareOf(t, w.child, filepath.Join(at, name))
			}
			foreign := lands(t, filepath.Join(at, "other.git"), "main", "foreign")
			git(t, w.child, "fetch", "--quiet", filepath.Join(at, "other.git"), "main")
			git(t, w.child, "remote", "add", "origin", filepath.Join(at, "child.git"))
			git(t, w.child, "fetch", "--quiet", "origin")
			w.apply()
			w.starts(begun{})
			w.story("sto_1", "child")
			w.answersThem()
			newest := lands(t, filepath.Join(at, "child.git"), "main", "newest")
			config, locks := filepath.Join(w.child, ".git", "config"), []string{"config.lock", "refs/remotes/origin/main.lock"}
			before := read(t, w.child, ".git/config")
			_, r := w.attempts("sto_1", "", func(string) {
				change(t, w, foreign)
				refs := git(t, w.child, "for-each-ref")
				for _, lock := range locks {
					write(t, filepath.Join(w.child, ".git", lock), "")
				}
				log := w.logged()
				w.looksAtOrigins(t.Context(), func(do func()) { do() })
				told := log()
				w.looksAtOrigins(t.Context(), func(do func()) { do() })
				if now := log(); !strings.Contains(told, "the shared repository "+w.child) || now != told {
					t.Errorf("the log says\n%s\nand after the next look\n%s", told, now)
				}
				mu.Lock()
				asked = 0
				mu.Unlock()
				if said, err := w.fetchesAs(ofAgent, "sto_1"); err == nil || !strings.Contains(said, "the shared repository "+w.child+" was changed") {
					t.Errorf("it fetches: %v\n%s", err, said)
				}
				into := filepath.Join(t.TempDir(), "into")
				if err := w.servesDirectly("sto_1", into); err == nil || !strings.Contains(err.Error(), "the shared repository "+w.child+" was changed") || exists(into) {
					t.Errorf("serve fetches for it: %v", err)
				}
				mu.Lock()
				if asked != 0 {
					t.Errorf("the git server was asked %d times", asked)
				}
				mu.Unlock()
				if now := git(t, w.child, "for-each-ref"); now != refs {
					t.Errorf("the refs were\n%s\nand are\n%s", refs, now)
				}
				for _, lock := range locks {
					must(t, os.Remove(filepath.Join(w.child, ".git", lock)))
				}
				write(t, config, before)
				w.looksAtOrigins(t.Context(), func(do func()) { do() })
				if said, err := w.fetchesAs(ofAgent, "sto_1"); err != nil || git(t, w.child, "rev-parse", "refs/remotes/origin/main") != newest {
					t.Errorf("once it is right it does not fetch: %v\n%s", err, said)
				}
			})
			if r.Verdict == engine.Passed || !strings.Contains(r.Reason, "was changed while only sto_1 ran") {
				t.Errorf("it ended %+v", r)
			}
		})
	}
}

func TestWorkBesideTheChangeBeginsAgainAndNamesNobody(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	w.upstream("origin", "main")
	other, wrong := w.foreign()
	before := map[string]string{}
	for _, id := range []string{"sto_1", "sto_2"} {
		p := w.story(id, "child")
		before[id] = p.commit(t.Context(), "HEAD")
	}
	var second engine.Report
	made := ""
	_, first := w.attempts("sto_1", "", func(dir string) {
		_, second = w.attempts("sto_2", "", func(beside string) {
			git(t, dir, "fetch", "--quiet", other, "+refs/heads/main:refs/remotes/origin/main")
			git(t, beside, "merge", "--quiet", "origin/main")
			made = commitsIn(t, beside, "made")
		})
	})
	for id, r := range map[string]engine.Report{"sto_1": first, "sto_2": second} {
		if r.Verdict != engine.Cannot || r.Lost == "" || !r.Barred || !strings.Contains(r.Reason, wrong) || !strings.Contains(r.Reason, "was changed") {
			t.Errorf("%s ended %+v", id, r)
		}
		if about, _, _ := strings.Cut(r.Reason, "; what it committed"); strings.Contains(about, "sto_") {
			t.Errorf("the reason of %s names an item: %s", id, r.Reason)
		}
		if got := git(t, w.workDir(id), "rev-parse", "HEAD"); got != before[id] {
			t.Errorf("%s goes on from %s and not from %s", id, got, before[id])
		}
	}
	if kept := w.refsOf("stopped"); !strings.Contains(kept, "sto_2/") || !strings.HasSuffix(kept, made) {
		t.Errorf("the commit %s is not kept: %q", made, kept)
	}
	if _, r := w.attempts("sto_2", "", func(dir string) { commitsIn(t, dir, "again") }); r.Verdict != engine.Passed {
		t.Errorf("the next try ended %+v", r)
	}
}

func TestAFetchFromTheRightAddressEndsTheRunAsBefore(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before func(t *testing.T, w *trial, bare string)
		does   func(t *testing.T, w *trial, dir, bare string)
	}{
		"git fetch, twice": {nil, func(t *testing.T, w *trial, dir, bare string) {
			for _, name := range []string{"one", "two"} {
				tip := lands(t, bare, "main", name)
				git(t, dir, "fetch", "--quiet", "origin")
				if got := git(t, dir, "rev-parse", "origin/main"); got != tip {
					t.Errorf("it finds %s and not %s", got, tip)
				}
			}
		}},
		"satelle fetch": {nil, func(t *testing.T, w *trial, _, bare string) {
			lands(t, bare, "main", "one")
			if said, err := w.fetchesAs(ofAgent, "sto_1"); err != nil {
				t.Errorf("%v: %s", err, said)
			}
		}},
		"a push of a branch of its own": {nil, func(t *testing.T, _ *trial, dir, _ string) {
			git(t, dir, "config", "user.nickname", "x")
			git(t, dir, "push", "--quiet", "-u", "origin", "HEAD:refs/heads/own")
		}},
		"a push to a push address that is another repository": {func(t *testing.T, w *trial, _ string) {
			other, _ := w.foreign()
			git(t, w.child, "remote", "set-url", "--push", "origin", other)
		}, func(t *testing.T, _ *trial, dir, _ string) {
			commitsIn(t, dir, "made")
			git(t, dir, "push", "--quiet", "origin", "HEAD:refs/heads/own")
		}},
		"a branch that went on at the remote": {nil, func(t *testing.T, _ *trial, dir, bare string) {
			lands(t, bare, "main", "one")
			git(t, dir, "fetch", "--quiet", "origin")
			lands(t, bare, "main", "two")
		}},
		"a shared branch that Satelle pushed and that is gone at the remote": {nil, func(t *testing.T, w *trial, dir, bare string) {
			made := commitsIn(t, dir, "made")
			p, err := w.place(t.Context(), "sto_1")
			must(t, err)
			must(t, p.publish(t.Context(), made))
			git(t, bare, "update-ref", "-d", shared("sto_1", made))
			git(t, dir, "rev-parse", "refs/remotes/origin/"+strings.TrimPrefix(shared("sto_1", made), "refs/heads/"))
		}},
		"a shared branch of another machine that is gone at the remote": {nil, func(t *testing.T, w *trial, dir, bare string) {
			git(t, bare, "branch", "side", "main")
			made := lands(t, bare, "side", "theirs")
			must(t, w.Book.Create("sto_9", engine.Created{Title: "nine", Repository: "child"}, ann))
			must(t, w.Book.Revise("sto_9", engine.Revision{ID: made}, ann))
			git(t, bare, "update-ref", shared("sto_9", made), made)
			git(t, bare, "update-ref", "-d", "refs/heads/side")
			git(t, dir, "fetch", "--quiet", "origin")
			git(t, bare, "update-ref", "-d", shared("sto_9", made))
			git(t, dir, "rev-parse", "refs/remotes/origin/"+strings.TrimPrefix(shared("sto_9", made), "refs/heads/"))
		}},
		"refs that are pruned": {func(t *testing.T, w *trial, bare string) {
			git(t, bare, "branch", "old", "main")
			git(t, w.child, "fetch", "--quiet", "origin")
		}, func(t *testing.T, _ *trial, dir, bare string) {
			git(t, bare, "branch", "-D", "old")
			git(t, dir, "fetch", "--quiet", "--prune", "origin")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			if c.before != nil {
				c.before(t, w, bare)
			}
			w.story("sto_1", "child")
			log := w.logged()
			_, r := w.attempts("sto_1", "", func(dir string) { c.does(t, w, dir, bare) })
			if r.Verdict != engine.Passed || r.Reason != "done" || log() != "" {
				t.Errorf("it ended %+v\n%s", r, log())
			}
		})
	}
}

func TestAFetchWhoseRemoteDoesNotAnswerAfterItIsNotTakenOnTrust(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	bare := w.upstream("origin", "main")
	git(t, w.child, "fetch", "--quiet", "origin")
	p := w.story("sto_1", "child")
	made := ""
	_, r := w.attempts("sto_1", "", func(dir string) {
		lands(t, bare, "main", "one")
		git(t, dir, "fetch", "--quiet", "origin")
		made = commitsIn(t, dir, "made")
		must(t, os.Rename(bare, bare+".away"))
		w.share.mu.Lock()
		defer w.share.mu.Unlock()
		for _, h := range w.share.hands {
			h.since = time.Now().Add(-pushesOn)
		}
	})
	if r.Lost == "" || !r.Barred || !strings.Contains(r.Reason, "it is not known whether what was fetched") || !strings.Contains(r.Reason, "refs/remotes/origin/main") {
		t.Errorf("it ended %+v", r)
	}
	if kept := w.refsOf("stopped"); !strings.HasSuffix(kept, made) || p.commit(t.Context(), "HEAD") == made {
		t.Errorf("the commit %s is not kept, or its story goes on from it: %q", made, kept)
	}
	began := false
	if _, r := w.attempts("sto_1", "", func(string) { began = true }); began || r.Lost == "" {
		t.Errorf("the next run began: %+v", r)
	}
	must(t, os.Rename(bare+".away", bare))
	testutil.Until(t, fileTick, "the next run passes once the remote answers", func() bool {
		_, r = w.attempts("sto_1", "", func(string) {})
		return r.Verdict == engine.Passed
	}, func() string { return r.Reason })
}

func TestAnAddressChangedWhileNothingWorksIsTaken(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	w.upstream("origin", "main")
	w.story("sto_1", "child")
	if _, r := w.attempts("sto_1", "", func(string) {}); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	other, _ := w.foreign()
	git(t, w.child, "remote", "set-url", "origin", other)
	git(t, w.child, "fetch", "--quiet", "origin")
	w.looksAtOrigins(t.Context(), func(do func()) { do() })
	if _, r := w.attempts("sto_1", "", func(string) {}); r.Verdict != engine.Passed {
		t.Errorf("the next run ended %+v", r)
	}
	if got := git(t, w.child, "config", "remote.origin.url"); got != other {
		t.Errorf("the address is %s again", got)
	}
}

func TestAChangeMadeBeforeServeWasKilledIsSeenWhenItStartsAgain(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	bare := w.upstream("origin", "main")
	p := w.story("sto_1", "child")
	w.recorded("sto_1")
	a := w.begin("sto_1", w.me())
	must(t, w.enters(t.Context(), a))
	made := commitsIn(t, p.dir, "made")
	git(t, w.child, "remote", "set-url", "origin", "https://host.example/other.git")
	w.leavesOrigins()
	must(t, w.Close())
	var err error
	w.Factory, err = Open(w.Root)
	must(t, err)
	log := w.logged()
	w.takesOrigins(t.Context())
	if got := git(t, w.child, "config", "remote.origin.url"); got != bare || !strings.Contains(log(), "https://host.example/other.git") {
		t.Errorf("the address is %s, and the log says %s", got, log())
	}
	if kept := w.refsOf("stopped"); !strings.HasSuffix(kept, made) || p.commit(t.Context(), "HEAD") == made {
		t.Errorf("the story goes on from %s: %q", made, kept)
	}
	if len(w.origins.Visitors) != 0 || w.origins.active(w.origins.at(sharedFolder(w.child))) {
		t.Error("the run that is gone is still waited for")
	}
}

func TestARunInWhichNothingChangedAsksNoRemoteMore(t *testing.T) {
	started := countsGit(t)
	for _, format := range []string{"files", "reftable"} {
		t.Run(format, func(t *testing.T) {
			w := newStepped(t, manySteps)
			w.upstream("origin", "main")
			git(t, w.child, "fetch", "--quiet", "origin")
			if format == "reftable" {
				git(t, w.child, "refs", "migrate", "--ref-format=reftable")
			}
			folder := filepath.Join(w.child, ".git")
			for file, next := range map[string]string{"config": "one", "one": "two", "two": "three"} {
				git(t, w.child, "config", "--file", filepath.Join(folder, file), "include.path", next)
			}
			w.story("sto_1", "child")
			w.recorded("sto_1")
			a := w.begin("sto_1", w.me())
			started()
			must(t, w.enters(t.Context(), a))
			for i := range 3 {
				config := read(t, w.child, ".git/config")
				write(t, filepath.Join(folder, "config"), fmt.Sprintf("%s[branch \"own-%d\"]\n\tremote = origin\n", config, i))
				w.looksAtOrigins(t.Context(), func(do func()) { do() })
			}
			r := w.departs(t.Context(), a, a.Revision, engine.Report{Verdict: engine.Passed}, true)
			list := started()
			if r.Verdict != engine.Passed || len(list) > 2 || slices.ContainsFunc(list, func(call string) bool {
				return slices.ContainsFunc([]string{" fetch ", " push ", " ls-remote "}, func(does string) bool { return strings.Contains(call, does) })
			}) {
				t.Errorf("it ended %+v and started\n%s", r, strings.Join(list, "\n"))
			}
			if got := git(t, w.child, "config", "branch.own-2.remote"); got != "origin" {
				t.Errorf("the setting of a branch is %q", got)
			}
		})
	}
}
