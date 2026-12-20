package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

const (
	commitC = "0123456789abcdef0123456789abcdef01234567"
	imageC  = "registry.fly.io/satelle-2-server:" + commitC
	oldImg  = "registry.fly.io/satelle-2-server@sha256:aaaa"
)

func releaseJob(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines = append(lines, line)
		}
	}
	wf := strings.Join(lines, "\n")
	start := strings.Index(wf, "\n  release:\n")
	if start < 0 {
		t.Fatal("release.yml has no release job")
	}
	return wf[start:]
}

func indexOf(t *testing.T, ac, text, want string) int {
	t.Helper()
	i := strings.Index(text, want)
	if i < 0 {
		t.Errorf("%s: the release job lacks %q", ac, want)
	}
	return i
}

func TestAC1ReleaseBuildsPushesAndUpdatesEverySatelle2ServerMachineToTheImageOfTheCommit(t *testing.T) {
	job := releaseJob(t)
	for _, want := range []string{
		"HUB_APP: satelle-2-server",
		"built=$(git rev-parse HEAD)",
		`image="registry.fly.io/$HUB_APP:$built"`,
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
		"flyctl auth docker",
		`docker build -f satelle-server.Dockerfile --build-arg COMMIT="$built" -t "$image" .`,
		`docker push "$image"`,
		`flyctl machine list --app "$HUB_APP" --json > "$RUNNER_TEMP/machines-before.json"`,
		`ids=$(jq -r '.[].id' "$RUNNER_TEMP/machines-before.json")`,
		"for id in $ids; do",
		`flyctl machine update "$id" --app "$HUB_APP" --image "$IMAGE" --wait-timeout 300 --yes`,
	} {
		indexOf(t, "AC1", job, want)
	}
	if strings.Count(job, "FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}") != 2 {
		t.Error("AC1: FLY_API_TOKEN is not given to exactly the push and the update")
	}
	for _, banned := range []string{"flyctl deploy", "fly deploy", "--config", "--vm-", "--env", "--volume", "--memory", "--cpus"} {
		if strings.Contains(job, banned) {
			t.Errorf("AC1/AC2: the release job runs %q, which changes more than the image", banned)
		}
	}
}

func TestAC2ReleaseChecksEveryMachineKeepsItsSizeEnvAndMounts(t *testing.T) {
	job := releaseJob(t)
	update := indexOf(t, "AC2", job, "flyctl machine update")
	after := indexOf(t, "AC2", job, `flyctl machine list --app "$HUB_APP" --json > "$RUNNER_TEMP/machines-after.json"`)
	check := indexOf(t, "AC2", job, `go run ./cmd/hubdeploy machines -image "$IMAGE" "$RUNNER_TEMP/machines-before.json" "$RUNNER_TEMP/machines-after.json"`)
	if !(update < after && after < check) {
		t.Error("AC2: the machines are not listed and compared after the update")
	}
}

func machine(id, image string, guest, env, mounts string) Machine {
	return Machine{ID: id, Config: MachineConfig{Image: image, Guest: json.RawMessage(guest), Env: json.RawMessage(env), Mounts: json.RawMessage(mounts)}}
}

const (
	guest  = `{"cpu_kind":"shared","cpus":1,"memory_mb":512}`
	env    = `{"SATELLE_SERVER_BASE_URL":"https://v2.satelle.dev","PRIMARY_REGION":"syd"}`
	mounts = `[{"volume":"vol_1","path":"/data","name":"satelle_data"}]`
)

func TestAC2MachinesWhoseSizeEnvAndMountsAreUnchangedPass(t *testing.T) {
	before := []Machine{machine("m1", oldImg, guest, env, mounts), machine("m2", oldImg, guest, `{}`, `[]`)}
	after := []Machine{
		machine("m2", imageC, guest, `{}`, `[]`),
		machine("m1", imageC, `{"memory_mb":512,"cpus":1,"cpu_kind":"shared"}`, `{"PRIMARY_REGION":"syd","SATELLE_SERVER_BASE_URL":"https://v2.satelle.dev"}`, mounts),
	}
	if diffs := CompareMachines(before, after, imageC); len(diffs) != 0 {
		t.Errorf("AC2: unchanged machines reported as changed: %v", diffs)
	}
}

func TestAC2AMachineWhoseSizeEnvOrMountsChangedFailsNamingTheDifference(t *testing.T) {
	before := []Machine{machine("m1", oldImg, guest, env, mounts)}
	for name, tc := range map[string]struct {
		after Machine
		want  string
	}{
		"size":       {machine("m1", imageC, `{"cpu_kind":"shared","cpus":1,"memory_mb":256}`, env, mounts), "machine m1: size (guest) was"},
		"env":        {machine("m1", imageC, guest, `{"PRIMARY_REGION":"syd"}`, mounts), "machine m1: env was"},
		"mounts":     {machine("m1", imageC, guest, env, `[]`), "machine m1: mounts was"},
		"old image":  {machine("m1", oldImg, guest, env, mounts), "machine m1 runs " + oldImg + ", not " + imageC},
		"other host": {machine("m9", imageC, guest, env, mounts), "machine m1 is gone after the deploy"},
	} {
		diffs := CompareMachines(before, []Machine{tc.after}, imageC)
		if !strings.Contains(strings.Join(diffs, "\n"), tc.want) {
			t.Errorf("AC2: %s changed, and the comparison says %v, not %q", name, diffs, tc.want)
		}
	}
	if diffs := CompareMachines(nil, nil, imageC); len(diffs) == 0 {
		t.Error("AC2: a deploy with no machine before it passes")
	}
}

