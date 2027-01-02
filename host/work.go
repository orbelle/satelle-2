package host

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

type place struct {
	tree
	id         string
	name       string
	repository Repository
}

func (p place) branch() string { return "satelle/" + p.id }

func (p place) base() string { return "refs/satelle/base/" + p.id }

func (p place) start(visit int) string { return fmt.Sprintf("refs/satelle/start/%s/%d", p.id, visit) }

func (p place) stored() tree {
	p.dir = p.gitDir
	return p.tree
}

func (p place) hasCommits() bool { return p.repository.Path != "" }

func (f *Factory) target(id string) (string, error) {
	it, err := f.item(id)
	if err != nil || it.Repository != "" || it.Queue == "" {
		return it.Repository, err
	}
	if name, ok := f.targets.Load(id); ok {
		return name.(string), nil
	}
	events, err := f.store.about(id)
	if err != nil {
		return "", err
	}
	var targets []string
	for _, e := range events {
		if e.Operation != engine.OpCreated && e.Operation != engine.OpTried {
			continue
		}
		var c engine.Created
		if err := json.Unmarshal([]byte(e.Evidence), &c); err != nil {
			return "", err
		}
		for _, carried := range c.Carries {
			name, err := f.target(carried.Item)
			if err != nil {
				return "", err
			}
			if !slices.Contains(targets, name) {
				targets = append(targets, name)
			}
		}
	}
	if len(targets) != 1 {
		return "", fmt.Errorf("%s carries items of more than one repository (%s), and it works in one", id, strings.Join(targets, ", "))
	}
	f.targets.Store(id, targets[0])
	return targets[0], nil
}

func (f *Factory) place(ctx context.Context, id string) (place, error) {
	p, err := f.placeOf(id)
	if err != nil || p.name == "" {
		return p, err
	}
	c, err := f.Config(ctx)
	if err != nil {
		return p, err
	}
	return f.placeBy(id, c)
}

func (f *Factory) placeOf(id string) (place, error) {
	name, err := f.target(id)
	if err != nil {
		return place{}, err
	}
	p := place{id: id, name: name, tree: tree{dir: f.workDir(id), ceiling: f.runtime("work")}}
	if name == "" {
		p.gitDir = f.runtime("files", id+".git")
	}
	return p, nil
}

func (f *Factory) placeBy(id string, c Config) (place, error) {
	p, err := f.placeOf(id)
	if err != nil || p.name == "" {
		return p, err
	}
	var ok bool
	if p.repository, ok = c.Repositories[p.name]; !ok {
		return p, fmt.Errorf("%s targets repository %s, and %s does not hold it", id, p.name, configFile)
	}
	it, err := f.item(id)
	if err != nil {
		return p, err
	}
	p.repository.home = p.repository.Branch
	if it.Branch != nil {
		p.repository.Branch = it.Branch.Name
	}
	return p, nil
}

func (f *Factory) workDir(id string) string { return f.runtime("work", id) }

func (f *Factory) noFiles(ctx context.Context) (string, error) {
	if known := f.empty.Load(); known != nil {
		return *known, nil
	}
	id, err := f.tree().line(ctx, "hash-object", "-t", "tree", "--stdin")
	if err == nil {
		f.empty.Store(&id)
	}
	return id, err
}

func (f *Factory) hasWork(ctx context.Context, p place, revision string) error {
	at := p.stored()
	if p.hasCommits() {
		at = p.repository.tree()
	}
	there := p.hasCommits() || exists(p.gitDir)
	if revision != "" && !there {
		none, err := f.noFiles(ctx)
		if err != nil || revision == none {
			return err
		}
	}
	if revision == "" || there && f.gitSaid.holds(at, revision, func() bool {
		_, err := at.git(ctx, "cat-file", "-e", revision)
		return err == nil
	}) {
		return nil
	}
	return fmt.Errorf("the work of %s is at %s, which this machine does not hold: fetch it from the machine that did the work", p.id, revision)
}

