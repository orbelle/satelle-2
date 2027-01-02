package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

const (
	asking = `asks-plan {"kind":"decide","title":"Which part","reason":"both cost money","options":[{"title":"the red one","follows":"it is dear"},{"title":"the blue one","follows":"it is slow","recommended":true}]}`
	toCopy = "kind = \"do\"\ntitle = \"Run the script\"\nreason = \"it needs a hand\"\nsteps = [\"Copy it\", \"Look at it\"]\nlinks = [\"https://example.com/pull/7\"]\ncommand = \"\"\"\nmake one\nmake two\"\"\"\nvalue = \"the number\"\n"
)

func (w *world) action(id string) (found host.Action) {
	w.t.Helper()
	w.until("the operator is asked about "+id, func() bool {
		for _, a := range w.status().Actions {
			if a.Item == id {
				found = a
			}
		}
		return found.ID != 0
	})
	return found
}

func TestAnAgentAsksAndGoesOnWithTheAnswerOfTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1")
	id := w.story("Part asked", part("asked", "2", "2")+"\n"+asking)
	w.serve()
	open := w.action(id)
	if open.Kind != "decide" || open.Title != "Which part" || open.Step != "plan" || open.By != "planner" || len(open.Options) != 2 {
		t.Errorf("status lists %+v", open)
	}
	other := w.story("Part other", part("other", "2", "2"))
	w.at("done", other)
	s, said := w.status(), w.ok("status")
	if slices.ContainsFunc(slices.Concat(s.Waits, s.Person, s.Runs, s.Places), func(l host.Line) bool { return l.Item == id }) {
		t.Errorf("the item is listed again: %+v", s)
	}
	for _, want := range []string{fmt.Sprintf("\n    action %d, decide: Which part\n    both cost money\n", open.ID), "\n    1: the red one: it is dear\n",
		"\n    2: the blue one: it is slow (recommended)\n", fmt.Sprintf("\n    satelle reply %d 1|2|none|back NOTE", open.ID)} {
		if !strings.Contains(said, want) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	if !regexp.MustCompile(`\nActions \d+\n(?:    .*\n|  \S.*\n)*?  ` + id + `  plan +.*Part asked .*\n    action ` + fmt.Sprint(open.ID) + `, decide`).MatchString(said) {
		t.Errorf("status does not list the item under Actions:\n%s", said)
	}
	w.ok("reply", fmt.Sprint(open.ID), "2", "take", "the", "slow", "one")
	w.at("done", id)
	prompts, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	told := 0
	for _, file := range prompts {
		text := w.read("sessions/" + filepath.Base(file))
		if strings.Contains(text, "- item: "+id) && strings.Contains(text, "title = 'Which part'") && strings.Contains(text, "- answer of the operator: 2: the blue one\n") &&
			strings.Contains(text, "- note of the operator: take the slow one\n") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("%d sessions were told the answer", told)
	}
	u, err := user.Current()
	w.must(err)
	asked, replied := w.entries(id, "asked"), w.entries(id, "replied")
	var did struct {
		ID           uint64
		Answer, Note string
	}
	if len(asked) != 1 || len(replied) != 1 {
		t.Fatalf("the ledger holds %+v and %+v", asked, replied)
	}
	w.must(json.Unmarshal(replied[0].Evidence, &did))
	if !strings.Contains(string(asked[0].Evidence), `"planner"`) || replied[0].Actor != u.Username || did.ID != open.ID || did.Answer != "2" || did.Note != "take the slow one" {
		t.Errorf("the ledger holds %s and %+v by %s", asked[0].Evidence, did, replied[0].Actor)
	}
	log := w.ok("log", id)
	for _, want := range []string{"asked decide by planner: Which part", fmt.Sprintf("replied %d 2: the blue one (Which part)", open.ID), "take the slow one"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not say %q:\n%s", want, log)
		}
	}
	w.stop()
}

