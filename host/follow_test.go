package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
)

const silent = "satelle "

func says(line string) string { return "#!/bin/sh\necho " + line + "\n" }

type shelf struct {
	major int
	older string
	newer string
}

var shelves struct {
	mu    sync.Mutex
	last  int
	files map[string]string
	asked []string
}

func serveShelves() (stop func()) {
	shelves.last, shelves.files = 10, map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shelves.mu.Lock()
		defer shelves.mu.Unlock()
		shelves.asked = append(shelves.asked, r.URL.Path)
		text, found := shelves.files[r.URL.Path]
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(text))
	}))
	os.Setenv("SATELLE_RELEASE_BASE", server.URL)
	return server.Close
}

func newShelf() *shelf {
	shelves.mu.Lock()
	defer shelves.mu.Unlock()
	shelves.last++
	s := &shelf{major: shelves.last}
	s.older, s.newer = s.line("9.1 commit 0123abcd release"), s.line("9.2 commit 4567cdef release")
	return s
}

func (s *shelf) line(rest string) string { return fmt.Sprintf("satelle %d.%s", s.major, rest) }

func (s *shelf) shipAs(rest, program, summed string) {
	shelves.mu.Lock()
	defer shelves.mu.Unlock()
	asset := "satelle-" + runtime.GOOS + "-" + runtime.GOARCH
	from := fmt.Sprintf("/download/v%d.%s/", s.major, rest)
	shelves.files[from+asset] = program
	shelves.files[from+"SHA256SUMS"] = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(summed)), asset)
}

func (s *shelf) ship(rest, program string) { s.shipAs(rest, program, program) }

func (s *shelf) requests() (n int) {
	shelves.mu.Lock()
	defer shelves.mu.Unlock()
	for _, path := range shelves.asked {
		if strings.HasPrefix(path, fmt.Sprintf("/download/v%d.", s.major)) || strings.Contains(path, "latest") {
			n++
		}
	}
	return n
}

func installed(t *testing.T, line string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "satelle")
	write(t, path, says(line))
	must(t, os.Chmod(path, 0o755))
	return path
}

func holding(t *testing.T, path, line, before string) {
	t.Helper()
	want := map[string]string{"satelle": says(line)}
	if before != "" {
		want["satelle.prev"] = says(before)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	must(t, err)
	for _, file := range files {
		if got := read(t, filepath.Dir(path), file.Name()); got != want[file.Name()] {
			t.Errorf("%s holds %q", file.Name(), got)
		}
	}
	if len(files) != len(want) {
		t.Errorf("there are %d files and not %d", len(files), len(want))
	}
}

func (m *member) serveProgram(path, line string) (over chan error) {
	m.t.Helper()
	m.reopens()
	ctx, cancel := context.WithCancel(context.Background())
	over = make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		over <- m.serveAs(ctx, path, line, func(s string) { m.said.Write([]byte(s + "\n")) })
	}()
	m.stop = func() { cancel(); <-ended }
	m.t.Cleanup(m.stop)
	return over
}

func (w *trial) followKey() {
	w.t.Helper()
	w.edit(configFile, "[machine]", "[machine]\nfollow_prime = true")
	git(w.t, w.Root, "commit", "--quiet", "--all", "-m", "Follow")
	w.apply()
}

func (w *trial) besides(prime string) {
	w.t.Helper()
	var offer offertest.Received
	if prime != silent {
		var err error
		offer, err = offers.Write(offers.Offer{Items: 1, Runs: programOf(prime), Turn: &cloud.Turn{Host: 2, Release: prime}})
		must(w.t, err)
	}
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", Prime: true, Serves: true, Offer: offer}, {ID: 2, Machine: "attic", This: true, Serves: true}})
}

func (w *trial) looks(path string) string {
	w.t.Helper()
	w.followPrime(w.t.Context(), path, func(string) {})
	return w.running().Stays
}

func (m *member) ofHost(id int64) cloud.Compared {
	m.t.Helper()
	now, err := m.Status(m.t.Context())
	must(m.t, err)
	for _, h := range now.Joined.Hosts {
		if h.ID == id {
			return h.Compared(now.Joined.Hosts)
		}
	}
	return cloud.Compared{}
}

func (s *site) held() *fleet {
	s.t.Helper()
	return s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
}