func (f *Factory) made(ctx context.Context, id string) (place, error) {
	p, err := f.place(ctx, id)
	if err != nil {
		return p, err
	}
	if !p.hasCommits() && !p.ready() {
		it, err := f.item(id)
		if err != nil {
			return p, err
		}
		if err := f.fetchFiles(ctx, p, it.Revision.ID); err != nil && !exists(p.dir) {
			return p, err
		}
	}
	f.making.Lock()
	defer f.making.Unlock()
	if p.ready() {
		return p, nil
	}
	err = f.makes(ctx, p)
	if p.hasCommits() {
		f.notes(ctx, worktreeOf(id, p.name), stuck{item: id, name: p.name, repository: p.repository, try: func(ctx context.Context) error {
			_, err := f.made(ctx, id)
			if err == nil {
				f.takesAgain(id)
			}
			return err
		}}, err)
	}
	return p, err
}

func (p place) ready() bool {
	was, err := os.ReadFile(p.dir + ".ready")
	return err == nil && exists(p.dir) && string(was) == p.name+"\n"
}

func (f *Factory) makes(ctx context.Context, p place) error {
	l, err := f.awaitMaking(ctx)
	if err != nil {
		return err
	}
	defer l.release()
	if err := l.clear(ctx); err != nil || p.ready() {
		return err
	}
	ready := p.dir + ".ready"
	if was, err := os.ReadFile(ready); err == nil && exists(p.dir) {
		if len(was) == 0 {
			if right, err := p.settled(ctx); err != nil {
				return err
			} else if right {
				return writeFile(ready, p.name+"\n")
			}
		}
		if err := f.unmake(ctx, p); err != nil {
			return err
		}
	}
	if !p.hasCommits() {
		if err := os.MkdirAll(p.dir, 0o755); err != nil {
			return err
		}
		if err := f.stores(ctx, p.tree); err != nil {
			return err
		}
		if err := f.refills(ctx, p); err != nil {
			return err
		}
		return writeFile(ready, p.name+"\n")
	}
	if err := os.Remove(ready); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(p.dir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.dir), 0o755); err != nil {
		return err
	}
	it, err := f.item(p.id)
	if err != nil {
		return err
	}
	if err := f.hasWork(ctx, p, it.Revision.ID); err != nil {
		return err
	}
	child := p.repository.tree()
	tip, err := p.tip(ctx)
	if err != nil {
		return err
	}
	crosses := !p.follows(ctx)
	if child.ref(ctx, p.base()) == "" {
		if crosses {
			if err := p.follow(ctx); err != nil {
				return err
			}
		}
		if _, err := child.git(ctx, "update-ref", p.base(), tip); err != nil {
			return err
		}
		crosses = false
	}
	if child.ref(ctx, "refs/heads/"+p.branch()) == "" {
		if _, err := child.git(ctx, "branch", "--no-track", p.branch(), cmp.Or(it.Revision.ID, p.base())); err != nil {
			return err
		}
	} else if it.Revision.ID != "" {
		if err := f.branchTo(ctx, child, p, it.Revision.ID); err != nil {
			return err
		}
	}
	if err := l.write(making{Story: p.id, Repository: p.name, Path: p.repository.Path, Since: time.Now().UTC()}); err != nil {
		return err
	}
	child.holds = l.file
	if _, err := child.git(ctx, "worktree", "add", "--quiet", "--force", "--force", p.dir, p.branch()); err != nil {
		return errors.Join(err, l.clear(context.WithoutCancel(ctx)))
	}
	if it.Revision.ID != "" {
		if err := p.rebase(ctx, it.Revision.Base); err != nil {
			return err
		}
		if crosses {
			if err := p.crosses(ctx); err != nil {
				return err
			}
		}
		if err := f.marksMade(ctx, p, it.Revision.ID); err != nil {
			return err
		}
	}
	if err := writeFile(ready, p.name+"\n"); err != nil {
		return err
	}
	return l.empty()
}

func (f *Factory) marksMade(ctx context.Context, p place, revision string) error {
	return f.mark(ctx, p, f.lastAt(ctx, p), aligned{revision, f.settled(p.id)}, true)
}

