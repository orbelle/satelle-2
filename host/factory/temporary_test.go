package factory_test

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const untilOpen = "while test ! -e \"$at/open\"; do sleep 0.05; done\n"

func shortFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/var/tmp", "")
	hosttest.Must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	hosttest.Must(t, err)
	return dir
}

func thinksInMemory(t *testing.T, is bool) {
	t.Helper()
	was := factory.LiesInMemory
	factory.LiesInMemory = func(string) bool { return is }
	t.Cleanup(func() { factory.LiesInMemory = was })
}

func suits(t *testing.T, dir string) {
	t.Helper()
	for above := dir; above != filepath.Dir(above); above = filepath.Dir(above) {
		if factory.Exists(filepath.Join(above, ".git")) {
			t.Errorf("%s is in the checkout %s", dir, above)
		}
	}
	l, err := net.Listen("unix", filepath.Join(dir, strings.Repeat("n", 30)))
	if err != nil {
		t.Errorf("a socket cannot be opened: %v", err)
		return
	}
	l.Close()
}

func TestEachRunHasAnEmptyTemporaryFolderOfItsOwn(t *testing.T) {
	testutil.Beside(t)
	at := t.TempDir()
	const judged, worked = "sto_tmpjudged", "sto_tmpworked"
	holds := func(item, name string) string {
		return "#!/bin/sh\nat=" + at + " name=" + name + "\ntest \"$SATELLE_ITEM\" = " + item + " || exit 0\n" + hosttest.SaysWhere + untilOpen
	}
	m := hosttest.Alone(t, hosttest.AgentWork(
		"workflows/small.toml", strings.Replace(hosttest.NoPlace, "no_place = true\n", "no_place = true\nlimit = \"10m\"\ngates = [[\"seen\", \"read\"]]\n", 1),
		"workflows/rules.toml", hosttest.Seen+"[gates.read]\nreview = \"do\"\nagents = [\"coder\"]\n",
		"scripts/small", holds(worked, "script"),
		"scripts/look", holds(judged, "gate"),
	))
	goOn := m.Paused(judged)
	m.ServeNext(hosttest.Takes)
	ids := []string{judged, worked}
	for _, id := range ids {
		m.RaiseAt(id)
	}
	dirs := []string{hosttest.TemporaryOf(t, m.AtWork(judged)), m.WhereOf(at, "gate"), m.WhereOf(at, "script")}
	for i, dir := range dirs {
		if slices.Contains(dirs[:i], dir) {
			t.Errorf("two runs have the folder %s", dir)
		}
		holds, err := os.ReadDir(dir)
		hosttest.Must(t, err)
		info, err := os.Stat(dir)
		hosttest.Must(t, err)
		if len(holds) != 0 || info.Mode().Perm() != 0o700 {
			t.Errorf("%s holds %v and has the mode %v", dir, holds, info.Mode())
		}
		suits(t, dir)
	}
	goOn()
	hosttest.Write(t, filepath.Join(at, "open"), "")
	for _, id := range ids {
		m.Until(id+" ends", func() bool { return m.Ended(id) })
	}
}

func TestATemporaryFolderIsNeitherInACheckoutNorTooLongForASocket(t *testing.T) {
	thinksInMemory(t, false)
	w, place := hosttest.NewSmall(t), shortFolder(t)
	checkout, long := filepath.Join(place, "checkout", "in"), filepath.Join(place, strings.Repeat("l", 90))
	hosttest.Must(t, os.MkdirAll(checkout, 0o755))
	hosttest.Must(t, os.MkdirAll(long, 0o755))
	hosttest.Git(t, filepath.Dir(checkout), "init", "--quiet")
	for id, bad := range map[string]string{"sto_checkout": checkout, "sto_long": long} {
		t.Setenv("TMPDIR", bad)
		if dir := w.TemporaryOfAStep(id); strings.HasPrefix(dir, bad) {
			t.Errorf("the folder is %s", dir)
		}
	}
	t.Setenv("TMPDIR", place)
	if dir := w.TemporaryOfAStep("sto_good"); !strings.HasPrefix(dir, place) {
		t.Errorf("the folder is %s, and %s was good", dir, place)
	}
}

func TestDoctorSaysThatTemporaryFoldersAreInMemoryAndWorkGoesOn(t *testing.T) {
	m := hosttest.Alone(t, nil)
	ofServe, ofShell := shortFolder(t), shortFolder(t)
	t.Setenv("TMPDIR", ofServe)
	thinksInMemory(t, true)
	if dir := m.TemporaryOfAStep("sto_memory"); !strings.HasPrefix(dir, ofServe) {
		t.Errorf("the folder is %s", dir)
	}
	m.ServeNext(hosttest.Takes)
	t.Setenv("TMPDIR", ofShell)
	if f := m.DoctorOnTemporary(); !f.Works || !strings.Contains(f.Note, "in memory, in "+ofServe+":") {
		t.Errorf("while serve runs doctor finds %+v", f)
	}
	m.Stop()
	if f := m.DoctorOnTemporary(); !f.Works || !strings.Contains(f.Note, "in memory, in "+ofShell+":") {
		t.Errorf("without serve doctor finds %+v", f)
	}
	thinksInMemory(t, false)
	if f := m.DoctorOnTemporary(); !f.Works || f.Note != "" {
		t.Errorf("with a disk doctor finds %+v", f)
	}
}

