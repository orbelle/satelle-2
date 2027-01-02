package host

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const fillsIn = "printf 'protocol=https\\nhost=" + forge + "\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill"

func (w *trial) keepsToken() {
	w.t.Helper()
	done := w.keepsGitToken(nil, false, func(s string) { w.t.Error(s) })
	w.t.Cleanup(done)
	if w.git == nil {
		w.t.Fatal("no token is kept here")
	}
}

func waitsForToken(t *testing.T, limit time.Duration) {
	t.Helper()
	was := tokenWait
	tokenWait = limit
	t.Cleanup(func() { tokenWait = was })
	t.Setenv(tokenWaits, limit.String())
}

func (g *tokens) filled(want string, asked int32) {
	g.t.Helper()
	said, err := g.git("fill", "https", forge, "")
	if err != nil || !strings.Contains(said, "password="+want+"\n") || g.asked.Load() != asked {
		g.t.Errorf("git gets %q, %v, and not %s; the server was asked %d times and not %d", said, err, want, g.asked.Load(), asked)
	}
}

func TestAKeptGitTokenIsUsedWithoutAskingTheServer(t *testing.T) {
	virtually(t, func(t *testing.T) {
		g, at := givesTokens(t), t.TempDir()
		g.lasts.Store(int64(time.Hour))
		w := newTrial(t)
		w.edit("scripts/vet", "set -eu", "set -eu\n"+fillsIn+" > '"+at+"/got'\nexit 0")
		git(t, w.Root, "commit", "--quiet", "-am", "Ask git")
		w.apply()
		w.starts(begun{})
		w.keepsToken()
		w.story("sto_1", "child")
		source, err := w.source()
		must(t, err)
		g.filled(tokenNumber(1), 1)
		got := func(who string) {
			t.Helper()
			if said := read(t, at, "got"); !strings.Contains(said, "password="+tokenNumber(1)+"\n") || g.asked.Load() != 1 {
				t.Errorf("the script of %s gets %q, and the server was asked %d times", who, said, g.asked.Load())
			}
			must(t, os.Remove(filepath.Join(at, "got")))
		}
		for who, gate := range map[string]string{"a step": "", "a gate": "vet"} {
			if r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Gate: gate, Source: source}); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			got(who)
		}
		w.wordPasses("vet")
		got("a word")
		g.filled(tokenNumber(1), 1)
	})
}

type servedAt struct {
	*gitTokens
	t     *testing.T
	asked int
	ends  time.Duration
	fails func(context.Context) error
}

func inBubble(t *testing.T, do func(t *testing.T, s *servedAt)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := &servedAt{t: t, ends: time.Hour}
		s.gitTokens = &gitTokens{life: t.Context(), ask: func(ctx context.Context) (given cloud.GitToken, err error) {
			s.asked++
			n := s.asked
			if s.fails != nil {
				err = s.fails(ctx)
			}
			if err != nil {
				return given, err
			}
			return cloud.GitToken{Token: tokenNumber(int32(n)), Ends: time.Now().Add(s.ends), Host: forge}, nil
		}}
		do(t, s)
	})
}

func (s *servedAt) gives(want string, within time.Duration, asked int) {
	s.t.Helper()
	latest := time.Now().Add(within)
	got, err := s.give(s.t.Context(), forge, time.Now())
	if err != nil || got != want || time.Now().After(latest) || s.asked != asked {
		s.t.Errorf("at %s git gets %q, %v, and not %s by %s; the server was asked %d times and not %d", time.Now(), got, err, want, latest, s.asked, asked)
	}
}

func answersWith(status int, text string) func(context.Context) error {
	return func(context.Context) error { return cloud.Fault{Status: status, Text: text} }
}

func refusesCalls(context.Context) error {
	return fmt.Errorf("satelle-server does not answer: %w", &url.Error{Op: "Post", URL: "https://satelle.example", Err: os.ErrClosed})
}