func (fl *fleet) open(ids ...string) {
	fl.t.Helper()
	for _, id := range ids {
		write(fl.t, filepath.Join(fl.stage, "open-"+id), "")
	}
	for _, id := range ids {
		fl.hosts[0].until(id+" ends", func() bool { return fl.hosts[0].ended(id) })
	}
}

func (fl *fleet) bothWork() {
	fl.t.Helper()
	fl.ready()
	a := fl.hosts[0]
	a.until("the check of the first one passes", func() bool { return a.checkNow().State == cloud.CheckPassed })
	for i, id := range []string{"sto_1", "sto_2"} {
		a.raise(id)
		a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
		if want := fmt.Sprintf("host %d", i+1); a.runs(id) != want {
			fl.t.Fatalf("%s is with %s and not with %s", id, a.runs(id), want)
		}
	}
}

func TestEachHostTellsTheHubWhichProgramItRuns(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		shelf := newShelf()
		s := memorySite(t)
		s.line = shelf.newer
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		b.serveProgram(installed(t, shelf.older), shelf.older)
		for _, m := range []*member{a, b} {
			m.until("status names both programs", func() bool {
				return m.ofHost(1) == cloud.Compared{Program: shelf.newer} && m.ofHost(2) == cloud.Compared{Program: shelf.older, Differs: true}
			})
		}
		hosts, err := a.askHosts(t.Context(), a.server, "trial")
		must(t, err)
		if got := hosts[1].Runs(); got == nil || *got != (cloud.Program{Version: fmt.Sprintf("%d.9.1", shelf.major), Commit: "0123abcd", Build: "release"}) {
			t.Errorf("the hub holds %+v", got)
		}
	})
}

func TestWithoutTheKeyNothingIsFetchedOrChanged(t *testing.T) {
	t.Parallel()
	shelf := newShelf()
	shelf.ship("9.2", says(shelf.newer))
	w := newTrial(t)
	w.apply()
	path := installed(t, shelf.older)
	w.program.starts(shelf.older)
	w.besides(shelf.newer)
	for range 3 {
		if why := w.looks(path); why != "" {
			t.Errorf("it says %q", why)
		}
	}
	if n := shelf.requests(); n != 0 {
		t.Errorf("the releases were asked %d times", n)
	}
	holding(t, path, shelf.older, "")

	w.followKey()
	if why := w.looks(path); why != "" {
		t.Errorf("with the key it says %q", why)
	}
	holding(t, path, shelf.newer, shelf.older)
}

func TestTheKeyIsReadFromAFileWithAnUnknownKey(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.followKey()
	source, err := w.source()
	must(t, err)
	dir, err := w.substrate(t.Context(), source)
	must(t, err)
	if why := w.unreadable(t.Context(), source); why != "" {
		t.Errorf("a file that can be read is said to be unreadable: %s", why)
	}
	write(t, filepath.Join(dir, configFile), "of_a_later_release = 1\n"+read(t, dir, configFile))
	if why := w.unreadable(t.Context(), source); why != fmt.Sprintf("the applied commit %.12s: satelle.toml: unknown key of_a_later_release", source) {
		t.Errorf("it says %q", why)
	}
	if follows, err := w.follows(t.Context()); !follows || err != nil {
		t.Errorf("the key is not read: %v", err)
	}
	if why := w.unreadable(t.Context(), strings.Repeat("0", 40)); why != "" {
		t.Errorf("a commit that is not here is said to be unreadable: %s", why)
	}
}

func TestWorkUnderWayEndsOnceBeforeTheHostGoesOn(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		shelf := newShelf()
		shelf.ship("9.2", says(shelf.newer))
		s := memorySite(t)
		s.line = shelf.newer
		fl := s.held()
		a, b := fl.hosts[0], fl.hosts[1]
		path := installed(t, shelf.older)
		over := b.serveProgram(path, shelf.older)
		a.until("the prime knows the older program", func() bool { return a.ofHost(2).Differs })
		fl.bothWork()
		a.followKey()
		b.until("serve waits to go on", func() bool { now, err := b.Status(t.Context()); return err == nil && now.Change != nil })
		holding(t, path, shelf.newer, shelf.older)
		select {
		case err := <-over:
			t.Fatalf("serve did not wait for its work: %v", err)
		default:
		}
		write(t, filepath.Join(fl.stage, "open-sto_2"), "")
		b.goesOn(over)
		fl.open("sto_1", "sto_2")
		for _, id := range []string{"sto_1", "sto_2"} {
			if n := a.starts(id, "first"); n != 1 || len(a.did(id, engine.OpLapsed)) != 0 {
				t.Errorf("the first step of %s was started %d times, and lapsed as %+v", id, n, a.did(id, engine.OpLapsed))
			}
		}
		a.until("both run the same", func() bool { return a.ofHost(2) == cloud.Compared{Program: shelf.newer} })
		if n := shelf.requests(); n != 2 {
			t.Errorf("the releases were asked %d times", n)
		}
	})
}

