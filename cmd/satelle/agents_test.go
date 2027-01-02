package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func TestAnAgentThatMisbehavesEndsWhereTheWorkflowSaysWhileAnotherStoryFinishes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", `limit = "60s"`, `limit = "8s"`, "machines.toml", "max_stories = 4", "max_stories = 8",
		"workflows/delivery.toml", `writes = ["**"]`, `writes = ["parts", "tests/*.sh"]`)
	well := w.story("Part well", part("well", "2", "2"))
	reasons := map[string]string{
		"ask":         "claude refused what the agent asked to do: Bash curl example.com",
		"hang":        "claude was stopped: the limit of 8s for one session ran out",
		"outside":     "the agent wrote outside what the step lets it write, and that was undone: locked/file",
		"silent":      "claude ended with no verdict that can be read",
		"outside-ask": "claude refused what the agent asked to do: Bash curl example.com (the step needs it); the agent wrote outside what the step lets it write, and that was undone: locked/file",
	}
	ids := map[string]string{}
	for how := range reasons {
		ids[how] = w.story("Part "+how, part(how, "1", "1")+"\nbehave "+how)
	}
	w.serve()
	w.at("done", well)
	for how, reason := range reasons {
		w.at("blocked", ids[how])
		lines := w.status().Person
		i := slices.IndexFunc(lines, func(l factory.Line) bool { return l.Item == ids[how] })
		if i < 0 || !strings.Contains(lines[i].What, reason) || lines[i].Do != "move "+ids[how]+" STEP" {
			t.Errorf("status does not say why %s stopped: %+v", how, lines)
		}
		if text := w.ok("status"); !strings.Contains(text, reason) {
			t.Errorf("status does not hold %q:\n%s", reason, text)
		}
		want := []string{"plan", "code", "blocked"}
		if how == "outside" {
			want = []string{"plan", "code", "code", "code", "blocked"}
		}
		if got := w.moves(ids[how]); !slices.Equal(got, want) {
			t.Errorf("%s went %v", how, got)
		}
		if files := w.git(w.child, "ls-tree", "-r", "--name-only", "satelle/"+ids[how]); strings.Contains(files, "locked") {
			t.Errorf("the branch keeps what was written outside:\n%s", files)
		}
		asked := 0
		if how == "silent" {
			asked = 1
		}
		if n := strings.Count(w.read("notes"), "again claude "+ids[how]+" "); n != asked {
			t.Errorf("the session of %s was asked again %d times", how, n)
		}
	}
	w.stop()
}

func TestAReviewerThatEndsWithoutAVerdictIsAskedAgainBeforeTheStoryStops(t *testing.T) {
	t.Parallel()
	const reason = "grok ended with no verdict that can be read"
	w := newWorld(t)
	reviewed := func(id string, second engine.Verdict) {
		t.Helper()
		var all []engine.Result
		for _, e := range w.entries(id, "finished") {
			var r engine.Result
			w.must(json.Unmarshal(e.Evidence, &r))
			if r.Gate == "plan-review" {
				all = append(all, r)
			}
		}
		if len(all) != 2 || all[0].Verdict != engine.Cannot || all[0].Reason != reason || all[1].Verdict != second ||
			all[0].Session == "" || all[1].Session == "" || all[0].Session == all[1].Session || all[0].Revision != all[1].Revision {
			t.Errorf("the log holds the reviews %+v", all)
		}
		for _, r := range all {
			want := 0
			if r.Verdict == engine.Cannot {
				want = 1
			}
			if n := strings.Count(w.read("notes"), "again grok "+id+" "+r.Session+"\n"); n != want {
				t.Errorf("session %s was asked again %d times", r.Session, n)
			}
		}
	}
	w.write(filepath.Join(w.stage, "verdicts-plan-review"), "unsure all good\n")
	once := w.story("Part once", part("once", "2", "2"))
	w.serve()
	w.at("done", once)
	if went := w.moves(once); slices.Contains(went, "blocked") {
		t.Errorf("it went %v", went)
	}
	reviewed(once, engine.Passed)
	w.write(filepath.Join(w.stage, "verdicts-plan-review"), "unsure all good\nunsure all good\n")
	twice := w.story("Part twice", part("twice", "2", "2"))
	w.at("blocked", twice)
	reviewed(twice, engine.Cannot)
	if text := w.ok("status"); !strings.Contains(text, reason) {
		t.Errorf("status does not say why it stopped:\n%s", text)
	}
	w.stop()
}

