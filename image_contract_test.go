package satelle

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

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

func TestNoImageWorkflow(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, ".github", "workflows", "image.yml")); !os.IsNotExist(err) {
		t.Errorf("AC1: .github/workflows/image.yml must be deleted (stat: %v)", err)
	}
	dir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		wf := string(raw)
		for _, banned := range []string{
			"HUB_FLY_APP", "hub-production", "satelle-dev", "ghcr.io", "packages:",
			"docker/login-action",
		} {
			if strings.Contains(wf, banned) && (banned != "packages:" || e.Name() != "worker.yml") {
				t.Errorf("AC4 (sto_87f192c7): .github/workflows/%s contains %q", e.Name(), banned)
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

func TestPlatformChecksWorkflowContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, gone := range []string{"platforms.yml", "regression.yml"} {
		if _, err := os.Stat(filepath.Join(root, ".github", "workflows", gone)); !os.IsNotExist(err) {
			t.Errorf("AC1 (sto_87f192c7): .github/workflows/%s is not removed; GitHub runs no tests (stat: %v)", gone, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, ".github", "workflows"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		wf := executableYAML(string(readBytes(t, filepath.Join(root, ".github", "workflows", e.Name()))))
		for _, banned := range []string{"pull_request", "schedule:", "go test", "go vet", "check-goals"} {
			if strings.Contains(wf, banned) {
				t.Errorf("AC1 (sto_87f192c7): .github/workflows/%s contains %q", e.Name(), banned)
			}
		}
	}
}

const workerImage = "ghcr.io/orbelle/satelle-2-worker"

var ghcrImageRef = regexp.MustCompile(`ghcr\.io/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+`)

func TestTheHostingPageHoldsNoCommandOfFlyAndNoImageThatIsGone(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "docs", "HOSTING.md"))
	if err != nil {
		t.Fatalf("read docs/HOSTING.md: %v", err)
	}
	doc := string(raw)
	flat := strings.Join(strings.Fields(doc), " ")

	for _, gone := range []string{"Automated image swap", "Sign-in mode image:", "Not yet aligned", "deploys nothing", "`images.json`", "latest.yml"} {
		if strings.Contains(flat, gone) {
			t.Errorf("AC5 (sto_87f192c7): docs/HOSTING.md still has the %q passage", gone)
		}
	}
	retiredOnly(t, "AC2: docs/HOSTING.md", doc, "ghcr.io/orbelle/satelle-hub")
	for _, ref := range ghcrImageRef.FindAllString(doc, -1) {
		if ref != "ghcr.io/orbelle/satelle-hub" && ref != workerImage {
			t.Errorf("AC4 (sto_87f192c7): docs/HOSTING.md names %s; only %s and the retired ghcr.io/orbelle/satelle-hub may appear", ref, workerImage)
		}
	}

	for _, banned := range []string{
		"fly apps ",
		"fly deploy",
		"fly secrets ",
		"flyctl secrets ",
		"fly volumes ",
		"fly machines ",
		"fly ips ",
		"--config fly.toml",
	} {
		if strings.Contains(doc, banned) {
			t.Errorf("docs/HOSTING.md must not contain Fly CLI command %q; satelle-2-infra owns every Fly operation", banned)
		}
	}

	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	for _, ref := range ghcrImageRef.FindAllString(string(readme), -1) {
		if ref != workerImage {
			t.Errorf("README.md names %s; this repository publishes only %s", ref, workerImage)
		}
	}
}

var serviceSetting = regexp.MustCompile(`\bSATELLE_(?:SERVER|HUB|SITE)_[A-Z]+(?:_[A-Z]+)*\b`)

func settingsWithout(doc string, known map[string]bool) (found []string) {
	for _, name := range serviceSetting.FindAllString(doc, -1) {
		if !known[name] {
			found = append(found, name)
		}
	}
	return found
}

func TestEverySettingOnTheHostingPageIsOneOfAService(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	known := map[string]bool{}
	for _, dir := range []string{"cmd/satelle-server", "cmd/satelle-hub"} {
		files, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(dir), "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s holds %d files: %v", dir, len(files), err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			for _, setting := range serviceSetting.FindAllString(mustRead(t, name), -1) {
				known[setting] = true
			}
		}
	}
	doc := mustRead(t, filepath.Join(root, "docs", "HOSTING.md"))
	const former = "SATELLE_SERVER_SITE_URL"
	if known[former] {
		t.Errorf("AC10: a service takes %s, which docs/HOSTING.md says is no longer read", former)
	}
	doc = strings.ReplaceAll(doc, "`"+former+"` is no longer read.", "")
	if len(serviceSetting.FindAllString(doc, -1)) == 0 {
		t.Error("docs/HOSTING.md names no setting")
	}
	for _, name := range settingsWithout(doc, known) {
		t.Errorf("docs/HOSTING.md names %s, which no service takes", name)
	}
	if got := settingsWithout("Set `SATELLE_SERVER_COLOUR` and `SATELLE_SERVER_BASE_URL`.", known); len(got) != 1 {
		t.Errorf("the check finds %q", got)
	}
}