func TestTheTemporaryFolderIsGoneHoweverTheRunEnded(t *testing.T) {
	testutil.Beside(t)
	const litters = "mkdir \"$TMPDIR/shut\" \"$TMPDIR/closed\"\necho x > \"$TMPDIR/shut/file\"\necho x > \"$TMPDIR/closed/file\"\n" +
		"chmod 0400 \"$TMPDIR/shut/file\"\nchmod 0500 \"$TMPDIR/shut\"\nchmod 0 \"$TMPDIR/closed\"\ntest -e \"$at/$name\" || {\n" + hosttest.SaysWhere + "}\n"
	says := func(verdict string) string {
		return `echo '{"type":"result","is_error":false,"structured_output":{"verdict":"` + verdict + `","reason":"so"}}'` + "\n"
	}
	for how, end := range map[string]struct{ script, agent, recorded string }{
		"passed":      {"exit 0\n", says("passed"), `"passed"`},
		"failed":      {"exit 1\n", says("failed"), `"failed"`},
		"out of time": {"exec sleep 300\n", "exec sleep 300\n", "ran out"},
	} {
		for _, kind := range []string{"script", "agent"} {
			t.Run(kind+" "+how, func(t *testing.T) {
				testutil.Beside(t)
				at := t.TempDir()
				head := "at=" + at + " name=run\n"
				limited := strings.Replace(hosttest.NoPlace, "no_place = true\n", "no_place = true\nlimit = \"5s\"\n", 1)
				files := map[string]string{"workflows/small.toml": limited, "scripts/small": "#!/bin/sh\n" + head + litters + end.script}
				if kind == "agent" {
					model := "litters-" + strings.ReplaceAll(how, " ", "-")
					hosttest.RunsAs(t, model, head+"cat > /dev/null\ntest -n \"${SATELLE_ITEM:-}\" || { "+strings.TrimSpace(says("passed"))+"; exit; }\n"+litters+end.agent)
					files = hosttest.AgentWork(factory.AgentsFile, strings.NewReplacer("model = \"coder\"", "model = \""+model+"\"", "5m", "5s").Replace(hosttest.Coder))
				}
				m, id := hosttest.Alone(t, files), "sto_litters"
				m.ServeNext(hosttest.Takes)
				m.RaiseAt(id)
				dir := m.WhereOf(at, "run")
				m.Until("the end is recorded", func() bool {
					return slices.ContainsFunc(m.Events0(), func(e ledger.Event) bool { return e.Subject == id && strings.Contains(e.Evidence, end.recorded) })
				})
				m.Until("the folder is gone", func() bool { return !factory.Exists(filepath.Dir(dir)) })
			})
		}
	}
}

func TestOnlyTheFoldersOfRunsThatAreOverAreRemovedAtAStart(t *testing.T) {
	testutil.Beside(t)
	type one struct {
		*hosttest.Member
		at, id, runs, left string
	}
	var both []one
	for _, id := range []string{"sto_tmpone", "sto_tmptwo"} {
		at := t.TempDir()
		o := one{at: at, id: id, Member: hosttest.Alone(t, map[string]string{"scripts/small": "#!/bin/sh\nat=" + at + " name=step\n" + hosttest.SaysWhere + untilOpen})}
		o.ServeNext(hosttest.Takes)
		o.RaiseAt(id)
		o.runs = o.WhereOf(at, "step")
		var err error
		o.left, err = o.Folder(o.Runtime("running", factory.OfScript+"-"+factory.NewUUID()+factory.ByKeeper))
		hosttest.Must(t, err)
		both = append(both, o)
	}
	for i, o := range both {
		o.HandsOver()
		o.ServeNext(hosttest.Takes)
		o.Until("what the killed serve left is gone", func() bool { return !factory.Exists(o.left) })
		if !factory.Exists(o.runs) {
			t.Errorf("the folder of %s is gone, and it still runs", o.id)
		}
		for _, other := range both[i+1:] {
			if !factory.Exists(other.runs) || !factory.Exists(other.left) {
				t.Errorf("a folder of the other factory is gone")
			}
		}
		hosttest.Write(t, filepath.Join(o.at, "open"), "")
		o.Once(o.id)
		if factory.Exists(filepath.Dir(o.runs)) {
			t.Errorf("the folder of %s is left when it has ended", o.id)
		}
	}
}

func TestATemporaryFolderThatCannotBeRemovedChangesNoVerdict(t *testing.T) {
	thinksInMemory(t, false)
	at, place := t.TempDir(), shortFolder(t)
	m := hosttest.Alone(t, map[string]string{"scripts/small": "#!/bin/sh\nat=" + at + " name=step\n" + hosttest.SaysWhere + untilOpen})
	t.Setenv("TMPDIR", place)
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_kept")
	dir := filepath.Dir(m.WhereOf(at, "step"))
	hosttest.Must(t, os.Chmod(place, 0o500))
	t.Cleanup(func() { os.Chmod(place, 0o700) })
	hosttest.Write(t, filepath.Join(at, "open"), "")
	m.Once("sto_kept")
	if r := m.Finished("sto_kept", "first"); len(r) != 1 || r[0].Verdict != engine.Passed {
		t.Errorf("the step ended with %+v", r)
	}
	m.Says("the temporary folder " + dir + " of a run cannot be removed: ")
	m.Says("permission denied")
	hosttest.Must(t, os.Chmod(place, 0o700))
	if !factory.Exists(dir) {
		t.Fatal("the folder is gone, and this shows nothing")
	}
	m.ServeNext(hosttest.Takes)
	testutil.Until(t, factory.Between, "the next start removes it", func() bool { return !factory.Exists(dir) }, m.Said.String)
}
