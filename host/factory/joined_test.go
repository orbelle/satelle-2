package factory_test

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
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

func login(t *testing.T, b *browsertest.Browser, server, pages string) {
	t.Helper()
	_, err := client.Login(t.Context(), server, false, func(_ string, args ...any) {
		for _, a := range args {
			if word, ok := a.(string); ok && regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`).MatchString(word) {
				cloudtest.Confirm(b, pages, word, "approve")
			}
		}
	})
	hosttest.Must(t, err)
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
	hosttest.Must(t, err)
	next = httputil.NewSingleHostReverseProxy(to)
	login(t, s.SignIn(pages, cloudtest.Ann), server.URL, pages)
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	_, err = w.Join(t.Context(), "", "")
	hosttest.Must(t, err)
	found := func() (all []factory.Finding) {
		d := &factory.Examination{F: w.Base()}
		d.Joined(t.Context())
		return d.Findings
	}
	if got := found(); !slices.Equal(got, []factory.Finding{{What: cloud.ServerName, Works: true}, {What: "sign-in", Works: true}}) {
		t.Errorf("doctor finds %+v", got)
	}
	server.Close()
	if got := found(); len(got) != 1 || got[0].What != cloud.ServerName || got[0].Works {
		t.Errorf("of a server that is gone doctor finds %+v", got)
	}
}

func TestTheLedgerIsSentInOrderAndInBatchesAndAnotherOneIsRefused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := cloudtest.New(t)
	to, err := url.Parse(s.StartHub().URL)
	hosttest.Must(t, err)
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

	w := hosttest.NewTrial(t)
	hosttest.Must(t, w.Send(t.Context()))
	w.ApplyNow()
	w.Events(1200)
	kept, err := w.Store.Read(0)
	hosttest.Must(t, err)
	unsent := func(want int) {
		t.Helper()
		if j, err := w.Joined(); err != nil || int(j.Unsent) != want || j.Name != "trial" || j.SignedIn != "ann" {
			t.Fatalf("AC6: %+v %v, and %d events wait", j, err, want)
		}
	}
	_, err = w.Join(t.Context(), "", "")
	hosttest.Must(t, err)
	unsent(len(kept) - 1)
	hosttest.Holds(t, w.Send(t.Context()), "502")
	unsent(len(kept) - 1 - factory.Batch)
	batches, down = 2, false
	hosttest.Must(t, w.Send(t.Context()))
	unsent(0)
	if want := 2 + (len(kept)-1-factory.Batch+factory.Batch-1)/factory.Batch; batches != want {
		t.Errorf("AC5: %d batches were sent, and not %d", batches, want)
	}
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: server, Name: "trial", Sent: 1}
	}))
	hosttest.Must(t, w.Send(t.Context()))
	unsent(0)
	hosttest.Must(t, w.Sent(&factory.Membership{Server: "https://another.example", Name: "trial"}, 1))
	unsent(0)
	reader := s.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	defer reader.Close()
	var got []ledger.Event
	for {
		more, err := reader.Events(context.Background(), 1, "trial", uint64(len(got)))
		hosttest.Must(t, err)
		if len(more) == 0 {
			break
		}
		got = append(got, more...)
	}
	if !slices.Equal(got, kept) {
		t.Errorf("AC5: the server holds %d events of %d", len(got), len(kept))
	}

	other := hosttest.NewTrial(t)
	other.ApplyNow()
	_, err = other.Join(t.Context(), server, "")
	hosttest.Holds(t, err, "another factory has joined as trial")
	if j, err := other.Joined(); j != nil || err != nil {
		t.Errorf("AC5: a factory that was refused is joined: %+v %v", j, err)
	}
	hosttest.Must(t, other.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: server, Name: "trial", Sent: 0}
	}))
	hosttest.Holds(t, other.Send(t.Context()), "not the first of this ledger")
	_, err = other.Join(t.Context(), server, "")
	hosttest.Holds(t, err, "another factory has joined as trial")
}

func TestABatchIsBoundedInNumberAndSizeAndNeverEmpty(t *testing.T) {
	large := ledger.Event{Evidence: strings.Repeat("x", factory.BatchSize*2/3)}
	for want, events := range map[int][]ledger.Event{factory.Batch: make([]ledger.Event, factory.Batch+1), 1: {large, large, large}, 3: make([]ledger.Event, 3), 0: nil} {
		if got := len(factory.Next(events)); got != want {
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
		"at the most events":       {slices.Concat(make([]ledger.Event, factory.Batch-1), []ledger.Event{result, raised, raised}), factory.Batch - 1},
		"at the largest size":      {[]ledger.Event{large, result, wide, raised}, 1},
		"larger than a batch":      {[]ledger.Event{result, wide, wide, wide, plain}, 4},
		"a message and its move":   {slices.Concat(make([]ledger.Event, factory.Batch-1), []ledger.Event{received, reopened}), factory.Batch - 1},
		"a move of its own":        {slices.Concat(make([]ledger.Event, factory.Batch-1), []ledger.Event{received, {Operation: engine.OpMoved, Evidence: `{"To":"first","Cause":"pass"}`}}), factory.Batch},
		"whole and with a story":   {[]ledger.Event{result, raised, plain}, 3},
		"a story of nobody's step": {[]ledger.Event{large, {Operation: engine.OpCreated, Evidence: `{"Title":"one"}`}, large}, 2},
	} {
		if got := len(factory.Next(c.events)); got != c.want {
			t.Errorf("a result and its stories, %s: a batch holds %d events, and not %d", name, got, c.want)
		}
	}
}

func TestDoctorNamesAServiceThatDoesNotAnswerAndWhatMendsIt(t *testing.T) {
	service := func(name string, database bool, hub string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	for _, c := range []struct {
		name                string
		server, hub, signed bool
		database            bool
		names               string
	}{
		{"all is well", true, true, true, true, ""},
		{"the hub is away", true, false, true, true, ""},
		{"the server is away", false, true, true, true, ""},
		{"the database of the hub is away", true, true, true, false, ""},
		{"the server names an address that is not safe", true, true, true, true, "http://hub.example"},
		{"the sign-in is gone", true, true, false, true, ""},
	} {
		config := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", config)
		hub := service(cloud.HubName, c.database, "")
		server := service(cloud.ServerName, true, cmp.Or(c.names, hub.URL))
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: server.URL, Name: "trial"}
		}))
		if c.signed {
			kept, err := json.Marshal(client.SignIn{Server: server.URL, Hub: hub.URL, Principal: "ann", Token: "a-token"})
			hosttest.Must(t, err)
			hosttest.Write(t, filepath.Join(config, "satelle", "sign-ins", url.PathEscape(server.URL)+".json"), string(kept))
		}
		login := "satelle login " + server.URL
		serve := func(name string) string {
			return "on its machine, " + name + " serve; and if its address has changed, " + login
		}
		want := map[string]string{cloud.ServerName: "", cloud.HubName: "", "sign-in": ""}
		if c.names != "" {
			want["address"] = "mend the address of the hub in the settings of the server, as docs/HOSTING.md says"
		}
		if !c.server {
			server.Close()
			want[cloud.ServerName] = serve(cloud.ServerName)
		}
		if !c.hub {
			hub.Close()
			want[cloud.HubName] = serve(cloud.HubName)
			delete(want, "sign-in")
		}
		if !c.database {
			want[cloud.HubName] = "on its machine, start its database; and if that runs, satelle-server serve, which sets it up"
			delete(want, "sign-in")
		}
		if !c.signed {
			want["sign-in"] = login
			delete(want, cloud.HubName)
		}
		got := map[string]string{}
		for _, f := range factory.Doctor(t.Context(), w.Root, "dev", false) {
			if slices.Contains([]string{cloud.ServerName, cloud.HubName, "sign-in", "address"}, f.What) {
				got[f.What] = f.Fix
				if f.Works != (f.Fix == "") || f.Works != (f.Fault == "") {
					t.Errorf("%s: %+v", c.name, f)
				}
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: doctor names %q and not %q", c.name, got, want)
		}
	}
}
