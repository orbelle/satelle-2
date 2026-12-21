package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

type scopedBearers struct {
	bearers
	scopes map[string]Scope
}

func (b scopedBearers) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	p, err := b.bearers.Authenticate(bearer)
	if sc, ok := b.scopes[bearer]; ok {
		return p, KindLease, &sc, err
	}
	return p, "", nil, err
}

type driverHub struct {
	t    *testing.T
	f    *factory.Factory
	srv  *httptest.Server
	now  atomic.Int64
	id   string
	auth scopedBearers
}

func newDriverHub(t *testing.T) *driverHub {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for name, roles := range map[string][]string{
		"driver": {factory.DriverRole}, "driver2": {factory.DriverRole}, "agent": {"developer"},
		"lazy": {"worker"}, "both": {factory.DriverRole, "developer"},
	} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "driven"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	x := &driverHub{t: t, f: f, id: r.ID}
	x.now.Store(time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC).UnixMilli())
	f.Clock = func() time.Time { return time.UnixMilli(x.now.Load()) }
	x.auth = scopedBearers{bearers{"d": "driver", "d2": "driver2", "a": "agent", "b": "bob", "both": "both", "lease": "both"}, map[string]Scope{}}
	x.srv = httptest.NewServer(Server{Factory: f, Auth: x.auth})
	t.Cleanup(x.srv.Close)
	return x
}

func (x *driverHub) send(bearer string, c Command) (int, Reply, error) {
	x.t.Helper()
	cl, err := NewClient(x.srv.URL, bearer)
	if err != nil {
		x.t.Fatal(err)
	}
	if c.Origin.Host == "" {
		c.Origin.Host = "nuc"
	}
	rep, err := cl.Command(context.Background(), c)
	if err == nil {
		return 200, rep, nil
	}
	var re pool.RemoteError
	if errors.As(err, &re) {
		return re.StatusCode, rep, err
	}
	return -1, rep, err
}

func (x *driverHub) item() *factory.Item {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s.Items[x.id]
}

func driverCommands() []Command {
	var out []Command
	for _, op := range DriverOps {
		out = append(out, Command{Op: op})
	}
	return append(out, Command{Op: OpDispatchedLaunch, Dispatched: true}, Command{Op: OpDispatchedRunState, Dispatched: true})
}

func TestAC2EveryDriverCommandIsAppliedByAFactoryMethod(t *testing.T) {
	x := newDriverHub(t)
	for _, c := range driverCommands() {
		if !c.DriverCommand() {
			t.Fatalf("%s is not a driver command", c.Op)
		}
		c.Item, c.Act = x.id, &Act{Station: "code", Cause: "probe"}
		_, err := c.Apply(*x.f, "driver")
		if err != nil && strings.Contains(err.Error(), "not allowed at the hub") {
			t.Fatalf("%s is not applied at the hub: %v", c.Op, err)
		}
		c.Act = nil
		if _, err := c.Apply(*x.f, "driver"); err == nil || !strings.Contains(err.Error(), "missing act") {
			t.Fatalf("%s without its act: %v", c.Op, err)
		}
	}
	if _, err := (Command{Op: "driver.anything", Act: &Act{}}).Apply(*x.f, "driver"); err == nil || !strings.Contains(err.Error(), "not allowed at the hub") {
		t.Fatalf("an unknown driver op was applied: %v", err)
	}
}

