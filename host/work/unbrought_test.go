package work_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func isFor(why string) func(factory.Unbrought) bool {
	return func(u factory.Unbrought) bool { return strings.Contains(u.For, why) }
}

func TestTheStoryGoesOnFromTheCommitOfAMachineWhosePushWasRefused(t *testing.T) {
	testutil.Beside(t)
	fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).BusyPrime()
	mended := b.IsRefused()
	b.Opens("sto_1")
	at := a.Names("sto_1", isFor("the token was replaced"))
	made := b.Head("sto_1")
	if other := b.Names("sto_1", isFor("the token was replaced")); at.Commit != made || other.Commit != made {
		t.Errorf("status names %s and %s, and the commit is %s", at.Commit, other.Commit, made)
	}
	r := b.HandsOver()
	if len(r.Work) != 1 {
		t.Fatalf("%+v was handed over", r.Work)
	}
	r.Work[0].Since = r.Work[0].Since.Add(-3 * time.Minute)
	b.Rewrite(r)
	b.ServeNext(hosttest.Takes)
	a.Names("sto_1", func(u factory.Unbrought) bool { return u.Commit == made && u.Until.Equal(at.Until.Add(-3*time.Minute)) })
	if hosttest.Has(t, fl.Bare, made) {
		t.Error("the commit is at the git remote before it could be pushed")
	}
	mended()
	a.GoesOnFrom("sto_1", made)
	fl.Begins("sto_1", 1)
	if got := strings.Fields(hosttest.Read(t, fl.Folder, "judged-sto_1")); len(got) == 0 || slices.ContainsFunc(got, func(judged string) bool { return judged != made }) {
		t.Errorf("the gates judged %q and not %s", got, made)
	}
	a.Opens("sto_busy")
	a.Once("sto_busy")
}

func TestTheStoryGoesOnFromTheCommitOfAMachineThatGotNoGitToken(t *testing.T) {
	g := hosttest.GivesTokens(t)
	hosttest.WaitsForToken(t, time.Second)
	fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).BusyPrime()
	hosttest.Git(t, fl.Bare, "config", "http.receivepack", "true")
	address := g.Serves(filepath.Dir(fl.Bare), func(string, *http.Request) {})
	hosttest.Git(t, b.Child, "remote", "set-url", "--push", "origin", address+"/"+filepath.Base(fl.Bare))
	why := "GitHub gave no token, and the log of the server names the status"
	g.Why.Store(&why)
	b.Opens("sto_1")
	at := a.Names("sto_1", isFor(why))
	made := b.Head("sto_1")
	if at.Commit != made {
		t.Errorf("status names %s, and the commit is %s", at.Commit, made)
	}
	r := b.HandsOver()
	if len(r.Work) != 1 {
		t.Fatalf("%+v was handed over", r.Work)
	}
	r.Work[0].Since = r.Work[0].Since.Add(-3 * time.Minute)
	b.Rewrite(r)
	b.ServeNext(hosttest.Takes)
	a.Names("sto_1", func(u factory.Unbrought) bool {
		return u.Commit == made && u.Until.Equal(at.Until.Add(-3*time.Minute)) && strings.Contains(u.For, why)
	})
	before := g.Asked.Load()
	b.Until("the server is asked again and again", func() bool { return g.Asked.Load() >= before+2 })
	if hosttest.Has(t, fl.Bare, made) {
		t.Error("the commit is at the git remote before there was a token")
	}
	g.Why.Store(nil)
	a.GoesOnFrom("sto_1", made)
	fl.Begins("sto_1", 1)
	if lacks := a.ItemNow("sto_1").Lacks; len(lacks) != 0 {
		t.Errorf("a machine is recorded as lacking something: %+v", lacks)
	}
	a.Opens("sto_busy")
	a.Once("sto_busy")
}

