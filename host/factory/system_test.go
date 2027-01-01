package factory_test

import (
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestTheUnitAndThePlistHoldAPathWithSpacesAndPercent(t *testing.T) {
	dir := hosttest.Home(t)
	t.Setenv("SHELL", "/opt/100% \"sh\" & <co>")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	const program = "/opt/my 100% $tools/satelle"
	path, text, err := factory.Systemd{}.Define(t.Context(), program)
	hosttest.Must(t, err)
	if path != filepath.Join(dir, "config", "systemd", "user", "satelle.service") {
		t.Errorf("the unit is %s", path)
	}
	for _, want := range []string{"\nExecStart=\"/opt/my 100%% $tools/satelle\" service run\n", "\nEnvironment=\"SHELL=/opt/100%% \\\"sh\\\" & <co>\"\n",
		"\nEnvironment=\"XDG_CONFIG_HOME=" + dir + "/config\"\n", "\nRestart=always\n", "\nWantedBy=default.target\n", "\nKillMode=mixed\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the unit does not hold %q:\n%s", want, text)
		}
	}
	path, text, err = factory.Launchd{}.Define(t.Context(), program)
	hosttest.Must(t, err)
	if path != filepath.Join(dir, "Library", "LaunchAgents", "dev.satelle.plist") {
		t.Errorf("the plist is %s", path)
	}
	var plist struct {
		Program []string `xml:"dict>array>string"`
		Env     []string `xml:"dict>dict>string"`
	}
	hosttest.Must(t, xml.Unmarshal([]byte(text), &plist))
	if got := strings.Join(plist.Program, "|"); got != program+"|service|run" {
		t.Errorf("the plist starts %s", got)
	}
	if got := strings.Join(plist.Env, "|"); got != "/opt/100% \"sh\" & <co>|"+dir+"/config" {
		t.Errorf("the plist gives %s", got)
	}
	if strings.Contains(text, "<key>PATH") {
		t.Error("the plist holds a PATH")
	}
}

func TestSystemdFindsTheProgramOfTheUnitAtAPathWithADollar(t *testing.T) {
	const analyze = "/usr/bin/systemd-analyze"
	if !factory.Exists(analyze) {
		t.Skip("there is no systemd-analyze here")
	}
	dir := hosttest.Home(t)
	program := filepath.Join(dir, "my 100% $tools ${HOME}", "satelle")
	hosttest.Write(t, program, "#!/bin/sh\n")
	hosttest.Must(t, os.Chmod(program, 0o755))
	_, text, err := factory.Systemd{}.Define(t.Context(), program)
	hosttest.Must(t, err)
	verify := func(text string) (string, error) {
		file := filepath.Join(dir, "satelle.service")
		hosttest.Write(t, file, text)
		cmd := exec.Command(analyze, "--user", "--man=no", "verify", file)
		cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+t.TempDir())
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := verify(text); err != nil {
		t.Errorf("systemd refuses the unit: %v\n%s", err, out)
	}
	if out, err := verify(strings.ReplaceAll(text, "$", "$$")); err == nil || !strings.Contains(out, "is not executable") {
		t.Errorf("systemd takes $$ in the path of a program for one $: %v\n%s", err, out)
	}
}

func TestLaunchdIsInstalledStartedAndRemoved(t *testing.T) {
	dir := hosttest.Home(t)
	s := factory.Launchd{}
	did, err := factory.InstallOn(t.Context(), s, false, "")
	hosttest.Must(t, err)
	path, _, _ := s.Define(t.Context(), "")
	if got := strings.Join(did, "|"); got != "wrote "+path+"|started the service" || !factory.Exists(filepath.Join(dir, "system", "loaded")) {
		t.Errorf("install did %s", got)
	}
	before := hosttest.Calls(dir)
	did, err = factory.InstallOn(t.Context(), s, false, "")
	hosttest.Must(t, err)
	if again := strings.TrimPrefix(hosttest.Calls(dir), before); len(did) != 0 || strings.Contains(again, "boot") || strings.Contains(again, "enable ") {
		t.Errorf("the second time it did %v:\n%s", did, again)
	}
	hosttest.Write(t, path, "another")
	hosttest.Write(t, filepath.Join(dir, "system", "disabled"), "")
	did, err = factory.InstallOn(t.Context(), s, false, "")
	hosttest.Must(t, err)
	if len(did) != 3 || did[1] != "enabled the service" || !strings.Contains(did[2], "started it as it is defined now") {
		t.Errorf("a wrong definition is mended by %v", did)
	}
	if on, runs, err := s.State(t.Context()); !on || !runs || err != nil {
		t.Errorf("after that it is enabled %v, runs %v, %v", on, runs, err)
	}
	_, err = factory.RemoveFrom(t.Context(), s)
	hosttest.Must(t, err)
	if factory.Exists(path) || factory.Exists(filepath.Join(dir, "system", "loaded")) {
		t.Error("remove left something")
	}
	if did, err := factory.RemoveFrom(t.Context(), s); len(did) != 0 || err != nil {
		t.Errorf("the second time remove did %v, %v", did, err)
	}
}

