package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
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

func TestEveryPackAndInitValidatesOnItsBinaryAC1(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	root := testutil.TempDir(t)

	packs, err := fs.ReadDir(policy.Packs, "packs")
	if err != nil || len(packs) == 0 {
		t.Fatalf("embedded packs: %v", err)
	}
	for _, p := range packs {
		repo := emptyRepo(t, root, "pack-"+p.Name())
		files, err := policy.PackFiles(p.Name())
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			writeFile(t, filepath.Join(repo, ".satelle", name), string(data))
		}
		expectClean(t, c, repo, "pack "+p.Name(), "validate")
	}

	blank := emptyRepo(t, root, "init")
	c.expect(0, blank, "init")
	expectClean(t, c, blank, "init", "validate")
}