func TestWorkWithoutAPlaceWaitsForItsPushLongerThanForItsResult(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	light := strings.Replace(hosttest.TwoSteps, "command = \"hold\"\n", "command = \"hold\"\nno_place = true\n", 1)
	fl := s.Fleet(2, "", map[string]string{"small.toml": light, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.PerHost, "look": hosttest.Judges})
	fl.Ready()
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Works(a, "sto_busy")
	fl.Works(b, "sto_1")
	mended := b.IsRefused()
	b.Opens("sto_1")
	made := a.Names("sto_1", isFor("the token was replaced")).Commit
	ended := func() time.Time { return a.Scripts.Sees(fl.LastStart("sto_1"), nil, time.Now()).Ended }
	a.Until("the prime counts from the end of the script", func() bool { return !ended().IsZero() })
	first := ended()
	a.Until("that time does not run while the work waits", func() bool { return ended().After(first) })
	if over := a.Finished("sto_1", "first"); len(over) != 0 {
		t.Fatalf("the step ended while its work waited: %s", over[0].Reason)
	}
	mended()
	a.GoesOnFrom("sto_1", made)
	fl.Begins("sto_1", 1)
	a.Opens("sto_busy")
	a.Once("sto_busy")
}

func TestWorkThatEndsWithoutTheAppliedCommitCountsOnceItIsFetched(t *testing.T) {
	testutil.Beside(t)
	t.Run("a command", func(t *testing.T) {
		testutil.Beside(t)
		fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).BusyPrime()
		commit, comes := fl.AppliesUnseen(b)
		b.Opens("sto_1")
		at := a.Names("sto_1", isFor(commit))
		if made := b.Head("sto_1"); at.Commit != made {
			t.Errorf("status names %s and not %s", at.Commit, made)
		}
		comes()
		a.GoesOnFrom("sto_1", at.Commit)
		fl.Begins("sto_1", 1)
		a.Opens("sto_busy")
		a.Once("sto_busy")
	})
	t.Run("a session that the next program takes over", func(t *testing.T) {
		testutil.Beside(t)
		fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).Handing("", hosttest.Agents(""), nil)
		fl.Able("coder")
		busy, id := "sto_unseen0", "sto_unseen1"
		busyGoes, goes := a.Paused(busy), a.Paused(id)
		a.RaiseAt(busy)
		a.AtWork(busy)
		a.RaiseAt(id)
		a.AtWork(id)
		if who := a.Runs(id); who != "host 2" {
			t.Fatalf("the work is with %s", who)
		}
		hosttest.Write(t, filepath.Join(b.WorkDir(id), "late"), "x\n")
		commit, comes := fl.AppliesUnseen(b)
		if r := b.HandsOver(); len(r.Work) != 1 {
			t.Fatalf("%+v was handed over", r.Work)
		}
		b.ServeNext(hosttest.Takes)
		goes()
		at := a.Names(id, isFor(commit))
		if got := hosttest.Git(t, b.WorkDir(id), "show", at.Commit+":late"); got != "x" {
			t.Errorf("status names a commit with %q of the work", got)
		}
		comes()
		a.GoesOnFrom(id, at.Commit)
		if n := len(hosttest.Began(id)); n != 1 {
			t.Errorf("the agent began %d times", n)
		}
		busyGoes()
		a.Once(busy)
	})
	t.Run("a refused result that the next program takes over", func(t *testing.T) {
		testutil.Beside(t)
		fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).BusyPrime()
		mended := b.IsRefused()
		b.Opens("sto_1")
		at := a.Names("sto_1", isFor("the token was replaced"))
		commit, comes := fl.AppliesUnseen(b)
		b.HandsOver()
		b.ServeNext(hosttest.Takes)
		if now := a.Names("sto_1", isFor(commit)); now.Commit != at.Commit || !now.Until.Equal(at.Until) {
			t.Errorf("status named %+v, and then %+v", at, now)
		}
		mended()
		comes()
		a.GoesOnFrom("sto_1", at.Commit)
		fl.Begins("sto_1", 1)
		a.Opens("sto_busy")
		a.Once("sto_busy")
	})
}