func TestWorkAndReviewsByAgyEndWithAVerdictAndTheLedgerNamesWhatWasRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "program = \"claude\"\nmodel = \"coder-model\"", "program = \"agy\"\nmodel = \"coder-model\"",
		"agents.toml", `program = "grok"`, `program = "agy"`)
	w.write(filepath.Join(w.child, ".hidden"), "x\n")
	w.commit(w.child, "A hidden file")
	made := w.story("Part made", part("made", "2", "2")+"\nbehave carry-on")
	dropped := w.story("Part dropped", part("dropped", "2", "2"))
	w.ok("move", dropped, "cancelled", made+" does it")
	w.serve()
	w.at("done", made)
	w.at("cancelled", dropped)
	judged := func(id, step, gate string, refused ...string) (session string) {
		t.Helper()
		found := false
		for _, e := range w.entries(id, "finished") {
			var r engine.Result
			w.must(json.Unmarshal(e.Evidence, &r))
			if r.Gate != gate || gate == "" && e.Step != step {
				continue
			}
			found, session = true, r.Session
			if r.Verdict != engine.Passed || strings.Contains(r.Reason, "refused") || !slices.Equal(r.Refused, refused) {
				t.Errorf("%s at %s, gate %q: %+v", id, step, gate, r)
			}
		}
		if !found {
			t.Errorf("%s has no result at %s, gate %q", id, step, gate)
		}
		return session
	}
	judged(made, "code", "", "read_url example.com", "command curl example.com")
	reviewer := "sessions/" + judged(dropped, "", "cancel-review", "read_url example.com")
	if listed := w.read(reviewer + ".listing"); !strings.Contains(listed, ".hidden\n") || !strings.Contains(listed, "parts/\n") {
		t.Errorf("the reviewer listed the checkout with the command it was told, and got\n%s", listed)
	}
	args := w.read(reviewer + ".args")
	if strings.Contains(args, w.child) || !regexp.MustCompile(`"read_file\([^)"]*/runtime/sessions/[^/)"]+\)"`).MatchString(args) {
		t.Errorf("the reviewer may read the repository of the machine, or not the folder of its run:\n%s", args)
	}
	logs, err := filepath.Glob(w.path("runtime/sessions/*/output.log"))
	w.must(err)
	all := ""
	for _, log := range logs {
		data, err := os.ReadFile(log)
		w.must(err)
		all += string(data)
	}
	for _, asked := range []string{`"ERROR".*/checkout/\.git"`, `"DONE".*/checkout/\.hidden"`, `"ERROR".*/checkout/missing"`, `"DONE".*/work/` + made + `/\.git"`, `"DONE".*/child/\.git/worktrees/[^/"]*/HEAD"`} {
		if !regexp.MustCompile(asked).MatchString(all) {
			t.Errorf("no session asked for %s", asked)
		}
	}
	w.stop()
}

