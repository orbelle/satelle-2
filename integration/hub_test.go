package integration

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// Exercise the shipped listener and two separate CLI processes, Git checkouts,
// worktree roots, token files and replicas. No shared client-side lock.
func TestHubCLI(t *testing.T) {
	c := newCLI(t)
	repo, project, _, stories := worktreeRepo(t, c)
	dir := filepath.Join(project, "runtime")
	owner := snapshotOf(t, project).Events[0].Actor
	url, ca, stop := startHub(t, c, repo, dir, "")
	clone := func(name string) string {
		root := testutil.TempDir(t)
		path := filepath.Join(root, name)
		git(t, root, "clone", "-q", filepath.Join(filepath.Dir(repo), "origin.git"), path)
		token := strings.TrimSpace(c.expect(0, repo, "hub", "token", "add", owner))
		c.expect(1, path, "hub", "join", url, "--token", "bad", "--ca", ca)
		c.expect(0, path, "hub", "join", url, "--token", token, "--ca", ca)
		if status := git(t, path, "status", "--porcelain"); status != "" {
			t.Fatal("machine files not ignored:", status)
		}
		if info, err := os.Stat(filepath.Join(path, ".satelle", "runtime", "hub.token")); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
		c.expect(0, path, "member", "add", "self", "--checkout", path, "--worktrees", path+"-wt")
		return path
	}
	a, b := clone("a"), clone("b")
	if msg := c.expect(0, a, "policy", "apply", "main"); !strings.Contains(msg, "already applied") {
		t.Fatal(msg)
	}
	tokenPath := filepath.Join(a, ".satelle", "runtime", "hub.token")
	// Explicit direct reads have no joined settings.
	t.Setenv("SSL_CERT_FILE", ca)
	c.env = append(c.env, "SSL_CERT_FILE="+ca)
	c.expect(0, a, "--hub", url, "--token-file", tokenPath, "status", "--json")
	c.expect(0, a, "tui", "--hub", url, "--token-file", tokenPath, "--once", "--json")
	c.expect(1, a, "--hub", url, "--token-file", tokenPath, "-actor", "claude", "status", "--json")
	directHubForms(t, c, a, url, tokenPath, owner)
	if code, _, msg := c.exec(a, "+++\ntitle='spoof'\n+++\n", nil, "-actor", "claude", "story", "new", "-"); code != 2 || !strings.Contains(msg, "token") {
		t.Fatal(code, msg)
	}
	id := c.confirm(a, c.run(a, true, "+++\ntitle='A to B'\n+++\n## Intent\nShare the story", "story", "new", "-"))
	joinedStoryIDs(t, c, a, id)
	c.expect(0, b, "sync")
	if out := c.expect(0, b, "story", "list"); !strings.Contains(out, id) || !strings.Contains(out, "A to B") {
		t.Fatal(out)
	}
	start := make(chan struct{})
	exits := make(chan int, 2)
	for _, path := range []string{a, b} {
		go func() {
			<-start
			code, _, msg := c.exec(path, "", nil, "open", id, "--no-launch")
			if code != 0 && !strings.Contains(msg, "leased") {
				t.Errorf("claim: %d %s", code, msg)
			}
			exits <- code
		}()
	}
	close(start)
	if x, y := <-exits, <-exits; x+y != 2 || x == y {
		t.Fatalf("claim race: %d, %d", x, y)
	}
	for _, path := range []string{a, b} {
		c.expect(0, path, "sync")
		if !strings.Contains(c.expect(0, path, "status", "--json"), "running") {
			t.Fatal("missing lease")
		}
	}
	// Fence B and give A the next epoch, under the very same principal.
	item := stories[1]
	c.expect(0, b, "open", item, "--no-launch")
	wt := filepath.Join(b+"-wt", item)
	c.expect(0, wt, "sync")
	if out := c.expect(1, b, "status", item, "--json"); !strings.Contains(out, "requires --observe") {
		t.Fatal(out)
	}
	if out := c.expect(0, b, "help", "init"); !strings.Contains(out, "satelle init") {
		t.Fatal(out)
	}
	writeFile(t, filepath.Join(wt, "local"), "local")
	rev := commit(t, wt, "unpublished")
	f, err := factory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Release(owner, item, 1); err != nil {
		t.Fatal(err)
	}
	c.expect(0, a, "open", item, "--no-launch")
	if msg := c.expect(2, wt, "push"); !strings.Contains(msg, "stale") {
		t.Fatal(msg)
	}
	if got := git(t, wt, "ls-remote", "origin", "refs/heads/story/"+item); got != "" {
		t.Fatal("stale push landed", got)
	}
	// Pull the new epoch without running sync's orphan cleanup. Commit must
	// refuse from this cached state, leaving staged files and HEAD untouched.
	c.expect(0, b, "hub", "token", "ls")
	writeFile(t, filepath.Join(wt, "later"), "later")
	git(t, wt, "add", "later")
	if msg := c.expect(2, wt, "commit", "-m", "after fence"); !strings.Contains(msg, "stale") {
		t.Fatal(msg)
	}
	if strings.TrimSpace(git(t, wt, "rev-parse", "HEAD")) != rev {
		t.Fatal("stale commit changed HEAD")
	}
	c.expect(0, b, "sync")
	if got := strings.TrimSpace(git(t, wt, "rev-parse", "orphan/"+item+"-1")); got != rev {
		t.Fatal(got)
	}
	live := filepath.Join(a+"-wt", item)
	c.expect(0, live, "push")
	c.expect(0, live, "done")
	c.expect(0, b, "sync")
	writeFile(t, filepath.Join(a, ".satelle", "runtime", "replica", "replica.db"), "{}\n")
	if msg := c.expect(2, a, "sync"); !strings.Contains(msg, "quarantined") {
		t.Fatal(msg)
	}
	c.expect(0, a, "pull", "--reset")
	stop()
	if msg := c.expect(2, b, "sync"); !strings.Contains(msg, "unreachable") {
		t.Fatal(msg)
	}
	if code, _, msg := c.exec(b, "+++\ntitle='Offline'\n+++\n", nil, "story", "new", "-"); code == 0 || !strings.Contains(msg, "unreachable") {
		t.Fatal(code, msg)
	}
	for _, event := range []string{"SessionStart", "SessionEnd"} {
		c.run(b, true, fmt.Sprintf(`{"session_id":"offline","cwd":%q,"hook_event_name":%q}`, b, event), "hook", "claude", event)
	}
	if code, _, msg := c.exec(b, "", nil, "story", "list"); code != 0 || !strings.Contains(msg, "STALE replica (age") {
		t.Fatal(code, msg)
	}
	out := c.run(b, true, "", "status", "--json")
	var fr frame.Frame
	if err := json.Unmarshal([]byte(out), &fr); err != nil || fr.Hub.OK || fr.Hub.AgeMS <= 0 || !strings.Contains(out, id) {
		t.Fatal(out, err)
	}
	data, err := os.ReadFile(filepath.Join(b, ".satelle", "runtime", "outbox.jsonl"))
	if err != nil || !strings.Contains(string(data), "session.seen") || strings.Contains(string(data), "story.new") {
		t.Fatal(string(data), err)
	}
}

