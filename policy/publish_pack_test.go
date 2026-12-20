package policy

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC2ThePublishPackRunsRegressionPublishVerifyAndUpdateInThatOrder(t *testing.T) {
	auth := kernel.Authority{
		"claude": {Roles: []string{"planner", "developer"}},
		"grok":   {Roles: []string{"reviewer"}},
	}
	p, err := LoadPacks("publish")
	if err != nil {
		t.Fatal(err)
	}
	if errs := p.Diagnose(auth).Errors(); len(errs) != 0 {
		t.Fatalf("AC2: the publish pack does not validate: %v", errs)
	}
	flow, ok := p.Workflows["publish"]
	if !ok || flow.Kind != "publish" {
		t.Fatalf("AC2: no publish workflow of kind publish: %+v", flow)
	}
	var path []string
	for at := flow.Start; !flow.Stations[at].Terminal; at = flow.Stations[at].Next {
		path = append(path, at)
		if len(path) > len(flow.Stations) {
			t.Fatalf("AC2: the publish workflow loops: %v", path)
		}
	}
	if !slices.Equal(path, []string{"regression", "publish", "verify", "update"}) {
		t.Fatalf("AC2: the publish item passes %v", path)
	}
	st := flow.Stations
	if st["regression"].Action != "run" || st["regression"].Actions != "regression.yml" ||
		st["publish"].Action != "run" || st["publish"].Actions != "release.yml" || st["update"].Action != "update" {
		t.Fatalf("AC2: the stations do not run Regression, Release and the update: %+v", st)
	}
	if g := p.Gates[st["verify"].Gates[0]]; g.Kind != "check" || g.Command != "verify" || g.Mode != kernel.Enforce {
		t.Fatalf("AC2: verify does not check the servers: %+v", g)
	}
	for name, s := range st {
		if s.Performed() {
			t.Fatalf("AC2: station %s dispatches an agent; publishing is never agent commands", name)
		}
	}
	script, err := fs.ReadFile(Packs, "packs/publish/scripts/verify.sh")
	if err != nil || !strings.Contains(string(script), "/healthz") || !strings.Contains(string(script), "fly-force-instance-id") ||
		!strings.Contains(string(script), "Satelle-Commit") && !strings.Contains(string(script), "[Ss]atelle-[Cc]ommit") {
		t.Fatalf("AC2: verify.sh does not read every machine's /healthz: %v", err)
	}
}

func TestAC5ThePublishPackSchedulesAPublishItemWhenMainMoves(t *testing.T) {
	data, err := fs.ReadFile(Packs, "packs/publish/satelle.toml")
	if err != nil {
		t.Fatal(err)
	}
	flow, err := fs.ReadFile(Packs, "packs/publish/workflows/publish.toml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadFS(fstest.MapFS{"satelle.toml": {Data: data}, "workflows/publish.toml": {Data: flow}})
	if err != nil {
		t.Fatal(err)
	}
	if sch := p.Schedules["publish"]; sch.Workflow != "publish" || !sch.Moved || sch.Every == "" {
		t.Fatalf("AC5: the example schedule %+v", sch)
	}
	for _, d := range p.Diagnose(nil) {
		if strings.HasPrefix(d.Location, "schedules.") {
			t.Fatalf("AC5: a moved schedule of a publish workflow does not validate: %s", d.Message)
		}
	}
}

const flyMachines = `[
 {"id":"e784079b449483","name":"a","state":"started","events":[{"id":"01JEVENTAAAA","type":"start"}],"checks":[{"name":"http","status":"passing"}]},
 {"id":"91852e3f5d0d28","name":"b","state":"started","events":[{"id":"01JEVENTBBBB","type":"launch"}],"image_ref":{"registry":"r","labels":{"id":"label"}}}
]`

func runVerify(t *testing.T, healthz map[string]string) (string, error) {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "published"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimSpace(string(head))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := healthz[r.Header.Get("fly-force-instance-id")]
		if !ok || r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Satelle-Commit", strings.ReplaceAll(got, "HEAD", commit))
		w.Header().Set("Satelle-Commands", "7")
	}))
	t.Cleanup(srv.Close)
	fly := filepath.Join(t.TempDir(), "flyctl")
	if err := os.WriteFile(fly, []byte("#!/bin/sh\ncat <<'EOF'\n"+flyMachines+"\nEOF\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("packs", "publish", "scripts", "verify.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script, "my-server-app", srv.URL+"/", "7")
	cmd.Dir, cmd.Env = repo, append(os.Environ(), "FLYCTL="+fly)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestAC2VerifyReadsEveryTopLevelMachinesHealthzForTheCommitAndCommandSet(t *testing.T) {
	out, err := runVerify(t, map[string]string{"e784079b449483": "HEAD", "91852e3f5d0d28": "HEAD"})
	if err != nil || strings.Count(out, "names ") != 2 || strings.Contains(out, "01JEVENT") || strings.Contains(out, "label") {
		t.Fatalf("AC2: verify of two healthy machines: %v\n%s", err, out)
	}
	out, err = runVerify(t, map[string]string{"e784079b449483": "HEAD", "91852e3f5d0d28": "1111111111111111111111111111111111111111"})
	if err == nil || !strings.Contains(out, "machine 91852e3f5d0d28") || !strings.Contains(out, "1111111111111111111111111111111111111111") {
		t.Fatalf("AC2: verify passed with a machine on another commit: %v\n%s", err, out)
	}
}