func TestAnOlderReleaseABuildThatIsNoneAndAnotherCommitAreNotTaken(t *testing.T) {
	t.Parallel()
	shelf := newShelf()
	w := newTrial(t)
	w.followKey()
	for _, c := range []struct{ name, prime, here, want string }{
		{"older", shelf.line("9.0 commit 0123abcd release"), shelf.older, "which is not newer"},
		{"another commit of the same number", shelf.line("9.1 commit 4567cdef release"), shelf.older, "which is not newer"},
		{"a build of a person", shelf.line("9.2 commit 4567cdef dev"), shelf.older, "which is no release"},
		{"no build", "satelle dev dev", shelf.older, "which is no release"},
		{"a version of a branch", shelf.line("9.2-dev commit 4567cdef release"), shelf.older, "which is no release"},
		{"no number here", shelf.newer, "satelle dev dev", "which has no number to compare"},
		{"a prime of the release before", silent, shelf.older, "does not say which satelle it runs"},
	} {
		path := installed(t, c.here)
		w.program.starts(c.here)
		w.besides(c.prime)
		if why := w.looks(path); !strings.Contains(why, c.want) {
			t.Errorf("%s: it says %q", c.name, why)
		}
		holding(t, path, c.here, "")
	}
	if n := shelf.requests(); n != 0 {
		t.Errorf("the releases were asked %d times", n)
	}

	shelf.ship("9.2", says(shelf.line("9.2 commit 89ab0000 release")))
	path := installed(t, shelf.older)
	w.program.starts(shelf.older)
	w.besides(shelf.newer)
	if why := w.looks(path); !strings.Contains(why, "says that it is "+shelf.line("9.2 commit 89ab0000 release")+", and the lead runs "+shelf.newer) {
		t.Errorf("a release of another commit: it says %q", why)
	}
	holding(t, path, shelf.older, "")

	shelf.ship("9.2", says(shelf.newer))
	ahead := installed(t, shelf.line("9.3 commit 0123abcd release"))
	w.program.starts(shelf.older)
	if why := w.looks(ahead); !strings.Contains(why, "which is not newer") {
		t.Errorf("a newer program was put here and serve does not run it yet: it says %q", why)
	}
	holding(t, ahead, shelf.line("9.3 commit 0123abcd release"), "")
}

func TestAHostThatCannotFollowSaysWhyAndTriesOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		shelf := newShelf()
		w := newTrial(t)
		w.followKey()
		path := installed(t, shelf.older)
		w.program.starts(shelf.older)
		refused := func(prime, want string) {
			t.Helper()
			before := shelf.requests()
			w.besides(prime)
			why := w.looks(path)
			if !strings.Contains(why, want) {
				t.Errorf("it says %q and not %q", why, want)
			}
			asked := shelf.requests()
			for range 3 {
				if again := w.looks(path); again != why {
					t.Errorf("then it says %q", again)
				}
			}
			if asked == before || shelf.requests() != asked {
				t.Errorf("the releases were asked %d times and then %d more", asked-before, shelf.requests()-asked)
			}
			holding(t, path, shelf.older, "")
		}
		refused(shelf.newer, "SHA256SUMS answers 404")
		shelf.shipAs("9.3", says(shelf.line("9.3 release")), "something else")
		refused(shelf.line("9.3 release"), "the checksum of satelle-")
		shelf.ship("9.4", "this is no program")
		refused(shelf.line("9.4 release"), "does not run")
		shelf.ship("9.2", says(shelf.newer))
		asked := shelf.requests()
		w.besides(shelf.newer)
		if why := w.looks(path); !strings.Contains(why, "404") || shelf.requests() != asked {
			t.Errorf("a prime that goes back and forth is tried again: %q", why)
		}

		if os.Geteuid() != 0 {
			shelf.ship("9.5", says(shelf.line("9.5 release")))
			must(t, os.Chmod(filepath.Dir(path), 0o555))
			refused(shelf.line("9.5 release"), "permission denied")
			must(t, os.Chmod(filepath.Dir(path), 0o755))
		}

		letGo, err := holdProgram(path)
		must(t, err)
		shelf.ship("9.6", says(shelf.line("9.6 release")))
		asked = shelf.requests()
		w.besides(shelf.line("9.6 release"))
		if why := w.looks(path); why != "" {
			t.Errorf("while another serve changes the program it says %q", why)
		}
		holding(t, path, shelf.older, "")
		letGo()
		for end := time.Now().Add(10 * time.Second); shelf.requests() == asked && time.Now().Before(end); time.Sleep(between) {
			if why := w.looks(path); why != "" {
				t.Fatalf("the next release is not tried: %q", why)
			}
		}
		holding(t, path, shelf.line("9.6 release"), shelf.older)
	})
}

