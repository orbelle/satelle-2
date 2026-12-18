package main

import (
	"bytes"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

type seedFixture struct {
	project, runtime, volume, secret, secretFile, ca, ownerToken string
	owner                                                        string
	f                                                            *factory.Factory
	ts                                                           *httptest.Server
	drop, lose                                                   atomic.Bool
}

func newSeedFixture(t *testing.T) *seedFixture {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	x := &seedFixture{project: filepath.Join(root, ".satelle")}
	x.runtime = filepath.Join(x.project, "runtime")
	if err := os.MkdirAll(x.project, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{".gitignore": projectIgnores, "satelle.toml": "name = \"app\"\nmode = \"observe\"\n"} {
		if err := os.WriteFile(filepath.Join(x.project, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	owner, err := localOwner()
	if err != nil {
		t.Fatal(err)
	}
	x.owner = owner.Name
	if x.f, err = factory.InitOwned(x.runtime, "app", owner); err != nil {
		t.Fatal(err)
	}
	if x.ownerToken, err = hub.AddToken(x.f, x.owner, x.owner); err != nil {
		t.Fatal(err)
	}
	x.volume, x.secret = t.TempDir(), strings.Repeat("d", 64)
	h, err := hub.EmptyVolume(x.volume, x.secret, hub.Server{})
	if err != nil {
		t.Fatal(err)
	}
	x.ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/command" && x.drop.Load() {
			panic(http.ErrAbortHandler)
		}
		if r.Method == "POST" && r.URL.Path == "/v1/command" && x.lose.Load() {
			h.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(x.ts.Close)
	x.ca = filepath.Join(t.TempDir(), "ca.pem")
	x.secretFile = filepath.Join(t.TempDir(), "seed.token")
	if err := os.WriteFile(x.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: x.ts.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.secretFile, []byte(x.secret), 0o600); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *seedFixture) seedAndJoin(t *testing.T) hub.Seeding {
	t.Helper()
	backup, err := seedBackup(x.f, x.project)
	if err != nil {
		t.Fatal(err)
	}
	client, err := hub.NewClientCA(x.ts.URL, x.secret, x.ca)
	if err != nil {
		t.Fatal(err)
	}
	out, err := client.SeedWith(t.Context(), x.f, x.owner, hub.SeedOptions{Backup: backup})
	if err != nil {
		t.Fatal(err)
	}
	if err := replica.JoinCA(t.Context(), x.runtime, x.ts.URL, x.ownerToken, x.ca); err != nil {
		t.Fatal(err)
	}
	return out
}

func (x *seedFixture) ownerClient(t *testing.T) *hub.Client {
	t.Helper()
	c, err := hub.NewClientCA(x.ts.URL, x.ownerToken, x.ca)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAC1SeedCheckReportsEveryPreconditionAndChangesNothing(t *testing.T) {
	x := newSeedFixture(t)
	before, err := os.ReadFile(filepath.Join(x.runtime, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = runSeedCheck(t.Context(), &out, x.ts.URL, x.ca, x.secretFile, x.runtime, false)
	if err == nil {
		t.Fatalf("AC1: the check passed with unmet preconditions:\n%s", out.String())
	}
	for _, name := range []string{"hub protocol and commands", "hub storage", "hub ledger", "serve stopped and drained",
		"no live lease", "no candidate between merge and land", "no queued gate run", "outbox empty",
		"chain and store integrity", "owner principal", "driver principal", "agent principals",
		"applied revision on origin", "seed size", "backup path ignored", "host paths in substrate"} {
		if !strings.Contains(out.String(), name+":") {
			t.Errorf("AC1: %q not reported:\n%s", name, out.String())
		}
	}
	for _, want := range []string{"NOT MET  hub protocol and commands", "missing device-login, lease-credentials", "NOT MET  hub storage: ledger on volume, blobs on volume",
		"met      hub ledger: awaits its owner", "NOT MET  driver principal", "repair: satelle principal add driver"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC1: missing %q:\n%s", want, out.String())
		}
	}
	after, err := os.ReadFile(filepath.Join(x.runtime, "state.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("AC1: the check changed the local ledger: %v", err)
	}
	for _, path := range []string{filepath.Join(x.runtime, "RETIRED"), filepath.Join(x.project, backupDir), filepath.Join(x.project, "hub.local.toml")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("AC1: the check wrote %s", path)
		}
	}
	if err := hub.Empty(x.volume); err != nil {
		t.Errorf("AC1: the check changed the hub: %v", err)
	}
}

func TestAC1SeedCheckLocalQuietPreconditions(t *testing.T) {
	runtime := t.TempDir()
	now := int64(1_000_000)
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_1": {ID: "sto_1", Station: "code", Lease: &factory.Lease{Owner: "claude", Epoch: 2, Until: now + 1000}},
		"cnd_1": {ID: "cnd_1", Station: "verify", Train: &factory.Train{Revision: "abc"}},
		"sto_2": {ID: "sto_2", Station: "review", Git: &factory.StoryGit{Presented: &factory.Presentation{Station: "review"}}},
		"sto_3": {ID: "sto_3", Station: "code", Run: &factory.Run{State: factory.RunLive}},
		"sto_4": {ID: "sto_4", Station: "done", Done: true, Lease: &factory.Lease{Until: now - 1}},
	}}
	claim, err := driver.ClaimServe(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Release()
	if err := os.WriteFile(filepath.Join(runtime, "outbox.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &seedCheck{runtime: runtime, state: s, now: now}
	got := map[string]precondition{}
	for _, p := range c.quiet() {
		got[p.Name] = p
	}
	for name, want := range map[string]string{"serve stopped and drained": "serve.lock", "no live lease": "sto_1 (epoch 2, claude)",
		"no candidate between merge and land": "cnd_1", "no queued gate run": "sto_2", "outbox empty": "unsent"} {
		p := got[name]
		if p.Met || !strings.Contains(p.Detail, want) || p.Repair == "" {
			t.Errorf("AC1: %s = %+v, want not met naming %q", name, p, want)
		}
	}
	claim.Release()
	if p := c.quiet()[0]; p.Met || !strings.Contains(p.Detail, "sto_3") {
		t.Errorf("AC1: a recorded running session: %+v", p)
	}
	if n := printPreconditions(&bytes.Buffer{}, []precondition{{Name: "a", Met: true}, {Name: "b", Advisory: true}}); n != 0 {
		t.Errorf("AC1: an advisory counted as unmet: %d", n)
	}
	if n := printPreconditions(&bytes.Buffer{}, []precondition{{Name: "a"}, {Name: "b", Met: true}}); n != 1 {
		t.Errorf("AC1: unmet count %d", n)
	}
}

func TestAC1SeedCheckAgentAndDriverPrincipals(t *testing.T) {
	s := &factory.State{Authority: kernel.Authority{"bob": {Person: true, Roles: []string{"owner"}}, "driver": {Roles: []string{"driver"}}}}
	c := &seedCheck{state: s}
	if p := c.driverPrincipal(); !p.Met || !strings.Contains(p.Detail, "driver") {
		t.Errorf("AC1: driver principal %+v", p)
	}
	if p := c.agentPrincipals(); p.Met {
		t.Errorf("AC1: agent principals met with no applied policy: %+v", p)
	}
}

func TestAC4SeedPrintsTheBackupHead(t *testing.T) {
	x := newSeedFixture(t)
	out := x.seedAndJoin(t)
	backup := filepath.Join(x.project, backupDir)
	s, err := factory.ReadSnapshot(backup)
	if err != nil || hub.At(s) != out.Seeded || out.Backup != out.Seeded {
		t.Fatalf("AC4: backup %+v, seeded %+v: %v", out.Backup, out.Seeded, err)
	}
	var printed bytes.Buffer
	printBackup(&printed, backup, out)
	want := "backup " + backup + " at "
	if !strings.Contains(printed.String(), want) || !strings.Contains(printed.String(), out.Seeded.Head.Hash) {
		t.Fatalf("AC4: printed %q", printed.String())
	}
}

func TestAC4SeedRefusesAnUnignoredBackupPath(t *testing.T) {
	x := newSeedFixture(t)
	if err := os.WriteFile(filepath.Join(x.project, ".gitignore"), []byte("/runtime/\n*.local.toml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := seedBackup(x.f, x.project); err == nil || !strings.Contains(err.Error(), "/"+backupDir+"/") {
		t.Fatalf("AC4: %v", err)
	}
}

func TestAC5UnseedRestoreRetiresAtTheHubThenRestoresTheLocalWriter(t *testing.T) {
	x := newSeedFixture(t)
	out := x.seedAndJoin(t)
	x.drop.Store(true)
	var log bytes.Buffer
	if err := unseedRestore(t.Context(), &log, globals{dir: x.runtime}); err == nil {
		t.Fatal("AC5: the restore went on without the hub's answer")
	}
	if _, err := os.Lstat(filepath.Join(x.project, "hub.local.toml")); err != nil {
		t.Fatalf("AC5: no answer, yet hub.local.toml changed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(x.runtime, "replica")); err != nil {
		t.Fatalf("AC5: no answer, yet the runtime changed: %v", err)
	}
	x.drop.Store(false)
	if err := unseedRestore(t.Context(), &log, globals{dir: x.runtime}); err != nil {
		t.Fatalf("AC5: restore: %v\n%s", err, log.String())
	}
	snap, err := x.ownerClient(t).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	if r, ok := factory.HostedRetired(snap.State); !ok || r.Host != host || r.Seq != out.Seeded.Head.Seq {
		t.Fatalf("AC5: the hub did not record hub.retired: %+v %v", r, ok)
	}
	if _, err := os.Lstat(filepath.Join(x.project, "hub.local.toml")); !os.IsNotExist(err) {
		t.Errorf("AC5: hub.local.toml was not removed: %v", err)
	}
	f, err := factory.Open(x.runtime)
	if err != nil {
		t.Fatalf("AC5: the restored writer: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil || hub.At(s) != out.Seeded {
		t.Fatalf("AC5: restored at %+v, want %+v: %v", hub.At(s), out.Seeded, err)
	}
	if target, _ := f.RetiredTo(); target != "" {
		t.Errorf("AC5: the restored writer is retired to %q", target)
	}
	if _, err := os.Lstat(filepath.Join(x.runtime, "replica")); !os.IsNotExist(err) {
		t.Errorf("AC5: the restored runtime is still a replica")
	}
	if err := f.AddPrincipal(x.owner, "worker", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Errorf("AC5: the restored writer refuses writes: %v", err)
	}
	if _, err := x.ownerClient(t).Command(t.Context(), hub.Command{Op: "principal.add", Item: "w2", Grant: &kernel.Principal{Roles: []string{"worker"}}}); err == nil {
		t.Error("AC5: the hub still accepts writes beside the restored writer")
	}
}

func TestAC5UnseedRestoreRefusedAfterALaterEventChangesNothing(t *testing.T) {
	x := newSeedFixture(t)
	x.seedAndJoin(t)
	if _, err := x.ownerClient(t).Command(t.Context(), hub.Command{Op: "principal.add", Item: "worker", Grant: &kernel.Principal{Roles: []string{"worker"}}}); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err := unseedRestore(t.Context(), &log, globals{dir: x.runtime})
	if err == nil || !strings.Contains(err.Error(), "principal.add worker") || !strings.Contains(err.Error(), "nothing local changed") {
		t.Fatalf("AC5: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(x.project, "hub.local.toml")); err != nil {
		t.Errorf("AC5: hub.local.toml changed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(x.runtime, "replica")); err != nil {
		t.Errorf("AC5: the runtime changed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(x.project, restoreDir)); !os.IsNotExist(err) {
		t.Errorf("AC5: a restore was started")
	}
}

func (x *seedFixture) runtimeUnchanged(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(x.project, "hub.local.toml")); err != nil {
		t.Errorf("AC5: hub.local.toml changed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(x.runtime, "replica")); err != nil {
		t.Errorf("AC5: the runtime changed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(x.project, restoreDir)); !os.IsNotExist(err) {
		t.Errorf("AC5: a restore was started")
	}
}

func TestAC5UnseedRestoreRetriesAfterTheHubsAnswerWasLost(t *testing.T) {
	x := newSeedFixture(t)
	out := x.seedAndJoin(t)
	x.lose.Store(true)
	var log bytes.Buffer
	if err := unseedRestore(t.Context(), &log, globals{dir: x.runtime}); err == nil {
		t.Fatal("AC5: the restore went on without the hub's answer")
	}
	x.runtimeUnchanged(t)
	snap, err := x.ownerClient(t).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	if r, ok := factory.HostedRetired(snap.State); !ok || r.Host != host {
		t.Fatalf("AC5: the lost answer's retire was not recorded at the hub: %+v %v", r, ok)
	}
	x.lose.Store(false)
	if err := unseedRestore(t.Context(), &log, globals{dir: x.runtime}); err != nil {
		t.Fatalf("AC5: the retry after a lost answer: %v\n%s", err, log.String())
	}
	f, err := factory.Open(x.runtime)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := f.Snapshot(); err != nil || hub.At(s) != out.Seeded {
		t.Fatalf("AC5: restored at %+v, want %+v: %v", hub.At(s), out.Seeded, err)
	}
}

func TestAC5UnseedRestoreRefusedWhenTheHubRetiredToAnotherHost(t *testing.T) {
	x := newSeedFixture(t)
	out := x.seedAndJoin(t)
	if _, err := x.ownerClient(t).Retire(t.Context(), out.Seeded, "another-host"); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err := unseedRestore(t.Context(), &log, globals{dir: x.runtime})
	if err == nil || !strings.Contains(err.Error(), "another-host") || !strings.Contains(err.Error(), "nothing local changed") {
		t.Fatalf("AC5: a restore on a host the hub did not retire to: %v", err)
	}
	x.runtimeUnchanged(t)
}

func TestAC1SeedCheckHubPreconditionsNameTheirRepair(t *testing.T) {
	all := append(slices.Clone(hub.DriverCommands), hub.Commands...)
	features := []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials}
	c := &seedCheck{protocol: hub.Protocol + 1, info: &hub.HubInfo{Commands: all, Features: features, State: hub.HubBlank}}
	got := map[string]precondition{}
	for _, p := range c.hubPreconditions() {
		got[p.Name] = p
	}
	if p := got["hub protocol and commands"]; p.Met || p.Repair == "" || !strings.Contains(p.Repair, "protocol") {
		t.Errorf("AC1: a protocol mismatch: %+v", p)
	}
	if p := got["hub ledger"]; p.Met || !strings.Contains(p.Repair, hub.FeatureReplaceBlank) {
		t.Errorf("AC1: a blank hub that cannot take a seed over it: %+v", p)
	}
	c.protocol, c.info.Features = hub.Protocol, append(features, hub.FeatureReplaceBlank)
	got = map[string]precondition{}
	for _, p := range c.hubPreconditions() {
		got[p.Name] = p
	}
	if p := got["hub protocol and commands"]; !p.Met {
		t.Errorf("AC1: a matching hub: %+v", p)
	}
	if p := got["hub ledger"]; !p.Met || !strings.Contains(p.Detail, "--replace-blank") {
		t.Errorf("AC1: a blank hub that takes a seed over it: %+v", p)
	}
}

func TestAC2SeedCheckMeetsUnseededWorkWithReplaceUnseededAndListsTheStoriesArchived(t *testing.T) {
	all := append(slices.Clone(hub.DriverCommands), hub.Commands...)
	features := []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials, hub.FeatureReplaceBlank, hub.FeatureReplaceUnseeded}
	work := &factory.Unseeded{Events: 4, Stories: []factory.UnseededStory{{ID: "sto_dda00121", Title: "stray"}}}
	in := &hub.HubInfo{Commands: all, Features: features, State: hub.HubUnseeded, Detail: work.Summary(), Unseeded: work}
	ledger := func(c *seedCheck) precondition {
		for _, p := range c.hubPreconditions() {
			if p.Name == "hub ledger" {
				return p
			}
		}
		t.Fatal("no hub ledger precondition")
		return precondition{}
	}
	c := &seedCheck{protocol: hub.Protocol, info: in}
	if p := ledger(c); p.Met || !strings.Contains(p.Repair, "--replace-unseeded") || !strings.Contains(p.Repair, `sto_dda00121 "stray"`) {
		t.Errorf("AC2: unseeded work without --replace-unseeded: %+v", p)
	}
	c.replaceUnseeded = true
	if p := ledger(c); !p.Met || !strings.Contains(p.Detail, `sto_dda00121 "stray"`) || !strings.Contains(p.Detail, "4 events") {
		t.Errorf("AC2: unseeded work with --replace-unseeded: %+v", p)
	}
	in.Features = features[:3]
	if p := ledger(c); p.Met || !strings.Contains(p.Repair, hub.FeatureReplaceUnseeded) {
		t.Errorf("AC2: a build without %s: %+v", hub.FeatureReplaceUnseeded, p)
	}
	c.info = &hub.HubInfo{Commands: all, Features: features, State: hub.HubWork, Detail: "event 6 is driver.claim"}
	if p := ledger(c); p.Met {
		t.Errorf("AC3: a hub holding a driver's event with --replace-unseeded: %+v", p)
	}
}

func TestAC1SeedCheckOwnerPrincipalNeedsTheHubsAnswerAndAPersonsSignIn(t *testing.T) {
	s := &factory.State{Authority: kernel.Authority{"bob": {Person: true, Roles: []string{"owner"}}}}
	c := &seedCheck{state: s, owner: "bob", signedIn: true, reached: errors.New("connection refused")}
	if p := c.ownerPrincipal(); p.Met || !strings.Contains(p.Detail, "connection refused") || p.Repair == "" {
		t.Errorf("AC1: signed in, the hub unreached: %+v", p)
	}
	c.reached, c.info = nil, &hub.HubInfo{Owner: "bob", Credential: hub.KindDevice}
	if p := c.ownerPrincipal(); p.Met || !strings.Contains(p.Detail, "device") {
		t.Errorf("AC1: a device credential: %+v", p)
	}
	c.info.Credential = hub.KindPerson
	if p := c.ownerPrincipal(); !p.Met {
		t.Errorf("AC1: the owner's own sign-in: %+v", p)
	}
}

func TestAC2ReplaceBlankWithADeviceCredentialTheHubDoesNotVouchForRefusedBeforeTheLocalWriterRetires(t *testing.T) {
	x := newSeedFixture(t)
	if err := hub.SaveCredential(hub.Credential{Resource: hub.ResourceOf(x.ts.URL), Principal: x.owner, Kind: hub.KindDevice, Host: "nuc", AccessToken: x.ownerToken, Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	err := seedSignedIn(t.Context(), x.ts.URL, x.ca, x.runtime, hub.SeedOptions{ReplaceBlank: true})
	if err == nil {
		t.Fatal("AC2: replace-blank with a device credential the hub does not vouch for was accepted")
	}
	if target, err := x.f.RetiredTo(); err != nil || target != "" {
		t.Fatalf("AC2: the refused seed retired the local writer to %q: %v", target, err)
	}
	if _, err := os.Lstat(filepath.Join(x.project, backupDir)); !os.IsNotExist(err) {
		t.Errorf("AC2: the refused seed took a backup")
	}
}

func TestAC1SeedCheckOwnerPrincipalMetByTheOwnersFreshDeviceGrant(t *testing.T) {
	s := &factory.State{Authority: kernel.Authority{"bob": {Person: true, Roles: []string{"owner"}}}}
	approved := time.Date(2026, 12, 18, 7, 30, 0, 0, time.UTC)
	grant := &hub.SeedGrant{ID: "grt_0123456789abcdef", Kind: hub.KindDevice, Principal: "bob", Host: "home-box", Approver: "bob",
		SignedIn: approved.Add(-time.Minute), Approved: approved}
	c := &seedCheck{state: s, owner: "bob", signedIn: true, info: &hub.HubInfo{Owner: "bob", Credential: hub.KindDevice, Grant: grant}}
	p := c.ownerPrincipal()
	if !p.Met || !strings.Contains(p.Detail, "device grant grt_0123456789abcdef") || !strings.Contains(p.Detail, "home-box") || !strings.Contains(p.Detail, "2026-12-18T07:30:00Z") {
		t.Fatalf("AC1: the owner's fresh device grant: %+v", p)
	}
	var out strings.Builder
	if failed := printPreconditions(&out, []precondition{p}); failed != 0 || !strings.HasPrefix(out.String(), "met      owner principal: ") {
		t.Fatalf("AC1: printed %q", out.String())
	}
	c.info.Owner = ""
	if p := c.ownerPrincipal(); !p.Met || !strings.Contains(p.Detail, "approved at 2026-12-18T07:30:00Z") {
		t.Fatalf("AC1: the owner's fresh device grant on a hub naming no owner: %+v", p)
	}
}

func TestAC2SeedCheckOwnerPrincipalRefusesADeviceGrantTheHubRefusesNamingTheRepair(t *testing.T) {
	s := &factory.State{Authority: kernel.Authority{"bob": {Person: true, Roles: []string{"owner"}}}}
	for name, refused := range map[string]string{
		"older":         "device grant grt_0123456789abcdef was approved at 2026-12-18T05:00:00Z, older than the 1h window",
		"another":       "device grant grt_0123456789abcdef acts as bob but was approved by carol, not by bob's own account",
		"agent":         "device grant grt_0123456789abcdef acts as driver but was approved by bob, not by driver's own account",
		"no approval":   "device grant grt_0123456789abcdef records no approval by a fresh sign-in",
		"late approval": "device grant grt_0123456789abcdef was approved 2h0m0s after its approver signed in, beyond the 1h window",
	} {
		grant := &hub.SeedGrant{ID: "grt_0123456789abcdef", Kind: hub.KindDevice, Principal: "bob", Refused: refused}
		c := &seedCheck{state: s, owner: "bob", signedIn: true, info: &hub.HubInfo{Owner: "bob", Credential: hub.KindDevice, Grant: grant}}
		p := c.ownerPrincipal()
		if p.Met || !strings.Contains(p.Detail, refused) || !strings.Contains(p.Repair, "satelle login URL as bob") || !strings.Contains(p.Repair, "--device") || !strings.Contains(p.Repair, "1h") {
			t.Errorf("AC2: %s: %+v", name, p)
		}
	}
}

func TestAC4SeedCheckMeetsNoCandidateBetweenMergeAndLandWhenTheOnlyCandidateWasAbandoned(t *testing.T) {
	rev := strings.Repeat("a", 40)
	ref := factory.TrainBranch("candidate", "cnd_89ff488c", rev)
	s := &factory.State{Items: map[string]*factory.Item{
		"cnd_89ff488c": {ID: "cnd_89ff488c", Kind: "candidate", Station: "smoke", Cancelled: true, Train: &factory.Train{
			Stories: []string{"sto_24d8fbfd"}, Revision: rev, Base: strings.Repeat("b", 40), Branch: ref,
			Refs: map[string]string{ref: rev}, Abandoned: "its smoke check migrates the live ledger"}},
		"sto_24d8fbfd": {ID: "sto_24d8fbfd", Kind: "story", Station: "approved", Cancelled: true},
	}}
	c := &seedCheck{runtime: t.TempDir(), state: s, now: 1}
	for _, p := range c.quiet() {
		if p.Name == "no candidate between merge and land" && (!p.Met || strings.Contains(p.Detail, "cnd_89ff488c")) {
			t.Fatalf("AC4: an abandoned candidate is reported between merge and land: %+v", p)
		}
	}
	s.Items["cnd_89ff488c"].Cancelled = false
	for _, p := range c.quiet() {
		if p.Name == "no candidate between merge and land" && p.Met {
			t.Fatalf("AC4: the same candidate held is not reported: %+v", p)
		}
	}
}

func TestAC2SeedCheckMeetsPostgresAndTigrisStorageAndNamesTheVolumesUnseededWorkAndTheReplaceUnseededRepair(t *testing.T) {
	all := append(slices.Clone(hub.DriverCommands), hub.Commands...)
	features := []string{hub.FeatureDeviceLogin, hub.FeatureLeaseCredentials, hub.FeatureRetire, hub.FeatureReplaceBlank, hub.FeatureReplaceUnseeded}
	work := &factory.Unseeded{Events: 4, Stories: []factory.UnseededStory{{ID: "sto_dda00121", Title: "raised through MCP"}}}
	c := &seedCheck{protocol: hub.Protocol, info: &hub.HubInfo{Commands: all, Features: features, Ledger: hub.StorePostgres, Blobs: hub.StoreTigris,
		State: hub.HubUnseeded, Detail: work.Summary(), Unseeded: work, Owner: "bob"}}
	var out bytes.Buffer
	printPreconditions(&out, c.hubPreconditions())
	for _, want := range []string{
		"met      hub storage: ledger on postgres, blobs on tigris",
		"NOT MET  hub ledger: unseeded work: 4 events and 1 stories (sto_dda00121)",
		`repair: seed with satelle hub seed URL --replace-unseeded, which archives the hub's ledger and the stories it holds: sto_dda00121 "raised through MCP"`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC2: missing %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "NOT MET  hub storage") {
		t.Errorf("AC2: hub storage not met against Postgres and Tigris:\n%s", out.String())
	}
}
