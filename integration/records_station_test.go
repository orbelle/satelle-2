package integration

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
)

const planStation = `plan = { agent = "claude", role = "developer", worktree = false, outputs = ["plan"], gates = ["story-shape"], return = "plan", rounds = 3, next = "done" }
`

func recordsRepo(t *testing.T) *driverFixture {
	t.Helper()
	return driverRepoTuned(t, false, func(project string) {
		path := filepath.Join(project, "workflows", "delivery.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		flow := strings.Replace(string(b), backlogLine, "backlog = { gates = [\"story-shape\"], next = \"plan\" }\n"+planStation, 1)
		writeFile(t, path, flow)
	})
}

func (x *driverFixture) agentFile(t *testing.T, name, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(x.agentDir, name+"-"+id))
	if err != nil {
		t.Fatalf("the agent left no %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func presentsOf(s *factory.State, id string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpPresent && e.Subject == id {
			out = append(out, e)
		}
	}
	return out
}

func TestAC1AC2AC3RecordsStationReadsMainAttachesAndPresentsWithoutARevision(t *testing.T) {
	t.Parallel()
	x := recordsRepo(t)
	id := x.story(t, "a plan before code", "records")
	main := strings.TrimSpace(git(t, x.repo, "rev-parse", "main"))
	s, log := x.until(t, 6, func(s *factory.State) bool { return s.Items[id].Station == "done" || s.Items[id].Done })

	checkouts := evidenceOf[struct {
		Revision string `json:"revision"`
	}](t, s, factory.OpCheckout, id)
	if len(checkouts) != 1 || checkouts[0].Revision != main {
		t.Fatalf("AC1: checkout records %+v, want main at %s\n%s", checkouts, main, log)
	}
	if got := x.agentFile(t, "read", id); got != main {
		t.Fatalf("AC1: the session read %s, not the recorded revision %s", got, main)
	}
	if got := x.agentFile(t, "branch", id); got != "detached" {
		t.Fatalf("AC1: the session's checkout is on %q, not detached", got)
	}
	launches := evidenceOf[launchRecord](t, s, factory.OpLaunch, id)
	if len(launches) != 1 || launches[0].Worktree != gitx.CheckoutPath(x.wtRoot, id) {
		t.Fatalf("AC1: launched in %+v, want %s", launches, gitx.CheckoutPath(x.wtRoot, id))
	}
	if b := strings.TrimSpace(git(t, x.repo, "branch", "--list", gitx.StoryBranch(id))); b != "" {
		t.Fatalf("AC1: a story branch was created: %s", b)
	}
	if b := strings.TrimSpace(git(t, x.repo, "ls-remote", "origin", gitx.StoryBranch(id))); b != "" {
		t.Fatalf("AC1: a story branch was pushed: %s", b)
	}
	for _, e := range s.Events {
		if e.Subject == id && (e.Operation == factory.OpWorktree || e.Operation == factory.OpPush) {
			t.Fatalf("AC1: %s recorded for a station without a worktree: %s", e.Operation, e.Evidence)
		}
	}

	refused, err := s.Observations(factory.OpWouldRefuse)
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, e := range refused {
		var ev struct{ Rule, Path string }
		_ = json.Unmarshal([]byte(e.Evidence), &ev)
		named = named || e.Subject == id && ev.Rule == "read-only-checkout" && ev.Path == "plan.md"
	}
	if !named {
		t.Fatalf("AC3: no would_refuse in observe mode names rule read-only-checkout for plan.md: %+v", refused)
	}
	if _, err := os.Stat(filepath.Join(gitx.CheckoutPath(x.wtRoot, id), "plan.md")); err == nil {
		t.Fatal("AC3: the refused write reached the checkout")
	}

	presents := presentsOf(s, id)
	if len(presents) != 1 || presents[0].Station != "plan" {
		t.Fatalf("AC2: presentations %+v", presents)
	}
	var p struct {
		Revision *string `json:"revision"`
		Base     string  `json:"base"`
		Records  []struct {
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"records"`
	}
	if err := json.Unmarshal([]byte(presents[0].Evidence), &p); err != nil {
		t.Fatal(err)
	}
	if p.Revision != nil || p.Base != main || len(p.Records) != 1 || p.Records[0].Name != "plan" {
		t.Fatalf("AC2: presented %s, want the plan record, base %s and no revision", presents[0].Evidence, main)
	}
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := f.Blob(p.Records[0].SHA256)
	if err != nil || strings.TrimSpace(string(body)) != "the plan for "+id {
		t.Fatalf("AC2: the plan record holds %q (%v)", body, err)
	}
	gated := false
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpGateResult && e.Station == "plan" && e.Sequence > presents[0].Sequence {
			gated = true
		}
	}
	if !gated || !strings.Contains(x.agentFile(t, "done", id), "presented "+id+" with records plan and no revision") {
		t.Fatalf("AC2: the station's gates did not take the records: done said %q\n%s", x.agentFile(t, "done", id), log)
	}
}

func TestAC4DoneWithoutTheRequiredRecordIsRefusedNamingIt(t *testing.T) {
	t.Parallel()
	x := recordsRepo(t)
	id := x.story(t, "a plan never attached", "records-missing")
	s, log := x.until(t, 4, func(s *factory.State) bool {
		_, err := os.Stat(filepath.Join(x.agentDir, "done-"+id))
		return err == nil
	})
	out := x.agentFile(t, "done", id)
	if !strings.Contains(out, "requires the records plan") || !strings.Contains(out, "attached no plan") {
		t.Fatalf("AC4: done was not refused naming the missing record: %s\n%s", out, log)
	}
	if len(presentsOf(s, id)) != 0 {
		t.Fatalf("AC4: a refused done presented: %+v", presentsOf(s, id))
	}
	if st := s.Items[id].Station; st != "plan" {
		t.Fatalf("AC4: the story moved to %s", st)
	}
}

func recordsRepoWith(t *testing.T, plan string) *driverFixture {
	t.Helper()
	return driverRepoTuned(t, false, func(project string) {
		path := filepath.Join(project, "workflows", "delivery.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, strings.Replace(string(b), backlogLine, "backlog = { gates = [\"story-shape\"], next = \"plan\" }\n"+plan, 1))
		settings := filepath.Join(project, "satelle.toml")
		b, err = os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, settings, strings.Replace(string(b), "[members.self.commands]\n",
			"[members.self.commands]\nplanned = 'grep -q \"the plan for\" \"$SATELLE_RECORDS/plan\" || { echo \"SATELLE-FINDING no-plan the plan record is not in $SATELLE_RECORDS\"; exit 1; }'\n", 1))
		gates := filepath.Join(project, "gates.toml")
		b, err = os.ReadFile(gates)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, gates, string(b)+"planned = { kind = \"check\", command = \"planned\", mode = \"enforce\" }\n")
	})
}

func TestAC2RecordsReachTheStationsGatesOfEveryKind(t *testing.T) {
	t.Parallel()
	const reviewStation = `next = "plan-review" }
plan-review = { gates = ["review"], return = "plan", rounds = 3, next = "done" }
`
	for _, c := range []struct{ name, gates, next, gate string }{
		{"ungated", "", "", ""},
		{"command check", `gates = ["planned"], return = "plan", rounds = 3, `, "", "planned"},
		{"judge", `gates = ["review"], return = "plan", rounds = 3, `, "", "review"},
		{"ungated then a review station", "", reviewStation, "review"},
		{"command check then a review station", `gates = ["planned"], return = "plan", rounds = 3, `, reviewStation, "review"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			next := cmp.Or(c.next, `next = "done" }
`)
			x := recordsRepoWith(t, `plan = { agent = "claude", role = "developer", worktree = false, outputs = ["plan"], `+c.gates+next)
			id := x.story(t, "a plan reviewed before code", "records")
			writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
			s, log := x.until(t, 8, func(s *factory.State) bool { return s.Items[id].Done })
			presents := presentsOf(s, id)
			if len(presents) != 1 || presents[0].Station != "plan" {
				t.Fatalf("AC2: presentations %+v\n%s", presents, log)
			}
			if c.gate == "" {
				return
			}
			passed := false
			for _, r := range evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id) {
				if r.Gate == c.gate {
					passed = r.Result == "pass" && r.Revision == "" && r.Base == strings.TrimSpace(git(t, x.repo, "rev-parse", "main"))
				}
			}
			if !passed {
				t.Fatalf("AC2: gate %s did not pass on the records with no revision\n%s", c.gate, log)
			}
			if c.gate == "review" {
				if _, err := os.Stat(filepath.Join(x.agentDir, "reviews-"+id)); err != nil {
					t.Fatalf("AC2: no reviewer read the records: %v", err)
				}
			}
		})
	}
}

func TestAC2RecordsPresentedAfterAPushedTreeReachTheStationsGates(t *testing.T) {
	t.Parallel()
	x := driverRepoTuned(t, false, func(project string) {
		path := filepath.Join(project, "workflows", "delivery.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		flow := strings.Replace(string(b), "rounds = 3\nnext = \"unit\"\n", "rounds = 3\nnext = \"plan\"\n", 1)
		flow = strings.Replace(flow, backlogLine, backlogLine+"\n"+`plan = { agent = "claude", role = "developer", worktree = false, outputs = ["plan"], gates = ["planned", "review"], return = "plan", rounds = 3, next = "done" }`, 1)
		writeFile(t, path, flow)
		settings := filepath.Join(project, "satelle.toml")
		b, err = os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, settings, strings.Replace(string(b), "[members.self.commands]\n",
			"[members.self.commands]\nplanned = 'grep -q \"the plan for\" \"$SATELLE_RECORDS/plan\"'\n", 1))
		gates := filepath.Join(project, "gates.toml")
		b, err = os.ReadFile(gates)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, gates, string(b)+"planned = { kind = \"check\", command = \"planned\", mode = \"enforce\" }\n")
	})
	id := x.story(t, "a plan after the code", "work-then-records")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	s, log := x.until(t, 10, func(s *factory.State) bool { return s.Items[id].Done })
	if s.Items[id].Git == nil || s.Items[id].Git.Pushed == "" {
		t.Fatalf("AC2: the code station pushed no tree before the records station\n%s", log)
	}
	gates := map[string]string{}
	for _, r := range evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id) {
		if r.Revision == "" {
			gates[r.Gate] = r.Result
		}
	}
	if gates["planned"] != "pass" || gates["review"] != "pass" {
		t.Fatalf("AC2: the records station's gates on its records: %v\n%s", gates, log)
	}
}
