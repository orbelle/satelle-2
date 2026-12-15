package integration

import (
	"io/fs"
	"os"
	"path/filepath"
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

// TestHubImageWorkflowContract pins .github/workflows/image.yml: main-only,
// path-filtered, ubuntu-only, cancelling concurrency, GHCR publish, and an
// optional Fly image-only swap that never applies config or secrets.
func TestHubImageWorkflowContract(t *testing.T) {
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
		"'.github/workflows/image.yml'",
		"cancel-in-progress: true",
		"runs-on: ubuntu-latest",
		"ghcr.io/orbelle/satelle-2-hub",
		"${GHCR_IMAGE}:${{ github.sha }}",
		"${GHCR_IMAGE}:main",
		"vars.HUB_FLY_APP != ''",
		"secrets.FLY_API_TOKEN",
		"registry.fly.io/${{ vars.HUB_FLY_APP }}",
		"flyctl deploy --app",
		"--image",
		"actions/checkout@v6",
		"docker/login-action@v3",
		"superfly/flyctl-actions/setup-flyctl@master",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("image.yml missing required contract item %q", want)
		}
	}

	for _, banned := range []string{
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
}

// TestHostingContractHasNoFlyCLI ensures docs/HOSTING.md stays an image
// contract + operator runbook without Fly provisioning commands.
func TestHostingContractHasNoFlyCLI(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "docs", "HOSTING.md"))
	if err != nil {
		t.Fatalf("read docs/HOSTING.md: %v", err)
	}
	doc := string(raw)

	for _, want := range []string{
		"ghcr.io/orbelle/satelle-2-hub",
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
}