func TestAnOperatorTakesAnAnswerBackAndAnswersAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part asked", part("asked", "2", "2"))
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, "kind = \"decide\"\ntitle = \"Which part\"\nreason = \"both cost money\"\n[[options]]\ntitle = \"the red one\"\nfollows = \"it is dear\"\n[[options]]\ntitle = \"the blue one\"\nfollows = \"it is slow\"\nrecommended = true\n")
	action := w.ok("ask", id, file)
	before := w.action(id)
	said := w.ok("reply", action, "1")
	named := regexp.MustCompile(`satelle take-back (\d+)`).FindStringSubmatch(said)
	if named == nil || !strings.Contains(said, "Which part: 1: the red one") {
		t.Fatalf("reply says %q", said)
	}
	if len(w.status().Actions) != 0 {
		t.Error("the answered action is still listed")
	}
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("an answer is taken back by the operator, who is a person of this factory, and claude is not one", "take-back", named[1])
	w.env = env
	w.refused("satelle COMMAND", "take-back", "x")
	if said := w.ok("take-back", named[1], "a", "wrong", "click"); !strings.Contains(said, "waits for the operator, action "+action+": Which part") {
		t.Errorf("take-back says %q", said)
	}
	if after := w.action(id); after.ID != before.ID || after.Title != before.Title {
		t.Errorf("status lists %+v, and before %+v", after, before)
	}
	second := regexp.MustCompile(`satelle take-back (\d+)`).FindStringSubmatch(w.ok("reply", action, "2"))
	w.serve()
	w.at("done", id)
	w.refused("answer "+second[1]+" cannot be taken back: gate story-shape began at 2", "take-back", second[1])
	if n := w.prompts("- item: "+id, "- answer of the operator: 1: the red one\n"); n != 0 {
		t.Errorf("%d sessions were told the answer that was taken back", n)
	}
	w.logs(id, "replied "+action+" 1: the red one (Which part)", "taken-back "+action+" 1: the red one (Which part)", "a wrong click", "replied "+action+" 2: the blue one (Which part)")
	w.stop()
}

func TestAReplyAtATerminalSaysWhereItMovesTheStoryOrThatItMovesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file := filepath.Join(w.stage, "action.toml")
	stands := func(title, moves string) (id, action string) {
		id = w.story(title, part(title, "2", "2"))
		w.ok("move", id, "blocked", "it waits for a key")
		w.write(file, toCopy+moves)
		return id, w.ok("ask", id, file)
	}
	goes, first := stands("Part goes", "[[moves]]\nanswer = \"done\"\nto = \"backlog\"\n[[moves]]\nanswer = \"cannot\"\nto = \"cancelled\"\n")
	rests, second := stands("Part rests", "")
	asks, third := stands("Part asks", "[[moves]]\nanswer = \"cannot\"\nto = \"cancelled\"\n")
	status := w.ok("status")
	for _, want := range []string{
		"    done: It moves " + goes + " from blocked to backlog.\n    cannot: It moves " + goes + " from blocked to cancelled once these gates pass: cancel-review.\n",
		"    any answer: It moves nothing: " + rests + " stays at blocked.\n",
	} {
		if !strings.Contains(status, want) {
			t.Errorf("status does not say\n%s\nbut\n%s", want, status)
		}
	}
	if said := w.ok("reply", first, "done"); said != "answered Run the script: done\n"+goes+" moved to backlog" {
		t.Errorf("an answer that moves says %q", said)
	}
	w.at("backlog", goes)
	if said := w.ok("reply", second, "done"); !strings.Contains(said, "\nIt moves nothing: "+rests+" stays at blocked.\nsatelle take-back ") {
		t.Errorf("an answer that moves nothing says %q", said)
	}
	w.at("blocked", rests)
	if said := w.ok("reply", third, "cannot"); said != "answered Run the script: cannot\n"+asks+" asked for the move to cancelled" {
		t.Errorf("an answer whose move is judged says %q", said)
	}
}

