package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

// S22: the release-train pack's workflow runs on the driver, locally and
// across machines, with real Git repositories and a bare origin. Stories
// reach approved through the kernel's own lease, push and present; the
// train then gathers them, merges, tests, isolates and lands by a plain
// fast-forward push of the tested revision. No forge, no pull request.

const trainCheck = "#!/bin/sh\n" +
	"if [ -n \"$TRAIN_ORDER\" ]; then if [ -e broken ]; then echo check-broken; else echo check-clean; fi >> \"$TRAIN_ORDER\"; fi\n" +
	"if [ -n \"$TRAIN_SLEEP\" ]; then sleep \"$TRAIN_SLEEP\"; fi\n" +
	"if [ -e broken ]; then echo 'SATELLE-FINDING broken-file the tree holds broken'; exit 1; fi\n" +
	"if [ -e cracked ]; then echo 'SATELLE-FINDING cracked-file the tree holds cracked'; exit 1; fi\n" +
	"if [ -e left ] && [ -e right ]; then echo 'SATELLE-FINDING pair left and right clash'; exit 1; fi\n" +
	"if [ -e slow ]; then sleep 30; fi\n"

type trainFixture struct {
	t                  *testing.T
	root, origin, repo string
	wt, dev, rev       string
	member             string // the member stories are placed on (default self)
	f                  *factory.Factory
	now                atomic.Int64
	log                *strings.Builder
	mu                 sync.Mutex
	slots              string // the test's own gate slot directory
}

func (x *trainFixture) Write(p []byte) (int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.log.Write(p)
}

func (x *trainFixture) logged() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.log.String()
}

// trainRepo makes origin (bare), the control repository app (member self,
// whose .satelle holds the story workflow and the pack's train workflow)
// and a ledger with the policy applied. min is the selection's min.
func trainRepo(t *testing.T, min int, land string) *trainFixture {
	t.Helper()
	return trainRepoWith(t, min, land, "", nil, nil)
}

// trainRepoWith is trainRepo with extra lines for the member's commands
// table, an edit of the pack's release workflow (nil: as shipped) and
// extra files in the control repository.
func trainRepoWith(t *testing.T, min int, land, commands string, edit func(string) string, extra map[string]string) *trainFixture {
	t.Helper()
	return trainRepoWithMember(t, min, land, "", commands, edit, extra)
}

func trainRepoWithMember(t *testing.T, min int, land, member, commands string, edit func(string) string, extra map[string]string) *trainFixture {
	t.Helper()
	// The fixture identity is the process's (TestMain); the train runs in
	// process under the test's own gate slots, so the test may run in parallel.
	x := &trainFixture{t: t, root: testutil.TempDir(t), log: &strings.Builder{}, slots: t.TempDir()}
	x.now.Store(time.Now().UnixMilli())
	x.origin = filepath.Join(x.root, "origin.git")
	git(t, x.root, "init", "-q", "--bare", "-b", "main", x.origin)
	x.repo = filepath.Join(x.root, "app")
	git(t, x.root, "clone", "-q", x.origin, x.repo)
	x.wt = filepath.Join(x.root, "app-wt")
	pack, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := fs.ReadFile(pack, "scripts/land.sh")
	publish, _ := fs.ReadFile(pack, "scripts/publish.sh")
	release, _ := fs.ReadFile(pack, "workflows/release.toml")
	files := map[string]string{
		".satelle/scripts/publish.sh": string(publish),
		".satelle/.gitignore":         "runtime/\n*.local.toml\n",
		".satelle/satelle.toml": fmt.Sprintf("name = \"app\"\nmode = \"observe\"\n[members.self]\norigin = %q\nmain = \"main\"\n%s"+
			"[members.self.commands]\nintegration = \"sh check.sh\"\nland = %q\n%s", x.origin, member, land, commands),
		".satelle/gates.toml":              "[gates]\nintegration = { kind = \"check\", command = \"integration\", timeout = \"5m\", mode = \"enforce\" }\n",
		".satelle/workflows/delivery.toml": "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations]\ncode = { role = \"developer\", task = \"code\", worktree = true, next = \"approved\" }\napproved = { wait = \"candidate\", next = \"done\" }\ndone = { terminal = true }\n",
		".satelle/workflows/release.toml":  strings.Replace(withoutPublish(t, string(release)), "min = 1", fmt.Sprintf("min = %d", min), 1),
		".satelle/scripts/land.sh":         string(script),
		"check.sh":                         trainCheck,
		"README.md":                        "app\n",
	}
	if edit != nil {
		files[".satelle/workflows/release.toml"] = edit(files[".satelle/workflows/release.toml"])
	}
	for name, body := range extra {
		files[name] = body
	}
	for name, body := range files {
		writeFile(t, filepath.Join(x.repo, name), body)
	}
	git(t, x.repo, "add", ".")
	git(t, x.repo, "commit", "-q", "-m", "app with the release train")
	git(t, x.repo, "push", "-q", "origin", "HEAD:refs/heads/main")
	x.rev = strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(x.repo, ".satelle", "members.local.toml"), fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", x.repo, x.wt))
	// The developer's machine: a clone whose story worktrees push to origin.
	x.dev = filepath.Join(x.root, "dev")
	git(t, x.root, "clone", "-q", x.origin, x.dev)
	x.f = x.ledger(filepath.Join(x.repo, ".satelle", "runtime"))
	return x
}

