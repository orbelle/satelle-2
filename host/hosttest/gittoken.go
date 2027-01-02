package hosttest

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	ServedToken = "the-token-of-the-server-1618"
	Forge       = "git.example:8443"
)

type Tokens struct {
	t      *testing.T
	Dir    string
	Host   string
	Token  string
	Why    atomic.Pointer[string]
	status atomic.Int32
	Lasts  atomic.Int64
	Bad    atomic.Pointer[string]
	Asked  atomic.Int32
	Ends   func()
}

func (g *Tokens) Says(status int, why string) {
	g.status.Store(int32(status))
	g.Why.Store(&why)
}

func TokenNumber(n int32) string { return fmt.Sprintf("%s-%d", ServedToken, n) }

func GivesTokens(t *testing.T) *Tokens {
	t.Helper()
	g := &Tokens{t: t, Dir: t.TempDir(), Host: Forge, Token: ServedToken}
	g.status.Store(http.StatusBadGateway)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked cloud.AskGitToken
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil || r.URL.Path != cloud.GitTokenPath || asked.Factory != "trial" || r.Header.Get("Authorization") != "Bearer the-sign-in" {
			t.Errorf("the server is asked %s for %+v: %v", r.URL.Path, asked, err)
		}
		n := g.Asked.Add(1)
		if why := g.Why.Load(); why != nil {
			w.WriteHeader(int(g.status.Load()))
			json.NewEncoder(w).Encode(cloud.Fault{Text: *why})
			return
		}
		if lasts := time.Duration(g.Lasts.Load()); lasts != 0 {
			json.NewEncoder(w).Encode(cloud.GitToken{Token: TokenNumber(n), Ends: time.Now().Add(lasts), Host: g.Host})
			return
		}
		json.NewEncoder(w).Encode(cloud.GitToken{Token: g.Token, Host: g.Host})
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

func (g *Tokens) Serves(dir string, saw func(user string, r *http.Request)) (address string) {
	t := g.t
	t.Helper()
	serve := gitBackend(t, dir)
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, password, _ := r.BasicAuth()
		if bad := g.Bad.Load(); password != "her-own" && !strings.HasPrefix(password, ServedToken) || bad != nil && password == *bad {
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

func (g *Tokens) Git(does, protocol, host, more string) (string, error) {
	return factory.Tree{Dir: g.Dir}.Feed(g.t.Context(), "protocol="+protocol+"\nhost="+host+"\n"+more+"\n", "credential", does)
}

func (g *Tokens) HasHelper(setting, gives string) (told func() string) {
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
