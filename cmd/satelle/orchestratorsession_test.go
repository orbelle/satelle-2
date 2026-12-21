package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/server/web"
	"github.com/orbelle/satelle/v2/tui"
)

type personSignIns struct {
	mu     sync.Mutex
	access map[string]string
}

func (p *personSignIns) Authenticate(bearer string) (string, error) {
	who, _, _, err := p.AuthenticateKind(bearer)
	return who, err
}

func (p *personSignIns) AuthenticateKind(bearer string) (string, string, *hub.Scope, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if who, ok := p.access[bearer]; ok {
		return who, hub.KindPerson, nil, nil
	}
	return "", "", nil, hub.ErrUnauthenticated
}

type hubCall struct {
	bearer, op string
}

type signedInHub struct {
	f     *factory.Factory
	srv   *httptest.Server
	mu    sync.Mutex
	calls []hubCall
}

func (h *signedInHub) commands() []hubCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

func newSignedInHub(t *testing.T) *signedInHub {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", testutil.TempDir(t))
	for _, k := range []string{"SATELLE_TOKEN_FILE", "SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "SATELLE_RECOVERY", principalEnv, orchestratorEnv, "SATELLE_SESSION", "GEMINI_SESSION_ID", "GROK_SESSION_ID", "GEMINI_CLI", "AI_AGENT"} {
		t.Setenv(k, "")
	}
	f, err := factory.InitOwned(testutil.TempDir(t), "press", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{factory.OperatorRole}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code": {Role: "developer", Agent: "dev", Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("d4", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	signIns := &personSignIns{access: map[string]string{"access-bob": "bob", "access-carol": "carol"}}
	h := &signedInHub{f: f}
	v1 := hub.Server{Factory: f, Auth: signIns}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/command" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var c struct{ Op string }
			_ = json.Unmarshal(body, &c)
			h.mu.Lock()
			h.calls = append(h.calls, hubCall{strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), c.Op})
			h.mu.Unlock()
		}
		v1.ServeHTTP(w, r)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *signedInHub) signIn(t *testing.T, person string) string {
	t.Helper()
	if err := hub.SaveCredential(hub.Credential{Resource: h.srv.URL + "/v1", Principal: person, Kind: hub.KindPerson, AccessToken: "access-" + person, RefreshToken: "refresh-" + person, Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	if err := replica.JoinLogin(t.Context(), dir, h.srv.URL, person, ""); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (h *signedInHub) story(t *testing.T, title string) string {
	t.Helper()
	it, err := h.f.NewStory("bob", factory.StoryFile{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return it.ID
}

func (h *signedInHub) last(t *testing.T, op, subject string) factory.Event {
	t.Helper()
	s, err := h.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == op && (subject == "" || e.Subject == subject) {
			return e
		}
	}
	t.Fatalf("no %s event for %q", op, subject)
	return factory.Event{}
}

func interactive(t *testing.T, session string) {
	t.Helper()
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", session)
}

func TestAC1AnInteractiveSessionWhereAPersonIsSignedInActsAsAnOrchestratorSessionTheHubIssued(t *testing.T) {
	h := newSignedInHub(t)
	dir := h.signIn(t, "bob")
	first, second := h.story(t, "first"), h.story(t, "second")
	interactive(t, "sess-1")
	host := orchestratorHost()
	principal := factory.OrchestratorPrincipal("bob", host, "sess-1")
	for _, id := range []string{first, second} {
		if err := parkCommand("park", []string{id, "--why", "hold"}, globals{dir: dir}); err != nil {
			t.Fatalf("AC1: park %s: %v", id, err)
		}
		e := h.last(t, factory.OpPark, id)
		if e.Actor != principal || e.Host != host || e.Session != "sess-1" {
			t.Fatalf("AC1: park recorded by %s on %s in session %s, want %s on %s in sess-1", e.Actor, e.Host, e.Session, principal, host)
		}
	}
	open := h.last(t, factory.OpOrchestratorOpen, "")
	var ev map[string]any
	_ = json.Unmarshal([]byte(open.Evidence), &ev)
	if open.Actor != "bob" || open.Subject != principal || ev["person"] != "bob" || ev["host"] != host || ev["session"] != "sess-1" {
		t.Fatalf("AC1: the open does not name the session, its host and the person: %s %s %s", open.Actor, open.Subject, open.Evidence)
	}
	s, _ := h.f.Snapshot()
	if o := s.Orchestrators[principal]; o == nil || o.Person != "bob" || o.Host != host || o.Session != "sess-1" {
		t.Fatalf("AC1: orchestrator session %+v", o)
	}
	if err := kernel.Require(s.Authority, principal, factory.OrchestratorRole); err != nil {
		t.Fatalf("AC1: the session is not an orchestrator: %v", err)
	}
	opens, acts := 0, 0
	for _, c := range h.commands() {
		switch {
		case c.op == factory.OpOrchestratorOpen:
			opens++
			if c.bearer != "access-bob" {
				t.Fatal("AC1: the open was not authorised by the person's sign-in")
			}
		case c.bearer == "access-bob":
			t.Fatalf("AC1: %s was sent with the person's credential", c.op)
		default:
			acts++
		}
	}
	if opens != 1 || acts < 2 {
		t.Fatalf("AC1: %d opens and %d acts with the session credential", opens, acts)
	}
	cred := orchestratorCredentialPath(dir, principal)
	info, err := os.Stat(cred)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("AC1: the session credential %s: %v %v", cred, info, err)
	}
	if token, _ := os.ReadFile(cred); string(token) == "access-bob" || len(token) != 64 {
		t.Fatal("AC1: the session credential is not one the hub issued")
	}
}

func TestAC2TwoSessionsAreBothOrchestratorsAndStatusAndTheFactoryPageListEach(t *testing.T) {
	h := newSignedInHub(t)
	bobsConfig, carolsConfig := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", bobsConfig)
	bob := h.signIn(t, "bob")
	t.Setenv("XDG_CONFIG_HOME", carolsConfig)
	carol := h.signIn(t, "carol")
	host := orchestratorHost()
	runs := []struct{ config, dir, person, session, story string }{
		{bobsConfig, bob, "bob", "sess-bob", h.story(t, "a")},
		{carolsConfig, carol, "carol", "sess-carol", h.story(t, "b")},
	}
	for _, r := range runs {
		t.Setenv("XDG_CONFIG_HOME", r.config)
		interactive(t, r.session)
		if err := parkCommand("park", []string{r.story, "--why", "hold"}, globals{dir: r.dir}); err != nil {
			t.Fatalf("AC2: %s's session: %v", r.person, err)
		}
		if got, want := h.last(t, factory.OpPark, r.story).Actor, factory.OrchestratorPrincipal(r.person, host, r.session); got != want {
			t.Fatalf("AC2: park recorded by %s, want %s", got, want)
		}
	}
	now := time.Now()
	s, _ := h.f.Snapshot()
	fr := frame.Build(s, frame.Settings{Now: now})
	if len(fr.Orchestrators) != 2 {
		t.Fatalf("AC2: status --json lists %d orchestrators", len(fr.Orchestrators))
	}
	out, err := os.CreateTemp(testutil.TempDir(t), "status")
	if err != nil {
		t.Fatal(err)
	}
	status := strings.Join(tui.RenderTo(out, fr, 400), "\n")
	page := httptest.NewRecorder()
	web.Factory(page, 200, web.FactoryOf("press", fr, now))
	panel := page.Body.String()
	i := strings.Index(panel, `id="orchestrators"`)
	if i < 0 {
		t.Fatalf("AC2: the factory page has no orchestrators panel:\n%s", panel)
	}
	panel = panel[i:]
	panel = panel[:strings.Index(panel, "</section>")]
	for _, r := range runs {
		principal := factory.OrchestratorPrincipal(r.person, host, r.session)
		for name, text := range map[string]string{"satelle status": status, "the factory page": panel} {
			for _, want := range []string{principal, host, "person " + r.person} {
				if !strings.Contains(text, want) {
					t.Errorf("AC2: %s lacks %q:\n%s", name, want, text)
				}
			}
		}
	}
}

func TestAC5AHeadlessSessionUnderAnItemLeaseIsRefusedAnOrchestratorCommand(t *testing.T) {
	h := newSignedInHub(t)
	dir := h.signIn(t, "bob")
	id := h.story(t, "leased")
	if _, err := h.f.ConfirmStory("bob", id); err != nil {
		t.Fatal(err)
	}
	it, err := h.f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	other := h.story(t, "other")
	before := len(h.commands())
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "headless")
	t.Setenv("SATELLE_ITEM", id)
	t.Setenv("SATELLE_EPOCH", itoa(it.Lease.Epoch))
	err = parkCommand("park", []string{other, "--why", "hold"}, globals{dir: dir})
	if !errors.Is(err, errRefused) {
		t.Fatalf("AC5: an orchestrator command under an item lease: %v", err)
	}
	s, _ := h.f.Snapshot()
	if len(s.Orchestrators) != 0 || s.Items[other].Hold != nil {
		t.Fatalf("AC5: the leased session opened %v or parked %s", s.Orchestrators, other)
	}
	for _, c := range h.commands()[before:] {
		if c.op == factory.OpOrchestratorOpen || c.op == factory.OpPark {
			t.Fatalf("AC5: the leased session sent %s", c.op)
		}
	}
	if _, err := h.f.OpenOrchestrator("dev", factory.OrchestratorOpen{Host: orchestratorHost(), Session: "headless"}); err == nil {
		t.Fatal("AC5: the lease's agent opened an orchestrator session at the hub")
	}
}

func TestAC6OrchestrateAndTheOrchestratorSettingsAreRemoved(t *testing.T) {
	f := newOrchFactory(t, claudeAgent+agyAgent+grokAgent+rosters)
	f.cli("claude", fakeClaude)
	f.cli("agy", fakeAgy)
	f.cli("grok", fakeGrok)
	out, err := f.install()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	f.reapply(claudeAgent+agyAgent+grokAgent+rosters, "[orchestrator]\nallow = ['Run `make report`.']\n")
	var w bytes.Buffer
	harnessApplied(f.repo, f.rev, false, &w)
	_ = filepath.WalkDir(filepath.Join(f.repo, ".satelle", "runtime", "harness"), func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.Contains(d.Name(), "orchestrator") {
			t.Errorf("AC6: install or apply wrote orchestrator settings %s", path)
		}
		return nil
	})
	for _, text := range []string{out, w.String()} {
		if strings.Contains(text, "satelle orchestrate") || strings.Contains(text, "orchestrator settings") || strings.Contains(text, "Orchestrator rules") {
			t.Fatalf("AC6: install or apply still speaks of orchestrator settings:\n%s", text)
		}
	}
	cmd := exec.Command(os.Args[0], "orchestrate")
	cmd.Env = append(os.Environ(), actChild+"=1")
	got, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(got), "unknown command or mode: orchestrate") {
		t.Fatalf("AC6: satelle orchestrate: %v\n%s", err, got)
	}
}
