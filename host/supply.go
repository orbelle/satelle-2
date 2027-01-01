package host

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	rarest   = 5 * time.Minute
	branches = "+refs/heads/*:refs/satelle/remote/*"
)

type supplied struct {
	mu     sync.Mutex
	commit string
	err    error
	next   time.Time
	pause  time.Duration
}

func longer(pause time.Duration) time.Duration { return min(max(2*pause, again), rarest) }

func (f *Factory) remote(ctx context.Context) (string, error) {
	branch, _ := f.tree().line(ctx, "symbolic-ref", "--short", "HEAD")
	name, err := Repository{Path: f.Root, Branch: branch}.remote(ctx)
	if err != nil {
		if origin, none := (Repository{Path: f.Root}).remote(ctx); none == nil {
			return origin, nil
		}
	}
	return name, err
}

func (f *Factory) mends(ctx context.Context) string {
	remote, err := f.remote(ctx)
	if err != nil {
		return "git -C " + f.Root + " remote add origin URL"
	}
	return "git -C " + f.Root + " fetch --no-tags --refmap= " + remote + " '" + branches + "'"
}

func (f *Factory) missing(ctx context.Context, commit string, cause error) error {
	why := ""
	if cause != nil {
		why = ": " + cause.Error()
	}
	what, cannot := "the applied commit", "work"
	if source, _ := f.source(); source != commit {
		what, cannot = "commit", "take what is on it"
	}
	text := fmt.Sprintf("%s %s is not in %s, and this machine cannot %s until it is%s; this mends it: %s", what, commit, f.Root, cannot, why, f.mends(ctx))
	return fmt.Errorf("%s", veil(strings.Join(strings.Fields(text), " ")))
}

func (f *Factory) holdsCommit(ctx context.Context, commit string) bool {
	return f.gitSaid.holds(f.tree(), commit, func() bool { return f.tree().commit(ctx, commit) != "" })
}

func (f *Factory) hold(ctx context.Context, commit string) error {
	if commit == "" || f.holdsCommit(ctx, commit) {
		return nil
	}
	remote, err := f.remote(ctx)
	if err == nil {
		fetching, cancel := context.WithTimeout(ctx, bringing)
		defer cancel()
		_, err = f.tree().git(fetching, "fetch", "--quiet", "--keep", "--prune", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", remote, branches)
		if f.tree().commit(ctx, commit) != "" {
			f.keepCommit(ctx, commit)
			return nil
		}
		if err == nil {
			err = fmt.Errorf("no branch of %s holds it, so push it first, from the machine that has it", remote)
		}
	}
	return f.missing(ctx, commit, err)
}

func (f *Factory) lacks(ctx context.Context) error {
	if j, err := f.joined(); j == nil || err != nil {
		return nil
	}
	source, err := f.source()
	if err != nil {
		return nil
	}
	return f.lacksAt(ctx, source)
}

func (f *Factory) lacksAt(ctx context.Context, source string) error {
	if f.holdsCommit(ctx, source) || ctx.Err() != nil {
		return nil
	}
	s := &f.supplied
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commit == source && s.err != nil {
		return s.err
	}
	return f.missing(ctx, source, nil)
}

func (f *Factory) supply(ctx context.Context, tell func(string)) {
	if f.lacks(ctx) == nil {
		return
	}
	source, err := f.source()
	if err != nil {
		return
	}
	s := &f.supplied
	s.mu.Lock()
	if s.commit != source {
		s.commit, s.err, s.next, s.pause = source, nil, time.Time{}, 0
	}
	early := time.Now().Before(s.next)
	s.mu.Unlock()
	if early {
		return
	}
	err = f.hold(ctx, source)
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	if s.err = err; err == nil {
		s.next, s.pause = time.Time{}, 0
	} else {
		s.pause = longer(s.pause)
		s.next = time.Now().Add(s.pause)
	}
	s.mu.Unlock()
	if err != nil {
		tell(err.Error())
	}
	f.share.hurry.Store(true)
}

func (f *Factory) address(ctx context.Context) string { return addressAt(ctx, f.Root) }

func addressAt(ctx context.Context, root string) string {
	branch, _ := tree{dir: root}.line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	r := Repository{Path: root, Branch: branch}
	remote, err := r.remote(ctx)
	if err != nil {
		return ""
	}
	url, err := r.tree().line(ctx, "remote", "get-url", remote)
	if err != nil || plain("the repository", url) != nil {
		return ""
	}
	return url
}

func webOf(address, commit string) string {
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
