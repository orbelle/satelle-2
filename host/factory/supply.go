package factory

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	Rarest   = 5 * time.Minute
	Branches = "+refs/heads/*:refs/satelle/remote/*"
)

type supplied struct {
	Mu     sync.Mutex
	Commit string
	Err    error
	Next   time.Time
	Pause  time.Duration
}

func Longer(pause time.Duration) time.Duration { return min(max(2*pause, Again), Rarest) }

func (f *Factory) Remote(ctx context.Context) (string, error) {
	branch, _ := f.Tree().Line(ctx, "symbolic-ref", "--short", "HEAD")
	name, err := Repository{Path: f.Root, Branch: branch}.Remote(ctx)
	if err != nil {
		if origin, none := (Repository{Path: f.Root}).Remote(ctx); none == nil {
			return origin, nil
		}
	}
	return name, err
}

func (f *Factory) mends(ctx context.Context) string {
	remote, err := f.Remote(ctx)
	if err != nil {
		return "git -C " + f.Root + " remote add origin URL"
	}
	return "git -C " + f.Root + " fetch --no-tags --refmap= " + remote + " '" + Branches + "'"
}

func (f *Factory) missing(ctx context.Context, commit string, cause error) error {
	why := ""
	if cause != nil {
		why = ": " + cause.Error()
	}
	what, cannot := "the applied commit", "work"
	if source, _ := f.Source(); source != commit {
		what, cannot = "commit", "take what is on it"
	}
	text := fmt.Sprintf("%s %s is not in %s, and this machine cannot %s until it is%s; this mends it: %s", what, commit, f.Root, cannot, why, f.mends(ctx))
	return fmt.Errorf("%s", Veil(strings.Join(strings.Fields(text), " ")))
}

func (f *Factory) holdsCommit(ctx context.Context, commit string) bool {
	return f.gitSaid.holds(f.Tree(), commit, func() bool { return f.Tree().Commit(ctx, commit) != "" })
}

func (f *Factory) HoldCommit(ctx context.Context, commit string) error {
	if commit == "" || f.holdsCommit(ctx, commit) {
		return nil
	}
	remote, err := f.Remote(ctx)
	if err == nil {
		fetching, cancel := context.WithTimeout(ctx, Bringing)
		defer cancel()
		_, err = f.Tree().Git(fetching, "fetch", "--quiet", "--keep", "--prune", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", remote, Branches)
		if f.Tree().Commit(ctx, commit) != "" {
			f.KeepCommit(ctx, commit)
			return nil
		}
		if err == nil {
			err = fmt.Errorf("no branch of %s holds it, so push it first, from the machine that has it", remote)
		}
	}
	return f.missing(ctx, commit, err)
}

func (f *Factory) Lacks(ctx context.Context) error {
	if j, err := f.Membership(); j == nil || err != nil {
		return nil
	}
	source, err := f.Source()
	if err != nil {
		return nil
	}
	return f.LacksAt(ctx, source)
}

func (f *Factory) LacksAt(ctx context.Context, source string) error {
	if f.holdsCommit(ctx, source) || ctx.Err() != nil {
		return nil
	}
	s := &f.Supplied
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Commit == source && s.Err != nil {
		return s.Err
	}
	return f.missing(ctx, source, nil)
}

func AddressAt(ctx context.Context, root string) string {
	branch, _ := Tree{Dir: root}.Line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	r := Repository{Path: root, Branch: branch}
	remote, err := r.Remote(ctx)
	if err != nil {
		return ""
	}
	url, err := r.Tree().Line(ctx, "remote", "get-url", remote)
	if err != nil || Plain("the repository", url) != nil {
		return ""
	}
	return url
}

func WebOf(address, commit string) string {
	u, err := url.Parse(address)
	if signIn, rest, found := strings.Cut(address, "@"); found && !strings.Contains(address, "://") {
		host, path, _ := strings.Cut(rest, ":")
		if strings.HasPrefix(path, "/") {
			return ""
		}
		u, err = url.Parse("ssh://" + signIn + "@" + host + "/" + path)
	}
	if err != nil || u.Hostname() == "" {
		return ""
	}
	path := strings.TrimSuffix(strings.TrimSuffix(u.EscapedPath(), "/"), ".git")
	if strings.Trim(path, "/") == "" {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		return u.Scheme + "://" + u.Host + path + "/commit/" + commit
	case "ssh":
		if u.User.Username() == "git" && strings.Contains(u.Hostname(), ".") {
			return "https://" + u.Hostname() + path + "/commit/" + commit
		}
	}
	return ""
}
