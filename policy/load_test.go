package policy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestBlankPolicyAndLocalFiles(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".satelle")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"satelle.toml":       "name = 'press'\n[members.self]\norigin = 'remote'\n",
		"members.local.toml": "[members.self]\ncheckout='/src'\nworktrees='/wt'",
		"hub.local.toml":     "token_file='private'\nhub='local'",
		"factory.toml":       "factory='control'\nhub='remote'",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, ds, err := Validate(repo, "", nil)
	if err != nil || p.Mode != kernel.Observe || len(p.Workflows) != 0 || p.Hub != "" || p.Revision != "" || len(ds.Warnings()) != 2 {
		t.Fatalf("blank policy: %+v, %v, %v", p, ds, err)
	}
	local, err := LoadLocal(repo)
	if err != nil || local.Members["self"].Worktrees != "/wt" || local.TokenFile != "private" || local.Hub != "local" {
		t.Fatalf("local files: %+v, %v", local, err)
	}
	ref, err := LoadFactoryRef(repo)
	if err != nil || ref.Factory != "control" || ref.Hub != "remote" {
		t.Fatalf("factory: %+v, %v", ref, err)
	}
}

func TestStrictTOML(t *testing.T) {
	for _, data := range []string{"name = [", "name=1", "name='demo'\n[principals.bot]\nroles=['owner']", "name='demo'\nmod='observe'"} {
		_, err := LoadFS(fstest.MapFS{"satelle.toml": {Data: []byte(data)}})
		var d kernel.Diagnostic
		if !errors.As(err, &d) || d.File != ".satelle/satelle.toml" || d.Location == "" || d.Consequence == "" || d.Suggestion == "" {
			t.Fatalf("input %q: %v", data, err)
		}
		if strings.Contains(data, "mod=") && !strings.Contains(d.Location, "mod") {
			t.Fatalf("missing unknown key: %v", d)
		}
	}
}

func TestModesFieldsAndReferences(t *testing.T) {
	files := fstest.MapFS{
		"satelle.toml": {Data: []byte(`name="box"
mode="enforce"
[hooks.claude]
mode="observe"
[jidoka]
repeat=2
window="14d"
[members.self]
default_workflow="box"`)},
		"workflows/box.toml": {Data: []byte(`name="box"
kind="ticket"
prefix="tic"
version=2
mode="observe"
start="run"
required=["lost"]
[stations]
run={mode="enforce", gates=["shape","unit","ghost"], next="missing", return="run"}
lost={terminal=true}
[migrate.from.1]
stations={old="run"}`)},
		"gates.toml": {Data: []byte(`[gates]
shape={kind="check", builtin="fields", fields=[{field="text",op="matches",value="["}]}
unit={kind="check", command="test", mode="observe"}`)},
		"requests.toml": {Data: []byte(`[policies]
budget={mode="decision",role="operator",version=1}`)},
		"workflows/private.local.toml": {Data: []byte("not policy")},
	}
	p, err := LoadFS(files)
	if err != nil {
		t.Fatal(err)
	}
	f := p.Workflows["box"]
	st := f.Stations["run"]
	if len(p.Workflows) != 1 || f.Migrate.From["1"].Stations["old"] != "run" || st.Failure != "run" || p.Jidoka.Window != "14d" || p.Members["self"].DefaultWorkflow != "box" {
		t.Fatalf("wrong declarations: %+v", p)
	}
	if kernel.EffectiveMode(p.Mode, p.Hooks["claude"].Mode) != kernel.Observe ||
		kernel.EffectiveMode(p.Mode, f.Mode, st.Mode, p.Gates["shape"].Mode) != kernel.Enforce ||
		kernel.EffectiveMode(p.Mode, f.Mode, st.Mode, p.Gates["unit"].Mode) != kernel.Observe {
		t.Fatal("wrong mode precedence")
	}
	ds := p.Diagnose(nil)
	for _, want := range []string{"fields[0].value", "undeclared command", `undeclared gate "ghost"`, "rounds", "not reachable", "undeclared station"} {
		if !strings.Contains(ds.Errors().Error(), want) {
			t.Fatalf("missing %q in %v", want, ds)
		}
	}
	if strings.Contains(ds.Error(), "no-andon") {
		t.Fatal(ds)
	}
}
