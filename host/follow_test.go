package host_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func newShelf() *hosttest.Shelf {
	hosttest.Shelves.Mu.Lock()
	defer hosttest.Shelves.Mu.Unlock()
	hosttest.Shelves.Last++
	s := &hosttest.Shelf{Major: hosttest.Shelves.Last}
	s.Older, s.Newer = s.Line("9.1 commit 0123abcd release"), s.Line("9.2 commit 4567cdef release")
	return s
}

func TestEachHostTellsTheHubWhichProgramItRuns(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Line = shelf.Newer
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeProgram(hosttest.Installed(t, shelf.Older), shelf.Older)
	for _, m := range []*hosttest.Member{a, b} {
		m.Until("status names both programs", func() bool {
			return m.OfHost(1) == cloud.Compared{Program: shelf.Newer} && m.OfHost(2) == cloud.Compared{Program: shelf.Older, Differs: true}
		})
	}
	hosts, err := a.AskHosts(t.Context(), a.Server, "trial")
	hosttest.Must(t, err)
	if got := hosts[1].Runs(); got == nil || *got != (cloud.Program{Version: fmt.Sprintf("%d.9.1", shelf.Major), Commit: "0123abcd", Build: "release"}) {
		t.Errorf("the hub holds %+v", got)
	}
}

func TestWithoutTheKeyNothingIsFetchedOrChanged(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	shelf.Ship("9.2", hosttest.Says(shelf.Newer))
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	path := hosttest.Installed(t, shelf.Older)
	w.Program.Starts(shelf.Older)
	w.Besides(shelf.Newer)
	for range 3 {
		if why := w.Looks(path); why != "" {
			t.Errorf("it says %q", why)
		}
	}
	if n := shelf.Requests(); n != 0 {
		t.Errorf("the releases were asked %d times", n)
	}
	hosttest.Holding(t, path, shelf.Older, "")

	w.FollowKey()
	if why := w.Looks(path); why != "" {
		t.Errorf("with the key it says %q", why)
	}
	hosttest.Holding(t, path, shelf.Newer, shelf.Older)
}

func TestTheKeyIsReadFromAFileWithAnUnknownKey(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.FollowKey()
	source, err := w.Source()
	hosttest.Must(t, err)
	dir, err := w.Substrate(t.Context(), source)
	hosttest.Must(t, err)
	if why := w.Unreadable(t.Context(), source); why != "" {
		t.Errorf("a file that can be read is said to be unreadable: %s", why)
	}
	hosttest.Write(t, filepath.Join(dir, factory.ConfigFile), "of_a_later_release = 1\n"+hosttest.Read(t, dir, factory.ConfigFile))
	if why := w.Unreadable(t.Context(), source); why != fmt.Sprintf("the applied commit %.12s: satelle.toml: unknown key of_a_later_release", source) {
		t.Errorf("it says %q", why)
	}
	if follows, err := w.Follows(t.Context()); !follows || err != nil {
		t.Errorf("the key is not read: %v", err)
	}
	if why := w.Unreadable(t.Context(), strings.Repeat("0", 40)); why != "" {
		t.Errorf("a commit that is not here is said to be unreadable: %s", why)
	}
}

func TestWorkUnderWayEndsOnceBeforeTheHostGoesOn(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	shelf.Ship("9.2", hosttest.Says(shelf.Newer))
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Line = shelf.Newer
	fl := s.Held()
	a, b := fl.Hosts[0], fl.Hosts[1]
	path := hosttest.Installed(t, shelf.Older)
	over := b.ServeProgram(path, shelf.Older)
	a.Until("the prime knows the older program", func() bool { return a.OfHost(2).Differs })
	fl.BothWork()
	a.FollowKey()
	b.Until("serve waits to go on", func() bool { now, err := b.Status(t.Context()); return err == nil && now.Change != nil })
	hosttest.Holding(t, path, shelf.Newer, shelf.Older)
	select {
	case err := <-over:
		t.Fatalf("serve did not wait for its work: %v", err)
	default:
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_2"), "")
	b.GoesOn(over)
	fl.OpenItem("sto_1", "sto_2")
	for _, id := range []string{"sto_1", "sto_2"} {
		if n := a.Starts(id, "first"); n != 1 || len(a.Did(id, engine.OpLapsed)) != 0 {
			t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.Did(id, engine.OpLapsed))
		}
	}
	a.Until("both run the same", func() bool { return a.OfHost(2) == cloud.Compared{Program: shelf.Newer} })
	if n := shelf.Requests(); n != 2 {
		t.Errorf("the releases were asked %d times", n)
	}
}

