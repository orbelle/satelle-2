package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

const penFlow = `name = "pen"
start = "idea"
waits = "desk"

[steps.idea]

[steps.desk]
gates = ["good"]
pass = "over"

[steps.quay]
queue = "release"
pass = "over"

[steps.over]
end = true

[[route]]
from = ["idea", "over"]
to = "desk"

[[route]]
from = ["desk"]
to = "quay"

[[route]]
from = ["*"]
to = "over"
`

const askFlow = `name = "asked"
start = "heard"

[steps.heard]

[steps.granted]
end = true

[steps.denied]
end = true

[[route]]
from = ["heard"]
to = "granted"
`

const (
	penOne    = "sto_a0000001"
	penTwo    = "sto_a0000002"
	penThree  = "sto_a0000003"
	penFour   = "sto_a0000004"
	penFive   = "sto_a0000005"
	penSix    = "sto_a0000006"
	penSeven  = "sto_a0000007"
	penEnded  = "sto_b0000001"
	askEnded  = "sto_b0000002"
	longEnded = "sto_b0000003"
)

type penned struct {
	*world
	action, reply, closed, open               uint64
	answered, declined, waiting, came, writes uint64
	settled, unchecked, explained, seen       uint64
}

func newChanged(t *testing.T) *penned {
	t.Helper()
	w := newWorld(t, "satelle.toml", "[machine]", "[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n\n[actions]\nfirst = \"orchestrator\"\nallow_at_once = 1\n\n[machine]",
		"satelle.toml", "[people]", "[secrets.NORTH]\ncommand = \"vet\"\n\n[factories.north]\naddress = \"https://north.example\"\nsecret = \"NORTH\"\n\n[people]\nmal = []")
	w.edit("workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"asked\"\n\n[requests.branches]\nchild = [\"https://forge.example/*/child.git\"]\n\n[gates.good]\nperson = \"owner\"\norchestrator = true\nquestion = \"Is {title} good?\"\nyes = \"It ends.\"\nno = \"It stays.\"\n\n[[workflows.rule]]\ncategory = \"pen\"\nworkflow = \"pen\"\n\n[depends]")
	w.write(w.path("workflows/pen.toml"), penFlow)
	w.write(w.path("workflows/asked.toml"), askFlow)
	w.write(w.path("workflows/steering.toml"), strings.Replace(steering, "KEY", "orchestrates = true", 1))
	w.write(w.path("owns.toml"), "longest_exception = \"4h\"\n"+pressOwns)
	w.commit(w.factory, "Pens")
	w.ok("apply")
	c := &penned{world: w}
	w.grow(c.pens)
	return c
}