func TestOnlyTheOperatorRepliesAndNoStepAsksThroughTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part held", part("held", "2", "2"))
	file, bad := filepath.Join(w.stage, "action.toml"), filepath.Join(w.stage, "bad.toml")
	w.write(file, toCopy+"only = \"the account at the printer\"\n")
	w.write(bad, "kind = \"do\"\ntitle = \"t\"\nreason = \"r\"\n")
	env := w.env
	for who, marks := range map[string][]string{"an agent's session": {"SATELLE_SESSION=x"}, "the script of a gate": {"SATELLE_ITEM=" + id, "SATELLE_GATE=unit"}, "a script that Satelle runs": {"SATELLE_ITEM=" + id}} {
		w.env = append(slices.Clone(env), marks...)
		w.refused("ask is refused: this is "+who, "ask", id, file)
		w.refused("reply is refused: this is "+who, "reply", "1", "done")
	}
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("a do has steps", "ask", id, bad)
	if n := len(w.entries(id, "asked")); n != 0 {
		t.Fatalf("%d actions are in the ledger", n)
	}
	action := w.ok("ask", id, file)
	w.refused("is answered by the operator", "reply", action, "done", "7")
	w.env = env
	said := w.ok("status")
	want := "    action " + action + ", do: Run the script\n    it needs a hand\n    proposed as what only you have: the account at the printer\n    1. Copy it\n    2. Look at it\n    https://example.com/pull/7\n    to copy:\n    make one\n    make two\n    give back in the note: the number\n    satelle reply " + action + " done|cannot|back NOTE"
	if !strings.Contains(said, want) {
		t.Errorf("status does not say\n%s\nbut\n%s", want, said)
	}
	log := w.ok("log", id)
	if !strings.Contains(log, "asked do by ") || !strings.Contains(log, "it needs a hand; proposed as what only you have: the account at the printer") {
		t.Errorf("the log says\n%s", log)
	}
	w.refused("satelle COMMAND", "reply", "x", "done")
	w.ok("reply", action, "done")
	if len(w.status().Actions) != 0 {
		t.Error("the action is still open")
	}
}

func TestAnOperatorDecidesAndTheStoryEnds(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	u, err := user.Current()
	w.must(err)
	f := w.small("small", oneCommand, "satelle.toml", fmt.Sprintf("name = \"small\"\n[machine]\n[people]\n%q = []\n", u.Username))
	t.Cleanup(func() {
		if f.serving != nil {
			f.kill()
		}
	})
	f.script(f.path("scripts/small"), `echo "$SATELLE_REPLY $SATELLE_REPLY_NOTE" >> "$STAGE/given"
case $SATELLE_REPLY in
"") cat > "$SATELLE_ACTION" <<'END'
kind = "decide"
title = "Which colour"
reason = "it is a matter of taste"
[[options]]
title = "Red"
follows = "it is seen"
recommended = true
[[options]]
title = "Blue"
follows = "it is calm"
END
;;
2) cat > "$SATELLE_ACTION" <<'END'
kind = "do"
title = "Open an account"
reason = "only a person can sign"
only = "the signature of the owner"
steps = ["Sign the form"]
value = "the number of the account"
END
;;
done) grep -q "Open an account" "$SATELLE_ASKED" ;;
*) exit 1 ;;
esac
`)
	f.commit(f.factory, "Ask")
	f.ok("apply")
	f.ok("login", server.URL)
	f.ok("join", "--as", "lead", "--no-service")
	f.serve()
	id := f.story("A part", "a text", "")

	reads := func(title string) (open host.Action) {
		t.Helper()
		f.until("status lists "+title, func() bool {
			for _, a := range f.status().Actions {
				if a.Item == id && a.Title == title {
					open = a
				}
			}
			return open.ID != 0
		})
		f.tells(f.ok("status"), "\nActions 1\n  "+id+"  ", fmt.Sprintf("\n    action %d, %s: %s\n", open.ID, open.Kind, title))
		return open
	}
	f.ok("reply", fmt.Sprint(reads("Which colour").ID), "2", "the calm one")
	form := reads("Open an account")
	f.tells(f.ok("status"), ", do: Open an account\n", "\n    proposed as what only you have: the signature of the owner\n")
	account := fmt.Sprint(form.ID)
	f.ok("reply", account, "done", "7731")
	f.end(id)
	if got := f.read("given"); got != " \n2 the calm one\ndone 7731\n" {
		t.Errorf("the script was given %q", got)
	}
	var did []string
	kept := ""
	f.until("the server holds the ledger", func() bool {
		server.mu.Lock()
		defer server.mu.Unlock()
		did, kept = nil, ""
		for _, e := range server.events["small"] {
			if e.Subject == id && (e.Operation == "engine.asked" || e.Operation == "engine.replied") {
				did = append(did, e.Operation+" "+e.Actor)
				kept += e.Evidence
			}
		}
		return len(did) == 4
	})
	if want := []string{"engine.asked satelle", "engine.replied " + u.Username, "engine.asked satelle", "engine.replied " + u.Username}; !slices.Equal(did, want) {
		t.Errorf("the server holds %q", did)
	}
	if strings.Count(kept, `"Only":"the signature of the owner"`) != 1 {
		t.Errorf("the server holds %s", kept)
	}
	f.stop()
}