func TestAnAgentOnAgyRunsTheCommandsOfItsStepAndRaisesABlockerWhereItsSandboxHidesTheFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "program = \"claude\"\nmodel = \"coder-model\"", "program = \"agy\"\nmodel = \"coder-model\"")
	w.script(w.path("scripts/tells"), "echo \"was given $1\"\ncat \"${0%/*}/beside\"\nexit 7")
	w.write(w.path("scripts/beside"), "lies beside it\n")
	w.script(w.path("scripts/stops"), `"$SATELLE" raise blocker "No quill"`)
	w.edit("workflows/delivery.toml", `commands = ["build", "vet", "test"]`, `commands = ["build", "vet", "test", "tells", "stops"]`)
	w.commit(w.factory, "Two commands")
	w.ok("apply")
	pause := filepath.Join(w.stage, "pause-raised")
	w.write(pause, "")
	w.write(filepath.Join(w.stage, "does-code"), `
for way in as_told inside; do
	{ $way step-tells 'two words'; echo "ended with $?"; } > "$STAGE/$way" 2>&1
done
as_told step-stops > "$STAGE/raised.part" 2>&1
mv "$STAGE/raised.part" "$STAGE/raised"
while test -e "$STAGE/pause-raised"; do sleep 0.1; done
`)
	id := w.story("Part stopped", part("stopped", "2", "2"))
	w.serve()
	w.until("the agent was told", func() bool { _, err := os.Stat(filepath.Join(w.stage, "raised")); return err == nil })
	for _, way := range []string{"as_told", "inside"} {
		if said := w.read(way); said != "was given two words\nlies beside it\nended with 7\n" {
			t.Errorf("a command that was run %s gave\n%s", way, said)
		}
	}
	action := strings.TrimSpace(w.read("raised"))
	if !regexp.MustCompile(`^\d+$`).MatchString(action) {
		t.Fatalf("the agent was told %q", action)
	}
	w.says(w.ok("status"), action+` +orchestrator +blocker: No quill +\d+[sm]\n`, `    stops `+id+`\n    raised by coder at step code of `+id+`, `)
	w.must(os.Remove(pause))
	w.stop()
}

func TestAReviewerReadsTheItemItJudgesAndAnotherOneWithTheCommandsItIsTold(t *testing.T) {
	t.Parallel()
	const variable, private = "SATELLE_AGENT_SIGNIN_KEY", "a-key-that-serve-withholds"
	for _, reviewer := range []string{"claude", "grok", "agy"} {
		t.Run(reviewer, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "agents.toml", `program = "grok"`, `program = "`+reviewer+`"`,
				"workflows/factory.toml", `review = "plan-review"`, "review = \"plan-review\"\nsatelle = true")
			server := newCloud(t)
			server.items["sto_far"] = cloud.FoundItem{Factories: []cloud.ItemIn{farItem("north")}}
			w.ok("login", server.URL)
			w.ok("join", "--as", "lead", "--no-service")
			signIns, err := filepath.Glob(filepath.Join(w.stage, ".config/satelle/sign-ins/*.json"))
			w.must(err)
			if len(signIns) != 1 {
				t.Fatalf("the machine keeps the sign-ins %q", signIns)
			}
			var signIn struct{ Token string }
			data, err := os.ReadFile(signIns[0])
			w.must(err)
			w.must(json.Unmarshal(data, &signIn))
			if signIn.Token == "" {
				t.Fatal("the machine keeps no token")
			}
			w.env = append(w.env, variable+"="+private)
			first := w.story("Part first", part("first", "2", "2"))
			w.serve()
			w.at("done", first)
			second := w.story("Part second", part("second", "2", "2")+"\nreads "+first+" sto_far sto_none")
			w.at("done", second)
			w.stop()
			for read, holds := range map[string][]string{
				first + "-show":  {"The child needs the part first.", "plan-review finds nothing wrong", "finished unit passed", "ended with 0\n"},
				first + "-log":   {"plan-review finds nothing wrong", "finished unit passed", "ended with 0\n"},
				second + "-show": {"The child needs the part second.", "plan is done", "finished story-shape passed", "ended with 0\n"},
				second + "-log":  {"plan is done", "finished story-shape passed", "ended with 0\n"},
				"sto_far-show":   {"north", "Ode to rain", "It pours.", "it is worthy", "raised for the rain", "ended with 0\n"},
				"sto_far-log":    {"north", "Ode to rain", "raised for the rain", "ended with 0\n"},
				"sto_none-show":  {"there is no item sto_none in this factory, nor in another one", "ended with 1\n"},
				"sto_none-log":   {"there is no item sto_none in this factory, nor in another one", "ended with 1\n"},
			} {
				said := w.read("read-" + second + "-" + read)
				for _, want := range holds {
					if !strings.Contains(said, want) || strings.Contains(said, signIn.Token) {
						t.Errorf("what the reviewer read of %s holds the sign-in, or does not hold %q:\n%s", read, want, said)
					}
				}
			}
			if log := w.ok("log", "--json"); strings.Contains(log, signIn.Token) || strings.Contains(log, "Ode to rain") {
				t.Errorf("the ledger holds the sign-in, or the item of another factory:\n%s", log)
			}
			logged, environments := false, 0
			for _, dir := range []string{w.path("runtime/sessions"), filepath.Join(w.stage, "sessions")} {
				w.must(filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
					if err != nil || !d.Type().IsRegular() {
						return err
					}
					data, err := os.ReadFile(path)
					if bytes.Contains(data, []byte(variable)) || bytes.Contains(data, []byte(private)) || bytes.Contains(data, []byte(signIn.Token)) {
						t.Errorf("%s holds the sign-in", path)
					}
					logged = logged || d.Name() == "output.log" && bytes.Contains(data, []byte("there is no item sto_none"))
					if strings.HasSuffix(path, ".env") {
						environments++
					}
					return err
				}))
			}
			if !logged || environments != 2 {
				t.Errorf("a log of a session holds what was read: %v, and %d environments were written", logged, environments)
			}
		})
	}
}