func saysNothing(ctx context.Context) error {
	<-ctx.Done()
	return fmt.Errorf("satelle-server does not answer: %w", &url.Error{Op: "Post", URL: "https://satelle.example", Err: ctx.Err()})
}

func TestTheFirstCallWithTenMinutesLeftBringsTheTokenForTheCallsAfterIt(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *servedAt) {
		s.gives(tokenNumber(1), 0, 1)
		time.Sleep(50*time.Minute - time.Nanosecond)
		s.gives(tokenNumber(1), 0, 1)
		time.Sleep(time.Nanosecond)
		s.gives(tokenNumber(2), 0, 2)
		s.gives(tokenNumber(2), 0, 2)
	})
}

func TestAGoodTokenIsGivenAtOnceWhileTheServerIsAway(t *testing.T) {
	for name, c := range map[string]struct {
		fails  func(context.Context) error
		within time.Duration
	}{
		"it takes no call":  {refusesCalls, 0},
		"it answers 502":    {answersWith(http.StatusBadGateway, "GitHub gave no token"), 0},
		"it is silent":      {saysNothing, slowServer},
		"it is not started": {answersWith(http.StatusServiceUnavailable, "no"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *servedAt) {
				s.gives(tokenNumber(1), 0, 1)
				s.fails = c.fails
				time.Sleep(55 * time.Minute)
				s.gives(tokenNumber(1), c.within, 2)
				s.gives(tokenNumber(1), 0, 2)
				time.Sleep(4 * time.Minute)
				s.gives(tokenNumber(1), c.within, 3)
				time.Sleep(time.Minute)
				if got, err := s.give(t.Context(), forge, time.Now()); err == nil {
					t.Errorf("after its end git still gets %s", got)
				}
			})
		})
	}
	t.Run("git asks", func(t *testing.T) {
		g, w := givesTokens(t), newTrial(t)
		g.lasts.Store(int64(5 * time.Minute))
		w.keepsToken()
		g.filled(tokenNumber(1), 1)
		g.says(http.StatusBadGateway, "GitHub gave no token")
		g.filled(tokenNumber(1), 2)
		g.ends()
		g.filled(tokenNumber(1), 2)
	})
}

func TestACallWithoutAGoodTokenGoesOnAsSoonAsTheServerGivesOne(t *testing.T) {
	inBubble(t, func(t *testing.T, s *servedAt) {
		back := time.Now().Add(150 * time.Second)
		s.fails = func(ctx context.Context) error {
			if time.Now().Before(back) {
				return refusesCalls(ctx)
			}
			return nil
		}
		first := make(chan error)
		go func() {
			_, err := s.give(t.Context(), forge, time.Now())
			first <- err
		}()
		time.Sleep(time.Minute)
		late := make(chan time.Time)
		go func() {
			if got, err := s.give(t.Context(), forge, time.Now()); err != nil || !strings.HasPrefix(got, servedToken) {
				t.Errorf("a call that began later gets %q, %v", got, err)
			}
			late <- time.Now()
		}()
		if err := <-first; err == nil || !time.Now().Before(back) {
			t.Errorf("the first call ended with %v", err)
		}
		if at := <-late; at.After(back.Add(askAgainAfter)) {
			t.Errorf("the later call goes on at %s, and the server was back at %s", at, back)
		}
	})
	for _, kept := range []bool{true, false} {
		t.Run(fmt.Sprintf("git asks, and serve runs: %v", kept), func(t *testing.T) {
			g, w := givesTokens(t), newTrial(t)
			if kept {
				w.keepsToken()
			}
			g.says(http.StatusBadGateway, "GitHub gave no token")
			go func() {
				for g.asked.Load() == 0 {
					time.Sleep(between)
				}
				g.why.Store(nil)
			}()
			g.filled(servedToken, 2)
		})
	}
}