func (c *penned) pens(g *grown, b *engine.Book) {
	satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	mal := engine.Actor{Name: "mal", Kind: ledger.KindPerson}
	boss := g.by
	boss.Roles = []string{engine.Orchestrator, "owner"}
	made := func(err error) uint64 { g.must(err); return uint64(len(g.events)) }
	carries := func(id string) uint64 {
		due, err := b.Due()
		g.must(err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		if i < 0 {
			g.t.Fatalf("nothing is due for %s: %+v", id, due)
		}
		return made(b.Do(due[i], satelle, ""))
	}
	pen := func(id string, steps ...string) {
		g.must(b.Create(id, engine.Created{Title: "pen " + id, Text: "a text", Category: "pen", Repository: "child"}, boss))
		g.must(b.Revise(id, engine.Revision{ID: "r1"}, satelle))
		for _, step := range steps {
			g.must(b.Move(id, step, "", "", boss))
		}
	}
	pen(penOne)
	g.must(b.Note(engine.OpStarted, penOne, engine.Action{Kind: engine.KindCommand, Attempt: 1, Worker: "host 2", Machine: "nut (host 2)"}, satelle))
	g.must(b.Note(engine.OpLapsed, penOne, engine.Action{Attempt: 1, Worker: "host 2", Lacks: "a pen"}, satelle))
	pen(penTwo)
	pen(penThree, "desk")
	carries(penThree)
	pen(penFour, "desk")
	c.open = carries(penFour)
	pen(penFive, "desk", "quay")
	pen(penSix)
	pen(penSeven)
	_, err := b.Ask(penSeven, engine.Call{Kind: engine.CallAllow, Title: "Open it", Reason: "it is shut", Act: "open it", Target: "the door", Refused: "it stays shut"}, boss)
	g.must(err)
	pen(longEnded, "over")

	pen(penEnded)
	c.action, err = b.Ask(penEnded, engine.Call{Kind: engine.CallDo, Title: "Turn the key", Reason: "it is stiff", Steps: []string{"turn it"}}, boss)
	g.must(err)
	c.reply = made(b.Reply(c.action, engine.ReplyDone, "the left one", boss))
	told := func(text string) uint64 { n, err := b.Tell(penEnded, text, mal); g.must(err); return n }
	c.answered, c.declined, c.waiting = told("Is it blue?"), told("Make it green."), told("Bring it back.")
	g.must(b.AnswerWish(c.answered, "It is red.", boss))
	g.must(b.DeclineWish(c.declined, "the other pens", "it is too dear", boss))
	c.came, err = b.ReceiveMessage(penEnded, engine.Message{From: "eve@shop.example", To: "trial", Way: "mail", WayID: "m-1", Text: "Thank you"}, satelle)
	g.must(err)
	c.writes, err = b.WriteMessage(penEnded, "You are welcome", boss)
	g.must(err)
	for _, n := range []*uint64{&c.settled, &c.unchecked} {
		*n = made(b.Note(engine.OpFinding, penEnded, engine.Finding{Kind: engine.FindingUnchecked, Text: "no ink to try it", Agent: "reviewer", Gate: "review"}, satelle))
	}
	g.must(b.Settle(c.settled, "there is ink", boss))
	g.must(b.Move(penEnded, "desk", "", "", boss))
	c.closed = carries(penEnded)
	g.must(b.Reply(c.closed, engine.ReplyYes, "it writes", boss))
	carries(penEnded)

	g.must(b.Create(askEnded, engine.Created{Title: "a lamp", Workflow: "asked", Text: "a lamp", Origin: engine.Origin{Source: "mail", Link: "https://mail.example/1"},
		Code: &engine.Code{Repository: "child", Branch: "lamp", Commit: strings.Repeat("2", 40)}}, boss))
	g.must(b.Move(askEnded, "granted", "", "it burns", boss))
	strays := func(commit string) uint64 {
		return made(b.Strayed([]engine.Past{{Repository: "child", Branch: "main", Commit: commit, Author: "mal", At: time.Now(), Subject: "by hand"}}, satelle))
	}
	c.explained, c.seen = strays("one"), strays("two")
	for _, id := range []string{penEnded, longEnded, askEnded} {
		if it, _, err := b.Item(id); err != nil || !it.Ended {
			g.t.Fatalf("%s is at %s: %v", id, it.Step, err)
		}
	}
}

func (c *penned) forgets() {
	c.t.Helper()
	for _, end := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(c.path("runtime/state.db") + end); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.t.Fatal(err)
		}
	}
}

func (c *penned) keepsAnew() {
	c.t.Helper()
	c.forgets()
	c.ok("status")
}

type tries func(refused string, env []string, args ...string) string

