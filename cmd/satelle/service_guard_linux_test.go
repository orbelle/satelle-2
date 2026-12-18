//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/internal/release"
)

var memberRoot, _ = filepath.Abs(filepath.Join("..", ".."))

func satelleBesideGuard(t *testing.T, dir string) (bin, guard string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(dir, "satelle")
	writeScript(t, bin, "#!/bin/sh\nexit 0\n")
	src, err := os.ReadFile(filepath.Join(memberRoot, "scripts", "upgrade-guard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	guard = filepath.Join(dir, driver.GuardName)
	if err := os.WriteFile(guard, src, 0o644); err != nil {
		t.Fatal(err)
	}
	return bin, guard
}

func TestServiceInstallWritesTheUpgradeGuardAndWatchdog_AC1(t *testing.T) {
	h := newServiceHost(t)
	bin, guard := satelleBesideGuard(t, t.TempDir())
	out, err := install(t, "--bin", bin)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(h.unitPath("acme"))
	unit := string(b)
	attempt := driver.UpgradeFile(h.control)
	mustContain(t, "guarded unit", unit, "Type=notify\n", "NotifyAccess=main\n", "WatchdogSec=5min\n",
		"ExecStartPre=-/bin/sh "+guard+" start "+attempt+"\n", "ExecStopPost=-/bin/sh "+guard+" stopped "+attempt+"\n", "ExecStart="+bin+" serve\n")
	if strings.Contains(unit, "Type=simple") {
		t.Errorf("a guarded unit is Type=simple:\n%s", unit)
	}
	mustContain(t, "output", out, "upgrade guard: "+guard+" runs as ExecStartPre", "WatchdogSec=5min")
	if strings.Contains(out, "best effort") {
		t.Errorf("install with the guard says best effort:\n%s", out)
	}
	u, _ := readUnit(h.unitPath("acme"))
	if !u.guarded() || u.Watchdog != 5*time.Minute || strings.Join(u.GuardStart, " ") != "/bin/sh "+guard+" start "+attempt {
		t.Errorf("the guarded unit reads back as %+v", u)
	}

	h.calls(t)
	out, err = install(t, "--bin", bin, "--watchdog", "90s")
	if err != nil {
		t.Fatalf("install --watchdog: %v\n%s", err, out)
	}
	b, _ = os.ReadFile(h.unitPath("acme"))
	mustContain(t, "unit with --watchdog", string(b), "WatchdogSec=90s\n")
	mustContain(t, "output", out, acmeUnit+" restarted (changed)")
	if u, _ := readUnit(h.unitPath("acme")); u.Watchdog != 90*time.Second {
		t.Errorf("WatchdogSec reads back as %s", u.Watchdog)
	}

	if _, err := install(t, "--bin", bin, "--watchdog", "500ms"); err == nil || !strings.Contains(err.Error(), "below 1s") {
		t.Errorf("--watchdog 500ms: %v", err)
	}

	plain := fakeSatelle(t)
	out, err = install(t, "--bin", plain, "--watchdog", "10m")
	if err != nil {
		t.Fatalf("install without the guard: %v\n%s", err, out)
	}
	b, _ = os.ReadFile(h.unitPath("acme"))
	unit = string(b)
	mustContain(t, "unguarded unit", unit, "Type=simple\n", "ExecStart="+plain+" serve\n")
	for _, line := range []string{"Type=notify", "NotifyAccess", "WatchdogSec", "ExecStartPre", "ExecStopPost"} {
		if strings.Contains(unit, line) {
			t.Errorf("the unit without a guard has %s:\n%s", line, unit)
		}
	}
	mustContain(t, "output", out, "rollback is best effort: no upgrade guard "+filepath.Join(filepath.Dir(plain), driver.GuardName), "--watchdog is not used")
}

func TestTheUnitsGuardRestoresThePreviousBuildBeforeSatelleRuns_AC3(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "host bin")
	bin, guard := satelleBesideGuard(t, dir)
	marker := filepath.Join(t.TempDir(), "ran")
	writeScript(t, bin, "#!/bin/sh\necho the new build ran > '"+marker+"'\nexit 1\n")
	prevText := "#!/bin/sh\necho the previous build ran > '" + marker + "'\n"
	writeScript(t, bin+driver.PrevSuffix, prevText)
	control := filepath.Join(t.TempDir(), "factory checkout")
	a := driver.Attempt{State: driver.AttemptPending, From: strings.Repeat("a", 64), To: strings.Repeat("b", 64), Path: bin,
		Prev: bin + driver.PrevSuffix, Candidate: "cnd_12345678", Deadline: time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339Nano), Health: "2m0s"}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(driver.UpgradeFile(control)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driver.UpgradeFile(control), append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	text := renderUnit(serviceSpec{Name: "acme", Checkout: control, Bin: bin, EnvFile: "/e", Guard: guardBeside(bin)})
	pre := parseUnit("unit", text).GuardStart
	if len(pre) != 4 || pre[0] != "/bin/sh" || pre[1] != guard || pre[2] != "start" || pre[3] != driver.UpgradeFile(control) {
		t.Fatalf("ExecStartPre reads as %q from:\n%s", pre, text)
	}
	if out, err := exec.Command(pre[0], pre[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("ExecStartPre %q: %v\n%s", pre, err, out)
	}
	if got, _ := os.ReadFile(bin); string(got) != prevText {
		t.Fatalf("the executable after ExecStartPre:\n%s", got)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a satelle build ran during ExecStartPre")
	}
	got, err := driver.ReadAttempt(control)
	if err != nil || got == nil || got.State != driver.AttemptRolledBack || got.To != a.To {
		t.Fatalf("the attempt after ExecStartPre: %+v %v", got, err)
	}
}

func TestServiceStatusAndDoctorReportTheUpgradeGuard_AC4(t *testing.T) {
	h := newServiceHost(t)
	bin, guard := satelleBesideGuard(t, t.TempDir())
	if _, err := install(t, "--bin", bin); err != nil {
		t.Fatal(err)
	}
	beta := renderUnit(serviceSpec{Name: "beta", Checkout: "/srv/beta", Bin: fakeSatelle(t), EnvFile: h.envPath("beta")})
	os.WriteFile(h.unitPath("beta"), []byte(beta), 0o644)
	var out bytes.Buffer
	if err := serviceStatus(&out); err != nil {
		t.Fatal(err)
	}
	acme, betaPart, _ := strings.Cut(out.String(), "satelle-serve-beta.service")
	mustContain(t, "acme status", acme, "upgrade     upgrade guard and watchdog in the unit: ExecStartPre runs "+guard+", Type=notify, WatchdogSec=5min")
	mustContain(t, "beta status", betaPart, "upgrade     no upgrade guard or watchdog in the unit (no ExecStartPre guard, not Type=notify with NotifyAccess=main, no WatchdogSec): rollback of a bad build is best effort")

	doctor := func(reloadsBinary bool) string {
		var out bytes.Buffer
		serviceDoctor(&out, h.control, "acme", reloadsBinary)
		return out.String()
	}
	self, _ := os.Executable()
	guarded := renderUnit(serviceSpec{Name: "acme", Checkout: h.control, Bin: self, EnvFile: h.envPath("acme"), Guard: guard})
	os.WriteFile(h.unitPath("acme"), []byte(guarded), 0o644)
	got := doctor(true)
	mustContain(t, "doctor, guarded", got, "service: "+acmeUnit+" upgrade guard and watchdog in the unit: ExecStartPre runs "+guard)
	if strings.Contains(got, "warning:") {
		t.Errorf("doctor warns about a guarded unit:\n%s", got)
	}

	if _, err := install(t, "--bin", self); err != nil {
		t.Fatal(err)
	}
	got = doctor(true)
	mustContain(t, "doctor, unguarded, reload binary", got, "service: "+acmeUnit+" active",
		"service: "+acmeUnit+" no upgrade guard or watchdog in the unit",
		"warning: [driver] reload lists binary but "+acmeUnit+" has no upgrade guard or watchdog", "place "+driver.GuardName+" beside "+self)
	got = doctor(false)
	mustContain(t, "doctor, unguarded", got, "service: "+acmeUnit+" no upgrade guard or watchdog in the unit")
	if strings.Contains(got, "warning:") {
		t.Errorf("doctor warns without [driver] reload binary:\n%s", got)
	}
}

func TestServeSendsReadyOnlyToTheServiceManager_AC2(t *testing.T) {
	dir, err := os.MkdirTemp("", "notify")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	read := func() string {
		conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 256)
		n, err := conn.Read(buf)
		if err != nil {
			return ""
		}
		return string(buf[:n])
	}
	var log bytes.Buffer
	t.Setenv("NOTIFY_SOCKET", "")
	serviceReady(&log)
	if got := read(); got != "" || log.Len() != 0 {
		t.Fatalf("without NOTIFY_SOCKET serve sent %q, logged %q", got, log.String())
	}
	if c, _ := watchdogTicker(os.Getenv); c != nil {
		t.Fatal("a watchdog ticker without NOTIFY_SOCKET")
	}
	t.Setenv("NOTIFY_SOCKET", path)
	serviceReady(&log)
	if got := read(); got != "READY=1" || log.Len() != 0 {
		t.Fatalf("with NOTIFY_SOCKET serve sent %q, logged %q", got, log.String())
	}
	t.Setenv("WATCHDOG_USEC", "2000")
	c, stop := watchdogTicker(os.Getenv)
	defer stop()
	select {
	case <-c:
	case <-time.After(time.Second):
		t.Fatal("the watchdog ticker did not fire at half WATCHDOG_USEC")
	}
}

func unitSettings(text string) [][2]string {
	var out [][2]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		out = append(out, [2]string{k, v})
	}
	return out
}