func TestAC6DriverCommandsNeedRoleDriverTheCurrentEpochAndNoLeaseCredential(t *testing.T) {
	x := newDriverHub(t)
	for _, c := range driverCommands() {
		c.Item, c.Act = x.id, &Act{Station: "code", Cause: "x"}
		if ImprovementOp(c.Op) {
			c.DriverEpoch = 1 // it names one, or it is refused before its role is read
		}
		if code, _, err := x.send("a", c); code != 403 || !strings.Contains(err.Error(), "driver") {
			t.Fatalf("%s by an agent without role driver: %d %v", c.Op, code, err)
		}
		if c.Op == OpApplyOverdue || c.Op == OpApplyDrop || c.Op == OpApplyPending || c.Op == OpApplyStalled || c.Op == OpApplyTip || c.Op == OpDriverUpdated || c.Op == OpCheckRun || c.Op == OpFactoryStopped || c.Op == OpFactorySpell {
			continue
		}
		c.Epoch = 7
		if ImprovementOp(c.Op) {
			// K2: not fenced on the item's epoch, so it names the driver's.
			c.DriverEpoch = 0
			if code, _, err := x.send("d", c); code != 409 || !strings.Contains(err.Error(), "names no driver epoch") {
				t.Fatalf("%s naming no driver epoch: %d %v", c.Op, code, err)
			}
			continue
		}
		code, _, err := x.send("d", c)
		if code != 409 || !strings.Contains(err.Error(), factory.ErrFenced.Error()) {
			t.Fatalf("%s at an epoch that is not the item's: %d %v", c.Op, code, err)
		}
	}
	if code, _, err := x.send("d", Command{Op: OpDriverWait, Item: x.id, Act: &Act{Station: "code", Cause: "no agent yet"}}); code != 200 {
		t.Fatalf("driver.wait at the current epoch: %d %v", code, err)
	}
	if w := x.item().CheckWait; w == nil || w.Cause != "no agent yet" {
		t.Fatalf("driver.wait not applied: %+v", w)
	}
	if code, _, err := x.send("d", Command{Op: factory.OpClaim, Item: x.id, For: "both", Selection: `{"agent":"both"}`}); code != 200 {
		t.Fatalf("claim for both: %d %v", code, err)
	}
	epoch := x.item().Epoch
	x.auth.scopes["lease"] = Scope{Item: x.id, Epoch: epoch}
	for _, c := range driverCommands() {
		c.Item, c.Epoch, c.Act = x.id, epoch, &Act{Station: "code", Cause: "x"}
		if code, _, err := x.send("lease", c); code != 403 || !strings.Contains(err.Error(), ErrScoped.Error()) {
			t.Fatalf("%s with a lease credential: %d %v", c.Op, code, err)
		}
	}
}

func TestAC8HubRefusesACommandNamingABlobItDoesNotHold(t *testing.T) {
	x := newDriverHub(t)
	output := []byte("launch failed: no such file")
	sum := factory.BlobDigest(output)
	hold := Command{Op: OpLaunchHold, Item: x.id, Act: &Act{Station: "code", Cause: "launch failed", Detail: map[string]any{"output": sum}}}
	if got := hold.Blobs(); len(got) != 1 || got[0] != sum {
		t.Fatalf("named blobs: %v", got)
	}
	code, _, err := x.send("d", hold)
	if code != 409 || !strings.Contains(err.Error(), "does not hold") || !strings.Contains(err.Error(), sum) {
		t.Fatalf("a command naming an unheld blob: %d %v", code, err)
	}
	if x.item().Hold != nil {
		t.Fatal("the refused command was applied")
	}
	cl, _ := NewClient(x.srv.URL, "d")
	if _, err := cl.PutBlob(context.Background(), output); err != nil {
		t.Fatal(err)
	}
	if code, _, err := x.send("d", hold); code != 200 {
		t.Fatalf("after the upload: %d %v", code, err)
	}
	if h := x.item().Hold; h == nil || !strings.Contains(h.Evidence, sum) {
		t.Fatalf("launch hold: %+v", h)
	}
}

func TestAC9OlderHubRefusalNamesItsProtocolAndAsksForAnUpgrade(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c struct {
			Op string `json:"op"`
		}
		_ = json.NewDecoder(r.Body).Decode(&c)
		status, message := 409, `operation "`+c.Op+`" not allowed at the hub`
		if c.Op == factory.OpClaim {
			status, message = 400, `json: unknown field "selection"`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"protocol": Protocol, "error": message})
	}))
	t.Cleanup(old.Close)
	cl, err := NewClient(old.URL, "d")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range append(driverCommands(), Command{Op: factory.OpClaim, Selection: `{"agent":"agent"}`}) {
		_, err := cl.Command(context.Background(), c)
		var up UpgradeError
		if !errors.Is(err, ErrHubUpgrade) || !errors.As(err, &up) || up.Protocol != Protocol ||
			!strings.Contains(err.Error(), fmt.Sprintf("protocol %d", Protocol)) || !strings.Contains(err.Error(), "the hub must be upgraded") {
			t.Fatalf("%s at an older hub: %v", c.Op, err)
		}
	}
	if _, err := cl.Command(context.Background(), Command{Op: "story.done"}); errors.Is(err, ErrHubUpgrade) {
		t.Fatalf("a command the older hub serves is not an upgrade: %v", err)
	}
}

func TestAC9CurrentHubAdvertisesItsCommandSet(t *testing.T) {
	x := newDriverHub(t)
	code, rep, err := x.send("d", Command{Op: OpDriverWait, Item: x.id, Epoch: 3, Act: &Act{Station: "code"}})
	if code != 409 || rep.Commands != CommandSet || errors.Is(err, ErrHubUpgrade) {
		t.Fatalf("a current hub's refusal is its own: %d %d %v", code, rep.Commands, err)
	}
}