func (c *penned) everyChange(run tries) {
	c.t.Helper()
	do := func(args ...string) string { c.t.Helper(); return run("", c.env, args...) }
	not := func(refused string, args ...string) { c.t.Helper(); run(refused, c.env, args...) }
	as := func(marks ...string) []string { return append(slices.Clone(c.env), marks...) }
	session := as("CLAUDECODE=1")
	n := func(event uint64) string { return fmt.Sprint(event) }
	file := func(name, text string) string {
		path := filepath.Join(c.stage, name)
		c.write(path, text)
		return path
	}
	first := func(out string) string { line, _, _ := strings.Cut(out, "\n"); return line }

	c.edit("workflows/factory.toml", "workflow = \"asked\"\n", "workflow = \"asked\"\ntaken = \"granted\"\ndeclined = \"denied\"\n")
	c.edit("workflows/substrate.toml", `start = "propose"`, "start = \"idea\"\nwaits = \"propose\"")
	c.edit("workflows/substrate.toml", "[steps.propose]", "[steps.idea]\n\n[steps.propose]")
	c.edit("workflows/substrate.toml", "[[route]]", "[[route]]\nfrom = [\"idea\"]\nto = \"propose\"\n\n[[route]]")
	c.edit("satelle.toml", "[people]\nmal = []", `[apply]
workflow = "substrate"
by = ["admin"]
manage = true

[roles]
admin = ["ask", "follow", "see", "change", "answer", "manage"]
owner = []
editor = []

[people]
mal = ["admin"]`)
	c.edit("satelle.toml", `["owner", "editor"]`, `["owner", "editor", "admin"]`)
	c.commit(c.factory, "Who applies")
	do("apply")
	not("only a step of a story in workflow substrate applies a commit", "apply")

	story := file("pen.toml", "title = \"a pen\"\ncategory = \"pen\"\nrepository = \"child\"\ntext = \"a text\"\n")
	id := first(do("story", "new", story))
	do("story", "revise", id, file("ink.toml", "title = \"ink\"\ncategory = \"pen\"\nrepository = \"child\"\ntext = \"more\"\n"))
	not("ended at over", "story", "revise", penEnded, story)
	do("story", "tag", penOne, penEnded, "--add", "blue")
	do("story", "tag", penEnded, "--add", "blue")
	do("story", "contributor", penOne, "add", "mal")
	do("story", "contributor", penEnded, "add", "mal")
	not("mal contributes to "+penEnded+" already", "story", "contributor", penEnded, "add", "mal")
	do("story", "contributor", penEnded, "remove", "mal")

	do("hold", penOne, "--after", penTwo, "it needs the other")
	not("has already ended at over", "hold", penTwo, "--after", penEnded, "it needs the other")
	not("ended at over", "hold", longEnded, "why")
	do("unhold", penOne, "--for", n(c.answered), "go on")
	not("causes nothing", "hold", penOne, "--for", n(c.declined), "why")
	not("there is no message 1 to the orchestrator", "hold", penOne, "--for", "1", "why")
	do("order", penTwo, penOne)
	do("move", penTwo, "over", "it is said")
	not("no route", "move", penTwo, "quay")
	do("move", longEnded, "desk", "once more")

	asks := file("action.toml", toCopy)
	action := do("ask", penOne, asks)
	do("action", "pass", action, "the", "account")
	answer := regexp.MustCompile(`satelle take-back (\d+)`).FindStringSubmatch(do("reply", action, "done", "with the left one"))
	do("take-back", answer[1], "a slip")
	not("answered it first, with done", "reply", n(c.action), "done")
	not("cannot be taken back", "take-back", n(c.reply))
	not("there is no answer 1", "take-back", "1")
	not("is closed: ", "reply", n(c.closed), "no", "it blots")
	do("reply", n(c.open), "yes", "it writes")
	do("answer", penThree, "good", "no", "it blots")
	second := do("ask", penSix, file("allow.toml", "kind = \"allow\"\ntitle = \"Shut it\"\nreason = \"it is open\"\nact = \"shut it\"\ntarget = \"the door\"\nrefused = \"it stays open\"\n"))
	do("action", "withdraw", second, "nobody needs it")
	blocker := do("raise", "blocker", "--story", penOne, "no ink")
	run("", session, "ask", blocker, asks)
	run("", session, "action", "take-back", blocker, "there is some")
	not("the operator is not asked about it", "action", "take-back", blocker, "again")
	do("ask", blocker, asks)
	do("reply", blocker, "done")
	do("action", "resolve", do("raise", "limit", "no paper"), "it came")
	do("finding", "settle", n(c.unchecked), "there is ink")
	not("was answered by", "finding", "settle", n(c.settled), "there is more")
	run("does not judge", as("SATELLE_SESSION=s", "SATELLE_AGENT=reviewer", "SATELLE_ITEM="+penOne), "finding", "new", "found", "a blot")

	do("message", "tell", longEnded, "It is late")
	told := do("message", "tell", penOne, "Hurry")
	run("", session, "begin")
	run("", session, "begin", told)
	run("", session, "leave", told)
	not("is neither", "begin", told)
	do("message", "answer", told, "Soon")
	do("message", "answer", n(c.waiting), "It is here")
	not("was answered by", "message", "answer", n(c.answered), "Again")
	not("was declined by", "message", "decline", n(c.declined), "--affects", "all", "no")
	do("message", "decline", do("message", "tell", penEnded, "Paint it"), "--affects", "the other pens", "too dear")
	if again := do("message", "receive", penEnded, "--way", "mail", "--id", "m-1", "--from", "eve@shop.example", "Thank you"); again != n(c.came) {
		c.t.Errorf("a message that came before is %s, and was %d", again, c.came)
	}
	do("message", "receive", penEnded, "--way", "mail", "--id", "m-2", "--from", "eve@shop.example", "One more thing")
	if taken := do("message", "take", "mail"); !strings.Contains(taken, "You are welcome") {
		c.t.Errorf("this was given out: %s", taken)
	}
	not("came in, and only one that goes out has a state", "message", "sent", n(c.came))
	do("message", "sent", n(c.writes), "--id", "m-3")
	do("message", "delivered", n(c.writes))
	lost := do("message", "write", penEnded, "Which thing?")
	do("message", "take", "mail")
	do("message", "failed", lost, "no such address")
	asked := do("message", "ask", "north", "Which ink?")
	not("is not named under factories", "message", "ask", "south", "Which ink?")
	do("message", "read", asked)
	not("there is no open question", "message", "read", asked)

	handsIn := func(digit string) []string {
		return []string{"--repository", "child", "--branch", "lamp", "--commit", strings.Repeat(digit, 40)}
	}
	script, code := as("SATELLE_ITEM="+penOne), handsIn("1")
	lamp := []string{"request", "--source", "mail", "--link", "https://mail.example/1", "a lamp"}
	for _, again := range []string{do(lamp...), do(append(lamp, handsIn("2")...)...), run("", script, lamp...)} {
		if first(again) != askEnded {
			c.t.Errorf("a request that was raised before is raised as %s", again)
		}
	}
	not("was raised from this before", append(lamp, code...)...)
	do(append([]string{"hand-in", first(do("request", "a bell"))}, code...)...)
	not("ended at granted", append([]string{"hand-in", askEnded}, code...)...)
	not("is no request", append([]string{"hand-in", penEnded}, code...)...)
	ordered := first(run("", script, "request", "a drum"))
	c.keepsAnew()
	if again := first(run("", script, "request", "a drum")); again != ordered {
		c.t.Errorf("the same order of a script raises %s and then %s", ordered, again)
	}
	taken, declined := first(do("request", "--process", "one gate less")), first(do("request", "--process", "no more ink"))
	do("process", "ls")
	do("process", "take", taken, "--reason", "a good idea")
	do("process", "decline", declined, "we need it")
	not("ended at denied", "process", "decline", declined, "we need it")

	do("exception", "begin", "child", "--for", "1h", "the press is down")
	not("satelle exception end WHAT comes first", "exception", "begin", "child", "--for", "1h", "again")
	do("exception", "end", "new plates")
	not("no exception is open", "exception", "end", "again")

	do("explain", n(c.explained), "--story", penEnded, "it was the ink")
	do("explain", n(c.explained), "--meant", "it was a slip")
	do("seen", n(c.seen))
	not("nothing that waits to be seen", "seen", n(c.seen))
	do("start", "release")
	do("setting", "max_stories=2", "it is hot")
	not("max_stories is 2 already", "setting", "max_stories=2", "it is hot")
	do("schedule", "hold", "steer", "a rest")
	do("schedule", "unhold", "steer")
	do("schedule", "start", "steer")
	not("no machine", "machine", "check", "attic")
	not("no machine", "machine", "changed", "attic", penOne, "it has a pen")
	do("machine", "changed", "nut", penOne, "it has a pen")
	not("no machine", "machine", "changed", "nut", penOne, "it has a pen")
	not("has not joined a server", "hand-back")
	not("has not joined a server", "lead", "attic")
	not("is refused: it is for a person at a terminal", "claude", "install", "automode")
}

