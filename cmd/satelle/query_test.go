package main

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type answer struct {
	Version int
	Anew    bool
	Last    json.RawMessage
	Parts   map[string]struct {
		Whole bool
		Rows  []map[string]any
		Gone  []any
	}
}

func (a answer) mark(t *testing.T) (last struct {
	Event uint64
	At    time.Time
}) {
	t.Helper()
	if err := json.Unmarshal(a.Last, &last); err != nil {
		t.Fatal(err)
	}
	return last
}

func (a answer) event(t *testing.T) uint64 { return a.mark(t).Event }

func (a answer) moment(t *testing.T) time.Time { return a.mark(t).At }

func (a answer) row(part, field string, is any) map[string]any {
	for _, r := range a.Parts[part].Rows {
		if reflect.DeepEqual(r[field], is) {
			return r
		}
	}
	return nil
}

func (a answer) of(part, field string) (values []any) {
	for _, r := range a.Parts[part].Rows {
		values = append(values, r[field])
	}
	return values
}

func (w *world) answered(line string) (a answer) {
	w.t.Helper()
	if err := json.Unmarshal([]byte(line), &a); err != nil || strings.Contains(line, "\n") || a.Version != 1 || len(a.Last) == 0 {
		w.t.Fatalf("this is not one answer in one line: %v\n%s", err, line)
	}
	return a
}

func (w *world) query(args ...string) answer {
	w.t.Helper()
	return w.answered(w.ok(append([]string{"query"}, args...)...))
}

func question(parts string) string { return `{"version":1,"parts":{` + parts + `}}` }

func since(a answer, parts string) string {
	return `{"version":1,"after":` + string(a.Last) + `,"parts":{` + parts + `}}`
}

type stream struct {
	*world
	cmd   *exec.Cmd
	lines chan string
}

func (w *world) follows(args ...string) *stream {
	w.t.Helper()
	s := &stream{w, w.command(append([]string{"query"}, args...)...), make(chan string, 1000)}
	out, err := s.cmd.StdoutPipe()
	w.must(err)
	var fault strings.Builder
	s.cmd.Stderr = &fault
	w.must(s.cmd.Start())
	go func() {
		defer close(s.lines)
		for r := bufio.NewReader(out); ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			s.lines <- strings.TrimSuffix(line, "\n")
		}
	}()
	w.t.Cleanup(func() {
		s.cmd.Process.Kill()
		s.cmd.Wait()
		if w.t.Failed() && fault.Len() != 0 {
			w.t.Logf("a stream said %s", fault.String())
		}
	})
	return s
}

func (s *stream) next(what string) answer {
	s.t.Helper()
	select {
	case line, more := <-s.lines:
		if !more {
			s.t.Fatalf("the stream ended before %s", what)
		}
		return s.answered(line)
	case <-time.After(patience):
		s.t.Fatalf("no line says %s", what)
	}
	return answer{}
}

func (s *stream) ends() {
	s.t.Helper()
	select {
	case line, more := <-s.lines:
		if more {
			s.t.Fatalf("a line comes after the last one: %s", line)
		}
	case <-time.After(patience):
		s.t.Fatal("it does not end")
	}
}

func (w *world) asksFor(id, title string) string {
	w.t.Helper()
	file := filepath.Join(w.stage, "decide.toml")
	w.write(file, fmt.Sprintf("kind = \"decide\"\ntitle = %q\nreason = \"both are there\"\n[[options]]\ntitle = \"The first\"\nfollows = \"it is shorter\"\nrecommended = true\n[[options]]\ntitle = \"The second\"\nfollows = \"it is longer\"\n", title))
	env := w.env
	defer func() { w.env = env }()
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	return w.ok("ask", id, file)
}

func (w *world) begins(id string, ago time.Duration) {
	w.t.Helper()
	w.growAt(func() time.Time { return time.Now().Add(-ago) }, func(_ *grown, b *engine.Book) {
		w.must(b.Revise(id, engine.Revision{ID: "made"}, engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}))
		due, err := b.Due()
		w.must(err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Works() })
		if i < 0 {
			w.t.Fatalf("no work of %s is due: %+v", id, due)
		}
		w.must(b.Do(due[i], engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}, "here"))
	})
}

