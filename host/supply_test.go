package host

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"os/exec"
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
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (m *member) hasten() {
	m.supplied.mu.Lock()
	defer m.supplied.mu.Unlock()
	m.supplied.next = m.supplied.next.Add(-rarest)
}

func (m *member) pause() time.Duration {
	m.supplied.mu.Lock()
	defer m.supplied.mu.Unlock()
	return m.supplied.pause
}

func (w *trial) again() string {
	w.t.Helper()
	write(w.t, filepath.Join(w.Root, folder, "scripts", "small"), "#!/bin/sh\necho it is still so\n")
	git(w.t, w.Root, "commit", "--quiet", "--all", "-m", "Again")
	w.apply()
	return git(w.t, w.Root, "rev-parse", "HEAD")
}

func (fl *fleet) frozen(m *member) (bare string) {
	fl.t.Helper()
	bare = filepath.Join(fl.t.TempDir(), "factory.git")
	git(fl.t, m.Root, "clone", "--quiet", "--bare", fl.hosts[0].Root, bare)
	git(fl.t, m.Root, "remote", "set-url", "origin", bare)
	return bare
}

func (fl *fleet) knows(reason string) {
	fl.t.Helper()
	a := fl.hosts[0]
	a.until("the prime knows that the other host cannot work", func() bool {
		return slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool {
			_, room := offered(h)
			return !h.This && !room && strings.Contains(h.Cannot(), reason)
		})
	})
}

func this(t *testing.T, hosts []cloud.Host) cloud.Host {
	t.Helper()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })
	if i < 0 {
		t.Fatalf("this host is not among %+v", hosts)
	}
	return hosts[i]
}

func TestAnAppliedCommitIsFetchedAtAStartAfterASignInAndWhileItRuns(t *testing.T) {
	t.Parallel()
	for name, tells := range map[string]func(b *member, apply func()){
		"at a start": func(b *member, apply func()) {
			apply()
			b.serve()
		},
		"after a sign-in": func(b *member, apply func()) {
			file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "satelle", "sign-ins", url.PathEscape(b.server)+".json")
			must(b.t, os.Rename(file, file+".away"))
			b.serve()
			b.says("the hub does not say which machine is prime")
			apply()
			must(b.t, os.Rename(file+".away", file))
		},
		"while it runs": func(b *member, apply func()) {
			b.serve()
			b.says("and this machine stands by")
			apply()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				a, b := s.pair()
				git(t, b.Root, "remote", "set-branches", "origin", "main")
				a.serve()
				a.says("this machine is prime under number")
				var commit string
				tells(b, func() {
					git(t, a.Root, "checkout", "--quiet", "-b", "side")
					commit = a.again()
					git(t, a.Root, "commit", "--quiet", "--allow-empty", "-m", "Later")
					a.until("it is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
				})
				b.until("the commit is there", func() bool { return b.tree().commit(t.Context(), commit) != "" })
				b.until("and it takes work", func() bool {
					i := slices.IndexFunc(a.role.known(), func(h cloud.Host) bool { return !h.This })
					if i < 0 {
						return false
					}
					_, ok := offered(a.role.known()[i])
					source, _ := b.source()
					return ok && source == commit && a.role.known()[i].Serves
				})
				if said := b.said.String(); strings.Contains(said, "Not a valid object name") {
					t.Errorf("AC1: it used the commit before it had it:\n%s", said)
				}
			})
		})
	}
}

func holdsRefs(t *testing.T, dir string, changes ...string) (free func()) {
	t.Helper()
	other := exec.Command("git", "-C", dir, "update-ref", "--stdin")
	tell, err := other.StdinPipe()
	must(t, err)
	heard, err := other.StdoutPipe()
	must(t, err)
	must(t, other.Start())
	end := sync.OnceValue(func() error {
		tell.Close()
		return other.Wait()
	})
	t.Cleanup(func() { end() })
	fmt.Fprintf(tell, "start\n%s\nprepare\n", strings.Join(changes, "\n"))
	for answers := bufio.NewScanner(heard); answers.Text() != "prepare: ok"; {
		if !answers.Scan() {
			t.Fatal("the other git does not hold the refs")
		}
	}
	return func() {
		t.Helper()
		must(t, end())
	}
}