func reviewed(kind, refusals string) string {
	return "[machine]\n\n[actions." + kind + "]\nagent = \"reviewer\"\nskill = \"plan-review\"\nrefusals = " + refusals + "\n"
}

func (w *world) prompts(has ...string) (n int) {
	w.t.Helper()
	files, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	for _, file := range files {
		text := w.read("sessions/" + filepath.Base(file))
		if !slices.ContainsFunc(has, func(part string) bool { return !strings.Contains(text, part) }) {
			n++
		}
	}
	return n
}

func (w *world) logs(id string, want ...string) {
	w.t.Helper()
	log := w.ok("log", id)
	for _, line := range want {
		if !strings.Contains(log, line) {
			w.t.Errorf("the log does not say %q:\n%s", line, log)
		}
	}
}

func TestAnActionReachesTheOperatorOnceAReviewerLetsItThrough(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", reviewed("decide", "2"))
	pause := filepath.Join(w.stage, "pause-plan@action")
	w.write(pause, "")
	w.write(filepath.Join(w.stage, "verdicts-@action"), "failed say what each one costs\npassed only a person can pay\n")
	id := w.story("Part asked", part("asked", "2", "2")+"\n"+asking)
	w.serve()
	w.until("the reviewer reads", func() bool {
		return slices.ContainsFunc(w.status().Runs, func(l host.Line) bool { return l.Item == id && l.What == "reviewing the action" })
	})
	if s, said := w.status(), w.ok("status"); len(s.Actions)+len(s.Orchestrator)+len(s.Person) != 0 || countIn(said, "Actions") != 0 || strings.Contains(said, "Which part") {
		t.Errorf("before its review the action is shown: %+v\n%s", s.Actions, said)
	}
	w.must(os.Remove(pause))
	open := w.action(id)
	if open.Title != "Which part" {
		t.Errorf("status lists %+v", open)
	}
	if n := w.prompts("- gate: @action", "- item: "+id, "The child needs the part asked.", "title = 'Which part'", "step plan ended with the action on revision"); n != 2 {
		t.Errorf("%d reviewers were given the action, the story and the result", n)
	}
	if n := w.prompts("- step: plan", "- why it was refused: say what each one costs\n"); n != 1 {
		t.Errorf("the step was told %d times why it was refused", n)
	}
	w.ok("reply", fmt.Sprint(open.ID), "2")
	w.at("done", id)
	w.logs(id, "finished @action failed", "say what each one costs", "finished @action passed", "only a person can pay")
	w.stop()
}