func (f *Factory) branchTo(ctx context.Context, t tree, p place, to string) error {
	branch := "refs/heads/" + p.branch()
	at := t.commit(ctx, branch)
	if at == to {
		return ctx.Err()
	}
	if at != "" {
		if err := errors.Join(f.keepsTips(ctx, t, p, []string{at}, to), t.drop(ctx, "refs/satelle/start/"+p.id+"/")); err != nil {
			return err
		}
	}
	_, err := t.git(ctx, "update-ref", branch, to)
	return err
}

func (p place) tip(ctx context.Context) (string, error) {
	local := "refs/heads/" + p.repository.Branch
	tip := p.repository.tree().commit(ctx, local)
	if tip == "" && p.repository.Branch != p.repository.preferred() {
		if remote, alone := p.repository.remote(ctx); alone == nil {
			if err := p.repository.latest(ctx, remote, local); err != nil {
				return "", fmt.Errorf("branch %s of %s cannot be fetched: %w", p.repository.Branch, p.repository.Path, err)
			}
			tip = p.repository.tree().commit(ctx, local)
		}
	}
	if tip == "" {
		return "", fmt.Errorf("%s has no branch %s to start from", p.repository.Path, p.repository.Branch)
	}
	return tip, nil
}

func (f *Factory) code(ctx context.Context, a engine.Action) (string, error) {
	p, err := f.place(ctx, a.Item)
	if err != nil || !p.hasCommits() {
		return a.Revision.ID, err
	}
	return p.tip(ctx)
}

func (p place) settled(ctx context.Context) (bool, error) {
	if !p.hasCommits() {
		return true, nil
	}
	want, err := p.repository.tree().shared(ctx)
	if err != nil {
		return false, err
	}
	is, _ := p.shared(ctx)
	return is == want, ctx.Err()
}

func (f *Factory) unmake(ctx context.Context, p place) error {
	f.at.Delete(p.id)
	f.seen.Delete(p.id)
	if old, err := p.shared(ctx); err == nil {
		if _, err := (tree{dir: old}).git(ctx, "worktree", "remove", "--force", p.dir); err == nil {
			return nil
		}
	}
	return os.RemoveAll(p.dir)
}

type look struct {
	head, tip string
	revision  engine.Revision
	on        basis
}

func (f *Factory) Revision(ctx context.Context, id string) (engine.Revision, error) {
	r, err := f.look(ctx, id, false)
	return r, Veiled(err)
}

func (f *Factory) look(ctx context.Context, id string, own bool) (engine.Revision, error) {
	p, err := f.place(ctx, id)
	if err != nil {
		return engine.Revision{}, err
	}
	defer f.steady(id)()
	it, err := f.item(id)
	if err != nil {
		return engine.Revision{}, err
	}
	if !p.ready() {
		return f.atRest(ctx, p, it.Revision)
	}
	missing := f.hasWork(ctx, p, it.Revision.ID)
	if missing != nil && p.hasCommits() {
		return engine.Revision{}, missing
	}
	on, known := f.basis(p, it.Revision)
	if last, ok := f.seen.Load(id); ok && known && missing == nil && last.(look).on == on {
		return last.(look).revision, nil
	}
	if err := f.align(ctx, p, it.Revision, false, false, own); err != nil {
		return engine.Revision{}, err
	}
	if !p.hasCommits() {
		files, err := f.filesAt(ctx, p, it.Revision, false, own)
		if err != nil {
			return engine.Revision{}, err
		}
		list, err := p.git(ctx, "ls-tree", "-r", "-z", files)
		r := engine.Revision{ID: files, Paths: []string{}}
		for _, line := range names(list) {
			about, path, _ := strings.Cut(line, "\t")
			of := strings.Fields(about)
			r.Paths = append(r.Paths, path)
			r.Files = append(r.Files, engine.FileChange{To: of[2], Patch: of[0] + " " + of[2]})
		}
		if at, _ := f.at.Load(id); err == nil && known && files == it.Revision.ID && at == (aligned{files, on.settled}) {
			f.seen.Store(id, look{revision: r, on: on})
		}
		return r, err
	}
	out, err := p.git(ctx, "rev-parse", "HEAD", p.onto(ctx), p.base())
	if err != nil {
		return engine.Revision{}, err
	}
	ids := strings.Fields(out)
	head, tip, base := ids[0], ids[1], ids[2]
	keep := func(r engine.Revision) (engine.Revision, error) {
		if own {
			return r, nil
		}
		at, _ := f.at.Load(id)
		if now, ok := f.basis(p, it.Revision); !known || !ok || now != on || head == it.Revision.ID && at != (aligned{head, on.settled}) {
			on = basis{}
		}
		f.seen.Store(id, look{head, tip, r, on})
		return r, nil
	}
	if last, ok := f.seen.Load(id); ok && last.(look).head == head && last.(look).tip == tip {
		return keep(last.(look).revision)
	}
	shared, err := p.line(ctx, "merge-base", head, tip)
	if err == nil && shared != base {
		astray := !p.within(ctx, base, head)
		ahead := shared != head && !(f.role.many() && p.within(ctx, shared, base))
		if astray || ahead {
			if _, err := p.git(ctx, "update-ref", p.base(), shared); err != nil {
				return engine.Revision{}, err
			}
			base = shared
		}
	}
	r := engine.Revision{ID: head, Base: base}
	diff, err := p.diff(ctx, base, head)
	if err != nil {
		return r, err
	}
	r.Change = digest(diff)
	list, err := p.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", base, head)
	if err != nil {
		return r, err
	}
	r.Paths = names(list)
	r.Files = byPath(diff, len(r.Paths))
	return keep(r)
}

