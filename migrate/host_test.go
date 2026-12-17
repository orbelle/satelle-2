package migrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostPlanListsEveryLeftoverAndChangesNothingAC1(t *testing.T) {
	f := newFixture(t)
	before := tree(t, f.root)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Print(&out)
	text := out.String()
	contains(t, "plan", text,
		filepath.Join(f.bin, "satelle")+"   satelle 1.0.332", "replaced by Satelle 2",
		filepath.Join(f.bin, "satelled"),
		"satelle.service", "satelle-sync.service", "satelle-sync.timer", "satelle-follow.service",
		f.settings, "hook: satelle hook stopcheck --harness claude", "autoMode.environment: "+v1AutoLine,
		filepath.Join(f.home, ".cache", "satelle-tmp-sto_1"), filepath.Join(f.home, ".cache", "satelle-buildtmp"),
		filepath.Join(f.home, ".satelle", "acme-factory-1234", "cache.db"),
		filepath.Join(f.home, ".satelle")+" -> "+filepath.Join(f.home, ".local", "share", "satelle", "1x-archive", "20261217T100000Z", "state"),
		"factory acme-factory ("+f.control+"): synced",
		f.control+": .claude/settings.json, .cursor/hooks.json, .pi/extensions/satelle.ts",
		f.app+": .claude/settings.json")
	for _, kept := range []string{"satelle-serve-acme.service", "other.service", "satelle-2-tmp", filepath.Join(".cache", "satelle") + "\n", userAutoLine, "notify-send", "secret-value"} {
		if strings.Contains(text, kept) {
			t.Errorf("the plan names %q, which is not Satelle 1.x's:\n%s", kept, text)
		}
	}
	if d := diff(before, tree(t, f.root)); len(d) != 0 {
		t.Fatalf("the plan changed the host: %v", d)
	}
	if _, err := os.Stat(f.sysLog); err == nil {
		t.Fatal("the plan ran systemctl")
	}
}

func TestHostApplyReplacesStopsAndArchivesAC2(t *testing.T) {
	f := newFixture(t)
	original, _ := os.ReadFile(f.settings)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rec, err := f.host.Apply(p, &out)
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	log, _ := os.ReadFile(f.sysLog)
	for _, unit := range v1Units {
		if !strings.Contains(string(log), "--user disable --now "+unit) {
			t.Errorf("%s not stopped and disabled: %s", unit, log)
		}
		if _, err := os.Stat(filepath.Join(f.home, ".config", "systemd", "user", unit)); !os.IsNotExist(err) {
			t.Errorf("%s unit file still installed", unit)
		}
		if _, err := os.Stat(filepath.Join(p.Archive, "systemd", unit)); err != nil {
			t.Errorf("%s unit file not archived: %v", unit, err)
		}
	}
	if !strings.Contains(string(log), "--user daemon-reload") {
		t.Errorf("no daemon-reload: %s", log)
	}
	for _, kept := range []string{"satelle-serve-acme.service", "other.service"} {
		if _, err := os.Stat(filepath.Join(f.home, ".config", "systemd", "user", kept)); err != nil {
			t.Errorf("%s removed: %v", kept, err)
		}
	}
	got, err := exec.Command(filepath.Join(f.bin, "satelle"), "version").Output()
	if err != nil || !strings.HasPrefix(string(got), "satelle 2.") {
		t.Fatalf("satelle is not Satelle 2 after migration: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(f.bin, "satelled")); !os.IsNotExist(err) {
		t.Error("satelled still installed")
	}
	if v, ok := v1Version(filepath.Join(p.Archive, "bin", "satelle")); !ok {
		t.Errorf("the 1.x satelle is not in the archive: %q", v)
	}
	if rec == nil || rec.Installed != filepath.Join(f.bin, "satelle") {
		t.Errorf("record: %+v", rec)
	}

	settings, _ := os.ReadFile(f.settings)
	var doc map[string]any
	if err := json.Unmarshal(settings, &doc); err != nil {
		t.Fatalf("settings no longer JSON: %v\n%s", err, settings)
	}
	contains(t, "settings", string(settings), `"secret-value"`, `"model": "opus"`, "notify-send done", userAutoLine, "$defaults", "keep me")
	if strings.Contains(string(settings), "satelle hook") || strings.Contains(string(settings), v1AutoLine) {
		t.Errorf("1.x entries left:\n%s", settings)
	}
	backup, err := os.ReadFile(filepath.Join(p.Archive, "settings", ".claude", "settings.json"))
	if err != nil || !bytes.Equal(backup, original) {
		t.Errorf("no backup equal to the original settings: %v", err)
	}

	for _, gone := range []string{"satelle-tmp-sto_1", "satelle-buildtmp"} {
		if _, err := os.Stat(filepath.Join(f.home, ".cache", gone)); !os.IsNotExist(err) {
			t.Errorf("cache %s not deleted", gone)
		}
	}
	for _, kept := range []string{"satelle-2-tmp", "satelle", "other"} {
		if _, err := os.Stat(filepath.Join(f.home, ".cache", kept)); err != nil {
			t.Errorf("cache %s deleted: %v", kept, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.home, ".satelle")); !os.IsNotExist(err) {
		t.Error("the state directory is still in place")
	}
	if data, err := os.ReadFile(filepath.Join(p.Archive, "state", "acme-factory-1234", "ledger", "sto_1.jsonl")); err != nil || string(data) != "{}\n" {
		t.Errorf("the ledger is not in the dated archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.Archive, "state", "acme-factory-1234", "cache.db")); !os.IsNotExist(err) {
		t.Error("the 1.x cache.db was archived, not deleted")
	}
	if _, err := os.Stat(RecordPath(p.Archive)); err != nil {
		t.Errorf("no record: %v", err)
	}

	again, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Binaries)+len(again.Services)+len(again.Settings)+len(again.Caches) != 0 || again.State != "" {
		t.Errorf("a second plan still finds 1.x: %+v", again)
	}
}

func TestHostStopsBeforeArchivingUnsyncedLedgerAC3(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.root, "status-acme-factory.json"), `[{"item":"sto_1","local":4,"store":4,"state":"in sync"},{"item":"sto_2","local":5,"store":3,"state":"ahead"}]`)
	before := tree(t, f.home)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = f.host.Apply(p, &out)
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("apply with an unsynced ledger: %v", err)
	}
	contains(t, "refusal", err.Error(), "factory acme-factory", f.control, "sto_2 (ahead)", "cd "+f.control+" && "+filepath.Join(f.bin, "satelle")+" ledger push", "before changing anything")
	if strings.Contains(err.Error(), "sto_1") {
		t.Errorf("a synced item named: %v", err)
	}
	if d := diff(before, tree(t, f.home)); len(d) != 0 {
		t.Fatalf("host changed before archiving: %v", d)
	}
	if _, err := os.Stat(f.sysLog); err == nil {
		t.Fatal("services were stopped")
	}
}

