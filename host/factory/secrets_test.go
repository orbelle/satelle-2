package factory_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/staff"
)

func TestEveryFormOfASecretIsHidden(t *testing.T) {
	t.Setenv("TRIAL_PASSWORD", "one\"two<three")
	t.Setenv("TRIAL_Api_Key", "first line of it\nsecond \"line\" of it\nend")
	t.Setenv("TRIAL_SECRET", "short")
	t.Setenv("TRIAL_COLOUR", "aquamarine")
	for text, want := range map[string]string{
		"a one\"two<three b":             "a [hidden] b",
		`a one\"two\u003cthree b`:        "a [hidden] b",
		"x second \"line\" of it":        "x [hidden]",
		`x second \"line\" of it`:        "x [hidden]",
		`first line of it\nsecond line`:  `[hidden]\nsecond line`,
		"a short stay in aquamarine end": "a short stay in aquamarine end",
	} {
		if got := factory.Veil(text); got != want {
			t.Errorf("%q became %q and not %q", text, got, want)
		}
	}
	if factory.Veiled(nil) != nil || factory.Veiled(errors.New("x first line of it")).Error() != "x [hidden]" {
		t.Error("an error is not veiled")
	}
}

func TestAPromptHoldsNoSecret(t *testing.T) {
	w := hosttest.NewTrial(t)
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	r := w.AskAgent(t.Context(), factory.Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: "s", Dir: w.Child, Prompt: "use s3cret-value-1234\n"}, nil)
	if got := hosttest.Read(t, w.SessionDir("s"), "prompt.md"); r.Verdict != engine.Passed || got != "use [hidden]\n" {
		t.Fatalf("%+v was told %q", r, got)
	}
}