func TestWorkThatIsNotBroughtOverInTimeBeginsAgainAndTheLogNamesItsCommit(t *testing.T) {
	testutil.Beside(t)
	for name, unseen := range map[string]bool{"a refused push": false, "an applied commit that is missing": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).BusyPrime()
			b.IsRefused()
			b.Opens("sto_1")
			made := a.Names("sto_1", isFor("the token was replaced")).Commit
			why := "the token was replaced"
			if unseen {
				why, _ = fl.AppliesUnseen(b)
			}
			r := b.HandsOver()
			r.Work[0].Since = r.Work[0].Since.Add(-factory.PushesOn)
			b.Rewrite(r)
			b.ServeNext(hosttest.Takes)
			a.Until("the attempt lapses", func() bool { return a.Trial.Counts("sto_1")[engine.OpLapsed] != 0 })
			a.Opens("sto_busy")
			a.Opens("sto_1")
			a.Until("the story ends", func() bool { return a.Ended("sto_1") })
			said := ""
			for _, e := range a.Events0() {
				if e.Subject == "sto_1" && e.Operation == engine.OpLapsed {
					said += e.Evidence
				}
			}
			if left := "commit " + made + " of sto_1 stays on " + cloud.NameOf(a.Role.Known(), 2); !strings.Contains(said, left) || !strings.Contains(said, why) {
				t.Errorf("the log does not say %q and %q: %s", left, why, said)
			}
			if n := a.Starts("sto_1", "first"); n != 2 || !hosttest.Has(t, b.Child, made) || hosttest.Has(t, fl.Bare, made) {
				t.Errorf("the step was started %d times, and commit %s is not only where it was made", n, made)
			}
		})
	}
}

func TestWorkThatWaitedForTheAppliedCommitIsJudgedBeforeItsPush(t *testing.T) {
	testutil.Beside(t)
	flow := strings.Replace(hosttest.Guarded, "\"clean\"", "\"quick\", \"clean\"", 1)
	for name, during := range map[string]bool{"missing when the step ends": false, "missing when a gate has begun": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			fl, a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).Handing("", map[string]string{"small.toml": flow, "rules.toml": hosttest.Cleanly + "[gates.quick]\ncommand = \"quick\"\n"}, map[string]string{
				"make": hosttest.PerHost, "quick": "touch $stage/quick-$SATELLE_ITEM\nwhile [ ! -e $stage/judge ]; do sleep 0.1; done\necho it is quick\n", "clean": "echo a secret was found\nexit 1\n"})
			fl.Works(a, "sto_busy")
			fl.Works(b, "sto_1")
			judge := func() { hosttest.Write(t, filepath.Join(fl.Folder, "judge"), "") }
			if during {
				b.Opens("sto_1")
				b.Until("the first gate judges", func() bool { return factory.Exists(filepath.Join(fl.Folder, "quick-sto_1")) })
			} else {
				judge()
			}
			commit, comes := fl.AppliesUnseen(b)
			if during {
				judge()
			} else {
				b.Opens("sto_1")
			}
			made := a.Names("sto_1", isFor(commit)).Commit
			if made != b.Head("sto_1") || hosttest.Has(t, fl.Bare, made) {
				t.Errorf("%s waits, and is not the commit of the step or is at the git remote", made)
			}
			comes()
			a.Once("sto_1")
			first := a.Finished("sto_1", "first")
			if len(first) != 1 || first[0].Verdict != engine.Failed || first[0].Reason != "clean failed: a secret was found" || len(first[0].BeforePush) != 2 || first[0].BeforePush[0].Verdict != engine.Passed {
				t.Errorf("the step ended as %+v", first)
			}
			if a.Starts("sto_1", "mend") != 1 || hosttest.Has(t, fl.Bare, made) || !hosttest.Has(t, b.Child, made) {
				t.Errorf("the story did not go on at mend, or %s left its machine", made)
			}
			a.Opens("sto_busy")
			a.Once("sto_busy")
		})
	}
}