func (c *penned) notRun(ran map[string]bool) (names []string) {
	for name := range commands {
		if !ran[name] && !slices.Contains(onlyRead, name) && !slices.Contains(wholeLedger, name) && name != "doctor" {
			names = append(names, name)
		}
	}
	return names
}

func called(args []string) string {
	name, _ := resolved(args[0], args[1:])
	return name
}

type outcome struct {
	Args   string
	Code   int
	Said   string
	Events []string
}

func (c *penned) outcomes(before func()) (all []outcome, ran map[string]bool) {
	c.t.Helper()
	store, err := host.OpenStore(c.path("runtime/ledger.db"))
	c.must(err)
	defer store.Close()
	had, err := store.Read(0)
	c.must(err)
	last := uint64(len(had))
	ran = map[string]bool{}
	plain := c.plainly()
	c.everyChange(func(refused string, env []string, args ...string) string {
		c.t.Helper()
		before()
		cmd := c.command(args...)
		cmd.Env = env
		var out, fault bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &fault
		err := cmd.Run()
		if (err != nil) != (cmd.ProcessState.ExitCode() != 0) || refused == "" && err != nil || err == nil && refused != "" || !strings.Contains(fault.String(), refused) {
			c.t.Fatalf("%v: %v, and not %q:\n%s%s", args, err, refused, out.String(), fault.String())
		}
		events, err := store.Read(last)
		c.must(err)
		o := outcome{Args: plain(strings.Join(args, " ")), Code: cmd.ProcessState.ExitCode(), Said: plain(out.String() + "\n" + fault.String())}
		for _, e := range events {
			o.Events = append(o.Events, plain(strings.Join([]string{e.Operation, e.Subject, e.Station, e.Actor, e.ActorKind, e.Session, e.Evidence}, " ")))
		}
		last += uint64(len(events))
		ran[called(args)] = ran[called(args)] || len(events) != 0
		all = append(all, o)
		return strings.TrimSpace(out.String())
	})
	return all, ran
}

