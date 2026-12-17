package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/migrate"
	"github.com/orbelle/satelle/v2/policy"
)

func emptyRepo(t *testing.T, root, name string) string {
	t.Helper()
	repo := filepath.Join(root, name)
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	return repo
}

func expectClean(t *testing.T, c *cli, repo, what string, args ...string) {
	t.Helper()
	out := c.expect(0, repo, args...)
	if strings.Contains(out, "error:") {
		t.Fatalf("%s: satelle %v reports an error:\n%s", what, args, out)
	}
}

func v1Checkout(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	files[".satelle/satelle.toml"] = "[workflows]\ndefault = \"delivery\"\n"
	for rel, body := range files {
		writeFile(t, filepath.Join(dir, rel), body)
	}
	commit(t, dir, "Satelle 1.x")
}

func TestEveryPackAndEveryWrittenCombinationValidatesOnItsBinaryAC1(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	root := testutil.TempDir(t)

	packs, err := fs.ReadDir(policy.Packs, "packs")
	if err != nil || len(packs) == 0 {
		t.Fatalf("embedded packs: %v", err)
	}
	for _, p := range packs {
		repo := emptyRepo(t, root, "pack-"+p.Name())
		copyPack(t, p.Name(), filepath.Join(repo, ".satelle"))
		expectClean(t, c, repo, "pack "+p.Name(), "validate")
	}

	blank := emptyRepo(t, root, "init")
	c.expect(0, blank, "init")
	expectClean(t, c, blank, "init", "validate")

	goMod := map[string]string{"go.mod": "module example.com/app\n\ngo 1.25\n"}
	cargo := map[string]string{"Cargo.toml": "[package]\nname = \"tool\"\n"}
	clone := func(files map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range files {
			out[k] = v
		}
		return out
	}
	for _, combo := range []struct {
		name    string
		self    map[string]string
		members map[string]map[string]string
	}{
		{"single go repository", goMod, nil},
		{"single repository without vet", cargo, nil},
		{"factory of one go member", map[string]string{}, map[string]map[string]string{"app": goMod}},
		{"factory of a go and a cargo member", map[string]string{}, map[string]map[string]string{"app": goMod, "tool": cargo}},
	} {
		t.Run(combo.name, func(t *testing.T) {
			dir := filepath.Join(root, strings.ReplaceAll(combo.name, " ", "-"))
			self := clone(combo.self)
			if len(combo.members) > 0 {
				var repos, local strings.Builder
				repos.WriteString("[repos]\n")
				local.WriteString("[repos]\n")
				for name, files := range combo.members {
					checkout := filepath.Join(dir, name)
					v1Checkout(t, checkout, clone(files))
					repos.WriteString("[repos." + name + "]\norigin = \"https://example.com/" + name + ".git\"\nbase = \"main\"\n")
					local.WriteString("[repos." + name + "]\npath = \"" + checkout + "\"\n")
				}
				self[".satelle/repos.toml"] = repos.String()
				self[".satelle/repos.local.toml"] = local.String()
			}
			control := filepath.Join(dir, "control")
			v1Checkout(t, control, self)
			plan, err := migrate.Repo{Root: control}.Plan()
			if err != nil {
				t.Fatal(err)
			}
			repo := emptyRepo(t, dir, "written")
			for _, w := range plan.Write {
				body := string(w.Body)
				if w.Path == ".satelle/satelle.toml" {
					body = withSuggestedTests(t, plan, body)
				}
				writeFile(t, filepath.Join(repo, w.Path), body)
			}
			expectClean(t, c, repo, combo.name, "validate")
			commit(t, repo, "the substrate migrate repo writes")
			validate := strings.Fields(plan.Members[0].Commands["validate"])
			if len(validate) < 2 || validate[0] != "satelle" {
				t.Fatalf("the validate command is not a satelle command: %q", validate)
			}
			expectClean(t, c, repo, combo.name+" (its own validate command)", validate[1:]...)
		})
	}
}

func withSuggestedTests(t *testing.T, plan *migrate.RepoPlan, settings string) string {
	t.Helper()
	for _, m := range plan.Members {
		if _, declared := m.Commands["test"]; declared || m.Workflow != "delivery" {
			continue
		}
		suggested, ok := m.Suggest["test"]
		if !ok {
			t.Fatalf("member %s has no test command and the plan suggests none", m.Name)
		}
		header := "[members." + m.Name + ".commands]\n"
		if !strings.Contains(settings, header) {
			t.Fatalf("satelle.toml has no %q table:\n%s", header, settings)
		}
		settings = strings.Replace(settings, header, header+"test = \""+suggested+"\"\n", 1)
	}
	return settings
}
