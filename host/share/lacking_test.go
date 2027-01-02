package share_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAStepThatTheGitServerRefusedGoesToAnotherMachineAndNotBack(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	bare := w.Remote("")
	hosttest.RefusesPushes(t, bare, "the token may not write a workflow")
	p := w.Story("sto_1", "child")
	w.Recorded("sto_1")
	w.Story("sto_2", "child")
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	text, err := hosttest.OfferText(factory.Offer{Items: 1, Has: has})
	hosttest.Must(t, err)
	nut, mac := cloud.Host{ID: 1, Machine: "nut", Serves: true, Offer: text}, cloud.Host{ID: 2, Machine: "mac", Serves: true, Offer: text}
	leads := func(prime, other cloud.Host) {
		t.Helper()
		prime.This, prime.Prime = true, true
		w.Role.Know([]cloud.Host{prime, other})
		w.Able.Items = 1
		w.HoldsAll(has...)
	}
	leads(nut, mac)
	w.TriesOnce("sto_1", "host 1", func(ctx context.Context, a engine.Action) engine.Report {
		w.Commit(p, "made")
		return w.Safe(ctx, a, engine.Report{Verdict: engine.Passed}, time.Now().Add(-factory.PushesOn))
	})
	goes := func(when string) {
		t.Helper()
		if who, why := w.GoesTo("sto_1"); who != "host 2" {
			t.Errorf("%s the step goes to %q: %s", when, who, why)
		}
	}
	goes("at stoodIn")
	if who, why := w.GoesTo("sto_2"); who != "host 1" {
		t.Errorf("another story goes to %q: %s", who, why)
	}
	leads(mac, nut)
	goes("with the other as prime")
	hosttest.Must(t, w.Close())
	w.Factory, err = host.Open(w.Root)
	hosttest.Must(t, err)
	leads(nut, mac)
	goes("after a new start")
	mac.Serves = false
	leads(nut, mac)
	if who, why := w.GoesTo("sto_1"); who != "" || !strings.HasPrefix(why, factory.Nobody) || !strings.Contains(why, "the token may not write a workflow") {
		t.Errorf("with no other machine it goes to %q: %s", who, why)
	}
}

func TestAResultThatAnotherMachineCannotPushSaysWhatTheGitServerSaid(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct {
		kind    engine.Kind
		refuses bool
		since   time.Duration
		want    string
	}{
		"it is refused":             {engine.KindCommand, true, factory.PushesOn, "may not write"},
		"the server is not there":   {engine.KindCommand, false, factory.Stubborn, ""},
		"a check of a gate is kept": {engine.KindCheck, true, factory.Stubborn, ""},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			h := newAhead(t)
			bare := h.Remote("")
			if hosttest.RefusesPushes(t, bare, "may not write"); !c.refuses {
				hosttest.Must(t, os.Rename(bare, bare+".away"))
			}
			p := h.BringBack(t.Context(), h.Place, engine.Action{Kind: c.kind, Item: "sto_1", Step: "first", Revision: h.old}, engine.Report{Verdict: engine.Passed}, h.now, time.Now().Add(-c.since))
			if p.Lost == "" || !p.Unfit || (p.Report.Lacks != "") != (c.want != "") || !strings.Contains(p.Report.Lacks, c.want) {
				t.Errorf("%+v came back", p)
			}
		})
	}
}

func TestAMachineThatGotNoGitTokenInTimeIsNotRecordedAsLackingSomething(t *testing.T) {
	refusal := "The requested URL returned error: 403"
	for name, c := range map[string]struct {
		away bool
		want string
	}{
		"the server refuses in the words of git": {false, refusal},
		"the server cannot be reached":           {true, factory.NoToken},
	} {
		t.Run(name, func(t *testing.T) {
			g, h := hosttest.GivesTokens(t), newAhead(t)
			bare := h.Remote("")
			address := g.Serves(filepath.Dir(bare), func(string, *http.Request) {})
			hosttest.Git(t, h.Child, "remote", "set-url", "--push", "origin", address+"/"+filepath.Base(bare))
			if g.Says(http.StatusConflict, refusal); c.away {
				hosttest.WaitsForToken(t, time.Second)
				g.Ends()
			}
			p := h.BringBack(t.Context(), h.Place, engine.Action{Kind: engine.KindCommand, Item: "sto_1", Step: "first", Revision: h.old}, engine.Report{Verdict: engine.Passed}, h.now, time.Now().Add(-factory.PushesOn))
			if p.Report.Lacks != "" || !strings.Contains(p.Lost, c.want) || !strings.Contains(p.Lost, "stays on") {
				t.Errorf("%+v came back", p)
			}
		})
	}
}

func TestOnlyAnAnswerOfTheGitServerThatRefusesKeepsAMachineAway(t *testing.T) {
	testutil.Beside(t)
	for said, refused := range map[string]bool{
		"To https://git.example/a.git\n ! [remote rejected] x -> y (refusing to allow a token to create or update workflow)\nerror: failed to push some refs": true,
		"! [remote rejected] x -> y (pre-receive hook declined)":                                                              true,
		"fatal: unable to access 'https://git.example/a.git/': The requested URL returned error: 403":                         true,
		"fatal: unable to access 'https://git.example/a.git/': The requested URL returned error: 401":                         true,
		"fatal: Authentication failed for 'https://git.example/a.git/'":                                                       true,
		"remote: Repository not found.\nfatal: repository 'https://git.example/a.git/' not found":                             true,
		"git@git.example: Permission denied (publickey).\nfatal: Could not read from remote repository.":                      true,
		"fatal: remote error: access denied":                                                                                  true,
		"ERROR: Permission to a/b denied to c.\nfatal: Could not read from remote repository.":                                true,
		"fatal: unable to access 'https://git.example/a.git/': The requested URL returned error: 429":                         false,
		"fatal: unable to access 'https://git.example/a.git/': The requested URL returned error: 503":                         false,
		"fatal: unable to access 'https://git.example/a.git/': Could not resolve host: git.example":                           false,
		"fatal: unable to access 'https://git.example/a.git/': Failed to connect to git.example port 443: Connection refused": false,
		"fatal: could not read Username for 'https://git.example': terminal prompts disabled":                                 false,
		"fatal: '/srv/a.git' does not appear to be a git repository":                                                          false,
		" ! [rejected]        x -> y (non-fast-forward)\nerror: failed to push some refs":                                     false,
		"ssh: connect to host git.example port 22: Connection timed out":                                                      false,
		"signal: killed": false,
	} {
		if got := share.RefusedPush(factory.GitFault("git push in /srv/child: " + said)); got != refused {
			t.Errorf("%q counts as refused: %t", said, got)
		}
	}
}