func TestAnOlderReleaseABuildThatIsNoneAndAnotherCommitAreNotTaken(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	w := hosttest.NewTrial(t)
	w.FollowKey()
	for _, c := range []struct{ name, prime, here, want string }{
		{"older", shelf.Line("9.0 commit 0123abcd release"), shelf.Older, "which is not newer"},
		{"another commit of the same number", shelf.Line("9.1 commit 4567cdef release"), shelf.Older, "which is not newer"},
		{"a build of a person", shelf.Line("9.2 commit 4567cdef dev"), shelf.Older, "which is no release"},
		{"no build", "satelle dev dev", shelf.Older, "which is no release"},
		{"a version of a branch", shelf.Line("9.2-dev commit 4567cdef release"), shelf.Older, "which is no release"},
		{"no number here", shelf.Newer, "satelle dev dev", "which has no number to compare"},
		{"a prime of the release before", hosttest.Silent, shelf.Older, "does not say which satelle it runs"},
	} {
		path := hosttest.Installed(t, c.here)
		w.Program.Starts(c.here)
		w.Besides(c.prime)
		if why := w.Looks(path); !strings.Contains(why, c.want) {
			t.Errorf("%s: it says %q", c.name, why)
		}
		hosttest.Holding(t, path, c.here, "")
	}
	if n := shelf.Requests(); n != 0 {
		t.Errorf("the releases were asked %d times", n)
	}

	shelf.Ship("9.2", hosttest.Says(shelf.Line("9.2 commit 89ab0000 release")))
	path := hosttest.Installed(t, shelf.Older)
	w.Program.Starts(shelf.Older)
	w.Besides(shelf.Newer)
	if why := w.Looks(path); !strings.Contains(why, "says that it is "+shelf.Line("9.2 commit 89ab0000 release")+", and the lead runs "+shelf.Newer) {
		t.Errorf("a release of another commit: it says %q", why)
	}
	hosttest.Holding(t, path, shelf.Older, "")

	shelf.Ship("9.2", hosttest.Says(shelf.Newer))
	ahead := hosttest.Installed(t, shelf.Line("9.3 commit 0123abcd release"))
	w.Program.Starts(shelf.Older)
	if why := w.Looks(ahead); !strings.Contains(why, "which is not newer") {
		t.Errorf("a newer program was put here and serve does not run it yet: it says %q", why)
	}
	hosttest.Holding(t, ahead, shelf.Line("9.3 commit 0123abcd release"), "")
}

func TestAHostThatCannotFollowSaysWhyAndTriesOnce(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	w := hosttest.NewTrial(t)
	w.FollowKey()
	path := hosttest.Installed(t, shelf.Older)
	w.Program.Starts(shelf.Older)
	refused := func(prime, want string) {
		t.Helper()
		before := shelf.Requests()
		w.Besides(prime)
		why := w.Looks(path)
		if !strings.Contains(why, want) {
			t.Errorf("it says %q and not %q", why, want)
		}
		asked := shelf.Requests()
		for range 3 {
			if again := w.Looks(path); again != why {
				t.Errorf("then it says %q", again)
			}
		}
		if asked == before || shelf.Requests() != asked {
			t.Errorf("the releases were asked %d times and then %d more", asked-before, shelf.Requests()-asked)
		}
		hosttest.Holding(t, path, shelf.Older, "")
	}
	refused(shelf.Newer, "SHA256SUMS answers 404")
	shelf.ShipAs("9.3", hosttest.Says(shelf.Line("9.3 release")), "something else")
	refused(shelf.Line("9.3 release"), "the checksum of satelle-")
	shelf.Ship("9.4", "this is no program")
	refused(shelf.Line("9.4 release"), "does not run")
	shelf.Ship("9.2", hosttest.Says(shelf.Newer))
	asked := shelf.Requests()
	w.Besides(shelf.Newer)
	if why := w.Looks(path); !strings.Contains(why, "404") || shelf.Requests() != asked {
		t.Errorf("a prime that goes back and forth is tried again: %q", why)
	}

	if os.Geteuid() != 0 {
		shelf.Ship("9.5", hosttest.Says(shelf.Line("9.5 release")))
		hosttest.Must(t, os.Chmod(filepath.Dir(path), 0o555))
		refused(shelf.Line("9.5 release"), "permission denied")
		hosttest.Must(t, os.Chmod(filepath.Dir(path), 0o755))
	}

	letGo, err := host.HoldProgram(path)
	hosttest.Must(t, err)
	shelf.Ship("9.6", hosttest.Says(shelf.Line("9.6 release")))
	asked = shelf.Requests()
	w.Besides(shelf.Line("9.6 release"))
	if why := w.Looks(path); why != "" {
		t.Errorf("while another serve changes the program it says %q", why)
	}
	hosttest.Holding(t, path, shelf.Older, "")
	letGo()
	for end := time.Now().Add(10 * time.Second); shelf.Requests() == asked && time.Now().Before(end); time.Sleep(factory.Between) {
		if why := w.Looks(path); why != "" {
			t.Fatalf("the next release is not tried: %q", why)
		}
	}
	hosttest.Holding(t, path, shelf.Line("9.6 release"), shelf.Older)
}