// joinedStoryIDs checks story new's id rules on a joined replica, where the
// hub answers over HTTP (sto_a87bea94): an id the ledger lacks or of
// another kind exits 1 with the minted message, nothing recorded; the id of
// a raised story exits 2 naming it.
func joinedStoryIDs(t *testing.T, c *cli, dir, raised string) {
	t.Helper()
	absent := "sto_b1a7c301"
	if raised == absent {
		absent = "sto_b1a7c302"
	}
	// The list without the replica's age notice, which differs per run.
	list := func() string {
		var rows []string
		for _, line := range strings.Split(c.expect(0, dir, "story", "list"), "\n") {
			if !strings.HasPrefix(line, "satelle:") {
				rows = append(rows, line)
			}
		}
		return strings.Join(rows, "\n")
	}
	before := list()
	for _, chosen := range []string{absent, "xyz_b1a7c301", "sto_B1A7C301"} {
		text := "+++\nid = \"" + chosen + "\"\ntitle = \"Chosen " + chosen + "\"\n+++\n## Intent\nchosen\n"
		path := writeTemp(t, text)
		out := c.expect(1, dir, "story", "new", path)
		if !strings.Contains(out, "ids are minted by Satelle") || !strings.Contains(out, "remove the id line") {
			t.Fatalf("AC2/AC4 joined %q: %s", chosen, out)
		}
		if mustRead(t, path) != text {
			t.Fatalf("AC2/AC4 joined %q: file edited", chosen)
		}
	}
	again := writeTemp(t, "+++\nid = \""+raised+"\"\ntitle = \"Another\"\n+++\n## Intent\nanother\n")
	if out := c.expect(2, dir, "story", "new", again); !strings.Contains(out, "already raised") || !strings.Contains(out, raised) {
		t.Fatalf("AC3 joined: %s", out)
	}
	c.expect(0, dir, "sync")
	if after := list(); after != before {
		t.Fatalf("AC2/AC3/AC4 joined: a refused story was recorded:\n%s\n%s", before, after)
	}
}

