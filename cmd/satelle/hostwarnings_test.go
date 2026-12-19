package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/tui"
)

func warningsOf(t *testing.T, b *buildRepos, s *factory.State) []frame.Warning {
	t.Helper()
	driverCache.Lock()
	driverCache.key = ""
	driverCache.Unlock()
	fr, err := monitorFrame(s, b.project(), "")
	if err != nil {
		t.Fatal(err)
	}
	return fr.Warnings
}

func TestAC1AC3StatusWarnsOnlyOfTheConditionsThatBlockThisHostsWork(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b := newBuildRepos(t, "")
	host, _ := os.Hostname()
	now := time.Now()
	primary := &factory.DriverLease{Epoch: 2, Holder: "driver", Host: "elsewhere", Version: "2.0.3", Commit: "abcdef", Until: now.Add(time.Minute).UnixMilli()}

	b.runtimeOf(driver.Build{Version: "2.0.0", Commit: b.commits[2], Kind: "release"}, 1<<30)
	s := b.state()
	s.DriverLease = primary
	if ws := warningsOf(t, b, s); len(ws) != 0 {
		t.Fatalf("AC1: a checkout that runs no serve and never joined is warned: %+v", ws)
	}

	s.Drivers = map[string]*factory.DriverReport{host: {Host: host, Holder: "driver", MaxParallel: 2, At: now.Add(-time.Hour).UnixMilli()}}
	ws := warningsOf(t, b, s)
	if len(ws) != 2 || ws[0].Level != frame.WarningRed || !strings.Contains(ws[0].Text, "joined but its satelle serve is stopped") || ws[0].Act != "start it: satelle serve" {
		t.Fatalf("AC3: a joined host whose serve stopped: %+v", ws)
	}
	if ws[1].Level != frame.WarningAmber || !strings.Contains(ws[1].Text, "behind the primary's 2.0.3") {
		t.Fatalf("AC3: a joined host whose build is behind the primary's: %+v", ws)
	}

	b.runtimeOf(driver.Build{Version: "2.0.3", Commit: b.commits[2], Kind: "release"}, os.Getpid())
	if ws := warningsOf(t, b, s); len(ws) != 0 {
		t.Fatalf("AC3: a joined host running the primary's build is warned: %+v", ws)
	}

	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "release"}, os.Getpid())
	ws = warningsOf(t, b, s)
	if len(ws) != 1 || ws[0].Level != frame.WarningAmber || ws[0].Text != "this host runs 2.0.1, 2 releases behind the primary's 2.0.3" {
		t.Fatalf("AC3: a serve behind the primary's build: %+v", ws)
	}

	missing := b.state()
	missing.Policy.Revision = "0123456789abcdef0123456789abcdef01234567"
	ws = warningsOf(t, b, missing)
	if len(ws) != 1 || ws[0].Level != frame.WarningRed || ws[0].Text != "this host lacks the applied policy 0123456789ab" {
		t.Fatalf("AC3: the applied policy revision missing from the control checkout: %+v", ws)
	}

	fr, err := monitorFrame(missing, b.project(), "")
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(tui.Render(fr, tui.View{}, 160, 0), "\n"); !strings.Contains(text, "this host lacks the applied policy 0123456789ab; fetch it: git pull in the control checkout") {
		t.Fatalf("AC3: the TUI does not show the warning:\n%s", text)
	}
}
