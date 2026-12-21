package integration

import (
	"os"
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
	cmd := toolchainCommand("go", "list", "-deps", "-f", "{{.ImportPath}} {{.Standard}}", "./cmd/satelle-site")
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

func TestSatelleSiteImageContract(t *testing.T) {
	root := repoRoot(t)
	dockerfile := readRepo(t, root, "satelle-site.Dockerfile")
	for _, want := range []string{
		"\nFROM scratch\n",
		"COPY --from=build /satelle-site /satelle-site\n",
		"\nUSER 10001:10001\n",
		"\nEXPOSE 8080\n",
		"\nENTRYPOINT [\"/satelle-site\", \"serve\"]\n",
		`CMD ["--addr", "0.0.0.0:8080"]`,
		"\nARG COMMIT=\"\"\n",
		"\nRUN sh scripts/build-satelle-site.sh /satelle-site\n",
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
	hosting := strings.Join(strings.Fields(readRepo(t, root, "docs", "HOSTING.md")), " ")
	for _, want := range []string{"`satelle-site.Dockerfile`", "`scripts/build-satelle-site.sh`", "`registry.fly.io/satelle-2-site:<commit>`", "`SATELLE_SITE_SERVER_URL`"} {
		if !strings.Contains(hosting, want) {
			t.Errorf("AC9: docs/HOSTING.md lacks %s", want)
		}
	}
}

func TestReleaseAC5TheSiteIsStampedWithTheReleaseVersionAndNeedsNoSiteTag(t *testing.T) {
	root := repoRoot(t)
	script := readRepo(t, root, "scripts", "build-satelle-site.sh")
	for _, want := range []string{
		"version=${VERSION:-$(go run ./cmd/dist -version)}",
		"commit=${COMMIT:-",
		`-ldflags "-X main.Version=$version -X main.Commit=$commit"`,
		"./cmd/satelle-site",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("AC5: scripts/build-satelle-site.sh lacks %q", want)
		}
	}
	server := readRepo(t, root, "scripts", "build-satelle-server.sh")
	if !strings.Contains(server, "version=${VERSION:-$(go run ./cmd/dist -version)}") {
		t.Error("AC5: the server is no longer stamped with the release version, so the site's stamp does not match it")
	}
	if regexp.MustCompile(`(?m)^satelle-site\.version:`).MatchString(readRepo(t, root, ".version")) {
		t.Error("AC5: .version still holds a satelle-site.version line, a version of the site apart from the release's")
	}
	makefile := readRepo(t, root, "Makefile")
	build := makefile[strings.Index(makefile, "\nbuild-site:"):]
	build = build[:strings.Index(build[1:], "\n\n")+1]
	if !strings.Contains(build, `-X main.Version=$(VERSION)`) || !strings.Contains(build, "./cmd/satelle-site") || strings.Contains(makefile, `satelle-site\.version`) {
		t.Errorf("AC5: make build-site is not stamped with the release version:%s", build)
	}
	for _, rel := range []string{"scripts/release/build.sh", "scripts/release/publish.sh", "scripts/release/deploy.sh", "scripts/release/verify.sh", "scripts/release/lib.sh", "satelle-site.Dockerfile", "scripts/build-satelle-site.sh", "Makefile", "docs/HOSTING.md", "docs/RUN.md", "cmd/dist/main.go", "cmd/dist/release.go"} {
		if strings.Contains(readRepo(t, root, strings.Split(rel, "/")...), "satelle-site/v") {
			t.Errorf("AC5: %s still names a satelle-site/v tag", rel)
		}
	}
}

func readRepo(t *testing.T, root string, parts ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{root}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
