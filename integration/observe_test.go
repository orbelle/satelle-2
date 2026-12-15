package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/observe"
)

func TestObserveFieldsAtIntakeAndClassify(t *testing.T) {
	c := newCLI(t)
	repo := testutil.TempDir(t)
	cache := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, cache)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	early := strings.TrimSpace(c.run(repo, true, "+++\ntitle='early'\n+++\n## Intent\nOK\n", "story", "new", "-"))
	writeFile(t, filepath.Join(repo, ".satelle", "workflows", "shape.toml"), `name="shape"
kind="story"
prefix="sto"
version=1
start="inspect"
[stations]
inspect={gates=["format"],next="finish"}
finish={terminal=true}
`)
	writeFile(t, filepath.Join(repo, ".satelle", "gates.toml"), `[gates]
format={kind="check",builtin="fields",fields=[{field="intent",op="matches",value="^OK$"}]}
`)
	rev := commit(t, repo, "shape")
	c.expect(0, repo, "policy", "apply", rev)
	valid := strings.TrimSpace(c.run(repo, true, "+++\ntitle='valid'\n+++\n## Intent\nOK\n", "story", "new", "-"))
	// The suite slot is occupied by another factory. Bound this invocation so
	// a regression can't hang the test waiting on its own lock.
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(cacheDir, "satelle", "gate.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := hostfs.Lock(lock); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, "story", "new", "-")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("+++\ntitle='no intent'\n+++\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("intake under suite contention: %v (%v)", err, ctx.Err())
	}
	id := strings.TrimSpace(string(out))
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if len(fr.Stories) != 3 || fr.Stories[0].ID != early || fr.Stories[0].State != "queued" || fr.Stories[0].Station != "inspect" ||
		fr.Stories[1].ID != valid || fr.Stories[1].State != "done" || fr.Stories[1].WouldRefuse != 0 ||
		fr.Stories[2].ID != id || fr.Stories[2].State != "done" || fr.Stories[2].WouldRefuse != 1 {
		t.Fatalf("%+v", fr)
	}
	var groups []observe.Group
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--observe", "--json")), &groups); err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Gate != "format" || len(groups[0].Runs) != 2 || len(groups[0].Refusals) != 1 {
		t.Fatal(groups)
	}
	r := groups[0].Refusals[0]
	if r.Action != "hold" || r.Class != "unclassified" || r.Subject != id {
		t.Fatal(r)
	}
	event := strconv.FormatUint(r.Event, 10)
	c.expect(2, repo, "classify", "1", "tp")
	c.expect(1, repo, "classify", event, "other")
	c.expect(0, repo, "principal", "add", "dev", "--kind", "agent", "--roles", "developer")
	c.expect(2, repo, "-actor", "dev", "classify", event, "tp")
	c.expect(0, repo, "principal", "add", "screen", "--kind", "agent", "--roles", "screener")
	c.expect(0, repo, "-actor", "screen", "classify", event, "tp")
	if got := c.expect(0, repo, "status", "--observe"); !strings.Contains(got, "would_refuse "+event+" "+id+" tp hold") {
		t.Fatal(got)
	}
	c.expect(0, repo, "classify", event, "fp")
	if got := c.expect(0, repo, "status", id, "--observe"); !strings.Contains(got, " fp hold") || strings.Contains(got, valid) {
		t.Fatal(got)
	}
}
