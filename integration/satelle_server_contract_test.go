package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const modulePath = "github.com/orbelle/satelle/v2/"

func deps(t *testing.T, root, pkg string) []string {
	t.Helper()
	cmd := toolchainCommand("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %s: %v", pkg, err)
	}
	return strings.Fields(string(out))
}

// TestBinaryImportBoundary is AC6 (SPEC 17.1, Appendix J) and AC4 of the
// rename to satelle-server: satelle-server imports no driver, gate, hook, gitx
// or tui package, and satelle imports no server package. The fields-only
// intake check both binaries run lives in package intake.
func TestBinaryImportBoundary(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dev := deps(t, root, "./cmd/satelle-server")
	sawIntake := false
	for _, p := range dev {
		rel, ok := strings.CutPrefix(p, modulePath)
		if !ok {
			continue
		}
		sawIntake = sawIntake || rel == "intake"
		for _, banned := range []string{"driver", "gate", "hook", "gitx", "tui"} {
			if rel == banned || strings.HasPrefix(rel, banned+"/") {
				t.Errorf("AC6: cmd/satelle-server imports %s", p)
			}
		}
	}
	if !sawIntake {
		t.Error("AC6: cmd/satelle-server should run the shared fields-only intake check (package intake)")
	}
	cli := deps(t, root, "./cmd/satelle")
	for _, p := range cli {
		if rel, ok := strings.CutPrefix(p, modulePath); ok && (rel == "server" || strings.HasPrefix(rel, "server/")) {
			t.Errorf("AC6: cmd/satelle imports %s", p)
		}
	}
}