func TestNoSecretReachesAStoryADiffOrTheDoctor(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	file := filepath.Join(t.TempDir(), "story.toml")
	hosttest.Write(t, file, "title = \"a\"\ntext = \"b\"\nrepository = \"child\"\ntags = [\"note:s3cret-value-1234\"]\n")
	id, err := w.NewStory(t.Context(), file, hosttest.Ann)
	hosttest.Must(t, err)
	if it, _ := w.Item(id); it.Tags[0] != "note:[hidden]" {
		t.Errorf("the ledger holds %v", it.Tags)
	}
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Text: "s3cret-value-1234", Repository: "child"}, hosttest.Ann))
	p, err := w.Made(t.Context(), "sto_1")
	hosttest.Must(t, err)
	hosttest.Write(t, filepath.Join(p.Dir, "parts/new"), "s3cret-value-1234\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "A secret")
	a := engine.Action{Item: "sto_1", Session: "cold", Revision: w.RevisionOf("sto_1"), Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")}
	s, err := w.Setting(t.Context(), a)
	hosttest.Must(t, err)
	_, err = w.Clean(t.Context(), a, s, &factory.AgentSession{ID: "cold"}, nil)
	hosttest.Must(t, err)
	d := &factory.Examination{}
	d.Found("agent", errors.New("no sign-in with s3cret-value-1234"), "")
	for what, text := range map[string]string{
		"the story": hosttest.Read(t, w.Runtime("stories"), "sto_1.txt"),
		"the diff":  hosttest.Read(t, w.SessionDir("cold"), "change/change.diff"),
		"doctor":    d.Findings[0].Fault,
	} {
		if strings.Contains(text, "s3cret") || !strings.Contains(text, "[hidden]") {
			t.Errorf("%s holds %q", what, text)
		}
	}
}

func TestNoSecretReachesAnActionOrItsNote(t *testing.T) {
	w := hosttest.NewTrial(t)
	const action = "kind = \"do\"\ntitle = \"use s3cret-value-1234\"\nreason = \"s3cret-value-1234\"\nsteps = [\"s3cret-value-1234\"]\nlinks = [\"s3cret-value-1234\"]\ncommand = \"s3cret-value-1234\"\nvalue = \"s3cret-value-1234\"\n"
	w.Edit("scripts/pr", "point pr-before", "printf '%s' '"+action+"' > \"$SATELLE_ACTION\"; printf 's3cret-value-1234\\ns3cret-value-1234' > \"$SATELLE_WORDING\"; exit 0")
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\n[people]\nann = []\n[actions]\nfirst = \"orchestrator\"\ndealt = 9\n[actions.decide]\nagent = \"reviewer\"\nskill = \"plan-review\"\nrefusals = 1\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Ask")
	w.ApplyNow()
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, hosttest.Ann))
	file := filepath.Join(t.TempDir(), "action.toml")
	hosttest.Write(t, file, action)
	by := hosttest.Ann
	by.Roles = []string{engine.Orchestrator}
	id, err := w.Ask("sto_1", file, by)
	hosttest.Must(t, err)
	hosttest.Must(t, w.ReleaseAction(id, "the key s3cret-value-1234", by))
	hosttest.Must(t, w.Reply(id, engine.ReplyDone, "it is s3cret-value-1234", by))
	source, err := w.Source()
	hosttest.Must(t, err)
	r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "pr", Source: source, Revision: w.RevisionOf("sto_1")})
	if r.Wording == nil || *r.Wording != (engine.Wording{Title: factory.Hidden, Text: factory.Hidden}) {
		t.Errorf("the wording of a script says %+v", r.Wording)
	}
	said, err := json.Marshal(r)
	hosttest.Must(t, err)
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	kept := ""
	for _, e := range events {
		kept += e.Evidence
	}
	for what, text := range map[string]string{"the ledger": kept, "the result of the script": string(said)} {
		if strings.Contains(text, "s3cret") || !strings.Contains(text, "use [hidden]") {
			t.Errorf("%s holds %s", what, text)
		}
	}
	if !strings.Contains(kept, "it is [hidden]") || !strings.Contains(kept, "the key [hidden]") {
		t.Errorf("the note or the line is not in the ledger: %s", kept)
	}
	agent := engine.Report{Call: &engine.Call{Title: "s3cret-value-1234", Only: "s3cret-value-1234", Options: []engine.Option{{Title: "s3cret-value-1234", Follows: "s3cret-value-1234"}},
		Act: "s3cret-value-1234", Target: "s3cret-value-1234", Refused: "s3cret-value-1234"}}
	r = w.Runner(func(context.Context, engine.Action) (engine.Report, error) { return agent, nil }).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Revision: w.RevisionOf("sto_1")})
	if r.Call == nil || r.Call.Title != factory.Hidden || r.Call.Only != factory.Hidden || r.Call.Act != factory.Hidden || r.Call.Target != factory.Hidden || r.Call.Refused != factory.Hidden || r.Call.Options[0] != (engine.Option{Title: factory.Hidden, Follows: factory.Hidden}) {
		t.Errorf("the action of an agent says %+v", r.Call)
	}

	const quoted = "s3cret 'with' \"quotes\""
	t.Setenv("TRIAL_SECRET", quoted)
	first, err := w.Book.Ask("sto_1", engine.Call{Kind: "do", Title: "first " + quoted, Reason: "r", Steps: []string{"a"}}, by)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Reply(first, engine.ReplyDone, "note "+quoted, by))
	_, err = w.Book.Ask("sto_1", engine.Call{Kind: "decide", Title: "second " + quoted, Reason: quoted,
		Options: []engine.Option{{Title: quoted, Follows: quoted}, {Title: "b", Follows: "c", Recommended: true}}}, by)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), factory.Satelle))
	told := w.Given(w.NextOf("sto_1"))
	for _, want := range []string{"title = 'second [hidden]'", "reason = '[hidden]'", "follows = '[hidden]'", "title: first [hidden]", "note: note [hidden]"} {
		if strings.Contains(told, "s3cret") || !strings.Contains(told, want) {
			t.Errorf("the prompt of the review does not hold %q:\n%s", want, told)
		}
	}
}