func TestAFetchThatLosesTheRefsToAnotherFetchStillBringsTheCommit(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	git(t, w.Root, "branch", "stale")
	c := w.clone()
	git(t, c.Root, "fetch", "--quiet", "--refmap=", "origin", branches)
	held := git(t, c.Root, "rev-parse", "HEAD")
	next := func() string {
		git(t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Next")
		return git(t, w.Root, "rev-parse", "HEAD")
	}
	commit := next()
	git(t, w.Root, "branch", "-D", "stale")

	free := holdsRefs(t, c.Root, "update refs/satelle/remote/main "+held, "delete refs/satelle/remote/stale")

	if c.tree().commit(t.Context(), commit) != "" {
		t.Fatal("the commit is there before it is fetched")
	}
	must(t, c.hold(t.Context(), commit))
	if c.tree().commit(t.Context(), commit) == "" || c.tree().ref(t.Context(), "refs/satelle/applied/"+commit) != commit {
		t.Error("AC1: the commit is not there, or nothing keeps it")
	}
	for _, name := range []string{"main", "stale"} {
		if c.tree().ref(t.Context(), "refs/satelle/remote/"+name) != held {
			t.Errorf("the other git did not hold %s", name)
		}
	}
	free()

	commit = next()
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if err := c.hold(t.Context(), commit); err != nil {
				t.Errorf("AC1: of several at once, one fails: %v", err)
			}
		})
	}
	all.Wait()
}

