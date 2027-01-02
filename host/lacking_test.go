package host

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
)

type stoodIn func(context.Context, engine.Action) engine.Report

func (o stoodIn) Run(ctx context.Context, a engine.Action) engine.Report { return o(ctx, a) }

func (w *trial) triesOnce(id, who string, do stoodIn) {
	w.t.Helper()
	tried := false
	loop := engine.Loop{Book: w.Book, By: satelle, Worker: who, Revisions: w.Factory, Every: 5 * time.Millisecond, Tell: func(s string) { w.t.Log(s) },
		NewID: func() (string, error) { return w.NewID("tsk") }, Names: w.named,
		Take: func(a engine.Action) (string, []string) {
			if a.Item != id || tried {
				return "", nil
			}
			tried = true
			return who, nil
		},
		Runners: map[engine.Kind]engine.Runner{engine.KindCommand: do}}
	must(w.t, loop.Settle(w.t.Context()))
	if it := w.itemNow(id); !tried || len(it.Open) != 0 {
		w.t.Fatalf("%s was tried: %t, and is %+v", id, tried, it)
	}
}

func refusesPushes(t *testing.T, bare, why string) {
	t.Helper()
	hook := filepath.Join(bare, "hooks", "pre-receive")
	write(t, hook, "#!/bin/sh\necho '"+why+"' >&2\nexit 1\n")
	must(t, os.Chmod(hook, 0o755))
}

func (w *trial) goesTo(id string) (who, why string) {
	w.t.Helper()
	who, why, _ = w.assign(w.t.Context(), engine.Action{Item: id, Step: "first", Kind: engine.KindCommand, Command: "small"})
	return who, why
}

func TestAStepThatTheGitServerRefusedGoesToAnotherMachineAndNotBack(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newSmall(t)
		w.apply()
		bare := w.remote("")
		refusesPushes(t, bare, "the token may not write a workflow")
		p := w.story("sto_1", "child")
		w.recorded("sto_1")
		w.story("sto_2", "child")
		has := []string{repositoryOf("child"), remoteOf("child")}
		text, err := offerText(offer{Items: 1, Has: has})
		must(t, err)
		nut, mac := cloud.Host{ID: 1, Machine: "nut", Serves: true, Offer: text}, cloud.Host{ID: 2, Machine: "mac", Serves: true, Offer: text}
		leads := func(prime, other cloud.Host) {
			t.Helper()
			prime.This, prime.Prime = true, true
			w.role.know([]cloud.Host{prime, other})
			w.able.items = 1
			w.holdsAll(has...)
		}
		leads(nut, mac)
		w.triesOnce("sto_1", "host 1", func(ctx context.Context, a engine.Action) engine.Report {
			w.commit(p, "made")
			return w.safe(ctx, a, engine.Report{Verdict: engine.Passed}, time.Now().Add(-pushesOn))
		})
		goes := func(when string) {
			t.Helper()
			if who, why := w.goesTo("sto_1"); who != "host 2" {
				t.Errorf("%s the step goes to %q: %s", when, who, why)
			}
		}
		goes("at stoodIn")
		if who, why := w.goesTo("sto_2"); who != "host 1" {
			t.Errorf("another story goes to %q: %s", who, why)
		}
		leads(mac, nut)
		goes("with the other as prime")
		must(t, w.Close())
		w.Factory, err = Open(w.Root)
		must(t, err)
		leads(nut, mac)
		goes("after a new start")
		mac.Serves = false
		leads(nut, mac)
		if who, why := w.goesTo("sto_1"); who != "" || !strings.HasPrefix(why, nobody) || !strings.Contains(why, "the token may not write a workflow") {
			t.Errorf("with no other machine it goes to %q: %s", who, why)
		}
	})
}

func TestAResultThatAnotherMachineCannotPushSaysWhatTheGitServerSaid(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kind    engine.Kind
		refuses bool
		since   time.Duration
		want    string
	}{
		"it is refused":             {engine.KindCommand, true, pushesOn, "may not write"},
		"the server is not there":   {engine.KindCommand, false, stubborn, ""},
		"a check of a gate is kept": {engine.KindCheck, true, stubborn, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newAhead(t)
			bare := h.remote("")
			if refusesPushes(t, bare, "may not write"); !c.refuses {
				must(t, os.Rename(bare, bare+".away"))
			}
			p := h.bringBack(t.Context(), h.place, engine.Action{Kind: c.kind, Item: "sto_1", Step: "first", Revision: h.old}, engine.Report{Verdict: engine.Passed}, h.now, time.Now().Add(-c.since))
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
		"the server cannot be reached":           {true, noToken},
	} {
		t.Run(name, func(t *testing.T) {
			g, h := givesTokens(t), newAhead(t)
			bare := h.remote("")
			address := g.serves(filepath.Dir(bare), func(string, *http.Request) {})
			git(t, h.child, "remote", "set-url", "--push", "origin", address+"/"+filepath.Base(bare))
			if g.says(http.StatusConflict, refusal); c.away {
				waitsForToken(t, time.Second)
				g.ends()
			}
			p := h.bringBack(t.Context(), h.place, engine.Action{Kind: engine.KindCommand, Item: "sto_1", Step: "first", Revision: h.old}, engine.Report{Verdict: engine.Passed}, h.now, time.Now().Add(-pushesOn))
			if p.Report.Lacks != "" || !strings.Contains(p.Lost, c.want) || !strings.Contains(p.Lost, "stays on") {
				t.Errorf("%+v came back", p)
			}
		})
	}
}

