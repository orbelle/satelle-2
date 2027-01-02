package host

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const judges = "test -e made-$SATELLE_ITEM\necho $SATELLE_REVISION >> $stage/judged-$SATELLE_ITEM\n"

func (s *site) busyPrime(before ...func(fl *fleet, b *member)) (fl *fleet, a, b *member) {
	s.t.Helper()
	flow := strings.Replace(twoSteps, "command = \"hold\"\n", "command = \"hold\"\ngates = [\"seen\"]\n", 1)
	fl, a, b = s.handing("", map[string]string{"small.toml": flow, "rules.toml": seen}, map[string]string{"hold": perHost, "look": judges})
	b.pushesThrough(fl.bare)
	for _, do := range before {
		do(fl, b)
	}
	fl.works(a, "sto_busy")
	fl.works(b, "sto_1")
	return fl, a, b
}

func (m *member) unbroughtOf(id string) (found []Unbrought) {
	m.t.Helper()
	f, err := Open(m.Root)
	must(m.t, err)
	defer f.Close()
	now, err := f.Status(m.t.Context())
	must(m.t, err)
	return slices.DeleteFunc(now.Unbrought, func(u Unbrought) bool { return u.Item != id })
}

func (m *member) names(id string, wants func(Unbrought) bool) (u Unbrought) {
	m.t.Helper()
	m.until("status names the work of "+id+" that waits", func() bool {
		found := m.unbroughtOf(id)
		if len(found) == 1 && wants(found[0]) {
			u = found[0]
			return true
		}
		return false
	})
	if u.Machine != 2 || u.Step != "first" || !u.Until.After(time.Now()) {
		m.t.Errorf("status says %+v of the work that waits", u)
	}
	return u
}

func (m *member) head(id string) string { return git(m.t, m.workDir(id), "rev-parse", "HEAD") }

func (m *member) pushesThrough(bare string) {
	m.t.Helper()
	link := filepath.Join(m.t.TempDir(), "pushed.git")
	must(m.t, os.Symlink(bare, link))
	git(m.t, m.child, "remote", "set-url", "--push", "origin", link)
}

func (m *member) pushesTo(bare string) {
	leadsTo(m.t, git(m.t, m.child, "config", "remote.origin.pushurl"), bare)
}

func leadsTo(t *testing.T, link, bare string) {
	t.Helper()
	must(t, os.Symlink(bare, link+".next"))
	must(t, os.Rename(link+".next", link))
}

func (m *member) isRefused() (mended func()) {
	m.t.Helper()
	was, err := os.Readlink(git(m.t, m.child, "config", "remote.origin.pushurl"))
	must(m.t, err)
	bare := filepath.Join(m.t.TempDir(), "refuses.git")
	git(m.t, m.child, "clone", "--quiet", "--bare", m.child, bare)
	refusesPushes(m.t, bare, "the token was replaced")
	m.pushesTo(bare)
	return func() { m.pushesTo(was) }
}

func (fl *fleet) appliesUnseen(m *member) (commit string, comes func()) {
	fl.t.Helper()
	bare := fl.frozen(m)
	a := fl.hosts[0]
	commit = a.again()
	fl.knows("the applied commit " + commit + " is not in ")
	return commit, func() { git(fl.t, a.Root, "push", "--quiet", bare, "HEAD") }
}

func isFor(why string) func(Unbrought) bool {
	return func(u Unbrought) bool { return strings.Contains(u.For, why) }
}

func (m *member) goesOnFrom(id, commit string) {
	m.t.Helper()
	m.once(id)
	first := m.finished(id, "first")
	if len(first) == 0 || first[0].After == nil || first[0].After.ID != commit {
		m.t.Errorf("the first step of %s ended as %+v, and not at %s", id, first, commit)
	}
	if found := m.unbroughtOf(id); len(found) != 0 {
		m.t.Errorf("status still names %+v", found)
	}
}

func TestTheStoryGoesOnFromTheCommitOfAMachineWhosePushWasRefused(t *testing.T) {
	t.Parallel()
	fl, a, b := newSite(t, cloudtest.Migrated(t)).busyPrime()
	mended := b.isRefused()
	b.opens("sto_1")
	at := a.names("sto_1", isFor("the token was replaced"))
	made := b.head("sto_1")
	if other := b.names("sto_1", isFor("the token was replaced")); at.Commit != made || other.Commit != made {
		t.Errorf("status names %s and %s, and the commit is %s", at.Commit, other.Commit, made)
	}
	r := b.handsOver()
	if len(r.Work) != 1 {
		t.Fatalf("%+v was handed over", r.Work)
	}
	r.Work[0].Since = r.Work[0].Since.Add(-3 * time.Minute)
	b.rewrite(r)
	b.serveNext(takes)
	a.names("sto_1", func(u Unbrought) bool { return u.Commit == made && u.Until.Equal(at.Until.Add(-3*time.Minute)) })
	if has(t, fl.bare, made) {
		t.Error("the commit is at the git remote before it could be pushed")
	}
	mended()
	a.goesOnFrom("sto_1", made)
	fl.begins("sto_1", 1)
	if got := strings.Fields(read(t, fl.stage, "judged-sto_1")); len(got) == 0 || slices.ContainsFunc(got, func(judged string) bool { return judged != made }) {
		t.Errorf("the gates judged %q and not %s", got, made)
	}
	a.opens("sto_busy")
	a.once("sto_busy")
}

