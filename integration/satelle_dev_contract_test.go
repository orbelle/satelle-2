package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const modulePath = "github.com/orbelle/satelle/v2/"

func deps(t *testing.T, root, pkg string) []string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %s: %v", pkg, err)
	}
	return strings.Fields(string(out))
}

// TestBinaryImportBoundary is AC6 (SPEC 17.1, Appendix J): satelle-dev
// imports no driver, gate, hook, gitx or tui package, and satelle imports
// no server package. The fields-only intake check both binaries run lives
// in package intake.
func TestBinaryImportBoundary(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	dev := deps(t, root, "./cmd/satelle-dev")
	sawIntake := false
	for _, p := range dev {
		rel, ok := strings.CutPrefix(p, modulePath)
		if !ok {
			continue
		}
		sawIntake = sawIntake || rel == "intake"
		for _, banned := range []string{"driver", "gate", "hook", "gitx", "tui"} {
			if rel == banned || strings.HasPrefix(rel, banned+"/") {
				t.Errorf("AC6: cmd/satelle-dev imports %s", p)
			}
		}
	}
	if !sawIntake {
		t.Error("AC6: cmd/satelle-dev should run the shared fields-only intake check (package intake)")
	}
	cli := deps(t, root, "./cmd/satelle")
	for _, p := range cli {
		if rel, ok := strings.CutPrefix(p, modulePath); ok && (rel == "server" || strings.HasPrefix(rel, "server/")) {
			t.Errorf("AC6: cmd/satelle imports %s", p)
		}
	}
}

// TestSatelleDevImageContract is AC7: satelle-dev.Dockerfile builds
// the server as a scratch image with the builder's CA
// roots, running as 10001:10001 with ENTRYPOINT ["/satelle-dev", "serve"],
// stamped from satelle-dev.version in .version. satelle-2-infra's
// scripts/build-image.sh builds the hosted image from it; no workflow here
// builds or pushes it (TestNoImageWorkflow). The root Dockerfile is pinned by
// TestNoFlyConfigInRepo.
func TestSatelleDevImageContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "satelle-dev.Dockerfile"))
	if err != nil {
		t.Fatalf("read satelle-dev.Dockerfile: %v", err)
	}
	dockerfile := string(raw)
	for _, want := range []string{
		"\nFROM scratch\n",
		"COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\n",
		"COPY --from=build /satelle-dev /satelle-dev\n",
		"\nUSER 10001:10001\n",
		"\nEXPOSE 8080\n",
		"\nENTRYPOINT [\"/satelle-dev\", \"serve\"]\n",
		`CMD ["--behind-proxy", "--addr", "private:8080", "--data", "/data"]`,
		`sed -n 's/^satelle-dev\.version:[[:space:]]*//p' .version`,
		"-X main.Version=${v}",
		"./cmd/satelle-dev",
	} {
		if !strings.Contains(dockerfile, want) {
			t.Errorf("AC7: satelle-dev.Dockerfile missing %q", want)
		}
	}
	// The final stage is scratch: nothing after it is built FROM another image.
	if i := strings.LastIndex(dockerfile, "\nFROM "); i < 0 || !strings.HasPrefix(dockerfile[i:], "\nFROM scratch\n") {
		t.Error("AC7: the final stage of satelle-dev.Dockerfile must be FROM scratch")
	}
	if strings.Contains(executableYAML(dockerfile), "satelle-hub") {
		t.Error("AC7: satelle-dev.Dockerfile must not build or stamp satelle-hub")
	}

	version, err := os.ReadFile(filepath.Join(root, ".version"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^satelle-dev\.version:[ \t]*([A-Za-z0-9._-]+)[ \t]*$`)
	if n := len(re.FindAllString(string(version), -1)); n != 1 {
		t.Errorf("AC7: .version must hold exactly one satelle-dev.version line, found %d", n)
	}
}
