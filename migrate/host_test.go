package migrate

import (
	"bytes"
	"encoding/json"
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

type mixedHost struct {
	*fixture
	behind, broken, v2 string
	orphans            []string
}

func newMixedHost(t *testing.T) *mixedHost {
	t.Helper()
	f := newFixture(t)
	m := &mixedHost{fixture: f}
	state := filepath.Join(f.home, ".satelle")
	writeFile(t, filepath.Join(f.root, "status-acme-factory.json"), `[{"item":"sto_1","local":4,"store":4,"state":"in sync"},{"item":"sto_2","local":5,"store":3,"state":"ahead"}]`)
	writeFile(t, filepath.Join(state, "app-5678", "ledger", "sto_5.jsonl"), "{}\n")
	writeFile(t, filepath.Join(f.root, "status-app.json"), `[{"item":"sto_5","local":2,"store":4,"state":"behind"}]`)
	m.behind = f.app
	m.broken = filepath.Join(f.root, "work", "target-tree")
	writeFile(t, filepath.Join(m.broken, "README.md"), "target\n")
	writeFile(t, filepath.Join(state, "target-tree-77", "repo.path"), m.broken)
	writeFile(t, filepath.Join(state, "target-tree-77", "ledger", "sto_7.jsonl"), "{}\n")
	writeFile(t, filepath.Join(f.root, "fail-target-tree"), "error: not a satelle project: no .satelle/satelle.toml\nsecond line of detail\n")
	m.v2 = filepath.Join(f.root, "work", "v2-factory")
	writeFile(t, filepath.Join(m.v2, ".satelle", "satelle.toml"), "name = \"v2-factory\"\nmode = \"observe\"\n")
	writeFile(t, filepath.Join(m.v2, ".claude", "settings.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle-2 hook stop"}]}]}}`)
	writeFile(t, filepath.Join(state, "v2-factory-88", "repo.path"), m.v2)
	writeFile(t, filepath.Join(state, "v2-factory-88", "ledger", "sto_8.jsonl"), "{}\n")
	writeFile(t, filepath.Join(f.root, "fail-v2-factory"), "error: unknown satelle.toml key name\n")
	for i, name := range []string{"tmp-a-1", "tmp-b-2", "tmp-c-3"} {
		gone := filepath.Join(f.root, "gone", name)
		writeFile(t, filepath.Join(state, name, "repo.path"), gone)
		writeFile(t, filepath.Join(state, name, "ledger", "sto_"+string(rune('a'+i))+".jsonl"), "{}\n")
		m.orphans = append(m.orphans, gone)
	}
	return m
}

func (m *mixedHost) project(t *testing.T, p *HostPlan, path string) Project {
	t.Helper()
	for _, pr := range p.Projects {
		if pr.Path == path {
			return pr
		}
	}
	t.Fatalf("no ledger for %s among %+v", path, p.Projects)
	return Project{}
}

func TestHostArchivesWhateverTheLedgersSyncStateAC1(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rec, err := m.host.Apply(p, &out)
	if err != nil {
		t.Fatalf("AC1: apply refused a host with unsynced, unreadable and orphaned ledgers: %v\n%s", err, out.String())
	}
	log, _ := os.ReadFile(m.sysLog)
	if !strings.Contains(string(log), "--user disable --now satelle.service") {
		t.Errorf("AC1: services not stopped: %s", log)
	}
	got, err := exec.Command(filepath.Join(m.bin, "satelle"), "version").Output()
	if err != nil || !strings.HasPrefix(string(got), "satelle 2.") {
		t.Errorf("AC1: satelle is not Satelle 2: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(m.home, ".satelle")); !os.IsNotExist(err) {
		t.Error("AC1: the state directory is still in place")
	}
	for _, rel := range []string{"acme-factory-1234/ledger/sto_1.jsonl", "app-5678/ledger/sto_5.jsonl", "target-tree-77/ledger/sto_7.jsonl", "v2-factory-88/ledger/sto_8.jsonl", "tmp-a-1/ledger/sto_a.jsonl"} {
		if _, err := os.Stat(filepath.Join(p.StateTo, rel)); err != nil {
			t.Errorf("AC1: %s not in the archive: %v", rel, err)
		}
	}
	if _, err := os.Stat(RecordPath(p.Archive)); err != nil || rec == nil {
		t.Errorf("AC1: no record: %v", err)
	}
}

func TestHostGroupsLedgersInThePlanAndTheApplyAC2(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var plan bytes.Buffer
	p.Print(&plan)
	var applied bytes.Buffer
	if _, err := m.host.Apply(p, &applied); err != nil {
		t.Fatalf("apply: %v\n%s", err, applied.String())
	}
	archivedV1 := filepath.Join(p.Archive, "bin", "satelle")
	home := "SATELLE_HOME=" + p.StateTo + " "
	for what, text := range map[string]string{"plan": plan.String(), "apply": applied.String()} {
		contains(t, "AC2 "+what, text,
			"behind or ahead of their store (2;",
			"factory acme-factory ("+m.control+"): sto_2 (ahead)",
			"sync it with: cd "+m.control+" && "+home+archivedV1+" ledger push",
			"factory app ("+m.behind+"): sto_5 (behind)",
			"sync it with: cd "+m.behind+" && "+home+archivedV1+" ledger pull",
			"unreadable by 1.x (1):",
			"factory target-tree ("+m.broken+"): ",
			"error: not a satelle project: no .satelle/satelle.toml",
			"orphaned (3): 1.x ledgers naming a checkout that no longer exists; the record ("+RecordPath(p.Archive)+") holds every path")
		if strings.Contains(text, "second line of detail") {
			t.Errorf("AC2 %s: an unreadable ledger's reason is more than its first line:\n%s", what, text)
		}
		if strings.Contains(text, "sto_1 (in sync)") || strings.Contains(text, "factory tmp-a-1") {
			t.Errorf("AC2 %s: a synced item or an orphaned ledger is named:\n%s", what, text)
		}
		for _, gone := range m.orphans {
			if strings.Contains(text, gone) {
				t.Errorf("AC2 %s: an orphaned path is printed, not counted:\n%s", what, text)
			}
		}
	}
	data, err := os.ReadFile(RecordPath(p.Archive))
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range m.orphans {
		if !strings.Contains(string(data), gone) {
			t.Errorf("AC2: the record lacks the orphaned path %s", gone)
		}
	}
}

func TestHostSyncedLedgersAreGroupedAsSyncedAC2(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.root, "status-acme-factory.json"), `[{"item":"sto_1","local":4,"store":4,"state":"in sync"}]`)
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC2 plan", out.String(), "  synced (1):\n    factory acme-factory ("+f.control+"): synced")
	if strings.Contains(out.String(), "behind or ahead") {
		t.Errorf("AC2: a synced host lists unsynced ledgers:\n%s", out.String())
	}
}

func TestHostNamesLocalChangesKeptOnlyInTheArchiveAC3(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := m.host.Apply(p, &out); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	archived := filepath.Join(p.StateTo, "acme-factory-1234", "ledger")
	if _, err := os.Stat(filepath.Join(archived, "sto_1.jsonl")); err != nil {
		t.Fatalf("AC3: the archived ledger path %s does not hold the ledger: %v", archived, err)
	}
	want := "unsynced 1.x changes kept only in the archive at " + archived
	contains(t, "AC3 output", out.String(), "factory acme-factory ("+m.control+"): sto_2 (ahead); "+want)
	var rec HostRecord
	data, _ := os.ReadFile(RecordPath(p.Archive))
	if err := json.Unmarshal(data, &rec); err != nil || rec.HostPlan == nil {
		t.Fatalf("record: %v\n%s", err, data)
	}
	acme := m.project(t, rec.HostPlan, m.control)
	if !acme.LocalChanges || acme.Archived != archived || acme.Note != want || acme.Group != GroupUnsynced {
		t.Errorf("AC3: the record's acme-factory ledger: %+v", acme)
	}
	if behind := m.project(t, rec.HostPlan, m.behind); behind.LocalChanges || strings.Contains(behind.Note, "kept only in the archive") {
		t.Errorf("AC3: a ledger only behind its store is named as having local changes: %+v", behind)
	}
}

func TestHostJSONListsEveryLedgerWithItsGroupAndPathAC4(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Projects []struct {
			Group  string `json:"group"`
			Path   string `json:"path"`
			Ledger string `json:"ledger"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, pr := range doc.Projects {
		if pr.Group == "" || pr.Path == "" || pr.Ledger == "" {
			t.Errorf("AC4: a ledger without its group, path or ledger: %+v", pr)
		}
		got[pr.Path] = pr.Group
	}
	want := map[string]string{m.control: GroupUnsynced, m.behind: GroupUnsynced, m.broken: GroupUnreadable, m.v2: GroupSatelle2}
	for _, gone := range m.orphans {
		want[gone] = GroupOrphaned
	}
	for path, group := range want {
		if got[path] != group {
			t.Errorf("AC4: %s is %q, want %q (all: %v)", path, got[path], group, got)
		}
	}
	if len(doc.Projects) != len(want) {
		t.Errorf("AC4: %d ledgers, want %d: %v", len(doc.Projects), len(want), got)
	}
}

func TestHostLeavesASatelle2FactoryAsItIsAC5(t *testing.T) {
	m := newMixedHost(t)
	before := tree(t, m.v2)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	v2 := m.project(t, p, m.v2)
	if v2.Group != GroupSatelle2 || v2.Err != "" {
		t.Fatalf("AC5: the Satelle 2 factory: %+v", v2)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC5 plan", out.String(), "Satelle 2 factories registered with 1.x (1, left as they are):\n    factory v2-factory ("+m.v2+")")
	if strings.Contains(out.String(), "unknown satelle.toml key") {
		t.Errorf("AC5: the Satelle 2 factory is listed as unreadable:\n%s", out.String())
	}
	for _, c := range p.Checkouts {
		if c.Path == m.v2 {
			t.Errorf("AC5: the Satelle 2 factory is a checkout to stub: %+v", c)
		}
	}
	if _, err := m.host.Apply(p, &out); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	if d := diff(before, tree(t, m.v2)); len(d) != 0 {
		t.Errorf("AC5: the Satelle 2 factory changed: %v", d)
	}
}