func TestAProgramThatWasPutInPlaceAndDoesNotRunIsNamedAndNotFetchedAgain(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	w := hosttest.NewTrial(t)
	w.FollowKey()
	r := w.Replaceable(0)
	path := hosttest.Installed(t, shelf.Older)
	var err error
	r.Exchange, err = w.Watched(path, shelf.Older)
	hosttest.Must(t, err)
	w.Program.Starts(shelf.Older)
	mark := filepath.Join(t.TempDir(), "asked")
	shelf.Ship("9.2", fmt.Sprintf("#!/bin/sh\n[ ! -e %q ] || exit 1\ntouch %q\necho %s\n", mark, mark, shelf.Newer))
	w.Besides(shelf.Newer)
	if why := w.Looks(path); why != "" {
		t.Fatalf("it is not put in place: %s", why)
	}
	hosttest.Must(t, r.Step(t.Context()))
	asked := shelf.Requests()
	for range 3 {
		if why := w.Looks(path); !strings.Contains(why, "does not run") {
			t.Errorf("it says %q", why)
		}
	}
	if shelf.Requests() != asked || r.Change != nil {
		t.Error("it is fetched again, or serve goes on as it")
	}
}

func TestAnotherFileThatDoesNotRunIsNotNamedAsTheReleaseOfThePrime(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	w := hosttest.NewTrial(t)
	w.FollowKey()
	r := w.Replaceable(0)
	path := hosttest.Installed(t, shelf.Older)
	var err error
	r.Exchange, err = w.Watched(path, shelf.Older)
	hosttest.Must(t, err)
	w.Program.Starts(shelf.Older)
	breaks := func() {
		t.Helper()
		other := filepath.Join(t.TempDir(), "other")
		hosttest.Write(t, other, "this is no program")
		hosttest.Must(t, os.Chmod(other, 0o755))
		hosttest.Must(t, os.Rename(other, path))
		hosttest.Must(t, r.Step(t.Context()))
		if r.Change != nil {
			t.Error("serve goes on as a file that does not run")
		}
	}
	w.Besides(shelf.Newer)
	if why := w.Looks(path); !strings.Contains(why, "404") {
		t.Fatalf("it says %q", why)
	}
	breaks()
	if why := w.Looks(path); !strings.Contains(why, "404") || strings.Contains(why, "does not run") {
		t.Errorf("after a fetch that failed it says %q", why)
	}

	for minor, here := range map[string]string{"9.3": shelf.Older, "9.4": shelf.Line("9.4 release")} {
		line := shelf.Line(minor + " release")
		shelf.Ship(minor, hosttest.Says(line))
		hosttest.Write(t, path, hosttest.Says(here))
		w.Besides(line)
		if why := w.Looks(path); why != "" {
			t.Fatalf("%s is not in place: %s", minor, why)
		}
		breaks()
		if why := w.Looks(path); !strings.HasPrefix(why, line+" was in place, and another file replaced it: ") || !strings.Contains(why, "does not run") {
			t.Errorf("after another file replaced it, it says %q", why)
		}
	}
	w.Besides(shelf.Newer)
	if why := w.Looks(path); !strings.Contains(why, "404") {
		t.Errorf("the reason of the first release is now %q", why)
	}
}

