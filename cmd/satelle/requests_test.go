package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
)

type requestsFixture struct {
	f     *factory.Factory
	repo  string
	owner string
	g     globals
}

func requestsRepo(t *testing.T) requestsFixture {
	t.Helper()
	owner, err := localOwner()
	if err != nil {
		t.Skip("no OS user:", err)
	}
	repo := testutil.TempDir(t)
	runtime := filepath.Join(repo, ".satelle", "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".satelle", "satelle.toml"), []byte("name = \"app\"\n[members.self]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", owner)
	if err != nil {
		t.Fatal(err)
	}
	applyRequestPolicy(t, f, owner.Name)
	for _, k := range []string{"SATELLE_ITEM", "SATELLE_EPOCH", principalEnv} {
		t.Setenv(k, "")
	}
	return requestsFixture{f: f, repo: repo, owner: owner.Name, g: globals{dir: f.Dir}}
}

func applyRequestPolicy(t *testing.T, f *factory.Factory, owner string) {
	t.Helper()
	if err := f.AddPrincipal(owner, "orc", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy(owner, "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Policies = map[string]struct {
			Mode, Role string
			Version    int
		}{
			"grant":  {Mode: "person", Role: factory.OwnerRole, Version: 1},
			"choose": {Mode: "decision", Role: factory.OwnerRole, Version: 1},
		}
		return p, strings.Repeat("d5", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (x requestsFixture) ask(t *testing.T, body string) (string, error) {
	t.Helper()
	t.Setenv(principalEnv, "orc")
	defer t.Setenv(principalEnv, "")
	file := filepath.Join(t.TempDir(), "request.toml")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	before := x.state(t)
	if err := askCommand([]string{"--file", file}, x.g); err != nil {
		return "", err
	}
	after := x.state(t)
	for id, it := range after.Items {
		if it.Kind == factory.RequestKind && before.Items[id] == nil {
			return id, nil
		}
	}
	t.Fatal("ask recorded no request")
	return "", nil
}

func (x requestsFixture) state(t *testing.T) *factory.State {
	t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (x requestsFixture) view(t *testing.T, id string) (frame.Frame, tui.View) {
	t.Helper()
	fr := frame.Build(x.state(t), frame.Settings{})
	for i, a := range tui.Needs(fr) {
		if a.ID == id {
			return fr, tui.View{Requests: true, Selected: i}
		}
	}
	t.Fatalf("%s is not in the Requests tab", id)
	return fr, tui.View{}
}

func (x requestsFixture) approve(t *testing.T, id string, keys ...byte) tui.View {
	t.Helper()
	t.Setenv(actChild, "1")
	fr, v := x.view(t, id)
	answer := requestAnswerer(x.f.Dir, func() bool { return true }, runAct)
	for _, k := range keys {
		v.Press(context.Background(), fr, k, answer)
	}
	return v
}

type actedEvidence struct {
	OK     bool
	Act    []string
	Error  string
	Events []factory.ActEvent
}

func (x requestsFixture) acted(t *testing.T, id string) []actedEvidence {
	t.Helper()
	var out []actedEvidence
	for _, e := range x.state(t).Events {
		if e.Operation != factory.OpRequestActed || e.Subject != id {
			continue
		}
		var ev actedEvidence
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		if e.Actor != x.owner {
			t.Fatalf("request.acted recorded by %s", e.Actor)
		}
		out = append(out, ev)
	}
	return out
}

func actRequest(policy, act string) string {
	return "kind = \"action\"\npolicy = \"" + policy + "\"\nquestion = \"May the factory go on?\"\n" +
		"why_unsettled = \"only a person with role owner does this\"\n" +
		"evidence = [\"seen by the orchestrator\", \"no superseding story\"]\nact = " + act + "\n"
}

func TestAC7PrincipalAddRequestIsApprovedThroughTheTUIAndRecordedWithItsAct(t *testing.T) {
	x := requestsRepo(t)
	id, err := x.ask(t, actRequest("grant", `["principal", "add", "driver", "--kind", "agent", "--roles", "driver"]`))
	if err != nil {
		t.Fatal(err)
	}
	fr, v := x.view(t, id)
	text := strings.Join(tui.Render(fr, v, 120, 0), "\n")
	for _, want := range []string{"Activity [Requests]", "> to do", "orc", "May the factory go on?",
		"Act: satelle principal add driver --kind agent --roles driver", "Keys: a approve  d deny"} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC2: Requests tab lacks %q:\n%s", want, text)
		}
	}
	v.Detail = true
	if text := strings.Join(tui.Render(fr, v, 120, 0), "\n"); !strings.Contains(text, id) || !strings.Contains(text, "seen by the orchestrator") {
		t.Fatalf("AC2: Enter on the request lacks its ID and evidence:\n%s", text)
	}
	v.Detail = false
	v = x.approve(t, id, 'a')
	if !strings.Contains(v.Notice, "principal driver") || !strings.Contains(v.Notice, "principal.add driver") {
		t.Fatalf("AC3: the act's result is not shown: %q", v.Notice)
	}
	s := x.state(t)
	if p, ok := s.Authority["driver"]; !ok || p.Person || !slices.Contains(p.Roles, "driver") {
		t.Fatalf("AC3: the act did not run: %+v", s.Authority["driver"])
	}
	if it := s.Items[id]; !it.Done || it.Andon.Status != "answered" || it.Andon.AnsweredBy != x.owner {
		t.Fatalf("AC3: request %+v", it.Andon)
	}
	acted := x.acted(t, id)
	if len(acted) != 1 || !acted[0].OK || len(acted[0].Events) != 1 || acted[0].Events[0].Op != "principal.add" || acted[0].Events[0].Subject != "driver" {
		t.Fatalf("AC3: act not linked: %+v", acted)
	}
	if got := lastActor(t, x.f, "principal.add"); got != x.owner+"/person" {
		t.Fatalf("AC3: principal add recorded by %s, not the person", got)
	}
	if fr := frame.Build(x.state(t), frame.Settings{}); slices.ContainsFunc(fr.Approvals, func(a frame.Approval) bool { return a.ID == id }) {
		t.Fatal("an answered request is still listed")
	}
}

func TestAC7StoryCancelRequestIsApprovedThroughTheTUIAndRecordedWithItsAct(t *testing.T) {
	x := requestsRepo(t)
	p, _ := writeStory(t, x.repo, "stories/a.md", "unwanted")
	if err := storyNew(context.Background(), x.f.Dir, "", x.owner, p, ""); err != nil {
		t.Fatal(err)
	}
	story := x.state(t).Stories()[0].ID
	id, err := x.ask(t, actRequest("grant", `["story", "cancel", "`+story+`", "--why", "the owner no longer wants it"]`))
	if err != nil {
		t.Fatal(err)
	}
	v := x.approve(t, id, 'a')
	if !strings.Contains(v.Notice, story+" cancelled") {
		t.Fatalf("AC3: %q", v.Notice)
	}
	s := x.state(t)
	if !s.Items[story].Cancelled || !s.Items[id].Done {
		t.Fatalf("AC3: story %+v request %+v", s.Items[story], s.Items[id].Andon)
	}
	acted := x.acted(t, id)
	if len(acted) != 1 || !acted[0].OK || len(acted[0].Events) == 0 || acted[0].Events[0].Op != factory.OpStoryCancel || acted[0].Events[0].Subject != story {
		t.Fatalf("AC3: act not linked: %+v", acted)
	}
}

func TestAC3AFailingActRecordsTheAnswerAndTheFailureAndLeavesTheRequestOpen(t *testing.T) {
	x := requestsRepo(t)
	id, err := x.ask(t, actRequest("grant", `["story", "cancel", "sto_ffffffff", "--why", "gone"]`))
	if err != nil {
		t.Fatal(err)
	}
	v := x.approve(t, id, 'a')
	if !strings.Contains(v.Notice, "failed") || !strings.Contains(v.Notice, "stays open") {
		t.Fatalf("%q", v.Notice)
	}
	s := x.state(t)
	if it := s.Items[id]; it.Done || it.Andon.Status != "forwarded" || it.Andon.Failure == "" {
		t.Fatalf("request %+v", it.Andon)
	}
	answered := false
	for _, e := range s.Events {
		answered = answered || e.Operation == "request.answered" && e.Subject == id && e.Actor == x.owner
	}
	acted := x.acted(t, id)
	if !answered || len(acted) != 1 || acted[0].OK || acted[0].Error == "" {
		t.Fatalf("answer %v acted %+v", answered, acted)
	}
	fr, _ := x.view(t, id)
	if text := strings.Join(tui.Render(fr, tui.View{Requests: true}, 120, 0), "\n"); !strings.Contains(text, "Last act failed:") {
		t.Fatalf("the failure is not shown:\n%s", text)
	}
}

func TestAC5ADecisionOptionThatNamesAnActRunsIt(t *testing.T) {
	x := requestsRepo(t)
	id, err := x.ask(t, `kind = "decision"
policy = "choose"
question = "Grant a reviewer principal now?"
why_unsettled = "a grant is the owner's"
evidence = ["the review station has no reviewer"]
[[options]]
id = "grant"
label = "Grant it"
act = ["principal", "add", "reviewer", "--kind", "agent", "--roles", "reviewer"]
[[options]]
id = "wait"
label = "Not yet"
`)
	if err != nil {
		t.Fatal(err)
	}
	fr, v := x.view(t, id)
	v.Press(context.Background(), fr, 'o', nil)
	if text := strings.Join(tui.Render(fr, v, 120, 0), "\n"); !strings.Contains(text, "[x] wait") || !strings.Contains(text, "a choose wait") {
		t.Fatalf("AC2: o does not choose an option:\n%s", text)
	}
	v = x.approve(t, id, 'o', 'o', 'a')
	s := x.state(t)
	if _, ok := s.Authority["reviewer"]; !ok || s.Items[id].Andon.Answer != "grant" || !s.Items[id].Done {
		t.Fatalf("AC5: %q %+v", v.Notice, s.Items[id].Andon)
	}
	acted := x.acted(t, id)
	if len(acted) != 1 || !slices.Equal(acted[0].Act, []string{"principal", "add", "reviewer", "--kind", "agent", "--roles", "reviewer"}) {
		t.Fatalf("AC5: %+v", acted)
	}
	other, err := x.ask(t, `kind = "decision"
policy = "choose"
question = "Grant a second reviewer?"
why_unsettled = "a grant is the owner's"
[[options]]
id = "grant"
act = ["principal", "add", "r2", "--kind", "agent", "--roles", "reviewer"]
[[options]]
id = "wait"
`)
	if err != nil {
		t.Fatal(err)
	}
	x.approve(t, other, 'o', 'a')
	s = x.state(t)
	if _, ok := s.Authority["r2"]; ok || s.Items[other].Andon.Answer != "wait" || len(x.acted(t, other)) != 0 {
		t.Fatalf("AC5: an option with no act ran one: %+v", s.Items[other].Andon)
	}
}

func TestAC1AskRefusesAnActThatIsNotAPersonsSatelleCommand(t *testing.T) {
	x := requestsRepo(t)
	for act, want := range map[string]string{
		`["git", "push", "origin", "main"]`:                        "not a satelle command",
		`["park", "sto_1", "--why", "x"]`:                          "not a person's act",
		`["story", "cancel", "sto_1", "--superseded-by", "sto_2"]`: "not a person's act",
		`["hub", "token", "add", "driver"]`:                        "prints a credential",
		`["hub", "invite", "ann", "--person", "--roles", "owner"]`: "prints a credential",
	} {
		before := len(x.state(t).Items)
		_, err := x.ask(t, actRequest("grant", act))
		if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", act, err, want)
		}
		if len(x.state(t).Items) != before {
			t.Errorf("%s: a refused ask recorded an item", act)
		}
	}
}

func TestAC4AnsweringIsRefusedInAnAgentSessionOrWithoutATerminal(t *testing.T) {
	x := requestsRepo(t)
	id, err := x.ask(t, actRequest("grant", `["principal", "add", "driver", "--kind", "agent", "--roles", "driver"]`))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(actChild, "1")
	interactive := requestAnswerer(x.f.Dir, func() bool { return true }, runAct)
	for name, c := range map[string]struct {
		env    map[string]string
		answer tui.Answerer
		want   string
	}{
		"CLAUDECODE":              {map[string]string{"CLAUDECODE": "1"}, interactive, "agent session"},
		"SATELLE_PRINCIPAL":       {map[string]string{principalEnv: "orc"}, interactive, "agent session"},
		"GEMINI_CLI":              {map[string]string{"GEMINI_CLI": "1"}, interactive, "agent session"},
		"SATELLE_ITEM":            {map[string]string{"SATELLE_ITEM": "sto_1"}, interactive, "SATELLE_ITEM is set"},
		"a non-interactive stdin": {nil, requestAnswerer(x.f.Dir, func() bool { return false }, runAct), "interactive terminal"},
		"a hub read":              {nil, hubReadAnswerer, "hub read cannot answer"},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			before := sequence(t, x.f)
			for _, k := range []byte{'a', 'd'} {
				fr, v := x.view(t, id)
				v.Press(context.Background(), fr, k, c.answer)
				if !strings.Contains(v.Notice, c.want) {
					t.Fatalf("%c: %q, want %q", k, v.Notice, c.want)
				}
			}
			if sequence(t, x.f) != before {
				t.Fatal("a refused answer changed the ledger")
			}
		})
	}
	if _, ok := x.state(t).Authority["driver"]; ok {
		t.Fatal("a refused answer ran the act")
	}
}