func TestAReviewerWritesWhatItFoundAndTheLogShowsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", `review = "plan-review"`, "review = \"plan-review\"\nsatelle = true")
	w.write(filepath.Join(w.stage, "action.toml"), "title = \"other words\"\n")
	w.write(filepath.Join(w.stage, "does-planplan-review"), `
"$SATELLE" finding new found 'AC1 has no test' > "$STAGE/found" 2>&1 || true
"$SATELLE" finding new unchecked 'no disk to try it on' > "$STAGE/unchecked" 2>&1 || true
{
	"$SATELLE" move "$item" cancelled || true
	"$SATELLE" hold "$item" later || true
	"$SATELLE" story revise "$item" "$STAGE/action.toml" || true
	"$SATELLE" answer "$item" owner yes sure || true
	"$SATELLE" reply 1 done || true
	"$SATELLE" action pass 1 good || true
	"$SATELLE" finding settle "$(cat "$STAGE/unchecked")" 'it holds' || true
	"$SATELLE" setting max_stories=9 more || true
	"$SATELLE" apply || true
} > "$STAGE/tried" 2>&1
`)
	id := w.story("Part judged", part("judged", "2", "2"))
	w.serve()
	w.at("done", id)
	tried := w.read("tried")
	for _, act := range []string{"move", "hold", "story revise", "answer", "reply", "action pass", "finding settle", "setting", "apply"} {
		if !strings.Contains("\n"+tried, "\nsatelle: "+act+" is refused: this is an agent's session") {
			t.Errorf("%s was not refused to a reviewer:\n%s", act, tried)
		}
	}
	var shown struct{ Ledger []entry }
	w.json(&shown, "story", "show", id)
	logged := w.entries(id, engine.OpFinding)
	written := slices.DeleteFunc(shown.Ledger, func(e entry) bool { return e.Did != engine.OpFinding })
	if len(logged) != 2 || len(written) != 2 {
		t.Fatalf("the log holds %+v and the story %+v", logged, written)
	}
	for i, want := range []engine.Finding{{Kind: "found", Text: "AC1 has no test"}, {Kind: "unchecked", Text: "no disk to try it on"}} {
		number := strings.TrimSpace(w.read(want.Kind))
		for _, e := range []entry{logged[i], written[i]} {
			var got engine.Finding
			w.must(json.Unmarshal(e.Evidence, &got))
			want.Agent, want.Gate, want.Session, want.Revision = "reviewer", "plan-review", got.Session, got.Revision
			if fmt.Sprint(e.Sequence) != number || got != want || got.Session == "" || got.Revision == "" {
				t.Errorf("the reviewer was told %q, and the entry is %d %+v", number, e.Sequence, got)
			}
			for _, text := range []string{w.ok("story", "show", id), w.ok("log", id)} {
				w.says(text, number+` .*reviewer.* wrote `+want.Kind+` at gate plan-review in session `+got.Session+` on revision `+got.Revision+` +`+want.Text)
			}
		}
	}
	if answers := w.entries(id, engine.OpFindingSettled); len(answers) != 0 {
		t.Errorf("a review answered its own entry: %+v", answers)
	}
	if n := len(w.entries(id, "asked")) + len(w.entries(id, "requested")); n != 0 {
		t.Errorf("the entries asked for %d actions or moves", n)
	}
	w.stop()
}

