package hook

import (
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

func TestAC7HooksOnAJoinedMachineLeaveObservationsOnlyAtTheHub(t *testing.T) {
	t.Setenv("SATELLE_TOKEN_FILE", "")
	r := newRepo(t)
	f, err := factory.Open(filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	defer srv.Close()
	token, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	root := testutil.TempDir(t)
	gitRun(t, root, "init", "-q", "-b", "main")
	write(t, filepath.Join(root, ".gitignore"), ".satelle/runtime/\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-q", "-m", "init")
	project := filepath.Join(root, ".satelle")
	runtime := filepath.Join(project, "runtime")
	if err := replica.Join(t.Context(), runtime, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	joined := &repo{t: t, root: root, project: project, now: r.now}
	joined.env = Env{Root: root, Project: project, Host: "laptop", Applied: func() (string, error) { return "", nil }, Now: func() time.Time { return joined.now }}
	for _, session := range []string{"j-1", "j-2"} {
		joined.run("SessionStart", session, map[string]any{"source": "startup"})
		joined.run("Stop", session, nil)
		joined.run("SessionEnd", session, map[string]any{"reason": "other"})
	}
	store, err := replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	store.SetBatchEvery(time.Nanosecond)
	if err := store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	at, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	lines, err := at.ObservationLines(factory.OpSessionSeen)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []string
	for _, l := range lines {
		if l.Host == "laptop" {
			sessions = append(sessions, l.Subject)
		}
	}
	if strings.Join(sessions, ",") != "j-1,j-2" {
		t.Fatalf("AC7: the hub's log holds %v from the joined machine: %+v", sessions, lines)
	}
	for _, e := range at.Events {
		if e.Operation == factory.OpSessionSeen {
			t.Fatalf("AC7: session.seen reached the chain: %+v", e)
		}
	}
	err = filepath.WalkDir(runtime, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == "observations" || strings.HasPrefix(d.Name(), "log.jsonl") || d.Name() == factory.LedgerDB {
			t.Errorf("AC7: the joined machine stores %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	held, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if held.HoldsObservationLog() {
		t.Fatal("AC7: the replica holds the observation log")
	}
	if n, _ := held.SessionsRecorded(); n != 0 {
		t.Fatalf("AC3: the replica counts %d sessions before any anchor", n)
	}
	if err := f.AddPrincipal("bob", "ada", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	got := context(t, joined.run("SessionStart", "j-3", map[string]any{"source": "startup"}), "SessionStart")
	if strings.Contains(got, "sessions recorded") {
		t.Fatalf("the joined machine's start context carries ledger totals: %s", got)
	}
	again, err := replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	anchored, err := again.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := anchored.SessionsRecorded(); n != 2 {
		t.Fatalf("AC3: the joined machine counts %d sessions after the hub anchored the log", n)
	}
	if _, err := os.Stat(filepath.Join(runtime, "observations")); err == nil {
		t.Fatal("AC7: the joined machine made an observation log")
	}
}
