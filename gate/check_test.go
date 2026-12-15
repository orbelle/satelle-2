package gate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestScopeOfPrecedingWriter(t *testing.T) {
	scope := kernel.Scope{Write: []string{"src/**/*.go", "ä/**"}, Deny: []string{"src/private/**"}}
	flow := kernel.Flow{Start: "build", Stations: map[string]kernel.Station{"build": {Worktree: true, Scope: scope, Next: "review"}, "review": {}}}
	r := factory.CheckResult{Gate: "boundary"}
	got := scopeOutput(&r, writerScope(flow, "review"), []byte("src/a.go\x00src/b/c.go\x00ä/one\x00src/private/a\nb.go\x00outside\x00"))
	if r.Result != "reject" || string(got) != "outside scope: \"src/private/a\\nb.go\"\noutside scope: \"outside\"\n" {
		t.Fatalf("%+v %s", r, got)
	}
}

func TestCheckExitProtocol(t *testing.T) {
	for _, tt := range []struct {
		exit                      int
		output, result, cause, id string
	}{
		{127, "", "wait", "launch", ""}, {126, "", "wait", "launch", ""}, {75, "", "wait", "busy", ""},
		{1, "SATELLE-WAIT quota 2027-03-10T01:00:00Z\n", "wait", "quota", ""},
		{1, "Test fails when busy or quota exceeded", "reject", "", "probe:exit-1"},
		{2, "SATELLE-FINDING invariant broken invariant\n", "reject", "", "invariant"},
	} {
		r := factory.CheckResult{Gate: "probe"}
		classifyExit(&r, tt.exit, tt.output)
		if r.Result != tt.result || r.Exit != tt.exit || r.Cause != tt.cause || tt.id != "" && (len(r.Findings) != 1 || r.Findings[0].ID != tt.id) || tt.cause == "quota" && r.Reset == "" {
			t.Errorf("%+v: %+v", tt, r)
		}
	}
}

func TestTimeoutAndQueue(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, home)
	}
	slot, err := acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Millisecond)
	defer cancel()
	c := check{timeout: 10 * time.Millisecond, definition: kernel.Gate{Builtin: "fields"}}
	var r factory.CheckResult
	c.execute(ctx, "", &factory.Item{}, &r)
	if r.Result != "wait" || r.Cause != "queue" || r.QueuedMS < 50 || r.MS != 0 {
		t.Fatalf("queue: %+v", r)
	}
	if err := slot.Close(); err != nil {
		t.Fatal(err)
	}
	c.command = "echo starting; sleep 10; echo too-late"
	c.timeout = 200 * time.Millisecond
	r = factory.CheckResult{Gate: "slow"}
	out := c.runCommand(t.Context(), home, &r)
	if r.Result != "reject" || r.Cause != "timeout" || strings.Contains(string(out), "too-late") {
		t.Fatalf("timeout: %+v %q", r, out)
	}
}

func TestGateDigestBindsCommandAndScope(t *testing.T) {
	c := check{name: "g", command: "a"}
	one := c.digest()
	c.command = "b"
	two := c.digest()
	c.scope.Deny = []string{"blocked"}
	if one == two || two == c.digest() {
		t.Fatal("changed check has old digest")
	}
}
