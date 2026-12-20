package server_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth"
)

func strayStory(t *testing.T, e *env, token string) (string, hub.Position) {
	t.Helper()
	rep, err := e.client(token).Command(t.Context(), hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "stray"}})
	if err != nil {
		t.Fatalf("story.new at the hub: %v", err)
	}
	return rep.Result.Item.ID, rep.Position
}

func postReplaceUnseeded(t *testing.T, e *env, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+hub.ReplaceUnseededPath+"sha256:"+strings.Repeat("0", 64), strings.NewReader("not a seed"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp := e.do(req)
	defer resp.Body.Close()
	var rep hub.Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return resp.StatusCode, rep.Error
}

func seedUnseeded(t *testing.T, e *env, token string) (hub.Seeding, *factory.Factory, error) {
	t.Helper()
	local, backup := localLedger(t)
	out, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceUnseeded: true, Backup: backup})
	return out, local, err
}

func checkArchivedStories(t *testing.T, s *factory.State, at hub.Position, stories ...string) {
	t.Helper()
	checkSeeded(t, s, at)
	var named factory.Seeded
	if err := json.Unmarshal([]byte(lastEvent(t, s).Evidence), &named); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(named.Stories, stories) {
		t.Fatalf("AC2: hub.seeded lists archived stories %v, want %v", named.Stories, stories)
	}
}

func TestAC1HubNeverSeededHoldingAStrayStoryIsUnseededWork(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	id, at := strayStory(t, e, token)
	rep, err := e.client(token).Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in := rep.Info
	if in.State != "unseeded work" || !contains(in.Features, hub.FeatureReplaceUnseeded) {
		t.Fatalf("AC1: info of a hub holding a stray story: %+v", in)
	}
	events := strconv.FormatUint(at.Head.Seq, 10) + " events"
	if !strings.Contains(in.Detail, events) || !strings.Contains(in.Detail, "1 stories") || !strings.Contains(in.Detail, id) {
		t.Fatalf("AC1: detail %q names neither %q nor one story %s", in.Detail, events, id)
	}
	if in.Unseeded == nil || in.Unseeded.Events != at.Head.Seq || !slices.Equal(in.Unseeded.StoryIDs(), []string{id}) {
		t.Fatalf("AC1: unseeded %+v", in.Unseeded)
	}
}

func TestAC2AC5ReplaceUnseededOnVolumeArchivesTheStrayStory(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	id, at := strayStory(t, e, token)
	local, backup := localLedger(t)
	if _, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup}); err == nil || !strings.Contains(err.Error(), "--replace-unseeded") {
		t.Fatalf("AC2: --replace-blank over unseeded work: %v", err)
	}
	out, _, err := seedUnseeded(t, e, token)
	if err != nil {
		t.Fatalf("AC5: replace-unseeded: %v\n%s", err, e.logs.String())
	}
	archived, err := factory.ReadSnapshot(filepath.Join(e.data, hub.ArchivedPrefix+at.Hub+"-"+strconv.FormatUint(at.Head.Seq, 10)))
	if err != nil || hub.At(archived) != at {
		t.Fatalf("AC2: the unseeded ledger was not archived intact: %v", err)
	}
	if it := archived.Items[id]; it == nil || it.Fields["title"] != "stray" {
		t.Fatalf("AC5: the archive does not hold the stray story %s", id)
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil || snap.State.HubID != out.Seeded.Hub || snap.Position != out.Hosted {
		t.Fatalf("AC2: the hub does not serve the seed: %+v %v", snap.Position, err)
	}
	checkArchivedStories(t, snap.State, at, id)
	if _, ok := snap.State.Items[id]; ok {
		t.Fatal("AC2: the stray story was carried into the seeded ledger")
	}
}

