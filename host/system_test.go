package host

import (
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func home(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "a home")
	must(t, os.MkdirAll(dir, 0o755))
	t.Setenv("HOME", dir)
	t.Setenv("STAGE", dir)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("XDG_CONFIG_HOME", "")
	return dir
}

func calls(dir string) string {
	data, _ := os.ReadFile(filepath.Join(dir, "system", "calls"))
	return string(data)
}

func TestTheUnitAndThePlistHoldAPathWithSpacesAndPercent(t *testing.T) {
	dir := home(t)
	t.Setenv("SHELL", "/opt/100% \"sh\" & <co>")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	const program = "/opt/my 100% $tools/satelle"
	path, text, err := systemd{}.define(t.Context(), program)
	must(t, err)
	if path != filepath.Join(dir, "config", "systemd", "user", "satelle.service") {
		t.Errorf("the unit is %s", path)
	}
	for _, want := range []string{"\nExecStart=\"/opt/my 100%% $tools/satelle\" service run\n", "\nEnvironment=\"SHELL=/opt/100%% \\\"sh\\\" & <co>\"\n",
		"\nEnvironment=\"XDG_CONFIG_HOME=" + dir + "/config\"\n", "\nRestart=always\n", "\nWantedBy=default.target\n", "\nKillMode=mixed\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the unit does not hold %q:\n%s", want, text)
		}
	}
	path, text, err = launchd{}.define(t.Context(), program)
	must(t, err)
	if path != filepath.Join(dir, "Library", "LaunchAgents", "dev.satelle.plist") {
		t.Errorf("the plist is %s", path)
	}
	var plist struct {
		Program []string `xml:"dict>array>string"`
		Env     []string `xml:"dict>dict>string"`
	}
	must(t, xml.Unmarshal([]byte(text), &plist))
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
	if !exists(analyze) {
		t.Skip("there is no systemd-analyze here")
	}
	dir := home(t)
	program := filepath.Join(dir, "my 100% $tools ${HOME}", "satelle")
	write(t, program, "#!/bin/sh\n")
	must(t, os.Chmod(program, 0o755))
	_, text, err := systemd{}.define(t.Context(), program)
	must(t, err)
	verify := func(text string) (string, error) {
		file := filepath.Join(dir, "satelle.service")
		write(t, file, text)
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
	virtually(t, func(t *testing.T) {
		dir := home(t)
		s := launchd{}
		did, err := install(t.Context(), s, false, "")
		must(t, err)
		path, _, _ := s.define(t.Context(), "")
		if got := strings.Join(did, "|"); got != "wrote "+path+"|started the service" || !exists(filepath.Join(dir, "system", "loaded")) {
			t.Errorf("install did %s", got)
		}
		before := calls(dir)
		did, err = install(t.Context(), s, false, "")
		must(t, err)
		if again := strings.TrimPrefix(calls(dir), before); len(did) != 0 || strings.Contains(again, "boot") || strings.Contains(again, "enable ") {
			t.Errorf("the second time it did %v:\n%s", did, again)
		}
		write(t, path, "another")
		write(t, filepath.Join(dir, "system", "disabled"), "")
		did, err = install(t.Context(), s, false, "")
		must(t, err)
		if len(did) != 3 || did[1] != "enabled the service" || !strings.Contains(did[2], "started it as it is defined now") {
			t.Errorf("a wrong definition is mended by %v", did)
		}
		if on, runs, err := s.state(t.Context()); !on || !runs || err != nil {
			t.Errorf("after that it is enabled %v, runs %v, %v", on, runs, err)
		}
		_, err = remove(t.Context(), s)
		must(t, err)
		if exists(path) || exists(filepath.Join(dir, "system", "loaded")) {
			t.Error("remove left something")
		}
		if did, err := remove(t.Context(), s); len(did) != 0 || err != nil {
			t.Errorf("the second time remove did %v, %v", did, err)
		}
	})
}

func TestLaunchdNamesTheAutomaticLogin(t *testing.T) {
	dir := home(t)
	name, err := Username()
	must(t, err)
	want := "sudo sysadminctl -autologin set -userName " + name + " -password -"
	lacks, fix := launchd{}.boot(t.Context())
	holds(t, lacks, "FileVault must be off")
	if fix != want {
		t.Errorf("the fix is %s", fix)
	}
	parts := lookAtService(t.Context(), launchd{}, dir, true).Parts
	if parts[2].Works || parts[2].Fix != "satelle service install && "+want {
		t.Errorf("status says %+v", parts[2])
	}
	write(t, filepath.Join(dir, "system", "autologin"), name+"\n")
	if lacks, _ := (launchd{}).boot(t.Context()); lacks != nil {
		t.Errorf("with the automatic login it says %v", lacks)
	}
	if said := calls(dir); strings.Contains(said, "sysadminctl") || strings.Contains(said, "write") {
		t.Errorf("it tried the setting:\n%s", said)
	}
}

func TestTheUnitIsWhereTheManagerLooks(t *testing.T) {
	dir := home(t)
	const inUnits = "systemd/user/satelle.service"
	set := filepath.Join(dir, "settings")
	known := filepath.Join(dir, ".config", "systemd", "user")
	is := func(what, want string) {
		t.Helper()
		path, text, err := systemd{}.define(t.Context(), "/opt/satelle")
		must(t, err)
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
	write(t, filepath.Join(dir, "system", "looks-in"), known+"\n")
	is("only the shell knows the setting", filepath.Join(known, "satelle.service"))
	_, err := install(t.Context(), systemd{}, false, "")
	must(t, err)
	if on, runs, err := (systemd{}).state(t.Context()); !on || !runs || err != nil {
		t.Errorf("the service is enabled %v, runs %v, %v", on, runs, err)
	}
	write(t, filepath.Join(dir, "system", "broken"), "")
	is("the manager does not answer", filepath.Join(set, inUnits))
}

func TestTheProgramIsReadBackFromTheUnitAndThePlist(t *testing.T) {
	home(t)
	for _, s := range []system{systemd{}, launchd{}} {
		for _, program := range []string{"/opt/satelle", `/opt/my 100% "tools" & <co>/a\b\\"c%%/satelle`} {
			_, text, err := s.define(t.Context(), program)
			must(t, err)
			if got := s.program(text); got != program {
				t.Errorf("%T: the program %s is read back as %q", s, program, got)
			}
		}
		for _, text := range []string{"", "another", "[Service]\nExecStart=/bin/false\n", "<plist><dict><key>Label</key><string>dev.satelle</string></dict></plist>"} {
			if got := s.program(text); got != "" {
				t.Errorf("%T: the program of %q is %q", s, text, got)
			}
		}
	}
}

func TestAFailedFirstInstallLeavesNothing(t *testing.T) {
	home(t)
	t.Setenv("PATH", t.TempDir())
	did, err := install(t.Context(), systemd{}, false, "")
	holds(t, err, "systemctl")
	path, _, _ := systemd{}.define(t.Context(), "")
	if len(did) != 0 || exists(path) || exists(path+pending) {
		t.Errorf("it did %v, and left a definition %v, or a mark %v", did, exists(path), exists(path+pending))
	}
}
