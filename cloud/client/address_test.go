package client_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

type moving struct {
	t      *testing.T
	stage  *cloudtest.Stage
	hub    *httptest.Server
	server string
	file   string
	next   http.Handler
}

func newMoving(t *testing.T, atServer bool) (*moving, client.SignIn) {
	t.Helper()
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	m := &moving{t: t, stage: cloudtest.New(t)}
	m.hub = m.stage.StartHub()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.next.ServeHTTP(w, r) }))
	t.Cleanup(front.Close)
	m.server = front.URL
	m.file = filepath.Join(config, "satelle", "sign-ins", url.PathEscape(m.server)+".json")
	named := m.hub.URL
	if atServer {
		named = m.server
	}
	pages := m.deploy(named)
	b := m.stage.SignIn(pages, cloudtest.Ann)
	s, err := client.Login(t.Context(), m.server, false, func(_ string, args ...any) {
		for _, a := range args {
			if word, ok := a.(string); ok && regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`).MatchString(word) {
				cloudtest.Confirm(b, pages, word, "approve")
			}
		}
	})
	if err != nil || s.Hub != named {
		t.Fatalf("the sign-in names %q: %v", s.Hub, err)
	}
	if _, err := s.Join(t.Context(), "trial", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		t.Fatal(err)
	}
	return m, s
}

func (m *moving) deploy(hub string) (pages string) {
	m.t.Helper()
	pages = m.stage.StartServer(cloudtest.Ann, hub).URL
	to, err := url.Parse(pages)
	if err != nil {
		m.t.Fatal(err)
	}
	if m.next = httputil.NewSingleHostReverseProxy(to); hub == m.server {
		m.next = cloudtest.Both(pages, m.hub.URL)
	}
	return pages
}

func (m *moving) kept(want client.SignIn) {
	m.t.Helper()
	if got, err := client.SignedIn(m.server); err != nil || got != want {
		m.t.Errorf("the sign-in that is kept names %q, and not %q, or is another one: %v", got.Hub, want.Hub, err)
	}
}

func says(hub string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(cloud.Address{Hub: hub}) })
}

func TestAMachineTakesTheNewAddressAndKeepsItsSignIn(t *testing.T) {
	m, s := newMoving(t, false)
	if _, err := client.Moved(t.Context(), m.server); err != nil {
		t.Errorf("a server that names the same hub: %v", err)
	}
	m.kept(s)
	m.next = http.NotFoundHandler()
	if _, err := client.Moved(t.Context(), m.server); err != nil {
		t.Errorf("a server that does not know the question: %v", err)
	}
	m.kept(s)
	m.next = says("http://hub.example")
	if _, err := client.Moved(t.Context(), m.server); err == nil || !strings.Contains(err.Error(), "it must be https") {
		t.Errorf("an address that is not safe: %v", err)
	}
	m.kept(s)

	m.deploy(m.server)
	moved, err := client.Moved(t.Context(), m.server)
	want := s
	want.Hub = m.server
	if err != nil || moved != want {
		t.Errorf("after the move the hub is %q, and not %q: %v", moved.Hub, want.Hub, err)
	}
	m.kept(want)
	if head, err := moved.Head(t.Context(), "trial"); err != nil || head.Sequence != 1 {
		t.Errorf("at the new address the sign-in finds %+v: %v", head, err)
	}
}

func TestAMachineAtTheAddressOfTheServerStaysThereUntilAnotherIsNamed(t *testing.T) {
	m, s := newMoving(t, true)
	silent := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	for what, next := range map[string]http.Handler{"names itself": m.next, "does not know the question": http.NotFoundHandler(), "does not answer": silent} {
		m.next = next
		asked := make(chan error, 1)
		go func() {
			_, err := client.Moved(t.Context(), m.server)
			asked <- err
		}()
		select {
		case err := <-asked:
			if err != nil {
				t.Errorf("a server that %s: %v", what, err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("a server that %s holds the machine", what)
		}
		m.kept(s)
	}
	m.next = says("http://hub.example")
	if _, err := client.Moved(t.Context(), m.server); err == nil || !strings.Contains(err.Error(), "it must be https") {
		t.Errorf("an address that is not safe: %v", err)
	}
	m.kept(s)

	m.deploy(m.hub.URL)
	moved, err := client.Moved(t.Context(), m.server)
	s.Hub = m.hub.URL
	if err != nil || moved != s {
		t.Errorf("after the move the hub is %q, and not %q: %v", moved.Hub, s.Hub, err)
	}
	m.kept(s)
	if head, err := moved.Head(t.Context(), "trial"); err != nil || head.Sequence != 1 {
		t.Errorf("at the hub the sign-in finds %+v: %v", head, err)
	}
}

func TestAMachineThatLogsOutWhileItAsksForTheAddressStaysSignedOut(t *testing.T) {
	for from, atServer := range map[string]bool{"the hub": false, "the server": true} {
		t.Run("from "+from, func(t *testing.T) {
			m, _ := newMoving(t, atServer)
			named := m.server
			if atServer {
				named = m.hub.URL
			}
			m.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := os.Remove(m.file); err != nil {
					t.Error(err)
				}
				says(named).ServeHTTP(w, r)
			})
			if _, err := client.Moved(t.Context(), m.server); err == nil || !strings.Contains(err.Error(), "is not signed in") {
				t.Errorf("after a logout: %v", err)
			}
			if _, err := os.Stat(m.file); !os.IsNotExist(err) {
				t.Errorf("a sign-in is kept after a logout: %v", err)
			}
		})
	}
}

func TestAMachineThatWasOffFindsTheHubWhenItsOldAddressIsGone(t *testing.T) {
	m, s := newMoving(t, false)
	m.hub.Close()
	if _, err := s.Head(t.Context(), "trial"); err == nil || !strings.Contains(err.Error(), "satelle-hub does not answer") {
		t.Errorf("before the move, with the hub gone: %v", err)
	}
	next := m.stage.StartHub().URL
	m.deploy(next)
	if head, err := s.Head(t.Context(), "trial"); err != nil || head.Sequence != 1 {
		t.Errorf("with the old address gone the machine finds %+v: %v", head, err)
	}
	s.Hub = next
	m.kept(s)
}
