package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const stubCommit = "0123456789abcdef0123456789abcdef01234567"

const stubFlyctl = `#!/bin/sh
echo "flyctl $*" >> "$STUB_LOG"
case "$1 $2" in
"machines list")
  for a in $STUB_MISSING; do
    if [ "$a" = "$4" ]; then
      echo "Error: failed to list VMs: app not found (Request ID: stub)" >&2
      exit 1
    fi
  done
  for a in $STUB_EMPTY; do
    if [ "$a" = "$4" ]; then
      echo "[]"
      exit 0
    fi
  done
  if [ -n "${STUB_FLY_FAIL:-}" ]; then
    echo "Error: $STUB_FLY_FAIL" >&2
    exit 1
  fi
  echo '[{"id":"m1"},{"id":"m2"}]'
  ;;
"deploy --app") ;;
*)
  echo "stub flyctl: unexpected $*" >&2
  exit 3
  ;;
esac
`

const stubDocker = `#!/bin/sh
echo "docker $*" >> "$STUB_LOG"
case "$1" in
push) ;;
inspect)
  for last; do :; done
  echo "${last%:*}@sha256:$(printf %s "$last" | sha256sum | cut -c1-64)"
  ;;
*)
  echo "stub docker: unexpected $*" >&2
  exit 3
  ;;
esac
`

const stubCurl = `#!/bin/sh
for last; do :; done
echo "curl $last" >> "$STUB_LOG"
case "$last" in
*/healthz) printf '{"commit":"%s"}' "${STUB_SERVED:-$COMMIT}" ;;
*/v1/hub) printf '{"commands":%s}' "$STUB_COMMANDS" ;;
*) exit 22 ;;
esac
`

type stubRun struct {
	dir    string
	record string
	log    string
	env    []string
}

func newStubRun(t *testing.T, env ...string) *stubRun {
	t.Helper()
	for _, prog := range []string{"sh", "jq", "grep", "head", "mktemp", "rm", "sha256sum", "cut", "sleep"} {
		if _, err := exec.LookPath(prog); err != nil {
			t.Fatalf("the stub run needs %s on PATH: %v", prog, err)
		}
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"flyctl": stubFlyctl, "docker": stubDocker, "curl": stubCurl} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := &stubRun{dir: dir, record: filepath.Join(dir, "record"), log: filepath.Join(dir, "calls")}
	s.env = append([]string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + dir,
		"TMPDIR=" + dir,
		"COMMIT=" + stubCommit,
		"STUB_LOG=" + s.log,
		"STUB_COMMANDS=7",
		"VERIFY_TRIES=1",
		"VERIFY_PAUSE=0",
	}, env...)
	return s
}

func (s *stubRun) run(t *testing.T, script string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join("..", "..", "scripts", "release", script)}, args...)...)
	cmd.Env = s.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func (s *stubRun) calls(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(s.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func callsNaming(calls []string, prefix, app string) []string {
	var out []string
	for _, c := range calls {
		if strings.HasPrefix(c, prefix) && strings.Contains(c, app) {
			out = append(out, c)
		}
	}
	return out
}

func linesNaming(text, app string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, app) {
			out = append(out, line)
		}
	}
	return out
}

func requireSkipLine(t *testing.T, ac, stdout, app, why string) {
	t.Helper()
	lines := linesNaming(stdout, app)
	if len(lines) != 1 {
		t.Fatalf("%s: deploy prints %d lines naming %s, not one:\n%s", ac, len(lines), app, stdout)
	}
	for _, want := range []string{"skipped " + app, "not provisioned in Fly", why, "nothing pushed or swapped", "satelle-2-infra's first deploy of " + app} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("%s: the skip line %q lacks %q", ac, lines[0], want)
		}
	}
}

func requireDeployed(t *testing.T, ac string, calls []string, app string) {
	t.Helper()
	image := "registry.fly.io/" + app + ":" + stubCommit
	if got := callsNaming(calls, "docker push", image); len(got) != 1 {
		t.Errorf("%s: %s is pushed %d times, not once: %q", ac, image, len(got), calls)
	}
	swaps := callsNaming(calls, "flyctl deploy --app "+app+" ", "")
	if len(swaps) != 1 || !strings.Contains(swaps[0], "--image registry.fly.io/"+app+"@sha256:") {
		t.Errorf("%s: %s is not swapped once by digest: %q", ac, app, calls)
	}
	for _, c := range swaps {
		if m := configFlag.FindString(c); m != "" {
			t.Errorf("%s: the swap of %s passes %q", ac, app, m)
		}
	}
}

