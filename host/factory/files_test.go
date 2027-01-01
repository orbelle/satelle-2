package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestAListingAndASearchReachOnlyTheFoldersTheyAreGiven(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	hosttest.Must(t, err)
	work, beside, outside := filepath.Join(top, "the work"), filepath.Join(top, "the work of others"), filepath.Join(top, "outside")
	for path, text := range map[string]string{
		work + "/a.go":         "package a\nfunc TestAlpha() {}\n",
		work + "/in/b.go":      "func TestBeta() {}",
		work + "/in/long":      strings.Repeat("x", 1<<20) + "\nfunc TestLong() {}\n",
		work + "/in/binary":    "\x00\nfunc TestBinary() {}\n",
		work + "/.gitignore":   "*.go\n",
		work + "/.ripgreprc":   "--glob=!*.go\n",
		beside + "/secret.go":  "func TestSecret() {}\n",
		outside + "/secret.go": "func TestSecret() {}\n",
	} {
		hosttest.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		hosttest.Write(t, path, text)
	}
	hosttest.Must(t, os.Symlink(outside, work+"/way"))
	hosttest.Must(t, os.Symlink(outside+"/secret.go", work+"/linked.go"))
	hosttest.Must(t, os.Symlink("in", work+"/inner"))
	t.Setenv("RIPGREP_CONFIG_PATH", work+"/.ripgreprc")
	t.Chdir(work)
	find := func(asked ...string) (string, error) {
		var out strings.Builder
		err := factory.Files(&out, append([]string{top + "/gone", strings.ReplaceAll(work, " ", "%20"), "--"}, asked...))
		return out.String(), err
	}
	const expression = `^func Test\w+\(`
	for _, c := range []struct {
		asked []string
		want  string
	}{
		{[]string{"list", "."}, ".gitignore\n.ripgreprc\na.go\nin/\ninner\nlinked.go\nway\n"},
		{[]string{"list", work + "/in"}, "b.go\nbinary\nlong\n"},
		{[]string{"list", "inner"}, "b.go\nbinary\nlong\n"},
		{[]string{"search", expression, "."}, work + "/a.go:2:func TestAlpha() {}\n" + work + "/in/b.go:1:func TestBeta() {}\n" + work + "/in/long:2:func TestLong() {}\n"},
		{[]string{"search", "Beta", "in"}, work + "/in/b.go:1:func TestBeta() {}\n"},
		{[]string{"search", "Gamma", "."}, ""},
	} {
		if got, err := find(c.asked...); err != nil || got != c.want {
			t.Errorf("%q gives %v and\n%.300s", c.asked, err, got)
		}
	}
	for _, folder := range []string{outside, "..", "in/../../outside", beside, "way", work + "/way", "linked.go", "/"} {
		for _, asked := range [][]string{{"list", folder}, {"search", "Secret", folder}} {
			if got, err := find(asked...); err == nil || !strings.Contains(err.Error(), "is in no folder that this session may read") || got != "" {
				t.Errorf("%q is not refused: %v\n%s", asked, err, got)
			}
		}
	}
	if got, err := find("search", "(", "."); err == nil || got != "" {
		t.Errorf("an expression that is none gives %q", got)
	}
}