func TestRunDocumentsTheUnitServiceInstallWrites_AC5(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(memberRoot, "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	run := string(b)
	_, section, ok := strings.Cut(run, "## Run satelle serve as a user unit (a driver that upgrades itself)")
	if !ok {
		t.Fatal("docs/RUN.md has no user unit section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	mustContain(t, "the user unit section", section, "satelle service install --bin ~/.local/bin/satelle", "no unit is written by\nhand")
	if strings.Contains(section, "systemctl --user enable") {
		t.Error("docs/RUN.md still installs the user unit by hand")
	}
	_, block, ok := strings.Cut(section, "# ~/.config/systemd/user/satelle-serve-<name>.service\n")
	if !ok {
		t.Fatal("the user unit section shows no unit")
	}
	block, _, _ = strings.Cut(block, "```")
	documented := unitSettings(block)
	written := unitSettings(renderUnit(serviceSpec{Name: "acme", Checkout: "/c", Bin: "/b/satelle", EnvFile: "/e", Guard: "/b/" + driver.GuardName}))
	if len(documented) != len(written) {
		t.Fatalf("docs/RUN.md documents %d settings, install writes %d:\n%v\n%v", len(documented), len(written), documented, written)
	}
	placeholders := map[string]bool{"Description": true, "WorkingDirectory": true, "EnvironmentFile": true, "ExecStartPre": true, "ExecStart": true, "ExecStopPost": true}
	for i, w := range written {
		d := documented[i]
		if d[0] != w[0] || !placeholders[w[0]] && d[1] != w[1] {
			t.Errorf("docs/RUN.md setting %d is %s=%s, install writes %s=%s", i, d[0], d[1], w[0], w[1])
		}
	}
	for _, mode := range []string{"start", "stopped"} {
		mustContain(t, "the documented unit", block, "-/bin/sh <the executable's directory>/"+driver.GuardName+" "+mode+" <the control checkout>/.satelle/runtime/driver-upgrade.json\n")
	}
}

func TestAC4AGuardUpdateInstalledMakesServiceInstallGuarded(t *testing.T) {
	if driver.GuardName != release.Guard {
		t.Fatalf("AC4: the unit looks for %s but a release installs %s", driver.GuardName, release.Guard)
	}
	h := newServiceHost(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle")
	writeScript(t, bin, "#!/bin/sh\nexit 0\n")
	staged := filepath.Join(dir, ".guard.new")
	src, err := os.ReadFile(filepath.Join(memberRoot, "scripts", release.GuardScript))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, src, 0o755); err != nil {
		t.Fatal(err)
	}
	guard := filepath.Join(dir, driver.GuardName)
	var log bytes.Buffer
	if err := installGuard(&log, guard, staged); err != nil {
		t.Fatalf("AC4: installGuard: %v", err)
	}
	out, err := install(t, "--bin", bin)
	if err != nil {
		t.Fatalf("AC4: install: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(h.unitPath("acme"))
	attempt := driver.UpgradeFile(h.control)
	mustContain(t, "AC4 unit", string(b), "Type=notify\n", "WatchdogSec=5min\n", "ExecStartPre=-/bin/sh "+guard+" start "+attempt+"\n")
	if strings.Contains(out, "best effort") {
		t.Errorf("AC4: install with the guard says best effort:\n%s", out)
	}
}