func startHub(t *testing.T, c *cli, repo, dir, secret string) (string, string, func()) {
	t.Helper()
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	cert := fixture.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	ca := writeTemp(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})))
	private := writeTemp(t, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	cmd := exec.CommandContext(ctx, c.bin, "hub", "serve", "--addr", "127.0.0.1:0", "--data", dir, "--tls-cert", ca, "--tls-key", private)
	cmd.Dir = repo
	cmd.Env = commandEnv(t, "SATELLE_SEED_TOKEN="+secret)
	stop := func() {
		cancel()
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stderr).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "hub listening on ") {
		t.Fatal(line, err)
	}
	return "https://" + strings.TrimSpace(strings.TrimPrefix(line, "hub listening on ")), ca, stop
}

// sameFrame compares two status outputs. A --json frame carries the
// wall-clock time it was built (Frame.At), so two runs are compared as
// frames with At and the queues' waits cleared; plain output carries no time and compares as text.
func sameFrame(t *testing.T, isJSON bool, a, b string) bool {
	t.Helper()
	if !isJSON {
		return a == b
	}
	var fa, fb frame.Frame
	if err := json.Unmarshal([]byte(a), &fa); err != nil {
		t.Fatalf("status --json: %v\n%s", err, a)
	}
	if err := json.Unmarshal([]byte(b), &fb); err != nil {
		t.Fatalf("status --json: %v\n%s", err, b)
	}
	fa.At, fb.At = "", ""
	for _, f := range []*frame.Frame{&fa, &fb} {
		if f.Phases != nil {
			f.Phases.From, f.Phases.To = "", ""
		}
		clearWaitClock(f)
	}
	return reflect.DeepEqual(fa, fb)
}

func clearWaitClock(f *frame.Frame) {
	for i := range f.Queues {
		q := &f.Queues[i]
		q.Longest, q.LongestSeconds, q.Median, q.MedianSeconds = "", 0, "", 0
	}
	if c := f.Constraint; c != nil {
		c.MedianWait, c.MedianWaitSeconds = "", 0
	}
}

