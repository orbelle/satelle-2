package work_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func this(t *testing.T, hosts []cloud.Host) cloud.Host {
	t.Helper()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })
	if i < 0 {
		t.Fatalf("this host is not among %+v", hosts)
	}
	return hosts[i]
}

func TestAnAppliedCommitIsFetchedAtAStartAfterASignInAndWhileItRuns(t *testing.T) {
	testutil.Beside(t)
	for name, tells := range map[string]func(b *hosttest.Member, apply func()){
		"at a start": func(b *hosttest.Member, apply func()) {
			apply()
			b.ServeNow()
		},
		"after a sign-in": func(b *hosttest.Member, apply func()) {
			file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "satelle", "sign-ins", url.PathEscape(b.Server)+".json")
			hosttest.Must(b.T, os.Rename(file, file+".away"))
			b.ServeNow()
			b.Says("the hub does not say which machine is prime")
			apply()
			hosttest.Must(b.T, os.Rename(file+".away", file))
		},
		"while it runs": func(b *hosttest.Member, apply func()) {
			b.ServeNow()
			b.Says("and this machine stands by")
			apply()
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			a, b := s.Pair()
			hosttest.Git(t, b.Root, "remote", "set-branches", "origin", "main")
			a.ServeNow()
			a.Says("this machine is prime under number")
			var commit string
			tells(b, func() {
				hosttest.Git(t, a.Root, "checkout", "--quiet", "-b", "side")
				commit = a.Again()
				hosttest.Git(t, a.Root, "commit", "--quiet", "--allow-empty", "-m", "Later")
				a.Until("it is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
			})
			b.Until("the commit is there", func() bool { return b.Tree().Commit(t.Context(), commit) != "" })
			b.Until("and it takes work", func() bool {
				i := slices.IndexFunc(a.Role.Known(), func(h cloud.Host) bool { return !h.This })
				if i < 0 {
					return false
				}
				_, ok := factory.Offered(a.Role.Known()[i])
				source, _ := b.Source()
				return ok && source == commit && a.Role.Known()[i].Serves
			})
			if said := b.Said.String(); strings.Contains(said, "Not a valid object name") {
				t.Errorf("AC1: it used the commit before it had it:\n%s", said)
			}
		})
	}
}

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

func TestACommitThatCannotBeHadIsTriedWithGrowingPausesAndSaidOnce(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	bare := fl.Frozen(b)
	tries, pack := filepath.Join(fl.Folder, "tries"), filepath.Join(fl.Folder, "pack")
	hosttest.Write(t, pack, fmt.Sprintf("#!/bin/sh\ndate +%%s >> %[1]s\nn=$(($(wc -l < %[1]s)))\ncase $n in 2 | 3) while [ ! -e %[2]s-$n ]; do sleep 0.1; done ;; esac\nexec git upload-pack \"$@\"\n", tries, pack))
	hosttest.Must(t, os.Chmod(pack, 0o755))
	hosttest.Git(t, b.Root, "config", "remote.origin.uploadpack", pack)
	commit := a.Again()
	b.Says("the applied commit " + commit)
	fl.Knows("the applied commit " + commit)
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	a.RaiseAt("sto_2")
	a.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, "m2: the applied commit "+commit+" is not in "+b.Root)
	var at []int
	var pauses []time.Duration
	for n := 2; n <= 3; n++ {
		b.Until(fmt.Sprintf("it tried %d times", n), func() bool {
			at = nil
			data, _ := os.ReadFile(tries)
			for _, one := range strings.Fields(string(data)) {
				n, err := strconv.Atoi(one)
				hosttest.Must(t, err)
				at = append(at, n)
			}
			return len(at) == n
		})
		pauses = append(pauses, b.Pause())
		hosttest.Write(t, fmt.Sprintf("%s-%d", pack, n), "")
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second}; !slices.Equal(pauses, want) {
		t.Errorf("AC3: the pauses do not grow as %v: %v, with tries at %v", want, pauses, at)
	}
	for i, pause := range pauses {
		if waited := time.Duration(at[i+1]-at[i]) * time.Second; waited < pause {
			t.Errorf("AC3: it tried again after %s, and not after its pause: %v, with tries at %v", waited, pauses, at)
		}
	}
	lines := slices.DeleteFunc(strings.Split(b.Said.String(), "\n"), func(l string) bool { return !strings.Contains(l, commit) })
	if len(lines) != 1 || !strings.HasSuffix(lines[0], "this mends it: git -C "+b.Root+" fetch --no-tags --refmap= origin '+refs/heads/*:refs/satelle/remote/*'") {
		t.Errorf("AC3: it says %d lines:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if strings.Contains(b.Said.String(), "Not a valid object name") {
		t.Errorf("AC3: it used a commit that it has not got:\n%s", b.Said.String())
	}
	if did := append(a.Did("sto_1", engine.OpStarted), a.Did("sto_2", engine.OpStarted)...); len(did) != 1 || did[0].Worker != "host 1" {
		t.Errorf("AC3: work was given out as %+v", did)
	}
	hosttest.Git(t, a.Root, "push", "--quiet", bare, "main")
	b.Hasten()
	a.Until("the other host takes the second", func() bool { return a.Runs("sto_2") == "host 2" })
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
		a.Until(id+" ends", func() bool { return a.Ended(id) })
	}
}

func TestAHostWithoutTheAppliedCommitOffersNoRoomAndSaysWhy(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Frozen(b)
	commit := a.Again()
	reason := "the applied commit " + commit + " is not in " + b.Root + ", and this machine cannot work until it is"
	fl.Knows(reason)
	a.RaiseAt("sto_1")
	a.RaiseAt("sto_2")
	b.Until("it has the ledger", func() bool { _, err := b.Item("sto_2"); return err == nil })
	shows := func() {
		t.Helper()
		now, err := b.Status(t.Context())
		hosttest.Must(t, err)
		me := this(t, now.Joined.Hosts)
		if _, room := factory.Offered(me); room || !strings.Contains(me.Cannot(), reason) || now.Items != 0 || now.Name != "trial" || len(now.Person) != 0 {
			t.Errorf("AC4: status shows %d items, %+v for a person, and of this host %s", now.Items, now.Person, offertest.Text(me.Offer))
		}
	}
	shows()
	with := cloud.Host{Offer: b.OfferWith(t.Context(), &factory.OfAside{File: "aside", Results: []factory.Outcome{{Item: "sto_1"}}})}
	if !strings.Contains(with.Cannot(), reason) || len(share.ResultsOf(with, "aside")) != 1 {
		t.Errorf("AC3: a host that cannot work offers what was set aside as %s", offertest.Text(with.Offer))
	}
	b.Stop()
	cloudtest.Exec(t, s.Owner, `UPDATE cloud.hosts SET offer = '{"items":1}' WHERE host = 2`)
	shows()
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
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