func TestTheStoryGoesOnFromTheCommitOfAMachineThatGotNoGitToken(t *testing.T) {
	g := givesTokens(t)
	waitsForToken(t, time.Second)
	fl, a, b := newSite(t, cloudtest.Migrated(t)).busyPrime(func(fl *fleet, b *member) {
		git(t, fl.bare, "config", "http.receivepack", "true")
		address := g.serves(filepath.Dir(fl.bare), func(string, *http.Request) {})
		git(t, b.child, "remote", "set-url", "--push", "origin", address+"/"+filepath.Base(fl.bare))
	})
	why := "GitHub gave no token, and the log of the server names the status"
	g.why.Store(&why)
	b.opens("sto_1")
	at := a.names("sto_1", isFor(why))
	made := b.head("sto_1")
	if at.Commit != made {
		t.Errorf("status names %s, and the commit is %s", at.Commit, made)
	}
	r := b.handsOver()
	if len(r.Work) != 1 {
		t.Fatalf("%+v was handed over", r.Work)
	}
	r.Work[0].Since = r.Work[0].Since.Add(-3 * time.Minute)
	b.rewrite(r)
	b.serveNext(takes)
	a.names("sto_1", func(u Unbrought) bool {
		return u.Commit == made && u.Until.Equal(at.Until.Add(-3*time.Minute)) && strings.Contains(u.For, why)
	})
	before := g.asked.Load()
	b.until("the server is asked again and again", func() bool { return g.asked.Load() >= before+2 })
	if has(t, fl.bare, made) {
		t.Error("the commit is at the git remote before there was a token")
	}
	g.why.Store(nil)
	a.goesOnFrom("sto_1", made)
	fl.begins("sto_1", 1)
	if lacks := a.itemNow("sto_1").Lacks; len(lacks) != 0 {
		t.Errorf("a machine is recorded as lacking something: %+v", lacks)
	}
	a.opens("sto_busy")
	a.once("sto_busy")
}

func TestWorkWithoutAPlaceWaitsForItsPushLongerThanForItsResult(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	light := strings.Replace(twoSteps, "command = \"hold\"\n", "command = \"hold\"\nno_place = true\n", 1)
	fl := s.fleet(2, "", map[string]string{"small.toml": light, "rules.toml": seen}, map[string]string{"hold": perHost, "look": judges})
	fl.ready()
	a, b := fl.hosts[0], fl.hosts[1]
	b.pushesThrough(fl.bare)
	fl.works(a, "sto_busy")
	fl.works(b, "sto_1")
	mended := b.isRefused()
	b.opens("sto_1")
	made := a.names("sto_1", isFor("the token was replaced")).Commit
	ended := func() time.Time { return a.scripts.sees(fl.lastStart("sto_1"), nil, time.Now()).Ended }
	a.until("the prime counts from the end of the script", func() bool { return !ended().IsZero() })
	first := ended()
	a.until("that time does not run while the work waits", func() bool { return ended().After(first) })
	if over := a.finished("sto_1", "first"); len(over) != 0 {
		t.Fatalf("the step ended while its work waited: %s", over[0].Reason)
	}
	mended()
	a.goesOnFrom("sto_1", made)
	fl.begins("sto_1", 1)
	a.opens("sto_busy")
	a.once("sto_busy")
}

func TestWorkThatEndsWithoutTheAppliedCommitCountsOnceItIsFetched(t *testing.T) {
	t.Parallel()
	t.Run("a command", func(t *testing.T) {
		t.Parallel()
		fl, a, b := newSite(t, cloudtest.Migrated(t)).busyPrime()
		commit, comes := fl.appliesUnseen(b)
		b.opens("sto_1")
		at := a.names("sto_1", isFor(commit))
		if made := b.head("sto_1"); at.Commit != made {
			t.Errorf("status names %s and not %s", at.Commit, made)
		}
		comes()
		a.goesOnFrom("sto_1", at.Commit)
		fl.begins("sto_1", 1)
		a.opens("sto_busy")
		a.once("sto_busy")
	})
	t.Run("a session that the next program takes over", func(t *testing.T) {
		t.Parallel()
		fl, a, b := newSite(t, cloudtest.Migrated(t)).handing("", agents(""), nil)
		fl.able("coder")
		busy, id := "sto_unseen0", "sto_unseen1"
		busyGoes, goes := a.paused(busy), a.paused(id)
		a.raise(busy)
		a.atWork(busy)
		a.raise(id)
		a.atWork(id)
		if who := a.runs(id); who != "host 2" {
			t.Fatalf("the work is with %s", who)
		}
		write(t, filepath.Join(b.workDir(id), "late"), "x\n")
		commit, comes := fl.appliesUnseen(b)
		if r := b.handsOver(); len(r.Work) != 1 {
			t.Fatalf("%+v was handed over", r.Work)
		}
		b.serveNext(takes)
		goes()
		at := a.names(id, isFor(commit))
		if got := git(t, b.workDir(id), "show", at.Commit+":late"); got != "x" {
			t.Errorf("status names a commit with %q of the work", got)
		}
		comes()
		a.goesOnFrom(id, at.Commit)
		if n := len(began(id)); n != 1 {
			t.Errorf("the agent began %d times", n)
		}
		busyGoes()
		a.once(busy)
	})
	t.Run("a refused result that the next program takes over", func(t *testing.T) {
		t.Parallel()
		fl, a, b := newSite(t, cloudtest.Migrated(t)).busyPrime()
		mended := b.isRefused()
		b.opens("sto_1")
		at := a.names("sto_1", isFor("the token was replaced"))
		commit, comes := fl.appliesUnseen(b)
		b.handsOver()
		b.serveNext(takes)
		if now := a.names("sto_1", isFor(commit)); now.Commit != at.Commit || !now.Until.Equal(at.Until) {
			t.Errorf("status named %+v, and then %+v", at, now)
		}
		mended()
		comes()
		a.goesOnFrom("sto_1", at.Commit)
		fl.begins("sto_1", 1)
		a.opens("sto_busy")
		a.once("sto_busy")
	})
}

