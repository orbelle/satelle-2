package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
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
	t.Parallel()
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
	c.expect(0, root, "principal", "add", "other", "--kind", "agent", "--roles", "intake,operator")
	other := strings.TrimSpace(c.run(root, true, "+++\ntitle='Second'\n+++\n", "-actor", "other", "story", "new", "-"))
	c.confirm(root, id)
	c.confirm(root, other)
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
	state := func() []byte { return ledgerBytes(t, dir) }
	before := state()
	read := func(args ...string) frame.Frame {
		t.Helper()
		var f frame.Frame
		if err := json.Unmarshal([]byte(c.run(root, true, "", args...)), &f); err != nil {
			t.Fatal(err)
		}
		f.At = ""
		if f.Phases != nil {
			f.Phases.From, f.Phases.To = "", ""
		}
		return f
	}
	want := read("status", "--json")
	if want.Counts.Queued != 2 || want.Counts.Done != 1 { // AC3
		t.Fatalf("status --json counts: %+v", want.Counts)
	}
	if got := read("tui", "--json", "--once"); !reflect.DeepEqual(got, want) {
		t.Fatalf("status: %+v\ntui: %+v", want, got)
	}
	board := c.run(project, true, "", "tui", "--once", "--all")
	if strings.ContainsAny(board, "\x1b\r") || !strings.Contains(board, " applied ") || !strings.Contains(board, "policy  "+rev[:6]+" observe") ||
		!strings.Contains(board, "0 running  0 held  0 approvals  0 parked  2 queued  1 done") || // AC3
		!strings.Contains(board, "Next (2 of 2 queued)") || strings.Contains(board, "Landed") || !strings.Contains(strings.Join(strings.Fields(board), " "), "1/2 queue queued") ||
		!strings.Contains(board, id) || !strings.Contains(board, other) || !strings.Contains(board, "In progress (0)") {
		t.Fatal(board)
	}
	if statusPlain := c.run(project, true, "", "status"); statusPlain != strings.Join(tui.Render(want, tui.View{}, 80, 0), "\n")+"\n" {
		t.Fatalf("plain status is not the plain frame:\n%s", statusPlain)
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
	// sto_10b5dbf6 AC6: the local frame carries the applied policy's
	// effective reload; a frame read from a hub has no control checkout to
	// read it from, as it has no driver build.
	if want.Reload != "binary, policy (default)" {
		t.Fatalf("status --json reload %q", want.Reload)
	}
	want.Reload = ""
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

// AC1, AC3, AC4: satelle status and tui --once list the next five queued
// stories with +N more, count parked stories instead of listing them, and
// status --json carries each parked story's reason.
func TestStatusCapsQueueAndCountsParked(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	root := testutil.TempDir(t)
	git(t, root, "init", "-q", "-b", "main")
	c.expect(0, root, "init")
	project := filepath.Join(root, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name='press'\n[members.self]\n")
	writeFile(t, filepath.Join(project, "workflows", "demo.toml"), `name="demo"
kind="story"
prefix="sto"
version=1
start="queue"
[stations]
queue={next="done"}
done={terminal=true}
`)
	c.expect(0, root, "policy", "apply", commit(t, root, "workflow"))
	var ids []string
	for i := range 9 {
		ids = append(ids, c.confirm(root, c.run(root, true, fmt.Sprintf("+++\ntitle='Story %d'\n+++\n", i), "story", "new", "-")))
	}
	c.expect(0, root, "park", ids[0], "--why", "waiting on the vendor API")
	c.expect(0, root, "park", ids[1])
	plain := c.run(root, true, "", "status")
	board := c.run(root, true, "", "tui", "--once")
	for _, want := range []string{"0 running  0 held  0 approvals  2 parked  7 queued  0 done", "Next (5 of 7 queued)", "+2 more queued", ids[2], ids[6]} {
		if !strings.Contains(plain, want) {
			t.Fatalf("status lacks %q:\n%s", want, plain)
		}
		if !strings.Contains(board, want) {
			t.Fatalf("tui --once lacks %q:\n%s", want, board)
		}
	}
	for _, hidden := range []string{ids[0], ids[1], ids[7], ids[8]} {
		if strings.Contains(plain, hidden) {
			t.Fatalf("status lists %s:\n%s", hidden, plain)
		}
	}
	for _, hidden := range []string{ids[7], ids[8]} {
		if strings.Contains(board, hidden) {
			t.Fatalf("tui --once lists %s in its queue:\n%s", hidden, board)
		}
	}
	for _, parked := range []string{"Held (0) and parked (2)", "Parked (2)", ids[0] + " queue Story 0", ids[1] + " queue Story 1", "why: waiting on the vendor API"} {
		if !strings.Contains(board, parked) {
			t.Fatalf("tui --once lacks the parked %q:\n%s", parked, board)
		}
	}
	var f frame.Frame
	if err := json.Unmarshal([]byte(c.run(root, true, "", "status", "--json")), &f); err != nil {
		t.Fatal(err)
	}
	if h := f.Stories[0].Hold; f.Stories[0].ID != ids[0] || h == nil || !h.Parked || h.Reason != "waiting on the vendor API" {
		t.Fatalf("parked hold: %+v", f.Stories[0])
	}
	if f.Counts.Parked != 2 || f.Counts.Queued != 7 || f.Counts.Held != 0 {
		t.Fatalf("counts: %+v", f.Counts)
	}
}
