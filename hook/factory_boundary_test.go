package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1InstallAndLaunchSettingsHoldNoSandboxKey(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.declareMembers(filepath.Join(filepath.Dir(r.root), "scratch"))
	write(t, filepath.Join(r.root, ".satelle", "hub.local.toml"), "hub = \"https://hub.example.net\"\ntoken_file = \"/secrets/hub.token\"\n")
	o := opts(r)
	o.Policy = r.policyAt()
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	cfg := readCfg(t, r.root)
	if _, ok := cfg["sandbox"]; ok {
		t.Fatalf("%s holds a sandbox key: %v", SettingsFile, cfg["sandbox"])
	}
	if strings.Contains(mustRead(t, res.Manifest), "sandbox") {
		t.Fatalf("the manifest records a sandbox: %s", mustRead(t, res.Manifest))
	}
	deny := strs(cfg["permissions"].(map[string]any)["deny"])
	for _, rule := range committedReadDeny {
		if !slices.Contains(deny, rule) {
			t.Errorf("the Read tool may read a runtime credential: %s not in %v", rule, deny)
		}
	}
	for _, f := range []string{res.AutoSettings, res.Orchestrator} {
		var launch map[string]any
		if err := json.Unmarshal([]byte(mustRead(t, f)), &launch); err != nil {
			t.Fatal(err)
		}
		if _, ok := launch["sandbox"]; ok {
			t.Fatalf("the launch settings %s hold a sandbox key: %v", f, launch["sandbox"])
		}
	}
	runtime := filepath.Join(physicalPath(r.root), ".satelle", "runtime")
	launch := mustRead(t, res.AutoSettings)
	for _, p := range []string{filepath.Join(runtime, "hub.token"), filepath.Join(runtime, "tokens"), "/secrets/hub.token"} {
		if !strings.Contains(launch, `"Read(/`+p+`)"`) {
			t.Errorf("the launch settings let the Read tool read %s:\n%s", p, launch)
		}
	}
}

func TestAC1InstallOverASandboxSatelleWroteRemovesOnlyItsManifestEntries(t *testing.T) {
	r := newRepo(t)
	r.apply()
	o := opts(r)
	o.Policy = r.policyAt()
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	cfg := readCfg(t, r.root)
	cfg["sandbox"] = map[string]any{
		"enabled":                  true,
		"allowUnsandboxedCommands": false,
		"excludedCommands":         []any{"docker"},
		"filesystem": map[string]any{
			"denyRead":   []any{"~/.aws", "/.satelle/runtime/hub.token", "/.satelle/runtime/tokens"},
			"allowWrite": []any{"//host/factory"},
		},
	}
	settings, _ := marshal(cfg)
	write(t, res.Settings, string(settings))
	var m Manifest
	if err := json.Unmarshal([]byte(mustRead(t, res.Manifest)), &m); err != nil {
		t.Fatal(err)
	}
	m.Sandbox = &ManifestSandbox{Keys: []string{"enabled", "allowUnsandboxedCommands"},
		DenyRead: []string{"/.satelle/runtime/hub.token", "/.satelle/runtime/tokens"}, AllowWrite: []string{"//host/factory"}}
	manifest, _ := marshal(m)
	write(t, res.Manifest, string(manifest))

	if _, err := Install(o); err != nil {
		t.Fatal(err)
	}
	want := `{"excludedCommands":["docker"],"filesystem":{"denyRead":["~/.aws"]}}`
	if got := mustJSON(readCfg(t, r.root)["sandbox"]); got != want {
		t.Fatalf("install over a Satelle-written sandbox:\nwant %s\ngot  %s", want, got)
	}
	if strings.Contains(mustRead(t, res.Manifest), "sandbox") {
		t.Fatalf("the manifest still records a sandbox: %s", mustRead(t, res.Manifest))
	}

	person := `{"allowUnsandboxedCommands":true,"enabled":false}`
	cfg = readCfg(t, r.root)
	var hand map[string]any
	json.Unmarshal([]byte(person), &hand)
	cfg["sandbox"] = hand
	settings, _ = marshal(cfg)
	write(t, res.Settings, string(settings))
	if _, err := Install(o); err != nil {
		t.Fatalf("a sandbox a person set is not Satelle's to refuse: %v", err)
	}
	if got := mustJSON(readCfg(t, r.root)["sandbox"]); got != person {
		t.Fatalf("install changed a person's sandbox: %s", got)
	}
	if err := Uninstall(o); err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(readCfg(t, r.root)["sandbox"]); got != person {
		t.Fatalf("uninstall changed a person's sandbox: %s", got)
	}
}

