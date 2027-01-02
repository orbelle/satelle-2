package host

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

var (
	saysWhere = "printf %s \"$TMPDIR\" > \"$at/part-$name\"\nmv \"$at/part-$name\" \"$at/$name\"\n"
	untilOpen = awaits("$at/open")
)

func shortFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/var/tmp", "")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	must(t, err)
	return dir
}

func thinksInMemory(t *testing.T, is bool) {
	t.Helper()
	was := liesInMemory
	liesInMemory = func(string) bool { return is }
	t.Cleanup(func() { liesInMemory = was })
}

func temporaryOf(t *testing.T, pid int) string {
	t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	must(t, err)
	for _, e := range strings.Split(string(data), "\x00") {
		if dir, ok := strings.CutPrefix(e, "TMPDIR="); ok {
			return dir
		}
	}
	t.Fatalf("%d has no TMPDIR", pid)
	return ""
}

func (m *member) whereOf(at, name string) string {
	m.t.Helper()
	m.until(name+" runs", func() bool { return exists(filepath.Join(at, name)) })
	return read(m.t, at, name)
}

func suits(t *testing.T, dir string) {
	t.Helper()
	for above := dir; above != filepath.Dir(above); above = filepath.Dir(above) {
		if exists(filepath.Join(above, ".git")) {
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
	t.Parallel()
	virtually(t, func(t *testing.T) {
		at := t.TempDir()
		const judged, worked = "sto_tmpjudged", "sto_tmpworked"
		holds := func(item, name string) string {
			return "#!/bin/sh\nat=" + at + " name=" + name + "\ntest \"$SATELLE_ITEM\" = " + item + " || exit 0\n" + saysWhere + untilOpen
		}
		m := alone(t, agentWork(
			"workflows/small.toml", strings.Replace(noPlace, "no_place = true\n", "no_place = true\nlimit = \"10m\"\ngates = [[\"seen\", \"read\"]]\n", 1),
			"workflows/rules.toml", seen+"[gates.read]\nreview = \"do\"\nagents = [\"coder\"]\n",
			"scripts/small", holds(worked, "script"),
			"scripts/look", holds(judged, "gate"),
		))
		goOn := m.paused(judged)
		m.serveNext(takes)
		ids := []string{judged, worked}
		for _, id := range ids {
			m.raise(id)
		}
		dirs := []string{temporaryOf(t, m.atWork(judged)), m.whereOf(at, "gate"), m.whereOf(at, "script")}
		for i, dir := range dirs {
			if slices.Contains(dirs[:i], dir) {
				t.Errorf("two runs have the folder %s", dir)
			}
			holds, err := os.ReadDir(dir)
			must(t, err)
			info, err := os.Stat(dir)
			must(t, err)
			if len(holds) != 0 || info.Mode().Perm() != 0o700 {
				t.Errorf("%s holds %v and has the mode %v", dir, holds, info.Mode())
			}
			suits(t, dir)
		}
		goOn()
		write(t, filepath.Join(at, "open"), "")
		for _, id := range ids {
			m.until(id+" ends", func() bool { return m.ended(id) })
		}
	})
}

func (w *trial) temporaryOfAStep(id string) (dir string) {
	w.t.Helper()
	at := w.t.TempDir()
	w.put(map[string]string{"scripts/small": "#!/bin/sh\nat=" + at + " name=step\n" + saysWhere + "test -d \"$TMPDIR\"\n"})
	w.story(id, "child")
	w.does(id, func(ctx context.Context, a engine.Action) (engine.Report, error) {
		r, err := w.command(ctx, a)
		if r.Verdict != engine.Passed {
			w.t.Errorf("the step is %s: %s, %v", r.Verdict, r.Reason, err)
		}
		return r, err
	})
	return read(w.t, at, "step")
}

func TestATemporaryFolderIsNeitherInACheckoutNorTooLongForASocket(t *testing.T) {
	virtually(t, func(t *testing.T) {
		thinksInMemory(t, false)
		w, place := newSmall(t), shortFolder(t)
		checkout, long := filepath.Join(place, "checkout", "in"), filepath.Join(place, strings.Repeat("l", 90))
		must(t, os.MkdirAll(checkout, 0o755))
		must(t, os.MkdirAll(long, 0o755))
		git(t, filepath.Dir(checkout), "init", "--quiet")
		for id, bad := range map[string]string{"sto_checkout": checkout, "sto_long": long} {
			t.Setenv("TMPDIR", bad)
			if dir := w.temporaryOfAStep(id); strings.HasPrefix(dir, bad) {
				t.Errorf("the folder is %s", dir)
			}
		}
		t.Setenv("TMPDIR", place)
		if dir := w.temporaryOfAStep("sto_good"); !strings.HasPrefix(dir, place) {
			t.Errorf("the folder is %s, and %s was good", dir, place)
		}
	})
}

func (w *trial) doctorOnTemporary() Finding {
	w.t.Helper()
	findings := Doctor(w.t.Context(), w.Root, "dev", false)
	i := slices.IndexFunc(findings, func(f Finding) bool { return f.What == "temporary folder" })
	if i < 0 {
		w.t.Fatalf("doctor finds %+v", findings)
	}
	return findings[i]
}

func TestDoctorSaysThatTemporaryFoldersAreInMemoryAndWorkGoesOn(t *testing.T) {
	virtually(t, func(t *testing.T) {
		m := alone(t, nil)
		ofServe, ofShell := shortFolder(t), shortFolder(t)
		t.Setenv("TMPDIR", ofServe)
		thinksInMemory(t, true)
		if dir := m.temporaryOfAStep("sto_memory"); !strings.HasPrefix(dir, ofServe) {
			t.Errorf("the folder is %s", dir)
		}
		m.serveNext(takes)
		t.Setenv("TMPDIR", ofShell)
		if f := m.doctorOnTemporary(); !f.Works || !strings.Contains(f.Note, "in memory, in "+ofServe+":") {
			t.Errorf("while serve runs doctor finds %+v", f)
		}
		m.stop()
		if f := m.doctorOnTemporary(); !f.Works || !strings.Contains(f.Note, "in memory, in "+ofShell+":") {
			t.Errorf("without serve doctor finds %+v", f)
		}
		thinksInMemory(t, false)
		if f := m.doctorOnTemporary(); !f.Works || f.Note != "" {
			t.Errorf("with a disk doctor finds %+v", f)
		}
	})
}

func TestTheTemporaryFolderIsGoneHoweverTheRunEnded(t *testing.T) {
	t.Parallel()
	litters := "mkdir \"$TMPDIR/shut\" \"$TMPDIR/closed\"\necho x > \"$TMPDIR/shut/file\"\necho x > \"$TMPDIR/closed/file\"\n" +
		"chmod 0400 \"$TMPDIR/shut/file\"\nchmod 0500 \"$TMPDIR/shut\"\nchmod 0 \"$TMPDIR/closed\"\ntest -e \"$at/$name\" || {\n" + saysWhere + "}\n"
	says := func(verdict string) string {
		return `echo '{"type":"result","is_error":false,"structured_output":{"verdict":"` + verdict + `","reason":"so"}}'` + "\n"
	}
	for how, end := range map[string]struct{ script, agent, recorded string }{
		"passed":      {"exit 0\n", says("passed"), `"passed"`},
		"failed":      {"exit 1\n", says("failed"), `"failed"`},
		"out of time": {hangs, hangs, "ran out"},
	} {
		for _, kind := range []string{"script", "agent"} {
			t.Run(kind+" "+how, func(t *testing.T) {
				t.Parallel()
				virtually(t, func(t *testing.T) {
					at := t.TempDir()
					head := "at=" + at + " name=run\n"
					limited := strings.Replace(noPlace, "no_place = true\n", "no_place = true\nlimit = \"5s\"\n", 1)
					files := map[string]string{"workflows/small.toml": limited, "scripts/small": "#!/bin/sh\n" + head + litters + end.script}
					if kind == "agent" {
						model := "litters-" + strings.ReplaceAll(how, " ", "-")
						runsAs(t, model, head+"cat > /dev/null\ntest -n \"${SATELLE_ITEM:-}\" || { "+strings.TrimSpace(says("passed"))+"; exit; }\n"+litters+end.agent)
						files = agentWork(agentsFile, strings.NewReplacer("model = \"coder\"", "model = \""+model+"\"", "5m", "5s").Replace(coder))
					}
					m, id := alone(t, files), "sto_litters"
					m.serveNext(takes)
					m.raise(id)
					dir := m.whereOf(at, "run")
					m.until("the end is recorded", func() bool {
						return slices.ContainsFunc(m.events0(), func(e ledger.Event) bool { return e.Subject == id && strings.Contains(e.Evidence, end.recorded) })
					})
					m.until("the folder is gone", func() bool { return !exists(filepath.Dir(dir)) })
				})
			})
		}
	}
}

func TestOnlyTheFoldersOfRunsThatAreOverAreRemovedAtAStart(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		type one struct {
			*member
			at, id, runs, left string
		}
		var both []one
		for _, id := range []string{"sto_tmpone", "sto_tmptwo"} {
			at := t.TempDir()
			o := one{at: at, id: id, member: alone(t, map[string]string{"scripts/small": "#!/bin/sh\nat=" + at + " name=step\n" + saysWhere + untilOpen})}
			o.serveNext(takes)
			o.raise(id)
			o.runs = o.whereOf(at, "step")
			var err error
			o.left, err = o.folder(o.runtime("running", ofScript+"-"+newUUID()+byKeeper))
			must(t, err)
			both = append(both, o)
		}
		for i, o := range both {
			o.handsOver()
			o.serveNext(takes)
			o.until("what the killed serve left is gone", func() bool { return !exists(o.left) })
			if !exists(o.runs) {
				t.Errorf("the folder of %s is gone, and it still runs", o.id)
			}
			for _, other := range both[i+1:] {
				if !exists(other.runs) || !exists(other.left) {
					t.Errorf("a folder of the other factory is gone")
				}
			}
			write(t, filepath.Join(o.at, "open"), "")
			o.once(o.id)
			if exists(filepath.Dir(o.runs)) {
				t.Errorf("the folder of %s is left when it has ended", o.id)
			}
		}
	})
}

