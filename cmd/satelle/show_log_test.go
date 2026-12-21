package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
)

const showLogStream = `{"type":"system","subtype":"init","model":"claude-opus-5-5"}
{"type":"assistant","message":{"content":[{"type":"text","text":"Running the tests."},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"FAIL ./x"}]}}
{"type":"result","subtype":"success","result":"stopped before satelle done"}
`

func joinedSessionLog(t *testing.T) (*factory.Factory, string, string) {
	t.Helper()
	t.Setenv("SATELLE_TOKEN_FILE", "")
	f, id := joinedLandLedger(t)
	sum, err := f.PutBlob([]byte(showLogStream))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordSessionLog(id, factory.SessionLog{Session: "sess-1", Epoch: 1, Log: sum, Bytes: len(showLogStream)}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(t.TempDir(), ".satelle", "runtime")
	if err := replica.Join(t.Context(), runtime, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "blobs", strings.TrimPrefix(sum, "sha256:"))); err == nil {
		t.Fatal("the joined host already holds the log blob")
	}
	return f, id, runtime
}

func TestAC1ShowLogPrintsAnEndedSessionsLogFetchedFromTheHub(t *testing.T) {
	_, id, runtime := joinedSessionLog(t)
	out, err := stdout(t, func() error { return showCommand([]string{id, "--log", "1"}, globals{dir: runtime}) })
	if err != nil {
		t.Fatalf("AC1: %v", err)
	}
	for _, want := range []string{id + " epoch 1 session sess-1", "assistant: Running the tests.", `tool Bash: {"command":"go test ./..."}`, "  error: FAIL ./x", "final success: stopped before satelle done"} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC1: the hub's log lacks %q:\n%s", want, out)
		}
	}
}

func TestAC2ShowLogRawPrintsTheStoredBytes(t *testing.T) {
	_, id, runtime := joinedSessionLog(t)
	out, err := stdout(t, func() error { return showCommand([]string{id, "--log", "1", "--raw"}, globals{dir: runtime}) })
	if err != nil || out != showLogStream {
		t.Fatalf("AC2: --raw printed %q: %v", out, err)
	}
}

func TestAC4ShowLogRefusesAnEpochWithNoLogNamingThoseWithOne(t *testing.T) {
	_, id, runtime := joinedSessionLog(t)
	_, err := stdout(t, func() error { return showCommand([]string{id, "--log", "2"}, globals{dir: runtime}) })
	if err == nil || !strings.Contains(err.Error(), "no session log for epoch 2") || !strings.Contains(err.Error(), "epochs with one: 1") {
		t.Fatalf("AC4: %v", err)
	}
	bare, ids := showLedger(t)
	s, err := bare.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := showLog(&strings.Builder{}, s, ids["Queued"], "1", false, noBlobs); err == nil || !strings.Contains(err.Error(), "no stored session log for any epoch") {
		t.Fatalf("AC4: an item with no log: %v", err)
	}
	for _, args := range [][]string{{id, "--log"}, {id, "--raw"}, {id, "--log", "1", "--json"}} {
		if err := showCommand(args, globals{dir: runtime}); err == nil || err.Error() != showUsage {
			t.Fatalf("show %v: %v", args, err)
		}
	}
	if err := showCommand([]string{id, "--log", "x"}, globals{dir: runtime}); err == nil || !strings.Contains(err.Error(), "positive whole number") {
		t.Fatalf("show --log x: %v", err)
	}
}