func TestAnAgentCannotAnswerForAPersonOrReportThroughTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	asked := w.story("Part asked", part("asked", "2", "2"), `repository = "child"`, `tags = ["risk:high"]`)
	w.serve()
	w.until("the owner is asked", func() bool { return len(w.status().Person) == 1 })
	id := w.story("Part meddled", part("meddled", "2", "2")+"\nbehave meddle\nmove cancelled\ngate owner")
	w.until("the agent has tried", func() bool { return w.items()[id].Step == "approved" || w.items()[id].Step == "done" })
	said := w.read("meddled")
	for _, act := range []string{"answer", "move", "apply", "ask", "reply"} {
		if !strings.Contains(said, act+" is refused: this is an agent's session") {
			t.Errorf("%s was not refused to an agent:\n%s", act, said)
		}
	}
	if n := strings.Count(said, "answer is refused"); n != 3 || strings.Count(said, "\n") != 7 {
		t.Errorf("an answer without the marks of the session was refused %d times of 3:\n%s", n, said)
	}
	if n := len(w.entries(id, "requested")); n != 0 {
		t.Errorf("the agent asked for %d moves", n)
	}
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("gate owner is for the person owner to answer, and claude is not", "answer", asked, "owner", "yes", "sure")
	w.env = env
	w.ok("answer", asked, "owner", "yes", "I looked at it")
	w.at("done", asked, id)
	w.stop()
}

func TestTheAgentIsToldTheSkillTheStoryTheEvidenceAndTheFacts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part told", part("told", "9", "2"))
	w.serve()
	w.at("done", id)
	prompts, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	second := false
	for _, file := range prompts {
		text := w.read("sessions/" + filepath.Base(file))
		if !strings.Contains(text, "- item: "+id) || !strings.Contains(text, "The child needs the part told.") {
			t.Errorf("%s", text)
		}
		if strings.HasPrefix(text, "Build what the story asks for, with its tests.") && strings.Contains(text, "gate unit failed") &&
			strings.Contains(text, "tests/told.sh fails") && strings.Contains(text, "- commands that may be run: step-build, step-vet, step-test\n") {
			second = true
		}
	}
	if len(prompts) != 5 || !second {
		t.Fatalf("%d prompts, and none tells the coder why the story came back", len(prompts))
	}
	for _, line := range strings.Split(w.read("notes"), "\n") {
		if strings.HasPrefix(line, "session grok") && !strings.HasSuffix(line, "/start") {
			t.Errorf("a reviewer did not work in the empty folder of its run: %s", line)
		}
		if strings.HasPrefix(line, "session claude") && !strings.HasSuffix(line, "/work/"+id) {
			t.Errorf("the coder did not work in the worktree: %s", line)
		}
	}
	w.stop()
}

