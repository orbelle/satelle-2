package kernel

import (
	"strings"
	"testing"
)

func TestLauncherSet(t *testing.T) {
	p := Process{}
	set, err := p.LauncherSet()
	if err != nil || set.Default != Headless || len(set.Declared) != 0 {
		t.Fatalf("empty: %+v %v", set, err)
	}
	p.Launchers = map[string]any{
		"default": "hc", "fallback": "headless",
		"hc":   []any{"hc", "run", "--bg", "--name", "{session}", "--cwd", "{dir}", "--", "{launch}"},
		"tmux": map[string]any{"start": []any{"tmux", "new", "-d", "{launch}"}, "alive": []any{"tmux", "has", "-t", "{session}"}},
	}
	set, err = p.LauncherSet()
	if err != nil || set.Default != "hc" || set.Fallback != Headless || len(set.Declared["hc"].Start) != 9 || len(set.Declared["tmux"].Alive) != 4 {
		t.Fatalf("declared: %+v %v", set, err)
	}
	if l, ok := set.Get(Headless); !ok || l.Name != Headless {
		t.Fatal("headless is built in")
	}
	for name, bad := range map[string]map[string]any{
		"no launch":    {"x": []any{"x", "run"}},
		"headless":     {"headless": []any{"{launch}"}},
		"undeclared":   {"default": "nope"},
		"unknown key":  {"x": map[string]any{"start": []any{"{launch}"}, "kill": []any{"y"}}},
		"stop alone":   {"x": map[string]any{"start": []any{"{launch}"}, "stop": []any{"y"}}},
		"not a string": {"x": []any{1, "{launch}"}},
	} {
		p.Launchers = bad
		if _, err := p.LauncherSet(); err == nil {
			t.Errorf("%s: accepted %v", name, bad)
		}
	}
}

func TestSuitsAndPerformers(t *testing.T) {
	p := Process{}
	p.Agents = map[string]Agent{
		"cheap":  {SuitedTo: []string{"code"}, MaxRisk: "medium"},
		"low":    {SuitedTo: []string{"code"}},
		"judge":  {SuitedTo: []string{"code"}, MaxRisk: "high", ReadOnly: true},
		"review": {SuitedTo: []string{"review"}, MaxRisk: "high"},
	}
	st := Station{Task: "code", Risk: "medium", Worktree: true}
	if got := strings.Join(p.Performers(st), ","); got != "cheap" {
		t.Fatalf("performers %s", got)
	}
	if why := p.Agents["low"].Suits(st); !strings.Contains(why, "max_risk low") {
		t.Fatal(why)
	}
	if why := p.Agents["judge"].Suits(st); !strings.Contains(why, "read-only") {
		t.Fatal(why)
	}
	if got := p.Performers(Station{Agent: "review", Task: "code"}); len(got) != 1 || got[0] != "review" {
		t.Fatalf("pinned: %v", got)
	}
	if !st.Performed() || (Station{}).Performed() {
		t.Fatal("Performed")
	}
	if Level("", "medium") != 1 || Level("huge", "low") != -1 {
		t.Fatal("levels")
	}
}

func TestDiagnosePool(t *testing.T) {
	p := Process{}
	p.Name = "x"
	p.Agents = map[string]Agent{"a": {Harness: "h", Family: "f", Launch: []string{"a"}, SuitedTo: []string{"code"}, MaxRisk: "extreme", Cost: "free", Launcher: "ghost"}}
	p.Driver.MaxParallel = -1
	p.Workflows = map[string]Flow{"w": {Name: "w", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]Station{
		"code": {Task: "plan", Risk: "low", Role: "developer", Next: "done"},
		"done": {Terminal: true},
	}}}
	var msgs []string
	for _, d := range p.Diagnose(Authority{}) {
		if d.Severity == SeverityError {
			msgs = append(msgs, d.Location+": "+d.Message)
		}
	}
	all := strings.Join(msgs, "\n")
	for _, want := range []string{"agents.a.max_risk", "agents.a.cost", "agents.a.launcher", "driver", "no agent in the pool suits task \"plan\""} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
}

