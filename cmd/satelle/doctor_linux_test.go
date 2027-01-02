package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestDoctorEndsInTimeWhateverDoesNotAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		most   time.Duration
		does   func(*world)
		missed []string
	}{
		"a ledger that is read for long": {10 * time.Second, func(w *world) {
			w.grow(func(g *grown, _ *engine.Book) { g.adds(300, "host.checked", "", "", "it is so") })
			w.readsForever(whileEarly)
		}, []string{"ledger", "the work", "the files of the factory"}},
		"an agent": {30 * time.Second, func(w *world) {
			w.script(filepath.Join(w.stage, "as", "coder-model"), "exec sleep 300")
		}, []string{"agent coder in child", "agent coder in factory"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.install()
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
			t.Cleanup(server.Close)
			w.write(filepath.Join(w.stage, ".config/satelle/sign-ins", url.PathEscape(server.URL)+".json"),
				fmt.Sprintf(`{"Server":%q,"Hub":%q,"Principal":"ann","Token":"a-token"}`, server.URL, server.URL))
			w.write(w.path("runtime/joined.json"), fmt.Sprintf(`{"Server":%q,"Name":"trial"}`, server.URL))
			c.does(w)
			began := time.Now()
			out, err := w.run("doctor")
			if took := time.Since(began); took >= c.most {
				t.Errorf("doctor took %s", took)
			}
			if err == nil || !strings.Contains(out, "it answers too slowly or not at all") || strings.Contains(out, "satelle login") {
				t.Errorf("%v: of a server that does not answer doctor says\n%s", err, out)
			}
			_, missed, _ := strings.Cut(out, "\nnot looked at in time: ")
			for _, what := range append(c.missed, "sign-in") {
				if !strings.Contains(missed, what) || strings.Contains(out, "fault  "+what) {
					t.Errorf("doctor does not say that %s was not looked at:\n%s", what, out)
				}
			}
		})
	}
}