func TestAProgramThatWasPutInPlaceAndDoesNotRunIsNamedAndNotFetchedAgain(t *testing.T) {
	t.Parallel()
	shelf := newShelf()
	w := newTrial(t)
	w.followKey()
	r := w.replaceable(0)
	path := installed(t, shelf.older)
	var err error
	r.change, err = w.watched(path, shelf.older)
	must(t, err)
	w.program.starts(shelf.older)
	mark := filepath.Join(t.TempDir(), "asked")
	shelf.ship("9.2", fmt.Sprintf("#!/bin/sh\n[ ! -e %q ] || exit 1\ntouch %q\necho %s\n", mark, mark, shelf.newer))
	w.besides(shelf.newer)
	if why := w.looks(path); why != "" {
		t.Fatalf("it is not put in place: %s", why)
	}
	must(t, r.step(t.Context()))
	asked := shelf.requests()
	for range 3 {
		if why := w.looks(path); !strings.Contains(why, "does not run") {
			t.Errorf("it says %q", why)
		}
	}
	if shelf.requests() != asked || r.Change != nil {
		t.Error("it is fetched again, or serve goes on as it")
	}
}

func TestAnotherFileThatDoesNotRunIsNotNamedAsTheReleaseOfThePrime(t *testing.T) {
	t.Parallel()
	shelf := newShelf()
	w := newTrial(t)
	w.followKey()
	r := w.replaceable(0)
	path := installed(t, shelf.older)
	var err error
	r.change, err = w.watched(path, shelf.older)
	must(t, err)
	w.program.starts(shelf.older)
	breaks := func() {
		t.Helper()
		other := filepath.Join(t.TempDir(), "other")
		write(t, other, "this is no program")
		must(t, os.Chmod(other, 0o755))
		must(t, os.Rename(other, path))
		must(t, r.step(t.Context()))
		if r.Change != nil {
			t.Error("serve goes on as a file that does not run")
		}
	}
	w.besides(shelf.newer)
	if why := w.looks(path); !strings.Contains(why, "404") {
		t.Fatalf("it says %q", why)
	}
	breaks()
	if why := w.looks(path); !strings.Contains(why, "404") || strings.Contains(why, "does not run") {
		t.Errorf("after a fetch that failed it says %q", why)
	}

	for minor, here := range map[string]string{"9.3": shelf.older, "9.4": shelf.line("9.4 release")} {
		line := shelf.line(minor + " release")
		shelf.ship(minor, says(line))
		write(t, path, says(here))
		w.besides(line)
		if why := w.looks(path); why != "" {
			t.Fatalf("%s is not in place: %s", minor, why)
		}
		breaks()
		if why := w.looks(path); !strings.HasPrefix(why, line+" was in place, and another file replaced it: ") || !strings.Contains(why, "does not run") {
			t.Errorf("after another file replaced it, it says %q", why)
		}
	}
	w.besides(shelf.newer)
	if why := w.looks(path); !strings.Contains(why, "404") {
		t.Errorf("the reason of the first release is now %q", why)
	}
}

