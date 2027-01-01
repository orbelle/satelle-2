package work

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Supply(ctx context.Context, tell func(string)) {
	if f.Lacks(ctx) == nil {
		return
	}
	source, err := f.Source()
	if err != nil {
		return
	}
	s := &f.Supplied
	s.Mu.Lock()
	if s.Commit != source {
		s.Commit, s.Err, s.Next, s.Pause = source, nil, time.Time{}, 0
	}
	early := time.Now().Before(s.Next)
	s.Mu.Unlock()
	if early {
		return
	}
	err = f.HoldCommit(ctx, source)
	if ctx.Err() != nil {
		return
	}
	s.Mu.Lock()
	if s.Err = err; err == nil {
		s.Next, s.Pause = time.Time{}, 0
	} else {
		s.Pause = factory.Longer(s.Pause)
		s.Next = time.Now().Add(s.Pause)
	}
	s.Mu.Unlock()
	if err != nil {
		tell(err.Error())
	}
	f.Share.Hurry.Store(true)
}

func (f *Factory) Address(ctx context.Context) string {
	branch, _ := f.Tree().Line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	r := factory.Repository{Path: f.Root, Branch: branch}
	remote, err := r.Remote(ctx)
	if err != nil {
		return ""
	}
	url, err := r.Tree().Line(ctx, "remote", "get-url", remote)
	if err != nil || factory.Plain("the factory", url) != nil {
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