func TestWhatAMachineLackedBeforeItJoinedStaysWithThatMachine(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.CheckPasses()
	w.Story("sto_1", "child")
	w.TriesOnce("sto_1", factory.Worker, func(context.Context, engine.Action) engine.Report {
		return share.GivesBack(engine.Report{Verdict: engine.Cannot, Lacks: "a scanner"})
	})
	a := engine.Action{Item: "sto_1", Step: "first"}
	if why := w.KeptAway(a, w.Here()); !strings.Contains(why, "a scanner") {
		t.Errorf("before it joined it is kept away because %q", why)
	}
	if who, why := w.GoesTo("sto_1"); who != "" || !strings.HasPrefix(why, factory.Nobody) {
		t.Errorf("before it joined the step goes to %q: %s", who, why)
	}
	other, was := cloud.Host{ID: 1, This: true, Prime: true, Machine: "mac"}, cloud.Host{ID: 2, Machine: factory.Hostname()}
	w.Role.Know([]cloud.Host{other, was})
	if why := w.KeptAway(a, was); !strings.Contains(why, "a scanner") {
		t.Errorf("after it joined it is kept away because %q", why)
	}
	if why := w.KeptAway(a, other); why != "" {
		t.Errorf("another prime is kept away because %q", why)
	}
}

func TestAStepWhoseMachineLacksWhatAGateBeforeThePushNeedsBeginsAgainElsewhere(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.Guarded, "workflows/rules.toml", hosttest.Cleanly, "scripts/make", hosttest.SameMade,
		"scripts/clean", "#!/bin/sh\necho a scanner > \"$SATELLE_LACKS\"\necho nothing was judged\nexit 75\n")
	bare := w.Upstream("origin", "main")
	p := w.Story("sto_1", "child")
	was := w.Recorded("sto_1")
	var made string
	w.TriesOnce("sto_1", w.Me(), share.Spread{F: w.Factory.Factory.Factory, Local: w.Runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
		r, err := w.RunCommand(ctx, a)
		made = hosttest.Git(t, p.Dir, "rev-parse", "HEAD")
		return r, err
	})}.Run)
	if it := w.ItemNow("sto_1"); it.Step != "first" || it.Revision.ID != was.ID || made == was.ID || hosttest.Has(t, bare, made) {
		t.Errorf("the story is at %s with %s, and the step made %s of %s", it.Step, it.Revision.ID, made, was.ID)
	}
	if at := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); at != was.ID {
		t.Errorf("the worktree is at %s and not at %s", at, was.ID)
	}
	if why := w.KeptAway(engine.Action{Item: "sto_1", Step: "first"}, w.Here()); !strings.Contains(why, "gate clean: a scanner") {
		t.Errorf("the step is kept away because %q", why)
	}
}

func TestEachProgramCanSayWhatItsMachineLacks(t *testing.T) {
	w := hosttest.NewTrial(t)
	for _, c := range []struct{ verdict, want string }{{"cannot", "a pen"}, {"passed", ""}} {
		t.Run(c.verdict, func(t *testing.T) {
			output := `{"verdict":"` + c.verdict + `","reason":"I looked","lacks":" a pen "}`
			quoted, err := json.Marshal(output)
			hosttest.Must(t, err)
			hosttest.StandIns(t, map[string]string{
				"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
				"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
				"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
			})
			for program := range factory.Adapters {
				for _, offered := range []bool{true, false} {
					s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Prompt: factory.Question, Lacks: offered}
					r := w.Runner(func(ctx context.Context, _ engine.Action) (engine.Report, error) {
						return w.AskAgent(ctx, factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil), nil
					}).Run(t.Context(), engine.Action{Kind: engine.KindCold, Item: "sto_1", Gate: "g", Revision: engine.Revision{ID: "a"}})
					if string(r.Verdict) != c.verdict || r.Lacks != c.want {
						t.Errorf("%s: %+v", program, r)
					}
					told := strings.Join(factory.Adapters[program].Args(s), " ")
					if program == "grok" {
						told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
					}
					if strings.Contains(told, `"lacks"`) != offered || strings.Contains(told, factory.LacksOf) != offered {
						t.Errorf("%s: offered %t, it is told %s", program, offered, told)
					}
				}
			}
		})
	}
	for _, s := range []factory.AgentSession{{Lacks: true}, {Lacks: true, Actions: true, Criteria: []string{"AC1"}}, {Lacks: true, Answers: []string{"keep"}}} {
		var schema struct {
			Properties map[string]any
			Required   []string
		}
		hosttest.Must(t, json.Unmarshal([]byte(s.Schema()), &schema))
		if schema.Properties["lacks"] == nil || slices.Contains(schema.Required, "lacks") {
			t.Errorf("%+v", schema)
		}
	}
}