func TestAC3DenyingAnActRequestRunsNoAct(t *testing.T) {
	x := requestsRepo(t)
	id, err := x.ask(t, actRequest("grant", `["principal", "add", "driver", "--kind", "agent", "--roles", "driver"]`))
	if err != nil {
		t.Fatal(err)
	}
	v := x.approve(t, id, 'd')
	s := x.state(t)
	if _, ok := s.Authority["driver"]; ok || s.Items[id].Andon.Answer != factory.Denied || !s.Items[id].Done {
		t.Fatalf("%q %+v", v.Notice, s.Items[id].Andon)
	}
}

func TestAC3AnActThatMovesTheWriterToTheHubIsRecordedAtTheHub(t *testing.T) {
	sx := newSeedFixture(t)
	applyRequestPolicy(t, sx.f, sx.owner)
	for _, k := range []string{"SATELLE_ITEM", "SATELLE_EPOCH", principalEnv} {
		t.Setenv(k, "")
	}
	x := requestsFixture{f: sx.f, owner: sx.owner, g: globals{dir: sx.f.Dir}}
	act := []string{"hub", "seed", sx.ts.URL, "--token-file", sx.secretFile, "--ca", sx.ca}
	quoted, err := json.Marshal(act)
	if err != nil {
		t.Fatal(err)
	}
	id, err := x.ask(t, actRequest("grant", string(quoted)))
	if err != nil {
		t.Fatal(err)
	}
	seedAndJoin := func(_ context.Context, dir string, got []string) (string, error) {
		if dir != sx.f.Dir || !slices.Equal(got, act) {
			t.Errorf("AC3: ran %v in %s", got, dir)
		}
		out := sx.seedAndJoin(t)
		return "seeded " + out.Seeded.Hub, nil
	}
	fr, v := x.view(t, id)
	v.Press(context.Background(), fr, 'a', requestAnswerer(sx.f.Dir, func() bool { return true }, seedAndJoin))
	if strings.Contains(v.Notice, "not recorded") || !strings.Contains(v.Notice, "seeded") {
		t.Fatalf("AC3: %q", v.Notice)
	}
	if _, err := os.Stat(filepath.Join(sx.runtime, "RETIRED")); err != nil {
		t.Fatalf("AC3: the act did not retire the local writer: %v", err)
	}
	joined, _, err := openLedger(sx.f.Dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if joined.Local != nil {
		t.Fatal("AC3: the checkout still writes locally after the seed")
	}
	s, err := joined.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[id]
	if it == nil || !it.Done {
		t.Fatalf("AC3: the hub holds the request as %+v (%q)", it, v.Notice)
	}
	reply, err := sx.ownerClient(t).Events(t.Context(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var acted []actedEvidence
	for _, e := range reply.Events {
		if e.Op != factory.OpRequestActed || e.Item != id || e.Actor != sx.owner {
			continue
		}
		var ev actedEvidence
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		acted = append(acted, ev)
	}
	if len(acted) != 1 || !acted[0].OK || !slices.Equal(acted[0].Act, act) {
		t.Fatalf("AC3: request.acted at the hub: %+v", acted)
	}
}

func TestAC3TheActKeyRunsTheSelectedRequestsActAndItsLineLeavesTheList(t *testing.T) {
	x := requestsRepo(t)
	older, err := x.ask(t, actRequest("grant", `["principal", "add", "keeper", "--kind", "agent", "--roles", "driver"]`))
	if err != nil {
		t.Fatal(err)
	}
	newer, err := x.ask(t, strings.Replace(actRequest("grant", `["principal", "add", "driver", "--kind", "agent", "--roles", "driver"]`),
		"May the factory go on?", "Add the driver principal?", 1))
	if err != nil {
		t.Fatal(err)
	}
	fr, v := x.view(t, newer)
	if v.Selected != 0 {
		t.Fatalf("AC3: the newest request is not first: %d", v.Selected)
	}
	before := strings.Join(tui.Render(fr, v, 120, 0), "\n")
	if !strings.Contains(before, "> to do") || !strings.Contains(before, "Add the driver principal?") {
		t.Fatalf("AC3: the selected request is not listed:\n%s", before)
	}
	v = x.approve(t, newer, 'a')
	if !strings.Contains(v.Notice, "principal driver") {
		t.Fatalf("AC3: the act's result is not shown: %q", v.Notice)
	}
	s := x.state(t)
	if p, ok := s.Authority["driver"]; !ok || !slices.Contains(p.Roles, "driver") {
		t.Fatalf("AC3: the act did not run: %+v", s.Authority["driver"])
	}
	if _, ok := s.Authority["keeper"]; ok {
		t.Fatal("AC3: the act of a request that was not selected ran")
	}
	if acted := x.acted(t, newer); len(acted) != 1 || !acted[0].OK {
		t.Fatalf("AC3: the act is not recorded as satelle answer records it: %+v", acted)
	}
	after := strings.Join(tui.Render(frame.Build(s, frame.Settings{}), tui.View{Requests: true}, 120, 0), "\n")
	if strings.Contains(after, "Add the driver principal?") || !strings.Contains(after, "May the factory go on?") ||
		!strings.Contains(after, "Needs you (1):") {
		t.Fatalf("AC3: the answered request's line did not leave the list:\n%s", after)
	}
	if _, v := x.view(t, older); v.Selected != 0 {
		t.Fatalf("AC3: %d", v.Selected)
	}
}
