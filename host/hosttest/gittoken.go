package hosttest

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	ServedToken = "the-token-of-the-server-1618"
	Forge       = "git.example:8443"
)

type tokens struct {
	t     *testing.T
	dir   string
	Host  string
	Why   atomic.Pointer[string]
	Asked atomic.Int32
	Ends  func()
}

func GivesTokens(t *testing.T) *tokens {
	t.Helper()
	g := &tokens{t: t, dir: t.TempDir(), Host: Forge}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked cloud.AskGitToken
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil || r.URL.Path != cloud.GitTokenPath || asked.Factory != "trial" || r.Header.Get("Authorization") != "Bearer the-sign-in" {
			t.Errorf("the server is asked %s for %+v: %v", r.URL.Path, asked, err)
		}
		g.Asked.Add(1)
		if why := g.Why.Load(); why != nil {
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(cloud.Fault{Text: *why})
			return
		}
		json.NewEncoder(w).Encode(cloud.GitToken{Token: ServedToken, Host: g.Host})
	}))
	t.Cleanup(server.Close)
	g.Ends = server.Close
	config := t.TempDir()
	signed, err := json.Marshal(client.SignIn{Server: server.URL, Hub: server.URL, Token: "the-sign-in", Work: true, Factory: "trial"})
	Must(t, err)
	Write(t, filepath.Join(config, "satelle", "sign-ins", url.PathEscape(server.URL)+".json"), string(signed))
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("SATELLE_SERVER", server.URL)
	t.Setenv("SATELLE_FACTORY_URL", "https://"+Forge+"/acme/trial.git")
	t.Setenv(factory.GitToken, "")
	root := t.TempDir()
	Write(t, filepath.Join(root, factory.Folder, "runtime", factory.StartedFile), "{}")
	t.Setenv("SATELLE_FACTORY", root)
	return g
}

func (g *tokens) Serves(dir string, saw func(user string, r *http.Request)) (address string) {
	t := g.t
	t.Helper()
	serve := gitBackend(t, dir)
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, password, _ := r.BasicAuth()
		if password != "her-own" && password != ServedToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		saw(name, r)
		serve.ServeHTTP(w, r)
	}))
	t.Cleanup(host.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	Write(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw})))
	t.Setenv("GIT_SSL_CAINFO", ca)
	g.Host = host.Listener.Addr().String()
	return host.URL
}

func (g *tokens) Git(does, protocol, host, more string) (string, error) {
	return factory.Tree{Dir: g.dir}.Feed(g.t.Context(), "protocol="+protocol+"\nhost="+host+"\n"+more+"\n", "credential", does)
}

func (g *tokens) HasHelper(setting, gives string) (told func() string) {
	g.t.Helper()
	at := g.t.TempDir()
	program, seen, config := filepath.Join(at, "helper"), filepath.Join(at, "seen"), filepath.Join(at, "gitconfig")
	Write(g.t, program, "#!/bin/sh\n{ echo \"does $1\"; cat; } >> '"+seen+"'\ntest \"$1\" != get || printf '"+gives+"'\n")
	Must(g.t, os.Chmod(program, 0o755))
	Write(g.t, config, "["+setting+"]\n\thelper = "+program+"\n")
	g.t.Setenv("GIT_CONFIG_GLOBAL", config)
	return func() string {
		text, err := os.ReadFile(seen)
		if err != nil && !os.IsNotExist(err) {
			g.t.Fatal(err)
		}
		os.Remove(seen)
		return string(text)
	}
}
