package frame

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func healthyFrame() Frame {
	return Frame{Factory: "press", Policy: "b3f45682aec0ffee", Mode: "observe", Hub: Hub{OK: true}, View: "all",
		Primary: &Primary{Holder: "driver", Host: "nuc", Epoch: 3, Version: "2.2.123", Commit: "abcdef1234", Until: "2026-12-19T13:00:00Z", Live: true},
		Hosts:   []factory.HostLoad{{Host: "nuc", Running: 2, MaxParallel: 4, Primary: true, Ready: true}, {Host: "laptop", Running: 0, MaxParallel: 1, Ready: true}},
		Flow:    &Flow{Open: 12, Limit: 20}}
}

func TestAC2TheHeaderIsFactoryPolicyHubPrimaryHostsAndOpenWork(t *testing.T) {
	f := healthyFrame()
	got := f.Header()
	want := []Field{
		{"factory", "press"},
		{"policy", "b3f45682aec0 observe"},
		{"hub", "ok"},
		{"primary", "nuc epoch 3 (driver, build 2.2.123 abcdef1, until 2026-12-19T13:00:00Z)"},
		{"hosts", "nuc 2/4 sessions (primary), laptop 0/1 sessions"},
		{"open work", "12 of 20 not started ([flow] open_limit), below the limit"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("AC2: header\n%q\nwant\n%q", got, want)
	}
	f.Driver = &Driver{Version: "2.2.107", Running: false}
	f.Reload = "binary, policy (declared)"
	f.Member = "satelle-2"
	if !slices.Equal(f.Header(), want) {
		t.Fatalf("AC2: a host-local fact entered the header: %q", f.Header())
	}
}

func TestAC1ACheckoutThatRunsNoServeHasNoWarning(t *testing.T) {
	f := healthyFrame()
	f.Driver = &Driver{Version: "2.2.107", Build: "release", Running: false, Latest: "2.2.123", Releases: 16, State: DriverUnknown,
		Why: "member satelle-2 has no checkout on this host"}
	if ws := Warnings(f, HostFacts{Host: "owner-laptop"}); len(ws) != 0 {
		t.Fatalf("AC1: a checkout that runs no serve is warned: %+v", ws)
	}
}

func TestAC3EachConditionThatBlocksThisHostIsAWarningWithItsAct(t *testing.T) {
	f := healthyFrame()
	for _, tc := range []struct {
		name   string
		driver *Driver
		facts  HostFacts
		level  string
		text   string
		act    string
	}{
		{"serve stopped on a joined host", &Driver{Version: "2.2.123", Running: false}, HostFacts{Host: "laptop", Joined: true},
			WarningRed, "this host (laptop) is joined but its satelle serve is stopped", "start it: satelle serve"},
		{"joined host with no serve record", nil, HostFacts{Host: "laptop", Joined: true},
			WarningRed, "this host (laptop) is joined but its satelle serve is stopped", "start it: satelle serve"},
		{"policy revision missing", nil, HostFacts{Host: "laptop", PolicyMissing: true},
			WarningRed, "this host lacks the applied policy b3f45682aec0", "fetch it: git pull in the control checkout"},
		{"build behind the primary's", &Driver{Version: "2.2.107", Running: true}, HostFacts{Host: "laptop", Joined: true, Build: "2.2.107", Behind: 16},
			WarningAmber, "this host runs 2.2.107, 16 releases behind the primary's 2.2.123", "satelle update, then restart satelle serve"},
		{"unproven upgrade", &Driver{Version: "2.2.210", Running: true, Upgrade: "build 0123456789ab is unproven: the hub did not answer 2 sweeps"}, HostFacts{Host: "nuc", Joined: true},
			WarningAmber, "this host's satelle serve runs an unproven upgrade: build 0123456789ab is unproven: the hub did not answer 2 sweeps",
			"nothing to roll back: sweeps that reach the hub prove it (satelle doctor shows the attempt)"},
		{"reload held", &Driver{Version: "2.2.123", Running: true, ReloadHold: "reload held since T: the build rejects the policy"}, HostFacts{Host: "laptop", Joined: true},
			WarningAmber, "this host's satelle serve keeps its current build: the new build rejects the applied policy", "repair the policy or install a build that accepts it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := f
			g.Driver = tc.driver
			ws := Warnings(g, tc.facts)
			if len(ws) != 1 || ws[0].Level != tc.level || ws[0].Text != tc.text || ws[0].Act != tc.act {
				t.Fatalf("AC3: warnings %+v, want one %s %q with act %q", ws, tc.level, tc.text, tc.act)
			}
			if !strings.Contains(ws[0].Line(), tc.text) || !strings.HasSuffix(ws[0].Line(), tc.act) {
				t.Fatalf("AC3: the line %q does not name the condition and its act", ws[0].Line())
			}
		})
	}
	if ws := Warnings(f, HostFacts{Host: "nuc", Joined: true}); len(ws) != 1 {
		t.Fatalf("AC3: a joined host with no running serve gives %+v", ws)
	}
	g := f
	g.Driver = &Driver{Version: "2.2.123", Running: true}
	if ws := Warnings(g, HostFacts{Host: "nuc", Joined: true}); len(ws) != 0 {
		t.Fatalf("AC3: a joined host running a current serve is warned: %+v", ws)
	}
}
