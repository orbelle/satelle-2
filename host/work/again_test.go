package work_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

var saysUnread = map[string]string{
	"claude": `echo '{"type":"result","result":"all good, I think"}'`,
	"grok":   `echo '{"type":"result","result":"all good, I think"}'`,
	"agy":    `echo '{"event":"result","result":{"conversation_id":"C-1","response":"all good, I think"}}'`,
}

func saysFailed(program string) string {
	return strings.NewReplacer("passed", "failed", "ok", "a test fails").Replace(hosttest.SaysPassed[program])
}

func twoRuns(t *testing.T, program, first, second string) (seen func(run int, what string) string, runs func() int) {
	t.Helper()
	bin := t.TempDir()
	path := filepath.Join(bin, program)
	hosttest.Write(t, path, `#!/bin/sh
echo run >> "$0.runs"
n=$(grep -c run "$0.runs")
pwd > "$0.$n.dir"
env | grep -v '^TMPDIR=' | sort > "$0.$n.env"
printf '%s\n' "$@" > "$0.$n.args"
cat > "$0.$n.stdin"
if test "$n" = 1; then
`+first+`
exit 0
fi
`+second+"\n")
	hosttest.Must(t, os.Chmod(path, 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	seen = func(run int, what string) string {
		t.Helper()
		return hosttest.Read(t, bin, fmt.Sprintf("%s.%d.%s", program, run, what))
	}
	return seen, func() int {
		data, _ := os.ReadFile(path + ".runs")
		return strings.Count(string(data), "run\n")
	}
}

type askedOnce struct {
	w      *hosttest.Trial
	source string
}

func newAskedOnce(t *testing.T) askedOnce {
	t.Helper()
	w := hosttest.NewTrial(t)
	w.Edit(factory.AgentsFile, `limit = "60s"`, `limit = "10s"`)
	hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "A short limit")
	w.ApplyNow()
	source, err := w.Source()
	hosttest.Must(t, err)
	return askedOnce{w, source}
}

func (s askedOnce) run(t *testing.T, program string, kind engine.Kind) (string, engine.Report) {
	t.Helper()
	id := "sto_" + factory.NewUUID()
	s.w.Story(id, "child")
	agent := map[string]string{"claude": "coder", "grok": "reviewer", "agy": "planner"}[program]
	a := engine.Action{Item: id, Kind: kind, Agent: agent, Family: map[string]string{"claude": "claude", "grok": "grok", "agy": "gemini"}[program], Source: s.source, Session: factory.NewUUID(), Visit: 1, Attempt: 1, Revision: s.w.RevisionOf(id), Criteria: []string{"AC1"}}
	do := s.w.Perform
	if a.Step, a.Skill, a.Writes = "code", "coder", []string{"parts"}; kind == engine.KindCold {
		do = s.w.Cold
		a.Step, a.Skill, a.Gate, a.Writes = "plan", "plan-review", "plan-review", nil
	}
	return a.Session, s.w.Runner(do).Run(t.Context(), a)
}

func TestASessionWhoseAnswerCannotBeReadGivesItWhenItIsAskedOnceMore(t *testing.T) {
	s := newAskedOnce(t)
	for program := range factory.Adapters {
		for _, kind := range []engine.Kind{engine.KindAgent, engine.KindCold} {
			t.Run(fmt.Sprint(program, " ", kind), func(t *testing.T) {
				seen, runs := twoRuns(t, program, saysUnread[program], saysFailed(program))
				id, r := s.run(t, program, kind)
				schema := (factory.AgentSession{Criteria: []string{"AC1"}, Actions: kind == engine.KindAgent}).CriteriaSchema()
				named := id
				if program == "agy" {
					named = "C-1"
				}
				if r.Verdict != engine.Failed || r.Reason != "a test fails" || r.Session != named || r.Unread || runs() != 2 {
					t.Fatalf("after %d runs: %+v", runs(), r)
				}
				want := seen(1, "args")
				told := seen(2, "stdin")
				form := want
				switch program {
				case "agy":
					want += "--conversation\nC-1\n"
				case "grok":
					told = hosttest.Read(t, s.w.SessionDir(id), "question.md")
					form = strings.TrimPrefix(told, work.AsksAnswer)
					if !strings.HasSuffix(hosttest.Read(t, s.w.SessionDir(id), "prompt.md"), form) {
						t.Errorf("it is asked in another form: %s", form)
					}
					want = strings.Replace(want, "/prompt.md\n", "/question.md\n", 1)
					fallthrough
				default:
					want = strings.Replace(want, "--session-id\n"+id+"\n", "--resume\n"+id+"\n", 1)
				}
				if got := seen(2, "args"); got != want || got == seen(1, "args") {
					t.Errorf("it is asked with\n%s\nand not with\n%s", got, want)
				}
				for _, what := range []string{"dir", "env"} {
					if first, second := seen(1, what), seen(2, what); first != second {
						t.Errorf("its %s was\n%s\nand is\n%s", what, first, second)
					}
				}
				if !strings.Contains(told, strings.TrimSpace(work.AsksAnswer)) || !strings.Contains(form, schema) {
					t.Errorf("it is told %s", told)
				}
			})
		}
	}
	t.Run("with attachments", func(t *testing.T) {
		attached := filepath.Join(t.TempDir(), "attached")
		hosttest.Write(t, filepath.Join(attached, "a.txt"), "x")
		_, runs := twoRuns(t, "claude", saysUnread["claude"], "test -e "+attached+"/a.txt || exit 1\n"+hosttest.SaysPassed["claude"])
		r := s.w.AnswerOf(t.Context(), factory.Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Prompt: factory.Question, Attached: attached}, nil)
		if r.Verdict != engine.Passed || runs() != 2 {
			t.Errorf("after %d runs: %+v", runs(), r)
		}
		if factory.Exists(attached) {
			t.Error("the attachments are still there")
		}
	})
}

