package hosttest

import (
	"context"
	"crypto/sha256"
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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
)

const Silent = "satelle "

func Says(line string) string { return "#!/bin/sh\necho " + line + "\n" }

type Shelf struct {
	Major int
	Older string
	Newer string
}

var Shelves struct {
	Mu    sync.Mutex
	Last  int
	files map[string]string
	asked []string
}

func serveShelves() (stop func()) {
	Shelves.Last, Shelves.files = 10, map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Shelves.Mu.Lock()
		defer Shelves.Mu.Unlock()
		Shelves.asked = append(Shelves.asked, r.URL.Path)
		text, found := Shelves.files[r.URL.Path]
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(text))
	}))
	os.Setenv("SATELLE_RELEASE_BASE", server.URL)
	return server.Close
}

func (s *Shelf) Line(rest string) string { return fmt.Sprintf("satelle %d.%s", s.Major, rest) }

func (s *Shelf) ShipAs(rest, program, summed string) {
	Shelves.Mu.Lock()
	defer Shelves.Mu.Unlock()
	asset := "satelle-" + runtime.GOOS + "-" + runtime.GOARCH
	from := fmt.Sprintf("/download/v%d.%s/", s.Major, rest)
	Shelves.files[from+asset] = program
	Shelves.files[from+"SHA256SUMS"] = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(summed)), asset)
}

func (s *Shelf) Ship(rest, program string) { s.ShipAs(rest, program, program) }

func (s *Shelf) Requests() (n int) {
	Shelves.Mu.Lock()
	defer Shelves.Mu.Unlock()
	for _, path := range Shelves.asked {
		if strings.HasPrefix(path, fmt.Sprintf("/download/v%d.", s.Major)) || strings.Contains(path, "latest") {
			n++
		}
	}
	return n
}

func Installed(t *testing.T, line string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "satelle")
	Write(t, path, Says(line))
	Must(t, os.Chmod(path, 0o755))
	return path
}

func Holding(t *testing.T, path, line, before string) {
	t.Helper()
	want := map[string]string{"satelle": Says(line)}
	if before != "" {
		want["satelle.prev"] = Says(before)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	Must(t, err)
	for _, file := range files {
		if got := Read(t, filepath.Dir(path), file.Name()); got != want[file.Name()] {
			t.Errorf("%s holds %q", file.Name(), got)
		}
	}
	if len(files) != len(want) {
		t.Errorf("there are %d files and not %d", len(files), len(want))
	}
}

func (m *Member) ServeProgram(path, line string) (over chan error) {
	m.T.Helper()
	m.Reopens()
	ctx, cancel := context.WithCancel(context.Background())
	over = make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		over <- m.ServeAs(ctx, path, line, func(s string) { m.Said.Write([]byte(s + "\n")) })
	}()
	m.Stop = func() { cancel(); <-ended }
	m.T.Cleanup(m.Stop)
	return over
}

func (w *Trial) FollowKey() {
	w.T.Helper()
	w.Edit(factory.ConfigFile, "[machine]", "[machine]\nfollow_prime = true")
	Git(w.T, w.Root, "commit", "--quiet", "--all", "-m", "Follow")
	w.ApplyNow()
}

func (w *Trial) Besides(prime string) {
	w.T.Helper()
	var offer offertest.Received
	if prime != Silent {
		var err error
		offer, err = offers.Write(offers.Offer{Items: 1, Runs: factory.ProgramOf(prime), Turn: &cloud.Turn{Host: 2, Release: prime}})
		Must(w.T, err)
	}
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", Prime: true, Serves: true, Offer: offer}, {ID: 2, Machine: "attic", This: true, Serves: true}})
}

func (w *Trial) Looks(path string) string {
	w.T.Helper()
	w.FollowPrime(w.T.Context(), path, func(string) {})
	return w.Running().Stays
}

