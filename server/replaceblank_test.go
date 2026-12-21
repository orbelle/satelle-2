package server_test

import (
	"encoding/json"
	"errors"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

func blankHub(t *testing.T, e *env) (string, hub.Position) {
	t.Helper()
	token, _ := e.accessToken(bob)
	rep, err := e.client(token).Init(t.Context(), "blank")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, e.logs.String())
	}
	return token, rep.Position
}

// tokenOnHost signs id in through the CLI with host label host: the
// sign-in's token acts as that host.
func (e *env) tokenOnHost(id oidctest.Identity, host string) string {
	e.t.Helper()
	form := e.tokenForm(e.code(id))
	form.Set("host_label", host)
	status, out := e.redeem(form)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		e.t.Fatalf("token: %d %v", status, out)
	}
	return token
}

func localLedger(t *testing.T) (*factory.Factory, string) {
	t.Helper()
	project := t.TempDir()
	runtime := filepath.Join(project, "runtime")
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{"driver"}}); err != nil {
		t.Fatal(err)
	}
	return f, filepath.Join(project, "runtime.local.bak")
}

func lastEvent(t *testing.T, s *factory.State) factory.Event {
	t.Helper()
	if len(s.Events) == 0 {
		t.Fatal("no events")
	}
	return s.Events[len(s.Events)-1]
}

func checkSeeded(t *testing.T, s *factory.State, blank hub.Position) {
	t.Helper()
	e := lastEvent(t, s)
	var named factory.Seeded
	if err := json.Unmarshal([]byte(e.Evidence), &named); err != nil {
		t.Fatal(err)
	}
	if e.Operation != factory.OpHubSeeded || named.Hub != blank.Hub || named.Seq != blank.Head.Seq || named.Hash != blank.Head.Hash {
		t.Fatalf("AC2: last event %s %s, want hub.seeded naming %+v", e.Operation, e.Evidence, blank)
	}
}

func TestAC2AC4ReplaceBlankOnVolumeArchivesTheBlankAuthority(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, blank := blankHub(t, e)
	local, backup := localLedger(t)
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatalf("AC2: replace-blank: %v\n%s", err, e.logs.String())
	}
	if out.Hosted.Hub != out.Seeded.Hub || out.Hosted.Head.Seq != out.Seeded.Head.Seq+1 {
		t.Fatalf("AC2: hosted %+v after seeded %+v", out.Hosted, out.Seeded)
	}
	archived := filepath.Join(e.data, hub.ArchivedPrefix+blank.Hub+"-"+strconv.FormatUint(blank.Head.Seq, 10))
	old, err := factory.ReadSnapshot(archived)
	if err != nil || hub.At(old) != blank {
		t.Fatalf("AC2: the blank authority was not moved aside intact: %v", err)
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil || snap.State.HubID != out.Seeded.Hub || snap.Position != out.Hosted {
		t.Fatalf("AC2: the hub does not serve the seed: %+v %v", snap.Position, err)
	}
	checkSeeded(t, snap.State, blank)
	if _, ok := snap.State.Authority["driver"]; !ok {
		t.Error("AC2: the seeded principals are missing")
	}
	saved, err := factory.ReadSnapshot(backup)
	if err != nil || hub.At(saved) != out.Seeded || out.Backup != out.Seeded {
		t.Fatalf("AC4: backup at %+v, seeded %+v: %v", out.Backup, out.Seeded, err)
	}
	if _, err := os.Lstat(filepath.Join(backup, "RETIRED")); !os.IsNotExist(err) {
		t.Error("AC4: the backup was taken after the local writer retired")
	}
	if target, _ := local.RetiredTo(); target != e.ts.URL {
		t.Errorf("AC2: the local writer is not retired: %q", target)
	}
	e.restart(nil)
	if snap, err := e.client(token).Snapshot(t.Context()); err != nil || snap.Position != out.Hosted {
		t.Fatalf("AC2: after a restart: %+v %v", snap.Position, err)
	}
}