func TestAC2MachinesCommandFailsWhenAMachineEnvChangedAndPassesWhenNoneDid(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, ms []Machine) string {
		raw, err := json.Marshal(ms)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	before := write("before.json", []Machine{machine("m1", oldImg, guest, env, mounts)})
	same := write("same.json", []Machine{machine("m1", imageC, guest, env, mounts)})
	changed := write("changed.json", []Machine{machine("m1", imageC, guest, `{}`, mounts)})
	var out, errOut bytes.Buffer
	if code := run([]string{"machines", "-image", imageC, before, same}, &out, &errOut); code != 0 {
		t.Errorf("AC2: unchanged machines exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "machine m1 runs "+imageC+"; its size, env and mounts are as before the deploy") {
		t.Errorf("AC2: the pass does not say what it checked: %s", out.String())
	}
	errOut.Reset()
	if code := run([]string{"machines", "-image", imageC, before, changed}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "machine m1: env was") {
		t.Errorf("AC2: a changed env exits %d with %q", code, errOut.String())
	}
}

func fixtureHub(t *testing.T, commit string, commands *atomic.Int64) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"name": "satelle-server", "commit": commit})
	})
	mux.HandleFunc("GET "+hub.InfoPath, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(hub.Reply{Protocol: 2, Commands: int(commands.Load())})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestAC3ReleaseRequiresTheHubToReportTheCommandSetOfTheBuildBeforePublishing(t *testing.T) {
	job := releaseJob(t)
	check := indexOf(t, "AC3", job, `go run ./cmd/hubdeploy hub -base "$HUB_URL" -commit "$BUILT" -wait 5m`)
	indexOf(t, "AC3", job, "HUB_URL: https://v2.satelle.dev")
	publish := indexOf(t, "AC3", job, "gh release create")
	if check > publish {
		t.Error("AC3: the hub is checked after the release is published")
	}
}

func TestAC3AHubReportingTheCommandSetOfTheBuildPasses(t *testing.T) {
	var commands atomic.Int64
	commands.Store(int64(hub.CommandSet))
	srv := fixtureHub(t, commitC, &commands)
	var out, errOut bytes.Buffer
	if code := run([]string{"hub", "-base", srv.URL + "/", "-commit", commitC, "-wait", "5s", "-every", "10ms"}, &out, &errOut); code != 0 {
		t.Fatalf("AC3: exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "with command set") {
		t.Errorf("AC3: the pass does not name the command set: %s", out.String())
	}
}

func TestAC3AHubStillOnTheOldCommandSetFailsNamingTheDifference(t *testing.T) {
	var commands atomic.Int64
	commands.Store(int64(hub.CommandSet - 1))
	srv := fixtureHub(t, "e5b4733c83c6718d53e1460051c6231d25933d11", &commands)
	var out, errOut bytes.Buffer
	code := run([]string{"hub", "-base", srv.URL, "-commit", commitC, "-wait", "100ms", "-every", "10ms"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("AC3: an old hub exits %d", code)
	}
	for _, want := range []string{
		"does not serve the build at " + commitC,
		"reports command set " + itoa(hub.CommandSet-1) + ", the build at " + commitC + " has command set " + itoa(hub.CommandSet),
		`serves commit "e5b4733c83c6718d53e1460051c6231d25933d11", not ` + commitC,
	} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("AC3: the failure %q does not name %q", errOut.String(), want)
		}
	}
}

func TestAC3TheCheckWaitsForTheRestartedHubToServeTheBuild(t *testing.T) {
	var commands atomic.Int64
	commands.Store(int64(hub.CommandSet - 1))
	srv := fixtureHub(t, commitC, &commands)
	go func() {
		time.Sleep(50 * time.Millisecond)
		commands.Store(int64(hub.CommandSet))
	}()
	got, err := AwaitHub(t.Context(), srv.Client(), srv.URL, Served{Commit: commitC, Commands: hub.CommandSet}, 10*time.Millisecond)
	if err != nil || got.Commands != hub.CommandSet {
		t.Errorf("AC3: the check did not wait for the hub: %v %v", got, err)
	}
}

func TestAC3AnUnreachableHubFailsTheCheck(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	var out, errOut bytes.Buffer
	if code := run([]string{"hub", "-base", srv.URL, "-commit", commitC, "-wait", "50ms", "-every", "10ms"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "did not answer as the build at "+commitC) {
		t.Errorf("AC3: an unreachable hub exits %d with %q", code, errOut.String())
	}
}

func TestAC4AFailedBuildOrDeployFailsTheRunBeforeAnyReleaseIsPublished(t *testing.T) {
	job := releaseJob(t)
	publish := indexOf(t, "AC4", job, "gh release create")
	for _, step := range []string{
		`docker build -f satelle-server.Dockerfile`,
		`docker push "$image"`,
		"flyctl machine update",
		"go run ./cmd/hubdeploy machines",
		"go run ./cmd/hubdeploy hub",
	} {
		if i := indexOf(t, "AC4", job, step); i > publish {
			t.Errorf("AC4: %q runs after the release is published", step)
		}
	}
	for _, banned := range []string{"continue-on-error", "if:"} {
		if strings.Contains(job, banned) {
			t.Errorf("AC4: the release job has %q, so a failed step may still publish", banned)
		}
	}
	for _, strict := range []string{"set -eu\n          built=", "set -eu -o pipefail\n          flyctl machine list"} {
		indexOf(t, "AC4", job, strict)
	}
	indexOf(t, "AC4", job, "exit 1")
}

func itoa(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}