func (w *world) onMachines(machines string) {
	w.t.Helper()
	w.write(w.path("runtime/joined.json"), `{"Server":"http://127.0.0.1:1","Name":"trial","Hosts":[`+machines+`]}`)
}

func TestOneQuestionGetsAllItsPartsAsOfOneMoment(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	done := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("done", done)
	w.until("the release ends", func() bool {
		return len(w.query(question(`"releases":{"where":{"ended":true}}`)).Parts["releases"].Rows) == 1
	})
	w.stop()
	blocked, slow := w.story("Blocked <&>", "a text"), w.story("Under way", "a text")
	w.ok("move", blocked, "blocked", "it", "lacks", "a", "word")
	w.begins(slow, 0)
	action, message := w.asksFor(blocked, "Which of the two?"), w.ok("message", "tell", blocked, "Hold it")
	w.onMachines(`{"id":1,"machine":"desk","this":true,"prime":true,"serves":true},{"id":2,"machine":"attic","gone":true}`)
	before := w.entries("", "")
	asked := question(`"stories":{},"actions":{},"messages":{},"releases":{},"runs":{},"machines":{},"events":{}`)
	got := w.query(asked)
	if len(got.Parts) != 7 || got.event(t) != uint64(len(before)) {
		t.Fatalf("it has %d parts as of event %d, and the ledger has %d events", len(got.Parts), got.event(t), len(before))
	}
	for part, want := range map[string]map[string]any{
		"stories":  {"id": blocked, "title": "Blocked <&>", "workflow": "delivery", "step": "blocked", "parked": true, "ended": false, "on_hold": false, "repository": "child", "reason": "it lacks a word", "tags": []any{}, "trial": ""},
		"actions":  {"item": blocked, "title": "Which of the two?", "kind": "decide", "for": "person", "reason": "both are there"},
		"messages": {"item": blocked, "text": "Hold it", "state": "open", "direction": "in", "to": "orchestrator", "answered": nil},
		"releases": {"queue": "release", "ended": true, "cause": "pass", "step": "done"},
		"runs":     {"item": slow, "step": "backlog", "gate": "story-shape", "attempt": 1.0},
		"machines": {"name": "attic", "gone": true, "this": false, "lacks": []any{}, "agents": []any{}},
		"events":   {"did": "moved", "item": blocked, "reason": "it lacks a word", "actor_kind": "person"},
	} {
		if !got.Parts[part].Whole || !slices.ContainsFunc(got.Parts[part].Rows, func(row map[string]any) bool {
			for name, value := range want {
				if said, given := row[name]; !given || !reflect.DeepEqual(said, value) {
					return false
				}
			}
			return true
		}) {
			t.Errorf("no row of %s says %v: %+v", part, want, got.Parts[part])
		}
	}
	if row := got.row("actions", "item", blocked); len(got.Parts["actions"].Rows) != 1 || fmt.Sprint(row["id"]) != action || len(row["options"].([]any)) != 2 {
		t.Errorf("action %s is given as %v among %v", action, row, got.Parts["actions"].Rows)
	}
	if row := got.Parts["messages"].Rows[0]; fmt.Sprint(row["id"]) != message {
		t.Errorf("message %s is given as %v", message, row)
	}
	if n := len(got.Parts["events"].Rows); n != len(before) {
		t.Errorf("%d events of %d are given", n, len(before))
	}
	cmd := w.command("query")
	cmd.Stdin = strings.NewReader(asked)
	out, err := cmd.Output()
	w.must(err)
	if again := w.answered(strings.TrimSpace(string(out))); !reflect.DeepEqual(again.Parts, got.Parts) {
		t.Errorf("on standard input the same question gets\n%+v\nand not\n%+v", again.Parts, got.Parts)
	}
	if after := w.entries("", ""); len(after) != len(before) {
		t.Errorf("a question has changed the ledger from %d events to %d", len(before), len(after))
	}
}