const hitsLimit = `echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'; exit 1`

const isRefused = `echo '{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_use_id":"t1"}'`

const notRead = "claude ended with no verdict that can be read"

func TestAQuestionThatBringsNothingLeavesTheResultAsItWas(t *testing.T) {
	s := newAskedOnce(t)
	for name, second := range map[string]string{
		"it says nothing that can be read": saysUnread["claude"],
		"it fails":                         "exit 1",
		"it is at a limit":                 hitsLimit,
		"it is refused":                    isRefused + "\n" + saysUnread["claude"],
		"it fails after a verdict":         hosttest.SaysPassed["claude"] + "\nexit 1",
	} {
		for _, kind := range []engine.Kind{engine.KindAgent, engine.KindCold} {
			t.Run(fmt.Sprint(name, " ", kind), func(t *testing.T) {
				_, runs := twoRuns(t, "claude", saysUnread["claude"], second)
				id, r := s.run(t, "claude", kind)
				if r.Verdict != engine.Cannot || !r.Unread || r.Reason != notRead || r.Session != id || r.Limit != nil || len(r.Refused) != 0 || runs() != 2 {
					t.Errorf("after %d runs: %+v", runs(), r)
				}
			})
		}
	}
}

func TestASessionIsNotAskedAgainWhenTheFormOfItsAnswerIsNotTheCause(t *testing.T) {
	s := newAskedOnce(t)
	for name, c := range map[string]struct {
		first, reason string
		stays, unread bool
	}{
		"at a limit":                  {hitsLimit, "5-hour limit", false, false},
		"after a refusal":             {isRefused + "\n" + saysUnread["claude"], "claude refused what the agent asked to do: Bash (" + notRead + ")", false, false},
		"never started":               {"exit 0", notRead, false, false},
		"a program that cannot go on": {saysUnread["claude"], notRead, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			if c.stays {
				use := factory.Adapters["claude"]
				t.Cleanup(func() { factory.Adapters["claude"] = use })
				without := use
				without.GoesOn = nil
				factory.Adapters["claude"] = without
			}
			_, runs := twoRuns(t, "claude", c.first, hosttest.SaysPassed["claude"])
			_, r := s.run(t, "claude", engine.KindCold)
			if r.Verdict != engine.Cannot || r.Unread != c.unread || !strings.Contains(r.Reason, c.reason) || runs() != 1 {
				t.Errorf("after %d runs: %+v", runs(), r)
			}
		})
	}
}

func TestTheTimeForTheQuestionCountsTowardsTheLimitOfTheSession(t *testing.T) {
	s := newAskedOnce(t)
	_, runs := twoRuns(t, "claude", "sleep 6\n"+saysUnread["claude"], "sleep 8\n"+hosttest.SaysPassed["claude"])
	_, r := s.run(t, "claude", engine.KindCold)
	if r.Verdict != engine.Cannot || !r.Unread || runs() != 2 {
		t.Errorf("after %d runs: %+v", runs(), r)
	}
}

func TestASessionIsAskedOnceMoreAlsoWhenTheProgramChanges(t *testing.T) {
	const secret = "the-sign-in-of-the-coder-2718"
	id := "sto_" + factory.NewUUID()
	t.Setenv("TRIAL_SIGN_IN", secret)
	m := hosttest.Alone(t, hosttest.AgentWork(factory.AgentsFile, hosttest.Coder+"sign_in = [\"TRIAL_SIGN_IN\"]\n"))
	goOn, answers := m.Paused(id), m.Paused("again-"+id)
	m.ServeNext(hosttest.Takes)
	hosttest.Must(t, m.Book.Create(id, engine.Created{Title: id, Text: "behave silent\nagain passed it is done", Repository: "child"}, hosttest.Ann))
	m.AtWork(id)
	change := func() {
		t.Helper()
		m.HandsOver()
		if text := hosttest.Read(t, m.Runtime(), factory.HandedFile); strings.Contains(text, secret) {
			t.Error("the record of the change holds a secret")
		}
		m.ServeNext(hosttest.Takes)
	}
	change()
	goOn()
	asks := func() int {
		return len(regexp.MustCompile("(?m)^again claude "+id+" ").FindAllString(hosttest.Read(t, os.Getenv("STAGE"), "notes"), -1))
	}
	m.Until("it is asked", func() bool { return asks() != 0 })
	change()
	answers()
	m.Once(id)
	if n := len(hosttest.Began(id)); n != 1 || asks() != 1 {
		t.Errorf("it was started %d times and asked %d times", n, asks())
	}
}
