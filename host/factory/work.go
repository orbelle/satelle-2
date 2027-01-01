package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

type Place struct {
	Tree
	ID         string
	Name       string
	Repository Repository
}

func (p Place) Branch() string { return "satelle/" + p.ID }

func (p Place) Base() string { return "refs/satelle/base/" + p.ID }

func (p Place) Start(visit int) string { return fmt.Sprintf("refs/satelle/start/%s/%d", p.ID, visit) }

func (p Place) Stored() Tree {
	p.Dir = p.GitDir
	return p.Tree
}

func (p Place) HasCommits() bool { return p.Repository.Path != "" }

func (f *Factory) Target(id string) (string, error) {
	it, err := f.Item(id)
	if err != nil || it.Repository != "" || it.Queue == "" {
		return it.Repository, err
	}
	if name, ok := f.targets.Load(id); ok {
		return name.(string), nil
	}
	events, err := f.Store.About(id)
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
			name, err := f.Target(carried.Item)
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

func (f *Factory) Place(ctx context.Context, id string) (Place, error) {
	p, err := f.placeOf(id)
	if err != nil || p.Name == "" {
		return p, err
	}
	c, err := f.Config(ctx)
	if err != nil {
		return p, err
	}
	return f.PlaceBy(id, c)
}

func (f *Factory) placeOf(id string) (Place, error) {
	name, err := f.Target(id)
	if err != nil {
		return Place{}, err
	}
	p := Place{ID: id, Name: name, Tree: Tree{Dir: f.WorkDir(id), Ceiling: f.Runtime("work")}}
	if name == "" {
		p.GitDir = f.Runtime("files", id+".git")
	}
	return p, nil
}

func (f *Factory) PlaceBy(id string, c Config) (Place, error) {
	p, err := f.placeOf(id)
	if err != nil || p.Name == "" {
		return p, err
	}
	var ok bool
	if p.Repository, ok = c.Repositories[p.Name]; !ok {
		return p, fmt.Errorf("%s targets repository %s, and %s does not hold it", id, p.Name, ConfigFile)
	}
	it, err := f.Item(id)
	if err != nil {
		return p, err
	}
	p.Repository.home = p.Repository.Branch
	if it.Branch != nil {
		p.Repository.Branch = it.Branch.Name
	}
	return p, nil
}

func (f *Factory) WorkDir(id string) string { return f.Runtime("work", id) }

func (f *Factory) HasWork(ctx context.Context, p Place, revision string) error {
	at := p.Stored()
	if p.HasCommits() {
		at = p.Repository.Tree()
	}
	if revision == "" || f.gitSaid.holds(at, revision, func() bool {
		_, err := at.Git(ctx, "cat-file", "-e", revision)
		return err == nil
	}) {
		return nil
	}
	return fmt.Errorf("the work of %s is at %s, which this machine does not hold: fetch it from the machine that did the work", p.ID, revision)
}

func (p Place) Ready() bool {
	was, err := os.ReadFile(p.Dir + ".ready")
	return err == nil && Exists(p.Dir) && string(was) == p.Name+"\n"
}

func (p Place) Tip(ctx context.Context) (string, error) {
	local := "refs/heads/" + p.Repository.Branch
	tip := p.Repository.Tree().Commit(ctx, local)
	if tip == "" && p.Repository.Branch != p.Repository.Preferred() {
		if remote, alone := p.Repository.Remote(ctx); alone == nil {
			if err := p.Repository.Latest(ctx, remote, local); err != nil {
				return "", fmt.Errorf("branch %s of %s cannot be fetched: %w", p.Repository.Branch, p.Repository.Path, err)
			}
			tip = p.Repository.Tree().Commit(ctx, local)
		}
	}
	if tip == "" {
		return "", fmt.Errorf("%s has no branch %s to start from", p.Repository.Path, p.Repository.Branch)
	}
	return tip, nil
}

func (p Place) Settled(ctx context.Context) (bool, error) {
	if !p.HasCommits() {
		return true, nil
	}
	want, err := p.Repository.Tree().Shared(ctx)
	if err != nil {
		return false, err
	}
	is, _ := p.Shared(ctx)
	return is == want, ctx.Err()
}

func (t Tree) Within(ctx context.Context, older, newer string) bool {
	_, err := t.Git(ctx, "merge-base", "--is-ancestor", older, newer)
	return err == nil
}

func (p Place) Files(ctx context.Context) (string, error) {
	if _, err := p.Git(ctx, "add", "--all", "--force", "."); err != nil {
		return "", err
	}
	return p.Line(ctx, "write-tree")
}

func (t Tree) Diff(ctx context.Context, base, head string, paths ...string) (string, error) {
	return t.Git(ctx, append([]string{"diff-tree", "-r", "-p", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", base, head, "--"}, paths...)...)
}

var movesWithTheBase = regexp.MustCompile(`(?m)^(index [0-9a-f]+\.\.[0-9a-f]+|@@ -[0-9,]+ \+[0-9,]+ @@.*)`)

func (t Tree) change(ctx context.Context, base, head string, paths ...string) (string, error) {
	diff, err := t.Diff(ctx, base, head, paths...)
	return Digest(diff), err
}

func Digest(diff string) string {
	if diff == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(movesWithTheBase.ReplaceAllString(diff, "")))
	return hex.EncodeToString(sum[:])
}

func (p Place) Restore(ctx context.Context) error {
	if !p.HasCommits() {
		return nil
	}
	if err := p.Unlock(ctx); err != nil {
		return err
	}
	if _, err := p.Git(ctx, "reset", "--quiet", "--hard"); err != nil {
		return err
	}
	_, err := p.Git(ctx, "clean", "--quiet", "-d", "--force", "--force")
	return err
}

func (p Place) Unlock(ctx context.Context) error {
	lock, err := p.Line(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
	if err == nil {
		err = os.RemoveAll(lock)
	}
	return err
}

func (p Place) Begin(ctx context.Context, start, revision string) error {
	if p.Ref(ctx, start) != "" {
		return nil
	}
	_, err := p.Git(ctx, "update-ref", start, revision)
	return err
}

func (p Place) taken(ctx context.Context, start string) (from string, clashes []string, err error) {
	local, err := p.Tip(ctx)
	if err != nil {
		return "", nil, err
	}
	sides := []string{"HEAD"}
	if merging := p.Commit(ctx, "MERGE_HEAD"); merging != "" {
		sides = append(sides, merging)
	}
	came := ""
	for _, tip := range []string{p.Onto(ctx), local} {
		at, err := p.Line(ctx, append([]string{"merge-base", tip}, sides...)...)
		if err == nil && (came == "" || p.Within(ctx, came, at)) {
			came = at
		}
	}
	if came == "" || p.Within(ctx, came, start) {
		return start, nil, nil
	}
	out, err := p.Feed(ctx, start+" "+came+"\n", "merge-tree", "--stdin", "--name-only", "--no-messages")
	if err != nil {
		return "", nil, err
	}
	merged := Names(out)
	if len(merged) < 2 {
		return "", nil, fmt.Errorf("git merge-tree in %s gave no tree: %q", p.Dir, out)
	}
	return merged[1], merged[2:], nil
}

func (p Place) Back(ctx context.Context, start string) error {
	base, err := p.Line(ctx, "merge-base", start, p.Onto(ctx))
	if err != nil {
		return err
	}
	for _, args := range [][]string{{"reset", "--quiet", "--hard", start}, {"clean", "--quiet", "-d", "--force", "--force"},
		{"update-ref", p.Base(), base}, {"update-ref", "-d", start}} {
		if _, err := p.Git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (p Place) Keep(ctx context.Context, start string, writes []string, message string) (outside, clashed []string, err error) {
	from := start
	if p.HasCommits() {
		if _, err := p.Git(ctx, "symbolic-ref", "HEAD", "refs/heads/"+p.Branch()); err != nil {
			return nil, nil, err
		}
		if _, err := p.Git(ctx, "add", "--all", "."); err != nil {
			return nil, nil, err
		}
		if from, clashed, err = p.taken(ctx, start); err != nil {
			return nil, nil, err
		}
		clashed = slices.DeleteFunc(clashed, func(name string) bool { return Covers(writes, name) })
		if len(clashed) != 0 {
			return nil, clashed, p.Back(ctx, start)
		}
	} else if _, err := p.Files(ctx); err != nil {
		return nil, nil, err
	}
	list, err := p.Git(ctx, "diff-index", "--cached", "-r", "-z", "--name-only", "--no-renames", from)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range Names(list) {
		if !Covers(writes, name) {
			outside = append(outside, name)
		}
	}
	if len(outside) != 0 {
		if _, err := p.Feed(ctx, strings.Join(outside, "\x00"), "--literal-pathspecs", "restore", "--source="+from, "--staged", "--worktree",
			"--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return outside, nil, err
		}
	}
	if p.HasCommits() {
		changed, err := p.Git(ctx, "diff-index", "--cached", "--name-only", "HEAD")
		if err != nil {
			return outside, nil, err
		}
		if changed != "" {
			if _, err := p.Feed(ctx, message, "-c", "user.name=Satelle", "-c", "user.email=satelle@localhost",
				"commit", "--quiet", "--no-verify", "--cleanup=verbatim", "--file=-"); err != nil {
				return outside, nil, err
			}
		}
	}
	_, err = p.Git(ctx, "update-ref", "-d", start)
	return outside, nil, err
}

var globs = strings.NewReplacer(`\*\*/`, `(.*/)?`, `\*\*`, `.*`, `\*`, `[^/]*`, `\?`, `[^/]`)

func Covers(patterns []string, path string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		glob := globs.Replace(regexp.QuoteMeta(pattern))
		return regexp.MustCompile("(?s)^" + glob + "(/.*)?$").MatchString(path)
	})
}
