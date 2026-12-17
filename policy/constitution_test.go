package policy

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

const twoMembers = "name = 'press'\n[members.self]\norigin = 'control'\n[members.satelle-2]\norigin = 'member'\n"

const oneWorkflow = `name="box"
kind="story"
prefix="sto"
version=1
start="run"
[stations]
run={terminal=true}`

// policyRepo writes files under .satelle/ of a new Git repository and
// commits them; it returns the repository and the commit.
func policyRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	repo := t.TempDir()
	for name, text := range files {
		path := filepath.Join(repo, ".satelle", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, repo, "init", "-q", "-b", "main")
	return repo, commitAll(t, repo)
}

func commitAll(t *testing.T, repo string) string {
	t.Helper()
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "policy")
	return runGit(t, repo, "rev-parse", "HEAD")
}

func runGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// diagnosticFor returns the diagnostic err carries, or fails the test.
func diagnosticFor(t *testing.T, err error) kernel.Diagnostic {
	t.Helper()
	var d kernel.Diagnostic
	if !errors.As(err, &d) {
		t.Fatalf("want a diagnostic, got %v", err)
	}
	if d.File == "" || d.Consequence == "" || d.Suggestion == "" {
		t.Fatalf("diagnostic without file, consequence or repair: %+v", d)
	}
	return d
}

// AC1, AC2: the constitution files are read at the revision with git show;
// a later working-tree edit is not the applied text.
func TestConstitutionsAreReadAtTheRevision(t *testing.T) {
	repo, rev := policyRepo(t, map[string]string{
		"satelle.toml":                      twoMembers,
		"constitution.md":                   "# Factory\n\nThe factory's rules.\n",
		"members/satelle-2/constitution.md": "# satelle-2\n\nThe kernel, not the process.\n",
		"members/satelle-2/notes.md":        "not a constitution",
		"workflows/box.toml":                oneWorkflow,
	})
	if err := os.WriteFile(filepath.Join(repo, ".satelle", "constitution.md"), []byte("# Edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Load(repo, rev)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Constitutions) != 2 {
		t.Fatalf("constitutions: %+v", p.Constitutions)
	}
	cs := p.Composed("satelle-2")
	if len(cs) != 2 || cs[0].File != ".satelle/constitution.md" || cs[0].Text != "# Factory\n\nThe factory's rules." ||
		cs[1].File != ".satelle/members/satelle-2/constitution.md" || cs[1].Member != "satelle-2" || cs[1].Title != "satelle-2" {
		t.Fatalf("composed: %+v", cs)
	}
	if cs := p.Composed(""); len(cs) != 1 || cs[0].Member != "" {
		t.Fatalf("factory only: %+v", cs)
	}
	// The working tree has the edit; the revision does not.
	disk, err := Load(repo, "")
	if err != nil || disk.Constitutions["constitution.md"].Title != "Edited" {
		t.Fatalf("working tree: %+v, %v", disk, err)
	}
}

// AC3: an undeclared member's constitution, one for self, and one above
// 8 KB are validate errors naming file, consequence and repair.
func TestConstitutionErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		file, text, want string
	}{
		"undeclared": {"members/other/constitution.md", "# Other\n", `member "other" is not declared`},
		"self":       {"members/self/constitution.md", "# Self\n", "member self is the control repository"},
		"oversized":  {"constitution.md", "# Big\n" + strings.Repeat("x", kernel.MaxConstitution), "above the 8192 byte limit"},
	} {
		t.Run(name, func(t *testing.T) {
			repo, rev := policyRepo(t, map[string]string{"satelle.toml": twoMembers, tc.file: tc.text})
			for _, at := range []string{"", rev} {
				_, ds, err := Validate(repo, at, nil)
				if err == nil {
					t.Fatalf("rev %q: no error", at)
				}
				var found bool
				for _, d := range ds.Errors() {
					if strings.Contains(d.Message, tc.want) {
						found = true
						if d.File != ".satelle/"+tc.file || d.Consequence == "" || d.Suggestion == "" {
							t.Fatalf("diagnostic: %+v", d)
						}
					}
				}
				if !found {
					t.Fatalf("rev %q: want %q in %v", at, tc.want, ds)
				}
			}
		})
	}
}

