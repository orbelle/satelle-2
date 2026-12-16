package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repo root (go.mod)")
		}
		dir = parent
	}
}

func executableYAML(s string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// TestNoFlyConfigInRepo pins the boundary: satelle-2 owns the hub Dockerfile
// and never carries fly.toml or other Fly deployment configuration.
func TestNoFlyConfigInRepo(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		switch d.Name() {
		case "fly.toml", "fly.yaml", "fly.yml":
			rel, _ := filepath.Rel(root, path)
			t.Errorf("%s must not exist in satelle-2; infrastructure owns Fly configuration", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	dockerfile, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	for _, want := range []string{
		"satelle-hub\\.version:",
		"-X main.Version=",
		"USER 10001:10001",
		"EXPOSE 8080",
		`ENTRYPOINT ["/satelle", "hub", "serve"]`,
		`CMD ["--behind-proxy", "--addr", "private:8080", "--data", "/data"]`,
	} {
		if !strings.Contains(string(dockerfile), want) {
			t.Errorf("Dockerfile missing %q", want)
		}
	}
}

// TestVersionFileContract pins .version as the single version source for the
// satelle-hub image and build targets (Makefile, Dockerfile).
func TestVersionFileContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".version"))
	if err != nil {
		t.Fatalf("read .version: %v", err)
	}
	re := regexp.MustCompile(`^satelle-hub\.version:[ \t]*(.+)$`)
	var versions []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if m := re.FindStringSubmatch(line); m != nil {
			versions = append(versions, strings.TrimSpace(m[1]))
		}
	}
	if len(versions) != 1 {
		t.Fatalf(".version must contain exactly one satelle-hub.version line, found %d", len(versions))
	}
	tagOK := regexp.MustCompile(`^2\.[A-Za-z0-9._-]+$`)
	if !tagOK.MatchString(versions[0]) {
		t.Errorf("satelle-hub.version %q must start with 2. and be a valid Docker tag", versions[0])
	}

	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	for _, want := range []string{
		"satelle-hub\\.version:",
		".version",
		"-X main.Version=",
	} {
		if !strings.Contains(string(makefile), want) {
			t.Errorf("Makefile missing version stamping item %q", want)
		}
	}
}

// yamlJobSection returns the body of job name under the top-level jobs: block.
func yamlJobSection(wf, name string) (string, bool) {
	lines := strings.Split(wf, "\n")
	inJobs := false
	start := -1
	prefix := "  " + name + ":"
	for i, line := range lines {
		if !inJobs {
			if strings.TrimSpace(line) == "jobs:" && !strings.HasPrefix(line, " ") {
				inJobs = true
			}
			continue
		}
		if start < 0 {
			if line == prefix {
				start = i
			}
			continue
		}
		if len(line) > 0 && !strings.HasPrefix(line, " ") {
			return strings.Join(lines[start:i], "\n"), true
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			return strings.Join(lines[start:i], "\n"), true
		}
	}
	if start >= 0 {
		return strings.Join(lines[start:], "\n"), true
	}
	return "", false
}

// yamlStepSection returns the YAML block of the named step inside a job section.
func yamlStepSection(job, name string) (string, bool) {
	lines := strings.Split(job, "\n")
	needle := "      - name: " + name
	start := -1
	for i, line := range lines {
		if start < 0 {
			if line == needle {
				start = i
			}
			continue
		}
		if strings.HasPrefix(line, "      - ") {
			return strings.Join(lines[start:i], "\n"), true
		}
	}
	if start >= 0 {
		return strings.Join(lines[start:], "\n"), true
	}
	return "", false
}

// yamlConcurrencyGroup extracts the concurrency group value from a YAML block.
func yamlConcurrencyGroup(block string) string {
	lines := strings.Split(block, "\n")
	inConc := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inConc {
			if trimmed == "concurrency:" {
				inConc = true
			}
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "group:"); ok {
			return strings.TrimSpace(rest)
		}
		if trimmed != "" && !strings.HasPrefix(trimmed, "cancel-in-progress:") {
			break
		}
	}
	return ""
}