func TestNoSecretReachesAMessageInEitherDirection(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, hosttest.Ann))
	const key = "s3cret-value-1234"
	_, err := w.ReceiveMessage(t.Context(), "sto_1", engine.Message{From: "from " + key, To: "to " + key, Way: "way " + key, WayID: "id " + key, Text: "in " + key}, factory.Satelle)
	hosttest.Must(t, err)
	out, err := w.WriteMessage("sto_1", "out "+key, hosttest.Writer)
	hosttest.Must(t, err)
	late, err := w.WriteMessage("sto_1", "a value of-the-later-vault", hosttest.Writer)
	hosttest.Must(t, err)
	takes := func() engine.Message {
		t.Helper()
		taken, err := w.TakeMessage(t.Context(), "way "+key, factory.Satelle)
		hosttest.Must(t, err)
		return taken.Message
	}
	if m := takes(); m.ID != out || m.To != "from [hidden]" || m.Way != "way [hidden]" || m.Text != "out [hidden]" {
		t.Errorf("this is given out: %+v", m)
	}
	t.Setenv("TRIAL_SECRET", "of-the-later-vault")
	if m := takes(); m.ID != late || m.Text != "a value [hidden]" {
		t.Errorf("a value that became a secret later is given out: %+v", m)
	}
	hosttest.Must(t, w.MessageSent(out, "sent "+key, factory.Satelle))
	hosttest.Must(t, w.MessageFailed(out, "why "+key, factory.Satelle))
	for _, answers := range []func(uint64) error{
		func(n uint64) error { return w.AnswerWish(n, "answer "+key, hosttest.Writer) },
		func(n uint64) error { return w.DeclineWish(n, "affects "+key, "reason "+key, hosttest.Writer) },
	} {
		wish, err := w.Tell("sto_1", "tell "+key, hosttest.Writer)
		hosttest.Must(t, err)
		hosttest.Must(t, answers(wish))
	}
	t.Setenv("TRIAL_SECRET", "of-another-vault")
	server, err := w.WriteMessage("sto_1", "of-the-last-vault", hosttest.Writer)
	hosttest.Must(t, err)
	t.Setenv("TRIAL_SECRET", "of-the-last-vault")
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{{ID: "act_given", What: cloud.ActLetter, About: "sto_1", To: cloud.LetterGiven, For: server}}))
	if e := w.Last(); e.Operation != engine.OpMessageGiven || strings.Contains(e.Evidence, "last-vault") || !strings.Contains(e.Evidence, "[hidden]") {
		t.Errorf("the server is given %+v", e)
	}
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{{ID: "act_waits", What: cloud.ActLetter, About: "sto_1", To: engine.MessageWaits, For: server, At: time.Now().Format(time.RFC3339Nano), Reason: "held " + key},
		{ID: "act_sent", What: cloud.ActLetter, About: "sto_1", To: engine.MessageSent, For: server, At: time.Now().Format(time.RFC3339Nano), Story: &cloud.Story{Text: "went " + key}}}))
	events, err := w.Log("sto_1")
	hosttest.Must(t, err)
	kept := ""
	for _, e := range events {
		kept += e.Evidence
	}
	for _, want := range []string{"from [hidden]", "to [hidden]", "way [hidden]", "id [hidden]", "in [hidden]", "out [hidden]", "sent [hidden]", "why [hidden]", "tell [hidden]", "answer [hidden]", "affects [hidden]", "reason [hidden]", "held [hidden]", "went [hidden]"} {
		if !strings.Contains(kept, want) {
			t.Errorf("the ledger does not hold %q: %s", want, kept)
		}
	}
	if strings.Contains(kept, "s3cret") {
		t.Errorf("the ledger holds the secret: %s", kept)
	}
}