func requireUntouched(t *testing.T, ac string, calls []string, app string) {
	t.Helper()
	for _, c := range calls {
		if strings.HasPrefix(c, "docker push") && strings.Contains(c, "/"+app+":") {
			t.Errorf("%s: %s is pushed though it is not provisioned: %q", ac, app, c)
		}
		if strings.HasPrefix(c, "flyctl deploy") && strings.Contains(c, "--app "+app+" ") {
			t.Errorf("%s: %s is swapped though it is not provisioned: %q", ac, app, c)
		}
	}
}

func TestAC1DeploySkipsAnAppWithNoFlyAppAndDeploysTheOthers(t *testing.T) {
	for _, tc := range []struct {
		name, missing, deployed, why string
	}{
		{"the site is missing", "satelle-2-site", "satelle-2-server", "no app named satelle-2-site exists"},
		{"the server is missing", "satelle-2-server", "satelle-2-site", "no app named satelle-2-server exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStubRun(t, "STUB_MISSING="+tc.missing)
			stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server", "satelle-2-site")
			if code != 0 {
				t.Fatalf("AC1: deploy exits %d with %s missing:\n%s%s", code, tc.missing, stdout, stderr)
			}
			calls := s.calls(t)
			requireSkipLine(t, "AC1", stdout, tc.missing, tc.why)
			requireUntouched(t, "AC1", calls, tc.missing)
			requireDeployed(t, "AC1", calls, tc.deployed)
		})
	}
}

func TestAC1DeploySkipsAnAppWithNoMachinesAndDeploysTheOthers(t *testing.T) {
	s := newStubRun(t, "STUB_EMPTY=satelle-2-site")
	stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server", "satelle-2-site")
	if code != 0 {
		t.Fatalf("AC1: deploy exits %d with satelle-2-site holding no machines:\n%s%s", code, stdout, stderr)
	}
	calls := s.calls(t)
	requireSkipLine(t, "AC1", stdout, "satelle-2-site", "the app has no machines")
	requireUntouched(t, "AC1", calls, "satelle-2-site")
	requireDeployed(t, "AC1", calls, "satelle-2-server")
}

func TestAC1DeployPushesAndSwapsTheServerFirstWhenEveryAppIsProvisioned(t *testing.T) {
	s := newStubRun(t)
	stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server", "satelle-2-site")
	if code != 0 {
		t.Fatalf("AC1: deploy exits %d:\n%s%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, "skipped") {
		t.Errorf("AC1: deploy skips a provisioned app:\n%s", stdout)
	}
	calls := s.calls(t)
	requireDeployed(t, "AC1", calls, "satelle-2-server")
	requireDeployed(t, "AC1", calls, "satelle-2-site")
	lastPush, firstSwap, serverSwap, siteSwap := -1, -1, -1, -1
	for i, c := range calls {
		switch {
		case strings.HasPrefix(c, "docker push"):
			lastPush = i
		case strings.HasPrefix(c, "flyctl deploy --app satelle-2-server "):
			serverSwap = i
		case strings.HasPrefix(c, "flyctl deploy --app satelle-2-site "):
			siteSwap = i
		}
		if firstSwap < 0 && strings.HasPrefix(c, "flyctl deploy") {
			firstSwap = i
		}
	}
	if lastPush > firstSwap || serverSwap > siteSwap {
		t.Errorf("AC1: deploy does not push both images before swapping the server and then the site: %q", calls)
	}
}

func TestAC1DeployRefusesWhenFlyCannotSayWhetherAnAppExists(t *testing.T) {
	s := newStubRun(t, "STUB_FLY_FAIL=unauthorized")
	stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server", "satelle-2-site")
	if code == 0 {
		t.Fatalf("AC1: deploy exits 0 when flyctl fails for another cause:\n%s", stdout)
	}
	if !strings.Contains(stderr, "satelle-2-server") || !strings.Contains(stderr, "unauthorized") {
		t.Errorf("AC1: the refusal does not name the app and the cause: %q", stderr)
	}
	for _, c := range s.calls(t) {
		if strings.HasPrefix(c, "docker push") || strings.HasPrefix(c, "flyctl deploy") {
			t.Errorf("AC1: deploy changes something after the failed check: %q", c)
		}
	}
}

func TestAC2VerifyChecksOnlyTheDeployedAppsAndReportsTheSkippedOne(t *testing.T) {
	s := newStubRun(t, "STUB_MISSING=satelle-2-site", "HUB_APP=satelle-2-server", "WANT_COMMANDS=7")
	if stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server", "satelle-2-site"); code != 0 {
		t.Fatalf("AC2: deploy exits %d:\n%s%s", code, stdout, stderr)
	}
	before := len(s.calls(t))
	stdout, stderr, code := s.run(t, "verify.sh", s.record, "satelle-2-server=https://v2.satelle.dev", "satelle-2-site=https://satelle-2-site.fly.dev")
	if code != 0 {
		t.Fatalf("AC2: verify exits %d after the site was skipped:\n%s%s", code, stdout, stderr)
	}
	checked := s.calls(t)[before:]
	want := []string{"curl https://v2.satelle.dev/healthz", "curl https://v2.satelle.dev/v1/hub"}
	if strings.Join(checked, "\n") != strings.Join(want, "\n") {
		t.Errorf("AC2: verify checks %q, not only the deployed server %q", checked, want)
	}
	site := linesNaming(stdout, "satelle-2-site")
	if len(site) != 1 || !strings.Contains(site[0], "skipped satelle-2-site") || !strings.Contains(site[0], "not deployed") {
		t.Errorf("AC2: verify does not report the skipped site in one line:\n%s", stdout)
	}
	if !strings.Contains(stdout, "satelle-2-server (https://v2.satelle.dev/healthz) names commit "+stubCommit) {
		t.Errorf("AC2: verify does not report the server's commit:\n%s", stdout)
	}
}