func TestAC4AC6AClaimCarryingASelectionOrAPrincipalItIsForNeedsRoleDriver(t *testing.T) {
	x := newDriverHub(t)
	from := head(t, x.f)
	for _, c := range []Command{
		{Op: factory.OpClaim, Item: x.id, Selection: `{"agent":"agent"}`},
		{Op: factory.OpClaim, Item: x.id, For: "agent"},
		{Op: factory.OpClaim, Item: x.id, For: "agent", Selection: `{"agent":"agent"}`},
	} {
		if code, _, err := x.send("a", c); code != 403 || !strings.Contains(err.Error(), factory.DriverRole) {
			t.Fatalf("claim by an agent without role driver (for %q, selection %q): %d %v", c.For, c.Selection, code, err)
		}
	}
	if got := head(t, x.f); got != from {
		t.Fatalf("a refused claim wrote %d events", got-from)
	}
	if code, _, err := x.send("a", Command{Op: factory.OpClaim, Item: x.id}); code != 200 {
		t.Fatalf("an agent's own claim: %d %v", code, err)
	}
}

type unavailableBlobs struct{ blobstore.Store }

func (unavailableBlobs) Has(context.Context, string) (bool, error) {
	return false, blobstore.ErrUnavailable
}

func TestAC8AnUnavailableBlobStoreIsAWaitNotARefusal(t *testing.T) {
	x := newDriverHub(t)
	sum := factory.BlobDigest([]byte("launch failed"))
	x.f.Blobs = unavailableBlobs{x.f.BlobStore()}
	hold := Command{Op: OpLaunchHold, Item: x.id, Act: &Act{Station: "code", Cause: "launch failed", Detail: map[string]any{"output": sum}}}
	if code, _, err := x.send("d", hold); code != 503 || !strings.Contains(err.Error(), ErrBlobStore.Error()) {
		t.Fatalf("a driver command while the blob store is unavailable: %d %v", code, err)
	}
	if x.item().Hold != nil {
		t.Fatal("the command was applied")
	}
}

func head(t *testing.T, f *factory.Factory) uint64 {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Sequence
}

func TestAC1AC4ACommandSetSixHubAsksForAnUpgradeForTheActionsOps(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c struct {
			Op string `json:"op"`
		}
		_ = json.NewDecoder(r.Body).Decode(&c)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		_ = json.NewEncoder(w).Encode(map[string]any{"protocol": Protocol, "commands": 6, "error": `operation "` + c.Op + `" not allowed at the hub`})
	}))
	t.Cleanup(old.Close)
	cl, err := NewClient(old.URL, "d")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ActionsOps {
		_, err := cl.Command(context.Background(), Command{Op: op, Args: json.RawMessage(`{}`)})
		var up UpgradeError
		if !errors.Is(err, ErrHubUpgrade) || !errors.As(err, &up) || up.Commands != 6 || up.Needs != CommandSet {
			t.Fatalf("AC1/AC4: %s at a command-set-6 hub: %v", op, err)
		}
	}
}

// An improvement record reads a finished story and holds no lease: it is not
// fenced on the item's epoch, but it is fenced on the driver's (K2).
func TestImprovementRecordsAreFencedOnTheDriverEpochNotTheItemEpoch(t *testing.T) {
	x := newDriverHub(t)
	code, rep, err := x.send("d", Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}})
	if code != 200 {
		t.Fatalf("driver claim: %d %v", code, err)
	}
	current := rep.Result.DriverLease.Epoch
	for _, op := range []string{OpImprovementFinding, OpImprovementWait, OpImprovementFailed} {
		c := Command{Op: op, Item: x.id, Epoch: x.item().Epoch + 7, DriverEpoch: current, Act: &Act{Cause: "x", Reason: "y"}}
		if code, _, err := x.send("d", c); err != nil && strings.Contains(err.Error(), factory.ErrFenced.Error()) {
			t.Fatalf("%s at another item epoch, the current driver epoch: fenced %d %v", op, code, err)
		}
		c.DriverEpoch = current + 1
		if code, _, err := x.send("d", c); code != 409 || !factory.DriverFenced(err) {
			t.Fatalf("%s at a driver epoch not held: %d %v", op, code, err)
		}
		c.DriverEpoch = 0
		if code, _, err := x.send("d", c); code != 409 || !strings.Contains(err.Error(), "names no driver epoch") {
			t.Fatalf("%s naming no driver epoch: %d %v", op, code, err)
		}
	}
}
