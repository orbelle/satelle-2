package integration

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

func drivenVolume(t *testing.T) (string, string) {
	t.Helper()
	data := testutil.TempDir(t)
	f, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "driven on the hosted hub"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	return data, r.ID
}

func TestAC1AC4TheHostedServerListsAndAcceptsEveryDriverCommand(t *testing.T) {
	t.Parallel()
	data, id := drivenVolume(t)
	d := startDevHubOn(t, data, "bob")
	d.serve(true)
	token, err := hub.AddToken(d.srv.Factory, "bob", "driver")
	if err != nil {
		t.Fatal(err)
	}

	anonymous, err := hub.AnonymousClient(d.ts.URL, d.ca)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := anonymous.Info(t.Context())
	if err != nil || rep.Info == nil {
		t.Fatalf("AC4: GET %s: %v", hub.InfoPath, err)
	}
	for _, op := range hub.DriverCommands {
		if !slices.Contains(rep.Info.Commands, op) {
			t.Errorf("AC1 AC4: the hosted server's GET %s does not list driver command %s", hub.InfoPath, op)
		}
	}

	driver, err := hub.NewClientCA(d.ts.URL, token, d.ca)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := driver.Command(t.Context(), hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "machine-a"}})
	if err != nil || claimed.Result.DriverLease == nil {
		t.Fatalf("AC4: driver.claim at the hosted server: %v", err)
	}
	epoch := claimed.Result.DriverLease.Epoch
	for _, op := range hub.DriverCommands {
		c := hub.Command{Op: op, Item: id, DriverEpoch: epoch, Act: &hub.Act{Station: "code", Cause: "probe " + op}}
		if hub.DriverLeaseOp(op) {
			c = hub.Command{Op: op, Epoch: epoch, Driver: &factory.DriverClaim{Host: "machine-a"}}
		}
		if op == factory.OpDriverClaim || op == factory.OpDriverRelease {
			continue
		}
		_, err := driver.Command(t.Context(), c)
		var re pool.RemoteError
		if err != nil && (!errors.As(err, &re) || re.StatusCode == 403 || strings.Contains(err.Error(), "not allowed at the hub") ||
			errors.Is(err, hub.ErrHubUpgrade) || factory.DriverFenced(err)) {
			t.Errorf("AC4: the hosted server refused driver command %s from the driver at its epoch: %v", op, err)
		}
	}
	if _, err := driver.Command(t.Context(), hub.Command{Op: factory.OpDriverRelease, Epoch: epoch, Driver: &factory.DriverClaim{Host: "machine-a"}}); err != nil {
		t.Errorf("AC4: driver.release at the hosted server: %v", err)
	}
}

func TestAC3SeedCheckFindsTheHubProtocolAndCommandsMetAgainstTheHostedServer(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	c.env = append(c.env, "XDG_CONFIG_HOME="+testutil.TempDir(t))
	repo := controlCheckout(t, c)
	d := startDevHubOn(t, testutil.TempDir(t), "bob")
	_, out, errOut := c.exec(repo, "", nil, "hub", "seed", d.ts.URL, "--check", "--ca", d.ca)
	met := false
	for line := range strings.Lines(out) {
		met = met || strings.HasPrefix(line, "met      hub protocol and commands: ") && !strings.Contains(line, "missing")
	}
	if !met {
		t.Fatalf("AC3: satelle hub seed --check against the hosted server:\n%s%s", out, errOut)
	}
}
