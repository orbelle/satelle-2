package integration

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/tui"
)

func TestTUIReadsStatusFrame(t *testing.T) {
	c := newCLI(t)
	root := testutil.TempDir(t)
	git(t, root, "init", "-q", "-b", "main")
	c.expect(0, root, "init")
	project := filepath.Join(root, ".satelle")
	dir := filepath.Join(project, "runtime")
	f, err := factory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f.Origin.Session = "fixture-session"
	if _, err := f.Observe(factory.OpSessionSeen, f.Origin.Session, nil, true); err != nil {
		t.Fatal(err)
	}
	blank := c.expect(0, root, "tui", "--once")
	if !strings.Contains(blank, "no workflows") || !strings.Contains(blank, "fixture-session") {
		t.Fatal(blank)
	}
	id := strings.TrimSpace(c.run(root, true, "+++\ntitle='First'\n+++\n", "story", "new", "-"))
	c.run(root, true, "+++\ntitle='Landed'\norigin='bootstrap'\nstate='done'\nrevision='abc1234'\n+++\n", "story", "new", "-")
	c.expect(0, root, "principal", "add", "other", "--kind", "agent", "--roles", "intake")
	other := strings.TrimSpace(c.run(root, true, "+++\ntitle='Second'\n+++\n", "-actor", "other", "story", "new", "-"))
	writeFile(t, filepath.Join(project, "satelle.toml"), "name='applied'\n[members.self]\n")
	writeFile(t, filepath.Join(project, "workflows", "demo.toml"), `name="demo"
kind="story"
prefix="sto"
version=1
start="queue"
[stations]
queue={next="done"}
done={terminal=true}
`)
	rev := commit(t, root, "workflow")
	c.expect(0, root, "policy", "apply", rev)
	writeFile(t, filepath.Join(project, "satelle.toml"), "not valid TOML")
	state := func() []byte {
		b, err := os.ReadFile(filepath.Join(dir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := state()
	read := func(args ...string) frame.Frame {
		t.Helper()
		var f frame.Frame
		if err := json.Unmarshal([]byte(c.run(root, true, "", args...)), &f); err != nil {
			t.Fatal(err)
		}
		f.At = ""
		return f
	}
	want := read("status", "--json")
	if got := read("tui", "--json", "--once"); !reflect.DeepEqual(got, want) {
		t.Fatalf("status: %+v\ntui: %+v", want, got)
	}
	plain := c.run(project, true, "", "tui", "--once", "--all")
	if strings.ContainsAny(plain, "\x1b\r") || !strings.Contains(plain, "applied  policy "+rev[:6]) ||
		!strings.Contains(plain, "1 done") || strings.Contains(plain, "Landed") || !strings.Contains(plain, "1/2 queue") ||
		!strings.Contains(plain, id) || !strings.Contains(plain, other) || plain != strings.Join(tui.Render(want, tui.View{}, 80, 0), "\n")+"\n" {
		t.Fatal(plain)
	}
	if statusPlain := c.run(project, true, "", "status"); statusPlain != plain {
		t.Fatalf("plain status differs from tui --once:\nstatus:\n%s\ntui:\n%s", statusPlain, plain)
	}
	var raw factory.State
	if err := json.Unmarshal([]byte(c.run(project, true, "", "status", "--raw")), &raw); err != nil || raw.Policy == nil || raw.Policy.Revision != rev {
		t.Fatalf("status --raw: %v %+v", err, raw.Policy)
	}
	if mine := c.expect(0, root, "tui", "--mine", "--once"); !strings.Contains(mine, id) || strings.Contains(mine, other) {
		t.Fatal(mine)
	}
	server := httptest.NewServer(pool.NewHandler(f, pool.WithCredentials(map[string]string{"other": "fixture"})))
	defer server.Close()
	token := filepath.Join(testutil.TempDir(t), "token")
	writeFile(t, token, "fixture\n")
	remote := []string{"tui", "--once", "--json", "--hub", server.URL, "--actor", "other", "--token-file", token}
	if got := read(remote...); !reflect.DeepEqual(got, want) {
		t.Fatalf("remote: %+v", got)
	}
	if got := read(append(remote, "--mine")...); got.View != "mine" || len(got.Stories) != 1 || got.Stories[0].ID != other {
		t.Fatalf("remote mine: %+v", got)
	}
	c.expect(1, root, "tui", "--once", "extra")
	c.expect(1, root, "tui", "--mine", "--all")
	c.expect(1, root, "tui")
	if !bytes.Equal(before, state()) {
		t.Fatal("monitor changed the ledger")
	}
}