func TestHostStubsHooksOfCheckoutsAwaitingMigrationAC6(t *testing.T) {
	f := newFixture(t)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := f.host.Apply(p, &out); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	for _, c := range []struct{ dir, rel string }{{f.control, ".claude/settings.json"}, {f.control, ".cursor/hooks.json"}, {f.app, ".claude/settings.json"}} {
		data, err := os.ReadFile(filepath.Join(c.dir, c.rel))
		if err != nil {
			t.Fatal(err)
		}
		n, err := parseJSON(data)
		if err != nil {
			t.Fatalf("%s is not JSON after stubbing: %v\n%s", c.rel, err, data)
		}
		if LegacyHook.Match(data) {
			t.Errorf("%s still runs a 1.x hook:\n%s", c.rel, data)
		}
		if n.kind != jsonObject || !strings.Contains(string(data), StubMarker) {
			t.Errorf("%s has no stub:\n%s", c.rel, data)
		}
	}
	if s, _ := os.ReadFile(filepath.Join(f.control, ".claude", "settings.json")); !strings.Contains(string(s), `"Bash(go test *)"`) {
		t.Errorf("a stub dropped a setting:\n%s", s)
	}
	pi, _ := os.ReadFile(filepath.Join(f.control, ".pi", "extensions", "satelle.ts"))
	if strings.Contains(string(pi), "spawn") || !strings.Contains(string(pi), "satelle migrate repo") {
		t.Errorf("pi extension not stubbed:\n%s", pi)
	}
	cmd := exec.Command("sh", "-c", StubCommand)
	cmd.Stdin = strings.NewReader(`{"tool_name":"Bash"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "satelle migrate repo --plan") {
		t.Fatalf("the stub must allow (exit 0, no decision) and print the migrate command: %v %q %q", err, stdout.String(), stderr.String())
	}
	awaiting := AwaitingCheckouts(f.host.DataDir)
	for _, dir := range []string{f.control, f.app} {
		if !strings.Contains(strings.Join(awaiting, "\n"), dir) {
			t.Errorf("%s is not recorded as awaiting migration: %v", dir, awaiting)
		}
	}
	contains(t, "apply output", out.String(), "cd "+f.control+" && satelle migrate repo --plan")
}

func TestHostDropsWholeMatcherGroupsOfV1HooksAC2(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.settings, `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "satelle hook gate --harness claude"}]},
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "satelle hook gate --harness claude"}, {"type": "command", "command": "my-own-check"}]}
    ],
    "Stop": [
      {"matcher": "", "hooks": [{"type": "command", "command": "satelle hook stopcheck --harness claude"}]}
    ]
  }
}
`)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := f.host.Apply(p, &out); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	data, _ := os.ReadFile(f.settings)
	var cfg struct {
		Model string                                  `json:"model"`
		Hooks map[string][]map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("settings are not JSON: %v\n%s", err, data)
	}
	if _, ok := cfg.Hooks["Stop"]; ok || len(cfg.Hooks["PreToolUse"]) != 1 || cfg.Model != "opus" {
		t.Fatalf("hooks after migration:\n%s", data)
	}
	for _, g := range cfg.Hooks["PreToolUse"] {
		if _, ok := g["hooks"]; !ok {
			t.Errorf("a matcher group without hooks is left:\n%s", data)
		}
	}
	if strings.Contains(string(data), "satelle hook") || !strings.Contains(string(data), "my-own-check") {
		t.Errorf("settings after migration:\n%s", data)
	}
}

func TestHostListsABinaryOnceThroughASymlinkedPathDirAC1AC2(t *testing.T) {
	f := newFixture(t)
	link := filepath.Join(f.root, "bin-link")
	if err := os.Symlink(f.bin, link); err != nil {
		t.Fatal(err)
	}
	f.host.PathDirs = []string{link, f.bin, f.fake}
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Binaries) != 2 {
		t.Fatalf("binaries: %+v", p.Binaries)
	}
	var out bytes.Buffer
	if _, err := f.host.Apply(p, &out); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	got, err := exec.Command(filepath.Join(f.bin, "satelle"), "version").Output()
	if err != nil || !strings.Contains(string(got), "satelle 2.") {
		t.Fatalf("satelle is not Satelle 2: %v %s", err, got)
	}
}

func TestHostReplacesOnlyTheFirstOfTwoV1BinariesAC1AC2(t *testing.T) {
	f := newFixture(t)
	other := filepath.Join(f.root, "opt", "bin")
	v1, _ := os.ReadFile(filepath.Join(f.bin, "satelle"))
	writeExec(t, filepath.Join(other, "satelle"), string(v1))
	f.host.PathDirs = []string{f.bin, other, f.fake}
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "plan", out.String(), filepath.Join(f.bin, "satelle")+"   satelle 1.0.332 (commit b7dd431, built 2026-12-14T23:44:22Z): replaced by Satelle 2", filepath.Join(other, "satelle")+"   satelle 1.0.332 (commit b7dd431, built 2026-12-14T23:44:22Z): removed")
	if strings.Count(out.String(), "replaced by Satelle 2") != 1 {
		t.Fatalf("more than one binary is replaced:\n%s", out.String())
	}
}

func TestHostStopsForAnUnsyncedLedgerNotInConfigAC3(t *testing.T) {
	f := newFixture(t)
	state := filepath.Join(f.home, ".satelle")
	if err := os.Remove(filepath.Join(state, "config.toml")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.root, "status-acme-factory.json"), `[{"item":"sto_2","local":5,"store":3,"state":"ahead"}]`)
	before := tree(t, f.home)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = f.host.Apply(p, &out)
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("apply with an unsynced ledger not in config.toml: %v", err)
	}
	contains(t, "refusal", err.Error(), "factory acme-factory", "sto_2 (ahead)", "cd "+f.control+" && "+filepath.Join(f.bin, "satelle")+" ledger push")
	if d := diff(before, tree(t, f.home)); len(d) != 0 {
		t.Fatalf("host changed: %v", d)
	}
}

func TestHostStopsForALedgerWithoutItsCheckoutAC3(t *testing.T) {
	f := newFixture(t)
	orphan := filepath.Join(f.home, ".satelle", "gone-9", "ledger")
	writeFile(t, filepath.Join(orphan, "sto_9.jsonl"), "{}\n")
	before := tree(t, f.home)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = f.host.Apply(p, &out)
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("apply with a ledger whose checkout is gone: %v", err)
	}
	contains(t, "refusal", err.Error(), "factory gone-9", orphan, "restore the checkout")
	if d := diff(before, tree(t, f.home)); len(d) != 0 {
		t.Fatalf("host changed: %v", d)
	}
}
