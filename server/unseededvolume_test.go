package server_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
)

type unseededVolume struct {
	e      *env
	u      string
	bucket *s3fake.Fake
	token  string
	device string
	other  string
	story  string
	kept   string
	at     hub.Position
}

func importing(u string, bucket *s3fake.Fake) func(*server.Config) {
	return withDatabase(u, withBucket(bucket), func(c *server.Config) { c.ImportAuthFiles = true })
}

func unseededVolumeBesideADatabase(t *testing.T) unseededVolume {
	t.Helper()
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	id, _ := strayStory(t, e, token)
	revised, err := e.client(token).Command(t.Context(), hub.Command{Op: factory.OpStoryRevise, Story: &factory.StoryFile{ID: id, Title: "stray, revised"}, Evidence: "a clearer title"})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := e.client(token).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubUnseeded || len(rep.Info.Unseeded.Blobs) != 1 {
		t.Fatalf("the volume's hub before the database: %+v %v", rep.Info, err)
	}
	device, err := e.srv.Store.IssueGrant(auth.AccountKey(namespace, bob.Subject), auth.KindDevice, "nuc")
	if err != nil {
		t.Fatal(err)
	}
	other := e.bindGrant(carol.Subject, "carol", auth.KindPerson)
	v := unseededVolume{e: e, u: pgtest.Schema(t), bucket: s3fake.New(), token: token, device: device.AccessToken, other: other.AccessToken,
		story: id, kept: rep.Info.Unseeded.Blobs[0], at: revised.Position}
	e.restart(importing(v.u, v.bucket))
	return v
}

