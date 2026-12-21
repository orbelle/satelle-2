package server_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

func readOnlyRoot(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	root := t.TempDir()
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o700) })
	t.Chdir(root)
	t.Setenv("HOME", root)
	return tmp
}

func scratchOnly(t *testing.T, tmp string) {
	t.Helper()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), server.ScratchPrefix) {
		var names []string
		for _, x := range entries {
			names = append(names, x.Name())
		}
		t.Fatalf("the temporary directory holds %v, not one %s* scratch directory", names, server.ScratchPrefix)
	}
}

func emptyDir(t *testing.T, dir, what string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s holds %d entries after the server stopped: %v", what, len(entries), entries[0].Name())
	}
}

func stateless(u string, bucket *s3fake.Fake, more ...func(*server.Config)) func(*server.Config) {
	return withDatabase(u, append([]func(*server.Config){withBucket(bucket), func(c *server.Config) { c.Data = "" }}, more...)...)
}

func TestAC1StatelessServerServesSignInMCPFactoryPagesAndHealthzWithOnlyTheTemporaryDirectoryWritable(t *testing.T) {
	tmp := readOnlyRoot(t)
	root, _ := os.Getwd()
	u := pgtest.Schema(t)
	bucket := s3fake.New()
	e := newEnv(t, "", stateless(u, bucket, withBuild))
	if !e.srv.AwaitingOwner() || !strings.Contains(e.logs.String(), "empty database awaiting its owner") {
		t.Fatalf("AC1: an empty database does not await its owner:\n%s", e.logs.String())
	}
	scratchOnly(t, tmp)
	token, _ := e.accessToken(bob)
	c := e.client(token)
	if _, err := c.Init(t.Context(), "press"); err != nil {
		t.Fatalf("AC1: init: %v\n%s", err, e.logs.String())
	}
	session := e.session(bob)
	if !e.live(session) {
		t.Fatal("AC1: the sign-in session is not live")
	}
	if resp, body := e.get("/f", nil, session); resp.StatusCode != http.StatusOK {
		t.Fatalf("AC1: the factory pages: %s %s", resp.Status, body)
	}
	e.ok(e.readToken(bob.Subject, "press"), "list_factories", nil)
	if status, h, body := e.healthz(); status != http.StatusOK || h.Name != "satelle-server" {
		t.Fatalf("AC1: /healthz = %d %s", status, body)
	}
	sum, err := c.PutBlob(t.Context(), []byte("evidence"))
	if err != nil {
		t.Fatalf("AC1: put a blob: %v", err)
	}
	if _, ok := bucket.Object(blobstore.Key(sum)); !ok {
		t.Fatal("AC1: the blob is not in the bucket")
	}
	emptyDir(t, root, "the read-only root")
	scratchOnly(t, tmp)
	if err := e.srv.Close(); err != nil {
		t.Fatal(err)
	}
	emptyDir(t, tmp, "the temporary directory")
}

func TestAC2AnotherMachineServesEveryLedgerSignInSessionAndBlobAfterTheFirstIsKilled(t *testing.T) {
	first := readOnlyRoot(t)
	u := pgtest.Schema(t)
	bucket := s3fake.New()
	e := newEnv(t, "", stateless(u, bucket))
	token, _ := e.accessToken(bob)
	c := e.client(token)
	if _, err := c.Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	evidence := []byte("gate output")
	sum, err := c.PutBlob(t.Context(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(t.Context(), hub.Command{Op: "replica.diverged", Evidence: sum}); err != nil {
		t.Fatal(err)
	}
	session := e.session(bob)
	mcpToken := e.readToken(bob.Subject, "press")
	before, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := e.srv.Ledger.ID()
	e.srv.Close()
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}

	second := t.TempDir()
	t.Setenv("TMPDIR", second)
	e.restart(stateless(u, bucket))
	scratchOnly(t, second)
	if e.srv.AwaitingOwner() || e.srv.Ledger.ID() != id {
		t.Fatalf("AC2: the second machine serves factory %q (awaiting owner %v), want %s", e.srv.Ledger.ID(), e.srv.AwaitingOwner(), id)
	}
	after, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("AC2: the access token on the second machine: %v", err)
	}
	if after.Position.Head != before.Position.Head || after.Position.Hub != before.Position.Hub {
		t.Fatalf("AC2: the ledger moved: %+v, want %+v", after.Position, before.Position)
	}
	if !e.live(session) {
		t.Fatal("AC2: the session was lost with the first machine")
	}
	if got, err := c.Blob(t.Context(), sum); err != nil || !bytes.Equal(got, evidence) {
		t.Fatalf("AC2: the blob on the second machine: %q %v", got, err)
	}
	e.ok(mcpToken, "list_factories", nil)
}

func TestAC4StatelessServerNamesTheMissingSetting(t *testing.T) {
	readOnlyRoot(t)
	u := pgtest.Schema(t)
	e := &env{t: t, logs: &syncBuffer{}, iss: oidctest.New(t, clientID, clientSecret), ts: httptest.NewServer(http.NotFoundHandler())}
	t.Cleanup(e.ts.Close)
	for name, edit := range map[string]func(*server.Config){
		server.DatabaseURLSetting: func(c *server.Config) { c.Data, c.BlobBucket, c.BlobClient = "", bucketName, s3fake.New() },
		server.BlobBucketSetting:  func(c *server.Config) { c.Data, c.DatabaseURL = "", u },
	} {
		if _, err := e.start(edit); err == nil || !strings.Contains(err.Error(), name+" is not set") {
			t.Errorf("AC4: started without %s: %v", name, err)
		}
	}
}

func TestAC5AnEmptyDatabaseIsInitialisedOrSeededIntoPostgresAndTheBucketWithNoVolume(t *testing.T) {
	t.Run("init", func(t *testing.T) {
		tmp := readOnlyRoot(t)
		u := pgtest.Schema(t)
		e := newEnv(t, "", stateless(u, s3fake.New()))
		token, _ := e.accessToken(bob)
		if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
			t.Fatalf("AC5: init: %v", err)
		}
		var factories int
		query(t, u, `SELECT count(*) FROM hub_factories`, &factories)
		if factories != 1 || e.srv.Ledger.ID() == "" {
			t.Fatalf("AC5: Postgres holds %d factories", factories)
		}
		e.srv.Close()
		emptyDir(t, tmp, "the temporary directory")
	})
	t.Run("seed", func(t *testing.T) {
		tmp := readOnlyRoot(t)
		u := pgtest.Schema(t)
		bucket := s3fake.New()
		e := newEnv(t, "", stateless(u, bucket))
		token, _ := blankHub(t, e)
		local, backup := localLedger(t)
		evidence := []byte("seeded evidence")
		sum, err := local.PutBlob(evidence)
		if err != nil {
			t.Fatal(err)
		}
		out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
		if err != nil {
			t.Fatalf("AC5: seed: %v\n%s", err, e.logs.String())
		}
		if e.srv.Ledger.ID() != out.Seeded.Hub {
			t.Fatalf("AC5: Postgres serves %s, want the seed's %s", e.srv.Ledger.ID(), out.Seeded.Hub)
		}
		if got, ok := bucket.Object(blobstore.Key(sum)); !ok || !bytes.Equal(got, evidence) {
			t.Fatalf("AC5: the bucket holds %q", got)
		}
		e.srv.Close()
		emptyDir(t, tmp, "the temporary directory")
	})
}