func TestEachQuestionThatTheHelpOfQueryShowsGetsAnAnswerAsItIsPrinted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	done := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("done", done)
	w.stop()
	help := w.ok("query", "--help")
	first := len(help)
	for _, option := range []string{"--follow", "--wait", "--server", "--parts"} {
		at := strings.Index(help, option)
		if at < 0 {
			t.Fatalf("the help does not name %s:\n%s", option, help)
		}
		first = min(first, at)
	}
	var shown []string
	for _, line := range strings.Split(help[:first], "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "satelle query ") {
			shown = append(shown, line)
		}
	}
	if len(shown) != 3 || strings.Count(help, "satelle query ") != 3 {
		t.Fatalf("before its options the help shows %q:\n%s", shown, help)
	}
	bin := t.TempDir()
	w.must(os.Symlink(w.program, filepath.Join(bin, "satelle")))
	rowsOf := func(line string) []map[string]any {
		cmd := exec.Command("sh", "-c", line)
		cmd.Dir, cmd.Env = w.factory, append(slices.Clone(w.env), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", line, err, out)
		}
		return w.answered(strings.TrimSpace(string(out))).Parts["events"].Rows
	}
	all := w.entries("", "")
	span, newest, single := rowsOf(shown[0]), rowsOf(shown[1]), rowsOf(shown[2])
	if want := min(20, len(all)); len(span) != want || span[0]["id"] != 1.0 || span[want-1]["id"] != float64(want) {
		t.Errorf("the range gets %v", span)
	}
	if last := float64(len(all)); len(newest) != 5 || newest[0]["id"] != last || newest[4]["id"] != last-4 {
		t.Errorf("of %d events the newest are %v", len(all), newest)
	}
	if len(single) == 0 {
		t.Error("no result of a gate is given")
	}
	for _, row := range single {
		evidence, _ := row["evidence"].(map[string]any)
		want := map[string]any{"Verdict": "passed"}
		if gate, has := evidence["Gate"]; has {
			want["Gate"] = gate
		}
		if !reflect.DeepEqual(evidence, want) {
			t.Errorf("the single fields of the evidence are %v", row)
		}
	}
	if !slices.ContainsFunc(single, func(row map[string]any) bool { return row["evidence"].(map[string]any)["Gate"] != nil }) {
		t.Errorf("no result names its gate: %v", single)
	}
}

