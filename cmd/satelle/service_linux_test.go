//go:build linux

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// systemctlFake records its arguments and keeps each unit's state in files:
// show-environment fails when state/no-manager exists; start and restart
// make a unit active with MainPID state/pid; disable --now makes it inactive.
const systemctlFake = `#!/bin/sh
echo "$*" >> %[1]q
state=%[2]q
[ "$1" = --user ] || { echo "not --user" >&2; exit 2; }
shift
for a; do last=$a; done
case "$1" in
show-environment)
	if [ -f "$state/no-manager" ]; then echo "Failed to connect to bus: No medium found" >&2; exit 1; fi
	echo PATH=/usr/bin;;
start|restart) echo active > "$state/$last";;
disable) echo inactive > "$state/$last";;
show)
	s=$(cat "$state/$last" 2>/dev/null || echo inactive)
	pid=0
	if [ "$s" = active ]; then pid=$(cat "$state/pid"); fi
	printf 'ActiveState=%%s\nMainPID=%%s\n' "$s" "$pid";;
esac
exit 0
`

const loginctlFake = `#!/bin/sh
echo "$*" >> %[1]q
printf 'Linger=%%s\n' "$(cat %[2]q/linger 2>/dev/null || echo no)"
`

type serviceHost struct {
	control, state, systemctlLog, loginctlLog, config string
}

