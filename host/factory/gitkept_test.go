package factory_test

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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const fillsIn = "printf 'protocol=https\\nhost=" + hosttest.Forge + "\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill"

func TestAKeptGitTokenIsUsedWithoutAskingTheServer(t *testing.T) {
	g, at := hosttest.GivesTokens(t), t.TempDir()
	g.Lasts.Store(int64(time.Hour))
	w := hosttest.NewTrial(t)
	w.Edit("scripts/vet", "set -eu", "set -eu\n"+fillsIn+" > '"+at+"/got'\nexit 0")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Ask git")
	w.ApplyNow()
	w.Starts(factory.Begun{})
	w.KeepsToken()
	w.Story("sto_1", "child")
	source, err := w.Source()
	hosttest.Must(t, err)
	g.Filled(hosttest.TokenNumber(1), 1)
	got := func(who string) {
		t.Helper()
		if said := hosttest.Read(t, at, "got"); !strings.Contains(said, "password="+hosttest.TokenNumber(1)+"\n") || g.Asked.Load() != 1 {
			t.Errorf("the script of %s gets %q, and the server was asked %d times", who, said, g.Asked.Load())
		}
		hosttest.Must(t, os.Remove(filepath.Join(at, "got")))
	}
	for who, gate := range map[string]string{"a step": "", "a gate": "vet"} {
		if r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Gate: gate, Source: source}); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		got(who)
	}
	w.WordPasses("vet")
	got("a word")
	g.Filled(hosttest.TokenNumber(1), 1)
}

type servedAt struct {
	*factory.GitTokens
	t     *testing.T
	asked int
	ends  time.Duration
	fails func(context.Context) error
}

func inBubble(t *testing.T, do func(t *testing.T, s *servedAt)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := &servedAt{t: t, ends: time.Hour}
		s.GitTokens = &factory.GitTokens{Life: t.Context(), Ask: func(ctx context.Context) (given cloud.GitToken, err error) {
			s.asked++
			n := s.asked
			if s.fails != nil {
				err = s.fails(ctx)
			}
			if err != nil {
				return given, err
			}
			return cloud.GitToken{Token: hosttest.TokenNumber(int32(n)), Ends: time.Now().Add(s.ends), Host: hosttest.Forge}, nil
		}}
		do(t, s)
	})
}

func (s *servedAt) gives(want string, within time.Duration, asked int) {
	s.t.Helper()
	latest := time.Now().Add(within)
	got, err := s.Give(s.t.Context(), hosttest.Forge, time.Now())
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
	testutil.Beside(t)
	inBubble(t, func(t *testing.T, s *servedAt) {
		s.gives(hosttest.TokenNumber(1), 0, 1)
		time.Sleep(50*time.Minute - time.Nanosecond)
		s.gives(hosttest.TokenNumber(1), 0, 1)
		time.Sleep(time.Nanosecond)
		s.gives(hosttest.TokenNumber(2), 0, 2)
		s.gives(hosttest.TokenNumber(2), 0, 2)
	})
}