func (f *Factory) atRest(ctx context.Context, p place, r engine.Revision) (engine.Revision, error) {
	if r.ID != "" {
		return r, nil
	}
	if !p.hasCommits() {
		none, err := f.noFiles(ctx)
		return engine.Revision{ID: none, Paths: []string{}}, err
	}
	tip, err := p.tip(ctx)
	return engine.Revision{ID: tip, Base: tip, Paths: []string{}}, err
}

func (t tree) within(ctx context.Context, older, newer string) bool {
	_, err := t.git(ctx, "merge-base", "--is-ancestor", older, newer)
	return err == nil
}

func (p place) files(ctx context.Context) (string, error) {
	if _, err := p.git(ctx, "add", "--all", "--force", "."); err != nil {
		return "", err
	}
	return p.line(ctx, "write-tree")
}

func (t tree) diff(ctx context.Context, base, head string, paths ...string) (string, error) {
	return t.git(ctx, append([]string{"diff-tree", "-r", "-p", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", base, head, "--"}, paths...)...)
}

var (
	movesWithTheBase = regexp.MustCompile(`(?m)^(index [0-9a-f]+\.\.[0-9a-f]+|@@ -[0-9,]+ \+[0-9,]+ @@.*)`)
	blobs            = regexp.MustCompile(`(?m)^index ([0-9a-f]+)\.\.([0-9a-f]+)`)
	fileStarts       = regexp.MustCompile(`(?m)^diff --git .*$`)
)

func (t tree) change(ctx context.Context, base, head string, paths ...string) (string, error) {
	diff, err := t.diff(ctx, base, head, paths...)
	return digest(diff), err
}

func digest(diff string) string {
	if diff == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(movesWithTheBase.ReplaceAllString(diff, "")))
	return hex.EncodeToString(sum[:])
}

func byPath(diff string, count int) (files []engine.FileChange) {
	starts := fileStarts.FindAllStringIndex(diff, -1)
	for i := 0; i < len(starts); {
		from, header := starts[i][0], diff[starts[i][0]:starts[i][1]]
		for i++; i < len(starts) && diff[starts[i][0]:starts[i][1]] == header; i++ {
		}
		to := len(diff)
		if i < len(starts) {
			to = starts[i][0]
		}
		file := engine.FileChange{Patch: digest(diff[from:to])}
		if found := blobs.FindAllStringSubmatch(diff[from:to], -1); len(found) != 0 {
			file.From, file.To = found[0][1], found[len(found)-1][2]
		}
		files = append(files, file)
	}
	if len(files) != count {
		return nil
	}
	return files
}

func (p place) restore(ctx context.Context) error {
	if !p.hasCommits() {
		return nil
	}
	if err := p.unlock(ctx); err != nil {
		return err
	}
	if _, err := p.git(ctx, "reset", "--quiet", "--hard"); err != nil {
		return err
	}
	_, err := p.git(ctx, "clean", "--quiet", "-d", "--force", "--force")
	return err
}

func (p place) unlock(ctx context.Context) error {
	lock, err := p.line(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
	if err == nil {
		err = os.RemoveAll(lock)
	}
	return err
}

func (p place) begin(ctx context.Context, start, revision string) error {
	if p.ref(ctx, start) != "" {
		return nil
	}
	_, err := p.git(ctx, "update-ref", start, revision)
	return err
}

func (p place) taken(ctx context.Context, start string) (from string, clashes []string, err error) {
	local, err := p.tip(ctx)
	if err != nil {
		return "", nil, err
	}
	sides := []string{"HEAD"}
	if merging := p.commit(ctx, "MERGE_HEAD"); merging != "" {
		sides = append(sides, merging)
	}
	came := ""
	for _, tip := range []string{p.onto(ctx), local} {
		at, err := p.line(ctx, append([]string{"merge-base", tip}, sides...)...)
		if err == nil && (came == "" || p.within(ctx, came, at)) {
			came = at
		}
	}
	if came == "" || p.within(ctx, came, start) {
		return start, nil, nil
	}
	out, err := p.feed(ctx, start+" "+came+"\n", "merge-tree", "--stdin", "--name-only", "--no-messages")
	if err != nil {
		return "", nil, err
	}
	merged := names(out)
	if len(merged) < 2 {
		return "", nil, fmt.Errorf("git merge-tree in %s gave no tree: %q", p.dir, out)
	}
	return merged[1], merged[2:], nil
}

func (p place) back(ctx context.Context, start string) error {
	base, err := p.line(ctx, "merge-base", start, p.onto(ctx))
	if err != nil {
		return err
	}
	for _, args := range [][]string{{"reset", "--quiet", "--hard", start}, {"clean", "--quiet", "-d", "--force", "--force"},
		{"update-ref", p.base(), base}, {"update-ref", "-d", start}} {
		if _, err := p.git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (p place) keep(ctx context.Context, start string, writes []string, message string) (outside, clashed []string, err error) {
	from := start
	if p.hasCommits() {
		if _, err := p.git(ctx, "symbolic-ref", "HEAD", "refs/heads/"+p.branch()); err != nil {
			return nil, nil, err
		}
		if _, err := p.git(ctx, "add", "--all", "."); err != nil {
			return nil, nil, err
		}
		if from, clashed, err = p.taken(ctx, start); err != nil {
			return nil, nil, err
		}
		clashed = slices.DeleteFunc(clashed, func(name string) bool { return covers(writes, name) })
		if len(clashed) != 0 {
			return nil, clashed, p.back(ctx, start)
		}
	} else if _, err := p.files(ctx); err != nil {
		return nil, nil, err
	}
	list, err := p.git(ctx, "diff-index", "--cached", "-r", "-z", "--name-only", "--no-renames", from)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range names(list) {
		if !covers(writes, name) {
			outside = append(outside, name)
		}
	}
	if len(outside) != 0 {
		if _, err := p.feed(ctx, strings.Join(outside, "\x00"), "--literal-pathspecs", "restore", "--source="+from, "--staged", "--worktree",
			"--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return outside, nil, err
		}
	}
	if p.hasCommits() {
		changed, err := p.git(ctx, "diff-index", "--cached", "--name-only", "HEAD")
		if err != nil {
			return outside, nil, err
		}
		if changed != "" {
			if _, err := p.feed(ctx, message, "-c", "user.name=Satelle", "-c", "user.email=satelle@localhost",
				"commit", "--quiet", "--no-verify", "--cleanup=verbatim", "--file=-"); err != nil {
				return outside, nil, err
			}
		}
	}
	_, err = p.git(ctx, "update-ref", "-d", start)
	return outside, nil, err
}

var globs = strings.NewReplacer(`\*\*/`, `(.*/)?`, `\*\*`, `.*`, `\*`, `[^/]*`, `\?`, `[^/]`)

func covers(patterns []string, path string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		glob := globs.Replace(regexp.QuoteMeta(pattern))
		return regexp.MustCompile("(?s)^" + glob + "(/.*)?$").MatchString(path)
	})
}