func TestAC1AC5AServerWithADatabaseServesPostgresAndReportsTheVolumesUnseededLedger(t *testing.T) {
	v := unseededVolumeBesideADatabase(t)
	e := v.e
	if e.srv.Ledger == nil || e.srv.Ledger.ID() != "" || !e.srv.AwaitingOwner() {
		t.Fatalf("AC1: the server does not serve an empty Postgres ledger: %v awaiting %v\n%s", e.srv.Ledger, e.srv.AwaitingOwner(), e.logs.String())
	}
	logs := e.logs.String()
	if strings.Contains(logs, "stays in use until it is imported") || !strings.Contains(logs, "never seeded") || !strings.Contains(logs, "--replace-unseeded") {
		t.Fatalf("AC1: the start does not report the volume's ledger as unseeded work:\n%s", logs)
	}
	var factories int
	query(t, v.u, `SELECT count(*) FROM hub_factories`, &factories)
	if factories != 0 {
		t.Fatalf("AC1: the database holds %d factories before the seed", factories)
	}
	rep, err := e.client(v.token).Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in := rep.Info
	if in.Ledger != hub.StorePostgres || in.Blobs != hub.StoreTigris {
		t.Fatalf("AC1: storage ledger %s, blobs %s", in.Ledger, in.Blobs)
	}
	if in.State != hub.HubUnseeded || in.Unseeded == nil || !slices.Equal(in.Unseeded.StoryIDs(), []string{v.story}) || in.Unseeded.Events != v.at.Head.Seq {
		t.Fatalf("AC1: info does not report the volume's ledger as unseeded work: %+v", in)
	}
	if !contains(in.Features, hub.FeatureReplaceUnseeded) || in.Owner != "bob" || rep.Principal != "bob" {
		t.Fatalf("AC1: the bound owner is not offered --replace-unseeded: %+v", in)
	}
	anon, err := hub.AnonymousClient(e.ts.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := anon.Info(t.Context()); err != nil || rep.Info.State != hub.HubUnseeded || rep.Info.Unseeded != nil || rep.Info.Detail != "" {
		t.Fatalf("AC1: anonymous info names the stories of unseeded work: %+v %v", rep.Info, err)
	}
	if code, rep := e.bearer("/v1/snapshot", v.token); code != http.StatusServiceUnavailable || rep.Error != hub.ErrAwaitingOwner.Error() {
		t.Fatalf("AC1: the volume's ledger is served as the ledger in use: %d %q", code, rep.Error)
	}
	if code := e.postInit(v.token); code != http.StatusConflict {
		t.Fatalf("AC1: init beside the volume's unseeded work = %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.data, "authority", "state.json")); err != nil {
		t.Fatalf("AC1: the start moved the volume's ledger: %v", err)
	}
}

func TestAC3AC5ReplaceUnseededArchivesTheVolumesLedgerAndSeedsPostgresAndTheBucket(t *testing.T) {
	v := unseededVolumeBesideADatabase(t)
	e := v.e
	local, backup := localLedger(t)
	evidence := []byte("seeded evidence")
	sum, err := local.PutBlob(evidence)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.client(v.token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceUnseeded: true, Backup: backup})
	if err != nil {
		t.Fatalf("AC3: replace-unseeded over the volume's ledger: %v\n%s", err, e.logs.String())
	}
	archive := hub.ArchiveName(&factory.State{HubID: v.at.Hub, Sequence: v.at.Head.Seq})
	archived, err := factory.ReadSnapshot(filepath.Join(e.data, archive))
	if err != nil || hub.At(archived) != v.at {
		t.Fatalf("AC3: the volume's ledger was not archived intact under %s: %v", archive, err)
	}
	if it := archived.Items[v.story]; it == nil || it.Fields["title"] != "stray, revised" {
		t.Fatalf("AC3: the archive does not hold the stray story %s", v.story)
	}
	if _, err := os.Stat(filepath.Join(e.data, archive, "blobs", blobstore.Hex(v.kept))); err != nil {
		t.Fatalf("AC3: the story's blob was not archived with its ledger: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(e.data, "authority")); !os.IsNotExist(err) {
		t.Fatalf("AC3: the volume still holds a ledger at authority/: %v", err)
	}
	if e.srv.Ledger.ID() != out.Seeded.Hub {
		t.Fatalf("AC3: the Postgres store holds %q, want the seed's %s", e.srv.Ledger.ID(), out.Seeded.Hub)
	}
	var events uint64
	query(t, v.u, `SELECT seq FROM hub_heads WHERE factory = '`+out.Seeded.Hub+`'`, &events)
	if events != out.Hosted.Head.Seq {
		t.Fatalf("AC3: Postgres holds the seed at %d, want %d", events, out.Hosted.Head.Seq)
	}
	if got, ok := v.bucket.Object(blobstore.Key(sum)); !ok || string(got) != string(evidence) {
		t.Fatalf("AC3: the bucket holds %q at %s", got, blobstore.Key(sum))
	}
	var indexed string
	query(t, v.u, `SELECT factory FROM hub_blobs WHERE sha256 = '`+blobstore.Hex(sum)+`'`, &indexed)
	if indexed != out.Seeded.Hub {
		t.Fatalf("AC3: hub_blobs indexes the seed's blob under %q", indexed)
	}
	snap, err := e.client(v.token).Snapshot(t.Context())
	if err != nil || snap.Position != out.Hosted {
		t.Fatalf("AC3: the hub does not serve the seed: %+v %v", snap.Position, err)
	}
	checkArchivedStories(t, snap.State, v.at, v.story)
	var named factory.Seeded
	if err := json.Unmarshal([]byte(lastEvent(t, snap.State).Evidence), &named); err != nil || named.Archive != archive {
		t.Fatalf("AC3: hub.seeded records the archive as %q, want %s: %v", named.Archive, archive, err)
	}
	e.restart(withDatabase(v.u, withBucket(v.bucket)))
	if e.srv.Ledger == nil || e.srv.Ledger.ID() != out.Seeded.Hub || e.srv.AwaitingOwner() {
		t.Fatalf("AC3: a restart does not serve the seed from Postgres: %v\n%s", e.srv.Ledger, e.logs.String())
	}
	if data, err := e.client(v.token).Blob(t.Context(), sum); err != nil || string(data) != string(evidence) {
		t.Fatalf("AC3: the seed's blob after a restart: %q %v", data, err)
	}
}

func TestAC3ReplaceUnseededBesideADatabaseRefusesADeviceCredentialAndAnotherPersonAndKeepsTheVolume(t *testing.T) {
	v := unseededVolumeBesideADatabase(t)
	e := v.e
	if code, body := postReplaceUnseeded(t, e, v.device); code != http.StatusForbidden || !strings.Contains(body, "device") {
		t.Fatalf("AC3: the owner's device credential = %d %s", code, body)
	}
	if code, body := postReplaceUnseeded(t, e, v.other); code != http.StatusForbidden {
		t.Fatalf("AC3: another person's replace-unseeded = %d %s", code, body)
	}
	if code, body := postReplaceUnseeded(t, e, v.token); code != http.StatusConflict || body == "" {
		t.Fatalf("AC3: a replace-unseeded that is no seed = %d %s", code, body)
	}
	if _, err := os.Stat(filepath.Join(e.data, "authority", "state.json")); err != nil {
		t.Fatalf("AC3: a refused seed moved the volume's ledger: %v", err)
	}
	if e.srv.Ledger.ID() != "" || !e.srv.AwaitingOwner() {
		t.Fatalf("AC3: a refused seed wrote a factory to Postgres: %q", e.srv.Ledger.ID())
	}
}

func TestAC4AC5ASeededVolumeLedgerStaysInUseBesideADatabase(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := e.accessToken(bob)
	direct, _ := localLedger(t)
	seeded, err := e.client(token).SeedSignedIn(t.Context(), direct, "bob")
	if err != nil {
		t.Fatalf("direct seed: %v\n%s", err, e.logs.String())
	}
	u := pgtest.Schema(t)
	e.restart(importing(u, s3fake.New()))
	if e.srv.Ledger != nil || e.srv.Factory.Store != nil || e.srv.Factory.Dir != filepath.Join(e.data, "authority") {
		t.Fatalf("AC4: the seeded volume's ledger is not served: %+v", e.srv.Factory)
	}
	if logs := e.logs.String(); !strings.Contains(logs, "stays in use until it is imported") || strings.Contains(logs, "never seeded") {
		t.Fatalf("AC4: the start does not keep the seeded ledger on the volume:\n%s", logs)
	}
	rep, err := e.client(token).Info(t.Context())
	if err != nil || rep.Info.Ledger != hub.StoreVolume || rep.Info.State == hub.HubUnseeded {
		t.Fatalf("AC4: info of the seeded volume beside a database: %+v %v", rep.Info, err)
	}
	if snap, err := e.client(token).Snapshot(t.Context()); err != nil || snap.Position.Hub != seeded.Hub {
		t.Fatalf("AC4: the seeded ledger is not the ledger in use: %+v %v", snap.Position, err)
	}
}
