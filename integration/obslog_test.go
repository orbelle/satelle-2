package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/observe"
)

// satelleCode runs satelle in the repository and returns its exit code and
// combined output, failing only when it cannot run.
func (c *claudeRepo) satelleCode(args ...string) (int, string) {
	c.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir = c.root
	cmd.Env = commandEnv(c.t, gitEnv(filepath.Dir(c.root))...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return exit.ExitCode(), string(out)
	case err != nil:
		c.t.Fatalf("satelle %v: %v", args, err)
	}
	return 0, string(out)
}

// sto_dc54c163 AC1, AC5, AC7: under an applied policy the claude hooks'
// status --observe lists them by observation ID, satelle classify ID tp|fp
// classifies one, and satelle doctor verifies the log against its anchors,
// reporting a line changed after an anchor as tampered and exiting non-zero.
func TestHookObservationsInTheLogEndToEnd(t *testing.T) {
	c := newClaudeRepo(t)
	toml := "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n[orchestrator]\nharness = \"claude\"\n"
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	for p, body := range map[string]string{".satelle/satelle.toml": toml, ".satelle/workflows/delivery.toml": flow} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(c.root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(c.root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	c.git("commit", "-q", "-m", "policy")
	c.satelle(nil, "policy", "apply", "main")
	c.satelle(nil, "install", "--harness", "claude")
	runtime := filepath.Join(c.root, ".satelle", "runtime")
	before, err := factory.ReadSnapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"pre_write.json", "pre_edit_satelle.json"} {
		c.shim("PreToolUse", f)
	}
	s, err := factory.ReadSnapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sequence != before.Sequence || s.Events[s.Sequence-1].Hash != before.Events[before.Sequence-1].Hash {
		t.Fatal("hook observations moved the ledger head")
	}
	lines, err := s.ObservationLines()
	if err != nil || len(lines) != 2 || lines[0].Op != factory.OpWouldRefuse || lines[1].Op != factory.OpWouldRefuse {
		t.Fatalf("observation log: %+v %v", lines, err)
	}

	var groups []observe.Group
	if err := json.Unmarshal([]byte(c.satelle(nil, "status", "--observe", "--json")), &groups); err != nil {
		t.Fatal(err)
	}
	var refusal *observe.Refusal
	for _, g := range groups {
		for i, r := range g.Refusals {
			if r.Observation == lines[1].ID {
				refusal = &g.Refusals[i]
			}
		}
	}
	if refusal == nil || refusal.Class != "unclassified" || refusal.Event != 0 {
		t.Fatalf("status --observe: %+v", groups)
	}
	if out := c.satelle(nil, "classify", lines[1].ID, "fp"); !strings.Contains(out, "observation "+lines[1].ID+" classified fp") {
		t.Fatal(out)
	}
	if out := c.satelle(nil, "status", "--observe"); !strings.Contains(out, "would_refuse "+lines[1].ID+" ") || !strings.Contains(out, " fp refuse") {
		t.Fatalf("the class in the report: %s", out)
	}
	if code, out := c.satelleCode("classify", "obs_none", "tp"); code == 0 {
		t.Fatalf("classified a missing observation: %s", out)
	}

	// classify was a command: its transaction anchored both lines.
	if code, out := c.satelleCode("doctor"); code != 0 || !strings.Contains(out, "observations: 2 lines") {
		t.Fatalf("doctor on an untouched log: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(runtime, factory.LedgerDB)); err == nil {
		tamperLogTable(t, runtime)
	} else {
		tamperLogFile(t, filepath.Join(runtime, "observations", "log.jsonl"))
	}
	code, out := c.satelleCode("doctor")
	if code == 0 || !strings.Contains(out, "observation log tampered: line 1") {
		t.Fatalf("doctor on a tampered log: %d %s", code, out)
	}
}

func tamperLogFile(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(b, []byte(`"rule":"no-lease"`), []byte(`"rule":"edited!"`), 1)
	if bytes.Equal(tampered, b) {
		t.Fatalf("fixture: no no-lease line in %s", b)
	}
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
}

func tamperLogTable(t *testing.T, runtime string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(runtime, "observations", "log.jsonl")); err == nil {
		t.Fatal("the SQLite store kept a file log beside its observations table")
	}
	db, err := sql.Open("sqlite", filepath.Join(runtime, factory.LedgerDB))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TRIGGER observations_no_update"); err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec(`UPDATE observations SET evidence = replace(evidence, '"rule":"no-lease"', '"rule":"edited!"') WHERE line = 1`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatal("fixture: no first line to change")
	}
}