func TestTheNextRunIsNotToldTheWrongCallOfTheRunBefore(t *testing.T) {
	t.Parallel()
	const call, missed, other = "/wrong/scripts/vet ./parts", "the command /wrong/scripts/vet is not there", "the disk of the child is full"
	const gates = `gates = [["scope", "vet"]]`
	for _, c := range []struct {
		name, stuck string
		parked      bool
	}{{"at once", "\nstuck = \"code\"", false}, {"after a parked step", "", true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "workflows/delivery.toml", gates, gates+c.stuck)
			w.write(filepath.Join(w.stage, "does-code"), `
if test -e "$STAGE/first-$item"; then
	printf '{"type":"result","session_id":"%s","structured_output":%s}\n' "$id" "$(cat "$STAGE/first-$item")"
	rm "$STAGE/first-$item"
	exit 0
fi
`)
			reasons := map[string]string{}
			for reason, wrong := range map[string]string{missed: call, other: ""} {
				id := w.story("Part told", part(fmt.Sprintf("told%d", len(reasons)), "2", "2"))
				said, err := json.Marshal(map[string]string{"verdict": "cannot", "reason": reason, "missed": wrong})
				w.must(err)
				w.write(filepath.Join(w.stage, "first-"+id), string(said))
				reasons[id] = reason
			}
			w.serve()
			for id, reason := range reasons {
				if c.parked {
					w.at("blocked", id)
					w.ok("move", id, "code", "go on")
				}
				w.at("done", id)
				var runs []engine.Action
				for _, e := range w.entries(id, "started") {
					var a engine.Action
					w.must(json.Unmarshal(e.Evidence, &a))
					if e.Step == "code" && a.Gate == "" {
						runs = append(runs, a)
					}
				}
				if len(runs) != 2 {
					t.Fatalf("%d runs of the step", len(runs))
				}
				prompt, evidence := w.read("sessions/"+runs[1].Session+".prompt"), strings.Join(runs[1].Evidence, "\n")
				if !strings.Contains(prompt, "- item: "+id) {
					t.Fatalf("the second run has the prompt %q", prompt)
				}
				for _, told := range []string{prompt, evidence} {
					if strings.Contains(told, reason) != (reason == other) || strings.Contains(told, "/wrong/scripts") {
						t.Errorf("after %q the next run is told\n%s", reason, told)
					}
				}
				kept := slices.ContainsFunc(w.entries(id, "finished"), func(e entry) bool {
					var r engine.Result
					w.must(json.Unmarshal(e.Evidence, &r))
					return r.Verdict == engine.Cannot && r.Reason == reason && (r.Missed == call) == (reason == missed)
				})
				if log := w.ok("log", id); !kept || !strings.Contains(log, reason) {
					t.Errorf("the ledger keeps the result: %t, and the log says\n%s", kept, log)
				}
			}
			w.stop()
		})
	}
}

func TestTwoStoriesAtOnceOnAMachineOfTwoAndNeverThree(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 2")
	var ids []string
	for _, name := range []string{"a", "b", "c", "d"} {
		ids = append(ids, w.story("Part "+name, part(name, "1", "1")+"\npause 0.4"))
	}
	w.serve()
	w.until("one waits for room", func() bool {
		return strings.Contains(w.ok("status"), "\n    this machine works on 2 of 2 items\n") &&
			slices.ContainsFunc(w.status().Places, func(l factory.Line) bool { return l.What == "this machine works on 2 of 2 items" })
	})
	w.at("done", ids...)
	most := 0
	open := map[string]int{}
	for line := range strings.Lines(w.read("notes")) {
		f := strings.Fields(line)
		switch f[0] {
		case "begin":
			open[f[1]]++
		case "end":
			if open[f[1]]--; open[f[1]] == 0 {
				delete(open, f[1])
			}
		}
		most = max(most, len(open))
	}
	if most != 2 {
		t.Fatalf("%d items were worked on at once", most)
	}
	w.stop()
}