// newServiceHost makes a control checkout of factory acme (cwd), a private
// config home and fake systemctl and loginctl ahead of the guard on PATH.
func newServiceHost(t *testing.T) *serviceHost {
	t.Helper()
	t.Setenv("SATELLE_ITEM", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("TMPDIR", os.TempDir())
	h := &serviceHost{config: t.TempDir(), state: t.TempDir()}
	t.Setenv("XDG_CONFIG_HOME", h.config)
	root := t.TempDir()
	if err := initProject(root); err != nil {
		t.Fatal(err)
	}
	setFactoryName(t, root, "acme")
	t.Chdir(root)
	var err error
	if h.control, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	logs := t.TempDir()
	h.systemctlLog, h.loginctlLog = filepath.Join(logs, "systemctl.log"), filepath.Join(logs, "loginctl.log")
	bin := t.TempDir()
	writeScript(t, filepath.Join(bin, "systemctl"), fmt.Sprintf(systemctlFake, h.systemctlLog, h.state))
	writeScript(t, filepath.Join(bin, "loginctl"), fmt.Sprintf(loginctlFake, h.loginctlLog, h.state))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h.setPID(t, os.Getpid())
	return h
}

func (h *serviceHost) setPID(t *testing.T, pid int) {
	if err := os.WriteFile(filepath.Join(h.state, "pid"), []byte(strconv.Itoa(pid)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h *serviceHost) unitPath(name string) string {
	return filepath.Join(h.config, "systemd", "user", "satelle-serve-"+name+".service")
}

func (h *serviceHost) envPath(name string) string {
	return filepath.Join(h.config, "satelle", "service", name+".env")
}

// calls returns the recorded systemctl argument lines and clears the log.
func (h *serviceHost) calls(t *testing.T) []string {
	t.Helper()
	b, _ := os.ReadFile(h.systemctlLog)
	os.Remove(h.systemctlLog)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func setFactoryName(t *testing.T, root, name string) {
	t.Helper()
	path := filepath.Join(root, ".satelle", "satelle.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitN(string(b), "\n", 2)
	if err := os.WriteFile(path, []byte(fmt.Sprintf("name = %q\n", name)+lines[1]), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func fakeSatelle(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "satelle")
	writeScript(t, p, "#!/bin/sh\nexit 0\n")
	return p
}

func install(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := serviceInstall(&out, args, globals{})
	return out.String(), err
}

func mustContain(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			if len(got) > 4000 {
				got = got[:4000] + "..."
			}
			t.Errorf("%s lacks %q:\n%s", what, want, got)
		}
	}
}

func sameLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("systemctl calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const acmeUnit = "satelle-serve-acme.service"

// AC1: install writes the unit for the control checkout, then reloads,
// enables and starts it, printing each step.
func TestServiceInstallWritesAndStartsTheUnit(t *testing.T) {
	h := newServiceHost(t)
	bin := fakeSatelle(t)
	out, err := install(t, "--bin", bin)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	got, err := os.ReadFile(h.unitPath("acme"))
	if err != nil {
		t.Fatal(err)
	}
	want := renderUnit(serviceSpec{Name: "acme", Checkout: h.control, Bin: bin, EnvFile: h.envPath("acme")})
	if string(got) != want {
		t.Fatalf("unit:\n%s\nwant:\n%s", got, want)
	}
	mustContain(t, "unit", string(got), "WorkingDirectory="+h.control+"\n", "ExecStart="+bin+" serve\n", "Restart=always\n",
		"RestartSec=5\n", "KillMode=process\n", "TimeoutStopSec=60\n", "WantedBy=default.target\n")
	calls := h.calls(t)
	sameLines(t, calls[1:], "--user daemon-reload", "--user enable "+acmeUnit, "--user start "+acmeUnit, "--user show -p ActiveState -p MainPID "+acmeUnit)
	mustContain(t, "output", out, "wrote "+h.unitPath("acme")+" (new)", "systemctl --user daemon-reload\n", "systemctl --user enable "+acmeUnit+"\n",
		"systemctl --user start "+acmeUnit+"\n", fmt.Sprintf("%s: active, main PID %d", acmeUnit, os.Getpid()))

	// Without --bin the unit runs the executable satelle runs from.
	os.Remove(h.unitPath("acme"))
	if _, err := install(t); err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	if u, _ := readUnit(h.unitPath("acme")); u == nil || u.Bin != self {
		t.Fatalf("default executable: %+v, want %s", u, self)
	}
}

// AC2: an invalid factory name and another checkout's unit are refused,
// and nothing changes.
func TestServiceInstallRefusals(t *testing.T) {
	h := newServiceHost(t)
	setFactoryName(t, h.control, "my factory")
	_, err := install(t, "--bin", fakeSatelle(t))
	if err == nil || !strings.Contains(err.Error(), `"my factory"`) || !strings.Contains(err.Error(), serviceNameChars) {
		t.Fatalf("invalid name: %v", err)
	}
	setFactoryName(t, h.control, "acme")
	other := renderUnit(serviceSpec{Name: "acme", Checkout: "/srv/other-checkout", Bin: "/opt/satelle", EnvFile: h.envPath("acme")})
	os.MkdirAll(filepath.Dir(h.unitPath("acme")), 0o755)
	os.WriteFile(h.unitPath("acme"), []byte(other), 0o644)
	_, err = install(t, "--bin", fakeSatelle(t))
	if err == nil || !strings.Contains(err.Error(), "/srv/other-checkout") || !strings.Contains(err.Error(), h.control) {
		t.Fatalf("other checkout: %v", err)
	}
	if b, _ := os.ReadFile(h.unitPath("acme")); string(b) != other {
		t.Fatal("the other checkout's unit was changed")
	}
	if _, err := os.Stat(h.envPath("acme")); !os.IsNotExist(err) {
		t.Fatal("an env file was written")
	}
	if b, _ := os.ReadFile(h.systemctlLog); len(b) != 0 {
		t.Fatalf("systemctl ran: %s", b)
	}
}

// AC3: the same unit is kept and serve is not restarted; a different one
// is rewritten and restarted, saying why.
func TestServiceInstallAgain(t *testing.T) {
	h := newServiceHost(t)
	bin := fakeSatelle(t)
	if _, err := install(t, "--bin", bin); err != nil {
		t.Fatal(err)
	}
	h.calls(t)
	info, _ := os.Stat(h.unitPath("acme"))
	out, err := install(t, "--bin", bin)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "output", out, "kept "+h.unitPath("acme")+": unchanged", "not restarted")
	if again, _ := os.Stat(h.unitPath("acme")); !again.ModTime().Equal(info.ModTime()) {
		t.Error("the unchanged unit was rewritten")
	}
	for _, c := range h.calls(t) {
		if strings.Contains(c, "restart") {
			t.Errorf("an unchanged unit was restarted: %s", c)
		}
	}

	newer := fakeSatelle(t)
	out, err = install(t, "--bin", newer)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "output", out, "wrote "+h.unitPath("acme")+" (was "+bin+")", acmeUnit+" restarted (was "+bin+")")
	sameLines(t, h.calls(t)[1:], "--user daemon-reload", "--user enable "+acmeUnit, "--user restart "+acmeUnit, "--user show -p ActiveState -p MainPID "+acmeUnit)

	b, _ := os.ReadFile(h.unitPath("acme"))
	os.WriteFile(h.unitPath("acme"), []byte(strings.Replace(string(b), "RestartSec=5", "RestartSec=1", 1)), 0o644)
	out, err = install(t, "--bin", newer)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "output", out, "("+"changed)", acmeUnit+" restarted (changed)")
	if b, _ := os.ReadFile(h.unitPath("acme")); !strings.Contains(string(b), "RestartSec=5\n") {
		t.Error("the changed unit was not rewritten")
	}
}

// AC4: PATH and each --env variable go to a 0600 env file the unit names,
// never into the unit; an unset variable is refused.
func TestServiceInstallEnvFile(t *testing.T) {
	h := newServiceHost(t)
	t.Setenv("SATELLE_SERVICE_TEST_TOKEN", "s3cret value")
	t.Setenv("SATELLE_SERVICE_TEST_OTHER", "two")
	if _, err := install(t, "--bin", fakeSatelle(t), "--env", "SATELLE_SERVICE_TEST_TOKEN", "--env", "SATELLE_SERVICE_TEST_OTHER"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(h.envPath("acme"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("env file mode %v, want 0600", info.Mode().Perm())
	}
	env, _ := os.ReadFile(h.envPath("acme"))
	want := "PATH=" + envValue(os.Getenv("PATH")) + "\nSATELLE_SERVICE_TEST_TOKEN=\"s3cret value\"\nSATELLE_SERVICE_TEST_OTHER=two\n"
	if string(env) != want {
		t.Errorf("env file:\n%s\nwant:\n%s", env, want)
	}
	unit, _ := os.ReadFile(h.unitPath("acme"))
	mustContain(t, "unit", string(unit), "EnvironmentFile="+h.envPath("acme")+"\n")
	if strings.Contains(string(unit), "s3cret") || strings.Contains(string(unit), "PATH=") {
		t.Errorf("the unit holds environment values:\n%s", unit)
	}

	os.Remove(h.unitPath("acme"))
	os.Remove(h.envPath("acme"))
	_, err = install(t, "--bin", fakeSatelle(t), "--env", "SATELLE_SERVICE_TEST_UNSET")
	if err == nil || !strings.Contains(err.Error(), "SATELLE_SERVICE_TEST_UNSET") {
		t.Fatalf("unset variable: %v", err)
	}
	if _, err := os.Stat(h.unitPath("acme")); !os.IsNotExist(err) {
		t.Error("a unit was written for an unset variable")
	}
}

// AC5: restart restarts the unit and prints the new main PID; with no unit
// it fails and says to install.
func TestServiceRestart(t *testing.T) {
	h := newServiceHost(t)
	var out bytes.Buffer
	err := serviceRestart(&out, globals{})
	if err == nil || !strings.Contains(err.Error(), "satelle service install") {
		t.Fatalf("restart with no unit: %v", err)
	}
	if _, err := install(t, "--bin", fakeSatelle(t)); err != nil {
		t.Fatal(err)
	}
	h.calls(t)
	h.setPID(t, 4242)
	out.Reset()
	if err := serviceRestart(&out, globals{}); err != nil {
		t.Fatal(err)
	}
	sameLines(t, h.calls(t)[1:], "--user restart "+acmeUnit, "--user show -p ActiveState -p MainPID "+acmeUnit)
	mustContain(t, "output", out.String(), "systemctl --user restart "+acmeUnit, "new main PID 4242")
}

// AC6: status lists every factory's unit from any directory, compares the
// running executable with the unit's, and reports lingering without
// enabling it.
func TestServiceStatus(t *testing.T) {
	h := newServiceHost(t)
	self, _ := os.Executable()
	if _, err := install(t, "--bin", self); err != nil {
		t.Fatal(err)
	}
	other := fakeSatelle(t)
	beta := renderUnit(serviceSpec{Name: "beta", Checkout: "/srv/beta", Bin: other, EnvFile: h.envPath("beta")})
	os.WriteFile(h.unitPath("beta"), []byte(beta), 0o644)
	os.WriteFile(filepath.Join(h.state, "satelle-serve-beta.service"), []byte("active\n"), 0o644)
	t.Chdir(t.TempDir())

	var out bytes.Buffer
	if err := serviceStatus(&out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	exe, _ := os.Readlink("/proc/self/exe")
	acme, betaPart, _ := strings.Cut(s, "satelle-serve-beta.service")
	mustContain(t, "acme status", acme, "satelle-serve-acme.service", "factory     acme", "checkout    "+h.control, "executable  "+self,
		fmt.Sprintf("state       active, main PID %d", os.Getpid()), "running     the unit's file")
	mustContain(t, "beta status", betaPart, "factory     beta", "checkout    /srv/beta", "executable  "+other, "not the unit's file: /proc/"+strconv.Itoa(os.Getpid())+"/exe is "+exe)
	name := os.Getenv("USER")
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	mustContain(t, "status", s, "lingering: not enabled for "+name, "stop at logout and do not start at boot", "loginctl enable-linger "+name)
	logins, _ := os.ReadFile(h.loginctlLog)
	if strings.TrimSpace(string(logins)) != "show-user "+name+" -p Linger" {
		t.Errorf("loginctl calls: %q", logins)
	}

	os.WriteFile(filepath.Join(h.state, "linger"), []byte("yes"), 0o644)
	out.Reset()
	serviceStatus(&out)
	mustContain(t, "status", out.String(), "lingering: enabled for "+name)
	if strings.Contains(out.String(), "enable-linger") {
		t.Error("status suggests enable-linger with lingering enabled")
	}
}

// AC7: uninstall disables and stops the unit, removes the unit and env
// files and reloads, leaving the checkout and its runtime alone.
func TestServiceUninstall(t *testing.T) {
	h := newServiceHost(t)
	if _, err := install(t, "--bin", fakeSatelle(t)); err != nil {
		t.Fatal(err)
	}
	h.calls(t)
	var out bytes.Buffer
	if err := serviceUninstall(&out, globals{}); err != nil {
		t.Fatal(err)
	}
	sameLines(t, h.calls(t)[1:], "--user disable --now "+acmeUnit, "--user daemon-reload")
	mustContain(t, "output", out.String(), "systemctl --user disable --now "+acmeUnit, "removed "+h.unitPath("acme"), "removed "+h.envPath("acme"), "systemctl --user daemon-reload")
	for _, p := range []string{h.unitPath("acme"), h.envPath("acme")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	for _, p := range []string{filepath.Join(h.control, ".satelle", "runtime"), filepath.Join(h.control, ".satelle", "satelle.toml")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("uninstall touched %s: %v", p, err)
		}
	}
}

// AC8: with no systemd user manager install, restart and uninstall print the
// unit and the serve command, change nothing and fail.
func TestServiceWithoutUserManager(t *testing.T) {
	h := newServiceHost(t)
	bin := fakeSatelle(t)
	if _, err := install(t, "--bin", bin); err != nil {
		t.Fatal(err)
	}
	unit, _ := os.ReadFile(h.unitPath("acme"))
	os.WriteFile(filepath.Join(h.state, "no-manager"), nil, 0o644)
	os.Remove(h.systemctlLog)
	self, _ := os.Executable()
	run := map[string]func(io.Writer) error{
		"install":   func(w io.Writer) error { return serviceInstall(w, []string{"--bin", fakeSatelle(t)}, globals{}) },
		"restart":   func(w io.Writer) error { return serviceRestart(w, globals{}) },
		"uninstall": func(w io.Writer) error { return serviceUninstall(w, globals{}) },
	}
	for what, f := range run {
		var out bytes.Buffer
		err := f(&out)
		if err == nil || !strings.Contains(err.Error(), "no systemd user manager") || !strings.Contains(err.Error(), "show-environment") {
			t.Errorf("%s: %v", what, err)
		}
		mustContain(t, what, out.String(), "changed nothing", "[Service]", "WorkingDirectory="+h.control, "KillMode=process", "cd "+h.control+" && ")
		if what != "install" {
			mustContain(t, what, out.String(), self+" serve")
		}
		for _, c := range h.calls(t) {
			if c != "--user show-environment" && c != "" {
				t.Errorf("%s ran systemctl %s", what, c)
			}
		}
	}
	if b, _ := os.ReadFile(h.unitPath("acme")); string(b) != string(unit) {
		t.Error("the unit changed")
	}
	if _, err := os.Stat(h.envPath("acme")); err != nil {
		t.Error("the env file was removed")
	}

	// No systemctl at all.
	t.Setenv("PATH", t.TempDir())
	var out bytes.Buffer
	if err := serviceRestart(&out, globals{}); err == nil || !strings.Contains(err.Error(), "systemctl is not on PATH") {
		t.Errorf("no systemctl: %v", err)
	}
}

// AC9: doctor reports the factory's unit as absent (advisory), active,
// inactive or stale.
func TestServiceDoctor(t *testing.T) {
	h := newServiceHost(t)
	doctor := func() string {
		var out bytes.Buffer
		serviceDoctor(&out, h.control, "acme", false)
		return out.String()
	}
	mustContain(t, "absent", doctor(), "service: "+acmeUnit+" absent (advisory")
	self, _ := os.Executable()
	if _, err := install(t, "--bin", self); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "active", doctor(), "service: "+acmeUnit+" active, main PID")
	os.WriteFile(filepath.Join(h.state, acmeUnit), []byte("failed\n"), 0o644)
	mustContain(t, "inactive", doctor(), "service: "+acmeUnit+" inactive (ActiveState=failed)")
	other := fakeSatelle(t)
	if _, err := install(t, "--bin", other); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "stale exec", doctor(), "stale: ExecStart runs "+other+" serve, install would write "+self+" serve")
	b := renderUnit(serviceSpec{Name: "acme", Checkout: h.control, Bin: self, EnvFile: h.envPath("acme")})
	os.WriteFile(h.unitPath("acme"), []byte(strings.Replace(b, "TimeoutStopSec=60", "TimeoutStopSec=5", 1)), 0o644)
	mustContain(t, "stale settings", doctor(), "stale: its settings differ")

	// satelle doctor itself prints the line.
	os.Remove(h.unitPath("acme"))
	r, w, _ := os.Pipe()
	stdout := os.Stdout
	os.Stdout = w
	doctorCommand(nil, globals{})
	os.Stdout = stdout
	w.Close()
	got, _ := io.ReadAll(r)
	mustContain(t, "satelle doctor", string(got), "service: "+acmeUnit+" absent (advisory")
}

// AC10: a test never reaches the real user manager: the guard on PATH
// refuses, and serviceTool panics when the user manager is reachable or the
// command is not a fake.
func TestServiceTestsNeverReachTheUserManager(t *testing.T) {
	for _, k := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if v := os.Getenv(k); v != "" {
			t.Errorf("%s=%q in the test process", k, v)
		}
	}
	if err := userManager(); err == nil || !strings.Contains(err.Error(), "refused in tests") {
		t.Fatalf("userManager with only the guard on PATH: %v", err)
	}
	panics := func(name, why string) {
		t.Helper()
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("%s: serviceTool did not panic", name)
			} else if msg := fmt.Sprint(r); !strings.Contains(msg, why) {
				t.Errorf("%s: the panic does not name %q: %s", name, why, msg)
			}
		}()
		serviceTool("systemctl", "--user", "show-environment")
	}
	h := newServiceHost(t)
	t.Run("user manager reachable", func(t *testing.T) {
		t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
		panics("XDG_RUNTIME_DIR", "XDG_RUNTIME_DIR=")
	})
	if b, _ := os.ReadFile(h.systemctlLog); len(b) != 0 {
		t.Errorf("the fake ran under a reachable user manager: %s", b)
	}
	t.Run("a fake under GOTMPDIR, apart from TMPDIR", func(t *testing.T) {
		gotmp, tmp := testutil.TempDir(t), testutil.TempDir(t)
		t.Setenv("GOTMPDIR", gotmp)
		t.Setenv("TMPDIR", tmp)
		fake := filepath.Join(gotmp, "TestX1", "001", "systemctl")
		if err := os.MkdirAll(filepath.Dir(fake), 0o755); err != nil {
			t.Fatal(err)
		}
		writeScript(t, fake, "#!/bin/sh\nexit 0\n")
		if why := realServiceTool(fake); why != "" {
			t.Errorf("a fake under GOTMPDIR is refused: %s", why)
		}
		if why := realServiceTool(filepath.Join(gotmp, "..")); !strings.Contains(why, "not under the temporary directory "+tmp+" or GOTMPDIR "+gotmp) {
			t.Errorf("a path outside TMPDIR and GOTMPDIR: %q", why)
		}
	})
	for _, dir := range []string{"/usr/bin", "/bin"} {
		if _, err := os.Stat(filepath.Join(dir, "systemctl")); err == nil {
			t.Setenv("PATH", dir)
			panics(dir+"/systemctl", "not under the temporary directory "+os.TempDir())
			break
		}
	}
}