func TestAHostThatCannotFollowGoesOnWithItsWork(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		shelf := newShelf()
		s := memorySite(t)
		s.line = shelf.newer
		fl := s.held()
		a, b := fl.hosts[0], fl.hosts[1]
		a.followKey()
		path := installed(t, shelf.older)
		b.serveProgram(path, shelf.older)
		for _, m := range []*member{a, b} {
			m.until("status says why it does not follow", func() bool {
				at := m.ofHost(2)
				return at.Differs && strings.Contains(at.Stays, "it does not follow the lead: "+shelf.line("9.2 is not taken, and nothing is changed: ")) && strings.Contains(at.Stays, "404")
			})
		}
		fl.bothWork()
		fl.open("sto_1", "sto_2")
		time.Sleep(again + brisk)
		if n := shelf.requests(); n != 1 {
			t.Errorf("the releases were asked %d times", n)
		}
		holding(t, path, shelf.older, "")
	})
}

func TestStatusNamesBothVersionsWhenAHostCannotReadTheAppliedCommit(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		shelf := newShelf()
		s := memorySite(t)
		s.line = shelf.newer
		fl := s.held()
		a, b := fl.hosts[0], fl.hosts[1]
		b.serveProgram(installed(t, shelf.older), shelf.older)
		fl.ready()
		source, err := b.source()
		must(t, err)
		dir, err := b.substrate(t.Context(), source)
		must(t, err)
		write(t, filepath.Join(dir, configFile), "of_a_later_release = 1\n"+read(t, dir, configFile))
		fault := fmt.Sprintf("the applied commit %.12s: satelle.toml: unknown key of_a_later_release", source)
		want := "it runs " + shelf.older + ", which cannot read " + fault + ", and the lead runs " + shelf.newer
		a.until("the prime knows", func() bool { return a.ofHost(2).Unread == want })
		a.raise("sto_1")
		a.until("the prime works", a.started("sto_1"))
		a.raise("sto_2")
		for _, m := range fl.hosts {
			m.until("status says why no work goes there", func() bool {
				now, err := m.Status(t.Context())
				must(t, err)
				return slices.ContainsFunc(append(now.Places, now.Waits...), func(l Line) bool { return l.Item == "sto_2" && strings.Contains(l.What, "m2: "+want) }) ||
					m == b && now.Unread == fault && now.Name == "trial" && m.ofHost(2).Unread == want
			})
		}
		fl.open("sto_1", "sto_2")
		for _, step := range append(a.did("sto_1", engine.OpStarted), a.did("sto_2", engine.OpStarted)...) {
			if step.Worker != "host 1" {
				t.Errorf("%s was given %s", step.Worker, step.Step)
			}
		}
	})
}

func TestAHostThatSaysNothingIsNamedWithTheProgramOfThePrime(t *testing.T) {
	t.Parallel()
	shelf := newShelf()
	w := newTrial(t)
	w.apply()
	w.role.know([]cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true, Offer: offertest.Of(fmt.Sprintf(`{"runs":{"version":"%d.9.2","commit":"4567cdef","build":"release"}}`, shelf.major))}, {ID: 2, Machine: "attic", Serves: true}})
	want := "it does not say what it can do, nor which satelle it runs, and the lead runs " + shelf.newer
	if why, _ := w.unfit(t.Context(), w.role.known()[1], engine.Action{}, "child", nil); why != want {
		t.Errorf("it says %q", why)
	}
}

func TestAHostOfTheReleaseBeforeIsGivenWorkAndIsNotFollowed(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]int64{"as the prime": 1, "as a worker": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				shelf := newShelf()
				lines := []string{shelf.newer, shelf.older}
				lines[before-1] = silent
				s := memorySite(t)
				s.line = lines[0]
				fl := s.held()
				a, b := fl.hosts[0], fl.hosts[1]
				a.followKey()
				path := installed(t, shelf.older)
				b.serveProgram(path, lines[1])
				fl.bothWork()
				fl.open("sto_1", "sto_2")
				if at := b.ofHost(before); at.Program != "does not say which satelle it runs" || at.Differs {
					t.Errorf("status says %+v", at)
				}
				if before == 1 {
					b.until("the other says why it does not follow", func() bool {
						return b.ofHost(2).Stays == "it does not follow the lead: the lead does not say which satelle it runs"
					})
				}
				holding(t, path, shelf.older, "")
				if n := shelf.requests(); n != 0 {
					t.Errorf("the releases were asked %d times", n)
				}
			})
		})
	}
}