func TestAC2VerifyFailsADeployedAppWhoseHealthzNamesAnotherCommit(t *testing.T) {
	s := newStubRun(t)
	if stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server"); code != 0 {
		t.Fatalf("AC2: deploy exits %d:\n%s%s", code, stdout, stderr)
	}
	s.env = append(s.env, "STUB_SERVED=ffffffffffffffffffffffffffffffffffffffff")
	_, stderr, code := s.run(t, "verify.sh", s.record, "satelle-2-server=https://v2.satelle.dev")
	if code == 0 || !strings.Contains(stderr, "satelle-2-server") {
		t.Errorf("AC2: verify passes or does not name the app when /healthz names another commit (exit %d): %q", code, stderr)
	}
	_, stderr, code = s.run(t, "verify.sh", s.record, "satelle-2-site=https://satelle-2-site.fly.dev")
	if code == 0 || !strings.Contains(stderr, "satelle-2-site") {
		t.Errorf("AC2: verify passes an app the deploy neither deployed nor skipped (exit %d): %q", code, stderr)
	}
}

func TestAC3WithSatelle2SiteMissingTheServerIsPushedAndSwappedTheSiteSkippedAndDeployExits0(t *testing.T) {
	s := newStubRun(t, "STUB_MISSING=satelle-2-site")
	stdout, stderr, code := s.run(t, "deploy.sh", s.record, "satelle-2-server", "satelle-2-site")
	if code != 0 {
		t.Fatalf("AC3: deploy exits %d, not 0:\n%s%s", code, stdout, stderr)
	}
	calls := s.calls(t)
	requireDeployed(t, "AC3", calls, "satelle-2-server")
	requireUntouched(t, "AC3", calls, "satelle-2-site")
	requireSkipLine(t, "AC3", stdout, "satelle-2-site", "no app named satelle-2-site exists")
	record, err := os.ReadFile(s.record)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), "skipped satelle-2-site\n") || !strings.Contains(string(record), "deployed satelle-2-server registry.fly.io/satelle-2-server@sha256:") {
		t.Errorf("AC3: the deploy record does not hold the swapped server and the skipped site:\n%s", record)
	}
}

func TestAC1ReleaseRunsDeployAndVerifyOverTheServerThenTheSite(t *testing.T) {
	deploy := section(t, workflow(t, "release.yml"), "  deploy:")
	requireAll(t, "AC1", "the deploy step", stepBody(t, deploy, "Push and swap in each provisioned app"),
		`sh scripts/release/deploy.sh "$RUNNER_TEMP/deploy-record" "$SERVER_APP" "$SITE_APP"`,
		"FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}",
	)
	requireAll(t, "AC2", "the verify step", stepBody(t, deploy, "Require each deployed app's /healthz to name the commit"),
		`want=$(go run ./cmd/dist -commands)`,
		`HUB_APP="$SERVER_APP" WANT_COMMANDS="$want" sh scripts/release/verify.sh "$RUNNER_TEMP/deploy-record" "$SERVER_APP=$SERVER_URL" "$SITE_APP=$SITE_URL"`,
	)
}