func TestACallWithoutATokenEndsAfterTwoMinutesWithWhatTheServerSaid(t *testing.T) {
	for name, c := range map[string]struct {
		fails func(context.Context) error
		want  string
	}{
		"it answers 502":   {answersWith(http.StatusBadGateway, "GitHub gave no token"), "GitHub gave no token"},
		"it takes no call": {refusesCalls, "does not answer"},
		"it is silent":     {saysNothing, "does not answer"},
	} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *servedAt) {
				s.fails = c.fails
				end := time.Now().Add(2 * time.Minute)
				_, err := s.give(t.Context(), forge, time.Now())
				if holds(t, err, c.want); !time.Now().Equal(end) {
					t.Errorf("it ended at %s and not at %s", time.Now(), end)
				}
			})
		})
	}
	for want, away := range map[string]func(*tokens){
		"GitHub gave no token": func(g *tokens) { g.says(http.StatusBadGateway, "GitHub gave no token") },
		"does not answer":      func(g *tokens) { g.ends() },
	} {
		t.Run("satelle fetches, and it "+want, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				g, w, at := givesTokens(t), newTrial(t), t.TempDir()
				waitsForToken(t, time.Second)
				w.keepsToken()
				bareOf(t, w.child, filepath.Join(at, "child.git"))
				from := g.serves(at, func(string, *http.Request) {}) + "/child.git"
				away(g)
				err := Repository{Path: w.child, Branch: "main"}.latest(t.Context(), from, "refs/satelle/seen")
				holds(t, err, noToken)
				holds(t, err, want)
			})
		})
	}
}

func TestGitMayWaitForATokenBeforeItsOwnLimitEnds(t *testing.T) {
	givesTokens(t)
	if limit := gitLimit(); limit <= tokenWait || limit <= trying {
		t.Errorf("git is ended after %s, and a token is waited for %s", limit, tokenWait)
	}
	t.Setenv(gitToken, "a-token-of-its-own")
	if limit := gitLimit(); limit != trying {
		t.Errorf("with a token of its own git is ended after %s", limit)
	}
}

func TestARefusalOfTheServerEndsTheCallAfterOneRequest(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound, http.StatusConflict} {
		for _, kept := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d, and a token that is about to end is kept: %v", status, kept), func(t *testing.T) {
				inBubble(t, func(t *testing.T, s *servedAt) {
					asked := 1
					if kept {
						s.gives(tokenNumber(1), 0, 1)
						time.Sleep(55 * time.Minute)
						asked = 2
					}
					s.fails = answersWith(status, "the factory trial is not connected to GitHub")
					began := time.Now()
					_, err := s.give(t.Context(), forge, began)
					if holds(t, err, "the factory trial is not connected to GitHub"); !time.Now().Equal(began) || s.asked != asked {
						t.Errorf("it began at %s and ended at %s, and the server was asked %d times and not %d", began, time.Now(), s.asked, asked)
					}
				})
			})
		}
	}
	t.Run("git asks", func(t *testing.T) {
		g, w := givesTokens(t), newTrial(t)
		w.keepsToken()
		g.says(http.StatusConflict, "the factory trial is not connected to GitHub")
		_, err := g.git("fill", "https", forge, "")
		if holds(t, err, noToken+"satelle-server at "); !strings.Contains(err.Error(), "the factory trial is not connected to GitHub") || g.asked.Load() != 1 {
			t.Errorf("git says %v, and the server was asked %d times", err, g.asked.Load())
		}
	})
}

func TestATokenThatGitReportsAsRefusedIsNotGivenAgain(t *testing.T) {
	virtually(t, func(t *testing.T) {
		g, w, at := givesTokens(t), newTrial(t), t.TempDir()
		g.lasts.Store(int64(time.Hour))
		w.keepsToken()
		bareOf(t, w.child, filepath.Join(at, "child.git"))
		from := g.serves(at, func(string, *http.Request) {}) + "/child.git"
		reads := func(want bool, asked int32) {
			t.Helper()
			if _, err := (tree{dir: g.dir}).git(t.Context(), "ls-remote", from); (err == nil) != want || g.asked.Load() != asked {
				t.Errorf("git ends with %v, and the server was asked %d times and not %d", err, g.asked.Load(), asked)
			}
		}
		reads(true, 1)
		bad := tokenNumber(1)
		g.bad.Store(&bad)
		reads(false, 1)
		reads(true, 2)
		_, err := g.git("reject", "https", g.host, "username="+asToken+"\npassword="+bad+"\n")
		must(t, err)
		reads(true, 2)
	})
}

