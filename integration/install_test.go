package integration

import (
	"path/filepath"
	"testing"
)

func TestAPersonInstallsSatelleReplacesAnOlderOneAndUpdatesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	person := func(name string, r release) *machine {
		m := w.machine(name, r)
		m.env = append(m.env, "PATH="+m.bin+":/usr/bin:/bin")
		return m
	}
	says := func(m *machine, program, want string) {
		t.Helper()
		cmd := m.command("version")
		cmd.Path = filepath.Join(m.bin, program)
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != want+"\n" {
			t.Errorf("on %s the version of %s is %q, %v, and not %q", m.name, program, out, err, want)
		}
	}
	installs := func(m *machine) {
		t.Helper()
		cmd := fixtureCommand(t, "sh", "-c", `curl -fsSL "$SATELLE_RELEASE_BASE/latest/download/install.sh" | sh`)
		cmd.Env, cmd.Dir = m.env, m.home
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("on %s: %v\n%s", m.name, err, out)
		}
	}

	fresh := person("fresh", release{})
	installs(fresh)
	fresh.bin = filepath.Join(fresh.home, ".local", "bin")
	says(fresh, "satelle", w.newer.line)

	had := person("had", w.older)
	installs(had)
	says(had, "satelle", w.newer.line)
	says(had, "satelle.prev", w.older.line)

	updates := person("updates", w.older)
	updates.ok("update")
	says(updates, "satelle", w.newer.line)
	says(updates, "satelle.prev", w.older.line)
}