func TestASecretIsHiddenBeforeTheOutputOfACommandIsCut(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("scripts/pr", "point pr-before", "printf '%s' \"$TRIAL_PRINTED\"; exit 1")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Print and fail")
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, hosttest.Ann))
	source, err := w.Source()
	hosttest.Must(t, err)
	t.Setenv("TRIAL_TOKEN", "tok_0123456789abcdef")
	t.Setenv("TRIAL_SECRET", "aaaa\nbbbb\ncccc")
	for name, x := range map[string]struct{ printed, want string }{
		"in a long line":     {strings.Repeat("x", 10) + "tok_0123456789abcdef" + strings.Repeat("y", 3990), "[hidden]" + strings.Repeat("y", 3990)},
		"over several lines": {"aaaa\nbbbb\ncccc" + strings.Repeat("\nz", 38), "[hidden]" + strings.Repeat("\nz", 38)},
	} {
		t.Setenv("TRIAL_PRINTED", x.printed)
		r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "pr", Source: source, Revision: w.RevisionOf("sto_1")})
		if r.Verdict != engine.Failed || !strings.HasSuffix(r.Reason, x.want) {
			t.Errorf("%s: %s with the reason %q", name, r.Verdict, r.Reason)
		}
	}
}

func TestCheckRefusesASecretThatIsNotNamedOrCannotBeUsed(t *testing.T) {
	for name, x := range map[string]struct{ file, from, to, want string }{
		"repository": {"satelle.toml", `secrets = ["BUILDER"]`, `secrets = ["NOBODY"]`, `satelle.toml: repositories.child names secret "NOBODY", and satelle.toml does not hold it`},
		"step": {"workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nsecrets = [\"NOBODY\"]",
			`delivery.toml: workflow delivery, step pr names secret "NOBODY", and satelle.toml does not hold it`},
		"gate":       {"workflows/factory.toml", `command = "vet"`, "command = \"vet\"\nsecrets = [\"NOBODY\"]", `factory.toml: gate vet names secret "NOBODY", and satelle.toml does not hold it`},
		"script":     {"satelle.toml", `command = "vault"`, `command = "missing"`, `satelle.toml: secrets.BUILDER names script "missing", and scripts/ does not hold it`},
		"no command": {"satelle.toml", `command = "vault"`, ``, `satelle.toml: secrets.BUILDER has no command that reads it`},
		"agent step": {"workflows/delivery.toml", `skill = "coder"`, "skill = \"coder\"\nsecrets = [\"BUILDER\"]", `workflow delivery, step code: it lists secrets, and only a command gets them`},
		"pool":       {"satelle.toml", "[secrets.BUILDER]", "[pool]\ncommand = \"vault\"\nsecret = \"NOBODY\"\nidle = \"15m\"\n[secrets.BUILDER]", `satelle.toml: pool.secret names secret "NOBODY", and satelle.toml does not hold it` + "\nsatelle.toml: pool needs can_run.roles, which says what the machines of each role do"},
		"review":     {"workflows/factory.toml", `review = "plan-review"`, "review = \"plan-review\"\nsecrets = [\"BUILDER\"]", `gate plan-review: it lists secrets, and only a command gets them`},
		"sign-in":    {"agents.toml", `[agents.coder]`, "[agents.coder]\nsign_in = [\"BUILDER\"]", `agents.toml: agents.coder.sign_in names BUILDER, which is a secret of satelle.toml, and no agent gets one`},
	} {
		w := hosttest.NewTrial(t)
		w.Vault("echo x")
		if _, err := factory.Check(w.Root); err != nil {
			t.Fatal(err)
		}
		w.Edit(x.file, x.from, x.to)
		if _, err := factory.Check(w.Root); err == nil || err.Error() != x.want {
			t.Errorf("%s: %v and not %s", name, err, x.want)
		}
	}
}