func TestAC2ReplaceBlankInPostgresArchivesTheBlankFactoryRow(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u))
	first := e.srv
	t.Cleanup(func() { first.Close() })
	anon, err := hub.AnonymousClient(e.ts.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := anon.Info(t.Context()); err != nil || rep.Info.Ledger != hub.StorePostgres || contains(rep.Info.Features, hub.FeatureSeed) {
		t.Fatalf("AC1: a Postgres hub awaiting its owner: %+v %v", rep.Info, err)
	}
	token, blank := blankHub(t, e)
	local, backup := localLedger(t)
	blob, err := local.PutBlob([]byte("evidence"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatalf("AC2: replace-blank into Postgres: %v\n%s", err, e.logs.String())
	}
	var archived bool
	var blankEvents, blankHead uint64
	query(t, u, `SELECT archived FROM hub_factories WHERE factory = '`+blank.Hub+`'`, &archived)
	query(t, u, `SELECT (SELECT count(*) FROM hub_events WHERE factory = '`+blank.Hub+`'), (SELECT seq FROM hub_heads WHERE factory = '`+blank.Hub+`')`, &blankEvents, &blankHead)
	if !archived || blankEvents != blank.Head.Seq || blankHead != blank.Head.Seq {
		t.Fatalf("AC2: blank factory archived %v with %d events, head %d", archived, blankEvents, blankHead)
	}
	var seededArchived bool
	var seededHead uint64
	query(t, u, `SELECT f.archived, h.seq FROM hub_factories f JOIN hub_heads h USING (factory) WHERE factory = '`+out.Seeded.Hub+`'`, &seededArchived, &seededHead)
	if seededArchived || seededHead != out.Hosted.Head.Seq {
		t.Fatalf("AC2: seeded factory archived %v at head %d, want %d", seededArchived, seededHead, out.Hosted.Head.Seq)
	}
	if _, err := os.Lstat(filepath.Join(e.data, "authority")); !os.IsNotExist(err) {
		t.Fatalf("AC2: a ledger was written to the volume: %v", err)
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil || snap.Position != out.Hosted {
		t.Fatalf("AC2: snapshot %+v, want %+v: %v", snap.Position, out.Hosted, err)
	}
	checkSeeded(t, snap.State, blank)
	if data, err := e.client(token).Blob(t.Context(), blob); err != nil || string(data) != "evidence" {
		t.Fatalf("AC2: the seed's blob: %q %v", data, err)
	}
	e.restart(withDatabase(u))
	if e.srv.Ledger.ID() != out.Seeded.Hub {
		t.Fatalf("AC2: after a restart the hub serves %s, want %s", e.srv.Ledger.ID(), out.Seeded.Hub)
	}
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	if _, err := e.client(token).Command(t.Context(), grant); err != nil {
		t.Fatalf("AC2: a command on the seeded factory: %v", err)
	}
}

func TestAC2ReplaceBlankRefusedOverWorkNamingTheFirstEvent(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	rep, err := e.client(token).Command(t.Context(), grant)
	if err != nil {
		t.Fatal(err)
	}
	code, body := postReplace(t, e, token)
	if code != http.StatusConflict || !strings.Contains(body, "event "+strconv.FormatUint(rep.Position.Head.Seq, 10)+" is principal.add worker") {
		t.Fatalf("AC2: replace-blank over work = %d %s", code, body)
	}
	local, backup := localLedger(t)
	if _, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup}); err == nil {
		t.Fatal("AC2: the client seeded over work")
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Errorf("AC2: a refused seed retired the local writer to %q", target)
	}
}

func postReplace(t *testing.T, e *env, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+hub.ReplaceBlankPath+"sha256:"+strings.Repeat("0", 64), strings.NewReader("not a seed"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp := e.do(req)
	defer resp.Body.Close()
	var rep hub.Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return resp.StatusCode, rep.Error
}

func TestAC3ReplaceBlankRefusesADeviceCredentialAndAnotherPerson(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	device := e.bindGrant(bob.Subject, "bob", auth.KindDevice)
	if code, body := postReplace(t, e, device.AccessToken); code != http.StatusForbidden || !strings.Contains(body, "device") {
		t.Fatalf("AC3: the owner's device credential = %d %s", code, body)
	}
	local, backup := localLedger(t)
	if _, err := e.client(device.AccessToken).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup}); err == nil || !strings.Contains(err.Error(), "device") {
		t.Fatalf("AC3: the client seeded with a device credential: %v", err)
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Fatalf("AC3: a device credential's seed retired the local writer to %q", target)
	}
	grant := hub.Command{Op: "principal.add", Item: "carol", Grant: &kernel.Principal{Person: true, Roles: []string{"owner"}}}
	if _, err := e.client(token).Command(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	other := e.bindGrant(carol.Subject, "carol", auth.KindPerson)
	if code, body := postReplace(t, e, other.AccessToken); code != http.StatusForbidden || !strings.Contains(body, hub.ErrNotBoundOwner.Error()) {
		t.Fatalf("AC3: another person with role owner = %d %s", code, body)
	}
}