func TestAGoodTokenIsGivenAtOnceWhileTheServerIsAway(t *testing.T) {
	for name, c := range map[string]struct {
		fails  func(context.Context) error
		within time.Duration
	}{
		"it takes no call":  {refusesCalls, 0},
		"it answers 502":    {answersWith(http.StatusBadGateway, "GitHub gave no token"), 0},
		"it is silent":      {saysNothing, factory.SlowServer},
		"it is not started": {answersWith(http.StatusServiceUnavailable, "no"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *servedAt) {
				s.gives(hosttest.TokenNumber(1), 0, 1)
				s.fails = c.fails
				time.Sleep(55 * time.Minute)
				s.gives(hosttest.TokenNumber(1), c.within, 2)
				s.gives(hosttest.TokenNumber(1), 0, 2)
				time.Sleep(4 * time.Minute)
				s.gives(hosttest.TokenNumber(1), c.within, 3)
				time.Sleep(time.Minute)
				if got, err := s.Give(t.Context(), hosttest.Forge, time.Now()); err == nil {
					t.Errorf("after its end git still gets %s", got)
				}
			})
		})
	}
	t.Run("git asks", func(t *testing.T) {
		g, w := hosttest.GivesTokens(t), hosttest.NewTrial(t)
		g.Lasts.Store(int64(5 * time.Minute))
		w.KeepsToken()
		g.Filled(hosttest.TokenNumber(1), 1)
		g.Says(http.StatusBadGateway, "GitHub gave no token")
		g.Filled(hosttest.TokenNumber(1), 2)
		g.Ends()
		g.Filled(hosttest.TokenNumber(1), 2)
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
			_, err := s.Give(t.Context(), hosttest.Forge, time.Now())
			first <- err
		}()
		time.Sleep(time.Minute)
		late := make(chan time.Time)
		go func() {
			if got, err := s.Give(t.Context(), hosttest.Forge, time.Now()); err != nil || !strings.HasPrefix(got, hosttest.ServedToken) {
				t.Errorf("a call that began later gets %q, %v", got, err)
			}
			late <- time.Now()
		}()
		if err := <-first; err == nil || !time.Now().Before(back) {
			t.Errorf("the first call ended with %v", err)
		}
		if at := <-late; at.After(back.Add(factory.AskAgainAfter)) {
			t.Errorf("the later call goes on at %s, and the server was back at %s", at, back)
		}
	})
	for _, kept := range []bool{true, false} {
		t.Run(fmt.Sprintf("git asks, and serve runs: %v", kept), func(t *testing.T) {
			g, w := hosttest.GivesTokens(t), hosttest.NewTrial(t)
			if kept {
				w.KeepsToken()
			}
			g.Says(http.StatusBadGateway, "GitHub gave no token")
			go func() {
				for g.Asked.Load() == 0 {
					time.Sleep(factory.Between)
				}
				g.Why.Store(nil)
			}()
			g.Filled(hosttest.ServedToken, 2)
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
				_, err := s.Give(t.Context(), hosttest.Forge, time.Now())
				if hosttest.Holds(t, err, c.want); !time.Now().Equal(end) {
					t.Errorf("it ended at %s and not at %s", time.Now(), end)
				}
			})
		})
	}
	for want, away := range map[string]func(*hosttest.Tokens){
		"GitHub gave no token": func(g *hosttest.Tokens) { g.Says(http.StatusBadGateway, "GitHub gave no token") },
		"does not answer":      func(g *hosttest.Tokens) { g.Ends() },
	} {
		t.Run("satelle fetches, and it "+want, func(t *testing.T) {
			g, w, at := hosttest.GivesTokens(t), hosttest.NewTrial(t), t.TempDir()
			hosttest.WaitsForToken(t, time.Second)
			w.KeepsToken()
			hosttest.BareOf(t, w.Child, filepath.Join(at, "child.git"))
			from := g.Serves(at, func(string, *http.Request) {}) + "/child.git"
			away(g)
			err := factory.Repository{Path: w.Child, Branch: "main"}.Latest(t.Context(), from, "refs/satelle/seen")
			hosttest.Holds(t, err, factory.NoToken)
			hosttest.Holds(t, err, want)
		})
	}
}

func TestGitMayWaitForATokenBeforeItsOwnLimitEnds(t *testing.T) {
	hosttest.GivesTokens(t)
	if limit := factory.GitLimit(); limit <= factory.TokenWait || limit <= factory.Trying {
		t.Errorf("git is ended after %s, and a token is waited for %s", limit, factory.TokenWait)
	}
	t.Setenv(factory.GitToken, "a-token-of-its-own")
	if limit := factory.GitLimit(); limit != factory.Trying {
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
						s.gives(hosttest.TokenNumber(1), 0, 1)
						time.Sleep(55 * time.Minute)
						asked = 2
					}
					s.fails = answersWith(status, "the factory trial is not connected to GitHub")
					began := time.Now()
					_, err := s.Give(t.Context(), hosttest.Forge, began)
					if hosttest.Holds(t, err, "the factory trial is not connected to GitHub"); !time.Now().Equal(began) || s.asked != asked {
						t.Errorf("it began at %s and ended at %s, and the server was asked %d times and not %d", began, time.Now(), s.asked, asked)
					}
				})
			})
		}
	}
	t.Run("git asks", func(t *testing.T) {
		g, w := hosttest.GivesTokens(t), hosttest.NewTrial(t)
		w.KeepsToken()
		g.Says(http.StatusConflict, "the factory trial is not connected to GitHub")
		_, err := g.Git("fill", "https", hosttest.Forge, "")
		if hosttest.Holds(t, err, factory.NoToken+"satelle-server at "); !strings.Contains(err.Error(), "the factory trial is not connected to GitHub") || g.Asked.Load() != 1 {
			t.Errorf("git says %v, and the server was asked %d times", err, g.Asked.Load())
		}
	})
}