func TestAHostThatCannotFollowGoesOnWithItsWork(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Line = shelf.Newer
	fl := s.Held()
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.FollowKey()
	path := hosttest.Installed(t, shelf.Older)
	b.ServeProgram(path, shelf.Older)
	for _, m := range []*hosttest.Member{a, b} {
		m.Until("status says why it does not follow", func() bool {
			at := m.OfHost(2)
			return at.Differs && strings.Contains(at.Stays, "it does not follow the lead: "+shelf.Line("9.2 is not taken, and nothing is changed: ")) && strings.Contains(at.Stays, "404")
		})
	}
	fl.BothWork()
	fl.OpenItem("sto_1", "sto_2")
	time.Sleep(factory.Again + share.Brisk)
	if n := shelf.Requests(); n != 1 {
		t.Errorf("the releases were asked %d times", n)
	}
	hosttest.Holding(t, path, shelf.Older, "")
}

func TestStatusNamesBothVersionsWhenAHostCannotReadTheAppliedCommit(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		shelf := newShelf()
		s := hosttest.MemorySite(t)
		s.Line = shelf.Newer
		fl := s.Held()
		a, b := fl.Hosts[0], fl.Hosts[1]
		b.ServeProgram(hosttest.Installed(t, shelf.Older), shelf.Older)
		fl.Ready()
		source, err := b.Source()
		hosttest.Must(t, err)
		dir, err := b.Substrate(t.Context(), source)
		hosttest.Must(t, err)
		hosttest.Write(t, filepath.Join(dir, factory.ConfigFile), "of_a_later_release = 1\n"+hosttest.Read(t, dir, factory.ConfigFile))
		fault := fmt.Sprintf("the applied commit %.12s: satelle.toml: unknown key of_a_later_release", source)
		want := "it runs " + shelf.Older + ", which cannot read " + fault + ", and the lead runs " + shelf.Newer
		a.Until("the prime knows", func() bool { return a.OfHost(2).Unread == want })
		a.RaiseAt("sto_1")
		a.Until("the prime works", a.Started("sto_1"))
		a.RaiseAt("sto_2")
		for _, m := range fl.Hosts {
			m.Until("status says why no work goes there", func() bool {
				now, err := m.Status(t.Context())
				hosttest.Must(t, err)
				return slices.ContainsFunc(append(now.Places, now.Waits...), func(l factory.Line) bool { return l.Item == "sto_2" && strings.Contains(l.What, "m2: "+want) }) ||
					m == b && now.Unread == fault && now.Name == "trial" && m.OfHost(2).Unread == want
			})
		}
		fl.OpenItem("sto_1", "sto_2")
		for _, step := range append(a.Did("sto_1", engine.OpStarted), a.Did("sto_2", engine.OpStarted)...) {
			if step.Worker != "host 1" {
				t.Errorf("%s was given %s", step.Worker, step.Step)
			}
		}
	})
}

func TestAHostThatSaysNothingIsNamedWithTheProgramOfThePrime(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true, Offer: offertest.Of(fmt.Sprintf(`{"runs":{"version":"%d.9.2","commit":"4567cdef","build":"release"}}`, shelf.Major))}, {ID: 2, Machine: "attic", Serves: true}})
	want := "it does not say what it can do, nor which satelle it runs, and the lead runs " + shelf.Newer
	if why, _ := w.Unfit(t.Context(), w.Role.Known()[1], engine.Action{}, "child", nil); why != want {
		t.Errorf("it says %q", why)
	}
}