func TestAC5RetireAtTheHubRefusesEveryLaterCommand(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	local, backup := localLedger(t)
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatal(err)
	}
	device := e.bindGrant(bob.Subject, "bob", auth.KindDevice)
	if _, err := e.client(device.AccessToken).Retire(t.Context(), out.Seeded, "sub-bob-host"); status(err) != http.StatusForbidden || !strings.Contains(err.Error(), "person's act") {
		t.Fatalf("AC5: retire with a device credential: %v", err)
	}
	if _, err := e.client(e.tokenOnHost(bob, "host-a")).Retire(t.Context(), out.Seeded, "host-a"); err != nil {
		t.Fatalf("AC5: retire: %v", err)
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r, ok := factory.HostedRetired(snap.State)
	if !ok || r.Host != "host-a" || r.Seq != out.Seeded.Head.Seq {
		t.Fatalf("AC5: hub.retired %+v %v", r, ok)
	}
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	if _, err := e.client(token).Command(t.Context(), grant); status(err) != http.StatusGone {
		t.Fatalf("AC5: a command after the retire: %v", err)
	}
	if _, err := e.client(e.tokenOnHost(bob, "host-a")).Retire(t.Context(), out.Seeded, "host-a"); err == nil {
		t.Fatal("AC5: a second retire was accepted")
	}
}

func TestAC5RetireRefusedAfterALaterEvent(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	local, backup := localLedger(t)
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatal(err)
	}
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	later, err := e.client(token).Command(t.Context(), grant)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.client(e.tokenOnHost(bob, "host-a")).Retire(t.Context(), out.Seeded, "host-a")
	if status(err) != http.StatusConflict || !strings.Contains(err.Error(), "principal.add worker") {
		t.Fatalf("AC5: retire after a later event: %v", err)
	}
	if snap, err := e.client(token).Snapshot(t.Context()); err != nil || snap.Position != later.Position {
		t.Fatalf("AC5: the refused retire changed the hub: %+v %v", snap.Position, err)
	}
}

