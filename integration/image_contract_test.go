package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// TestNoImageWorkflow is AC1 (sto_b1a7c305): .github/workflows/image.yml is
// deleted, and no workflow names the retired HUB_FLY_APP swap, the retired
// satelle-dev name or a GHCR image. Since sto_a83f7679 the release job of
// release.yml builds, pushes and deploys the satelle-2-server image of the
// commit it releases; no other workflow or job pushes an image or deploys.
func TestNoImageWorkflow(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, ".github", "workflows", "image.yml")); !os.IsNotExist(err) {
		t.Errorf("AC1: .github/workflows/image.yml must be deleted (stat: %v)", err)
	}
	dir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		wf := executableYAML(string(raw))
		for _, banned := range []string{
			"HUB_FLY_APP", "hub-production", "satelle-dev", "ghcr.io",
			"docker/login-action", "packages: write", "environment:",
		} {
			if strings.Contains(wf, banned) {
				t.Errorf("AC1/AC4: .github/workflows/%s contains %q", e.Name(), banned)
			}
		}
		outsideRelease := wf
		if e.Name() == "release.yml" {
			i := strings.Index(wf, "\n  release:\n")
			if i < 0 {
				t.Fatal("release.yml has no release job")
			}
			outsideRelease = wf[:i]
		}
		for _, banned := range []string{"registry.fly.io", "flyctl", "FLY_API_TOKEN", "docker push"} {
			if strings.Contains(outsideRelease, banned) {
				t.Errorf("sto_a83f7679: .github/workflows/%s contains %q outside the release job of release.yml, the one job that deploys", e.Name(), banned)
			}
		}
	}
}

// retiredOnly fails for every paragraph of text (blocks split by blank lines)
// that names one of terms without saying it is retired.
func retiredOnly(t *testing.T, name, text string, terms ...string) {
	t.Helper()
	for _, para := range strings.Split(text, "\n\n") {
		for _, term := range terms {
			if strings.Contains(para, term) && !strings.Contains(para, "retired") {
				t.Errorf("%s names %q outside a history note that says retired:\n%s", name, term, para)
			}
		}
	}
}

// TestNoLiveHubFlyAppReference is AC3: searched for HUB_FLY_APP and
// hub-production, the repository has no live reference; every remaining
// mention (outside tests and the .satelle process records) is a history note
// that says retired.
func TestNoLiveHubFlyAppReference(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".satelle", "bin", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, "_test.go") || !d.Type().IsRegular() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		retiredOnly(t, "AC3: "+rel, string(raw), "HUB_FLY_APP", "hub-production")
		return nil
	})
	if err != nil {
		t.Fatal(err)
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

// TestHostingContractHasNoFlyCLI ensures docs/HOSTING.md stays an image
// contract + operator runbook without Fly provisioning commands. AC2: the
// automated image swap and the GHCR sign-in mode image are gone; the doc says
// the server image is built and pinned by satelle-2-infra's
// scripts/build-image.sh to registry.fly.io and deployed by its
// scripts/deploy.sh, and (sto_a83f7679) that the Release workflow deploys
// the released build. GHCR images
// appear only in the history note that says they are retired, and README.md
// names none.
func TestHostingContractHasNoFlyCLI(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "docs", "HOSTING.md"))
	if err != nil {
		t.Fatalf("read docs/HOSTING.md: %v", err)
	}
	doc := string(raw)
	flat := strings.Join(strings.Fields(doc), " ")

	for _, want := range []string{
		".version",
		"satelle-hub.version",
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
	for _, want := range []string{
		"satelle-2-infra's `scripts/build-image.sh`",
		"`registry.fly.io/<app>@sha256:<digest>`",
		"`scripts/deploy.sh`",
		"The Release workflow deploys the released build",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("AC2: docs/HOSTING.md missing %q", want)
		}
	}
	for _, gone := range []string{"Automated image swap", "Sign-in mode image:", "Not yet aligned"} {
		if strings.Contains(flat, gone) {
			t.Errorf("AC2: docs/HOSTING.md still has the %q passage", gone)
		}
	}
	for _, ref := range ghcrImageRef.FindAllString(doc, -1) {
		retiredOnly(t, "AC2: docs/HOSTING.md", doc, ref)
	}
	for _, ref := range ghcrImageRef.FindAllString(doc, -1) {
		switch ref {
		case "ghcr.io/orbelle/satelle-hub", "ghcr.io/orbelle/satelle-2-server":
		default:
			t.Errorf("AC4: docs/HOSTING.md names %s; only ghcr.io/orbelle/satelle-hub and ghcr.io/orbelle/satelle-2-server may appear, and satelle-dev is retired", ref)
		}
	}
	if !strings.Contains(flat, "no GHCR image is pushed for it") {
		t.Error("AC4: docs/HOSTING.md does not say that no GHCR image is pushed for the server")
	}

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
	if refs := ghcrImageRef.FindAllString(string(readme), -1); len(refs) > 0 {
		t.Errorf("README.md names GHCR images %v; this repository publishes none", refs)
	}
}