func TestAHostOfTheReleaseBeforeIsGivenWorkAndIsNotFollowed(t *testing.T) {
	testutil.Beside(t)
	for name, before := range map[string]int64{"as the prime": 1, "as a worker": 2} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			shelf := newShelf()
			lines := []string{shelf.Newer, shelf.Older}
			lines[before-1] = hosttest.Silent
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			s.Line = lines[0]
			fl := s.Held()
			a, b := fl.Hosts[0], fl.Hosts[1]
			a.FollowKey()
			path := hosttest.Installed(t, shelf.Older)
			b.ServeProgram(path, lines[1])
			fl.BothWork()
			fl.OpenItem("sto_1", "sto_2")
			if at := b.OfHost(before); at.Program != "does not say which satelle it runs" || at.Differs {
				t.Errorf("status says %+v", at)
			}
			if before == 1 {
				b.Until("the other says why it does not follow", func() bool {
					return b.OfHost(2).Stays == "it does not follow the lead: the lead does not say which satelle it runs"
				})
			}
			hosttest.Holding(t, path, shelf.Older, "")
			if n := shelf.Requests(); n != 0 {
				t.Errorf("the releases were asked %d times", n)
			}
		})
	}
}

func TestTheOfferStillReadsAsTheReleaseBeforeReadsIt(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	var before struct {
		Items  int               `json:"items"`
		Full   string            `json:"full,omitempty"`
		Ends   bool              `json:"ends,omitempty"`
		Has    []string          `json:"has,omitempty"`
		Lacks  map[string]string `json:"lacks,omitempty"`
		Waits  map[string]string `json:"waits,omitempty"`
		Load   *cloud.Load       `json:"load,omitempty"`
		Places []string          `json:"places,omitempty"`
		Behind bool              `json:"behind,omitempty"`
	}
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Program.Starts(shelf.Older)
	if err := json.Unmarshal([]byte(offertest.Text(w.Offer(t.Context()))), &before); err != nil || before.Items != 0 {
		t.Errorf("a host that knows only its program is read as %+v %v", before, err)
	}
	w.CheckPasses()
	w.Able.Items, w.Able.Found["one"], w.Able.Found["two"] = 3, factory.Found{}, factory.Found{Fault: "no"}
	text := offertest.Text(w.Offer(t.Context()))
	if err := json.Unmarshal([]byte(text), &before); err != nil || before.Items != 3 || !slices.Equal(before.Has, []string{"one"}) || before.Lacks["two"] != "no" {
		t.Errorf("%s is read as %+v %v", text, before, err)
	}
	if !strings.Contains(text, fmt.Sprintf(`"runs":{"version":"%d.9.1","commit":"0123abcd","build":"release"}`, shelf.Major)) {
		t.Errorf("the offer is %s", text)
	}
}

func TestStatusStillAnswersWhenTheAgentsOfTheAppliedCommitCannotBeRead(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	_, b := s.PairOf(hosttest.WithAgents(t))
	source, err := b.Source()
	hosttest.Must(t, err)
	dir, err := b.Substrate(t.Context(), source)
	hosttest.Must(t, err)
	hosttest.Write(t, filepath.Join(dir, factory.AgentsFile), "of_a_later_release = 1\n"+hosttest.Read(t, dir, factory.AgentsFile))
	now, err := b.Status(t.Context())
	hosttest.Must(t, err)
	if !strings.Contains(now.Unread, "agents.toml") || now.Items == 0 || now.Agents == nil || len(now.Agents) != 0 {
		t.Errorf("status says %q, %d items and the agents %+v", now.Unread, now.Items, now.Agents)
	}
}

func TestAPrimeThatTellsOnlyItsVersionIsComparedByItAndNotFollowed(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	w := hosttest.NewTrial(t)
	w.FollowKey()
	path := hosttest.Installed(t, shelf.Older)
	w.Program.Starts(shelf.Older)
	for minor, want := range map[string]string{"9.1": "", "9.2": "says no more than that number"} {
		prime := cloud.Host{ID: 1, Machine: "nut", Prime: true, Version: fmt.Sprintf("%d.%s", shelf.Major, minor)}
		w.Role.Know([]cloud.Host{prime, {ID: 2, Machine: "attic", This: true}})
		why := w.Looks(path)
		if want == "" && why != "" || !strings.Contains(why, want) {
			t.Errorf("beside %s it says %q", prime.Version, why)
		}
		this := cloud.Host{ID: 2, Offer: w.Offer(t.Context())}
		if at := this.Compared([]cloud.Host{prime, this}); at.Differs != (want != "") {
			t.Errorf("beside %s it is shown as %+v", prime.Version, at)
		}
	}
	if n := shelf.Requests(); n != 0 {
		t.Errorf("the releases were asked %d times", n)
	}
	hosttest.Holding(t, path, shelf.Older, "")
}