func TestTheOfferStillReadsAsTheReleaseBeforeReadsIt(t *testing.T) {
	t.Parallel()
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
	w := newTrial(t)
	w.apply()
	w.program.starts(shelf.older)
	if err := json.Unmarshal([]byte(offertest.Text(w.offer(t.Context()))), &before); err != nil || before.Items != 0 {
		t.Errorf("a host that knows only its program is read as %+v %v", before, err)
	}
	w.checkPasses()
	w.able.items, w.able.found["one"], w.able.found["two"] = 3, finding{}, finding{fault: "no"}
	text := offertest.Text(w.offer(t.Context()))
	if err := json.Unmarshal([]byte(text), &before); err != nil || before.Items != 3 || !slices.Equal(before.Has, []string{"one"}) || before.Lacks["two"] != "no" {
		t.Errorf("%s is read as %+v %v", text, before, err)
	}
	if !strings.Contains(text, fmt.Sprintf(`"runs":{"version":"%d.9.1","commit":"0123abcd","build":"release"}`, shelf.major)) {
		t.Errorf("the offer is %s", text)
	}
}

func TestStatusStillAnswersWhenTheAgentsOfTheAppliedCommitCannotBeRead(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		_, b := s.pairOf(withAgents(t))
		source, err := b.source()
		must(t, err)
		dir, err := b.substrate(t.Context(), source)
		must(t, err)
		write(t, filepath.Join(dir, agentsFile), "of_a_later_release = 1\n"+read(t, dir, agentsFile))
		now, err := b.Status(t.Context())
		must(t, err)
		if !strings.Contains(now.Unread, "agents.toml") || now.Items == 0 || now.Agents == nil || len(now.Agents) != 0 {
			t.Errorf("status says %q, %d items and the agents %+v", now.Unread, now.Items, now.Agents)
		}
	})
}

func TestAPrimeThatTellsOnlyItsVersionIsComparedByItAndNotFollowed(t *testing.T) {
	t.Parallel()
	shelf := newShelf()
	w := newTrial(t)
	w.followKey()
	path := installed(t, shelf.older)
	w.program.starts(shelf.older)
	for minor, want := range map[string]string{"9.1": "", "9.2": "says no more than that number"} {
		prime := cloud.Host{ID: 1, Machine: "nut", Prime: true, Version: fmt.Sprintf("%d.%s", shelf.major, minor)}
		w.role.know([]cloud.Host{prime, {ID: 2, Machine: "attic", This: true}})
		why := w.looks(path)
		if want == "" && why != "" || !strings.Contains(why, want) {
			t.Errorf("beside %s it says %q", prime.Version, why)
		}
		this := cloud.Host{ID: 2, Offer: w.offer(t.Context())}
		if at := this.Compared([]cloud.Host{prime, this}); at.Differs != (want != "") {
			t.Errorf("beside %s it is shown as %+v", prime.Version, at)
		}
	}
	if n := shelf.requests(); n != 0 {
		t.Errorf("the releases were asked %d times", n)
	}
	holding(t, path, shelf.older, "")
}

type following struct {
	*member
	path string
	over chan error
}

func (s *site) followed(shelf *shelf) (a *member, letGo func(), others []*following) {
	s.t.Helper()
	w := newSmall(s.t)
	w.followKey()
	for i := range 4 {
		of := w
		if i != 0 {
			of = w.clone()
		}
		m := s.member(of, false)
		_, err := m.Join(s.t.Context(), m.server, "")
		must(s.t, err)
		if i == 0 {
			a = m
			a.serveNext(takes)
			a.says("this machine is prime under number")
			continue
		}
		others = append(others, &following{member: m, path: installed(s.t, shelf.older)})
	}
	a.sentAll()
	letGo = a.comesBack(shelf.newer)
	a.until("the prime leads", a.mayAct)
	return a, letGo, others
}

func (o *following) follows(line string) {
	o.t.Helper()
	o.over = o.serveProgram(o.path, line)
	o.says("(machine 1) is prime under number")
}

func (o *following) goesOnAs(line string) (letGo func()) {
	o.t.Helper()
	o.replaced()
	letGo = o.holdsState(line)
	o.follows(line)
	return letGo
}