func TestNoCheckSecretOrPoolCommandGetsTheKeptGitToken(t *testing.T) {
	g, at := givesTokens(t), t.TempDir()
	g.lasts.Store(int64(time.Hour))
	w := newSmall(t)
	w.edit(configFile, "[machine]\n", "[checks.named]\nscript = \"named\"\n[secrets.ONE]\ncommand = \"secret\"\n[pool]\ncommand = \"pool\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]\ncheck = \"machine\"\n")
	names := []string{"named", "secret", "pool", "machine"}
	files := map[string]string{"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"}
	for _, name := range names {
		files["scripts/"+name] = "#!/bin/sh\nenv > '" + at + "/env-" + name + "'\n" + fillsIn + " > '" + at + "/got-" + name + "' 2>&1 || true\necho a-value\n"
	}
	w.put(files)
	w.starts(begun{})
	w.keepsToken()
	g.filled(tokenNumber(1), 1)
	must(t, w.learn(t.Context()))
	c, err := w.Config(t.Context())
	must(t, err)
	if r := w.callsPool(t.Context(), c, poolAsk{Act: "list"}); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	for _, name := range names {
		if said := read(t, at, "got-"+name); said == "" || strings.Contains(said, servedToken) {
			t.Errorf("the script %s gets from git %q", name, said)
		}
		if env := read(t, at, "env-"+name); !strings.Contains(env, "PATH=") || strings.Contains(env, gitAsks) {
			t.Errorf("the script %s may ask serve for the token, or has no environment", name)
		}
	}
	g.filled(tokenNumber(1), 1)
}

func TestTheKeptGitTokenGoesOnUnderTheNewProgram(t *testing.T) {
	testutil.OnTheRealClock(t, "git reads from a server over a real connection", testutil.Alone)
	g, stage := givesTokens(t), t.TempDir()
	g.lasts.Store(int64(time.Hour))
	s := newSite(t, cloudtest.Migrated(t))
	m := s.lone(map[string]string{"scripts/small": "#!/bin/sh\nset -e\ntouch " + stage + "/runs\nwhile test ! -e " + stage + "/open; do sleep 0.05; done\n" + fillsIn + " > " + stage + "/given\n"}, begun{})
	m.remote("")
	m.serveNext(takes)
	m.raise("sto_git")
	m.until("the step runs", func() bool { return exists(filepath.Join(stage, "runs")) })
	g.filled(tokenNumber(1), 1)
	k := gitKept.Load()
	m.handsOver()
	g.ends()
	secrets := []string{servedToken, k.Word}
	record := read(t, m.runtime(), handedFile)
	m.serveNext(takes)
	m.until("the record is taken", func() bool { return !exists(m.runtime(handedFile)) })
	write(t, filepath.Join(stage, "open"), "")
	m.once("sto_git")
	if got := read(t, stage, "given"); !strings.Contains(got, "password="+tokenNumber(1)+"\n") {
		t.Errorf("git of the script gets %q", got)
	}
	for _, e := range m.events0() {
		record += fmt.Sprintf("%+v", e)
	}
	for _, secret := range secrets {
		if strings.Contains(record, secret) || strings.Contains(m.said.String(), secret) {
			t.Errorf("the record of the change, the ledger or the log holds %s", secret)
		}
	}
	m.stop()
	testutil.Until(t, between, "the folder of the socket is gone", func() bool { return !exists(k.Dir) }, nil)
}