func TestAnOrchestratorLearnsOfABlockedStoryAWaitingActionOrMessageAnEndedReleaseAndASlowStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	done := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("done", done)
	blocked, slow, fresh := `"stories":{"where":{"parked":true},"give":["title","step","reason","since"],"order":["since"]}`,
		`"runs":{"where":{"since":{"older":"2h"}},"give":["item","step","gate","agent","machine","since"]}`,
		`"releases":{"where":{"ended":true},"give":["queue","step","cause","reason"],"order":["-since"],"most":5}`
	waits := `"actions":{"give":["item","title","for"]},"messages":{"where":{"state":["open","new"]},"give":["item","from","text"]}`
	w.until("the release ends", func() bool { return len(w.query(question(fresh)).Parts["releases"].Rows) == 1 })
	w.stop()
	released := w.query(question(fresh)).Parts["releases"].Rows[0]
	if released["step"] != "done" || released["cause"] != "pass" || released["queue"] != "release" || len(released) != 5 {
		t.Errorf("the ended release is given as %v", released)
	}
	first, second, long, short := w.story("First", "a text"), w.story("Second", "a text"), w.story("Long", "a text"), w.story("Short", "a text")
	if a := w.query(question(blocked + "," + waits)); len(a.Parts["stories"].Rows)+len(a.Parts["actions"].Rows)+len(a.Parts["messages"].Rows) != 0 {
		t.Fatalf("nothing is blocked or waits, and it says %+v", a.Parts)
	}
	w.ok("move", first, "blocked", "no", "word")
	w.ok("move", second, "blocked", "no", "money")
	w.asksFor(second, "Which of the two?")
	answered, open := w.ok("message", "tell", first, "Is it well?"), w.ok("message", "tell", second, "Hold it")
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.ok("message", "answer", answered, "It is")
	note := w.ok("message", "tell", first, "Mind the margin")
	w.env = env
	a := w.query(question(blocked + "," + waits))
	if got := a.of("stories", "reason"); !reflect.DeepEqual(got, []any{"no word", "no money"}) {
		t.Errorf("the blocked stories say %v", got)
	}
	if row := a.row("actions", "item", second); len(a.Parts["actions"].Rows) != 1 || row["for"] != "person" {
		t.Errorf("the actions are %+v", a.Parts["actions"].Rows)
	}
	if rows := a.Parts["messages"].Rows; len(rows) != 1 || fmt.Sprint(rows[0]["id"]) != open || rows[0]["text"] != "Hold it" {
		t.Errorf("the messages that wait are %+v", rows)
	}
	if rows := w.query(question(`"messages":{"where":{"state":"note"},"give":["text"]}`)).Parts["messages"].Rows; len(rows) != 1 || fmt.Sprint(rows[0]["id"]) != note || rows[0]["text"] != "Mind the margin" {
		t.Errorf("the notes of the orchestrator are %+v", rows)
	}
	w.begins(long, 3*time.Hour)
	w.begins(short, time.Hour)
	if a := w.query(question(slow)); !reflect.DeepEqual(a.of("runs", "item"), []any{long}) || a.Parts["runs"].Rows[0]["gate"] != "story-shape" || a.Parts["runs"].Rows[0]["machine"] == "" {
		t.Errorf("what takes too long is %+v", a.Parts["runs"].Rows)
	}
	third := w.story("Third", "a text")
	w.ok("hold", third, "no", "ink")
	w.ok("unhold", third)
	w.ok("move", third, "blocked", "no", "paper")
	paused, moved := w.entries(third, "paused")[0].Sequence, w.entries(third, "moved")[0].Sequence
	some := fmt.Sprintf(`"events":{"where":{"did":["moved","paused"],"id":{"min":%d}},"give":["at","did","item","reason"]}`, paused)
	rows := w.query(question(some)).Parts["events"].Rows
	for _, row := range rows {
		delete(row, "at")
	}
	if want := []map[string]any{
		{"id": float64(paused), "did": "paused", "item": third, "reason": "no ink"},
		{"id": float64(moved), "did": "moved", "item": third, "reason": "no paper"},
	}; !reflect.DeepEqual(rows, want) {
		t.Errorf("the events moved and paused from %d on are %+v, not %+v", paused, rows, want)
	}
}

func TestAStreamGivesTheAnswerAndThenOneLineForEachChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.story("First", "a text")
	s := w.follows("--follow", question(`"stories":{"where":{"parked":true},"give":["title","reason"]},"messages":{"give":["text","state"]}`))
	if a := s.next("the answer"); !a.Parts["stories"].Whole || !a.Parts["messages"].Whole || len(a.Parts["stories"].Rows) != 0 {
		t.Fatalf("at first it says %+v", a)
	}
	second := w.story("Second", "a text")
	w.ok("move", second, "blocked", "no", "money")
	a := s.next("that a story is blocked")
	if row := a.row("stories", "id", second); row["title"] != "Second" || row["reason"] != "no money" || a.Parts["stories"].Whole || len(a.Parts) != 1 {
		t.Errorf("when a story is blocked it says %+v", a)
	}
	w.ok("story", "tag", first, "--add", "later")
	number := w.ok("message", "tell", first, "Hold it")
	if a := s.next("that a message came"); len(a.Parts) != 1 || len(a.Parts["messages"].Rows) != 1 || a.Parts["messages"].Rows[0]["text"] != "Hold it" || fmt.Sprint(a.event(t)) != number {
		t.Errorf("after a change that was not asked for and a message it says %+v", a)
	}
	w.ok("move", second, "backlog", "it", "came")
	if a := s.next("that the story is free"); !reflect.DeepEqual(a.Parts["stories"].Gone, []any{second}) || len(a.Parts["stories"].Rows) != 0 {
		t.Errorf("when the story is no longer blocked it says %+v", a)
	}
	w.must(s.cmd.Process.Signal(ends[0]))
	s.ends()
	if err := s.cmd.Wait(); err != nil {
		t.Errorf("a stream that is ended says %v", err)
	}
}

