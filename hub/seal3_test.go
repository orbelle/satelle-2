package hub

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC3ASeal2ReaderIsRefusedNamingTheReleaseThatReadsSeal3(t *testing.T) {
	h := newFoldHub(t)
	if s := h.full(t); s.Seal != 3 {
		t.Fatalf("AC3: the hub's ledger is sealed with seal %d", s.Seal)
	}
	released := httptest.NewServer(Server{Factory: h.x.Factory, Release: "v2.2.250"})
	t.Cleanup(released.Close)
	for _, c := range []struct {
		url, names string
	}{{released.URL, "satelle v2.2.250"}, {h.srv.URL, "a satelle of /v1 protocol 3"}} {
		h.srv.URL = c.url
		for _, req := range []struct{ method, path, body string }{
			{"GET", "/v1/events?after=0&fold=active", ""},
			{"GET", "/v1/snapshot", ""},
			{"GET", ItemsPath + h.held, ""},
			{"POST", "/v1/command", `{"op":"story.new","args":{"title":"from a seal 2 reader"}}`},
		} {
			code, header, rep := h.raw(t, req.method, req.path, "2", h.token, req.body)
			if code != 400 || rep.Protocol != 2 || header.Get("Satelle-Protocol") != "2" {
				t.Fatalf("AC3: %s %s from a protocol 2 client: %d, protocol %d", req.method, req.path, code, rep.Protocol)
			}
			for _, want := range []string{"seal 3", c.names, "reads seal 2 only", "satelle update"} {
				if !strings.Contains(rep.Error, want) {
					t.Fatalf("AC3: %s %s from a protocol 2 client is refused without %q: %s", req.method, req.path, want, rep.Error)
				}
			}
			if rep.State != nil || rep.Active != nil || len(rep.Events) != 0 {
				t.Fatalf("AC3: %s %s from a protocol 2 client carries ledger content", req.method, req.path)
			}
		}
	}
	if code, _, rep := h.raw(t, "GET", "/v1/events?after=0&fold=active", strconv.Itoa(Protocol), h.token, ""); code != 200 || rep.Active == nil || rep.Active.State.Seal != factory.SealVersion {
		t.Fatalf("AC3: a protocol %d client: %d %s", Protocol, code, rep.Error)
	} else if err := rep.Active.Verify(rep.Position); err != nil {
		t.Fatalf("AC3: a protocol %d client cannot verify the seal 3 fold: %v", Protocol, err)
	}
	if code, _, rep := h.raw(t, "GET", "/v1/snapshot", "1", h.token, ""); code != 200 || rep.Protocol != 1 {
		t.Fatalf("AC3: a protocol 1 client, served a seal 1 fold: %d %s", code, rep.Error)
	}
}