func TestTheOrchestratorPassesOrWithdrawsAnActionThatWasRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", reviewed("do", "1"))
	w.write(filepath.Join(w.stage, "verdicts-@action"), "failed an agent can run it\nfailed an agent can run it\n")
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	first, second := w.story("Part first", part("first", "2", "2")), w.story("Part second", part("second", "2", "2"))
	withdrawn, passed := w.ok("ask", first, file), w.ok("ask", second, file)
	w.serve()
	var s host.Status
	w.until("both were refused", func() bool { s = w.status(); return len(s.Orchestrator) == 2 })
	if a := s.Orchestrator[0].Action; len(s.Actions) != 0 || a == nil || a.Title != "Run the script" || !strings.Contains(s.Orchestrator[0].What, "an agent can run it") {
		t.Errorf("status lists %+v and %+v", s.Actions, s.Orchestrator)
	}
	said := w.ok("status")
	for _, want := range []string{"\nStopped 2\n", "    action " + passed + " was reviewed: failed: an agent can run it\n    action " + passed + ", do: Run the script\n    it needs a hand\n    1. Copy it\n",
		"    satelle action pass|withdraw " + passed + " REASON"} {
		if !strings.Contains(said, want) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	env := w.env
	w.env = append(slices.Clone(env), "SATELLE_SESSION=x")
	w.refused("action pass is refused: this is an agent's session", "action", "pass", passed, "mine")
	w.refused("action withdraw is refused: this is an agent's session", "action", "withdraw", passed, "mine")
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.ok("action", "withdraw", withdrawn, "run", "it", "yourself")
	w.env = env
	w.ok("action", "pass", passed, "it", "needs", "a", "key")
	if open := w.action(second); fmt.Sprint(open.ID) != passed {
		t.Errorf("the operator is given %+v", open)
	}
	w.ok("reply", passed, "done", "7")
	w.at("done", first, second)
	if n := w.prompts("- item: "+first, "- step: plan", "- why it was refused: run it yourself\n"); n != 1 {
		t.Errorf("the step was told %d times why its action was withdrawn", n)
	}
	w.logs(first, "finished @action failed", "withdrawn "+withdrawn, "run it yourself")
	w.logs(second, "released "+passed, "it needs a key")
	w.stop()
}