func TestAC1HubDescribesItselfToTheCheck(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	anon, err := hub.AnonymousClient(e.ts.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := anon.Info(t.Context())
	if err != nil || rep.Info.State != hub.HubAwaitingOwner || rep.Info.Owner != "" || !contains(rep.Info.Features, hub.FeatureSeed) {
		t.Fatalf("AC1: anonymous info while awaiting: %+v %v", rep.Info, err)
	}
	token, _ := blankHub(t, e)
	rep, err = e.client(token).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubBlank || rep.Info.Owner != "bob" || rep.Info.Ledger != hub.StoreVolume ||
		!contains(rep.Info.Features, hub.FeatureReplaceBlank) || !contains(rep.Info.Features, hub.FeatureDeviceLogin) {
		t.Fatalf("AC1: info of a blank hub: %+v %v", rep.Info, err)
	}
	grant := hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}
	if _, err := e.client(token).Command(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	rep, err = e.client(token).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubUnseeded || !strings.Contains(rep.Info.Detail, "0 stories") {
		t.Fatalf("AC1: info of a hub holding only a person's grant: %+v %v", rep.Info, err)
	}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func TestAC6HostingHasTheMigrationRunbookInOrder(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	start := strings.Index(doc, "#### Migration runbook")
	if start < 0 {
		t.Fatal("AC6: docs/HOSTING.md has no migration runbook")
	}
	runbook := doc[start:]
	at := 0
	for _, step := range []string{"**Check.**", "--check", "**Drain.**", "satelle serve --drain", "**Login.**", "satelle login",
		"**Seed.**", "--replace-blank", "runtime.local.bak", "**Device logins.**", "--device", "**Serve.**", "satelle serve",
		"**Verify.**", "satelle status", "satelle hub unseed --restore", "hub.retired"} {
		i := strings.Index(runbook[at:], step)
		if i < 0 {
			t.Fatalf("AC6: the runbook lacks %q after position %d", step, at)
		}
		at += i + len(step)
	}
}

func TestAC2PublishHostedLeavesNoBlobWhenTheSwapFails(t *testing.T) {
	db, err := ledgerpg.Open(t.Context(), pgtest.Schema(t), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	store := db.Store("")
	hosted, err := factory.InitOwnedIn(store, "blank", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	blank, err := hosted.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	local, _ := localLedger(t)
	sum, err := local.PutBlob([]byte("evidence"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stale := *blank
	stale.Sequence++
	if err := server.PublishHosted(store, nil, dir, nil, &stale, nil, local.Dir); err == nil {
		t.Fatal("AC2: the swap over a stale blank head was accepted")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "blobs")); err != nil || len(entries) != 0 {
		t.Fatalf("AC2: a failed swap left %d blobs on the volume: %v", len(entries), err)
	}
	if store.ID() != blank.HubID {
		t.Fatalf("AC2: a failed swap moved the store to %s", store.ID())
	}
	if err := server.PublishHosted(store, nil, dir, nil, blank, nil, local.Dir); err != nil {
		t.Fatalf("AC2: the retry after a failed swap: %v", err)
	}
	if data, err := (&factory.Factory{Dir: dir}).Blob(sum); err != nil || string(data) != "evidence" {
		t.Fatalf("AC2: the seed's blob after the retry: %q %v", data, err)
	}
	if store.ID() == blank.HubID {
		t.Fatal("AC2: the retry did not swap in the seed")
	}
}

func TestAC1AC2ReplaceBlankInPostgresPutsTheSeedsBlobsInTheBucket(t *testing.T) {
	u := pgtest.Schema(t)
	bucket := s3fake.New()
	e := newEnv(t, emptyVolume(t), withDatabase(u, withBucket(bucket)))
	t.Cleanup(func() { e.srv.Close() })
	anon, err := hub.AnonymousClient(e.ts.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := anon.Info(t.Context()); err != nil || rep.Info.Ledger != hub.StorePostgres || rep.Info.Blobs != hub.StoreTigris {
		t.Fatalf("AC1: a Postgres and bucket hub describes its storage as %+v: %v", rep.Info, err)
	}
	token, _ := blankHub(t, e)
	if rep, err := e.client(token).Info(t.Context()); err != nil || rep.Info.State != hub.HubBlank || rep.Info.Blobs != hub.StoreTigris {
		t.Fatalf("AC1: the blank hub: %+v %v", rep.Info, err)
	}
	local, backup := localLedger(t)
	evidence := []byte("seeded evidence")
	sum, err := local.PutBlob(evidence)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err != nil {
		t.Fatalf("AC2: replace-blank into Postgres and the bucket: %v\n%s", err, e.logs.String())
	}
	if got, ok := bucket.Object(blobstore.Key(sum)); !ok || string(got) != string(evidence) {
		t.Fatalf("AC2: the bucket holds %q at %s", got, blobstore.Key(sum))
	}
	var indexed string
	query(t, u, `SELECT factory FROM hub_blobs WHERE sha256 = '`+blobstore.Hex(sum)+`'`, &indexed)
	if indexed != out.Seeded.Hub {
		t.Fatalf("AC2: hub_blobs indexes the seed's blob under %q, want %s", indexed, out.Seeded.Hub)
	}
	if _, err := os.Lstat(filepath.Join(e.data, server.HostedDir, "blobs")); !os.IsNotExist(err) {
		t.Fatalf("AC2: the seed's blobs were written to the volume: %v", err)
	}
	if data, err := e.client(token).Blob(t.Context(), sum); err != nil || string(data) != string(evidence) {
		t.Fatalf("AC2: the seed's blob from the hub: %q %v", data, err)
	}
	if _, err := e.client(token).Command(t.Context(), hub.Command{Op: "replica.diverged", Evidence: sum}); err != nil {
		t.Fatalf("AC2: a command naming the seed's blob: %v", err)
	}
	e.restart(withDatabase(u, withBucket(bucket)))
	if data, err := e.client(token).Blob(t.Context(), sum); err != nil || string(data) != string(evidence) {
		t.Fatalf("AC2: the seed's blob after a restart: %q %v", data, err)
	}
}

func TestAC2ReplaceBlankRefusedOverABlankHubHoldingBlobsInTheBucket(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, withBucket(s3fake.New())))
	t.Cleanup(func() { e.srv.Close() })
	token, blank := blankHub(t, e)
	if _, err := e.client(token).PutBlob(t.Context(), []byte("uploaded before the seed")); err != nil {
		t.Fatal(err)
	}
	if rep, err := e.client(token).Info(t.Context()); err != nil || rep.Info.State != hub.HubWork || !strings.Contains(rep.Info.Detail, "blobs") {
		t.Fatalf("AC1: a blank ledger beside indexed blobs reported as %+v: %v", rep.Info, err)
	}
	if code, body := postReplace(t, e, token); code != http.StatusConflict || !strings.Contains(body, "holds blobs") {
		t.Fatalf("AC2: replace-blank over indexed blobs = %d %s", code, body)
	}
	local, backup := localLedger(t)
	if _, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup}); err == nil {
		t.Fatal("AC2: the client seeded over a hub holding blobs")
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Errorf("AC2: a refused seed retired the local writer to %q", target)
	}
	if e.srv.Ledger.ID() != blank.Hub {
		t.Fatalf("AC2: the refused seed moved the hub to %s", e.srv.Ledger.ID())
	}
	var archived bool
	query(t, u, `SELECT archived FROM hub_factories WHERE factory = '`+blank.Hub+`'`, &archived)
	if archived {
		t.Fatal("AC2: the refused seed archived the blank factory")
	}
}

func TestAC2LedgerStoreRefusesToArchiveABlankFactoryHoldingBlobs(t *testing.T) {
	db, err := ledgerpg.Open(t.Context(), pgtest.Schema(t), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	store := db.Store("")
	hosted, err := factory.InitOwnedIn(store, "blank", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	blank, err := hosted.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Blobs().Record(t.Context(), blank.HubID, blobstore.Blob{Digest: blobstore.Digest([]byte("x")), Size: 1}); err != nil {
		t.Fatal(err)
	}
	local, _ := localLedger(t)
	err = server.PublishHosted(store, nil, t.TempDir(), &s3store.Store{Client: s3fake.New(), Bucket: bucketName, Spool: t.TempDir()}, blank, nil, local.Dir)
	if !errors.Is(err, factory.ErrBlankHoldsBlobs) {
		t.Fatalf("AC2: archiving a blank factory with indexed blobs: %v", err)
	}
	if store.ID() != blank.HubID {
		t.Fatalf("AC2: the refused swap moved the store to %s", store.ID())
	}
}

func TestAC1AC2ReplaceBlankCarryingUnanchoredObservationsRecordsOnlyHubSeeded(t *testing.T) {
	for _, store := range []string{"volume", "postgres"} {
		t.Run(store, func(t *testing.T) {
			var cfg func(*server.Config)
			if store == "postgres" {
				cfg = withDatabase(pgtest.Schema(t))
			}
			e := newEnv(t, emptyVolume(t), cfg)
			token, blank := blankHub(t, e)
			local, backup := localLedger(t)
			for _, subject := range []string{"sto_00000001", "sto_00000002"} {
				if _, err := local.Observe(factory.OpSessionSeen, subject, map[string]string{"harness": "claude"}, false); err != nil {
					t.Fatal(err)
				}
			}
			out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
			if err != nil {
				t.Fatalf("replace-blank with an unanchored observation log: %v\n%s", err, e.logs.String())
			}
			if out.Hosted.Head.Seq != out.Seeded.Head.Seq+1 {
				t.Fatalf("hosted %+v after seeded %+v: the seeding recorded more than hub.seeded", out.Hosted, out.Seeded)
			}
			snap, err := e.client(token).Snapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			checkSeeded(t, snap.State, blank)
			if store == "volume" {
				want, err := os.ReadFile(factory.ObservationLogPath(local.Dir))
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(factory.ObservationLogPath(filepath.Join(e.data, "authority")))
				if err != nil || string(got) != string(want) {
					t.Fatalf("the hub's observation log is not the seeded one: %v", err)
				}
			}
			if _, err := e.client(e.tokenOnHost(bob, "host-a")).Retire(t.Context(), out.Seeded, "host-a"); err != nil {
				t.Fatalf("retire after a seed carrying observations: %v", err)
			}
			snap, err = e.client(token).Snapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if r, ok := factory.HostedRetired(snap.State); !ok || r.Seq != out.Seeded.Head.Seq {
				t.Fatalf("the retire is not the hub's last event: %s", lastEvent(t, snap.State).Operation)
			}
		})
	}
}
