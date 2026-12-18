package agentcheck

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// factoryProcess is a policy shaped like satelle-2-factory's: claude
// performs the code station; gemini (agy) and grok review through rosters;
// spare is declared and used nowhere.
func factoryProcess() kernel.Process {
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{
		"claude": {Harness: "claude", Family: "anthropic", Model: "opus",
			Launch: []string{"claude", "-p", "{prompt}", "--model", "opus", "--permission-mode", "auto", "--settings", "{settings}"}},
		"gemini": {Harness: "agy", Family: "google", ReadOnly: true,
			Launch: []string{"agy", "--model", "gemini-4-neon-high", "-p", "{prompt}"}},
		"grok": {Harness: "grok", Family: "google", ReadOnly: true,
			Launch: []string{"grok", "-m", "gemini-4-neon", "-p", "{prompt}"}},
		"spare": {Harness: "pi", Family: "other", Launch: []string{"pi", "-p", "{prompt}"}},
	}
	p.Rosters = map[string][]string{"code-review": {"grok", "gemini"}}
	p.Gates = map[string]kernel.Gate{"review": {Kind: "judge", Roster: "code-review"}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Start: "code", Stations: map[string]kernel.Station{
		"code":   {Agent: "claude", Worktree: true, Next: "review"},
		"review": {Gates: []string{"review"}, Terminal: true},
	}}}
	return p
}

// AC2: every harness of the registry (claude, agy, grok, pi, cursor) records
// its program, an identity pattern and the vendor's install route (and its
// sign-in command, for the live fix).
func TestRegistryEntriesAreComplete(t *testing.T) {
	var names []string
	for _, h := range Registry {
		names = append(names, h.Name)
		if h.Program == "" || h.Identity == nil || h.Install == "" || h.SignIn == "" {
			t.Errorf("AC2: %s lacks program, identity, install route or sign-in: %+v", h.Name, h)
		}
		if h.IdentityFlag != "--version" && h.IdentityFlag != "--help" {
			t.Errorf("AC2: %s identity flag %q", h.Name, h.IdentityFlag)
		}
	}
	for _, want := range []string{"claude", "agy", "grok", "pi", "cursor"} {
		if !slices.Contains(names, want) {
			t.Errorf("AC2: registry lacks %s", want)
		}
	}
	// The identities this host's CLIs print (2026-12-16): agy and pi print
	// a bare version, so they are identified by --help's first line.
	cases := map[string]string{"claude": "2.1.348 (Claude Code)", "grok": "grok 2.0.21 (87734434fd21) [unified]",
		"agy": "Usage of agy:", "pi": "pi - AI coding assistant with read, bash, edit, write tools"}
	for name, line := range cases {
		h, _ := Lookup(name)
		if !h.Identity.MatchString(line) {
			t.Errorf("AC2: %s does not identify %q", name, line)
		}
	}
	agy, _ := Lookup("agy")
	pi, _ := Lookup("pi")
	cursor, _ := Lookup("cursor")
	if agy.IdentityFlag != "--help" || pi.IdentityFlag != "--help" || agy.Identity.MatchString("1.5.32") {
		t.Error("AC2: agy and pi must be identified by --help, not a bare version")
	}
	if cursor.Identity.MatchString("Grok Build TUI") || cursor.Identity.MatchString("grok 2.0.21") {
		t.Error("AC2: a grok binary named cursor-agent must not identify as cursor")
	}
	if !ValidNonce(NewNonce()) || ValidNonce("../x") {
		t.Error("nonce validation")
	}
}

// AC1: role and use come from the stations (pinned or selected performers),
// the judge runner's reviewers and the rosters; an unused agent has none.
func TestInventoryRolesAndUses(t *testing.T) {
	u := Inventory(factoryProcess())
	if got := u.Roles["claude"].String(); got != "performer" {
		t.Errorf("AC1: claude role %s", got)
	}
	if got := u.Roles["gemini"].String(); got != "reviewer" {
		t.Errorf("AC1: gemini role %s", got)
	}
	if got := u.Roles["spare"].String(); got != "none" || len(u.UsesOf("spare")) != 0 {
		t.Errorf("AC1: spare role %s uses %v", got, u.UsesOf("spare"))
	}
	if got := u.UsesOf("claude"); !slices.Equal(got, []string{"delivery/code"}) {
		t.Errorf("AC1: claude uses %v", got)
	}
	if got := u.UsesOf("grok"); !slices.Equal(got, []string{"roster:code-review"}) {
		t.Errorf("AC1: grok uses %v", got)
	}
	both := Role{Performer: true, Reviewer: true}
	if both.String() != "both" {
		t.Error("AC1: both")
	}
}

