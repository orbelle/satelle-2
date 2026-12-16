package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

// Story sto_d3626b04 (SPEC 22.3 decisions 3 and 4): declared backup
// agents, chained in order, stand in for a cooling agent.

// pinBackups pins the code station to claude, whose launch is out of
// quota, and declares claude's backups: b1 (also out of quota) then b2
// (the working fake agent), each with a principal holding developer.
func pinBackups(t *testing.T, x *driverFixture) {
	t.Helper()
	quota := filepath.Join(x.agentDir, "quota.sh")
	writeFile(t, quota, "#!/bin/sh\necho 'SATELLE-WAIT quota 2099-01-01T00:00:00Z'\necho 'usage limit reached'\nexit 75\n")
	if err := os.Chmod(quota, 0o755); err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(x.agentDir, "agent.sh")
	path := filepath.Join(x.project, "agents.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	agents := strings.Replace(string(b), `launch = ["`+agent+`", "{prompt}"]`+"\n\n[agents.pricey]",
		`launch = ["`+quota+`", "{prompt}"]`+"\nbackup = [\"b1\", \"b2\"]\n\n[agents.pricey]", 1)
	agents += `
[agents.b1]
harness = "fake"
family = "anthropic"
launch = ["` + quota + `", "{prompt}"]

[agents.b2]
harness = "fake"
family = "anthropic"
spend = "paid"
launch = ["` + agent + `", "{prompt}"]
`
	writeFile(t, path, agents)
	flowPath := filepath.Join(x.project, "workflows", "delivery.toml")
	b, err = os.ReadFile(flowPath)
	if err != nil {
		t.Fatal(err)
	}
	flow := strings.Replace(string(b), "task = \"code\"\nrisk = \"medium\"\n", "agent = \"claude\"\n", 1)
	writeFile(t, flowPath, strings.Replace(flow, "version = 1\n", "version = 2\n", 1))
	for _, name := range []string{"b1", "b2"} {
		x.c.expect(0, x.repo, "principal", "add", name, "--kind", "agent", "--roles", "developer")
	}
	commit(t, x.repo, "pin claude with backups")
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

// AC2, AC7: at a code station pinned to claude with backup = ["b1", "b2"]
// and claude out of quota, the driver dispatches b1 (fallback, instead of
// claude, position 1, why "claude unavailable until T (quota)"); b1's
// launch proves unavailable, is recorded and cools, and the item is
// dispatched again to b2 at position 2, agent.selected saying why b1 was
// passed over. Neither unavailable launch counts toward abandonment.
func TestTheBackupChainIsWalkedOneLaunchAtATime(t *testing.T) {
	x := driverRepo(t, false)
	pinBackups(t, x)
	id := x.story(t, "backups stand in", "")
	s, log := x.until(t, 10, func(s *factory.State) bool { return s.Items[id].Station != "code" })
	u := unavailableOf(t, s, id)
	if len(u) != 2 || u[0].Agent != "claude" || u[1].Agent != "b1" || u[1].Cause != "quota" || u[1].Role != "performer" {
		t.Fatalf("agent.unavailable: %+v\n%s", u, log)
	}
	sels := evidenceOf[driver.Selection](t, s, factory.OpSelected, id)
	var chosen []driver.Selection
	for _, sel := range sels {
		if sel.Chosen != "" && sel.Station == "code" {
			chosen = append(chosen, sel)
		}
	}
	if len(chosen) != 3 || chosen[0].Chosen != "claude" || chosen[0].Fallback {
		t.Fatalf("selections: %+v\n%s", chosen, log)
	}
	b1, b2 := chosen[1], chosen[2]
	if b1.Chosen != "b1" || !b1.Fallback || b1.InsteadOf != "claude" || b1.Position != 1 ||
		!strings.HasPrefix(b1.Why, "claude unavailable until 2099-01-01T00:00:00Z (quota)") {
		t.Fatalf("b1 selection: %+v", b1)
	}
	if b2.Chosen != "b2" || !b2.Fallback || b2.InsteadOf != "claude" || b2.Position != 2 || b2.Spend != "paid" ||
		!strings.Contains(b2.Why, "passed over b1 (position 1): unavailable until 2099-01-01T00:00:00Z (quota)") {
		t.Fatalf("b2 selection: %+v", b2)
	}
	launches := evidenceOf[launchRecord](t, s, factory.OpLaunch, id)
	if len(launches) != 3 || launches[2].Agent != "b2" {
		t.Fatalf("launches: %+v", launches)
	}
	if s.Lapses(id) != 0 || s.Items[id].Hold != nil {
		t.Fatalf("lapses %d, hold %+v", s.Lapses(id), s.Items[id].Hold)
	}
}

// AC6: a backup naming an agent agents.toml does not declare, or the
// agent itself, fails satelle validate with the file and the agent; two
// agents naming each other pass.
func TestValidateRefusesABadBackup(t *testing.T) {
	x := driverRepo(t, false)
	path := filepath.Join(x.project, "agents.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mutual := strings.Replace(string(b), "\n[agents.pricey]\n", "\nbackup = [\"pricey\"]\n\n[agents.pricey]\nbackup = [\"claude\"]\n", 1)
	writeFile(t, path, mutual)
	if code, stdout, stderr := x.c.exec(x.repo, "", nil, "validate"); code != 0 || strings.Contains(stdout+stderr, "backup") {
		t.Fatalf("two agents naming each other refused:\n%s%s", stdout, stderr)
	}
	bad := strings.Replace(string(b), "\n[agents.pricey]\n", "\nbackup = [\"ghost\", \"claude\"]\n\n[agents.pricey]\n", 1)
	writeFile(t, path, bad)
	code, stdout, stderr := x.c.exec(x.repo, "", nil, "validate")
	out := stdout + stderr
	if code == 0 {
		t.Fatalf("validate passed:\n%s", out)
	}
	for _, want := range []string{".satelle/agents.toml", "agents.claude.backup[0]", `agent "claude" names backup "ghost", which agents.toml does not declare`,
		"agents.claude.backup[1]", `agent "claude" names itself as its backup`} {
		if !strings.Contains(out, want) {
			t.Errorf("validate does not say %q:\n%s", want, out)
		}
	}
}