func TestASecretIsReadWhenTheCommandRunsAndHiddenFromThenOn(t *testing.T) {
	w := hosttest.NewTrial(t)
	at := t.TempDir()
	w.Edit("scripts/vet", "set -eu", "set -eu\nprintf %s \"$BUILDER\" > '"+at+"/given'\nprintf 'sto_2 %s\\n' \"$BUILDER\" | tee \"$SATELLE_TAKE_ALONG\" > \"$SATELLE_SEND_BACK\"\necho \"it is $BUILDER\"\nexit 1")
	w.Vault("echo \"$SATELLE_SECRET\" >> '" + at + "/names'\ncat '" + at + "/value' | tee /dev/stderr")
	w.ApplyNow()
	w.Story("sto_1", "child")
	source, err := w.Source()
	hosttest.Must(t, err)
	a := engine.Action{Item: "sto_1", Command: "vet", Secrets: []string{"BUILDER"}, Source: source}
	for _, value := range []string{"7q!z", "aa~1\nbb~2\ncc~3", "the-third-value"} {
		hosttest.Write(t, filepath.Join(at, "value"), value+"\n")
		r := w.Runner(w.RunCommand).Run(t.Context(), a)
		if got := hosttest.Read(t, at, "given"); got != value {
			t.Errorf("the command was given %q and not %q", got, value)
		}
		if r.Verdict != engine.Failed || r.Reason != "it is [hidden]" || len(r.Back) != 1 || r.Back[0].Reason != "[hidden]" ||
			len(r.Along) != 1 || r.Along[0].Reason != "[hidden]" {
			t.Errorf("%+v", r)
		}
		if got := factory.Veiled(errors.New("x " + value)).Error(); got != "x [hidden]" {
			t.Errorf("an error says %q", got)
		}
	}
	if got := hosttest.Read(t, at, "names"); got != strings.Repeat("BUILDER\n", 3) {
		t.Errorf("these were read: %q", got)
	}
	w.AskAgent(t.Context(), factory.Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: "s", Dir: w.Child, Prompt: "use the-third-value\n"}, nil)
	if got := hosttest.Read(t, w.SessionDir("s"), "prompt.md"); got != "use [hidden]\n" {
		t.Errorf("an agent was told %q", got)
	}
}

func TestASecretThatCannotBeReadStopsTheCommandAndSaysNothingItPrinted(t *testing.T) {
	for script, want := range map[string]string{
		"echo unread-value-1; echo unread-value-2 >&2; exit 3": "secret BUILDER cannot be read: vault ended with exit status 3",
		"echo unread-value-3 >&2":                              "secret BUILDER cannot be read: vault printed nothing",
	} {
		w := hosttest.NewTrial(t)
		ran := filepath.Join(t.TempDir(), "ran")
		w.Edit("scripts/vet", "set -eu", "touch '"+ran+"'")
		w.Vault(script)
		w.ApplyNow()
		w.Story("sto_1", "child")
		source, err := w.Source()
		hosttest.Must(t, err)
		r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Secrets: []string{"BUILDER"}, Source: source})
		if r.Verdict != engine.Cannot || r.Reason != want || r.Lost != want || r.Barred || factory.Exists(ran) {
			t.Errorf("%+v, and the command ran: %v", r, factory.Exists(ran))
		}
		if got := w.Able.Offer(nil).Lacks[factory.SecretOf("BUILDER")]; got != want {
			t.Errorf("the machine says of the secret %q", got)
		}
		if said := "it says unread-value-1"; factory.Veil(said) != said {
			t.Errorf("what a script that failed printed is hidden: %q", factory.Veil(said))
		}
	}
}

func TestOnlyAFactoryThatNamesSecretsTakesThemOutOfTheEnvironment(t *testing.T) {
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	t.Setenv("OPERATOR", "plain-named-value")
	t.Setenv("TRIAL_COLOUR", "aquamarine")
	for _, names := range []bool{false, true} {
		w := hosttest.NewTrial(t)
		seen := filepath.Join(t.TempDir(), "seen")
		w.Edit("scripts/vet", "set -eu", "set -eu\necho \"${TRIAL_TOKEN-}/${OPERATOR-}/${TRIAL_COLOUR-}\" > '"+seen+"'")
		looked := filepath.Join(t.TempDir(), "looked")
		w.Edit(factory.ConfigFile, "[machine]\n", "[checks.\"a colour\"]\nscript = \"colour\"\n[machine]\n")
		colour := filepath.Join(w.Root, factory.Folder, "scripts", "colour")
		hosttest.Write(t, colour, "#!/bin/sh\necho \"${TRIAL_TOKEN-}/${OPERATOR-}/${TRIAL_COLOUR-}\" > '"+looked+"'\n")
		hosttest.Must(t, os.Chmod(colour, 0o755))
		hosttest.Git(t, w.Root, "add", "--all")
		want := "s3cret-value-1234/plain-named-value/aquamarine\n"
		if names {
			w.Vault("echo x")
			want = "//aquamarine\n"
		} else {
			hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Look")
		}
		w.ApplyNow()
		w.Story("sto_1", "child")
		source, err := w.Source()
		hosttest.Must(t, err)
		if r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: source}); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got := hosttest.Read(t, filepath.Dir(seen), "seen"); got != want {
			t.Errorf("with secrets named %v, a command has %q and not %q", names, got, want)
		}
		hosttest.Must(t, w.Learn(t.Context()))
		if got := hosttest.Read(t, filepath.Dir(looked), "looked"); got != want {
			t.Errorf("with secrets named %v, a named check has %q and not %q", names, got, want)
		}
		if names && factory.Veil("plain-named-value") != factory.Hidden {
			t.Error("the environment's value of a named secret is not hidden")
		}
	}
}