func TestAC2AC5ReplaceUnseededInPostgresArchivesTheFactoryAndKeepsItsStoryBlob(t *testing.T) {
	u := pgtest.Schema(t)
	bucket := s3fake.New()
	e := newEnv(t, emptyVolume(t), withDatabase(u, withBucket(bucket)))
	t.Cleanup(func() { e.srv.Close() })
	token, _ := blankHub(t, e)
	id, _ := strayStory(t, e, token)
	revised, err := e.client(token).Command(t.Context(), hub.Command{Op: factory.OpStoryRevise, Story: &factory.StoryFile{ID: id, Title: "stray, revised"}, Evidence: "a clearer title"})
	if err != nil {
		t.Fatal(err)
	}
	at := revised.Position
	rep, err := e.client(token).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubUnseeded || len(rep.Info.Unseeded.Blobs) != 1 {
		t.Fatalf("AC1: a hub whose story attaches a blob: %+v %v", rep.Info, err)
	}
	kept := rep.Info.Unseeded.Blobs[0]
	out, _, err := seedUnseeded(t, e, token)
	if err != nil {
		t.Fatalf("AC5: replace-unseeded into Postgres: %v\n%s", err, e.logs.String())
	}
	var archived bool
	var events uint64
	var indexed string
	query(t, u, `SELECT archived FROM hub_factories WHERE factory = '`+at.Hub+`'`, &archived)
	query(t, u, `SELECT count(*) FROM hub_events WHERE factory = '`+at.Hub+`'`, &events)
	query(t, u, `SELECT factory FROM hub_blobs WHERE sha256 = '`+blobstore.Hex(kept)+`'`, &indexed)
	if !archived || events != at.Head.Seq || indexed != at.Hub {
		t.Fatalf("AC2: archived %v with %d events (want %d), the story's blob indexed under %q", archived, events, at.Head.Seq, indexed)
	}
	if _, ok := bucket.Object(blobstore.Key(kept)); !ok {
		t.Fatal("AC2: the story's blob left the bucket")
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil || snap.Position != out.Hosted {
		t.Fatalf("AC2: snapshot %+v, want %+v: %v", snap.Position, out.Hosted, err)
	}
	checkArchivedStories(t, snap.State, at, id)
}

func TestAC3ReplaceUnseededRefusedOverADriversEvent(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	strayStory(t, e, token)
	grant := hub.Command{Op: "principal.add", Item: "driver", Grant: &kernel.Principal{Roles: []string{"driver"}}}
	if _, err := e.client(token).Command(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	driver := e.bindGrant("sub-driver", "driver", auth.KindDevice)
	claimed, err := e.client(driver.AccessToken).Command(t.Context(), hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "sub-driver-host", Version: "test"}})
	if err != nil {
		t.Fatalf("driver.claim: %v", err)
	}
	if rep, err := e.client(token).Info(t.Context()); err != nil || rep.Info.State != hub.HubWork || !strings.Contains(rep.Info.Detail, factory.OpDriverClaim) {
		t.Fatalf("AC3: info of a hub holding a driver's event: %+v %v", rep.Info, err)
	}
	if code, body := postReplaceUnseeded(t, e, token); code != http.StatusConflict || !strings.Contains(body, factory.OpDriverClaim) {
		t.Fatalf("AC3: replace-unseeded over a driver's event = %d %s", code, body)
	}
	out, local, err := seedUnseeded(t, e, token)
	if err == nil {
		t.Fatalf("AC3: the client seeded over a driver's event: %+v", out)
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Errorf("AC3: a refused seed retired the local writer to %q", target)
	}
	if snap, err := e.client(token).Snapshot(t.Context()); err != nil || snap.Position.Head.Seq < claimed.Position.Head.Seq || snap.Position.Hub != claimed.Position.Hub {
		t.Fatalf("AC3: the refused seed changed the hub: %+v %v", snap.Position, err)
	}
}

func TestAC3ReplaceUnseededRefusedOverAHubAlreadySeeded(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	strayStory(t, e, token)
	first, _, err := seedUnseeded(t, e, token)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := postReplaceUnseeded(t, e, token); code != http.StatusConflict || !strings.Contains(body, factory.ErrSeeded.Error()) {
		t.Fatalf("AC3: replace-unseeded over a seeded hub = %d %s", code, body)
	}
	if _, _, err := seedUnseeded(t, e, token); err == nil {
		t.Fatal("AC3: the client seeded over a seeded hub")
	}
	if snap, err := e.client(token).Snapshot(t.Context()); err != nil || snap.Position != first.Hosted {
		t.Fatalf("AC3: the refused seed changed the hub: %+v %v", snap.Position, err)
	}
}

func TestAC3ReplaceUnseededRefusedOverABlobNoStoryAttaches(t *testing.T) {
	u := pgtest.Schema(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, withBucket(s3fake.New())))
	t.Cleanup(func() { e.srv.Close() })
	token, blank := blankHub(t, e)
	strayStory(t, e, token)
	stray, err := e.client(token).PutBlob(t.Context(), []byte("attached to nothing"))
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := e.client(token).Info(t.Context()); err != nil || rep.Info.State != hub.HubWork || !strings.Contains(rep.Info.Detail, stray) {
		t.Fatalf("AC3: info of a hub holding a stray blob: %+v %v", rep.Info, err)
	}
	if code, body := postReplaceUnseeded(t, e, token); code != http.StatusConflict || !strings.Contains(body, stray) {
		t.Fatalf("AC3: replace-unseeded over a stray blob = %d %s", code, body)
	}
	if e.srv.Ledger.ID() != blank.Hub {
		t.Fatalf("AC3: the refused seed moved the hub to %s", e.srv.Ledger.ID())
	}
}

