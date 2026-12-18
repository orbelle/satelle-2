package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// exec runs satelle and returns its exit code, stdout and stderr.
func (c *cli) exec(dir, input string, env []string, args ...string) (int, string, string) {
	c.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(input)
	cmd.Env = cleanEnv(append(append([]string(nil), c.env...), env...)...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		c.t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func (c *cli) expect(code int, dir string, args ...string) string {
	c.t.Helper()
	got, out, errOut := c.exec(dir, "", nil, args...)
	if got != code {
		c.t.Fatalf("satelle %v: exit %d, want %d\n%s%s", args, got, code, out, errOut)
	}
	return out + errOut
}

func (c *cli) confirm(dir, raised string, global ...string) string {
	c.t.Helper()
	id := firstLine(strings.TrimSpace(raised))
	c.expect(0, dir, append(global, "story", "confirm", id)...)
	return id
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, repo, msg string) string {
	t.Helper()
	git(t, repo, "add", "-A", ".")
	git(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", msg)
	return strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
}

const deliveryPolicy = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
review = { gates = ["unit"], return = "code", rounds = 2, next = "done" }
done = { terminal = true }

[stations.code]
role = "developer"
agent = "claude"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**"]
gates = ["scope"]
return = "code"
rounds = 3
next = "review"
`

// Stage 2: a person's first apply records the revision, validates it against
// the hub's grants, places waiting stories, and story new then places at
// once; once a substrate workflow is applied, apply is refused.
func TestPolicyApplyPlacesStories(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")

	// A story file is raised once, and gets its ID written back.
	boot := filepath.Join(repo, "stories", "s01.md")
	writeFile(t, boot, "+++\ntitle = \"S01 ledger\"\norigin = \"bootstrap\"\n+++\n## Intent\nA ledger.\n")
	first := c.confirm(repo, c.expect(0, repo, "story", "new", boot))
	data, _ := os.ReadFile(boot)
	if !strings.HasPrefix(string(data), "+++\nid = \""+first+"\"\ntitle") {
		t.Fatalf("id not written back: %s", data)
	}
	if out := c.expect(2, repo, "story", "new", boot); !strings.Contains(out, "already raised") {
		t.Fatal(out)
	}
	copyOf := filepath.Join(repo, "stories", "copy.md")
	writeFile(t, copyOf, "+++\ntitle = \"S01 ledger\"\norigin = \"bootstrap\"\n+++\n## Intent\nA ledger.\n")
	c.expect(2, repo, "story", "new", copyOf)
	landed := filepath.Join(repo, "stories", "s00.md")
	writeFile(t, landed, "+++\ntitle = \"S00 spec\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"be412ae\"\n+++\n")
	done := firstLine(c.expect(0, repo, "story", "new", landed))
	if out := c.expect(1, repo, "story"); !strings.Contains(out, "## Acceptance") || !strings.Contains(out, "usage: satelle story new") {
		t.Fatalf("story usage: %s", out)
	}
	// -dir beside satelle.toml still checks the member.
	c.expect(2, repo, "-dir", filepath.Join(project, "runtime"), "story", "new", writeTemp(t, "+++\ntitle = \"ghost\"\nmember = \"ghost\"\n+++\n"))
	c.expect(1, repo, "-server", "http://127.0.0.1:1", "story", "new", boot)

	// The policy names agent claude with role developer; the hub grants none yet.
	writeFile(t, filepath.Join(project, "satelle.toml"), "name = \"app\"\nmode = \"observe\"\n\n[members.self]\norigin = \"git@example.com:app.git\"\n\n[members.self.commands]\ntest = \"go test ./...\"\n")
	writeFile(t, filepath.Join(project, "agents.toml"), "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = [\"claude\", \"-p\", \"{prompt}\"]\n")
	writeFile(t, filepath.Join(project, "gates.toml"), "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\nunit = { kind = \"check\", command = \"test\" }\n")
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), deliveryPolicy)
	rev1 := commit(t, repo, "delivery policy")
	if out := c.expect(2, repo, "policy", "apply", "main"); !strings.Contains(out, `agent "claude" lacks role "developer"`) {
		t.Fatalf("an empty hub passed as a preview: %s", out)
	}
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,intake,operator")
	c.expect(2, repo, "-actor", "claude", "policy", "apply", "main")
	if code, out, errOut := c.exec(repo, "", []string{"SATELLE_ITEM=sto_00000000"}, "policy", "apply", "main"); code != 2 {
		t.Fatalf("applied under a lease: %d %s %s", code, out, errOut)
	}
	c.expect(1, repo, "policy", "apply", "no-such-branch")
	out := c.expect(0, repo, "policy", "apply", "main")
	if !strings.Contains(out, "applied policy "+rev1+" (previous: none)") || !strings.Contains(out, "placed "+first+" at delivery/code") {
		t.Fatalf("apply: %s", out)
	}
	if !strings.Contains(c.expect(0, repo, "policy", "apply", rev1), "already applied") {
		t.Fatal("re-apply changed something")
	}

	second := c.confirm(repo, c.expect(0, repo, "-actor", "claude", "story", "new", writeTemp(t, "+++\ntitle = \"After apply\"\n+++\n")))
	c.expect(0, repo, "story", "done", first, "--revision", "0b9cc07")
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, s := range fr.Stories {
		states[s.ID] = s.State + "@" + s.Station + ":" + strings.Join(s.Route, ">")
	}
	if fr.Policy != rev1 || states[first] != "done@done:code>review>done" || states[done] != "done@:" || states[second] != "queued@code:code>review>done" {
		t.Fatalf("frame: policy %s, %v", fr.Policy, states)
	}

	// An invalid revision is refused with its diagnostics.
	writeFile(t, filepath.Join(project, "workflows", "broken.toml"), "name = \"broken\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"nowhere\"\n[stations]\nx = { terminal = true }\n")
	commit(t, repo, "broken")
	if out := c.expect(2, repo, "policy", "apply", "HEAD"); !strings.Contains(out, "workflows/broken.toml") {
		t.Fatal(out)
	}
	// A substrate workflow may be applied once; then apply is refused.
	if err := os.Remove(filepath.Join(project, "workflows", "broken.toml")); err != nil {
		t.Fatal(err)
	}
	settings := read(t, filepath.Join(project, "satelle.toml"))
	writeFile(t, filepath.Join(project, "satelle.toml"), settings+"validate = \"satelle validate --rev\"\n")
	agents := read(t, filepath.Join(project, "agents.toml"))
	writeFile(t, filepath.Join(project, "agents.toml"), agents+"\n[agents.grok]\nharness = \"grok\"\nfamily = \"xai\"\nlaunch = [\"grok\", \"-p\", \"{prompt}\"]\nread_only = true\n")
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	gates := read(t, filepath.Join(project, "gates.toml"))
	writeFile(t, filepath.Join(project, "gates.toml"), gates+"validate = { kind = \"check\", command = \"validate\" }\napprove = { kind = \"approval\", role = \"reviewer\" }\n")
	const substrateV1 = "name = \"substrate\"\nkind = \"process\"\nprefix = \"prc\"\nversion = 1\nstart = \"check\"\n\n[stations.check]\ngates = [\"validate\", \"approve\"]\nnext = \"apply\"\n\n[stations.apply]\naction = \"apply\"\nnext = \"done\"\n\n[stations.done]\nterminal = true\n"
	writeFile(t, filepath.Join(project, "workflows", "substrate.toml"), substrateV1)
	commit(t, repo, "substrate")
	c.expect(0, repo, "policy", "apply", "HEAD")
	writeFile(t, filepath.Join(project, "workflows", "substrate.toml"), strings.Replace(substrateV1, "version = 1", "version = 2", 1))
	commit(t, repo, "substrate v2")
	if out := c.expect(2, repo, "policy", "apply", "HEAD"); !strings.Contains(out, "apply station") {
		t.Fatal(out)
	}

	s, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, e := range s.Events {
		if strings.HasPrefix(e.Operation, "policy.") || e.Operation == "item.place" || e.Operation == "story.done" {
			ops = append(ops, e.Operation+":"+e.ActorKind)
		}
	}
	if got := strings.Join(ops, ","); got != "story.done:person,policy.apply:person,item.place:person,item.place:person,story.done:person,policy.apply:person" {
		t.Fatalf("events: %s", got)
	}
}

// appliedRepo is an initialised repository on main with the delivery policy
// committed, the claude agent granted developer and intake, and one story.
func appliedRepo(t *testing.T, c *cli) (repo, project, story string) {
	t.Helper()
	repo = filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project = filepath.Join(repo, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name = \"app\"\nmode = \"observe\"\n\n[members.self]\norigin = \"git@example.com:app.git\"\n\n[members.self.commands]\ntest = \"go test ./...\"\n\n[members.docs]\norigin = \"git@example.com:docs.git\"\n\n[members.docs.commands]\ntest = \"make check\"\n")
	writeFile(t, filepath.Join(project, "agents.toml"), "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = [\"claude\", \"-p\", \"{prompt}\"]\n")
	writeFile(t, filepath.Join(project, "gates.toml"), "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\nunit = { kind = \"check\", command = \"test\" }\n")
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), deliveryPolicy)
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,intake")
	story = c.confirm(repo, c.expect(0, repo, "story", "new", writeTemp(t, "+++\ntitle = \"waiting\"\n+++\n")))
	return repo, project, story
}

// Until landing is automated, only the merged main tip is applied: a side
// branch changes nothing, and the same commit applies once merged.
func TestApplyNeedsTheMergedMainTip(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, story := appliedRepo(t, c)
	git(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "--allow-empty", "-m", "base")
	git(t, repo, "switch", "-q", "-c", "satelle/setup")
	rev := commit(t, repo, "delivery policy")
	runtime := filepath.Join(project, "runtime")
	before := ledgerBytes(t, runtime)
	for _, ref := range []string{"satelle/setup", "HEAD", rev} {
		if out := c.expect(2, repo, "policy", "apply", ref); !strings.Contains(out, "not the tip of main") {
			t.Fatalf("%s: %s", ref, out)
		}
	}
	if after := ledgerBytes(t, runtime); string(after) != string(before) {
		t.Fatal("a refused apply changed the ledger")
	}
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "merge", "-q", "--ff-only", "satelle/setup")
	if out := c.expect(0, repo, "policy", "apply", "satelle/setup"); !strings.Contains(out, "placed "+story+" at delivery/code") {
		t.Fatal(out)
	}
}

// The control branch is never the candidate's to name: a candidate that
// points members.self.main at its own unmerged branch is refused at the
// first apply and on reapply, and the ledger is unchanged.
func TestCandidateCannotMoveTheControlBranch(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, _ := appliedRepo(t, c)
	commit(t, repo, "delivery policy") // on main, not yet applied
	settings := filepath.Join(project, "satelle.toml")
	original, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(string(original), "[members.self]\n", "[members.self]\nmain = \"satelle/setup\"\n", 1)
	runtime := filepath.Join(project, "runtime")
	refuse := func(when string) {
		t.Helper()
		before := ledgerBytes(t, runtime)
		for _, ref := range []string{"satelle/setup", "HEAD"} {
			if out := c.expect(2, repo, "policy", "apply", ref); !strings.Contains(out, "control branch") {
				t.Fatalf("%s, %s: %s", when, ref, out)
			}
		}
		if after := ledgerBytes(t, runtime); string(after) != string(before) {
			t.Fatalf("%s: a refused apply changed the ledger", when)
		}
	}

	// First apply.
	git(t, repo, "switch", "-q", "-c", "satelle/setup")
	writeFile(t, settings, moved)
	commit(t, repo, "point main at this branch")
	refuse("first apply")

	// Reapply after main is applied.
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "branch", "-q", "-D", "satelle/setup")
	c.expect(0, repo, "policy", "apply", "main")
	git(t, repo, "switch", "-q", "-c", "satelle/setup")
	writeFile(t, settings, moved)
	commit(t, repo, "point main at this branch")
	refuse("reapply")
	if out := c.expect(2, repo, "policy", "apply", "satelle/setup", "--branch", "satelle/setup"); !strings.Contains(out, "recorded at the first apply") {
		t.Fatal(out)
	}
}

// Once applied, the working tree's .satelle/ governs nothing (SPEC 13):
// intake checks the applied members and status shows the applied name and
// mode, through a dirty and then a malformed satelle.toml.
func TestAppliedPolicyIgnoresTheWorkingTree(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, _ := appliedRepo(t, c)
	rev := commit(t, repo, "delivery policy")
	c.expect(0, repo, "policy", "apply", "main")
	settings := filepath.Join(project, "satelle.toml")
	for name, content := range map[string]string{
		"dirty":     "name = \"renamed\"\nmode = \"enforce\"\n\n[members.self]\n",
		"malformed": "name = [\n",
	} {
		writeFile(t, settings, content)
		id := firstLine(c.expect(0, repo, "story", "new", writeTemp(t, "+++\ntitle = \"docs "+name+"\"\nmember = \"docs\"\n+++\n")))
		c.expect(2, repo, "story", "new", writeTemp(t, "+++\ntitle = \"ghost "+name+"\"\nmember = \"ghost\"\n+++\n"))
		var fr frame.Frame
		if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
			t.Fatal(err)
		}
		if fr.Factory != "app" || fr.Mode != "observe" || fr.Policy != rev || fr.Stories[len(fr.Stories)-1].ID != id {
			t.Fatalf("%s: frame %s %s %s", name, fr.Factory, fr.Mode, fr.Policy)
		}
	}
}

// A story file is one item whether the ledger is found by discovery or named
// by a relative -dir: the source is repository-relative either way, so the
// second intake of the same path is refused in both orders (appendix A.2).
func TestStorySourceIsRepositoryRelativeWithRelativeDir(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	byDir := []string{"-dir", filepath.Join(".satelle", "runtime"), "story", "new", "stories/a.md"}
	byDiscovery := []string{"story", "new", "stories/a.md"}
	for name, order := range map[string][2][]string{"dir first": {byDir, byDiscovery}, "discovery first": {byDiscovery, byDir}} {
		repo := testutil.TempDir(t)
		git(t, repo, "init", "-q")
		c.expect(0, repo, "init")
		story := filepath.Join(repo, "stories", "a.md")
		writeFile(t, story, "+++\ntitle = \"first\"\n+++\n")
		id := firstLine(c.expect(0, repo, order[0]...))
		runtime := filepath.Join(repo, ".satelle", "runtime")
		s, err := factory.ReadSnapshot(runtime)
		if err != nil || s.Items[id] == nil || s.Items[id].Source != "stories/a.md" {
			t.Fatalf("%s: source %+v %v", name, s.Items[id], err)
		}
		// Replaced by a different story with no id: the path still matches.
		writeFile(t, story, "+++\ntitle = \"second\"\n+++\n")
		before := ledgerBytes(t, runtime)
		if out := c.expect(2, repo, order[1]...); !strings.Contains(out, "stories/a.md") {
			t.Fatalf("%s: %s", name, out)
		}
		if after := ledgerBytes(t, runtime); string(after) != string(before) {
			t.Fatalf("%s: a refused intake changed the ledger", name)
		}
	}
}

// story new refuses a symlinked file and an empty id before raising.
func TestStoryNewRefusesUnsafeFiles(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q")
	c.expect(0, repo, "init")
	target := writeTemp(t, "+++\ntitle = \"linked\"\n+++\n")
	link := filepath.Join(repo, "linked.md")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if out := c.expect(1, repo, "story", "new", link); !strings.Contains(out, "not a regular file") {
		t.Fatal(out)
	}
	if out := c.expect(1, repo, "story", "new", writeTemp(t, "+++\nid = \"\"\ntitle = \"x\"\n+++\n")); !strings.Contains(out, "ids are minted by Satelle") {
		t.Fatal(out)
	}
	s, err := factory.ReadSnapshot(filepath.Join(repo, ".satelle", "runtime"))
	if err != nil || len(s.Items) != 0 || len(s.Events) != 3 { // init, principal.add, store.seal
		t.Fatalf("a refused story was recorded: %v %v", s, err)
	}
	if got, _ := os.ReadFile(target); string(got) != "+++\ntitle = \"linked\"\n+++\n" {
		t.Fatalf("symlink target written: %q", got)
	}
}

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(testutil.TempDir(t), "story.md")
	writeFile(t, path, content)
	return path
}

// init on a stale .satelle/ says what blocks it and what to do.
func TestInitExplainsAnExistingDirectory(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q")
	writeFile(t, filepath.Join(repo, ".satelle", "factory.json"), "{}")
	writeFile(t, filepath.Join(repo, ".satelle", "session.md"), "old")
	out := c.expect(1, repo, "init")
	for _, want := range []string{"factory.json", "session.md", "no satelle.toml", "mv ", "git rm -r --cached", "run satelle init"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	if err := os.RemoveAll(filepath.Join(repo, ".satelle")); err != nil {
		t.Fatal(err)
	}
	c.expect(0, repo, "init")
	if out := c.expect(1, repo, "init"); !strings.Contains(out, "already initialised") {
		t.Fatal(out)
	}
}

// The start topic's example session, run line by line in a blank repository
// holding its FORMAT files, takes the repository to an applied policy.
func TestStartExampleSessionRuns(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "my-repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "--allow-empty", "-m", "base")
	c.expect(0, repo, "init")
	topic := c.expect(0, repo, "help", "start")
	files := regexp.MustCompile("(?s)~~~toml\n# (\\.satelle/[^\n]+)\n(.*?)~~~").FindAllStringSubmatch(topic, -1)
	if len(files) < 4 {
		t.Fatalf("FORMAT files: %d", len(files))
	}
	for _, f := range files {
		writeFile(t, filepath.Join(repo, f[1]), f[2])
	}
	_, session, ok := strings.Cut(topic, "EXAMPLE SESSION\n")
	session, _, _ = strings.Cut(session, "\nDIAGNOSTICS")
	if !ok || !strings.Contains(session, "satelle policy apply") {
		t.Fatalf("no example session: %s", topic)
	}
	comment := regexp.MustCompile(`\s+#\s.*$`)
	env := append(os.Environ(), "PATH="+filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
	ran := 0
	for _, line := range strings.Split(session, "\n") {
		line = comment.ReplaceAllString(strings.TrimSpace(line), "")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cmd := exec.Command("sh", "-c", line)
		cmd.Dir, cmd.Env = repo, append(env, c.env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", line, err, out)
		}
		ran++
	}
	s, err := factory.ReadSnapshot(filepath.Join(repo, ".satelle", "runtime"))
	if err != nil || s.Policy == nil || ran < 6 {
		t.Fatalf("after %d commands: %+v %v", ran, s, err)
	}
}

// satelle and satelle help lead with the schema 3 commands and the topics.
func TestHelpIsWrittenForAgents(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	dir := testutil.TempDir(t)
	out := c.expect(0, dir)
	for _, want := range []string{"global flags go before the command", "satelle story new", "satelle policy apply REV", "v2.1 commands", "kaikaku"} {
		if !strings.Contains(out, want) {
			t.Fatalf("overview lacks %q: %s", want, out)
		}
	}
	if strings.Index(out, "satelle init") > strings.Index(out, "v2.1 commands, kept") {
		t.Fatal("v2.1 commands come first")
	}
	if regexp.MustCompile(`(?m)^\s+satelle status`).FindAllStringIndex(out, -1) == nil {
		t.Fatal("status not listed")
	}
	if got := c.expect(0, dir, "help", "kaikaku"); !strings.Contains(got, "apply station") {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"help", "start", "--json"}, {"help", "--json", "start"}} {
		var topic help.Topic
		if err := json.Unmarshal([]byte(c.expect(0, dir, args...)), &topic); err != nil || topic.Name != "start" || !strings.Contains(topic.Body, "principal add claude") {
			t.Fatalf("%v: %+v %v", args, topic.Name, err)
		}
	}
	c.expect(1, dir, "help", "start", "kaikaku")
	c.expect(1, dir, "help", "--yaml")
	var topics []help.Topic
	if err := json.Unmarshal([]byte(c.expect(0, dir, "help", "--json")), &topics); err != nil || len(topics) != len(help.Order) {
		t.Fatalf("help --json: %v %d", err, len(topics))
	}
	c.expect(1, dir, "help", "nope")
}

// validate reports a members.local.toml whose checkout is not on this machine.
func TestValidateReportsMissingLocalCheckout(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q")
	c.expect(0, repo, "init")
	local := filepath.Join(repo, ".satelle", "members.local.toml")
	// Literal TOML strings: a native Windows path holds backslashes.
	writeFile(t, local, "[members.self]\ncheckout = '"+filepath.Join(repo, "nowhere")+"'\nworktrees = 'wt'\n[members.ghost]\ncheckout = '"+repo+"'\n")
	out := c.expect(0, repo, "validate")
	for _, want := range []string{"members.self.checkout", "does not exist", "members.self.worktrees", "members.ghost: member \"ghost\" is not declared"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	writeFile(t, local, "[members.self]\ncheckout = '"+repo+"'\n")
	if out := c.expect(0, repo, "validate"); strings.Contains(out, "members.local.toml") {
		t.Fatal(out)
	}
	writeFile(t, local, "[members.self]\npath = 1\n")
	if out := c.expect(0, repo, "validate"); !strings.Contains(out, "members.local.toml") {
		t.Fatal(out)
	}
}

// writeLocked is os.WriteFile holding syscall.ForkLock for reading, so no
// process is forked while the file is open for writing. The suite's tests
// run in parallel and fork constantly: a child forked meanwhile would
// inherit the write descriptor until it execs, and running the file in that
// window (a fake agent, hook or copied satelle) fails with "text file busy"
// (ETXTBSY, golang.org/issue/22315). Every file a test writes goes through
// it, since most executables are written and then made executable.
func writeLocked(name string, data []byte, perm os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(name, data, perm)
}