func TestFetchingTheAppliedCommitChangesNothingInTheCheckout(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	git(t, w.Root, "branch", "old")
	c := w.clone()
	git(t, c.Root, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	git(t, c.Root, "branch", "old", "origin/old")
	git(t, c.Root, "worktree", "add", "--quiet", "-b", "beside", filepath.Join(filepath.Dir(c.Root), "beside"))
	changed, left := filepath.Join(c.Root, folder, "scripts", "small"), filepath.Join(c.Root, "left")
	write(t, changed, "changed here\n")
	write(t, left, "left here\n")
	git(t, w.Root, "checkout", "--quiet", "old")
	git(t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Ahead")
	git(t, w.Root, "tag", "new")
	commit := git(t, w.Root, "rev-parse", "HEAD")
	looks := func() string {
		refs := slices.DeleteFunc(strings.Split(git(t, c.Root, "for-each-ref"), "\n"), func(l string) bool { return strings.Contains(l, "\trefs/satelle/") })
		return strings.Join(append(refs, git(t, c.Root, "symbolic-ref", "HEAD"), git(t, c.Root, "rev-parse", "HEAD"), git(t, c.Root, "status", "--porcelain"), git(t, c.Root, "worktree", "list"),
			read(t, filepath.Dir(changed), "small"), read(t, c.Root, "left"), fmt.Sprint(exists(filepath.Join(c.Root, ".git", "FETCH_HEAD")))), "\n")
	}
	before := looks()
	must(t, c.hold(t.Context(), commit))
	if c.tree().commit(t.Context(), commit) == "" || c.tree().ref(t.Context(), "refs/satelle/applied/"+commit) != commit {
		t.Error("AC2: the commit is not there, or nothing keeps it")
	}
	if after := looks(); after != before {
		t.Errorf("AC2: before\n%s\nafter\n%s", before, after)
	}
}

func TestACommitThatCannotBeHadIsTriedWithGrowingPausesAndSaidOnce(t *testing.T) {
	testutil.OnTheRealClock(t, "a git process is held or stopped while it runs")
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	bare := fl.frozen(b)
	tries, pack := filepath.Join(fl.stage, "tries"), filepath.Join(fl.stage, "pack")
	write(t, pack, fmt.Sprintf("#!/bin/sh\ndate +%%s >> %[1]s\nn=$(($(wc -l < %[1]s)))\ncase $n in 2 | 3) while [ ! -e %[2]s-$n ]; do sleep 0.1; done ;; esac\nexec git upload-pack \"$@\"\n", tries, pack))
	must(t, os.Chmod(pack, 0o755))
	git(t, b.Root, "config", "remote.origin.uploadpack", pack)
	commit := a.again()
	b.says("the applied commit " + commit)
	fl.knows("the applied commit " + commit)
	a.raise("sto_1")
	a.until("the prime works on the first", a.started("sto_1"))
	a.raise("sto_2")
	a.lists("sto_2", func(s Status) []Line { return s.Places }, "m2: the applied commit "+commit+" is not in "+b.Root)
	var at []int
	var pauses []time.Duration
	for n := 2; n <= 3; n++ {
		b.until(fmt.Sprintf("it tried %d times", n), func() bool {
			at = nil
			data, _ := os.ReadFile(tries)
			for _, one := range strings.Fields(string(data)) {
				n, err := strconv.Atoi(one)
				must(t, err)
				at = append(at, n)
			}
			return len(at) == n
		})
		pauses = append(pauses, b.pause())
		write(t, fmt.Sprintf("%s-%d", pack, n), "")
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second}; !slices.Equal(pauses, want) {
		t.Errorf("AC3: the pauses do not grow as %v: %v, with tries at %v", want, pauses, at)
	}
	for i, pause := range pauses {
		if waited := time.Duration(at[i+1]-at[i]) * time.Second; waited < pause {
			t.Errorf("AC3: it tried again after %s, and not after its pause: %v, with tries at %v", waited, pauses, at)
		}
	}
	lines := slices.DeleteFunc(strings.Split(b.said.String(), "\n"), func(l string) bool { return !strings.Contains(l, commit) })
	if len(lines) != 1 || !strings.HasSuffix(lines[0], "this mends it: git -C "+b.Root+" fetch --no-tags --refmap= origin '+refs/heads/*:refs/satelle/remote/*'") {
		t.Errorf("AC3: it says %d lines:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if strings.Contains(b.said.String(), "Not a valid object name") {
		t.Errorf("AC3: it used a commit that it has not got:\n%s", b.said.String())
	}
	if did := append(a.did("sto_1", engine.OpStarted), a.did("sto_2", engine.OpStarted)...); len(did) != 1 || did[0].Worker != "host 1" {
		t.Errorf("AC3: work was given out as %+v", did)
	}
	git(t, a.Root, "push", "--quiet", bare, "main")
	b.hasten()
	a.until("the other host takes the second", func() bool { return a.runs("sto_2") == "host 2" })
	for _, id := range []string{"sto_1", "sto_2"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
		a.until(id+" ends", func() bool { return a.ended(id) })
	}
}

func TestAHostWithoutTheAppliedCommitOffersNoRoomAndSaysWhy(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		fl.frozen(b)
		commit := a.again()
		reason := "the applied commit " + commit + " is not in " + b.Root + ", and this machine cannot work until it is"
		fl.knows(reason)
		a.raise("sto_1")
		a.raise("sto_2")
		b.until("it has the ledger", func() bool { _, err := b.item("sto_2"); return err == nil })
		shows := func() {
			t.Helper()
			now, err := b.Status(t.Context())
			must(t, err)
			me := this(t, now.Joined.Hosts)
			if _, room := offered(me); room || !strings.Contains(me.Cannot(), reason) || now.Items != 0 || now.Name != "trial" || len(now.Person) != 0 {
				t.Errorf("AC4: status shows %d items, %+v for a person, and of this host %s", now.Items, now.Person, offertest.Text(me.Offer))
			}
		}
		shows()
		with := cloud.Host{Offer: b.offerWith(t.Context(), &ofAside{File: "aside", Results: []outcome{{Item: "sto_1"}}})}
		if !strings.Contains(with.Cannot(), reason) || len(resultsOf(with, "aside")) != 1 {
			t.Errorf("AC3: a host that cannot work offers what was set aside as %s", offertest.Text(with.Offer))
		}
		b.stop()
		s.memory.Offers(2, `{"items":1}`)
		shows()
		write(t, filepath.Join(fl.stage, "open-sto_1"), "")
		write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	})
}

func TestAnAppliedCommitThatIsLostIsMissedAtOnce(t *testing.T) {
	virtually(t, func(t *testing.T) {
		started := countsGit(t)
		w := newSmall(t)
		w.apply()
		source := git(t, w.Root, "rev-parse", "HEAD")
		testutil.Until(t, fileTick, "a commit that is there is not asked for again", func() bool {
			started()
			must(t, w.lacksAt(t.Context(), source))
			return len(started()) == 0
		}, func() string { return "git is asked each time" })
		object := filepath.Join(w.Root, ".git", "objects", source[:2], source[2:])
		must(t, os.Rename(object, filepath.Join(t.TempDir(), "object")))
		before := time.Now().Add(-time.Hour)
		must(t, os.Chtimes(filepath.Dir(object), before, before))
		holds(t, w.lacksAt(t.Context(), source), source)
	})
}

func TestACommitLinksOnlyWhereTheRepositoryHasAWebAddress(t *testing.T) {
	t.Parallel()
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
		if got := webOf(address, "0123abcd"); got != want {
			t.Errorf("%q leads to %q, and not to %q", address, got, want)
		}
	}
}