func TestAnAgentOfAStartedMachineGetsOnlyItsOwnSignIn(t *testing.T) {
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "seen")
	hosttest.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\ncat > /dev/null\nenv > "+seen+"\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	hosttest.AtHome(t)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, name := range []string{"ONE_TOKEN", "OTHER_LOGIN", "TRIAL_GIT_TOKEN", "TRIAL_COLOUR"} {
		t.Setenv(name, "a-value")
	}
	t.Setenv("GH_CONFIG_DIR", "")
	t.Setenv(factory.GitToken, "the-token-for-git-1414")
	t.Setenv("SATELLE_FACTORY_URL", "https://git.example.com/team/factory.git")
	for _, started := range []bool{false, true} {
		w := hosttest.NewSmall(t)
		other := strings.NewReplacer("coder", "other", "\"one\"", "\"two\"").Replace(hosttest.Coder)
		w.Put(hosttest.AgentWork(factory.AgentsFile, hosttest.Coder+"sign_in = [\"ONE_TOKEN\"]\n"+other+"sign_in = [\"OTHER_LOGIN\"]\n"))
		if started {
			w.Starts(factory.Begun{})
		}
		agent, err := w.Agent(t.Context(), "", "coder")
		hosttest.Must(t, err)
		c, err := w.Config(t.Context())
		hosttest.Must(t, err)
		if r, err := w.QuestionAgent(t.Context(), "coder", agent, c, false); err != nil || r.Verdict != engine.Passed {
			t.Fatalf("%+v %v", r, err)
		}
		env := hosttest.Read(t, filepath.Dir(seen), "seen")
		for name, want := range map[string]bool{"ONE_TOKEN": true, "TRIAL_COLOUR": true, "OTHER_LOGIN": !started, "TRIAL_GIT_TOKEN": !started} {
			if got := strings.Contains(env, name+"=a-value\n"); got != want {
				t.Errorf("AC5: started %v, the agent has %s: %v", started, name, got)
			}
		}
		if started && (strings.Contains(env, "the-token-for-git-1414") || strings.Contains(env, factory.GitSignIn+"=") || !strings.Contains(env, "GH_CONFIG_DIR=\n")) {
			t.Error("an agent of a started machine is given the token for git or a sign-in for gh")
		}
	}
}

