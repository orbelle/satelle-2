package factory_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAFetchThatLosesTheRefsToAnotherFetchStillBringsTheCommit(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	hosttest.Git(t, w.Root, "branch", "stale")
	c := w.Clone()
	hosttest.Git(t, c.Root, "fetch", "--quiet", "--refmap=", "origin", factory.Branches)
	held := hosttest.Git(t, c.Root, "rev-parse", "HEAD")
	next := func() string {
		hosttest.Git(t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Next")
		return hosttest.Git(t, w.Root, "rev-parse", "HEAD")
	}
	commit := next()
	hosttest.Git(t, w.Root, "branch", "-D", "stale")

	free := hosttest.HoldsRefs(t, c.Root, "update refs/satelle/remote/main "+held, "delete refs/satelle/remote/stale")

	if c.Tree().Commit(t.Context(), commit) != "" {
		t.Fatal("the commit is there before it is fetched")
	}
	hosttest.Must(t, c.HoldCommit(t.Context(), commit))
	if c.Tree().Commit(t.Context(), commit) == "" || c.Tree().Ref(t.Context(), "refs/satelle/applied/"+commit) != commit {
		t.Error("AC1: the commit is not there, or nothing keeps it")
	}
	for _, name := range []string{"main", "stale"} {
		if c.Tree().Ref(t.Context(), "refs/satelle/remote/"+name) != held {
			t.Errorf("the other git did not hold %s", name)
		}
	}
	free()

	commit = next()
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if err := c.HoldCommit(t.Context(), commit); err != nil {
				t.Errorf("AC1: of several at once, one fails: %v", err)
			}
		})
	}
	all.Wait()
}

func TestFetchingTheAppliedCommitChangesNothingInTheCheckout(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	hosttest.Git(t, w.Root, "branch", "old")
	c := w.Clone()
	hosttest.Git(t, c.Root, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	hosttest.Git(t, c.Root, "branch", "old", "origin/old")
	hosttest.Git(t, c.Root, "worktree", "add", "--quiet", "-b", "beside", filepath.Join(filepath.Dir(c.Root), "beside"))
	changed, left := filepath.Join(c.Root, factory.Folder, "scripts", "small"), filepath.Join(c.Root, "left")
	hosttest.Write(t, changed, "changed here\n")
	hosttest.Write(t, left, "left here\n")
	hosttest.Git(t, w.Root, "checkout", "--quiet", "old")
	hosttest.Git(t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Ahead")
	hosttest.Git(t, w.Root, "tag", "new")
	commit := hosttest.Git(t, w.Root, "rev-parse", "HEAD")
	looks := func() string {
		refs := slices.DeleteFunc(strings.Split(hosttest.Git(t, c.Root, "for-each-ref"), "\n"), func(l string) bool { return strings.Contains(l, "\trefs/satelle/") })
		return strings.Join(append(refs, hosttest.Git(t, c.Root, "symbolic-ref", "HEAD"), hosttest.Git(t, c.Root, "rev-parse", "HEAD"), hosttest.Git(t, c.Root, "status", "--porcelain"), hosttest.Git(t, c.Root, "worktree", "list"),
			hosttest.Read(t, filepath.Dir(changed), "small"), hosttest.Read(t, c.Root, "left"), fmt.Sprint(factory.Exists(filepath.Join(c.Root, ".git", "FETCH_HEAD")))), "\n")
	}
	before := looks()
	hosttest.Must(t, c.HoldCommit(t.Context(), commit))
	if c.Tree().Commit(t.Context(), commit) == "" || c.Tree().Ref(t.Context(), "refs/satelle/applied/"+commit) != commit {
		t.Error("AC2: the commit is not there, or nothing keeps it")
	}
	if after := looks(); after != before {
		t.Errorf("AC2: before\n%s\nafter\n%s", before, after)
	}
}

func TestAnAppliedCommitThatIsLostIsMissedAtOnce(t *testing.T) {
	started := hosttest.CountsGit(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	source := hosttest.Git(t, w.Root, "rev-parse", "HEAD")
	testutil.Until(t, factory.FileTick, "a commit that is there is not asked for again", func() bool {
		started()
		hosttest.Must(t, w.LacksAt(t.Context(), source))
		return len(started()) == 0
	}, func() string { return "git is asked each time" })
	object := filepath.Join(w.Root, ".git", "objects", source[:2], source[2:])
	hosttest.Must(t, os.Rename(object, filepath.Join(t.TempDir(), "object")))
	before := time.Now().Add(-time.Hour)
	hosttest.Must(t, os.Chtimes(filepath.Dir(object), before, before))
	hosttest.Holds(t, w.LacksAt(t.Context(), source), source)
}

func TestACommitLinksOnlyWhereTheRepositoryHasAWebAddress(t *testing.T) {
	testutil.Beside(t)
	const page = "https://git.example.com/team/trial/commit/0123abcd"
	for address, want := range map[string]string{
		"https://git.example.com/team/trial.git":        page,
		"https://git.example.com/team/trial":            page,
		"https://git.example.com/team/trial/":           page,
		"http://git.example.com:8080/trial.git":         "http://git.example.com:8080/trial/commit/0123abcd",
		"git@git.example.com:team/trial.git":            page,
		"ssh://git@git.example.com/team/trial.git":      page,
		"ssh://git@git.example.com:2222/team/trial.git": page,
		"":                                "",
		"/srv/git/trial.git":              "",
		"../trial":                        "",
		"file:///srv/git/trial.git":       "",
		"ann@git.example.com:trial.git":   "",
		"ssh://ann@git.example.com/trial": "",
		"ssh://git.example.com/trial":     "",
		"git@git.example.com:/srv/trial":  "",
		"git@work:team/trial.git":         "",
		"ssh://git@work/team/trial.git":   "",
		"git.example.com:team/trial.git":  "",
	} {
		if got := factory.WebOf(address, "0123abcd"); got != want {
			t.Errorf("%q leads to %q, and not to %q", address, got, want)
		}
	}
}
