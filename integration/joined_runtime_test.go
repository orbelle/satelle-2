package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const stoppedWarning = "is joined but its satelle serve is"

func (m *machine) statusFrame(t *testing.T) (frame.Frame, string) {
	t.Helper()
	c := &cli{t: t, bin: m.bin, env: m.env}
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, m.dir, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	return fr, c.expect(0, m.dir, "status")
}

func (m *machine) asThisHost(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	if err != nil || host == "" {
		t.Fatalf("hostname: %q %v", host, err)
	}
	settings := filepath.Join(m.dir, ".satelle", "hub.local.toml")
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, strings.Replace(string(b), fmt.Sprintf("host = %q\n", m.name), fmt.Sprintf("host = %q\n", host), 1))
	return host
}

func warned(fr frame.Frame) bool {
	for _, w := range fr.Warnings {
		if strings.Contains(w.Text, stoppedWarning) {
			return true
		}
	}
	return false
}

func (m *machine) servingAs(t *testing.T, serve *serveProc, version string) frame.Frame {
	t.Helper()
	pid := serve.cmd.Process.Pid
	within(t, 60*time.Second, "the joined serve's runtime record", serve.out.String, func() bool {
		r, err := driver.ReadRuntime(m.dir)
		return err == nil && r.PID == pid && r.Version == version && r.Alive()
	})
	var fr frame.Frame
	within(t, 60*time.Second, "status to show the joined serve running", serve.out.String, func() bool {
		fr, _ = m.statusFrame(t)
		return fr.Driver != nil && fr.Driver.Running && fr.Driver.PID == pid
	})
	return fr
}

func TestAC1AC2AC4AJoinedServeRecordsItsRuntimeSoStatusSeesItRunningUntilItExits(t *testing.T) {
	t.Parallel()
	j := joinedHubOver(t, driverRepoTuned(t, false, func(project string) {
		settings := filepath.Join(project, "satelle.toml")
		b, err := os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, settings, strings.Replace(string(b), `name = "app"`, `name = "joined-runtime"`, 1))
	}))
	m := j.machine(t, "machine-a")
	host := m.asThisHost(t)
	if err := os.WriteFile(driver.RuntimeFile(m.dir), []byte(`{"pid":1073741824,"host":"`+host+`","version":"2.2.107"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	first := m.serve(t)
	within(t, 60*time.Second, "the joined serve's driver report at the hub", first.out.String, func() bool { return j.state(t).Drivers[host] != nil })
	within(t, 60*time.Second, "the replica to hold this host's driver report", first.out.String, func() bool {
		s, err := m.store.Snapshot()
		return err == nil && s.Drivers[host] != nil
	})
	m.servingAs(t, first, "2.0.0-dev")
	raw, err := os.ReadFile(driver.RuntimeFile(m.dir))
	if err != nil || strings.Contains(string(raw), `"no_reload"`) || !strings.Contains(string(raw), `"path"`) {
		t.Fatalf("AC1: the joined serve's runtime record does not name the build it reloads from: %s %v", raw, err)
	}
	fr, text := m.statusFrame(t)
	if fr.Driver == nil || !fr.Driver.Running || fr.Driver.PID != first.cmd.Process.Pid || fr.Driver.Version != "2.0.0-dev" || warned(fr) {
		t.Fatalf("AC1: status of a joined host whose serve runs: %+v %+v\n%s\n%s", fr.Driver, fr.Warnings, text, first.out.String())
	}
	if !strings.Contains(text, "driver 2.0.0-dev ") || !strings.Contains(text, fmt.Sprintf("(running pid %d, ", first.cmd.Process.Pid)) || strings.Contains(text, stoppedWarning) {
		t.Fatalf("AC1: status text of a joined host whose serve runs:\n%s", text)
	}

	first.stop()
	fr, text = m.statusFrame(t)
	if fr.Driver != nil || !warned(fr) || !strings.Contains(text, stoppedWarning) {
		t.Fatalf("AC4: status of a joined host whose serve exited: %+v %+v\n%s", fr.Driver, fr.Warnings, text)
	}

	next := filepath.Join(testutil.TempDir(t), "satelle")
	if out, err := toolchainCommand("go", "build", "-tags", "satelle_testfixture", "-ldflags", "-X main.Version=2.9.9", "-o", next, "../cmd/satelle").CombinedOutput(); err != nil {
		t.Fatalf("build the new binary: %v %s", err, out)
	}
	m.bin = next
	second := m.serve(t)
	fr = m.servingAs(t, second, "2.9.9")
	r, err := driver.ReadRuntime(m.dir)
	if err != nil || r.PID != second.cmd.Process.Pid || r.Path != next || r.NoReload || r.Version != "2.9.9" || fr.Driver.Version != "2.9.9" || warned(fr) {
		t.Fatalf("AC2: the joined serve started on the new binary records %+v (%v), status %+v %+v", r, err, fr.Driver, fr.Warnings)
	}
	second.stop()
}