func withoutPublish(t *testing.T, release string) string {
	t.Helper()
	const landNext, publish = `rounds = 2, next = "publish", category = "release" }`, "publish = { action = \"run\", command = \"publish\", rounds = 2, next = \"done\", category = \"release\" }\n"
	if !strings.Contains(release, landNext) || !strings.Contains(release, publish) {
		t.Fatalf("the pack's release and publish stations changed: %s", release)
	}
	return strings.Replace(strings.Replace(release, publish, "", 1), landNext, `rounds = 2, next = "done", category = "release" }`, 1)
}

// ledger makes an owned ledger in dir with the fixture's policy applied
// and a developer agent.
func (x *trainFixture) ledger(dir string) *factory.Factory {
	t := x.t
	f, err := factory.InitOwned(dir, "app", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return time.UnixMilli(x.now.Load()) }
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(x.repo, x.rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, x.rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// approve raises a story on f and works it to approved as the developer:
// claim, worktree, commit files, push, present; the code station has no
// gates, so its check run advances it.
func (x *trainFixture) approve(f *factory.Factory, title string, files map[string]string) string {
	x.t.Helper()
	return x.approveOn(f, "", title, files)
}

// approveOn is approve on workflow (the default when empty).
func (x *trainFixture) approveOn(f *factory.Factory, workflow, title string, files map[string]string) string {
	t := x.t
	t.Helper()
	r, err := f.NewStory("bob", factory.StoryFile{Title: title, Workflow: workflow, Body: "## Intent\n" + title + "\n", Member: x.member})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	claimed, err := f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt"), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordWorktree("dev", id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		writeFile(t, filepath.Join(w.Path, name), body)
	}
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", title)
	rev := strings.TrimSpace(git(t, w.Path, "rev-parse", "HEAD"))
	if err := f.Push("dev", id, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	git(t, w.Path, "push", "-q", "origin", "HEAD:refs/heads/"+w.Branch)
	if err := f.PushConfirmed("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Present("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Run(gate.WithSlotDir(t.Context(), x.slots), f, x.repo, id, w.Base, rev); err != nil {
		t.Fatal(err)
	}
	x.now.Add(1000) // arrivals in order
	if s, _ := f.Snapshot(); s.Items[id].Station != "approved" {
		t.Fatalf("%s at %s, not approved", id, s.Items[id].Station)
	}
	return id
}

func (x *trainFixture) train(ledger driver.TrainLedger, actor, control string) *driver.Train {
	return &driver.Train{Ledger: ledger, Actor: actor, Control: control, Log: x, RetryWait: time.Nanosecond,
		Now: func() time.Time { return time.UnixMilli(x.now.Load()) }}
}

func (x *trainFixture) sweep(tr *driver.Train) {
	x.t.Helper()
	if r := joinedReplica(tr.Ledger); r != nil {
		if err := r.Sync(x.t.Context(), false); err != nil {
			x.t.Fatalf("a joined serve pulls when the hub's head moves: %v", err)
		}
	}
	if err := tr.Sweep(gate.WithSlotDir(x.t.Context(), x.slots)); err != nil {
		x.t.Fatalf("sweep: %v\n%s", err, x.logged())
	}
}

func joinedReplica(l driver.TrainLedger) *replica.Store {
	for {
		switch v := l.(type) {
		case *replica.Store:
			return v
		case *killAt:
			l = v.TrainLedger
		case *hubDown:
			l = v.TrainLedger
		case *pauseAfter:
			l = v.TrainLedger
		default:
			return nil
		}
	}
}

func (x *trainFixture) remoteMain() string {
	return strings.Fields(git(x.t, x.repo, "ls-remote", x.origin, "refs/heads/main"))[0]
}

func (x *trainFixture) state(f *factory.Factory) *factory.State {
	s, err := f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

// candidates lists the items of kind candidate.
func candidates(s *factory.State) []*factory.Item {
	var out []*factory.Item
	for _, it := range s.Items {
		if it.Kind == "candidate" {
			out = append(out, it)
		}
	}
	return out
}

func events(s *factory.State, subject, op string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if (subject == "" || e.Subject == subject) && e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// landedOnce checks that main is the candidate revision, that each story is
// done with it and merged into main once, and that the story branches and
// the candidate worktree are gone.
func (x *trainFixture) landedOnce(s *factory.State, c *factory.Item, stories ...string) {
	t := x.t
	t.Helper()
	if !c.Done || c.Train == nil || c.Train.Landed == "" || x.remoteMain() != c.Train.Landed {
		t.Fatalf("candidate %s: done %v train %+v, origin main %s\n%s", c.ID, c.Done, c.Train, x.remoteMain(), x.logged())
	}
	git(t, x.repo, "fetch", "-q", "origin")
	for _, id := range stories {
		it := s.Items[id]
		if !it.Done || it.Revision != c.Train.Landed {
			t.Fatalf("%s: done %v at %s revision %s, want %s", id, it.Done, it.Station, it.Revision, c.Train.Landed)
		}
		merges := strings.Count(git(t, x.repo, "log", "--merges", "--format=%s", c.Train.Landed), "Merge "+id)
		if merges != 1 {
			t.Fatalf("%s merged %d times into main", id, merges)
		}
		if out := git(t, x.repo, "ls-remote", x.origin, "refs/heads/story/"+id); strings.TrimSpace(out) != "" {
			t.Fatalf("story branch of %s still on origin: %s", id, out)
		}
	}
	if _, err := os.Stat(filepath.Join(x.wt, c.ID)); err == nil {
		t.Fatalf("candidate worktree kept")
	}
}

// Three approved stories (min 3) land as one candidate after one
// integration run; two waiting do not open one.
func TestTrainLandsThreeStoriesAsOneCandidate(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 3, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	b := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	if c := candidates(x.state(x.f)); len(c) != 0 {
		t.Fatalf("a candidate opened below min: %+v", c[0])
	}
	c := x.approve(x.f, "Add c", map[string]string{"c.txt": "c\n"})
	before := x.remoteMain()
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	x.landedOnce(s, cs[0], a, b, c)
	results := events(s, cs[0].ID, factory.OpGateResult)
	if len(results) != 1 {
		t.Fatalf("%d integration runs, want 1", len(results))
	}
	var r factory.CheckResult
	_ = json.Unmarshal([]byte(results[0].Evidence), &r)
	if r.Revision != cs[0].Train.Landed || r.Base != before || len(r.Members) != 3 || r.Result != "pass" {
		t.Fatalf("integration evidence not bound to the candidate and its members: %+v", r)
	}
	if parent := strings.TrimSpace(git(t, x.repo, "rev-parse", cs[0].Train.Landed+"~3")); parent != before {
		t.Fatalf("the landing is not three merges on the old main: %s", parent)
	}
	// The next sweep finds nothing waiting and opens nothing.
	x.sweep(tr)
	if len(candidates(x.state(x.f))) != 1 {
		t.Fatal("a second candidate opened with nothing waiting")
	}
}

// AC1 (sto_b609940b, defect x02-b5): the pack's select rule names workflow
// delivery, so a story waiting at approved on another story workflow that
// declares approved too is never selected by Sweep: the train lands the
// delivery stories alone and the other story stays where it waits.
func TestTrainSweepSelectsOnlyTheNamedWorkflow(t *testing.T) {
	x := trainRepoWith(t, 2, "sh .satelle/scripts/land.sh {sha} {main} {remote}", "", nil, map[string]string{
		".satelle/workflows/driven.toml": "name = \"driven\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations]\ncode = { role = \"developer\", task = \"code\", worktree = true, next = \"approved\" }\napproved = { wait = \"candidate\", next = \"done\" }\ndone = { terminal = true }\n",
	})
	tr := x.train(x.f, "satelle", x.repo)
	o := x.approveOn(x.f, "driven", "Add o", map[string]string{"o.txt": "o\n"})
	a := x.approveOn(x.f, "delivery", "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	if c := candidates(x.state(x.f)); len(c) != 0 {
		t.Fatalf("a driven story counted toward min: %+v", c[0].Train)
	}
	b := x.approveOn(x.f, "delivery", "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	if got := cs[0].Train.Stories; len(got) != 2 || slices.Contains(got, o) {
		t.Fatalf("the candidate carries %v", got)
	}
	x.landedOnce(s, cs[0], a, b)
	if other := s.Items[o]; other.Station != "approved" || other.Done || s.TrainCarrying()[o] != "" {
		t.Fatalf("the driven story left approved: %+v", other)
	}
	x.sweep(tr)
	if len(candidates(x.state(x.f))) != 1 {
		t.Fatal("a candidate opened for the driven story")
	}
}

// One of three breaks integration: isolation rebuilds without one story at
// a time, extracts the culprit to code with the failing evidence as its
// finding, and the other two land in a rebuilt, retested candidate.
func TestTrainExtractsTheCulpritAndLandsTheRest(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 3, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	b := x.approve(x.f, "Break it", map[string]string{"broken": "x\n"})
	c := x.approve(x.f, "Add c", map[string]string{"c.txt": "c\n"})
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	x.landedOnce(s, cs[0], a, c)
	if it := s.Items[b]; it.Station != "code" || it.Done {
		t.Fatalf("culprit %s at %s", b, it.Station)
	}
	ret := events(s, b, factory.OpReturn)
	if len(ret) != 1 || !strings.Contains(ret[0].Evidence, "broken-file") || !strings.Contains(ret[0].Evidence, "\"cause\":\"gates\"") {
		t.Fatalf("culprit's return carries no failing finding: %+v", ret)
	}
	if strings.Contains(git(t, x.repo, "ls-tree", "-r", "--name-only", x.remoteMain()), "broken") {
		t.Fatal("main holds the culprit's change")
	}
	// The first candidate revision's evidence did not carry: the rebuilt
	// one was tested again.
	if n := len(events(s, cs[0].ID, factory.OpGateResult)); n != 2 {
		t.Fatalf("%d integration results, want the failing run and the retest", n)
	}
}

// A story whose change conflicts with an earlier one is extracted at merge
// with the conflict as its finding and no round; the candidate continues
// without it.
func TestTrainExtractsAConflictingStory(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 3, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Shared one way", map[string]string{"shared.txt": "one\n"})
	b := x.approve(x.f, "Shared the other way", map[string]string{"shared.txt": "two\n"})
	c := x.approve(x.f, "Add c", map[string]string{"c.txt": "c\n"})
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	x.landedOnce(s, cs[0], a, c)
	ret := events(s, b, factory.OpReturn)
	if s.Items[b].Station != "code" || len(ret) != 1 || !strings.Contains(ret[0].Evidence, "\"cause\":\"conflict\"") || !strings.Contains(ret[0].Evidence, "\"round\":0") {
		t.Fatalf("conflicting story: at %s, %+v", s.Items[b].Station, ret)
	}
}

// A driver killed between the land push and its record: the next driver
// leaves the candidate while the dead one's lease is live, then claims it,
// finds main already at the candidate revision and records the landing as
// a repair, without pushing or landing again.
func TestTrainRepairsALandingPushedButNotRecorded(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	dying := &killAt{TrainLedger: x.f, step: factory.StepLanded}
	x.sweep(x.train(dying, "satelle", x.repo))
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 || cs[0].Done || cs[0].Train.Revision == "" || x.remoteMain() != cs[0].Train.Revision {
		t.Fatalf("expected a pushed, unrecorded landing\n%s", x.logged())
	}
	pushed := x.remoteMain()
	next := x.train(x.f, "satelle", x.repo)
	next.Now = func() time.Time { return time.UnixMilli(x.now.Load()) }
	// Another driver process under the same actor name (a second serve on
	// the host): a live lease is nobody's to claim, its own name included.
	x.sweep(&driver.Train{Ledger: x.f, Actor: "satelle", Control: x.repo, Log: x, Now: next.Now})
	if s := x.state(x.f); candidates(s)[0].Done {
		t.Fatal("repaired under a live lease")
	}
	x.now.Add(int64(factory.LeaseSeconds+1) * 1000)
	x.sweep(next)
	s = x.state(x.f)
	c := candidates(s)[0]
	x.landedOnce(s, c, a)
	if x.remoteMain() != pushed {
		t.Fatal("landed twice")
	}
	steps := events(s, c.ID, factory.OpTrainStep)
	if last := steps[len(steps)-1].Evidence; !strings.Contains(last, "\"step\":\"landed\"") || !strings.Contains(last, "\"repaired\":true") {
		t.Fatalf("landing not recorded as a repair: %s", last)
	}
}

// Main moved by someone else after the candidate was tested: land refuses
// (main is not the candidate's base), the candidate is rebuilt on the new
// main, retested and landed as a fast-forward of it.
func TestTrainRebuildsWhenMainMoved(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	outside := ""
	var refs []string // the candidate refs on origin as each build is recorded
	moving := &killAt{TrainLedger: x.f, after: func(step factory.TrainStep) {
		if step.Step == factory.StepMerged {
			refs = append(refs, git(t, x.repo, "ls-remote", x.origin, "refs/heads/candidate/*"))
		}
		if step.Step != factory.StepTested || outside != "" {
			return
		}
		other := filepath.Join(x.root, "other")
		git(t, x.root, "clone", "-q", x.origin, other)
		writeFile(t, filepath.Join(other, "outside.txt"), "outside\n")
		git(t, other, "add", "outside.txt")
		git(t, other, "commit", "-q", "-m", "someone else")
		git(t, other, "push", "-q", "origin", "HEAD:refs/heads/main")
		outside = strings.TrimSpace(git(t, other, "rev-parse", "HEAD"))
	}}
	x.sweep(x.train(moving, "satelle", x.repo))
	s := x.state(x.f)
	c := candidates(s)[0]
	x.landedOnce(s, c, a)
	if ok, _ := gitx.IsAncestor(x.repo, outside, c.Train.Landed); !ok {
		t.Fatal("the landing dropped the outside commit")
	}
	rebuilt := false
	for _, e := range events(s, c.ID, factory.OpReturn) {
		rebuilt = rebuilt || strings.Contains(e.Evidence, "main moved")
	}
	if !rebuilt || len(events(s, c.ID, factory.OpGateResult)) != 2 {
		t.Fatalf("no rebuild and retest after main moved\n%s", x.logged())
	}
	// Each build pushed its own derived ref and none was moved: when the
	// rebuild was recorded the first build's ref was still at its revision.
	// After the landing cleanup deleted exactly those refs.
	if len(c.Train.Refs) != 2 || len(refs) != 2 {
		t.Fatalf("refs %v, seen %q", c.Train.Refs, refs)
	}
	for ref, rev := range c.Train.Refs {
		if !factory.TrainBranchOf("candidate", c.ID, ref) || !strings.Contains(refs[1], rev+"\trefs/heads/"+ref) {
			t.Fatalf("candidate ref %s at %s not kept as pushed: %q", ref, rev, refs[1])
		}
	}
	if left := strings.TrimSpace(git(t, x.repo, "ls-remote", x.origin, "refs/heads/candidate/*")); left != "" {
		t.Fatalf("candidate refs left on origin: %s", left)
	}
}

// killAt is the ledger as a driver sees it until it dies: the step named
// fails as if the process stopped before recording it (and the lease is
// not released); after runs once a step is recorded.
type killAt struct {
	driver.TrainLedger
	step  string
	after func(factory.TrainStep)
	dead  atomic.Bool
}

func (k *killAt) RecordTrain(actor, id string, epoch uint64, step factory.TrainStep) error {
	if k.dead.Load() || step.Step == k.step {
		k.dead.Store(true)
		return errors.New("killed")
	}
	err := k.TrainLedger.RecordTrain(actor, id, epoch, step)
	if err == nil && k.after != nil {
		k.after(step)
	}
	return err
}

func (k *killAt) Release(actor, id string, epoch uint64) error {
	if k.dead.Load() {
		return errors.New("killed")
	}
	return k.TrainLedger.Release(actor, id, epoch)
}

func (k *killAt) Renew(actor, id string, epoch uint64) (*factory.Item, error) {
	if k.dead.Load() {
		return nil, errors.New("killed")
	}
	return k.TrainLedger.Renew(actor, id, epoch)
}

// Two machines joined to one hub race for the train: the hub's lock gives
// the member's candidate to one; the other leaves it alone while its lease
// is live and resumes it once the holder stops renewing. A principal
// without role driver cannot open a train.
func TestTwoReplicasRaceForTheTrain(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 2, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	f := x.ledger(filepath.Join(x.root, "hub"))
	for _, m := range []string{"m1", "m2"} {
		if err := f.AddPrincipal("bob", m, kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.AddPrincipal("bob", "intruder", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	machine := func(name string) (*replica.Store, string) {
		dir := filepath.Join(x.root, name)
		git(t, x.root, "clone", "-q", x.origin, dir)
		writeFile(t, filepath.Join(dir, ".satelle", "members.local.toml"),
			fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", dir, dir+"-wt"))
		token, err := hub.AddToken(f, "bob", name)
		if err != nil {
			t.Fatal(err)
		}
		runtime := filepath.Join(dir, ".satelle", "runtime")
		if err := replica.Join(t.Context(), runtime, srv.URL, token); err != nil {
			t.Fatal(err)
		}
		st, err := replica.Open(runtime)
		if err != nil {
			t.Fatal(err)
		}
		return st, dir
	}
	s1, d1 := machine("m1")
	s2, d2 := machine("m2")
	sI, _ := machine("intruder")
	a := x.approve(f, "Add a", map[string]string{"a.txt": "a\n"})
	b := x.approve(f, "Add b", map[string]string{"b.txt": "b\n"})
	sel := factory.TrainStep{Step: factory.StepSelect, Stories: []string{a, b}}
	if _, err := sI.OpenTrain("intruder", "release", "self", sel); err == nil {
		t.Fatal("a principal without role driver opened a train")
	}
	// Both open at once: exactly one wins the hub's lock.
	var wg sync.WaitGroup
	opened := make([]error, 2)
	for i, st := range []*replica.Store{s1, s2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, opened[i] = st.OpenTrain([]string{"m1", "m2"}[i], "release", "self", sel)
		}()
	}
	wg.Wait()
	if (opened[0] == nil) == (opened[1] == nil) {
		t.Fatalf("both or neither opened: %v / %v", opened[0], opened[1])
	}
	other, name, dir := x.train(s2, "m2", d2), "m2", d2
	if opened[0] != nil {
		other, name, dir = x.train(s1, "m1", d1), "m1", d1
	}
	// The holder stops holding the lease: the other sweeps and leaves it.
	x.sweep(other)
	cs := candidates(x.state(f))
	if len(cs) != 1 || cs[0].Station != "merge-candidate" || cs[0].Lease == nil || cs[0].Lease.Owner == name {
		t.Fatalf("the other machine touched a held train: %+v\n%s", cs, x.logged())
	}
	// Its lease lapses: the other machine claims the train and lands it.
	x.now.Add(int64(factory.LeaseSeconds+1) * 1000)
	x.sweep(other)
	s := x.state(f)
	c := candidates(s)[0]
	x.repo, x.wt = dir, dir+"-wt"
	x.landedOnce(s, c, a, b)
	claims := events(s, c.ID, factory.OpTrainClaim)
	if len(claims) != 1 || claims[0].Actor != name {
		t.Fatalf("claims %+v", claims)
	}
	for _, e := range events(s, c.ID, factory.OpTrainStep) {
		if e.Actor != name && !strings.Contains(e.Evidence, "\"step\":\"select\"") {
			t.Fatalf("step by %s after %s claimed the train: %s", e.Actor, name, e.Evidence)
		}
	}
}

// sto_a5511fb2: a candidate whose land command keeps failing holds once its
// rounds are spent; satelle show prints it in full (AC2, AC3), an unknown
// item is refused by name (AC4), and status, status --json and tui --once
// list it with its stories, revision and hold reason (AC5).
func TestShowAndStatusSurfaceAHeldCandidate(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "echo land refused by the fixture; exit 1")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	tr := x.train(x.f, "satelle", x.repo)
	var c *factory.Item
	for range 6 {
		x.sweep(tr)
		if cs := candidates(x.state(x.f)); len(cs) == 1 && cs[0].Hold != nil {
			c = cs[0]
			break
		}
	}
	if c == nil {
		t.Fatalf("no held candidate\n%s", x.logged())
	}
	approved := c.Train.Revisions[a]
	cl := newCLI(t)

	// AC2: the human show of the candidate.
	out := cl.run(x.repo, true, "", "show", c.ID)
	for _, want := range []string{c.ID + "  candidate", "workflow:  release", "state:     held", "hold:      " + c.Hold.Obligation,
		"recovery: ", "carries:", a + " approved " + approved, "base:      " + c.Train.Base, "revision:  " + c.Train.Revision,
		"ref:       " + c.Train.Branch, "passed:    integration-tests on " + c.Train.Revision, "land:      failed",
		"output: sha256:", "| land refused by the fixture", "integration check enforce pass", "evidence:"} {
		if !strings.Contains(out, want) {
			t.Errorf("show %s lacks %q:\n%s", c.ID, want, out)
		}
	}

	// AC3: --json is one valid object with the same fields.
	var v struct {
		ID, Kind, State string
		Hold            struct{ Obligation, Reason, Recovery string }
		Gates           []struct{ Gate, Kind, Mode, Result string }
		Evidence        []struct{ Digest string }
		Candidate       struct {
			Base, Revision string
			Stories        []struct{ ID, Approved string }
			Refs           map[string]string
			Passed         []struct{ Station string }
			Land           struct{ Status, Output, Text string }
		}
	}
	raw := cl.run(x.repo, true, "", "show", c.ID, "--json")
	dec := json.NewDecoder(strings.NewReader(raw))
	if err := dec.Decode(&v); err != nil || dec.More() {
		t.Fatalf("show --json is not one JSON object: %v\n%s", err, raw)
	}
	if v.ID != c.ID || v.Kind != "candidate" || v.State != "held" || v.Hold.Obligation != c.Hold.Obligation || v.Hold.Recovery == "" ||
		len(v.Candidate.Stories) != 1 || v.Candidate.Stories[0].ID != a || v.Candidate.Stories[0].Approved != approved ||
		v.Candidate.Base != c.Train.Base || v.Candidate.Revision != c.Train.Revision || len(v.Candidate.Refs) == 0 ||
		len(v.Candidate.Passed) != 1 || v.Candidate.Land.Status != "failed" || !factory.ValidBlobDigest(v.Candidate.Land.Output) ||
		!strings.Contains(v.Candidate.Land.Text, "land refused by the fixture") || len(v.Gates) == 0 || v.Gates[0].Mode != "enforce" ||
		len(v.Evidence) == 0 {
		t.Fatalf("show --json: %+v\n%s", v, raw)
	}
	if story := cl.run(x.repo, true, "", "show", a); !strings.Contains(story, "carried:   by candidate "+c.ID) {
		t.Errorf("show %s does not name its candidate:\n%s", a, story)
	}

	// AC4: an unknown item exits non-zero naming it.
	if got := cl.expect(1, x.repo, "show", "cnd_00000000"); !strings.Contains(got, `no item "cnd_00000000"`) {
		t.Errorf("unknown item: %s", got)
	}

	// AC5: status, status --json and tui --once list the held candidate.
	for _, args := range [][]string{{"status"}, {"tui", "--once"}} {
		out := cl.run(x.repo, true, "", args...)
		for _, want := range []string{"Candidates", c.ID + " release", "held 1 stories rev " + c.Train.Revision[:7], "carries " + a, "held: " + c.Hold.Obligation} {
			if !strings.Contains(out, want) {
				t.Errorf("%v lacks %q:\n%s", args, want, out)
			}
		}
	}
	var fr frame.Frame
	if err := json.Unmarshal([]byte(cl.run(x.repo, true, "", "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if len(fr.Candidates) != 1 {
		t.Fatalf("status --json candidates: %+v", fr.Candidates)
	}
	got := fr.Candidates[0]
	if got.ID != c.ID || got.Member != "self" || got.Workflow != "release" || got.Station != c.Station || got.State != "held" ||
		len(got.Stories) != 1 || got.Stories[0] != a || got.Revision != c.Train.Revision || got.Obligation != c.Hold.Obligation || got.Reason == "" {
		t.Fatalf("status --json candidate: %+v", got)
	}
}
