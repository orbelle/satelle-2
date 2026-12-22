package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func (i *installed) service() *program {
	i.t.Helper()
	return i.start(i.command("satelle", "SHELL=/bin/sh")("service", "run"))
}

func TestAC2JoinGivesTheFactoryToTheService(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	i.login(server, b)
	list := filepath.Join(i.home, ".config", "satelle", "factories", "list.json")
	if out := i.ok("join"); !strings.Contains(out, i.factory+" is given to the service") {
		t.Errorf("join says %s", out)
	}
	if text := mustRead(t, list); strings.Count(text, i.factory) != 1 {
		t.Errorf("the list holds %s", text)
	}
	second := *i.another()
	second.home, second.env = i.home, i.env
	if out := second.ok("join"); !strings.Contains(out, "joined to "+server) || !strings.Contains(out, "not given to the service: the service works for this factory in "+i.factory) {
		t.Errorf("join of a second checkout says %s", out)
	}
	if text := mustRead(t, list); strings.Contains(text, second.factory) {
		t.Errorf("the list holds %s", text)
	}
}

func TestAC2TheHubKnowsTheVersionOfAMachineThatTheServiceWorksOn(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	i.login(server, b)
	i.ok("join")
	i.service()
	i.until("the host is prime", func() bool {
		h, found := i.prime()
		return found && h.This
	})
	if h, _ := i.prime(); h.Version != "dev" {
		t.Errorf("the hub knows this host as %+v", h)
	}
}

func (i *installed) unit() string {
	return filepath.Join(i.home, ".config", "systemd", "user", "satelle.service")
}

func (i *installed) stage(name string) string { return filepath.Join(i.home, "system", name) }

func (i *installed) list() string {
	data, _ := os.ReadFile(filepath.Join(i.home, ".config", "satelle", "factories", "list.json"))
	return string(data)
}

func (i *installed) changing() string {
	data, _ := os.ReadFile(i.stage("calls"))
	return strings.Join(regexp.MustCompile(`(?m)^systemctl --user (?:daemon-reload|enable|start|restart|disable)\b.*$`).FindAllString(string(data), -1), "|")
}

func readyToJoin(t *testing.T) (i *installed, server string) {
	t.Helper()
	i = install(t)
	i.env = append(i.env, "STAGE="+i.home, "SHELL=/bin/sh")
	server, b := i.signInService()
	i.makeFactory()
	i.login(server, b)
	return i, server
}

func says(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
}

func TestAC1JoinInstallsStartsAndGivesTheService(t *testing.T) {
	t.Parallel()
	i, server := readyToJoin(t)
	says(t, i.ok("join"), "joined to "+server, "wrote "+i.unit(), "enabled the service", "started the service", i.factory+" is given to the service")
	if text := mustRead(t, i.unit()); !strings.Contains(text, "ExecStart=\""+filepath.Join(i.bin, "satelle")+"\" service run") {
		t.Errorf("the unit is\n%s", text)
	}
	if got := i.changing(); got != "systemctl --user daemon-reload|systemctl --user enable satelle.service|systemctl --user start satelle.service" {
		t.Errorf("join called %s", got)
	}
	if !strings.Contains(i.list(), i.factory) {
		t.Errorf("the list holds %s", i.list())
	}
}

func TestAC2JoinLeavesASoundServiceAsItIs(t *testing.T) {
	t.Parallel()
	i, _ := readyToJoin(t)
	writeFile(t, i.stage("linger"), "")
	if out, err := i.command("satelle")("service", "install").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	unit, calls := mustRead(t, i.unit()), i.changing()
	sound := func(out string, more ...string) {
		t.Helper()
		says(t, out, append(more, i.factory+" is given to the service", "the service runs, starts at boot, and works for this factory")...)
		if mustRead(t, i.unit()) != unit || i.changing() != calls || !strings.Contains(i.list(), i.factory) {
			t.Errorf("join changed the service, or did not give the factory: %s\n%s", i.changing(), i.list())
		}
	}
	sound(i.ok("join"))
	i.ok("service", "drop")
	theirs := filepath.Join(i.bin, "satelle")
	i.bin = t.TempDir()
	writeFile(t, filepath.Join(i.bin, "satelle"), string(readBytes(t, theirs)))
	if err := os.Chmod(filepath.Join(i.bin, "satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	sound(i.ok("join"), "it runs "+theirs+", satelle dev")
}

func TestAC3JoinWithoutTheServiceOnlyJoins(t *testing.T) {
	t.Parallel()
	i, server := readyToJoin(t)
	for _, args := range [][]string{{"join", "--no-service"}, {"join", server, "--no-service"}} {
		says(t, i.ok(args...), "joined to "+server, "satelle service install")
		if _, err := os.Stat(i.unit()); err == nil || i.changing() != "" || i.list() != "" {
			t.Errorf("%v set up a service: %s\n%s", args, i.changing(), i.list())
		}
	}
	if out, err := i.satelle("join", server, "another"); err == nil || !strings.Contains(out, "satelle COMMAND") {
		t.Errorf("join takes two servers: %v\n%s", err, out)
	}
}

func TestAC4JoinSucceedsWhereNoServiceCanBeInstalled(t *testing.T) {
	t.Parallel()
	i, server := readyToJoin(t)
	writeFile(t, i.stage("broken"), "")
	out := i.ok("join")
	says(t, out, "joined to "+server, "Failed to connect to bus", "satelle serve does the work")
	if _, err := os.Stat(i.unit()); err == nil || strings.Contains(out, "wrote") {
		t.Errorf("a unit is left, or join says so:\n%s", out)
	}
}