func TestAMachineThatOnlyOwnsOrWatchesReadsNoSecret(t *testing.T) {
	testutil.Beside(t)
	for does, want := range map[string]engine.Verdict{"": engine.Passed, staff.Lead: engine.Passed, staff.Work: engine.Passed, staff.Own: engine.Cannot, staff.Watch: engine.Cannot, staff.Nothing: engine.Cannot} {
		w := hosttest.NewTrial(t)
		at := t.TempDir()
		w.Edit("scripts/vet", "set -eu", "touch '"+at+"/ran'\nexit 0")
		w.Vault("touch '" + at + "/read'\necho a-value")
		w.ApplyNow()
		w.Story("sto_1", "child")
		w.Role.Know([]cloud.Host{{ID: 1, This: true, Principal: "ann", Does: does}})
		source, err := w.Source()
		hosttest.Must(t, err)
		a := engine.Action{Item: "sto_1", Command: "vet", Secrets: []string{"BUILDER"}, Source: source}
		r := w.Runner(w.RunCommand).Run(t.Context(), a)
		may := want == engine.Passed
		if r.Verdict != want || !may && !strings.Contains(r.Reason, "secret BUILDER is not read here: this machine does "+does) || factory.Exists(filepath.Join(at, "read")) != may || factory.Exists(filepath.Join(at, "ran")) != may {
			t.Errorf("on a machine that does %q: %+v", does, r)
		}
		if _, lacks := w.Able.Offer(nil).Lacks[factory.SecretOf("BUILDER")]; r.Barred == may || r.Lost != "" || lacks {
			t.Errorf("a machine that does %q is to wait for the secret: %+v", does, r)
		}
		if a.Secrets = nil; w.Runner(w.RunCommand).Run(t.Context(), a).Verdict != engine.Passed {
			t.Errorf("a command without a secret does not run on a machine that does %q", does)
		}
	}
}

func TestAMachineThatIsAloneWaitsUntilItCanReadTheSecretAgain(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, map[string]string{
		factory.ConfigFile:       hosttest.HasOne,
		"workflows/small.toml":   hosttest.UsesOne,
		"workflows/plain.toml":   "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/guarded.toml": strings.Replace(hosttest.Guarded, "\"small\"", "\"guarded\"", 1),
		"workflows/rules.toml":   hosttest.Cleanly + "secrets = [\"ONE\"]\n",
		"scripts/one":            "#!/bin/sh\n" + hosttest.ReadsOne,
		"scripts/use":            "#!/bin/sh\ntest -n \"$ONE\"\n",
		"scripts/make":           hosttest.SameMade,
		"scripts/clean":          "#!/bin/sh\necho it is clean\n",
	})
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_1")
	waits := func(when, plain string) {
		t.Helper()
		m.Waits("sto_1", factory.Nobody+hosttest.NoOne)
		m.Lacking("secret ONE: secret ONE cannot be read: one ended with exit status 3")
		m.RaiseAs(plain, "child", "plain")
		m.Until("a story without the secret ends", func() bool { return m.Ended(plain) })
		if started, lapsed := len(m.Did("sto_1", engine.OpStarted)), len(m.Did("sto_1", engine.OpLapsed)); started != 1 || lapsed != 1 || len(m.Did("sto_1", engine.OpFinished)) != 0 {
			t.Errorf("%s the step was started %d times, and lapsed %d times", when, started, lapsed)
		}
	}
	waits("at first", "sto_plain1")

	for id, workflow := range map[string]string{"sto_step": "small", "sto_gate": "guarded"} {
		m.RaiseAs(id, "factory", workflow)
		m.Until(id+" is refused the secret", func() bool {
			done := hosttest.ResultsIn(t, m.Events0(), id)
			return len(done) != 0 && done[0].Verdict == engine.Cannot && strings.Contains(done[0].Reason, "the work of repository \"factory\" may not use secret ONE")
		})
	}

	m.ServeNext(hosttest.Takes)
	waits("after a restart", "sto_plain2")
	m.Put(map[string]string{"scripts/clean": "#!/bin/sh\necho it is still clean\n"})
	waits("after an apply", "sto_plain3")

	hosttest.Write(t, m.VaultOne(), "a-value-of-one-4715\n")
	hosttest.Ages(&m.Able, factory.SecretOf("ONE"))
	m.Until("the story goes on by itself", func() bool { return m.Ended("sto_1") })
	now, err := m.Status(t.Context())
	hosttest.Must(t, err)
	said := m.Said.String() + fmt.Sprintf("%+v", now)
	for _, e := range m.Events0() {
		said += e.Evidence
	}
	if strings.Contains(said, hosttest.PrintedOne) || strings.Contains(said, "a-value-of-one-4715") || len(now.Lacks) != 0 {
		t.Errorf("what the script of the secret printed is told, or the machine still lacks %+v", now.Lacks)
	}
}