func TestLaunchdNamesTheAutomaticLogin(t *testing.T) {
	dir := hosttest.Home(t)
	name, err := factory.Username()
	hosttest.Must(t, err)
	want := "sudo sysadminctl -autologin set -userName " + name + " -password -"
	lacks, fix := factory.Launchd{}.Boot(t.Context())
	hosttest.Holds(t, lacks, "FileVault must be off")
	if fix != want {
		t.Errorf("the fix is %s", fix)
	}
	parts := factory.LookAtServiceOn(t.Context(), factory.Launchd{}, dir, true).Parts
	if parts[2].Works || parts[2].Fix != "satelle service install && "+want {
		t.Errorf("status says %+v", parts[2])
	}
	hosttest.Write(t, filepath.Join(dir, "system", "autologin"), name+"\n")
	if lacks, _ := (factory.Launchd{}).Boot(t.Context()); lacks != nil {
		t.Errorf("with the automatic login it says %v", lacks)
	}
	if said := hosttest.Calls(dir); strings.Contains(said, "sysadminctl") || strings.Contains(said, "write") {
		t.Errorf("it tried the setting:\n%s", said)
	}
}

func TestTheUnitIsWhereTheManagerLooks(t *testing.T) {
	dir := hosttest.Home(t)
	const inUnits = "systemd/user/satelle.service"
	set := filepath.Join(dir, "settings")
	known := filepath.Join(dir, ".config", "systemd", "user")
	is := func(what, want string) {
		t.Helper()
		path, text, err := factory.Systemd{}.Define(t.Context(), "/opt/satelle")
		hosttest.Must(t, err)
		if path != want {
			t.Errorf("%s: the unit is %s and not %s", what, path, want)
		}
		if os.Getenv("XDG_CONFIG_HOME") != "" && !strings.Contains(text, "\nEnvironment=\"XDG_CONFIG_HOME="+set+"\"\n") {
			t.Errorf("%s: the service is not told where the settings are:\n%s", what, text)
		}
	}
	is("nothing is set", filepath.Join(dir, ".config", inUnits))
	t.Setenv("XDG_CONFIG_HOME", set)
	is("the manager knows the setting", filepath.Join(set, inUnits))
	hosttest.Write(t, filepath.Join(dir, "system", "looks-in"), known+"\n")
	is("only the shell knows the setting", filepath.Join(known, "satelle.service"))
	_, err := factory.InstallOn(t.Context(), factory.Systemd{}, false, "")
	hosttest.Must(t, err)
	if on, runs, err := (factory.Systemd{}).State(t.Context()); !on || !runs || err != nil {
		t.Errorf("the service is enabled %v, runs %v, %v", on, runs, err)
	}
	hosttest.Write(t, filepath.Join(dir, "system", "broken"), "")
	is("the manager does not answer", filepath.Join(set, inUnits))
}

func TestTheProgramIsReadBackFromTheUnitAndThePlist(t *testing.T) {
	hosttest.Home(t)
	for _, s := range []factory.System{factory.Systemd{}, factory.Launchd{}} {
		for _, program := range []string{"/opt/satelle", `/opt/my 100% "tools" & <co>/a\b\\"c%%/satelle`} {
			_, text, err := s.Define(t.Context(), program)
			hosttest.Must(t, err)
			if got := s.Program(text); got != program {
				t.Errorf("%T: the program %s is read back as %q", s, program, got)
			}
		}
		for _, text := range []string{"", "another", "[Service]\nExecStart=/bin/false\n", "<plist><dict><key>Label</key><string>dev.satelle</string></dict></plist>"} {
			if got := s.Program(text); got != "" {
				t.Errorf("%T: the program of %q is %q", s, text, got)
			}
		}
	}
}

func TestAFailedFirstInstallLeavesNothing(t *testing.T) {
	hosttest.Home(t)
	t.Setenv("PATH", t.TempDir())
	did, err := factory.InstallOn(t.Context(), factory.Systemd{}, false, "")
	hosttest.Holds(t, err, "systemctl")
	path, _, _ := factory.Systemd{}.Define(t.Context(), "")
	if len(did) != 0 || factory.Exists(path) || factory.Exists(path+factory.Pending) {
		t.Errorf("it did %v, and left a definition %v, or a mark %v", did, factory.Exists(path), factory.Exists(path+factory.Pending))
	}
}