func TestTheOperatorIsGivenNoMoreActionsThanTheFactoryAllows(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", "[machine]\n\n[actions]\nat_once = 1\n")
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	var ids, actions []string
	for _, name := range []string{"first", "second", "third"} {
		id := w.story("Part "+name, part(name, "2", "2"))
		ids, actions = append(ids, id), append(actions, w.ok("ask", id, file))
	}
	const reason = "the limit of actions that are open to the operator at once is reached"
	s, said := w.status(), w.ok("status")
	if len(s.Actions) != 1 || fmt.Sprint(s.Actions[0].ID) != actions[0] || len(s.Orchestrator) != 2 {
		t.Fatalf("status lists %+v and %+v", s.Actions, s.Orchestrator)
	}
	for i, l := range s.Orchestrator {
		if l.Item != ids[i+1] || !strings.Contains(l.What, reason) || l.Do != "action withdraw "+actions[i+1]+" REASON" {
			t.Errorf("status lists %+v", l)
		}
	}
	for _, want := range []string{"\nActions 1\n", "\nStopped 2\n", "    action " + actions[1] + " waits: " + reason + "\n", "    satelle action withdraw " + actions[1] + " REASON"} {
		if !strings.Contains(said, want) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	w.refused(reason, "reply", actions[1], "done", "7")
	w.serve()
	other := w.story("Part other", part("other", "2", "2"))
	w.at("done", other)
	w.ok("action", "withdraw", actions[1], "run", "it", "yourself")
	w.at("done", ids[1])
	if n := w.prompts("- item: "+ids[1], "- step: plan", "- why it was refused: run it yourself\n"); n != 1 {
		t.Errorf("the step was told %d times why its action was withdrawn", n)
	}
	if s := w.status(); len(s.Actions) != 1 || s.Actions[0].Item != ids[0] || len(s.Orchestrator) != 1 {
		t.Errorf("after one that waited is withdrawn, status lists %+v and %+v", s.Actions, s.Orchestrator)
	}
	w.ok("reply", actions[0], "done", "7")
	if s := w.status(); len(s.Actions) != 1 || fmt.Sprint(s.Actions[0].ID) != actions[2] || len(s.Orchestrator) != 0 {
		t.Errorf("after the answer status lists %+v and %+v", s.Actions, s.Orchestrator)
	}
	w.ok("reply", actions[2], "done", "7")
	w.at("done", ids[0], ids[2])
	w.stop()
}

const orchestrated = "[machine]\n\n[actions]\nfirst = \"orchestrator\"\n"

func (w *world) contains(text string, want ...string) {
	w.t.Helper()
	for _, part := range want {
		if !strings.Contains(text, part) {
			w.t.Errorf("it does not say %q:\n%s", part, text)
		}
	}
}

func TestAnActionIsForTheOrchestratorFirstAndThenOnlyForTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", orchestrated)
	proposes := strings.Replace(asking, `"reason":"both cost money"`, `"reason":"both cost money","only":"the card of the owner"`, 1)
	first := w.story("Part first", part("first", "2", "2")+"\n"+proposes)
	w.serve()
	waitsFor := func(id, who string) {
		t.Helper()
		if said := w.ok("status"); !regexp.MustCompile(`(?m)^  ` + id + ` +plan +` + who + ` +Part `).MatchString(said) {
			t.Errorf("status does not say that %s waits for the %s:\n%s", id, who, said)
		}
	}
	answered := fmt.Sprint(w.action(first).ID)
	waitsFor(first, engine.Orchestrator)
	w.contains(w.ok("status"), "\n    action "+answered+", decide, waits for the orchestrator: Which part\n", "\n    proposed as what only you have: the card of the owner\n",
		"\n    satelle reply "+answered+" 1|2|none|back NOTE\n", "\n    satelle action pass "+answered+" WHAT-ONLY-THE-OPERATOR-HAS\n")
	env := w.env
	session := func(do func()) {
		w.env = append(slices.Clone(env), "CLAUDECODE=1")
		do()
		w.env = env
	}
	session(func() {
		w.refused("with its reason", "reply", answered, "2")
		w.ok("reply", answered, "2", "the", "slow", "one", "is", "enough")
	})
	w.at("done", first)
	w.refused("claude answered it first, with 2: the blue one", "reply", answered, "1")
	if n := w.prompts("- item: "+first, "- step: plan", "- answer of the operator: 2: the blue one\n", "- note of the operator: the slow one is enough\n", "- answered by: the orchestrator, claude\n"); n != 1 {
		t.Errorf("%d sessions were told the answer and who gave it", n)
	}
	if replied := w.entries(first, "replied"); len(replied) != 1 || replied[0].Actor != "claude" || !strings.Contains(string(replied[0].Evidence), "the slow one is enough") {
		t.Errorf("the ledger holds %+v", replied)
	}
	w.logs(first, "asked decide, waits for the orchestrator by planner: Which part", "proposed as what only you have: the card of the owner", "replied "+answered+" 2", "the slow one is enough")

	second, third := w.story("Part second", part("second", "2", "2")+"\n"+asking), w.story("Part third", part("third", "2", "2")+"\n"+proposes)
	w.action(second)
	passed := fmt.Sprint(w.action(third).ID)
	waitsFor(third, engine.Orchestrator)
	session(func() {
		w.refused("say in one line what only the operator has for it", "action", "pass", passed, "")
		w.ok("action", "pass", passed, "the account at the bank")
		w.refused("is only for the operator", "reply", passed, "2", "I know")
	})
	waitsFor(second, engine.Orchestrator)
	waitsFor(third, engine.Operator)
	said, log := w.ok("status"), w.ok("log", third)
	_, listed, _ := strings.Cut(said, "\nActions ")
	w.contains(said, "\n    action "+passed+", decide, only you: Which part\n", "\n    only you have: the account at the bank\n")
	w.contains(log, "released "+passed+" decide, only you", "only you have: the account at the bank")
	if s := w.status(); len(s.Actions) != 2 || s.Actions[0].Item != third || s.Actions[0].Mark != "the account at the bank" || !s.Actions[1].Unmarked || !strings.Contains(listed, third) || strings.Index(listed, third) > strings.Index(listed, second) {
		t.Errorf("the marked action is not first: %+v\n%s", s.Actions, said)
	}
	if strings.Contains(said, "satelle action pass "+passed) || strings.Contains(said+log, "\x1b") {
		t.Errorf("status and log say\n%q\n%q", said, log)
	}
	session(func() {
		w.refused("with a reason", "action", "take-back", passed, "")
		w.ok("action", "take-back", passed, "the", "price", "is", "known")
	})
	waitsFor(third, engine.Orchestrator)
	w.contains(w.ok("status"), "\n    action "+passed+", decide, waits for the orchestrator: Which part\n", "\n    satelle action pass "+passed+" WHAT-ONLY-THE-OPERATOR-HAS\n")
	w.logs(third, "recalled "+passed+" decide from the operator", "the price is known")
	counted := w.query(question(`"events":{"where":{"did":["released","recalled"]},"give":["at","did","actor","item","reason"],"order":["id"]}`)).Parts["events"].Rows
	if len(counted) != 2 || counted[0]["did"] != "released" || counted[1]["did"] != "recalled" || counted[1]["actor"] != "claude" || counted[1]["item"] != third || counted[1]["reason"] != "the price is known" || fmt.Sprint(counted[1]["at"]) == "" {
		t.Errorf("the query counts %v", counted)
	}
	w.ok("action", "pass", passed, "the signature")
	waitsFor(third, engine.Operator)
	w.ok("reply", passed, "2")
	w.at("done", third)
	w.stop()
}