func TestATokenThatGitReportsAsRefusedIsNotGivenAgain(t *testing.T) {
	g, w, at := hosttest.GivesTokens(t), hosttest.NewTrial(t), t.TempDir()
	g.Lasts.Store(int64(time.Hour))
	w.KeepsToken()
	hosttest.BareOf(t, w.Child, filepath.Join(at, "child.git"))
	from := g.Serves(at, func(string, *http.Request) {}) + "/child.git"
	reads := func(want bool, asked int32) {
		t.Helper()
		if _, err := (factory.Tree{Dir: g.Dir}).Git(t.Context(), "ls-remote", from); (err == nil) != want || g.Asked.Load() != asked {
			t.Errorf("git ends with %v, and the server was asked %d times and not %d", err, g.Asked.Load(), asked)
		}
	}
	reads(true, 1)
	bad := hosttest.TokenNumber(1)
	g.Bad.Store(&bad)
	reads(false, 1)
	reads(true, 2)
	_, err := g.Git("reject", "https", g.Host, "username="+factory.AsToken+"\npassword="+bad+"\n")
	hosttest.Must(t, err)
	reads(true, 2)
}

func TestNoCheckSecretOrPoolCommandGetsTheKeptGitToken(t *testing.T) {
	g, at := hosttest.GivesTokens(t), t.TempDir()
	g.Lasts.Store(int64(time.Hour))
	w := hosttest.NewSmall(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[checks.named]\nscript = \"named\"\n[secrets.ONE]\ncommand = \"secret\"\n[pool]\ncommand = \"pool\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]\ncheck = \"machine\"\n")
	names := []string{"named", "secret", "pool", "machine"}
	files := map[string]string{"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"}
	for _, name := range names {
		files["scripts/"+name] = "#!/bin/sh\nenv > '" + at + "/env-" + name + "'\n" + fillsIn + " > '" + at + "/got-" + name + "' 2>&1 || true\necho a-value\n"
	}
	w.Put(files)
	w.Starts(factory.Begun{})
	w.KeepsToken()
	g.Filled(hosttest.TokenNumber(1), 1)
	hosttest.Must(t, w.Learn(t.Context()))
	c, err := w.Config(t.Context())
	hosttest.Must(t, err)
	if r := w.CallsPool(t.Context(), c, factory.PoolAsk{Act: "list"}); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	for _, name := range names {
		if said := hosttest.Read(t, at, "got-"+name); said == "" || strings.Contains(said, hosttest.ServedToken) {
			t.Errorf("the script %s gets from git %q", name, said)
		}
		if env := hosttest.Read(t, at, "env-"+name); !strings.Contains(env, "PATH=") || strings.Contains(env, factory.GitAsks) {
			t.Errorf("the script %s may ask serve for the token, or has no environment", name)
		}
	}
	g.Filled(hosttest.TokenNumber(1), 1)
}

func TestTheKeptGitTokenGoesOnUnderTheNewProgram(t *testing.T) {
	g, stage := hosttest.GivesTokens(t), t.TempDir()
	g.Lasts.Store(int64(time.Hour))
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	m := s.Lone(map[string]string{"scripts/small": "#!/bin/sh\nset -e\ntouch " + stage + "/runs\nwhile test ! -e " + stage + "/open; do sleep 0.05; done\n" + fillsIn + " > " + stage + "/given\n"}, factory.Begun{})
	m.Remote("")
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_git")
	m.Until("the step runs", func() bool { return factory.Exists(filepath.Join(stage, "runs")) })
	g.Filled(hosttest.TokenNumber(1), 1)
	k := factory.GitKept.Load()
	m.HandsOver()
	g.Ends()
	secrets := []string{hosttest.ServedToken, k.Word}
	record := hosttest.Read(t, m.Runtime(), factory.HandedFile)
	m.ServeNext(hosttest.Takes)
	m.Until("the record is taken", func() bool { return !factory.Exists(m.Runtime(factory.HandedFile)) })
	hosttest.Write(t, filepath.Join(stage, "open"), "")
	m.Once("sto_git")
	if got := hosttest.Read(t, stage, "given"); !strings.Contains(got, "password="+hosttest.TokenNumber(1)+"\n") {
		t.Errorf("git of the script gets %q", got)
	}
	for _, e := range m.Events0() {
		record += fmt.Sprintf("%+v", e)
	}
	for _, secret := range secrets {
		if strings.Contains(record, secret) || strings.Contains(m.Said.String(), secret) {
			t.Errorf("the record of the change, the ledger or the log holds %s", secret)
		}
	}
	m.Stop()
	testutil.Until(t, factory.Between, "the folder of the socket is gone", func() bool { return !factory.Exists(k.Dir) }, nil)
}