// TestSatelleServerImageContract is AC7, and AC3 and AC4 of the rename to
// satelle-server: satelle-server.Dockerfile builds
// the server as a scratch image with the builder's CA
// roots, running as 10001:10001 with ENTRYPOINT ["/satelle-server", "serve"],
// stamped by scripts/build-satelle-server.sh with the release version of its
// commit. satelle-2-infra's
// scripts/build-image.sh builds the hosted image from it; no workflow here
// builds or pushes it (TestNoImageWorkflow). The root Dockerfile is pinned by
// TestNoFlyConfigInRepo.
func TestSatelleServerImageContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "satelle-server.Dockerfile"))
	if err != nil {
		t.Fatalf("read satelle-server.Dockerfile: %v", err)
	}
	dockerfile := string(raw)
	for _, want := range []string{
		"\nFROM scratch\n",
		"COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\n",
		"COPY --from=build /satelle-server /satelle-server\n",
		"\nUSER 10001:10001\n",
		"\nEXPOSE 8080\n",
		"\nENTRYPOINT [\"/satelle-server\", \"serve\"]\n",
		`CMD ["--behind-proxy", "--addr", "private:8080", "--data", "/data"]`,
		"\nARG COMMIT=\"\"\n",
		serverBuildStep,
	} {
		if !strings.Contains(dockerfile, want) {
			t.Errorf("AC7: satelle-server.Dockerfile missing %q", want)
		}
	}
	// The final stage is scratch: nothing after it is built FROM another image.
	if i := strings.LastIndex(dockerfile, "\nFROM "); i < 0 || !strings.HasPrefix(dockerfile[i:], "\nFROM scratch\n") {
		t.Error("AC7: the final stage of satelle-server.Dockerfile must be FROM scratch")
	}
	if strings.Contains(executableYAML(dockerfile), "satelle-hub") {
		t.Error("AC7: satelle-server.Dockerfile must not build or stamp satelle-hub")
	}

	version, err := os.ReadFile(filepath.Join(root, ".version"))
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^satelle-server\.version:`).Match(version) {
		t.Error("AC1: .version holds a satelle-server.version line: the server's version is the release version of its commit, never a fixed string")
	}
	ignore, err := os.ReadFile(filepath.Join(root, ".dockerignore"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(ignore), "\n") {
		if strings.TrimSpace(line) == ".git" {
			t.Error("AC1: .dockerignore leaves out .git, so satelle-server.Dockerfile cannot count the landings since the line tag")
		}
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "build-satelle-server.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"go run ./cmd/dist -version", "-X main.Version=$version -X main.Commit=$commit", "./cmd/satelle-server"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("AC1: scripts/build-satelle-server.sh missing %q", want)
		}
	}
}

func TestSatelleDevImageContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, retired := range []string{"satelle-dev.Dockerfile", filepath.Join("cmd", "satelle-dev"), filepath.Join(".github", "workflows", "image.yml")} {
		if _, err := os.Stat(filepath.Join(root, retired)); !os.IsNotExist(err) {
			t.Errorf("AC3: %s must be gone (stat: %v)", retired, err)
		}
	}
	for _, rel := range []string{".version", "satelle-server.Dockerfile"} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "satelle-dev") {
			t.Errorf("AC3: %s still names satelle-dev", rel)
		}
	}
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range workflows {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "ghcr.io/orbelle/satelle-dev") || strings.Contains(string(raw), "satelle-dev.Dockerfile") {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("AC4: %s still builds or pushes the retired satelle-dev image", rel)
		}
	}
}

func TestAC1SatelleServerBuildsAndNamesItself(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "satelle-server")
	build := toolchainCommand("go", "build", "-o", bin, "./cmd/satelle-server")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("AC1: go build ./cmd/satelle-server: %v\n%s", err, out)
	}
	out, err := fixtureCommand(t, bin, "version").Output()
	if err != nil || !strings.HasPrefix(string(out), "satelle-server version ") {
		t.Errorf("AC1: satelle-server version printed %q (%v)", out, err)
	}
	usage, _ := fixtureCommand(t, bin).CombinedOutput()
	for _, want := range []string{
		"usage: satelle-server serve", "SATELLE_SERVER_BASE_URL", "SATELLE_SERVER_OIDC_ISSUER",
		"SATELLE_SERVER_OIDC_CLIENT_ID", "SATELLE_SERVER_OIDC_CLIENT_SECRET", "SATELLE_SERVER_OIDC_NAMESPACE",
		"SATELLE_SERVER_OWNER_EMAIL", "SATELLE_SERVER_OWNER_PRINCIPAL",
	} {
		if !strings.Contains(string(usage), want) {
			t.Errorf("AC1: usage lacks %q:\n%s", want, usage)
		}
	}
	sources, err := filepath.Glob(filepath.Join(root, "server", "auth", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	sources = append(sources, filepath.Join(root, "server", "server.go"), filepath.Join(root, "intake", "intake.go"), filepath.Join(root, "gate", "check.go"))
	for _, path := range sources {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "satelle-dev") {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("AC1: %s still names satelle-dev", rel)
		}
	}
	for _, path := range []string{filepath.Join("server", "server.go"), filepath.Join("intake", "intake.go"), filepath.Join("gate", "check.go")} {
		raw, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "satelle-server") {
			t.Errorf("AC1: %s does not name satelle-server", path)
		}
	}
}

func TestAC5DocsNameSatelleServer(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	docs := []string{filepath.Join("docs", "SPEC.md"), filepath.Join("docs", "SPEC-APPENDIX.md"), filepath.Join("docs", "HOSTING.md")}
	logins, err := filepath.Glob(filepath.Join(root, "docs", "stories-login", "*.md"))
	if err != nil || len(logins) == 0 {
		t.Fatalf("docs/stories-login: %v", err)
	}
	for _, path := range logins {
		rel, _ := filepath.Rel(root, path)
		docs = append(docs, rel)
	}
	for _, rel := range docs {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, unit := range docUnits(string(raw)) {
			named := strings.ReplaceAll(unit, "rename-satelle-dev-to-satelle-server", "")
			if !strings.Contains(named, "satelle-dev") && !strings.Contains(named, "SATELLE_DEV_") {
				continue
			}
			if !strings.Contains(named, "retired") && !strings.Contains(named, "renamed") && !strings.Contains(named, "rename of") && !strings.Contains(named, "pre-rename") {
				t.Errorf("AC5: %s names satelle-dev or SATELLE_DEV_* outside a note on the rename:\n%s", rel, unit)
			}
		}
	}
	owner, err := os.ReadFile(filepath.Join(root, "docs", "SPEC.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(owner), "- Secrets: SATELLE_SERVER_OIDC_CLIENT_SECRET (C6)") {
		t.Error("AC5: docs/SPEC.md 23.13 does not name SATELLE_SERVER_OIDC_CLIENT_SECRET as the owner's secret act")
	}
	spec, err := os.ReadFile(filepath.Join(root, "docs", "SPEC-APPENDIX.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(spec), "satelle-server is tagged satelle-server/vX.Y.Z") {
		t.Error("AC5: Appendix J does not tag satelle-server releases satelle-server/vX.Y.Z")
	}
	hosting, err := os.ReadFile(filepath.Join(root, "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`satelle-server.Dockerfile`", "`scripts/build-satelle-server.sh`", "`SATELLE_SERVER_BASE_URL`", "`satelle-2-server`"} {
		if !strings.Contains(string(hosting), want) {
			t.Errorf("AC5: docs/HOSTING.md does not name %s", want)
		}
	}
}

func docUnits(text string) []string {
	var units []string
	for _, para := range strings.Split(text, "\n\n") {
		if strings.HasPrefix(strings.TrimSpace(para), "|") {
			units = append(units, strings.Split(para, "\n")...)
			continue
		}
		units = append(units, sentenceBreak.Split(para, -1)...)
	}
	return units
}

var sentenceBreak = regexp.MustCompile(`[.;]\s+`)
