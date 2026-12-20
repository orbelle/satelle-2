package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

// upgradeRepo is the release-train fixture whose release station is
// followed by install = { action = "run", command = "install", settle =
// "upgrade", rounds = 2, next = "done" }, with [driver] reload =
// ["binary"]: generic substrate, as the member that builds Satelle
// declares it (SPEC 22.1 decision 5).
func upgradeRepo(t *testing.T, install string) *trainFixture {
	t.Helper()
	commands := fmt.Sprintf("install = %q\n\n[driver]\nreload = [\"binary\"]\n", install)
	return trainRepoWith(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}", commands, func(release string) string {
		const land = `rounds = 2, next = "done", category = "release" }`
		if !strings.Contains(release, land) {
			t.Fatalf("the pack's release station changed: %s", release)
		}
		return strings.Replace(release, land, `rounds = 2, next = "install", category = "release" }`+"\n"+
			`install = { action = "run", command = "install", settle = "upgrade", rounds = 2, next = "done", category = "release" }`, 1)
	}, nil)
}

// fakeBuild writes an executable answering "satelle version" as version.
func fakeBuild(t *testing.T, path, version string) {
	t.Helper()
	writeFile(t, path+".tmp", "#!/bin/sh\necho 'satelle "+version+" (schema 3)'\n")
	if err := os.Chmod(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

// AC2, AC4, AC5 (story 13): a landed candidate's install step (settle =
// "upgrade") installs a new build and awaits it; serve re-executes into it,
// writing driver-upgrade.json with the candidate; the new image's first
// three sweeps neither claim the candidate nor rerun its install (the
// command runs once in total) and record driver.upgraded, which moves the
// candidate to next.
func TestSelfUpgradeInstallsOnceAndSettlesOnDriverUpgraded_AC2_AC4_AC5(t *testing.T) {
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "satelle")
	fakeBuild(t, bin, "2.0.0-old")
	staged := filepath.Join(t.TempDir(), "satelle-new")
	fakeBuild(t, staged, "2.0.1-new")
	runs := filepath.Join(t.TempDir(), "install-runs")
	install := fmt.Sprintf(`echo ran >> %s && cp %s "$SATELLE_DRIVER_BIN.tmp" && mv -f "$SATELLE_DRIVER_BIN.tmp" "$SATELLE_DRIVER_BIN"`, runs, staged)
	x := upgradeRepo(t, install)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})

	// The running build: it lands the candidate, runs the install and
	// re-executes into the installed build.
	r, err := driver.NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = 5 * time.Millisecond
	old := r.Running()
	var attempt *driver.Attempt
	r.Exec = func(string, []string, []string) error {
		attempt, _ = driver.ReadAttempt(x.repo)
		return nil
	}
	d := &driver.Driver{Factory: x.f, Control: x.repo, Log: x, Reload: r, Bin: bin, Notify: func(string) error { return nil }}
	d.Train = x.train(x.f, "satelle", x.repo)
	d.Train.Bin, d.Train.Running = bin, r.Running
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	if err := d.Serve(ctx, 20*time.Millisecond); err != nil || attempt == nil {
		t.Fatalf("serve did not re-execute into the installed build: %v\n%s", err, x.logged())
	}
	newDigest, _ := driver.Digest(bin)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	c := cs[0]
	if c.Station != "install" || c.Done || c.Train.Upgrade == nil || c.Train.Upgrade.Digest != newDigest || !s.Items[a].Done {
		t.Fatalf("after the install step: at %s done %v upgrade %+v\n%s", c.Station, c.Done, c.Train.Upgrade, x.logged())
	}
	if attempt.State != driver.AttemptPending || attempt.From != old || attempt.To != newDigest || attempt.Path != bin ||
		attempt.Prev != bin+driver.PrevSuffix || attempt.Candidate != c.ID || attempt.Health != "2m0s" {
		t.Fatalf("the attempt written before exec: %+v (candidate %s)", attempt, c.ID)
	}

	// The new image (same control checkout, same ledger) proves itself.
	r2, err := driver.NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r2.Exec = func(string, []string, []string) error { t.Error("the new image re-executed"); return nil }
	var sweeps atomic.Int32
	d2 := &driver.Driver{Factory: x.f, Control: x.repo, Log: x, Reload: r2, Bin: bin, Build: driver.Build{Version: "2.0.1-new", Commit: "f00d"},
		Notify: func(string) error { sweeps.Add(1); return nil }}
	d2.Train = x.train(x.f, "satelle", x.repo)
	d2.Train.Bin, d2.Train.Running = bin, r2.Running
	ctx2, cancel2 := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- d2.Serve(ctx2, 20*time.Millisecond) }()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if it := x.state(x.f).Items[c.ID]; it.Done {
			break
		}
		if time.Now().After(deadline) {
			cancel2()
			t.Fatalf("the candidate did not move on driver.upgraded\n%s", x.logged())
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel2()
	<-served
	d2.Wait()
	if n := sweeps.Load(); n < driver.HealthSweeps {
		t.Fatalf("driver.upgraded after %d sweeps", n)
	}
	b, _ := os.ReadFile(runs)
	if got := strings.Count(string(b), "ran"); got != 1 {
		t.Fatalf("the install command ran %d times\n%s", got, x.logged())
	}
	s = x.state(x.f)
	c = s.Items[c.ID]
	if !c.Done || c.Station != "done" || c.Train.Upgrade != nil || c.Hold != nil {
		t.Fatalf("after driver.upgraded: done %v at %s upgrade %+v hold %+v", c.Done, c.Station, c.Train.Upgrade, c.Hold)
	}
	up := events(s, c.ID, factory.OpDriverUpgraded)
	if len(up) != 1 || !strings.Contains(up[0].Evidence, `"to":"`+newDigest) || !strings.Contains(up[0].Evidence, `"from":"`+old) ||
		!strings.Contains(up[0].Evidence, `"commit":"f00d"`) || !strings.Contains(up[0].Evidence, `"candidate":"`+c.ID) {
		t.Fatalf("driver.upgraded %+v", up)
	}
	if claims := events(s, c.ID, factory.OpTrainClaim); len(claims) != 0 {
		t.Fatalf("the awaiting candidate was claimed %d times", len(claims))
	}
	if _, err := os.Stat(driver.UpgradeFile(x.repo)); !os.IsNotExist(err) {
		t.Fatal("the attempt file was kept after driver.upgraded")
	}
}