func TestTheDocumentsNameTwoServicesAC10(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	hosting := mustRead(t, filepath.Join(root, "docs", "HOSTING.md"))
	allOf := func(pattern, text string) (found []string) {
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
			found = append(found, m[1])
		}
		slices.Sort(found)
		return found
	}

	release := mustRead(t, filepath.Join(root, "scripts", "release", "lib.sh"))
	kinds := allOf(`(?m)^KINDS='([^']*)'$`, release)
	if len(kinds) != 1 {
		t.Fatalf("AC10: the release names its services %d times", len(kinds))
	}
	services := strings.Fields(kinds[0])
	slices.Sort(services)
	if want := []string{"hub", "server"}; !slices.Equal(services, want) {
		t.Errorf("AC10: the release swaps the services %q, not %q", services, want)
	}
	images := append([]string{"worker"}, services...)
	slices.Sort(images)
	if got := allOf("(?m)^\\| `satelle-2-([a-z]+):<commit>` \\|", hosting); !slices.Equal(got, images) {
		t.Errorf("AC10: docs/HOSTING.md lists the images %q, and the release builds %q", got, images)
	}
	if got := allOf("(?m)^\\|[^|]*\\| `satelle-([a-z]+)\\.Dockerfile` \\|", hosting); !slices.Equal(got, images) {
		t.Errorf("AC10: docs/HOSTING.md lists the Dockerfiles of %q, not of %q", got, images)
	}
	files, err := filepath.Glob(filepath.Join(root, "*.Dockerfile"))
	if err != nil || len(files) != len(images) {
		t.Errorf("AC10: the repository holds the Dockerfiles %q (%v)", files, err)
	}

	_, public, _ := strings.Cut(hosting, "\n## The public pages\n")
	public, _, _ = strings.Cut(public, "\n## ")
	served := allOf(`(?m)^\t[a-z]+Path\s+= "(/[^"]+)"$`, mustRead(t, filepath.Join(root, "cloud", "web", "public.go")))
	if got := allOf("`(/[a-z./]+)`", public); len(served) == 0 || !slices.Equal(slices.Compact(got), served) {
		t.Errorf("AC10: docs/HOSTING.md names the public pages %q, and the server has %q", slices.Compact(got), served)
	}

	for _, name := range []string{"docs/HOSTING.md", "docs/PRINCIPLES.md", "docs/RUN.md", "README.md"} {
		text := strings.ToLower(strings.Join(strings.Fields(mustRead(t, filepath.Join(root, filepath.FromSlash(name)))), " "))
		for _, gone := range []string{"three services", "then web", "then the site", "web or server", "builds the four"} {
			if strings.Contains(text, gone) {
				t.Errorf("AC10: %s still says %q", name, gone)
			}
		}
	}
}