func TestAC2FileToolRefusalAndTripwireHoldWithTheGeneratedSettings(t *testing.T) {
	install := func(r *repo) {
		r.apply()
		o := opts(r)
		o.Policy = r.policyAt()
		if _, err := Install(o); err != nil {
			t.Fatal(err)
		}
	}
	outside := func(r *repo) string {
		return filepath.Join(filepath.Dir(filepath.Dir(r.root)), "other-factory", "x.go")
	}
	t.Run("enforce", func(t *testing.T) {
		r := newRepo(t)
		install(r)
		r.setModes("enforce", "")
		if reason := deny(t, r.run("PreToolUse", "s1", r.writeTool(outside(r)))); !strings.Contains(reason, "rule "+RuleOutsideFactory) {
			t.Fatalf("refusal: %s", reason)
		}
		if ev := r.events(factory.OpRefused); len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"rule":"outside-factory"`) {
			t.Fatalf("refused: %+v", ev)
		}
	})
	t.Run("observe bound", func(t *testing.T) {
		r := newRepo(t)
		install(r)
		w := r.lease()
		r.runIn(w.Worktree, "SessionStart", "s1", nil)
		if reason := deny(t, r.runIn(w.Worktree, "PreToolUse", "s1", r.writeTool(outside(r)))); !strings.Contains(reason, "rule "+RuleOutsideFactory) {
			t.Fatalf("refusal: %s", reason)
		}
		if ev := r.events(factory.OpRefused); len(ev) != 1 || ev[0].Subject != w.Item || !strings.Contains(ev[0].Evidence, `"rule":"outside-factory"`) {
			t.Fatalf("refused: %+v", ev)
		}
		bash := map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": "true"}}
		r.runIn(w.Worktree, "PreToolUse", "s1", bash)
		if err := os.Mkdir(filepath.Join(filepath.Dir(r.root), "cloned-factory"), 0o755); err != nil {
			t.Fatal(err)
		}
		r.runIn(w.Worktree, "PostToolUse", "s1", bash)
		if it := r.state().Items[w.Item]; it.Hold == nil || it.Hold.Obligation != factory.Containment || !strings.Contains(it.Hold.Evidence, "cloned-factory") {
			t.Fatalf("the tripwire did not hold the bound item: %+v", it.Hold)
		}
	})
}

func TestAC6AHarnessFileWithoutASandboxKeyMatchesItsPolicy(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	g, err := Render(nil, nil, p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(g.Settings), "sandbox") || strings.Contains(string(g.Manifest), "sandbox") {
		t.Fatalf("the render carries a sandbox: %s", g.Settings)
	}
	if drift, checked, err := Drift(g.Settings, g.Manifest, p); err != nil || !checked || len(drift) != 0 {
		t.Fatalf("a generated file without a sandbox key drifts: %v %t %v", drift, checked, err)
	}
	before, err := render(nil, nil, p, SettingsFile, ManifestFile, false)
	if err != nil {
		t.Fatal(err)
	}
	if drift, checked, err := Drift(before.Settings, before.Manifest, p); err != nil || !checked || len(drift) != 0 {
		t.Fatalf("a file committed before the credential denies drifts: %v %t %v", drift, checked, err)
	}
	cfg := map[string]any{}
	json.Unmarshal(g.Settings, &cfg)
	cfg["sandbox"] = map[string]any{"excludedCommands": []any{"docker"}}
	hand, _ := marshal(cfg)
	if drift, _, err := Drift(hand, g.Manifest, p); err != nil || len(drift) != 0 {
		t.Fatalf("a sandbox key a person set is drift: %v %v", drift, err)
	}
	cfg["sandbox"] = map[string]any{"enabled": true, "allowUnsandboxedCommands": false}
	written, _ := marshal(cfg)
	var m Manifest
	json.Unmarshal(g.Manifest, &m)
	m.Sandbox = &ManifestSandbox{Keys: []string{"enabled", "allowUnsandboxedCommands"}}
	manifest, _ := marshal(m)
	if drift, _, _ := Drift(written, manifest, p); !slices.Contains(drift, SettingsFile) {
		t.Fatalf("a sandbox Satelle wrote earlier is not reported for regeneration: %v", drift)
	}
	changed := testPolicy(map[string]string{"test": "go test -count=1 ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	if drift, _, _ := Drift(g.Settings, g.Manifest, changed); len(drift) == 0 {
		t.Fatal("a harness under a changed policy is not drift")
	}
}
