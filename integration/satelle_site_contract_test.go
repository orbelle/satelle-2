package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestSiteImportBoundary is AC1 (sto_de0f854e; SPEC 17.1, Appendix J): by
// go list -deps, cmd/satelle-site imports only site/, web/assets/ and the
// standard library, plus help, the one embedded source of the help text AC4
// renders, which itself imports only the standard library (so no ledger,
// hub, server, session or secret package, and nothing outside the standard
// library); satelle and satelle-server import nothing under site/; satelle-server
// embeds web/assets as the site does.
func TestSiteImportBoundary(t *testing.T) {
	root := repoRoot(t)
	cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}} {{.Standard}}", "./cmd/satelle-site")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps ./cmd/satelle-site: %v", err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		path, std, _ := strings.Cut(line, " ")
		if std == "true" {
			continue
		}
		rel, ok := strings.CutPrefix(path, modulePath)
		if !ok {
			t.Errorf("AC1: cmd/satelle-site imports %s, outside the module and the standard library", path)
			continue
		}
		seen[rel] = true
		switch {
		case rel == "cmd/satelle-site", rel == "site", strings.HasPrefix(rel, "site/"), rel == "web/assets", strings.HasPrefix(rel, "web/assets/"), rel == "help":
		default:
			t.Errorf("AC1: cmd/satelle-site imports %s", path)
		}
		for _, banned := range []string{"ledger", "hub", "server", "session", "secret", "auth"} {
			if strings.Contains(rel, banned) {
				t.Errorf("AC1: cmd/satelle-site imports %s", path)
			}
		}
	}
	if !seen["site"] || !seen["web/assets"] || !seen["help"] {
		t.Errorf("AC1: cmd/satelle-site should import site, web/assets and help: %v", seen)
	}
	// help is admitted only as text: it must stay a standard-library leaf.
	for _, p := range deps(t, root, "./help") {
		if rel, ok := strings.CutPrefix(p, modulePath); ok && rel != "help" {
			t.Errorf("AC1: help imports %s; the site may take help only while it imports nothing but the standard library", p)
		}
	}
	for _, bin := range []string{"./cmd/satelle", "./cmd/satelle-server"} {
		sawAssets := false
		for _, p := range deps(t, root, bin) {
			rel, ok := strings.CutPrefix(p, modulePath)
			if !ok {
				continue
			}
			sawAssets = sawAssets || rel == "web/assets"
			if rel == "site" || strings.HasPrefix(rel, "site/") {
				t.Errorf("AC1: %s imports %s", bin, p)
			}
		}
		if bin == "./cmd/satelle-server" && !sawAssets {
			t.Error("AC7: cmd/satelle-server should embed web/assets, the look it shares with the site")
		}
	}
}

// TestSatelleSiteImageContract is AC9: satelle-site has its own release
// identity: satelle-site.Dockerfile builds it alone into a scratch image,
// stamped from satelle-site.version in .version (one line), run as
// 10001:10001 with ENTRYPOINT ["/satelle-site", "serve"]; HOSTING.md names
// its tag form and image.
func TestSatelleSiteImageContract(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "satelle-site.Dockerfile"))
	if err != nil {
		t.Fatalf("AC9: read satelle-site.Dockerfile: %v", err)
	}
	dockerfile := string(raw)
	for _, want := range []string{
		"\nFROM scratch\n",
		"COPY --from=build /satelle-site /satelle-site\n",
		"\nUSER 10001:10001\n",
		"\nEXPOSE 8080\n",
		"\nENTRYPOINT [\"/satelle-site\", \"serve\"]\n",
		`CMD ["--addr", "0.0.0.0:8080"]`,
		`sed -n 's/^satelle-site\.version:[[:space:]]*//p' .version`,
		"-X main.Version=${v}",
		"./cmd/satelle-site",
	} {
		if !strings.Contains(dockerfile, want) {
			t.Errorf("AC9: satelle-site.Dockerfile missing %q", want)
		}
	}
	if i := strings.LastIndex(dockerfile, "\nFROM "); i < 0 || !strings.HasPrefix(dockerfile[i:], "\nFROM scratch\n") {
		t.Error("AC9: the final stage of satelle-site.Dockerfile must be FROM scratch")
	}
	for _, banned := range []string{"satelle-hub", "./cmd/satelle-server", "satelle-server.version", "/data"} {
		if strings.Contains(executableYAML(dockerfile), banned) {
			t.Errorf("AC9: satelle-site.Dockerfile names %q", banned)
		}
	}
	version, err := os.ReadFile(filepath.Join(root, ".version"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^satelle-site\.version:[ \t]*([A-Za-z0-9._-]+)[ \t]*$`)
	if n := len(re.FindAllString(string(version), -1)); n != 1 {
		t.Errorf("AC9: .version must hold exactly one satelle-site.version line, found %d", n)
	}
	hosting, err := os.ReadFile(filepath.Join(root, "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(hosting)), " ")
	for _, want := range []string{"`satelle-site.Dockerfile`", "`satelle-site.version`", "`satelle-site/vX.Y.Z`", "image digest", "`SATELLE_SITE_SERVER_URL`"} {
		if !strings.Contains(flat, want) {
			t.Errorf("AC9: docs/HOSTING.md lacks %s", want)
		}
	}
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(makefile), "build-site:") || !strings.Contains(string(makefile), "satelle-site\\.version") {
		t.Error("AC9: the Makefile has no build-site target stamped from satelle-site.version")
	}
}