var (
	times   = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)?`)
	uuids   = regexp.MustCompile(`\b[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`)
	commits = regexp.MustCompile(`\b[0-9a-f]{12,64}\b`)
	madeIDs = regexp.MustCompile(`\b(sto|tsk|que|exc)_[0-9a-z]+\b`)
)

func (c *penned) plainly() func(string) string {
	order := map[string]string{}
	return func(text string) string {
		text = strings.ReplaceAll(text, filepath.Dir(c.stage), "DIR")
		text = madeIDs.ReplaceAllStringFunc(text, func(id string) string {
			if order[id] == "" {
				order[id] = fmt.Sprintf("item-%d", len(order)+1)
			}
			return order[id]
		})
		return commits.ReplaceAllString(uuids.ReplaceAllString(times.ReplaceAllString(text, "TIME"), "UUID"), "COMMIT")
	}
}

func TestAChangeRecordsPrintsAndRefusesTheSameFromAKeptStateAsFromTheWholeLedger(t *testing.T) {
	t.Parallel()
	whole, kept := newChanged(t), newChanged(t)
	want, ran := whole.outcomes(whole.forgets)
	got, _ := kept.outcomes(kept.keepsAnew)
	if len(got) != len(want) {
		t.Fatalf("%d commands ran from a kept state, and %d from the whole ledger", len(got), len(want))
	}
	for i := range want {
		if a, b := fmt.Sprintf("%+v", got[i]), fmt.Sprintf("%+v", want[i]); a != b {
			t.Errorf("from a kept state\n%s\nand from the whole ledger\n%s", a, b)
		}
	}
	if missing := whole.notRun(ran); !slices.Equal(slices.Sorted(slices.Values(missing)), []string{"finding new", "hand-back", installAutomode, "lead", "machine check", "process ls"}) {
		t.Errorf("no run of these commands recorded something: %q", missing)
	}
}