// directHubForms checks status and tui --hub after the command, with a
// token file or a satelle login credential (sto_b1a7c303).
func directHubForms(t *testing.T, c *cli, dir, url, tokenPath, owner string) {
	t.Helper()
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	// No credential store, and one holding the owner's sign-in for this hub.
	none := []string{"XDG_CONFIG_HOME=" + testutil.TempDir(t)}
	config := testutil.TempDir(t)
	writeFile(t, filepath.Join(config, "satelle", "hubs.toml"), fmt.Sprintf(
		"[[hub]]\nresource = %q\nprincipal = %q\nkind = \"person\"\naccess_token = %q\n",
		strings.TrimRight(url, "/")+"/v1", owner, strings.TrimSpace(string(token))))
	signedIn := []string{"XDG_CONFIG_HOME=" + config}
	run := func(env []string, code int, args ...string) (string, string) {
		t.Helper()
		got, out, errOut := c.exec(dir, "", env, args...)
		if got != code {
			t.Fatalf("satelle %v: exit %d, want %d\n%s%s", args, got, code, out, errOut)
		}
		return out, errOut
	}
	// AC1: status --hub URL --token-file PATH prints the same frame as the
	// global-flag form.
	for _, format := range [][]string{nil, {"--json"}} {
		before, _ := run(none, 0, append([]string{"--hub", url, "--token-file", tokenPath, "status"}, format...)...)
		after, _ := run(none, 0, append(append([]string{"status"}, format...), "--hub", url, "--token-file", tokenPath)...)
		if before == "" || !sameFrame(t, format != nil, after, before) {
			t.Fatalf("AC1: status %v --hub differs from --hub status:\n%s\n---\n%s", format, after, before)
		}
	}
	frame, _ := run(none, 0, "--hub", url, "--token-file", tokenPath, "status")
	// AC2: a satelle login credential reads without a token file; with
	// neither, status and tui exit non-zero naming both ways in.
	if got, _ := run(signedIn, 0, "status", "--hub", url); got != frame {
		t.Fatalf("AC2: signed-in status --hub:\n%s\nwant\n%s", got, frame)
	}
	if got, _ := run(signedIn, 0, "tui", "--hub", url, "--once"); got != frame {
		t.Fatalf("AC2: signed-in tui --hub --once:\n%s\nwant\n%s", got, frame)
	}
	if got, _ := run(signedIn, 0, "-actor", owner, "tui", "--hub", url, "--once"); got != frame {
		t.Fatalf("AC2: signed-in tui --hub --once with -actor:\n%s", got)
	}
	for _, args := range [][]string{{"status", "--hub", url}, {"tui", "--hub", url, "--once"}, {"--hub", url, "status"}} {
		if _, msg := run(none, 1, args...); !strings.Contains(msg, "sign in with satelle login "+strings.TrimRight(url, "/")+" or pass --token-file") {
			t.Fatalf("AC2: %v without a credential: %s", args, msg)
		}
	}
	// AC3: --hub with a local setting, the legacy -server, or a command other
	// than status or tui is refused with the existing messages.
	local := "local settings cannot be combined with -server"
	writes := "use --hub for status or tui; join a replica for writes"
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-dir", dir, "status", "--hub", url, "--token-file", tokenPath}, local},
		{[]string{"-dir", dir, "--hub", url, "--token-file", tokenPath, "status"}, local},
		{[]string{"-dir", dir, "tui", "--once", "--hub", url}, local},
		{[]string{"-config", tokenPath, "status", "--hub", url}, local},
		{[]string{"-server", url, "status", "--hub", url}, writes},
		{[]string{"--hub", url, "story", "list"}, writes},
		{[]string{"story", "list", "--hub", url}, writes},
		{[]string{"story", "list", "--hub=" + url}, writes},
	} {
		if _, msg := run(signedIn, 1, tc.args...); !strings.Contains(msg, tc.msg) {
			t.Fatalf("AC3: %v: %s, want %q", tc.args, msg, tc.msg)
		}
	}
	// AC4: help commands states where --hub goes, and every documented form
	// parses and reads the hub, with a token file and signed in.
	help := strings.Join(strings.Fields(c.expect(0, dir, "help", "commands")), " ")
	for _, doc := range []string{
		"given before or after the command",
		"satelle --hub URL [--token-file PATH] status",
		"satelle --hub URL [--token-file PATH] tui",
		"satelle status [--json|--raw] --hub URL [--token-file PATH]",
		"satelle tui [--once] [--json] --hub URL [--token-file PATH]",
		"remote: --hub URL [--token-file PATH]",
	} {
		if !strings.Contains(help, doc) {
			t.Errorf("AC4: help commands lacks %q", doc)
		}
	}
	tokenFlag := []string{"--token-file", tokenPath}
	for _, form := range [][]string{
		{"--hub", url, "@", "status"},
		{"--hub", url, "@", "tui", "--once"},
		{"status", "--hub", url, "@"},
		{"status", "--json", "--hub", url, "@"},
		{"status", "--raw", "--hub", url, "@"},
		{"tui", "--once", "--hub", url, "@"},
		{"tui", "--once", "--json", "--hub", url, "@"},
	} {
		for _, env := range [][]string{none, signedIn} {
			var args []string
			for _, a := range form {
				if a != "@" {
					args = append(args, a)
				} else if env[0] == none[0] {
					args = append(args, tokenFlag...)
				}
			}
			if out, _ := run(env, 0, args...); strings.TrimSpace(out) == "" {
				t.Errorf("AC4: satelle %v printed nothing", args)
			}
		}
	}
}
