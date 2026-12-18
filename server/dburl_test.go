package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
)

func (e *env) v1(method, path, token string, body []byte) string {
	e.t.Helper()
	req, err := http.NewRequest(method, e.ts.URL+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp := e.do(req)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var head strings.Builder
	for k, vs := range resp.Header {
		head.WriteString(k + ": " + strings.Join(vs, ",") + "\n")
	}
	return resp.Status + "\n" + head.String() + string(b)
}

func secretsOf(t *testing.T, u string) []string {
	t.Helper()
	out := []string{u}
	if p := passwordOf(t, u); p != "" {
		out = append(out, p)
	}
	return out
}

func leaks(text string, secrets []string) string {
	for _, s := range secrets {
		if s != "" && strings.Contains(text, s) {
			return s
		}
	}
	return ""
}

func TestAC3DatabaseURLStaysInSatelleServer(t *testing.T) {
	u := pgtest.Schema(t)
	secrets := secretsOf(t, u)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	command := func(c hub.Command) []byte {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var replies []string
	for _, r := range []struct {
		method, path, token string
		body                []byte
	}{
		{"GET", "/v1/snapshot", token, nil},
		{"GET", "/v1/events?after=0", token, nil},
		{"GET", "/v1/events?after=99999", token, nil},
		{"GET", "/v1/events?after=x", token, nil},
		{"GET", "/v1/whoami", token, nil},
		{"GET", "/v1/grants", token, nil},
		{"GET", "/v1/blobs/sha256:" + strings.Repeat("0", 64), token, nil},
		{"GET", "/v1/snapshot", "", nil},
		{"GET", "/v1/snapshot", "not-a-token", nil},
		{"GET", "/v1/unknown", token, nil},
		{"POST", "/v1/command", token, command(hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}})},
		{"POST", "/v1/command", token, command(hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}})},
		{"POST", "/v1/command", token, command(hub.Command{Op: "no.such.op"})},
		{"POST", "/v1/command", token, []byte("{not json")},
		{"GET", "/v1/seed", token, nil},
	} {
		replies = append(replies, e.v1(r.method, r.path, r.token, r.body))
	}
	e.restart(withDatabase(u))
	replies = append(replies, e.v1("GET", "/v1/snapshot", token, nil))
	for i, reply := range replies {
		if s := leaks(reply, secrets); s != "" {
			t.Errorf("AC3: /v1 reply %d carries the database URL or its password:\n%s", i, reply)
		}
	}
	if leaks(e.logs.String(), secrets) != "" {
		t.Errorf("AC3: the log carries the database URL or its password")
	}
	err := filepath.WalkDir(e.data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if leaks(string(b), secrets) != "" {
			t.Errorf("AC3: %s on the volume carries the database URL or its password", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, fixture := range []string{
		"postgres://satelle-ledger:fixture-ledger-secret@127.0.0.1:1/satelle?connect_timeout=2",
		"postgres://satelle-ledger:fixture-ledger-secret@127.0.0.1:1/satelle?connect_timeout=2&password=fixture-query-secret",
		"postgres://satelle-ledger:fixture-ledger-secret@[::1",
	} {
		logs := &syncBuffer{}
		_, err := e.start(func(c *server.Config) {
			c.DatabaseURL = fixture
			c.Data = emptyVolume(t)
			c.Log.SetOutput(logs)
		})
		if err == nil {
			t.Fatalf("AC3: satelle-server started on an unreachable database %s", fixture)
		}
		for _, s := range []string{fixture, "fixture-ledger-secret", "fixture-query-secret"} {
			if strings.Contains(err.Error()+logs.String(), s) {
				t.Errorf("AC3: the startup error or log carries %q: %v\n%s", s, err, logs.String())
			}
		}
	}
}
