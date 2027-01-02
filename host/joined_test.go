package host

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *trial) events(n int) {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	had := len(events)
	for range n {
		events = ledger.Append(events, ledger.Event{At: "2026-12-22T00:00:00Z", Actor: "ann", ActorKind: ledger.KindPerson, Operation: "noted", Evidence: "{}"})
	}
	must(w.t, w.store.Append(events[had:]))
}

func login(t *testing.T, b *browsertest.Browser, server, pages string) {
	t.Helper()
	_, err := client.Login(t.Context(), server, false, func(_ string, args ...any) {
		for _, a := range args {
			if word, ok := a.(string); ok && regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`).MatchString(word) {
				cloudtest.Confirm(b, pages, word, "approve")
			}
		}
	})
	must(t, err)
}

func TestDoctorLooksForNoHubWhereTheServerAnswersMachines(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := cloudtest.New(t)
	var next http.Handler
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.HealthPath {
			json.NewEncoder(w).Encode(cloud.Health{Name: cloud.ServerName, Database: true})
			return
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	pages := s.StartServer(cloudtest.Ann, server.URL).URL
	to, err := url.Parse(pages)
	must(t, err)
	next = httputil.NewSingleHostReverseProxy(to)
	login(t, s.SignIn(pages, cloudtest.Ann), server.URL, pages)
	w := newTrial(t)
	w.apply()
	_, err = w.Join(t.Context(), "", "")
	must(t, err)
	found := func() (all []Finding) {
		d := &doctor{f: w.Factory}
		d.joined(t.Context())
		return d.findings
	}
	if got := found(); !reflect.DeepEqual(got, []Finding{{What: cloud.ServerName, Works: true}, {What: "sign-in", Works: true}}) {
		t.Errorf("doctor finds %+v", got)
	}
	server.Close()
	if got := found(); len(got) != 2 || got[0].What != cloud.ServerName || got[0].Works || !got[1].Missed {
		t.Errorf("of a server that is gone doctor finds %+v", got)
	}
}

func TestTheLedgerIsSentInOrderAndInBatchesAndAnotherOneIsRefused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := cloudtest.New(t)
	to, err := url.Parse(s.StartHub().URL)
	must(t, err)
	forward := httputil.NewSingleHostReverseProxy(to)
	batches, down := 0, false
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.EventsPath {
			batches++
			if down = down || batches == 2; down {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(hub.Close)
	server := s.StartServer(cloudtest.Ann, hub.URL).URL
	b := s.SignIn(server, cloudtest.Ann)
	login(t, b, server, server)

	w := newTrial(t)
	must(t, w.send(t.Context()))
	w.apply()
	w.events(1200)
	kept, err := w.store.Read(0)
	must(t, err)
	unsent := func(want int) {
		t.Helper()
		if j, err := w.Joined(); err != nil || int(j.Unsent) != want || j.Name != "trial" || j.SignedIn != "ann" {
			t.Fatalf("AC6: %+v %v, and %d events wait", j, err, want)
		}
	}
	_, err = w.Join(t.Context(), "", "")
	must(t, err)
	unsent(len(kept) - 1)
	holds(t, w.send(t.Context()), "502")
	unsent(len(kept) - 1 - batch)
	batches, down = 2, false
	must(t, w.send(t.Context()))
	unsent(0)
	if want := 2 + (len(kept)-1-batch+batch-1)/batch; batches != want {
		t.Errorf("AC5: %d batches were sent, and not %d", batches, want)
	}
	must(t, w.setJoined(func(*joined) *joined { return &joined{Server: server, Name: "trial", Sent: 1} }))
	must(t, w.send(t.Context()))
	unsent(0)
	must(t, w.sent(&joined{Server: "https://another.example", Name: "trial"}, 1))
	unsent(0)
	reader := s.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	defer reader.Close()
	var got []ledger.Event
	for {
		more, err := reader.Events(context.Background(), 1, "trial", uint64(len(got)))
		must(t, err)
		if len(more) == 0 {
			break
		}
		got = append(got, more...)
	}
	if !slices.Equal(got, kept) {
		t.Errorf("AC5: the server holds %d events of %d", len(got), len(kept))
	}

	other := newTrial(t)
	other.apply()
	_, err = other.Join(t.Context(), server, "")
	holds(t, err, "another factory has joined as trial")
	if j, err := other.Joined(); j != nil || err != nil {
		t.Errorf("AC5: a factory that was refused is joined: %+v %v", j, err)
	}
	must(t, other.setJoined(func(*joined) *joined { return &joined{Server: server, Name: "trial", Sent: 0} }))
	holds(t, other.send(t.Context()), "not the first of this ledger")
	_, err = other.Join(t.Context(), server, "")
	holds(t, err, "another factory has joined as trial")
}

func TestABatchIsBoundedInNumberAndSizeAndNeverEmpty(t *testing.T) {
	large := ledger.Event{Evidence: strings.Repeat("x", batchSize*2/3)}
	for want, events := range map[int][]ledger.Event{batch: make([]ledger.Event, batch+1), 1: {large, large, large}, 3: make([]ledger.Event, 3), 0: nil} {
		if got := len(next(events)); got != want {
			t.Errorf("a batch of %d events holds %d, and not %d", len(events), got, want)
		}
	}
	plain, result := ledger.Event{}, ledger.Event{Operation: engine.OpFinished}
	raised := ledger.Event{Operation: engine.OpCreated, Evidence: `{"Title":"one","From":"sto_1"}`}
	received := ledger.Event{Operation: engine.OpMessageReceived}
	reopened := ledger.Event{Operation: engine.OpMoved, Evidence: `{"To":"first","Cause":"message"}`}
	wide := raised
	wide.Evidence = `{"From":"sto_1","Text":"` + large.Evidence + `"}`
	for name, c := range map[string]struct {
		events []ledger.Event
		want   int
	}{
		"at the most events":       {slices.Concat(make([]ledger.Event, batch-1), []ledger.Event{result, raised, raised}), batch - 1},
		"at the largest size":      {[]ledger.Event{large, result, wide, raised}, 1},
		"larger than a batch":      {[]ledger.Event{result, wide, wide, wide, plain}, 4},
		"a message and its move":   {slices.Concat(make([]ledger.Event, batch-1), []ledger.Event{received, reopened}), batch - 1},
		"a move of its own":        {slices.Concat(make([]ledger.Event, batch-1), []ledger.Event{received, {Operation: engine.OpMoved, Evidence: `{"To":"first","Cause":"pass"}`}}), batch},
		"whole and with a story":   {[]ledger.Event{result, raised, plain}, 3},
		"a story of nobody's step": {[]ledger.Event{large, {Operation: engine.OpCreated, Evidence: `{"Title":"one"}`}, large}, 2},
	} {
		if got := len(next(c.events)); got != c.want {
			t.Errorf("a result and its stories, %s: a batch holds %d events, and not %d", name, got, c.want)
		}
	}
}

const (
	headNever  = -1
	allNever   = -2
	headBreaks = -3
)

func TestDoctorNamesAServiceThatDoesNotAnswerAndWhatMendsIt(t *testing.T) {
	service := func(name string, database bool, hub string, head int) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if head == allNever || head == headNever && r.URL.Path == cloud.HeadPath {
				<-r.Context().Done()
				return
			}
			if head == headBreaks && r.URL.Path == cloud.HeadPath {
				panic(http.ErrAbortHandler)
			}
			if head > 0 && r.URL.Path == cloud.HeadPath {
				w.WriteHeader(head)
				return
			}
			if r.URL.Path == cloud.HealthPath {
				json.NewEncoder(w).Encode(cloud.Health{Name: name, Database: database})
				return
			}
			if r.URL.Path == cloud.AddressPath {
				json.NewEncoder(w).Encode(cloud.Address{Hub: hub})
				return
			}
			json.NewEncoder(w).Encode(cloud.Head{})
		}))
		t.Cleanup(s.Close)
		return s
	}
	w := newSmall(t)
	w.apply()
	for _, c := range []struct {
		name                string
		server, hub, signed bool
		database            bool
		names               string
		head                int
	}{
		{"all is well", true, true, true, true, "", 0},
		{"the hub is away", true, false, true, true, "", 0},
		{"the server is away", false, true, true, true, "", 0},
		{"the database of the hub is away", true, true, true, false, "", 0},
		{"the server names an address that is not safe", true, true, true, true, "http://hub.example", 0},
		{"the sign-in is gone", true, true, false, true, "", 0},
		{"the sign-in is refused", true, true, true, true, "", http.StatusUnauthorized},
		{"the factory is not there", true, true, true, true, "", http.StatusNotFound},
		{"the hub fails", true, true, true, true, "", http.StatusBadGateway},
		{"the hub answers only that it is well", true, true, true, true, "", headNever},
		{"the hub answers nothing", true, true, true, true, "", allNever},
		{"the hub has moved and breaks off", true, true, true, true, "", headBreaks},
	} {
		config := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", config)
		hub := service(cloud.HubName, c.database, "", c.head)
		server := service(cloud.ServerName, true, cmp.Or(c.names, hub.URL), 0)
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: server.URL, Name: "trial"} }))
		var kept []byte
		signIn := filepath.Join(config, "satelle", "sign-ins", url.PathEscape(server.URL)+".json")
		if c.signed {
			at := hub.URL
			if c.head == headBreaks {
				at = "https://before.example"
			}
			var err error
			kept, err = json.Marshal(client.SignIn{Server: server.URL, Hub: at, Principal: "ann", Token: "a-token"})
			must(t, err)
			write(t, signIn, string(kept))
		}
		login := "satelle login " + server.URL
		want := map[string]string{cloud.ServerName: "", cloud.HubName: "", "sign-in": ""}
		if c.names != "" {
			want["address"] = "curl -sS " + server.URL + cloud.AddressPath
		}
		if !c.server {
			server.Close()
			want[cloud.ServerName] = "curl -sS " + server.URL + cloud.HealthPath
		}
		if !c.hub {
			hub.Close()
			want[cloud.HubName] = "satelle services"
		}
		if !c.database {
			want[cloud.HubName] = "satelle services"
		}
		if !c.signed {
			want["sign-in"] = login
			delete(want, cloud.HubName)
		}
		switch c.head {
		case http.StatusUnauthorized:
			want["sign-in"] = login
		case http.StatusNotFound:
			want["sign-in"] = "satelle join " + server.URL
		case http.StatusBadGateway, headNever, headBreaks:
			want["sign-in"] = "satelle services"
		case allNever:
			want[cloud.HubName] = "satelle services"
		}
		got := map[string]string{}
		for _, f := range Doctor(t.Context(), w.Root, "dev", "", false) {
			if slices.Contains([]string{cloud.ServerName, cloud.HubName, "sign-in", "address"}, f.What) {
				got[f.What] = f.Fix
				if late := c.head == headNever || c.head == allNever; late && !f.Works && !strings.Contains(f.Fault, "answers too slowly or not at all") {
					t.Errorf("%s: it does not say that the hub is slow: %+v", c.name, f)
				}
				if away := !c.hub || !c.database || c.head == allNever; f.What == "sign-in" && c.signed && f.Missed != away {
					t.Errorf("%s: %+v", c.name, f)
				}
				if f.Works != (f.Fix == "") || f.Works != (f.Fault == "") {
					t.Errorf("%s: %+v", c.name, f)
				}
			}
		}
		if c.signed && read(t, filepath.Dir(signIn), filepath.Base(signIn)) != string(kept) {
			t.Errorf("%s: doctor changed the sign-in", c.name)
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: doctor names %q and not %q", c.name, got, want)
		}
	}
}