func TestAWaitEndsWithTheFirstChangeOrWhenItsTimeIsOver(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	parked := `"stories":{"where":{"parked":true},"give":["reason"]}`
	first, second := w.story("First", "a text"), w.story("Second", "a text")
	was := w.query(question(parked))
	w.ok("move", first, "blocked", "no", "word")
	a := w.query("--wait", "1h", since(was, parked))
	if a.row("stories", "id", first)["reason"] != "no word" || a.Parts["stories"].Whole {
		t.Errorf("of a change that was there before the wait it says %+v", a)
	}
	s := w.follows("--wait", "1h", since(a, parked))
	w.ok("story", "tag", second, "--add", "later")
	w.ok("move", second, "blocked", "no", "money")
	if a := s.next("that the second is blocked"); len(a.Parts["stories"].Rows) != 1 || a.row("stories", "id", second)["reason"] != "no money" {
		t.Errorf("of the first change that fits it says %+v", a)
	}
	s.ends()
	w.must(s.cmd.Wait())
	last := w.query(question(parked))
	over := w.query("--wait", "2s", since(last, parked))
	if len(over.Parts) != 0 || over.event(t) != last.event(t) || over.moment(t).Sub(last.moment(t)) < 2*time.Second {
		t.Errorf("when nothing changes in its time it says %+v at %s, and it goes on from %s", over, over.moment(t), last.moment(t))
	}
	if now := w.query("--wait", "1s", question(parked)); len(now.Parts) != 0 {
		t.Errorf("without an event to go on from it does not count from now: %+v", now)
	}
}

func (s *stream) until(what string, done func(answer) bool) (all []answer) {
	s.t.Helper()
	for {
		a := s.next(what)
		if all = append(all, a); done(a) {
			return all
		}
	}
}

func TestAStreamThatWasKilledGoesOnWithAllThatCameSince(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := w.story("First", "a text"), w.story("Second", "a text")
	parts := `"stories":{"where":{"parked":true},"give":["title","reason"]},"events":{"where":{"item":["` + first + `","` + second + `"]},"give":["did","item"]}`
	whole, cut := w.follows("--follow", question(parts)), w.follows("--follow", question(parts))
	whole.next("the answer")
	cut.next("the answer")
	w.ok("move", first, "blocked", "no", "word")
	moved := func(a answer) bool { return a.row("events", "did", "moved") != nil }
	before := cut.until("that the first moved", moved)
	w.must(cut.cmd.Process.Kill())
	w.ok("move", first, "backlog", "it", "came")
	w.ok("story", "tag", second, "--add", "later")
	w.ok("move", second, "blocked", "no", "money")
	w.ok("move", second, "backlog", "it", "came")
	w.ok("story", "tag", first, "--add", "last")
	again := w.follows("--follow", since(before[len(before)-1], parts))
	w.ok("story", "tag", second, "--add", "end")
	end := w.query(question(`"events":{"order":["-id"],"most":1}`)).event(t)
	last := func(a answer) bool { return a.event(t) == end }
	want, got := whole.until("the last event", last), slices.Concat(before, again.until("the last event", last))
	plain := func(all []answer) (texts []string) {
		for _, a := range all {
			text, err := json.Marshal(a.Parts)
			w.must(err)
			texts = append(texts, fmt.Sprintf("%d %s", a.event(t), text))
		}
		return texts
	}
	if !slices.Equal(plain(got), plain(want)) {
		t.Errorf("a stream that was killed and one that goes on from it say\n%s\nand one that was not killed\n%s", strings.Join(plain(got), "\n"), strings.Join(plain(want), "\n"))
	}
	if !slices.ContainsFunc(got, func(a answer) bool { return a.row("stories", "reason", "no money") != nil }) {
		t.Error("a story that was blocked and freed in between is not told")
	}
	if n := len(want); n < 6 {
		t.Errorf("only %d lines came", n)
	}
}