func TestAC4ReplaceUnseededRefusesADeviceCredentialAndAnotherPerson(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	strayStory(t, e, token)
	device := e.bindGrant(bob.Subject, "bob", auth.KindDevice)
	if code, body := postReplaceUnseeded(t, e, device.AccessToken); code != http.StatusForbidden || !strings.Contains(body, "device") {
		t.Fatalf("AC4: the owner's device credential = %d %s", code, body)
	}
	out, local, err := seedUnseeded(t, e, device.AccessToken)
	if err == nil || !strings.Contains(err.Error(), "device") {
		t.Fatalf("AC4: the client seeded with a device credential: %+v %v", out, err)
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Fatalf("AC4: a device credential's seed retired the local writer to %q", target)
	}
	grant := hub.Command{Op: "principal.add", Item: "carol", Grant: &kernel.Principal{Person: true, Roles: []string{"owner"}}}
	if _, err := e.client(token).Command(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	other := e.bindGrant(carol.Subject, "carol", auth.KindPerson)
	if code, body := postReplaceUnseeded(t, e, other.AccessToken); code != http.StatusForbidden || !strings.Contains(body, hub.ErrNotBoundOwner.Error()) {
		t.Fatalf("AC4: another person with role owner = %d %s", code, body)
	}
}

func TestAC3ReplaceUnseededRefusedOverAVolumeHubSeededDirectly(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := e.accessToken(bob)
	direct, _ := localLedger(t)
	seeded, err := e.client(token).SeedSignedIn(t.Context(), direct, "bob")
	if err != nil {
		t.Fatalf("direct seed: %v\n%s", err, e.logs.String())
	}
	if _, err := os.Stat(filepath.Join(e.data, "authority", factory.SeededMarker)); err != nil {
		t.Fatalf("AC3: the direct seed left no marker: %v", err)
	}
	strayStory(t, e, token)
	rep, err := e.client(token).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubWork || rep.Info.Unseeded != nil || !strings.Contains(rep.Info.Detail, factory.ErrSeeded.Error()) {
		t.Fatalf("AC1,AC3: info of a hub seeded directly, holding a stray story: %+v %v", rep.Info, err)
	}
	if code, body := postReplaceUnseeded(t, e, token); code != http.StatusConflict || !strings.Contains(body, factory.ErrSeeded.Error()) {
		t.Fatalf("AC3: replace-unseeded over a hub seeded directly = %d %s", code, body)
	}
	before, err := e.client(token).Snapshot(t.Context())
	if err != nil || before.Position.Hub != seeded.Hub {
		t.Fatalf("snapshot: %+v %v", before.Position, err)
	}
	out, local, err := seedUnseeded(t, e, token)
	if err == nil || !strings.Contains(err.Error(), "neither blank nor unseeded work") {
		t.Fatalf("AC3: the client seeded over a hub seeded directly: %+v %v", out, err)
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Errorf("AC3: a refused seed retired the local writer to %q", target)
	}
	if after, err := e.client(token).Snapshot(t.Context()); err != nil || after.Position != before.Position {
		t.Fatalf("AC3: the refused seed changed the hub: %+v %v", after.Position, err)
	}
}

func TestAC1AC3ReplaceRefusedOverAnInitOnlyVolumeHubSeededDirectly(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := e.accessToken(bob)
	direct, err := factory.InitOwned(filepath.Join(t.TempDir(), "runtime"), "app", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.client(token).SeedSignedIn(t.Context(), direct, "bob"); err != nil {
		t.Fatalf("direct seed: %v\n%s", err, e.logs.String())
	}
	if _, err := os.Stat(filepath.Join(e.data, "authority", factory.SeededMarker)); err != nil {
		t.Fatalf("AC3: the direct seed left no marker: %v", err)
	}
	before, err := e.client(token).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := factory.InitOnly(before.State); err != nil {
		t.Fatalf("AC3: the directly seeded ledger is not init-only: %v", err)
	}
	rep, err := e.client(token).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubWork || rep.Info.Unseeded != nil || !strings.Contains(rep.Info.Detail, factory.ErrSeeded.Error()) {
		t.Fatalf("AC1,AC3: info of an init-only hub seeded directly: %+v %v", rep.Info, err)
	}
	if code, body := postReplaceUnseeded(t, e, token); code != http.StatusConflict || !strings.Contains(body, factory.ErrSeeded.Error()) {
		t.Fatalf("AC3: replace-unseeded over an init-only hub seeded directly = %d %s", code, body)
	}
	if code, body := postReplace(t, e, token); code != http.StatusConflict || !strings.Contains(body, factory.ErrSeeded.Error()) {
		t.Fatalf("AC3: replace-blank over an init-only hub seeded directly = %d %s", code, body)
	}
	for flag, opts := range map[string]hub.SeedOptions{
		"neither blank nor unseeded work": {SignIn: true, ReplaceUnseeded: true},
		"not blank":                       {SignIn: true, ReplaceBlank: true},
	} {
		local, backup := localLedger(t)
		opts.Backup = backup
		out, err := e.client(token).SeedWith(t.Context(), local, "bob", opts)
		if err == nil || !strings.Contains(err.Error(), flag) || !strings.Contains(err.Error(), factory.ErrSeeded.Error()) {
			t.Fatalf("AC3: the client seeded over an init-only hub seeded directly: %+v %v", out, err)
		}
		if target, _ := local.RetiredTo(); target != "" {
			t.Errorf("AC3: a refused seed retired the local writer to %q", target)
		}
	}
	if after, err := e.client(token).Snapshot(t.Context()); err != nil || after.Position != before.Position {
		t.Fatalf("AC3: the refused seeds changed the hub: %+v %v", after.Position, err)
	}
}
