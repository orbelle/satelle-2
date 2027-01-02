package host

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

var saysUnread = map[string]string{
	"claude": `echo '{"type":"result","result":"all good, I think"}'`,
	"grok":   `echo '{"type":"result","result":"all good, I think"}'`,
	"agy":    `echo '{"event":"result","result":{"conversation_id":"C-1","response":"all good, I think"}}'`,
}

func saysFailed(program string) string {
	return strings.NewReplacer("passed", "failed", "ok", "a test fails").Replace(saysPassed[program])
}

func twoRuns(t *testing.T, program, first, second string) (seen func(run int, what string) string, runs func() int) {
	t.Helper()
	bin := t.TempDir()
	path := filepath.Join(bin, program)
	write(t, path, `#!/bin/sh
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
	must(t, os.Chmod(path, 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	seen = func(run int, what string) string {
		t.Helper()
		return read(t, bin, fmt.Sprintf("%s.%d.%s", program, run, what))
	}
	return seen, func() int {
		data, _ := os.ReadFile(path + ".runs")
		return strings.Count(string(data), "run\n")
	}
}

type askedOnce struct {
	w      *trial
	source string
}

func newAskedOnce(t *testing.T) askedOnce {
	t.Helper()
	w := newTrial(t)
	w.edit(agentsFile, `limit = "60s"`, `limit = "10s"`)
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "A short limit")
	w.apply()
	source, err := w.source()
	must(t, err)
	return askedOnce{w, source}
}

func (s askedOnce) run(t *testing.T, program string, kind engine.Kind) (string, engine.Report) {
	t.Helper()
	id := "sto_" + newUUID()
	s.w.story(id, "child")
	agent := map[string]string{"claude": "coder", "grok": "reviewer", "agy": "planner"}[program]
	a := engine.Action{Item: id, Kind: kind, Agent: agent, Family: map[string]string{"claude": "claude", "grok": "grok", "agy": "gemini"}[program], Source: s.source, Session: newUUID(), Visit: 1, Attempt: 1, Revision: s.w.revision(id), Criteria: []string{"AC1"}}
	do := s.w.perform
	if a.Step, a.Skill, a.Writes = "code", "coder", []string{"parts"}; kind == engine.KindCold {
		do = s.w.cold
		a.Step, a.Skill, a.Gate, a.Writes = "plan", "plan-review", "plan-review", nil
	}
	return a.Session, s.w.runner(do).Run(t.Context(), a)
}

func TestASessionWhoseAnswerCannotBeReadGivesItWhenItIsAskedOnceMore(t *testing.T) {
	virtually(t, func(t *testing.T) {
		s := newAskedOnce(t)
		for program := range adapters {
			for _, kind := range []engine.Kind{engine.KindAgent, engine.KindCold} {
				asPart(t, fmt.Sprint(program, " ", kind), func(t *testing.T) {
					seen, runs := twoRuns(t, program, saysUnread[program], saysFailed(program))
					id, r := s.run(t, program, kind)
					schema := (session{criteria: []string{"AC1"}, actions: kind == engine.KindAgent}).criteriaSchema()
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
						told = read(t, s.w.sessionDir(id), "question.md")
						form = strings.TrimPrefix(told, asksAnswer)
						if !strings.HasSuffix(read(t, s.w.sessionDir(id), "prompt.md"), form) {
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
					if !strings.Contains(told, strings.TrimSpace(asksAnswer)) || !strings.Contains(form, schema) {
						t.Errorf("it is told %s", told)
					}
				})
			}
		}
		asPart(t, "with attachments", func(t *testing.T) {
			attached := filepath.Join(t.TempDir(), "attached")
			write(t, filepath.Join(attached, "a.txt"), "x")
			_, runs := twoRuns(t, "claude", saysUnread["claude"], "test -e "+attached+"/a.txt || exit 1\n"+saysPassed["claude"])
			r := s.w.answerOf(t.Context(), Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, session{id: newUUID(), dir: t.TempDir(), prompt: question, attached: attached}, nil)
			if r.Verdict != engine.Passed || runs() != 2 {
				t.Errorf("after %d runs: %+v", runs(), r)
			}
			if exists(attached) {
				t.Error("the attachments are still there")
			}
		})
	})
}

const (
	hitsLimit = `echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit"}'; exit 1`
	isRefused = `echo '{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_use_id":"t1"}'`
	notRead   = "claude ended with no verdict that can be read"
)

func TestAQuestionThatBringsNothingLeavesTheResultAsItWas(t *testing.T) {
	virtually(t, func(t *testing.T) {
		s := newAskedOnce(t)
		for name, second := range map[string]string{
			"it says nothing that can be read": saysUnread["claude"],
			"it fails":                         "exit 1",
			"it is at a limit":                 hitsLimit,
			"it is refused":                    isRefused + "\n" + saysUnread["claude"],
			"it fails after a verdict":         saysPassed["claude"] + "\nexit 1",
		} {
			for _, kind := range []engine.Kind{engine.KindAgent, engine.KindCold} {
				asPart(t, fmt.Sprint(name, " ", kind), func(t *testing.T) {
					_, runs := twoRuns(t, "claude", saysUnread["claude"], second)
					id, r := s.run(t, "claude", kind)
					if r.Verdict != engine.Cannot || !r.Unread || r.Reason != notRead || r.Session != id || r.Limit != nil || len(r.Refused) != 0 || runs() != 2 {
						t.Errorf("after %d runs: %+v", runs(), r)
					}
				})
			}
		}
	})
}

func TestASessionIsNotAskedAgainWhenTheFormOfItsAnswerIsNotTheCause(t *testing.T) {
	virtually(t, func(t *testing.T) {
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
			asPart(t, name, func(t *testing.T) {
				if c.stays {
					use := adapters["claude"]
					t.Cleanup(func() { adapters["claude"] = use })
					without := use
					without.goesOn = nil
					adapters["claude"] = without
				}
				_, runs := twoRuns(t, "claude", c.first, saysPassed["claude"])
				_, r := s.run(t, "claude", engine.KindCold)
				if r.Verdict != engine.Cannot || r.Unread != c.unread || !strings.Contains(r.Reason, c.reason) || runs() != 1 {
					t.Errorf("after %d runs: %+v", runs(), r)
				}
			})
		}
	})
}