func TestWorkThatIsNotBroughtOverInTimeBeginsAgainAndTheLogNamesItsCommit(t *testing.T) {
	t.Parallel()
	for name, unseen := range map[string]bool{"a refused push": false, "an applied commit that is missing": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fl, a, b := newSite(t, cloudtest.Migrated(t)).busyPrime()
			b.isRefused()
			b.opens("sto_1")
			made := a.names("sto_1", isFor("the token was replaced")).Commit
			why := "the token was replaced"
			if unseen {
				why, _ = fl.appliesUnseen(b)
			}
			r := b.handsOver()
			r.Work[0].Since = r.Work[0].Since.Add(-pushesOn)
			b.rewrite(r)
			b.serveNext(takes)
			a.until("the attempt lapses", func() bool { return a.trial.counts("sto_1")[engine.OpLapsed] != 0 })
			a.opens("sto_busy")
			a.opens("sto_1")
			a.until("the story ends", func() bool { return a.ended("sto_1") })
			said := ""
			for _, e := range a.events0() {
				if e.Subject == "sto_1" && e.Operation == engine.OpLapsed {
					said += e.Evidence
				}
			}
			if left := "commit " + made + " of sto_1 stays on " + cloud.NameOf(a.role.known(), 2); !strings.Contains(said, left) || !strings.Contains(said, why) {
				t.Errorf("the log does not say %q and %q: %s", left, why, said)
			}
			if n := a.starts("sto_1", "first"); n != 2 || !has(t, b.child, made) || has(t, fl.bare, made) {
				t.Errorf("the step was started %d times, and commit %s is not only where it was made", n, made)
			}
		})
	}
}

func TestWorkThatWaitedForTheAppliedCommitIsJudgedBeforeItsPush(t *testing.T) {
	t.Parallel()
	flow := strings.Replace(guarded, "\"clean\"", "\"quick\", \"clean\"", 1)
	for name, during := range map[string]bool{"missing when the step ends": false, "missing when a gate has begun": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fl, a, b := newSite(t, cloudtest.Migrated(t)).handing("", map[string]string{"small.toml": flow, "rules.toml": cleanly + "[gates.quick]\ncommand = \"quick\"\n"}, map[string]string{
				"make": perHost, "quick": "touch $stage/quick-$SATELLE_ITEM\nwhile [ ! -e $stage/judge ]; do sleep 0.1; done\necho it is quick\n", "clean": "echo a secret was found\nexit 1\n"})
			fl.works(a, "sto_busy")
			fl.works(b, "sto_1")
			judge := func() { write(t, filepath.Join(fl.stage, "judge"), "") }
			if during {
				b.opens("sto_1")
				b.until("the first gate judges", func() bool { return exists(filepath.Join(fl.stage, "quick-sto_1")) })
			} else {
				judge()
			}
			commit, comes := fl.appliesUnseen(b)
			if during {
				judge()
			} else {
				b.opens("sto_1")
			}
			made := a.names("sto_1", isFor(commit)).Commit
			if made != b.head("sto_1") || has(t, fl.bare, made) {
				t.Errorf("%s waits, and is not the commit of the step or is at the git remote", made)
			}
			comes()
			a.once("sto_1")
			first := a.finished("sto_1", "first")
			if len(first) != 1 || first[0].Verdict != engine.Failed || first[0].Reason != "clean failed: a secret was found" || len(first[0].BeforePush) != 2 || first[0].BeforePush[0].Verdict != engine.Passed {
				t.Errorf("the step ended as %+v", first)
			}
			if a.starts("sto_1", "mend") != 1 || has(t, fl.bare, made) || !has(t, b.child, made) {
				t.Errorf("the story did not go on at mend, or %s left its machine", made)
			}
			a.opens("sto_busy")
			a.once("sto_busy")
		})
	}
}