func TestMachinesTakeTheReleaseOfThePrimeOneAfterTheOther(t *testing.T) {
	testutil.Beside(t)
	begins := func(t *testing.T) (*hosttest.Shelf, *hosttest.Member, func(), []*hosttest.Following) {
		t.Helper()
		shelf := newShelf()
		shelf.Ship("9.2", hosttest.Says(shelf.Newer))
		a, letGo, others := hosttest.NewSite(t, cloudtest.Migrated(t)).Followed(shelf)
		return shelf, a, letGo, others
	}
	t.Run("each when the one before has its state", func(t *testing.T) {
		testutil.Beside(t)
		shelf, a, letGo, others := begins(t)
		for _, o := range others {
			o.Follows(shelf.Older)
		}
		for i, o := range others {
			a.LetsWait(shelf, others[i:]...)
			letGo()
			letGo = o.GoesOnAs(shelf.Newer)
		}
		letGo()
		a.Until("all run the release", func() bool {
			return a.Program.Given() == nil && !slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool { return h.Compared(a.Role.Known()).Differs || h.Making() })
		})
	})
	t.Run("one that cannot take it and one that is late", func(t *testing.T) {
		testutil.Beside(t)
		shelf, a, letGo, others := begins(t)
		hosttest.Write(t, others[0].Path, hosttest.Says(shelf.Line("9.3 release")))
		for _, o := range others {
			o.Follows(shelf.Older)
		}
		a.LetsWait(shelf, others[1:]...)
		letGo()
		others[1].GoesOnAs(shelf.Newer)
		if why := a.OfHost(2).Stays; !strings.Contains(why, "which is not newer") {
			t.Errorf("of the first one status says %q", why)
		}
		a.LetsWait(shelf, others[2])
		a.Program.Mu.Lock()
		a.Program.Turn.Since = a.Program.Turn.Since.Add(-factory.Fetching)
		a.Program.Mu.Unlock()
		others[2].Replaced()
	})
	t.Run("one that cannot read the applied commit does not wait", func(t *testing.T) {
		testutil.Beside(t)
		shelf, a, _, others := begins(t)
		source, err := others[0].Source()
		hosttest.Must(t, err)
		dir, err := others[0].Substrate(t.Context(), source)
		hosttest.Must(t, err)
		hosttest.Write(t, filepath.Join(dir, factory.ConfigFile), "of_a_later_release = 1\n"+hosttest.Read(t, dir, factory.ConfigFile))
		for _, o := range others {
			o.Follows(shelf.Older)
		}
		others[0].Replaced()
		a.LetsWait(shelf, others[1:]...)
		if !a.MakesState() {
			t.Error("the state of the prime is in place already, so this shows nothing")
		}
	})
	t.Run("one that is gone", func(t *testing.T) {
		testutil.Beside(t)
		shelf, a, letGo, others := begins(t)
		for _, o := range others[1:] {
			o.Follows(shelf.Older)
		}
		letGo()
		others[1].Replaced()
		a.LetsWait(shelf, others[2])
		others[2].Replaced()
	})
}

func TestAMachineThatWaitsForItsTurnGoesOnWorking(t *testing.T) {
	testutil.Beside(t)
	shelf := newShelf()
	shelf.Ship("9.2", hosttest.Says(shelf.Newer))
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Hands = true
	fl := s.Held()
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.FollowKey()
	a.SentAll()
	path := hosttest.Installed(t, shelf.Older)
	letGo := a.ComesBack(shelf.Newer)
	over := b.ServeProgram(path, shelf.Older)
	for _, m := range []*hosttest.Member{a, b} {
		m.Until("status says that it waits", func() bool { return m.OfHost(2).Waits })
	}
	fl.BothWork()
	fl.OpenItem("sto_1", "sto_2")
	if !b.OfHost(2).Waits {
		t.Error("it waits no more, so this shows nothing")
	}
	hosttest.Holding(t, path, shelf.Older, "")
	letGo()
	(&hosttest.Following{Member: b, Over: over}).Replaced()
}