// AC3 (story 13): an install that installs nothing (the executable's
// digest is the one the driver runs) settles at once: the candidate moves
// to next in the same transaction, the member's train lock is released, and
// serve does not re-execute.
func TestAnInstallThatInstallsNothingMovesOnAtOnce_AC3(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeBuild(t, bin, "2.0.0")
	x := upgradeRepo(t, "echo nothing to install")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	running, _ := driver.Digest(bin)
	tr := x.train(x.f, "satelle", x.repo)
	tr.Bin, tr.Running = bin, func() string { return running }
	x.sweep(tr)
	s := x.state(x.f)
	c := candidates(s)[0]
	x.landedOnce(s, c, a)
	if c.Station != "done" || c.Train.Upgrade != nil {
		t.Fatalf("at %s upgrade %+v\n%s", c.Station, c.Train.Upgrade, x.logged())
	}
	steps := trainSteps(s, c.ID)
	if last := steps[len(steps)-1]; last["step"] != factory.StepRan || last["unchanged"] != true || last["installed"] != running {
		t.Fatalf("last step %v", last)
	}
	b := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	if cs := candidates(x.state(x.f)); len(cs) != 2 || !x.state(x.f).Items[b].Done {
		t.Fatalf("the member's train lock was not released: %d candidates\n%s", len(cs), x.logged())
	}
}

// AC4 (story 13): an upgrade still awaited past the infrastructure bound
// (6h) holds the candidate as infrastructure naming the digest, on the
// train sweep.
func TestAnUpgradeNeverRecordedHoldsAsInfrastructure_AC4(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeBuild(t, bin, "2.0.0")
	running, _ := driver.Digest(bin)
	staged := filepath.Join(t.TempDir(), "satelle-new")
	fakeBuild(t, staged, "2.0.1")
	x := upgradeRepo(t, fmt.Sprintf(`cp %s "$SATELLE_DRIVER_BIN"`, staged))
	x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	tr := x.train(x.f, "satelle", x.repo)
	tr.Bin, tr.Running = bin, func() string { return running }
	x.sweep(tr)
	c := candidates(x.state(x.f))[0]
	if c.Train.Upgrade == nil {
		t.Fatalf("not awaiting: at %s\n%s", c.Station, x.logged())
	}
	installed := c.Train.Upgrade.Digest
	x.now.Add(int64(factory.WaitBound/time.Millisecond) - 60_000)
	x.sweep(tr)
	if c = x.state(x.f).Items[c.ID]; c.Hold != nil {
		t.Fatalf("held within the bound: %+v", c.Hold)
	}
	x.now.Add(120_000)
	x.sweep(tr)
	c = x.state(x.f).Items[c.ID]
	if c.Hold == nil || c.Hold.Obligation != "infrastructure" || c.Hold.Station != "install" || !strings.Contains(c.Hold.Evidence, installed) {
		t.Fatalf("past the bound: hold %+v\n%s", c.Hold, x.logged())
	}
}

