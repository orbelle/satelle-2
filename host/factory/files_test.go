package factory_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestAListingASearchAndAReadReachOnlyTheFoldersTheyAreGiven(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	hosttest.Must(t, err)
	work, beside, outside := filepath.Join(top, "the = work"), filepath.Join(top, "the = work of others"), filepath.Join(top, "outside")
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
		t.Helper()
		var said [2]string
		var errs [2]error
		for i, end := range []string{"--", "do"} {
			var out strings.Builder
			errs[i] = factory.Files(&out, append(strings.Fields(factory.FindsWith("satelle", []string{top + "/gone", work}, end))[2:], asked...))
			said[i] = out.String()
		}
		if said[0] != said[1] || fmt.Sprint(errs[0]) != fmt.Sprint(errs[1]) {
			t.Errorf("%q gives %q, %v after -- and %q, %v after do", asked, said[0], errs[0], said[1], errs[1])
		}
		return said[0], errs[0]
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
		{[]string{"read", "a.go"}, "1:package a\n2:func TestAlpha() {}\n"},
		{[]string{"read", work + "/inner/b.go"}, "1:func TestBeta() {}\n"},
		{[]string{"read", "in/long", "2", "9"}, "2:func TestLong() {}\n"},
		{[]string{"read", "a.go", "1", "1"}, "1:package a\n"},
	} {
		if got, err := find(c.asked...); err != nil || got != c.want {
			t.Errorf("%q gives %v and\n%.300s", c.asked, err, got)
		}
	}
	for _, path := range []string{outside, "..", "in/../../outside", beside, "way", work + "/way", "linked.go", "/", outside + "/secret.go", "../outside/secret.go", "way/secret.go", beside + "/secret.go",
		outside + "/missing", "missing", "way/missing"} {
		for _, asked := range [][]string{{"list", path}, {"search", "Secret", path}, {"read", path}, {"read", path, "1", "9"}} {
			if got, err := find(asked...); err == nil || err.Error() != "there is no such file or folder in what this session may read" || got != "" {
				t.Errorf("%q is not refused, or it tells more: %v\n%s", asked, err, got)
			}
		}
	}
	for _, asked := range [][]string{{"search", "(name", "."}, {"list", "one-name", "another-name"}, {"read", "a.go", "name", "2"}, {"read", "in"}, {"name"}} {
		if got, err := find(asked...); err == nil || got != "" || strings.Contains(err.Error(), "name") {
			t.Errorf("%q gives %q, and the error repeats it or is missing: %v", asked, got, err)
		}
	}
}