func (m *Member) OfHost(id int64) cloud.Compared {
	m.T.Helper()
	now, err := m.Status(m.T.Context())
	Must(m.T, err)
	for _, h := range now.Joined.Hosts {
		if h.ID == id {
			return h.Compared(now.Joined.Hosts)
		}
	}
	return cloud.Compared{}
}

func (s *Site) Held() *Fleet {
	s.T.Helper()
	return s.Fleet(2, "", map[string]string{"small.toml": TwoSteps, "rules.toml": Seen}, map[string]string{"hold": Hold, "look": "test -e made-$SATELLE_ITEM\n"})
}

func (fl *Fleet) OpenItem(ids ...string) {
	fl.T.Helper()
	for _, id := range ids {
		Write(fl.T, filepath.Join(fl.Folder, "open-"+id), "")
	}
	for _, id := range ids {
		fl.Hosts[0].Until(id+" ends", func() bool { return fl.Hosts[0].Ended(id) })
	}
}

func (fl *Fleet) BothWork() {
	fl.T.Helper()
	fl.Ready()
	a := fl.Hosts[0]
	a.Until("the check of the first one passes", func() bool { return a.CheckNow().State == cloud.CheckPassed })
	for i, id := range []string{"sto_1", "sto_2"} {
		a.RaiseAt(id)
		a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
		if want := fmt.Sprintf("host %d", i+1); a.Runs(id) != want {
			fl.T.Fatalf("%s is with %s and not with %s", id, a.Runs(id), want)
		}
	}
}

type Following struct {
	*Member
	Path string
	Over chan error
}

func (s *Site) Followed(shelf *Shelf) (a *Member, letGo func(), others []*Following) {
	s.T.Helper()
	w := NewSmall(s.T)
	w.FollowKey()
	for i := range 4 {
		of := w
		if i != 0 {
			of = w.Clone()
		}
		m := s.Member(of, false)
		_, err := m.Join(s.T.Context(), m.Server, "")
		Must(s.T, err)
		if i == 0 {
			a = m
			a.ServeNext(Takes)
			a.Says("this machine is prime under number")
			continue
		}
		others = append(others, &Following{Member: m, Path: Installed(s.T, shelf.Older)})
	}
	a.SentAll()
	letGo = a.ComesBack(shelf.Newer)
	a.Until("the prime leads", a.MayAct)
	return a, letGo, others
}

func (o *Following) Follows(line string) {
	o.T.Helper()
	o.Over = o.ServeProgram(o.Path, line)
	o.Says("(machine 1) is prime under number")
}

func (o *Following) GoesOnAs(line string) (letGo func()) {
	o.T.Helper()
	o.Replaced()
	letGo = o.HoldsState(line)
	o.Follows(line)
	return letGo
}

func (o *Following) Replaced() {
	o.T.Helper()
	o.Until("it takes the release", func() bool {
		select {
		case err := <-o.Over:
			if !errors.As(err, new(lead.Replaced)) {
				o.T.Fatalf("serve ended with %v", err)
			}
			return true
		default:
			return false
		}
	})
}

func (a *Member) LetsWait(shelf *Shelf, others ...*Following) {
	a.T.Helper()
	waits := func() bool {
		return !slices.ContainsFunc(others, func(o *Following) bool {
			h := o.Role.This()
			return !a.OfHost(h).Waits || !o.OfHost(h).Waits
		})
	}
	a.Until("the others wait for their turn", waits)
	time.Sleep(factory.Again + 2*time.Second)
	if !waits() {
		a.T.Error("a machine does not wait for its turn any more")
	}
	for _, o := range others {
		Holding(a.T, o.Path, shelf.Older, "")
	}
}

func NewShelf() *Shelf {
	Shelves.Mu.Lock()
	defer Shelves.Mu.Unlock()
	Shelves.Last++
	s := &Shelf{Major: Shelves.Last}
	s.Older, s.Newer = s.Line("9.1 commit 0123abcd release"), s.Line("9.2 commit 4567cdef release")
	return s
}
