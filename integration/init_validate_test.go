package integration

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/pelletier/go-toml/v2"
)

func TestInitValidatesOnItsBinaryAC1(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := blankInstall(t, c)
	if out := c.expect(0, repo, "validate"); strings.Contains(out, "error:") {
		t.Fatalf("satelle validate reports an error on a new install:\n%s", out)
	}
}

func TestNoWorkflowInTheBinaryOrANewInstall(t *testing.T) {
	t.Parallel()
	repo := blankInstall(t, newCLI(t))
	installed := 0
	if err := filepath.WalkDir(filepath.Join(repo, ".satelle"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		installed++
		data, err := os.ReadFile(path)
		if holdsProcess(path, data) {
			t.Errorf("satelle init wrote %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if installed == 0 {
		t.Fatal("satelle init wrote no file")
	}
	embedded, sources := binaryFiles(t, "EmbedFiles"), binaryFiles(t, "GoFiles")
	for _, path := range embedded {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if holdsProcess(path, data) {
			t.Errorf("the binary embeds %s", path)
		}
	}
	for _, path := range sources {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if text, err := strconv.Unquote(lit.Value); err != nil || holdsProcessText(text) {
					t.Errorf("%s holds the text of a workflow, gate or skill: %.80q", path, text)
				}
			}
			return true
		})
	}
}

func TestProcessTextInAStringIsFound(t *testing.T) {
	t.Parallel()
	skill, err := os.ReadFile(filepath.Join("testdata", "policies", "delivery", "skills", "code-review.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"You are the approver of this station, not a second code reviewer.\nApprove only if each is intended.\n",
		"approve = { kind = \"approval\", role = \"reviewer\" }\n",
		string(skill), runnableDeliveryTOML,
		`{"Start": "intake", "Stations": {"intake": {"Action": "intake"}}}`,
	} {
		if !holdsProcessText(text) {
			t.Errorf("not found: %q", text)
		}
	}
}

func binaryFiles(t *testing.T, field string) []string {
	t.Helper()
	list := exec.Command("go", "list", "-deps", "-f", `{{$d := .Dir}}{{if .Module}}{{if .Module.Main}}{{range .`+field+`}}{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}{{end}}`, "./cmd/...")
	list.Dir = repoRoot(t)
	out, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	files := strings.Fields(string(out))
	if len(files) == 0 {
		t.Fatalf("go list names no %s", field)
	}
	return files
}

func blankInstall(t *testing.T, c *cli) string {
	t.Helper()
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	return repo
}

func holdsProcess(path string, data []byte) bool {
	dir := filepath.Base(filepath.Dir(path))
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	switch {
	case slices.Contains([]string{"workflows", "gates", "skills", "packs"}, dir), name == "SKILL", name == "gates" && filepath.Ext(path) == ".toml":
		return true
	case strings.Contains(filepath.ToSlash(path), "/help/topics/"):
		return false
	}
	return holdsProcessText(string(data))
}

var skillText = regexp.MustCompile(`(?i)you are (the|an?) \w*(approver|reviewer|judge)|approve only (if|when)|^\+\+\+\n(rubric|principles|levels) = `)

func holdsProcessText(text string) bool {
	if skillText.MatchString(text) {
		return true
	}
	var doc map[string]any
	if json.Unmarshal([]byte(text), &doc) != nil && toml.Unmarshal([]byte(text), &doc) != nil {
		return false
	}
	for key, value := range doc {
		if slices.Contains([]string{"stations", "gates", "workflows"}, strings.ToLower(key)) {
			return true
		}
		if gate, ok := value.(map[string]any); ok && gate["kind"] != nil {
			return true
		}
	}
	return false
}