// AC3: a constitution that is a symlink or a directory is refused, in the
// working tree and at a revision.
func TestConstitutionMustBeARegularFile(t *testing.T) {
	for name, create := range map[string]func(t *testing.T, path string){
		"symlink": func(t *testing.T, path string) {
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), "elsewhere.md"), []byte("# Elsewhere\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere.md", path); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, path string) {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "x.md"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		for _, file := range []string{"constitution.md", "members/satelle-2/constitution.md"} {
			t.Run(name+" "+file, func(t *testing.T) {
				repo, _ := policyRepo(t, map[string]string{"satelle.toml": twoMembers})
				path := filepath.Join(repo, ".satelle", filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				create(t, path)
				rev := commitAll(t, repo)
				for _, at := range []string{"", rev} {
					_, _, err := Validate(repo, at, nil)
					d := diagnosticFor(t, err)
					if d.File != ".satelle/"+file || !strings.Contains(d.Message, "not a regular file") {
						t.Fatalf("rev %q: %+v", at, d)
					}
				}
			})
		}
	}
}

// AC4: a policy with workflows and no factory constitution advises
// no-constitution; one above 4 KB advises long-constitution; both carry a
// key satelle advisory accept takes, and accepting it hides it.
func TestConstitutionAdvisories(t *testing.T) {
	repo, rev := policyRepo(t, map[string]string{"satelle.toml": twoMembers, "workflows/box.toml": oneWorkflow})
	_, ds, err := Validate(repo, rev, nil)
	if err != nil {
		t.Fatal(err)
	}
	key := "no-constitution@.satelle/constitution.md:file"
	if !hasWarning(ds, key) {
		t.Fatalf("want %s in %v", key, ds)
	}
	if rest, n := ds.Unaccepted(func(k string) bool { return k == key }); n != 1 || hasWarning(rest, key) {
		t.Fatalf("accepting %s: %v, %d", key, rest, n)
	}
	// No workflows yet: a blank install is not advised.
	blank, _ := policyRepo(t, map[string]string{"satelle.toml": twoMembers})
	if _, ds, err := Validate(blank, "", nil); err != nil || hasWarning(ds, key) {
		t.Fatalf("blank: %v, %v", ds, err)
	}
	long, _ := policyRepo(t, map[string]string{
		"satelle.toml":                      twoMembers,
		"workflows/box.toml":                oneWorkflow,
		"constitution.md":                   "# Factory\n",
		"members/satelle-2/constitution.md": "# Long\n" + strings.Repeat("x", kernel.LongConstitution),
	})
	_, ds, err = Validate(long, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(ds, "long-constitution@.satelle/members/satelle-2/constitution.md:file") || hasWarning(ds, key) {
		t.Fatalf("long: %v", ds)
	}
}

func hasWarning(ds kernel.Diagnostics, key string) bool {
	for _, d := range ds.Warnings() {
		if d.Key() == key {
			return true
		}
	}
	return false
}

// AC5: TOML front matter gives title and summary; an unknown key is an
// error; a file without front matter takes its first heading as its title.
func TestConstitutionFrontMatter(t *testing.T) {
	c := ParseConstitution("constitution.md", []byte("+++\ntitle = \"Press\"\nsummary = \"Prints things.\"\n+++\n# Heading\n\nBody.\n"))
	if c.Invalid != "" || c.Title != "Press" || c.Summary != "Prints things." || c.Text != "# Heading\n\nBody." {
		t.Fatalf("front matter: %+v", c)
	}
	c = ParseConstitution("constitution.md", []byte("Intro.\n\n```\n# not a heading\n```\n## The press  ##\n"))
	if c.Invalid != "" || c.Title != "The press" || c.Summary != "" {
		t.Fatalf("no front matter: %+v", c)
	}
	for _, bad := range []string{"+++\ntitle = \"x\"\ndescription = \"y\"\n+++\n", "+++\ntitle = \n+++\n", "+++\ntitle = \"x\"\n"} {
		if c := ParseConstitution("constitution.md", []byte(bad)); c.Invalid == "" {
			t.Fatalf("%q accepted: %+v", bad, c)
		}
	}
	// The unknown key is a validate error naming the file.
	repo, _ := policyRepo(t, map[string]string{"satelle.toml": twoMembers, "constitution.md": "+++\ntitle = \"x\"\ntype = \"constitution\"\n+++\n"})
	_, ds, err := Validate(repo, "", nil)
	if err == nil || !strings.Contains(ds.Error(), ".satelle/constitution.md:front matter: front matter has unknown keys") {
		t.Fatalf("unknown key: %v", ds)
	}
	formatted := Format([]kernel.Constitution{{File: ".satelle/constitution.md", Title: "Press", Summary: "Prints things.", Text: "Body."}})
	if formatted != "## .satelle/constitution.md\n\nTitle: Press\nSummary: Prints things.\n\nBody.\n" {
		t.Fatalf("format: %q", formatted)
	}
}

// AC6: a single-repository factory has only the factory's constitution;
// self composes to it alone.
func TestSingleRepositoryConstitution(t *testing.T) {
	p, err := LoadFS(fstest.MapFS{
		"satelle.toml":    {Data: []byte("name = 'solo'\n[members.self]\norigin = 'here'\n")},
		"constitution.md": {Data: []byte("# Solo\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{"", "self"} {
		if cs := p.Composed(member); len(cs) != 1 || cs[0].File != ".satelle/constitution.md" || cs[0].Title != "Solo" {
			t.Fatalf("member %q: %+v", member, cs)
		}
	}
	if kernel.ConstitutionPath("self") != "constitution.md" {
		t.Fatal("self is the control repository")
	}
}

// AC7: the revision's upload carries the constitution files with the TOML
// declarations, and the uploaded files load and diagnose as the revision does.
func TestUploadCarriesConstitutions(t *testing.T) {
	repo, rev := policyRepo(t, map[string]string{
		"satelle.toml":                      twoMembers,
		"workflows/box.toml":                oneWorkflow,
		"constitution.md":                   "# Factory\n",
		"members/satelle-2/constitution.md": "# Member\n",
		"members/other/constitution.md":     "# Undeclared\n",
		"skills/x.md":                       "not uploaded",
	})
	files, sha, err := RevisionFiles(repo, rev)
	if err != nil || sha != rev {
		t.Fatal(err)
	}
	for _, name := range []string{"satelle.toml", "workflows/box.toml", "constitution.md", "members/satelle-2/constitution.md", "members/other/constitution.md"} {
		if _, ok := files[name]; !ok {
			t.Fatalf("upload lacks %s: %v", name, files)
		}
	}
	if _, ok := files["skills/x.md"]; ok {
		t.Fatal("upload carries a skill")
	}
	uploaded, err := LoadFiles(files, rev)
	if err != nil {
		t.Fatal(err)
	}
	local, err := Load(repo, rev)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := uploaded.Diagnose(nil).Error(), local.Diagnose(nil).Error(); got != want || !strings.Contains(got, `member "other" is not declared`) {
		t.Fatalf("uploaded %q, local %q", got, want)
	}
	// Names that are not policy files stay refused.
	for _, name := range []string{"members/x/notes.md", "members/constitution.md", "members/x/y/constitution.md"} {
		if _, err := LoadFiles(map[string][]byte{"satelle.toml": files["satelle.toml"], name: []byte("x")}, rev); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
}

// AC1, AC4: validate advises constitution-overlap with the file's own line
// numbers, counted past the front matter; front matter that repeats across
// files is not reported.
func TestConstitutionOverlapLinesAndFrontMatter(t *testing.T) {
	const summary = "The press prints every page the factory sells to its readers."
	const rule = "Every change lands through a reviewed pull request, never a direct push."
	repo, rev := policyRepo(t, map[string]string{
		"satelle.toml":                      twoMembers,
		"workflows/box.toml":                oneWorkflow,
		"constitution.md":                   "+++\ntitle = \"Press\"\nsummary = \"" + summary + "\"\n+++\n\n# Press\n\n- " + rule + "\n",
		"members/satelle-2/constitution.md": "+++\nsummary = \"" + summary + "\"\n+++\n# Satelle 2\n\nIt is the binary.\n\n- " + rule + "\n",
	})
	if c := ParseConstitution("constitution.md", []byte("+++\ntitle = \"x\"\n+++\n\n\nBody.\n")); c.Line != 6 {
		t.Fatalf("text line: %+v", c)
	}
	if c := ParseConstitution("constitution.md", []byte("Body.\n")); c.Line != 1 {
		t.Fatalf("text line without front matter: %+v", c)
	}
	_, ds, err := Validate(repo, rev, nil)
	if err != nil {
		t.Fatal(err)
	}
	var overlaps kernel.Diagnostics
	for _, d := range ds.Warnings() {
		if d.Code() == "constitution-overlap" {
			overlaps = append(overlaps, d)
		}
	}
	if len(overlaps) != 1 || overlaps[0].Key() != "constitution-overlap@.satelle/members/satelle-2/constitution.md:line 8" ||
		!strings.Contains(overlaps[0].Message, ".satelle/constitution.md line 8") || strings.Contains(overlaps[0].Message, "press prints") {
		t.Fatalf("overlaps: %v", overlaps)
	}
}
