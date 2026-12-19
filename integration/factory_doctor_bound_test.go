//go:build !race

package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFactorySetupMembers(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	f := newHostFixture(t)
	f.libOrigin = srv.URL + "/lib.git"
	f.hubHost()
	checkout := f.freshHost("nuc")
	host := filepath.Dir(checkout)
	app := filepath.Join(host, "app")
	f.git(f.root, "clone", "-q", filepath.Join(f.remotes, "app.git"), app)

	out := f.expect(2, checkout, "factory", "setup", "--no-clone")
	if !strings.Contains(out, "member app: done: mapped checkout "+app+", worktrees under "+app+"-wt (created)") ||
		!strings.Contains(out, "member lib: needs a person: no checkout at "+filepath.Join(host, "lib")+", and --no-clone: git clone "+f.libOrigin+" "+filepath.Join(host, "lib")) {
		t.Fatalf("setup --no-clone:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(host, "lib")); err == nil {
		t.Fatal("setup cloned with --no-clone")
	}
	if asked.Load() != 0 {
		t.Fatal("setup reached a member's origin with --no-clone")
	}

	start := time.Now()
	got, out := f.satelle(checkout, "factory", "setup")
	if got != 1 || !strings.Contains(out, "member lib: failed: the clone failed") || !strings.Contains(out, "command: git clone "+f.libOrigin+" "+filepath.Join(host, "lib")) ||
		!strings.Contains(out, "member app: already done: members.local.toml has checkout "+app) || !strings.Contains(out, "doctor: ") {
		t.Fatalf("setup with a failing origin: exit %d\n%s", got, out)
	}
	if asked.Load() == 0 || time.Since(start) > time.Minute {
		t.Fatalf("the clone did not ask the origin, or waited (%s)", time.Since(start))
	}

	writeFile(t, filepath.Join(host, "lib", "mine.txt"), "keep\n")
	asked.Store(0)
	out = f.expect(2, checkout, "factory", "setup")
	if !strings.Contains(out, "never clones into a non-empty directory") || asked.Load() != 0 {
		t.Fatalf("non-empty directory:\n%s", out)
	}
	local := filepath.Join(checkout, ".satelle", "members.local.toml")
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := string(data) + fmt.Sprintf("\n[members.lib]\ncheckout = %q\nworktrees = %q\n", filepath.Join(f.root, "elsewhere", "lib"), filepath.Join(f.root, "elsewhere", "lib-wt"))
	writeFile(t, local, elsewhere)
	out = f.expect(2, checkout, "factory", "setup")
	if !strings.Contains(out, "member lib: needs a person: members.local.toml points at "+filepath.Join(f.root, "elsewhere", "lib")+", which does not exist on this host") {
		t.Fatalf("entry elsewhere:\n%s", out)
	}
	if after, _ := os.ReadFile(local); string(after) != elsewhere {
		t.Fatalf("setup changed an entry that points elsewhere:\n%s", after)
	}
}
