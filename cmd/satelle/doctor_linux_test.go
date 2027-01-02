package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

type silence struct {
	does   func(*world)
	missed []string
}

func aSilentLedger() silence {
	return silence{func(w *world) {
		w.grow(func(g *grown, _ *engine.Book) { g.adds(300, "host.checked", "", "", "it is so") })
		w.readsForever(whileEarly)
	}, []string{"ledger", "the work", "the files of the factory", "sign-in"}}
}

func aSilentAgent() silence {
	return silence{func(w *world) {
		w.script(filepath.Join(w.stage, "as", "coder-model"), "exec sleep 300")
	}, []string{"agent coder in child", "agent coder in factory", "sign-in"}}
}

func (w *world) meets(s silence) {
	w.t.Helper()
	w.install()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	w.t.Cleanup(server.Close)
	w.write(filepath.Join(w.stage, ".config/satelle/sign-ins", url.PathEscape(server.URL)+".json"),
		fmt.Sprintf(`{"Server":%q,"Hub":%q,"Principal":"ann","Token":"a-token"}`, server.URL, server.URL))
	w.write(w.path("runtime/joined.json"), fmt.Sprintf(`{"Server":%q,"Name":"trial"}`, server.URL))
	s.does(w)
}

func (w *world) tellsOf(s silence, out string, err error) {
	w.t.Helper()
	if err == nil || !strings.Contains(out, "it answers too slowly or not at all") || strings.Contains(out, "satelle login") {
		w.t.Errorf("%v: of a server that does not answer doctor says\n%s", err, out)
	}
	_, missed, _ := strings.Cut(out, "\nnot looked at: ")
	if missed, rest, more := strings.Cut(missed, "\n"); missed == "" || more && rest != "satelle: doctor found faults" {
		w.t.Errorf("what doctor did not look at is not one line:\n%s", out)
	}
	for _, what := range s.missed {
		if !strings.Contains(missed, what) || strings.Contains(out, "fault  "+what) {
			w.t.Errorf("doctor does not say that %s was not looked at:\n%s", what, out)
		}
	}
}

func TestDoctorEndsAndSaysWhatDidNotAnswer(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]silence{"a ledger that is read for long": aSilentLedger(), "an agent": aSilentAgent()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.meets(s)
			out, err := w.run("doctor")
			w.tellsOf(s, out, err)
		})
	}
}