// AC4, AC6: a live launch is judged pass, unavailable (exit 75 or a
// SATELLE-WAIT first line, not a fail), or a failure saying which: exit N,
// timeout after D, or wrong answer, with the output's last 20 lines.
func TestJudgeLiveOutcomes(t *testing.T) {
	nonce := "abc123"
	p := Probe{Nonce: nonce, Prompt: ProbePrompt(nonce), Timeout: 2 * time.Second}
	long := strings.Repeat("line\n", 30) + "last\n"
	cases := []struct {
		name   string
		out    Outcome
		status string
		detail string
		tail   int
	}{
		{"answers", Outcome{Output: []byte("SATELLE-PROBE abc123\n")}, Pass, "", 0},
		{"answers in stream-json", Outcome{Output: []byte(`{"type":"result","result":"SATELLE-PROBE abc123"}` + "\n")}, Pass, "", 0},
		{"echoes the prompt only", Outcome{Output: []byte(ProbePrompt(nonce) + "\n")}, Fail, "wrong answer", 1},
		{"wrong answer", Outcome{Output: []byte("ok\n")}, Fail, "wrong answer", 1},
		{"exit", Outcome{Output: []byte(long), Exit: 3, Err: errors.New("exit status 3")}, Fail, "exit 3", 20},
		{"timeout", Outcome{Output: []byte("thinking\n"), Exit: -1, TimedOut: true}, Fail, "timeout after 2s", 1},
		{"quota", Outcome{Output: []byte("SATELLE-WAIT quota 2026-12-18T01:00:00Z\n"), Exit: 75}, Unavailable, "unavailable (quota) until 2026-12-18T01:00:00Z", 0},
		{"busy without exit 75", Outcome{Output: []byte("SATELLE-WAIT busy\n"), Exit: 1}, Unavailable, "unavailable (busy) until none", 0},
		{"exit 75 bare", Outcome{Exit: 75}, Unavailable, "unavailable (quota)", 0},
		{"not started", Outcome{Exit: -1, Err: errors.New("exec: not found")}, Fail, "could not start", 0},
	}
	for _, c := range cases {
		l := Judge(p, c.out)
		if l.Status != c.status || !strings.Contains(l.Detail, c.detail) || len(l.Tail) != c.tail {
			t.Errorf("AC4/AC6 %s: got %s %q tail %d, want %s %q tail %d", c.name, l.Status, l.Detail, len(l.Tail), c.status, c.detail, c.tail)
		}
	}
	if tail := Tail([]byte(long), 20); tail[len(tail)-1] != "last" {
		t.Errorf("AC6: tail %v", tail)
	}
}

// AC7: exit 0 when every used agent passes or is unavailable; ErrFailed
// (exit 1) when any used agent fails, naming it and what it leaves without
// an agent; an unused agent never changes the result.
func TestSummaryAndExit(t *testing.T) {
	u := Inventory(factoryProcess())
	report := func(name, status string) Report {
		return Report{Agent: name, Uses: u.UsesOf(name), Status: status}
	}
	var w bytes.Buffer
	if err := Summarize(&w, u, []Report{report("claude", Pass), report("gemini", Unavailable), report("grok", Pass), report("spare", Fail)}); err != nil {
		t.Fatalf("AC7: an unused failing agent changed the result: %v\n%s", err, w.String())
	}
	if !strings.Contains(w.String(), "summary: 2 pass, 0 fail, 1 unavailable, 1 unused") {
		t.Errorf("AC7: %s", w.String())
	}
	w.Reset()
	err := Summarize(&w, u, []Report{report("claude", Fail), report("gemini", Fail), report("grok", Fail), report("spare", Pass)})
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("AC7: want ErrFailed, got %v", err)
	}
	out := w.String()
	for _, want := range []string{"fail: claude leaves without an agent: delivery/code", "fail: grok leaves without an agent: roster:code-review", "fail: gemini leaves without an agent: roster:code-review"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC7: missing %q in\n%s", want, out)
		}
	}
	w.Reset()
	err = Summarize(&w, u, []Report{report("claude", Pass), report("gemini", Pass), report("grok", Fail)})
	if !errors.Is(err, ErrFailed) || !strings.Contains(w.String(), "fail: grok (other agents still serve roster:code-review)") {
		t.Errorf("AC7: covered failure: %v\n%s", err, w.String())
	}
}

func TestAC2DoctorAgentsWarnsAtEachStationDispatchingAHeadlessClaudeWithoutACommandMode(t *testing.T) {
	p := factoryProcess()
	claude := p.Agents["claude"]
	claude.Launch = []string{"claude", "-p", "{prompt}", "--settings", "{settings}"}
	p.Agents["claude"] = claude
	p.Workflows["substrate"] = kernel.Flow{Start: "edit", Stations: map[string]kernel.Station{
		"edit": {Agent: "claude", Worktree: true, Terminal: true},
	}}
	o := Options{Process: p, LookPath: func(string) (string, error) { return "", errors.New("not found") }}
	r := checkAgent(t.Context(), o, Inventory(p), "claude")
	var stations []string
	for _, w := range r.Warnings {
		if strings.Contains(w, kernel.HeadlessPermissionCode) && strings.Contains(w, "permission-mode=default") {
			station, _, _ := strings.Cut(strings.TrimPrefix(w, "station "), " ")
			stations = append(stations, station)
		}
	}
	if !slices.Equal(stations, []string{"delivery/code", "substrate/edit"}) {
		t.Fatalf("AC2: warnings %q", r.Warnings)
	}
	var out bytes.Buffer
	Print(&out, r)
	if !strings.Contains(out.String(), "warning: station delivery/code dispatches it: headless-permission-mode") {
		t.Errorf("AC2: printed %s", out.String())
	}
	if r := checkAgent(t.Context(), o, Inventory(p), "gemini"); len(r.Warnings) != 0 {
		t.Errorf("AC2: a reviewer of another harness warned: %q", r.Warnings)
	}
	o.Accepted = func(key string) bool { return strings.HasPrefix(key, kernel.HeadlessPermissionCode+"@") }
	if r := checkAgent(t.Context(), o, Inventory(p), "claude"); len(r.Warnings) != 0 {
		t.Errorf("AC5: an accepted advisory still warns: %q", r.Warnings)
	}
}