// AC11: help commands and the docs document the service commands.
func TestServiceDocumented(t *testing.T) {
	commands, ok := help.Lookup("commands")
	if !ok {
		t.Fatal("no commands topic")
	}
	mustContain(t, "help commands", commands.Body, "satelle service install [--bin PATH] [--env NAME]...", "satelle service restart", "satelle service status", "satelle service uninstall", "KillMode=process")
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "docs", p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	mustContain(t, "docs/RUN.md", read("RUN.md"), "satelle service install", "satelle service restart", "satelle service status", "satelle service uninstall",
		"KillMode=process", "satelle/service/<name>.env", "loginctl enable-linger", "Restart=always")
	if p := read("PLATFORMS.md"); strings.Contains(p, "No service installation") {
		t.Error("docs/PLATFORMS.md still says no service installation is needed")
	}
	mustContain(t, "docs/SPEC.md", read("SPEC.md"), "its own user service")
}

func TestServiceToolRunsAFakeUnderGOTMPDIROrTMPDIRAndRefusesOneOutsideBoth(t *testing.T) {
	gotmp := filepath.Dir(t.TempDir())
	tmp, other := t.TempDir(), t.TempDir()
	h := newServiceHost(t)
	t.Setenv("GOTMPDIR", gotmp)
	t.Setenv("TMPDIR", tmp)
	for _, dir := range []string{gotmp, tmp} {
		if !underTestTemp(filepath.Join(dir, "x", "systemctl")) {
			t.Errorf("a fake under %s is not a test's temporary file", dir)
		}
	}
	for _, path := range []string{"/usr/bin/systemctl", filepath.Join(gotmp+"x", "systemctl"), filepath.Join(filepath.Dir(gotmp), "systemctl")} {
		if underTestTemp(path) {
			t.Errorf("%s is taken for a test's temporary file", path)
		}
	}
	t.Setenv("TMPDIR", other)
	if _, err := systemctl("show-environment"); err != nil {
		t.Fatalf("the fake systemctl under GOTMPDIR with TMPDIR elsewhere: %v", err)
	}
	if got := h.calls(t); len(got) != 1 {
		t.Errorf("systemctl calls: %q", got)
	}
	t.Setenv("GOTMPDIR", "")
	t.Setenv("TMPDIR", other)
	defer func() {
		if recover() == nil {
			t.Error("a fake outside TMPDIR with no GOTMPDIR ran")
		}
	}()
	systemctl("show-environment")
}