func TestEachAnswerHasTheSameBytesAsOneThatIsPutTogetherWhole(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, "satelle.toml", "[people]", `[roles]
user = ["ask", "follow"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]

[people]
boss = ["admin"]`, "satelle.toml", fmt.Sprintf("%q = [\"owner\", \"editor\"]\n", u.Username), "")
	ids := []string{"sto_own", "sto_other", "sto_mine"}
	titleOf := func(id string) string { return "<" + id + "> & \u2028 é\vthe\fend" }
	w.grow(func(g *grown, b *engine.Book) {
		g.must(b.Member(staff.Joined, staff.Membership{Who: u.Username, Role: "user"}, engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}))
		for _, id := range ids {
			by := g.by
			if id == "sto_other" {
				by = engine.Actor{Name: "boss", Kind: ledger.KindPerson}
			}
			g.must(b.Create(id, engine.Created{Title: titleOf(id), Text: "a text", Repository: "child"}, by))
		}
		for i, at := range []string{"05Z", "05.5Z", "05.25Z", "04Z", "05.50Z", "05Z", "06Z", "05.123456789Z"} {
			g.events = ledger.Append(g.events, ledger.Event{At: "2026-01-02T03:04:" + at, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: []string{engine.OpTagged, "host.checked"}[i/2%2],
				Subject: ids[i%3], Station: "draft", Evidence: "{\"Added\":[\"red\"],\"Reason\":\"<a> & \u2028 \\\"said\\\" é\\nmore " + strings.Repeat("x", i) + "\"}"})
		}
	})
	w.ok("message", "tell", "sto_own", "Hold <it> & wait")
	store, err := factory.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	events, err := store.Read(0)
	w.must(errors.Join(err, store.Close()))
	type given struct {
		ID       uint64          `json:"id"`
		At       time.Time       `json:"at"`
		Actor    string          `json:"actor"`
		Did      string          `json:"did"`
		Item     string          `json:"item"`
		Evidence json.RawMessage `json:"evidence"`
	}
	at := func(e ledger.Event) time.Time {
		at, err := time.Parse(time.RFC3339Nano, e.At)
		w.must(err)
		return at.UTC()
	}
	type story struct {
		ID         string    `json:"id"`
		Title      string    `json:"title"`
		Workflow   string    `json:"workflow"`
		Step       string    `json:"step"`
		Tags       []string  `json:"tags"`
		Repository string    `json:"repository"`
		Since      time.Time `json:"since"`
		RaisedBy   string    `json:"raised_by"`
	}
	type message struct {
		ID    uint64    `json:"id"`
		Item  string    `json:"item"`
		Title string    `json:"title"`
		From  string    `json:"from"`
		At    time.Time `json:"at"`
		Text  string    `json:"text"`
		State string    `json:"state"`
	}
	encoded := func(v any) json.RawMessage {
		var text bytes.Buffer
		encoder := json.NewEncoder(&text)
		encoder.SetEscapeHTML(false)
		w.must(encoder.Encode(v))
		return text.Bytes()
	}
	tags := map[string][]string{"sto_own": {"red"}, "sto_other": {"red", "red"}, "sto_mine": {"red"}}
	commit := strings.TrimSpace(w.git(w.factory, "rev-parse", "HEAD"))
	last := events[len(events)-1]
	did := func(e ledger.Event) string { return strings.TrimPrefix(e.Operation, "engine.") }
	byID := func(a, b ledger.Event) int { return cmp.Compare(a.Sequence, b.Sequence) }
	orders := []struct {
		asks string
		most int
		by   func(a, b ledger.Event) int
	}{
		{``, 0, byID},
		{`,"order":["id"]`, 0, byID},
		{`,"order":["-id"]`, 0, func(a, b ledger.Event) int { return byID(b, a) }},
		{`,"order":["-id"],"most":3`, 3, func(a, b ledger.Event) int { return byID(b, a) }},
		{`,"order":["at"]`, 0, func(a, b ledger.Event) int { return at(a).Compare(at(b)) }},
		{`,"order":["at"],"most":4`, 4, func(a, b ledger.Event) int { return at(a).Compare(at(b)) }},
		{`,"order":["-at"]`, 0, func(a, b ledger.Event) int { return at(b).Compare(at(a)) }},
		{`,"order":["did","-id"]`, 0, func(a, b ledger.Event) int { return cmp.Or(strings.Compare(did(a), did(b)), byID(b, a)) }},
	}
	same := func(who string, args []string, want string) {
		t.Helper()
		got, err := w.command(args...).Output()
		w.must(err)
		if string(got) != want {
			t.Errorf("for %s %q prints\n%s\nand put together whole\n%s", who, args, got, want)
		}
	}
	person := w.env
	for _, c := range []struct {
		who, more string
		env       []string
		sees      func(subject string) bool
	}{
		{"a session", `"machines":{},`, append(slices.Clone(person), "CLAUDECODE=1"), func(string) bool { return true }},
		{"a person", "", person, func(subject string) bool { return subject == "sto_own" || subject == "sto_mine" }},
	} {
		w.env = c.env
		var stories []json.RawMessage
		var listed []row
		for _, e := range events {
			if e.Operation == engine.OpCreated && c.sees(e.Subject) {
				id := e.Subject
				stories = append(stories, encoded(story{id, titleOf(id), "delivery", "backlog", tags[id], "child", at(e), e.Actor}))
				listed = append(listed, row{ID: id, Title: titleOf(id), Workflow: "delivery", Step: "backlog", Tags: tags[id], Repository: "child", Commit: commit, Source: "the terminal", SourceName: e.Actor})
			}
		}
		for _, o := range orders {
			seen := slices.DeleteFunc(slices.Clone(events), func(e ledger.Event) bool { return !c.sees(e.Subject) })
			slices.SortStableFunc(seen, o.by)
			if o.most != 0 {
				seen = seen[:o.most]
			}
			rows := []json.RawMessage{}
			for _, e := range seen {
				rows = append(rows, encoded(given{e.Sequence, at(e), e.Actor, did(e), e.Subject, json.RawMessage(e.Evidence)}))
			}
			got, err := w.command("query", question(`"stories":{"give":["title","workflow","step","tags","repository","since","raised_by"]},`+c.more+`"messages":{"give":["item","title","from","at","text","state"]},"events":{"give":["at","actor","did","item","evidence"]`+o.asks+`}`)).Output()
			w.must(err)
			var said query.Line
			w.must(json.Unmarshal(got, &said))
			whole := query.Line{Version: 1, Last: query.Mark{Event: last.Sequence, Hash: last.Hash, At: said.Last.At}, Parts: map[string]query.Given{
				"stories":  {Whole: true, Rows: stories},
				"messages": {Whole: true, Rows: []json.RawMessage{encoded(message{last.Sequence, "sto_own", titleOf("sto_own"), last.Actor, at(last), "Hold <it> & wait", "open"})}},
				"events":   {Whole: true, Rows: rows},
			}}
			if c.more != "" {
				whole.Last.Rest = fmt.Sprintf("%.8x", sha256.Sum256(nil))
				whole.Parts["machines"] = query.Given{Whole: true, Rows: []json.RawMessage{}}
			}
			want, err := whole.JSON()
			w.must(err)
			if !bytes.Equal(got, want) {
				t.Errorf("for %s with %q the answer is\n%s\nand put together whole\n%s", c.who, o.asks, got, want)
			}
		}
		var text bytes.Buffer
		whole := call{out: &text}
		said := func() string {
			defer text.Reset()
			return text.String()
		}
		of := entries(slices.DeleteFunc(slices.Clone(events), func(e ledger.Event) bool { return e.Subject != "sto_own" }))
		w.must(whole.encode(of))
		same(c.who, []string{"log", "sto_own", "--json"}, said())
		whole.entries(of, othersIn(of, nil))
		same(c.who, []string{"log", "sto_own"}, said())
		w.must(whole.encode(listed))
		same(c.who, []string{"story", "ls", "--json"}, said())
		var lines [][]string
		for _, r := range listed {
			lines = append(lines, []string{r.ID, r.Workflow, r.Step, r.Repository, r.name(), r.trial(), r.news()})
		}
		whole.table(lines)
		same(c.who, []string{"story", "ls"}, said())
	}
}