// TestHubImageWorkflowContract pins .github/workflows/image.yml: main-only,
// path-filtered, ubuntu-only, per-job concurrency (cancelling for image,
// non-cancelling for deploy), GHCR publish to satelle-hub with .version tag,
// hub-production environment on deploy, optional Fly image-only immediate swap
// that never applies config or secrets, and an unauthenticated /healthz smoke
// check after the swap.
func TestHubImageWorkflowContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "image.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/image.yml: %v", err)
	}
	wf := executableYAML(string(raw))

	for _, want := range []string{
		"branches: [main]",
		"paths:",
		"'**.go'",
		"'go.mod'",
		"'go.sum'",
		"'Dockerfile'",
		"'.version'",
		"'.github/workflows/image.yml'",
		"runs-on: ubuntu-latest",
		"ghcr.io/${{ github.repository_owner }}/satelle-hub",
		"org.opencontainers.image.source=https://github.com/${{ github.repository }}",
		"org.opencontainers.image.revision=${{ github.sha }}",
		"${GHCR_IMAGE}:${{ github.sha }}",
		"${GHCR_IMAGE}:${{ steps.version.outputs.version }}",
		"${GHCR_IMAGE}:main",
		"vars.HUB_FLY_APP != ''",
		"environment: hub-production",
		"secrets.FLY_API_TOKEN",
		"registry.fly.io/${{ vars.HUB_FLY_APP }}",
		"actions/checkout@v6",
		"docker/login-action@v3",
		"superfly/flyctl-actions/setup-flyctl@master",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("image.yml missing required contract item %q", want)
		}
	}

	for _, banned := range []string{
		"ghcr.io/${{ github.repository }}",
		"pull_request:",
		"matrix:",
		"macos-",
		"windows-",
		"--config",
		"--env",
		"flyctl secrets",
		"machine update",
	} {
		if strings.Contains(wf, banned) {
			t.Errorf("image.yml must not contain %q", banned)
		}
	}

	header, _, ok := strings.Cut(wf, "\njobs:\n")
	if !ok {
		t.Fatal("image.yml missing top-level jobs: block")
	}
	if strings.Contains(header, "concurrency:") {
		t.Error("image.yml must set concurrency per job, not at workflow level (so a newer push cannot cancel an in-flight deploy)")
	}

	imageJob, ok := yamlJobSection(wf, "image")
	if !ok {
		t.Fatal("image.yml missing image job")
	}
	imageGroup := yamlConcurrencyGroup(imageJob)
	if imageGroup == "" {
		t.Error("image job missing concurrency group")
	}
	if !strings.Contains(imageJob, "cancel-in-progress: true") {
		t.Error("image job must set cancel-in-progress: true")
	}
	if !strings.Contains(imageJob, "GHCR_IMAGE: ghcr.io/${{ github.repository_owner }}/satelle-hub") {
		t.Error("image job must publish to ghcr.io/${{ github.repository_owner }}/satelle-hub")
	}
	versionStep, ok := yamlStepSection(imageJob, "Resolve version from .version")
	if !ok {
		t.Fatal("image job missing Resolve version from .version step")
	}
	for _, want := range []string{
		"id: version",
		"satelle-hub\\.version:",
		".version",
		"exit 1",
		"version=$v",
	} {
		if !strings.Contains(versionStep, want) {
			t.Errorf("version step missing %q", want)
		}
	}
	if strings.Count(imageJob, `"${GHCR_IMAGE}:${{ steps.version.outputs.version }}"`) < 2 {
		t.Error("image job must both tag and push the .version tag to GHCR")
	}

	deployJob, ok := yamlJobSection(wf, "deploy")
	if !ok {
		t.Fatal("image.yml missing deploy job")
	}
	deployGroup := yamlConcurrencyGroup(deployJob)
	if deployGroup == "" {
		t.Error("deploy job missing concurrency group")
	}
	if deployGroup == imageGroup {
		t.Errorf("deploy job concurrency group %q must be distinct from image job group", deployGroup)
	}
	if !strings.Contains(deployJob, "cancel-in-progress: false") {
		t.Error("deploy job must set cancel-in-progress: false")
	}
	if strings.Contains(deployJob, "cancel-in-progress: true") {
		t.Error("deploy job must not set cancel-in-progress: true")
	}
	if !strings.Contains(deployJob, "environment: hub-production") {
		t.Error("deploy job must run in environment hub-production")
	}
	if !strings.Contains(deployJob, "GHCR_IMAGE: ghcr.io/${{ github.repository_owner }}/satelle-hub") {
		t.Error("deploy job must pull from ghcr.io/${{ github.repository_owner }}/satelle-hub")
	}

	foundDeploy := false
	for _, line := range strings.Split(deployJob, "\n") {
		if !strings.Contains(line, "flyctl deploy") {
			continue
		}
		foundDeploy = true
		for _, flag := range []string{"--app", "--image", "--strategy immediate"} {
			if !strings.Contains(line, flag) {
				t.Errorf("flyctl deploy command %q missing %q", strings.TrimSpace(line), flag)
			}
		}
	}
	if !foundDeploy {
		t.Error("deploy job missing flyctl deploy command")
	}

	smokeStep, ok := yamlStepSection(deployJob, "Verify /healthz on public URL")
	if !ok {
		t.Fatal("deploy job missing Verify /healthz on public URL smoke step")
	}
	deployIdx := strings.Index(deployJob, "flyctl deploy")
	smokeIdx := strings.Index(deployJob, "Verify /healthz on public URL")
	if smokeIdx <= deployIdx {
		t.Error("smoke step must run after flyctl deploy")
	}
	for _, want := range []string{
		"if: steps.app.outputs.deployable == 'true'",
		"https://${FLY_APP}.fly.dev/healthz",
		`"200"`,
		"exit 1",
	} {
		if !strings.Contains(smokeStep, want) {
			t.Errorf("smoke step missing %q", want)
		}
	}
	for _, banned := range []string{
		"FLY_API_TOKEN",
		"secrets.",
		"Authorization",
		"Bearer",
	} {
		if strings.Contains(smokeStep, banned) {
			t.Errorf("smoke step must send no credentials (found %q)", banned)
		}
	}
}

