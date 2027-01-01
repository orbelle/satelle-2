package hosttest

import (
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

const OneStep = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"

func (w *Trial) Starts(b factory.Begun) {
	w.T.Helper()
	data, err := json.Marshal(b)
	Must(w.T, err)
	Must(w.T, w.Close())
	Write(w.T, w.Runtime(factory.StartedFile), string(data))
	w.Factory, err = host.Open(w.Root)
	Must(w.T, err)
}

func (w *Trial) Remote(address string) string {
	w.T.Helper()
	bare := filepath.Join(w.T.TempDir(), "child.git")
	Git(w.T, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
	Git(w.T, bare, "config", "http.receivepack", "true")
	if address == "" {
		address = bare
	}
	Git(w.T, w.Child, "remote", "add", "origin", address)
	return bare
}

func (w *Trial) Published() {
	w.T.Helper()
	bare := filepath.Join(w.T.TempDir(), "factory.git")
	Git(w.T, w.Root, "clone", "--quiet", "--bare", "--single-branch", "--branch", "main", w.Root, bare)
	Git(w.T, w.Root, "remote", "add", "origin", bare)
}

func (s *Site) Lone(files map[string]string, b factory.Begun) *Member {
	s.T.Helper()
	w := NewSmall(s.T)
	w.Put(files)
	m := s.Member(w, false)
	w.Published()
	_, err := m.Join(s.T.Context(), m.Server, "")
	Must(s.T, err)
	w.Starts(b)
	return m
}

func (m *Member) ChecksEnd() {
	m.T.Helper()
	m.Until("its first checks end", func() bool { return m.CheckNow().Parts != nil && m.CheckNow().State != cloud.CheckRuns })
}

func (m *Member) Lacking(want string) {
	m.T.Helper()
	m.Until("status names "+want, func() bool {
		now, err := m.Status(m.T.Context())
		Must(m.T, err)
		lacks := now.Lacks
		for _, u := range now.Unpassed {
			lacks = append(lacks, u.Lacks...)
		}
		return slices.ContainsFunc(lacks, func(l cloud.Lack) bool { return strings.Contains(l.What+": "+l.Why, want) })
	})
}

func AtHome(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func gitBackend(t *testing.T, dir string) http.Handler {
	t.Helper()
	at, err := exec.Command("git", "--exec-path").Output()
	Must(t, err)
	return &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(at)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"}}
}

func gitHost(t *testing.T, dir string) (address string, refuse *atomic.Pointer[string]) {
	t.Helper()
	refuse = &atomic.Pointer[string]{}
	serve := gitBackend(t, dir)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if service := refuse.Load(); service != nil && strings.Contains(r.URL.String(), *service) {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		serve.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL, refuse
}

func (s *Site) Refused(service, want string) {
	t := s.T
	m := s.Lone(nil, factory.Begun{})
	bare := m.Remote("")
	address, refuse := gitHost(t, filepath.Dir(bare))
	Git(t, m.Child, "remote", "set-url", "origin", address+"/child.git")
	refuse.Store(&service)
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Waits("sto_1", "a git remote of repository child: "+want, "403")
	m.Lacking("a git remote of repository child: " + want)
	m.Says("this machine lacks a git remote of repository child: " + want)
	if len(m.Did("sto_1", engine.OpStarted)) != 0 {
		t.Errorf("AC4: a machine that is alone works on what %s refuses", service)
	}
	refuse.Store(nil)
	m.Until("it works when the remote lets it", func() bool { return m.Ended("sto_1") })
}

func (w *Trial) OnlyReads(bare string) { w.takesNoPush(w.Child, bare) }

func (w *Trial) FactoryOnlyReads() {
	w.T.Helper()
	w.Published()
	w.takesNoPush(w.Root, Git(w.T, w.Root, "remote", "get-url", "origin"))
}

func (w *Trial) takesNoPush(dir, bare string) {
	w.T.Helper()
	address, refuse := gitHost(w.T, filepath.Dir(bare))
	Git(w.T, dir, "remote", "set-url", "origin", address+"/"+filepath.Base(bare))
	push := "git-receive-pack"
	refuse.Store(&push)
}
