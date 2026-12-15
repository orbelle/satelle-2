package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, "hub", "serve", "--addr", "127.0.0.1:0", "--data", dir)
	cmd.Dir = repo
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(stderr).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "hub listening on ") {
		t.Fatal(line, err)
	}
	url := "http://" + strings.TrimSpace(strings.TrimPrefix(line, "hub listening on "))
	clone := func(name string) string {
		root := testutil.TempDir(t)
		path := filepath.Join(root, name)
		git(t, root, "clone", "-q", filepath.Join(filepath.Dir(repo), "origin.git"), path)
		token := strings.TrimSpace(c.expect(0, repo, "hub", "token", "add", owner))
		c.expect(1, path, "hub", "join", url, "--token", "bad")
		c.expect(0, path, "hub", "join", url, "--token", token)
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
	c.expect(0, a, "--hub", url, "--token-file", tokenPath, "status", "--json")
	c.expect(0, a, "tui", "--hub", url, "--token-file", tokenPath, "--once", "--json")
	c.expect(1, a, "--hub", url, "--token-file", tokenPath, "-actor", "claude", "status", "--json")
	if code, _, msg := c.exec(a, "+++\ntitle='spoof'\n+++\n", nil, "-actor", "claude", "story", "new", "-"); code != 2 || !strings.Contains(msg, "token") {
		t.Fatal(code, msg)
	}
	id := strings.TrimSpace(c.run(a, true, "+++\ntitle='A to B'\n+++\n## Intent\nShare the story", "story", "new", "-"))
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
	c.expect(0, b, "sync")
	if got := strings.TrimSpace(git(t, wt, "rev-parse", "orphan/"+item+"-1")); got != rev {
		t.Fatal(got)
	}
	live := filepath.Join(a+"-wt", item)
	c.expect(0, live, "push")
	c.expect(0, live, "done")
	c.expect(0, b, "sync")
	writeFile(t, filepath.Join(a, ".satelle", "runtime", "replica", "events.jsonl"), "{}\n")
	if msg := c.expect(2, a, "sync"); !strings.Contains(msg, "quarantined") {
		t.Fatal(msg)
	}
	c.expect(0, a, "pull", "--reset")
	cancel()
	_ = cmd.Wait()
	if msg := c.expect(2, b, "sync"); !strings.Contains(msg, "unreachable") {
		t.Fatal(msg)
	}
	if code, _, msg := c.exec(b, "+++\ntitle='Offline'\n+++\n", nil, "story", "new", "-"); code == 0 || !strings.Contains(msg, "unreachable") {
		t.Fatal(code, msg)
	}
	for _, event := range []string{"SessionStart", "SessionEnd"} {
		c.run(b, true, fmt.Sprintf(`{"session_id":"offline","cwd":%q,"hook_event_name":%q}`, b, event), "hook", "claude", event)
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