// AC3: [driver] git_name and git_email are both set or neither, and each must
// be a value Git can write into an author line.
func TestDriverGitIdentityValidation(t *testing.T) {
	for _, c := range []struct {
		d     Driver
		where string
	}{
		{Driver{GitName: "Satelle"}, "driver"},
		{Driver{GitEmail: "bot@example.com"}, "driver"},
		{Driver{GitName: "   ", GitEmail: "bot@example.com"}, "driver.git_name"},
		{Driver{GitName: "Bot <x>", GitEmail: "bot@example.com"}, "driver.git_name"},
		{Driver{GitName: "Bot", GitEmail: "not-an-email"}, "driver.git_email"},
		{Driver{GitName: "Bot", GitEmail: "bot @example.com"}, "driver.git_email"},
		{Driver{GitName: "Bot", GitEmail: "<bot@example.com>"}, "driver.git_email"},
	} {
		ds := c.d.diagnoseGitIdentity()
		found := false
		for _, d := range ds {
			if d.Severity == SeverityError && d.Location == c.where && strings.Contains(d.Suggestion, "set both git_name and git_email") {
				found = true
			}
		}
		if !found {
			t.Errorf("AC3: %+v: no error at %s in %+v", c.d, c.where, ds)
		}
	}
	if ds := (Driver{GitName: "Satelle"}).diagnoseGitIdentity(); ds[0].Message != "git_name and git_email must be set together" {
		t.Errorf("AC3: %+v", ds)
	}
	for _, ok := range []Driver{{}, {GitName: "Factory Bot", GitEmail: "bot@factory.example"}} {
		if ds := ok.diagnoseGitIdentity(); len(ds) != 0 {
			t.Errorf("AC3: %+v: unexpected %+v", ok, ds)
		}
	}
	// Through Diagnose, as satelle validate reports it.
	p := Process{}
	p.Name = "x"
	p.Driver.GitEmail = "bot@example.com"
	found := false
	for _, d := range p.Diagnose(Authority{}) {
		if d.Severity == SeverityError && d.Location == "driver" && d.Message == "git_name and git_email must be set together" {
			found = true
		}
	}
	if !found {
		t.Error("AC3: Diagnose does not report a lone git_email")
	}
	if n, e := (Driver{}).GitIdentity(); n != DefaultGitName || e != DefaultGitEmail {
		t.Errorf("AC1: default identity %s <%s>", n, e)
	}
}

// AC3 (sto_5dd8de3f): a negative [driver] max_reviewers is an error at
// driver.max_reviewers; zero or unset means the default, DefaultMaxReviewers.
func TestDriverMaxReviewersValidation(t *testing.T) {
	p := Process{}
	p.Name = "x"
	p.Driver.MaxReviewers = -1
	found := false
	for _, d := range p.Diagnose(Authority{}) {
		if d.Severity == SeverityError && d.Location == "driver.max_reviewers" {
			found = true
		}
	}
	if !found {
		t.Fatalf("AC3: no error at driver.max_reviewers in %+v", p.Diagnose(Authority{}))
	}
	for n, want := range map[int]int{0: DefaultMaxReviewers, 1: 1, 3: 3} {
		p.Driver.MaxReviewers = n
		for _, d := range p.Diagnose(Authority{}) {
			if d.Location == "driver.max_reviewers" {
				t.Errorf("AC3: max_reviewers %d: unexpected %+v", n, d)
			}
		}
		if got := p.Driver.ReviewLimit(); got != want {
			t.Errorf("max_reviewers %d: effective limit %d, want %d", n, got, want)
		}
	}
}

// AC2 (sto_69e4c958): a negative [driver] max_gates is an error at
// driver.max_gates; zero or unset is no limit.
func TestDriverMaxGatesValidation(t *testing.T) {
	p := Process{}
	p.Name = "x"
	for n, refused := range map[int]bool{-1: true, 0: false, 2: false} {
		p.Driver.MaxGates = n
		found := false
		for _, d := range p.Diagnose(Authority{}) {
			if d.Severity == SeverityError && d.Location == "driver.max_gates" {
				found = true
			}
		}
		if found != refused {
			t.Errorf("AC2: max_gates = %d refused %v, want %v", n, found, refused)
		}
	}
}
