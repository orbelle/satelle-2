package satelle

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

func TestSatelleDevImageContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, retired := range []string{"satelle-dev.Dockerfile", filepath.Join("cmd", "satelle-dev"), filepath.Join(".github", "workflows", "image.yml")} {
		if _, err := os.Stat(filepath.Join(root, retired)); !os.IsNotExist(err) {
			t.Errorf("AC3: %s must be gone (stat: %v)", retired, err)
		}
	}
	if strings.Contains(mustRead(t, filepath.Join(root, ".version")), "satelle-dev") {
		t.Error("AC3: .version still names satelle-dev")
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

func TestAC5TheHostingPageNamesARetiredImageOnlyAsRetired(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	docs := []string{filepath.Join("docs", "HOSTING.md")}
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