// AC9, AC12 (story 13): satelle doctor reports an unsettled upgrade attempt
// (the install contract refuses to replace satelle.prev meanwhile) and,
// when serve reloads its binary without the user unit, that rollback is
// best effort.
func TestDoctorReportsTheUpgradeAttemptAndBestEffortRollback_AC9_AC12(t *testing.T) {
	c := newCLI(t)
	x := upgradeRepo(t, "true")
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeBuild(t, bin, "2.0.0")
	_, out, errOut := c.exec(x.repo, "", nil, "doctor")
	if strings.Contains(out+errOut, "unsettled attempt") {
		t.Fatalf("doctor reports an attempt with none:\n%s%s", out, errOut)
	}
	attempt := `{
  "state": "pending",
  "from": "` + strings.Repeat("1", 64) + `",
  "to": "` + strings.Repeat("2", 64) + `",
  "path": "` + bin + `",
  "prev": "` + bin + `.prev",
  "candidate": "cnd_12345678",
  "deadline": "2026-12-17T10:02:00Z",
  "health": "2m0s",
  "host": "h",
  "pid": 1,
  "started": "2026-12-17T10:00:00Z",
  "status": "",
  "reason": ""
}
`
	writeFile(t, driver.UpgradeFile(x.repo), attempt)
	rt := `{"pid": 1, "host": "h", "started": "2026-12-17T10:00:00Z", "path": "` + bin + `", "version": "2.0.0",
  "rollback": "rollback is best effort: serve does not run under the systemd user unit with WatchdogSec (no NOTIFY_SOCKET or WATCHDOG_USEC)"}`
	writeFile(t, driver.RuntimeFile(x.repo), rt)
	_, out, errOut = c.exec(x.repo, "", nil, "doctor")
	for _, want := range []string{"upgrade: unsettled attempt: pending upgrade 111111111111 -> 222222222222 (candidate cnd_12345678",
		"refuses to replace " + bin + ".prev", "upgrade: rollback is best effort: serve does not run under the systemd user unit"} {
		if !strings.Contains(out+errOut, want) {
			t.Errorf("doctor lacks %q:\n%s%s", want, out, errOut)
		}
	}
}

// AC2, AC11 (story 13): satelle validate reads settle and [driver] health
// from the policy files: an unknown settle value, settle = "upgrade" while
// [driver] reload lacks "binary", and a health that is not a duration are
// errors; the well-formed declaration raises none of them.
func TestValidateChecksSettleAndHealth_AC2_AC11(t *testing.T) {
	c := newCLI(t)
	x := upgradeRepo(t, "true")
	settings := filepath.Join(x.repo, ".satelle", "satelle.toml")
	release := filepath.Join(x.repo, ".satelle", "workflows", "release.toml")
	base, _ := os.ReadFile(settings)
	flow, _ := os.ReadFile(release)
	validate := func() (int, string) {
		code, stdout, stderr := c.exec(x.repo, "", nil, "validate")
		return code, stdout + stderr
	}
	if _, out := validate(); strings.Contains(out, "settle") || strings.Contains(out, "driver.health") {
		t.Fatalf("a well-formed settle = upgrade declaration is reported:\n%s", out)
	}
	for _, tc := range []struct {
		name           string
		settings, flow string
		want           []string
	}{
		{"unknown settle", string(base), strings.Replace(string(flow), `settle = "upgrade"`, `settle = "deploy"`, 1),
			[]string{`stations["install"].settle`, `unknown settle "deploy"`}},
		{"no binary reload", strings.Replace(string(base), `reload = ["binary"]`, `reload = ["policy"]`, 1), string(flow),
			[]string{`settle = "upgrade" at station "install" while [driver] reload lacks "binary"`}},
		{"health", strings.Replace(string(base), `reload = ["binary"]`, `reload = ["binary"]`+"\nhealth = \"two minutes\"", 1), string(flow),
			[]string{"driver.health", `health "two minutes" is not a positive duration`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, settings, tc.settings)
			writeFile(t, release, tc.flow)
			code, out := validate()
			if code == 0 {
				t.Fatalf("validate passed:\n%s", out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("validate does not say %q:\n%s", want, out)
				}
			}
		})
	}
}
