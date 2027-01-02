package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDoctorNamesTheSettingThatLetsAServiceWeighTheDisk(t *testing.T) {
	dir := home(t)
	was := cgroupDir
	cgroupDir = t.TempDir()
	t.Cleanup(func() { cgroupDir = was })
	bin := t.TempDir()
	write(t, filepath.Join(bin, "sudo"), "#!/bin/sh\necho \"sudo $*\" >> \"$STAGE/asked\"\n")
	must(t, os.Chmod(filepath.Join(bin, "sudo"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	note := func() string {
		t.Helper()
		findings := Doctor(t.Context(), dir, "", false, anyCall)
		i := slices.IndexFunc(findings, func(f Finding) bool { return f.What == "weight" })
		if i < 0 || !findings[i].Works || findings[i].Fix != "" {
			t.Fatalf("doctor finds %+v", findings)
		}
		return findings[i].Note
	}
	const setting = "/etc/systemd/system/user@.service.d/satelle.conf"
	if said := note(); !strings.Contains(said, "is not known") || strings.Contains(said, setting) {
		t.Errorf("where the controllers cannot be read doctor says %q", said)
	}
	for _, c := range []struct{ may, of, list string }{
		{"cpu memory pids", "a weight for the disk,", "cpu memory pids io"},
		{"memory pids", "a weight for the processor and the disk,", "memory pids cpu io"},
	} {
		write(t, filepath.Join(cgroupDir, "cgroup.controllers"), c.may+"\n")
		if said := note(); !strings.Contains(said, c.of) || !strings.Contains(said, setting) || !strings.Contains(said, `[Service]\nDelegate=`+c.list+`\n`) {
			t.Errorf("with %s doctor says %q", c.may, said)
		}
	}
	_, err := install(t.Context(), systemd{}, false, GiveWayOff)
	must(t, err)
	if said := note(); !strings.Contains(said, "satelle service install --give-way on") || strings.Contains(said, setting) {
		t.Errorf("turned off doctor says %q", said)
	}
	_, err = install(t.Context(), systemd{}, false, GiveWayOn)
	must(t, err)
	write(t, filepath.Join(cgroupDir, "cgroup.controllers"), "cpu io memory pids\n")
	if said := note(); said != "" {
		t.Errorf("with every weight allowed doctor says %q", said)
	}
	if asked, err := os.ReadFile(filepath.Join(dir, "asked")); err == nil {
		t.Errorf("satelle asked for the rights of an administrator:\n%s", asked)
	}
}