// TestPlatformChecksWorkflowContract pins .github/workflows/platforms.yml:
// pull_request and workflow_dispatch only (no push trigger), ubuntu-only, and
// cancelling concurrency.
func TestPlatformChecksWorkflowContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "platforms.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/platforms.yml: %v", err)
	}
	wf := executableYAML(string(raw))

	for _, want := range []string{
		"pull_request:",
		"workflow_dispatch:",
		"cancel-in-progress: true",
		"os: [ubuntu-latest]",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("platforms.yml missing required contract item %q", want)
		}
	}

	for _, banned := range []string{
		"push:",
		"macos-",
		"windows-",
	} {
		if strings.Contains(wf, banned) {
			t.Errorf("platforms.yml must not contain %q", banned)
		}
	}
}

var ghcrImageRef = regexp.MustCompile(`ghcr\.io/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+`)

func assertOnlySatelleHubGHCR(t *testing.T, name, text string) {
	t.Helper()
	assertOnlyGHCR(t, name, text, "ghcr.io/orbelle/satelle-hub")
}

// assertOnlyGHCR fails when text names no GHCR image, omits
// ghcr.io/orbelle/satelle-hub, or names any GHCR image outside allowed.
func assertOnlyGHCR(t *testing.T, name, text string, allowed ...string) {
	t.Helper()
	refs := ghcrImageRef.FindAllString(text, -1)
	if len(refs) == 0 {
		t.Errorf("%s missing published image name ghcr.io/orbelle/satelle-hub", name)
		return
	}
	hasHub := false
	for _, ref := range refs {
		if ref == "ghcr.io/orbelle/satelle-hub" {
			hasHub = true
		}
		if !slices.Contains(allowed, ref) {
			t.Errorf("%s references %q; expected only %s", name, ref, strings.Join(allowed, " or "))
		}
	}
	if !hasHub {
		t.Errorf("%s missing published image name ghcr.io/orbelle/satelle-hub", name)
	}
}

// TestHostingContractHasNoFlyCLI ensures docs/HOSTING.md stays an image
// contract + operator runbook without Fly provisioning commands, and names the
// published GHCR repository consistently with README.md. HOSTING.md may also
// name ghcr.io/orbelle/satelle-dev, the sign-in mode image (SPEC 17.3); README.md
// stays pinned to satelle-hub alone.
func TestHostingContractHasNoFlyCLI(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "docs", "HOSTING.md"))
	if err != nil {
		t.Fatalf("read docs/HOSTING.md: %v", err)
	}
	doc := string(raw)

	for _, want := range []string{
		"ghcr.io/orbelle/satelle-hub",
		"hub-production",
		"HUB_FLY_APP",
		".version",
		"satelle-hub.version",
		".fly.dev/healthz",
		"--behind-proxy",
		"private:8080",
		"/healthz",
		"/data",
		"10001",
		"SATELLE_SEED_TOKEN",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/HOSTING.md missing image contract item %q", want)
		}
	}
	assertOnlyGHCR(t, "docs/HOSTING.md", doc, "ghcr.io/orbelle/satelle-hub", "ghcr.io/orbelle/satelle-dev")

	for _, banned := range []string{
		"fly apps ",
		"fly deploy",
		"fly secrets ",
		"fly volumes ",
		"fly machines ",
		"fly ips ",
	} {
		if strings.Contains(doc, banned) {
			t.Errorf("docs/HOSTING.md must not contain Fly CLI command %q; infrastructure owns Fly operations", banned)
		}
	}

	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	assertOnlySatelleHubGHCR(t, "README.md", string(readme))
}