func TestTheTimeForTheQuestionCountsTowardsTheLimitOfTheSession(t *testing.T) {
	testutil.OnTheRealClock(t, "it kills, starts or times real processes", testutil.Alone)

	s := newAskedOnce(t)
	_, runs := twoRuns(t, "claude", "sleep 6\n"+saysUnread["claude"], "sleep 8\n"+saysPassed["claude"])
	_, r := s.run(t, "claude", engine.KindCold)
	if r.Verdict != engine.Cannot || !r.Unread || runs() != 2 {
		t.Errorf("after %d runs: %+v", runs(), r)
	}
}

func TestASessionIsAskedOnceMoreAlsoWhenTheProgramChanges(t *testing.T) {
	virtually(t, func(t *testing.T) {
		const secret = "the-sign-in-of-the-coder-2718"
		id := "sto_" + newUUID()
		t.Setenv("TRIAL_SIGN_IN", secret)
		m := alone(t, agentWork(agentsFile, coder+"sign_in = [\"TRIAL_SIGN_IN\"]\n"))
		goOn, answers := m.paused(id), m.paused("again-"+id)
		m.serveNext(takes)
		must(t, m.Book.Create(id, engine.Created{Title: id, Text: "behave silent\nagain passed it is done", Repository: "child"}, ann))
		m.atWork(id)
		change := func() {
			t.Helper()
			m.handsOver()
			if text := read(t, m.runtime(), handedFile); strings.Contains(text, secret) {
				t.Error("the record of the change holds a secret")
			}
			m.serveNext(takes)
		}
		change()
		goOn()
		asks := func() int {
			return len(regexp.MustCompile("(?m)^again claude "+id+" ").FindAllString(read(t, os.Getenv("STAGE"), "notes"), -1))
		}
		m.until("it is asked", func() bool { return asks() != 0 })
		change()
		answers()
		m.once(id)
		if n := len(began(id)); n != 1 || asks() != 1 {
			t.Errorf("it was started %d times and asked %d times", n, asks())
		}
	})
}