const wiping = `asks-plan {"kind":"allow","title":"Wipe the store","reason":"nobody can bring it back","act":"Delete every part","target":"the store of parts","command":"wipe --all","refused":"the store stays full"}`

func TestAnAgentAsksForPermissionAndTheOperatorAllowsOrRefusesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", orchestrated)
	allowed, refused := w.story("Part allowed", part("allowed", "2", "2")+"\n"+wiping), w.story("Part refused", part("refused", "2", "2")+"\n"+wiping)
	w.serve()
	waiting := func(id string, not string) (action string) {
		t.Helper()
		w.until("the orchestrator has the request of "+id, func() bool {
			for _, l := range w.status().Orchestrator {
				if l.Item == id && l.Action != nil && fmt.Sprint(l.Action.ID) != not {
					action = fmt.Sprint(l.Action.ID)
				}
			}
			return action != ""
		})
		return action
	}
	env := w.env
	session := func(do func()) {
		w.env = append(slices.Clone(env), "CLAUDECODE=1")
		do()
		w.env = env
	}
	withdrawn := waiting(allowed, "")
	first, second := "", waiting(refused, "")
	w.contains(w.ok("status"), "\nStopped 2\n", "    action "+withdrawn+" waits for the orchestrator\n", "    satelle action pass|withdraw "+withdrawn+" REASON")
	session(func() {
		w.ok("action", "withdraw", withdrawn, "try", "it", "again")
		first = waiting(allowed, withdrawn)
		w.ok("action", "pass", first, "it", "is", "needed")
		w.ok("action", "pass", second, "it", "is", "needed")
		w.refused("is only for the operator", "reply", first, "once", "I know")
		w.refused("is only for the operator", "action", "withdraw", first, "too late")
	})
	w.contains(w.ok("status"), "    action "+first+", allow, only you: Wipe the store\n    nobody can bring it back\n    only you have: the permission\n    what will be done: Delete every part\n"+
		"    to what: the store of parts\n    with the command:\n    wipe --all\n    if it is refused: the store stays full\n    satelle reply "+first+" once|always|no|back NOTE")
	w.contains(w.ok("reply", first, "always"), "answered Wipe the store: always: allowed for this one run, and wanted as a rule")
	w.ok("reply", second, "no", "keep", "it")
	w.at("done", allowed, refused)
	for what, has := range map[string][]string{
		"the reason of the withdrawal": {"- item: " + allowed, "- why it was refused: try it again\n"},
		"the permission":               {"- item: " + allowed, "- permission: action " + first + "\n  allowed: Delete every part\n  to what: the store of parts\n  command: wipe --all\n  allowed by: ", "it covers this act on " + allowed + " for this one run of step plan, and nothing else\n"},
		"the refusal":                  {"- item: " + refused, "- answer of the operator: no: refused\n", "- note of the operator: keep it\n"},
	} {
		if n := w.prompts(append(has, "- step: plan\n")...); n != 1 {
			t.Errorf("%d sessions were told %s", n, what)
		}
	}
	w.logs(allowed, "asked allow, only you by planner: Wipe the store", "what will be done: Delete every part; to what: the store of parts", "withdrawn "+withdrawn, "try it again", "released "+first,
		"replied "+first+" always: allowed for this one run, and wanted as a rule (Wipe the store)")
	w.logs(refused, "replied "+second+" no: refused (Wipe the store)", "keep it")
	w.stop()
}