func TestOnlyAnAnswerOfTheGitServerThatRefusesKeepsAMachineAway(t *testing.T) {
	t.Parallel()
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
		if got := refusedPush(gitFault("git push in /srv/child: " + said)); got != refused {
			t.Errorf("%q counts as refused: %t", said, got)
		}
	}
}

func TestWhatAMachineLackedBeforeItJoinedStaysWithThatMachine(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newSmall(t)
		w.apply()
		w.checkPasses()
		w.story("sto_1", "child")
		w.triesOnce("sto_1", worker, func(context.Context, engine.Action) engine.Report {
			return givesBack(engine.Report{Verdict: engine.Cannot, Lacks: "a scanner"})
		})
		a := engine.Action{Item: "sto_1", Step: "first"}
		if why := w.keptAway(a, w.here()); !strings.Contains(why, "a scanner") {
			t.Errorf("before it joined it is kept away because %q", why)
		}
		if who, why := w.goesTo("sto_1"); who != "" || !strings.HasPrefix(why, nobody) {
			t.Errorf("before it joined the step goes to %q: %s", who, why)
		}
		other, was := cloud.Host{ID: 1, This: true, Prime: true, Machine: "mac"}, cloud.Host{ID: 2, Machine: hostname()}
		w.role.know([]cloud.Host{other, was})
		if why := w.keptAway(a, was); !strings.Contains(why, "a scanner") {
			t.Errorf("after it joined it is kept away because %q", why)
		}
		if why := w.keptAway(a, other); why != "" {
			t.Errorf("another prime is kept away because %q", why)
		}
	})
}

func TestAStepWhoseMachineLacksWhatAGateBeforeThePushNeedsBeginsAgainElsewhere(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newStepped(t, guarded, "workflows/rules.toml", cleanly, "scripts/make", sameMade,
			"scripts/clean", "#!/bin/sh\necho a scanner > \"$SATELLE_LACKS\"\necho nothing was judged\nexit 75\n")
		bare := w.upstream("origin", "main")
		p := w.story("sto_1", "child")
		was := w.recorded("sto_1")
		var made string
		w.triesOnce("sto_1", w.me(), spread{w.Factory, w.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			r, err := w.command(ctx, a)
			made = git(t, p.dir, "rev-parse", "HEAD")
			return r, err
		})}.Run)
		if it := w.itemNow("sto_1"); it.Step != "first" || it.Revision.ID != was.ID || made == was.ID || has(t, bare, made) {
			t.Errorf("the story is at %s with %s, and the step made %s of %s", it.Step, it.Revision.ID, made, was.ID)
		}
		if at := git(t, p.dir, "rev-parse", "HEAD"); at != was.ID {
			t.Errorf("the worktree is at %s and not at %s", at, was.ID)
		}
		if why := w.keptAway(engine.Action{Item: "sto_1", Step: "first"}, w.here()); !strings.Contains(why, "gate clean: a scanner") {
			t.Errorf("the step is kept away because %q", why)
		}
	})
}

func TestEachProgramCanSayWhatItsMachineLacks(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		for _, c := range []struct{ verdict, want string }{{"cannot", "a pen"}, {"passed", ""}} {
			asPart(t, c.verdict, func(t *testing.T) {
				output := `{"verdict":"` + c.verdict + `","reason":"I looked","lacks":" a pen "}`
				quoted, err := json.Marshal(output)
				must(t, err)
				standIns(t, map[string]string{
					"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
					"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
					"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
				})
				for program := range adapters {
					for _, offered := range []bool{true, false} {
						s := session{id: newUUID(), dir: t.TempDir(), prompt: question, lacks: offered}
						r := w.runner(func(ctx context.Context, _ engine.Action) (engine.Report, error) {
							return w.ask(ctx, Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil), nil
						}).Run(t.Context(), engine.Action{Kind: engine.KindCold, Item: "sto_1", Gate: "g", Revision: engine.Revision{ID: "a"}})
						if string(r.Verdict) != c.verdict || r.Lacks != c.want {
							t.Errorf("%s: %+v", program, r)
						}
						told := strings.Join(adapters[program].args(s), " ")
						if program == "grok" {
							told = read(t, w.sessionDir(s.id), "prompt.md")
						}
						if strings.Contains(told, `"lacks"`) != offered || strings.Contains(told, lacksOf) != offered {
							t.Errorf("%s: offered %t, it is told %s", program, offered, told)
						}
					}
				}
			})
		}
		for _, s := range []session{{lacks: true}, {lacks: true, actions: true, criteria: []string{"AC1"}}, {lacks: true, answers: []string{"keep"}}} {
			var schema struct {
				Properties map[string]any
				Required   []string
			}
			must(t, json.Unmarshal([]byte(s.schema()), &schema))
			if schema.Properties["lacks"] == nil || slices.Contains(schema.Required, "lacks") {
				t.Errorf("%+v", schema)
			}
		}
	})
}