func (o *following) replaced() {
	o.t.Helper()
	o.until("it takes the release", func() bool {
		select {
		case err := <-o.over:
			if !errors.As(err, new(Replaced)) {
				o.t.Fatalf("serve ended with %v", err)
			}
			return true
		default:
			return false
		}
	})
}

func (a *member) letsWait(shelf *shelf, others ...*following) {
	a.t.Helper()
	waits := func() bool {
		return !slices.ContainsFunc(others, func(o *following) bool {
			h := o.role.this()
			return !a.ofHost(h).Waits || !o.ofHost(h).Waits
		})
	}
	a.until("the others wait for their turn", waits)
	time.Sleep(again + 2*time.Second)
	if !waits() {
		a.t.Error("a machine does not wait for its turn any more")
	}
	for _, o := range others {
		holding(a.t, o.path, shelf.older, "")
	}
}

func TestMachinesTakeTheReleaseOfThePrimeOneAfterTheOther(t *testing.T) {
	t.Parallel()
	begins := func(t *testing.T) (*shelf, *member, func(), []*following) {
		t.Helper()
		shelf := newShelf()
		shelf.ship("9.2", says(shelf.newer))
		a, letGo, others := memorySite(t).followed(shelf)
		return shelf, a, letGo, others
	}
	t.Run("each when the one before has its state", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			shelf, a, letGo, others := begins(t)
			for _, o := range others {
				o.follows(shelf.older)
			}
			for i, o := range others {
				a.letsWait(shelf, others[i:]...)
				letGo()
				letGo = o.goesOnAs(shelf.newer)
			}
			letGo()
			a.until("all run the release", func() bool {
				return a.program.given() == nil && !slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { return h.Compared(a.role.known()).Differs || h.Making() })
			})
		})
	})
	t.Run("one that cannot take it and one that is late", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			shelf, a, letGo, others := begins(t)
			write(t, others[0].path, says(shelf.line("9.3 release")))
			for _, o := range others {
				o.follows(shelf.older)
			}
			a.until("the first one waits for its turn too", func() bool { return a.ofHost(2).Waits })
			a.letsWait(shelf, others[1:]...)
			letGo()
			others[1].goesOnAs(shelf.newer)
			if why := a.ofHost(2).Stays; !strings.Contains(why, "which is not newer") {
				t.Errorf("of the first one status says %q", why)
			}
			a.letsWait(shelf, others[2])
			a.program.mu.Lock()
			a.program.turn.Since = a.program.turn.Since.Add(-fetching)
			a.program.mu.Unlock()
			others[2].replaced()
		})
	})
	t.Run("one that cannot read the applied commit does not wait", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			shelf, a, _, others := begins(t)
			source, err := others[0].source()
			must(t, err)
			dir, err := others[0].substrate(t.Context(), source)
			must(t, err)
			write(t, filepath.Join(dir, configFile), "of_a_later_release = 1\n"+read(t, dir, configFile))
			for _, o := range others {
				o.follows(shelf.older)
			}
			others[0].replaced()
			a.letsWait(shelf, others[1:]...)
			if !a.makesState() {
				t.Error("the state of the prime is in place already, so this shows nothing")
			}
		})
	})
	t.Run("one that is gone", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			shelf, a, letGo, others := begins(t)
			for _, o := range others[1:] {
				o.follows(shelf.older)
			}
			a.letsWait(shelf, others[1:]...)
			letGo()
			others[1].replaced()
			a.letsWait(shelf, others[2])
			others[2].replaced()
		})
	})
}

func TestAMachineThatWaitsForItsTurnGoesOnWorking(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		shelf := newShelf()
		shelf.ship("9.2", says(shelf.newer))
		s := memorySite(t)
		s.hands = true
		fl := s.held()
		a, b := fl.hosts[0], fl.hosts[1]
		a.followKey()
		a.sentAll()
		path := installed(t, shelf.older)
		letGo := a.comesBack(shelf.newer)
		over := b.serveProgram(path, shelf.older)
		for _, m := range []*member{a, b} {
			m.until("status says that it waits", func() bool { return m.ofHost(2).Waits })
		}
		fl.bothWork()
		fl.open("sto_1", "sto_2")
		if !b.ofHost(2).Waits {
			t.Error("it waits no more, so this shows nothing")
		}
		holding(t, path, shelf.older, "")
		letGo()
		(&following{member: b, over: over}).replaced()
	})
}
