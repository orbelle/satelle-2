package host

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const unknownObject = "Not a valid object name"

func afterGitNames(t *testing.T, commit string, do func() error) {
	t.Helper()
	real, err := exec.LookPath("git")
	must(t, err)
	bin := t.TempDir()
	named, done := filepath.Join(bin, "named"), filepath.Join(bin, "done")
	write(t, filepath.Join(bin, "git"), fmt.Sprintf(`#!/bin/sh
'%s' "$@"
code=$?
case "$*" in
*%s*) if mkdir '%s' 2> /dev/null; then while [ -d '%[3]s' ] && [ ! -e '%[4]s' ]; do sleep 0.01; done; fi ;;
esac
exit $code
`, real, commit, named, done))
	must(t, os.Chmod(filepath.Join(bin, "git"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	var acts sync.WaitGroup
	acts.Go(func() {
		for !exists(named) {
			select {
			case <-t.Context().Done():
				t.Errorf("git was not asked for %s", commit)
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		if err := do(); err != nil {
			t.Errorf("nothing came in between: %v", err)
		}
		if err := os.WriteFile(done, nil, 0o644); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(acts.Wait)
}

func betweenCommits(t *testing.T) (c *trial, held, next string) {
	t.Helper()
	atHome(t)
	w := newTrial(t)
	c = w.clone()
	c.apply()
	must(t, c.setJoined(func(*joined) *joined { return &joined{} }))
	c.starts(begun{})
	held, err := c.source()
	must(t, err)
	must(t, os.RemoveAll(c.runtime("commits")))
	git(t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Next")
	next = git(t, w.Root, "rev-parse", "HEAD")
	if c.tree().commit(t.Context(), next) != "" {
		t.Fatal("the next commit is there before it is fetched")
	}
	return c, held, next
}

func (w *trial) applies(commit string) error {
	var set engine.Set
	w.Book.View(func(applied engine.Applied, _ engine.State) { set = *applied.Sets[applied.Current] })
	set.Source = commit
	_, err := w.Book.Apply(&set, ann)
	return err
}

func TestACommitFetchedOrAppliedDuringARoundOfWatchIsNoFault(t *testing.T) {
	for name, between := range map[string]func(t *testing.T, c *trial, held, next string){
		"fetched": func(t *testing.T, c *trial, held, next string) {
			must(t, c.applies(next))
			afterGitNames(t, next, func() error { return c.hold(t.Context(), next) })
		},
		"applied": func(t *testing.T, c *trial, held, next string) {
			afterGitNames(t, held, func() error { return c.applies(next) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.OnTheRealClock(t, "a git process is held or stopped while it runs", testutil.Alone)

			c, held, next := betweenCommits(t)
			between(t, c, held, next)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			var told []string
			var mu sync.Mutex
			var watching sync.WaitGroup
			watching.Go(func() {
				c.watch(ctx, func(text string) {
					mu.Lock()
					defer mu.Unlock()
					told = append(told, text)
				})
			})
			checked := false
			for !checked && ctx.Err() == nil {
				kept, err := c.checked()
				if err != nil {
					t.Error(err)
					break
				}
				if checked = !kept["coder"].Checked.IsZero(); checked && strings.Contains(kept["coder"].Reason, unknownObject) {
					t.Errorf("AC1: the agent is judged by a commit that is not there: %+v", kept["coder"])
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
			watching.Wait()
			if !checked {
				t.Error("AC1: the agent was not checked")
			}
			if len(told) != 0 {
				t.Errorf("AC3: a fault is told that is none: %q", told)
			}
		})
	}
}

func TestACommitAppliedDuringARoundOfLearnIsNoFault(t *testing.T) {
	testutil.OnTheRealClock(t, "a git process is held or stopped while it runs", testutil.Alone)

	c, held, next := betweenCommits(t)
	afterGitNames(t, held, func() error { return c.applies(next) })
	if err := c.learn(t.Context()); err != nil {
		t.Errorf("AC2: the round used a commit that is not there: %v", err)
	}
	if source, err := c.source(); err != nil || source != next {
		t.Errorf("the next commit was not applied during the round: %s %v", source, err)
	}
	for need, why := range c.able.offer(nil).Lacks {
		if strings.Contains(why, unknownObject) {
			t.Errorf("AC3: %s is judged by a commit that is not there: %s", need, why)
		}
	}
	if kept, err := c.checked(); err != nil || kept["coder"].Checked.IsZero() {
		t.Errorf("AC2: the round did not go on with the commit that is there: %+v %v", kept, err)
	}
}

func TestTheTrialsOfARoundOfLearnAreReadBesideTheCommitOfTheRound(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.allows("first", "")
	source, err := w.source()
	must(t, err)
	c, err := w.configAt(t.Context(), source)
	must(t, err)
	agents, err := w.agentsAt(t.Context(), source)
	must(t, err)
	commit := w.beside(func() {})
	w.tried(commit)
	must(t, w.applies(strings.Repeat("a", 40)))
	w.tell = func(text string) { t.Errorf("AC3: a fault is told that is none: %s", text) }
	var looked []string
	w.learnTrials(t.Context(), c, agents, func(need string, _, _ time.Duration, _ func() error) { looked = append(looked, need) })
	if len(looked) != 1 || looked[0] != commitOf(commit) {
		t.Errorf("AC2: the round looked at %q", looked)
	}
}