func TestATemporaryFolderThatCannotBeRemovedChangesNoVerdict(t *testing.T) {
	virtually(t, func(t *testing.T) {
		thinksInMemory(t, false)
		at, place := t.TempDir(), shortFolder(t)
		m := alone(t, map[string]string{"scripts/small": "#!/bin/sh\nat=" + at + " name=step\n" + saysWhere + untilOpen})
		t.Setenv("TMPDIR", place)
		m.serveNext(takes)
		m.raise("sto_kept")
		dir := filepath.Dir(m.whereOf(at, "step"))
		must(t, os.Chmod(place, 0o500))
		t.Cleanup(func() { os.Chmod(place, 0o700) })
		write(t, filepath.Join(at, "open"), "")
		m.once("sto_kept")
		if r := m.finished("sto_kept", "first"); len(r) != 1 || r[0].Verdict != engine.Passed {
			t.Errorf("the step ended with %+v", r)
		}
		m.says("the temporary folder " + dir + " of a run cannot be removed: ")
		m.says("permission denied")
		must(t, os.Chmod(place, 0o700))
		if !exists(dir) {
			t.Fatal("the folder is gone, and this shows nothing")
		}
		m.serveNext(takes)
		testutil.Until(t, between, "the next start removes it", func() bool { return !exists(dir) }, m.said.String)
	})
}