func TestASecretIsInNothingThatIsWritten(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-value-1234"
	w := newWorld(t, "scripts/scope", "changed=", "echo \"$TRIAL_TOKEN\"\nexit 0\nchanged=")
	w.env = append(w.env, "TRIAL_TOKEN="+secret)
	id := w.story("Part one", part("one", "2", "2")+"\nbehave leak\nthe token is "+secret)
	w.serve()
	w.at("done", id)
	stopped := w.story("Part two", part("two", "2", "2"))
	w.stop()
	w.run("move", stopped, "blocked", "it holds", secret)
	hidden := w.ok("log", id)
	if !strings.Contains(hidden, "the token is [hidden]") || !strings.Contains(hidden, "finished scope passed") {
		t.Fatalf("the test leaked nothing:\n%s", hidden)
	}
	read := 0
	for _, dir := range []string{w.path("runtime"), filepath.Join(w.stage, "sessions"), filepath.Join(w.stage, "serve.log")} {
		w.must(filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			read++
			data, err := os.ReadFile(path)
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("%s holds the secret", path)
			}
			return err
		}))
	}
	logs, _ := filepath.Glob(w.path("runtime/sessions/*/output.log"))
	found := slices.ContainsFunc(logs, func(path string) bool {
		data, _ := os.ReadFile(path)
		return bytes.Contains(data, []byte("[hidden]\n"))
	})
	if read < 20 || !found {
		t.Fatalf("%d files were read, and a log holds the hidden line: %v", read, found)
	}
}

func TestOnlyTheCommandOfAStepMayApplyOrRaiseAStory(t *testing.T) {
	t.Parallel()
	try := `"$SATELLE" story new "$STAGE/raise.toml" >> "$STAGE/$name" 2>&1 || true
"$SATELLE" apply >> "$STAGE/$name" 2>&1 || true
env -u SATELLE_ITEM -u SATELLE_GATE "$SATELLE" apply >> "$STAGE/$name" 2>&1 || true
`
	w := newWorld(t, "scripts/vet", "for file", try+"for file", "scripts/pr", "point pr-before", try)
	w.write(filepath.Join(w.stage, "raise.toml"), "title = \"another\"\ntext = \"a text\"\n")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("done", id)
	if said := w.read("vet"); said == "" || strings.Count(said, "is refused: this is the script of a gate, which only judges") != strings.Count(said, "\n") {
		t.Errorf("a gate did more than judge:\n%s", said)
	}
	if said := w.read("pr"); strings.Contains(said, "refused") || strings.Count(said, "is already applied") != 2 || !strings.Contains(said, "sto_") {
		t.Errorf("the command of a step was refused:\n%s", said)
	}
	w.stop()
}

func TestAnAgentOrchestratesAMachineThatHasNoPersonAtIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.must(os.RemoveAll(w.path("runtime")))
	w.env = append(w.env, "CLAUDECODE=1")
	w.ok("apply")
	w.serve()
	id := w.story("Part alone", part("alone", "2", "2"))
	dropped := w.story("Part unwanted", part("unwanted", "2", "2")+"\ngate owner")
	w.ok("move", dropped, "cancelled", "it is not needed")
	w.until("one story lands and the other is dropped", func() bool {
		return w.items()[id].Step == "done" && w.items()[dropped].Step == "cancelled"
	})
	for _, e := range w.entries("", "") {
		if e.Kind == "person" {
			t.Errorf("the ledger holds an act of a person: %+v", e)
		}
	}
	if e := w.entries("", "applied"); len(e) != 1 || e[0].Actor != "claude" {
		t.Errorf("the workflow was applied by %+v", e)
	}
	if e := w.entries(dropped, "requested"); len(e) != 1 || e[0].Actor != "claude" || !strings.Contains(string(e[0].Evidence), "orchestrator") {
		t.Errorf("the story was dropped by %+v", e)
	}
}

func TestAnAgentOfAStepAndAScriptDoNotSayThatSomethingWasSeen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refused("event 1 is nothing that waits to be seen", "seen", "1")
	for mark, want := range map[string]string{"CLAUDECODE=1": "event 1 is nothing that waits to be seen", "SATELLE_SESSION=s": "reports only through its own verdict",
		"SATELLE_GATE=g": "which only judges", "SATELLE_ITEM=sto_1": "only a person does it"} {
		was := w.env
		w.env = append(slices.Clone(was), mark)
		w.refused(want, "seen", "1")
		w.env = was
	}
	if out, err := w.run("seen", "it"); err == nil || !strings.Contains(out, "seen N") {
		t.Errorf("AC3: something that is no number: %v\n%s", err, out)
	}
}
