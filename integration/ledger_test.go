package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type cli struct {
	t     *testing.T
	bin   string
	env   []string
	slots string // the test's own gate slot directory (SATELLE_GATE_LOCK of its commands)
}

func newCLI(t *testing.T) *cli {
	t.Helper()
	clearSatelleEnv(t)
	bin := testutil.Executable(testutil.TempDir(t), "satelle")
	buildSatelle(t, bin)
	// The test's own gate slot travels in the command environment, not the
	// process's, so tests using a cli can run in parallel.
	slots := t.TempDir()
	return &cli{t: t, bin: bin, env: []string{gate.LockDirEnv + "=" + slots}, slots: slots}
}

func (c *cli) run(dir string, ok bool, input string, args ...string) string {
	c.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(input)
	cmd.Env = cleanEnv(c.env...)
	out, err := cmd.Output()
	if (err == nil) != ok {
		stderr := ""
		if exit, isExit := err.(*exec.ExitError); isExit {
			stderr = string(exit.Stderr)
		}
		c.t.Fatalf("satelle %v: want success=%v: %v %s %s", args, ok, err, out, stderr)
	}
	return string(out)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

// Stage 1: a blank install records only the owner, a story gets a prefixed
// ID and attributed, chained events, and status --json prints the frame.
func TestBlankInitStoryNewAndStatusFrame(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	c.env = append(c.env, "SATELLE_SESSION=fixture-session")
	repo := filepath.Join(testutil.TempDir(t), "my-repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q")
	git(t, repo, "remote", "add", "origin", "git@github.com:me/my-repo.git")
	out := c.run(repo, true, "", "init")
	if !strings.Contains(out, "no workflow") {
		t.Fatalf("init output: %s", out)
	}
	c.run(repo, false, "", "init")

	project := filepath.Join(repo, ".satelle")
	settings, err := os.ReadFile(filepath.Join(project, "satelle.toml"))
	if err != nil || string(settings) != "name = \"my-repo\"\nmode = \"observe\"\n\n[members.self]\norigin = \"git@github.com:me/my-repo.git\"\n" {
		t.Fatalf("satelle.toml: %q %v", settings, err)
	}
	if got := git(t, repo, "ls-files", "--others", "--exclude-standard"); got != ".satelle/.gitignore\n.satelle/satelle.toml\n" {
		t.Fatalf("tracked files after init: %q", got)
	}
	entries, err := os.ReadDir(project)
	if err != nil || len(entries) != 3 {
		t.Fatalf("init wrote more than settings, ignores and runtime: %v %v", entries, err)
	}
	for _, unwanted := range []string{"workflows", "gates.toml", "agents.toml", "requests.toml", "skills"} {
		if _, err := os.Stat(filepath.Join(project, unwanted)); err == nil {
			t.Fatalf("blank init wrote %s", unwanted)
		}
	}

	story := filepath.Join(testutil.TempDir(t), "story.md")
	if err := writeLocked(story, []byte("+++\ntitle = \"Report lease holder in status\"\norigin = \"bootstrap\"\n+++\n"+
		"## Intent\nOperators can see which agent holds each story.\n## Acceptance\n"+
		"- Given a leased story, when I run satelle status, then holder, station and epoch are shown.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first := strings.TrimSpace(c.run(repo, true, "", "story", "new", story))
	if !regexp.MustCompile(`^sto_[0-9a-f]{8}$`).MatchString(first) {
		t.Fatalf("story ID %q", first)
	}
	second := strings.TrimSpace(c.run(filepath.Join(repo), true, "+++\ntitle = \"From stdin\"\n+++\n", "story", "new", "-"))
	if second == first {
		t.Fatal("reused a story ID")
	}
	c.run(repo, false, "+++\nmember = \"self\"\n+++\n", "story", "new", "-")
	c.run(repo, false, "+++\ntitle = \"x\"\nmember = \"ghost\"\n+++\n", "story", "new", "-")
	c.run(repo, false, "+++\ntitle = \"x\"\n+++\n", "-actor", "mallory", "story", "new", "-")
	c.run(repo, false, "", "story", "new")
	c.run(repo, false, "", "story", "old", story)

	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.run(repo, true, "", "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if fr.Factory != "my-repo" || fr.Mode != "observe" || fr.Policy != "" || fr.Ledger.Schema != ledger.Schema ||
		fr.Ledger.Seq != 5 || !strings.HasPrefix(fr.Ledger.HubID, "hub_") || len(fr.Stories) != 2 {
		t.Fatalf("frame: %+v", fr)
	}
	if s := fr.Stories[0]; s.ID != first || s.Title != "Report lease holder in status" || s.State != "queued" || s.Member != "self" {
		t.Fatalf("first story: %+v", s)
	}
	c.run(repo, false, "", "status", "--yaml")
	c.run(repo, false, "", "status", "--raw", "--json")

	if plain, once := c.run(repo, true, "", "status"), c.run(repo, true, "", "tui", "--once"); plain != once || !strings.Contains(plain, first) || !strings.Contains(plain, "my-repo") {
		t.Fatalf("plain status:\n%s\ntui --once:\n%s", plain, once)
	}

	var s factory.State
	if err := json.Unmarshal([]byte(c.run(repo, true, "", "status", "--raw")), &s); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Verify(s.Events); err != nil {
		t.Fatal(err)
	}
	ops := []string{}
	for _, e := range s.Events {
		ops = append(ops, e.Operation)
		if e.Operation == factory.OpSeal && e.ActorKind == ledger.KindSatelle {
			continue // the store's own seal at creation (SPEC 9.4)
		}
		if e.ActorKind != ledger.KindPerson || e.Session != "fixture-session" || e.Host == "" || e.At == "" {
			t.Fatalf("unattributed event: %+v", e)
		}
	}
	if strings.Join(ops, ",") != "init,principal.add,store.seal,story.new,story.new" {
		t.Fatalf("events: %v", ops)
	}
	if len(s.Authority) != 1 || len(s.Config.Flow.Stations)+len(s.Config.Workflows) != 0 {
		t.Fatalf("blank install gained authority or workflow: %+v", s)
	}
	for _, p := range s.Authority {
		if !p.Person || strings.Join(p.Roles, ",") != "owner,operator,intake" {
			t.Fatalf("owner: %+v", p)
		}
	}
	if s.Items[first].Fields["acceptance"] == "" || s.Items[first].Fields["origin"] != "bootstrap" {
		t.Fatalf("story fields: %+v", s.Items[first].Fields)
	}

	// Tampering with the recorded history stops every reader. The ledger
	// is runtime/ledger.db: the head row's sealed state and the events.
	runtime := filepath.Join(project, "runtime")
	restore := tamperLedgerDB(t, runtime, func(db *sql.DB) error {
		var state []byte
		if err := db.QueryRow("SELECT state FROM head").Scan(&state); err != nil {
			return err
		}
		_, err := db.Exec("UPDATE head SET state = ?", bytes.Replace(state, []byte("Report lease"), []byte("Rewrote lease"), 1))
		return err
	})
	// Item fields are bound to the chain by store integrity (stage 4, SPEC
	// 9.4): rewriting a title in the snapshot is refused like a rewritten event.
	c.run(repo, false, "", "status", "--json")
	c.run(repo, false, "+++\ntitle = \"After tampering\"\n+++\n", "story", "new", "-")
	restore()
	restore = tamperLedgerDB(t, runtime, func(db *sql.DB) error {
		var seq uint64
		var canonical []byte
		if err := db.QueryRow("SELECT seq, canonical FROM events WHERE op = 'story.new' ORDER BY seq LIMIT 1").Scan(&seq, &canonical); err != nil {
			return err
		}
		_, err := db.Exec("UPDATE events SET op = 'story.gone', canonical = ? WHERE seq = ?",
			bytes.Replace(canonical, []byte(`"op":"story.new"`), []byte(`"op":"story.gone"`), 1), seq)
		return err
	})
	c.run(repo, false, "", "status", "--json")
	restore()
	c.run(repo, true, "", "status", "--json")
}

// A global flag before validate is the global flag set's business, not a
// usage error; a blank install's satelle.toml is valid policy with no workflow.
func TestValidateAfterGlobalFlagsOnBlankInstall(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q")
	c.run(repo, true, "", "init")
	for _, args := range [][]string{
		{"validate"},
		{"-actor", "someone", "validate"},
		{"-dir", filepath.Join(repo, ".satelle", "runtime"), "validate", "--plan"},
	} {
		if out := c.run(repo, true, "", args...); !strings.Contains(out, "valid: 0 workflows") {
			t.Fatalf("%v: %s", args, out)
		}
	}
	c.run(repo, false, "", "-actor", "someone", "validate", "extra")
}

// A v2.1 (schema 2) ledger stays readable by status and status --json and is
// upgraded to schema 3 by its first write.
func TestSchema2LedgerRemainsReadable(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	root := testutil.TempDir(t)
	dir, forge := filepath.Join(root, "authority"), filepath.Join(root, "forge")
	if err := os.Mkdir(forge, 0700); err != nil {
		t.Fatal(err)
	}
	c.run(root, true, "", "-dir", dir, "init")
	c.run(root, true, "", "-dir", dir, "-forge", forge, "commission-example")
	c.run(root, true, `{"Op":"submit","ID":"legacy","Fields":{"intent":"keep working"}}`, "-dir", dir, "-actor", "worker", "do")

	path := filepath.Join(dir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["Schema"] = 2
	delete(raw, "HubID")
	for _, e := range raw["Events"].([]any) {
		event := e.(map[string]any)
		for key := range event {
			switch key {
			case "Sequence", "Actor", "Operation", "Subject", "Station", "Evidence":
			default:
				delete(event, key)
			}
		}
	}
	if data, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.run(root, true, "", "-dir", dir, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if fr.Factory != "local" || len(fr.Stories) != 1 || fr.Stories[0].ID != "legacy" || fr.Stories[0].Station != "plan" || fr.Ledger.Schema != 3 {
		t.Fatalf("schema 2 frame: %+v", fr)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, data) {
		t.Fatal("reading rewrote the schema 2 ledger")
	}
	c.run(root, true, `{"Op":"submit","ID":"next","Fields":{"intent":"more"}}`, "-dir", dir, "-actor", "worker", "do")
	after, err := factory.ReadSnapshot(dir)
	if err != nil || after.Schema != 3 || after.HubID == "" {
		t.Fatalf("not upgraded: %+v %v", after, err)
	}
	if err := ledger.Verify(after.Events); err != nil {
		t.Fatal(err)
	}
	// Kernel stories need a ledger made by satelle init, not the v2 substrate.
	c.run(root, false, "+++\ntitle = \"x\"\n+++\n", "-dir", dir, "-actor", "operator", "story", "new", "-")
}
