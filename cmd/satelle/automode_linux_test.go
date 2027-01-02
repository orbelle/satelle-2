package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	settingsFile = ".claude/settings.json"
	recordFile   = ".config/satelle/automode/claude.json"
	askedFor     = "[permits]\nweather = \"Reading the weather service is allowed.\"\ntides = \"Reading the tide tables is allowed.\"\n\n[people]"
	personal     = `{"autoMode":{"allow":["$defaults","Mine is allowed."],"hard_deny":["Never delete."]}}`
)

func (w *world) answers(keys string) string {
	w.t.Helper()
	return w.talks([]string{"claude", "install", "automode"}, "Type yes", keys)
}

func (w *world) talks(args []string, askedAndTyped ...string) string {
	w.t.Helper()
	s := w.terminal()
	s.cmd = w.command(args...)
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = s.pts, s.pts, s.pts
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	w.must(s.cmd.Start())
	w.t.Cleanup(func() { s.cmd.Process.Kill() })
	out := make(chan string)
	go func() {
		part := make([]byte, 4096)
		for {
			n, err := s.ptm.Read(part)
			if err != nil {
				return
			}
			out <- string(part[:n])
		}
	}()
	ended := make(chan error, 1)
	go func() { ended <- s.cmd.Wait() }()
	late := time.After(testutil.Patience)
	said, at := "", 0
	for {
		select {
		case text := <-out:
			said += text
			if len(askedAndTyped) != 0 && strings.Contains(said[at:], askedAndTyped[0]) {
				at = len(said)
				s.press(askedAndTyped[1])
				askedAndTyped = askedAndTyped[2:]
			}
		case err := <-ended:
			w.must(err)
			s.pts.WriteString("\x00")
			for !strings.Contains(said, "\x00") {
				said += <-out
			}
			return strings.ReplaceAll(said, "\r", "")
		case <-late:
			w.t.Fatalf("the command does not end:\n%s", said)
		}
	}
}

func (w *world) holds(text string, all ...string) {
	w.t.Helper()
	for _, want := range all {
		if !strings.Contains(text, want) {
			w.t.Errorf("%q is not in\n%s", want, text)
		}
	}
}

func (w *world) copies() []string {
	files, _ := filepath.Glob(filepath.Join(w.stage, settingsFile+".before-*"))
	return files
}

func (w *world) asks(from, to string) {
	w.t.Helper()
	w.edit("satelle.toml", from, to)
	w.commit(w.factory, "Ask for something else")
	w.ok("apply")
}

func TestAPersonSeesEachAutoModeEntryAndNothingChangesBeforeTheYes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[people]", askedFor)
	path := filepath.Join(w.stage, settingsFile)
	w.write(path, personal)
	for _, no := range []string{"no\n", "\n", "\x03", "\x04"} {
		w.holds(w.answers(no), path, "add        Reading the weather service is allowed.", "add        Reading the tide tables is allowed.", "nothing is changed")
		if now := w.read(settingsFile); now != personal || len(w.copies()) != 0 || w.read(recordFile) != "" {
			t.Fatalf("%q changed something: %s %q %s", no, now, w.copies(), w.read(recordFile))
		}
	}
	said := w.answers("yes\n")
	copies := w.copies()
	if len(copies) != 1 {
		t.Fatalf("the copies are %q", copies)
	}
	w.holds(said, copies[0], "installed")
	if old, err := os.ReadFile(copies[0]); err != nil || string(old) != personal {
		t.Errorf("the copy holds %s: %v", old, err)
	}
	w.holds(w.read(settingsFile), "Mine is allowed.", "Never delete.", "Reading the weather service is allowed.", "Reading the tide tables is allowed.")

	w.asks("weather = \"Reading the weather service is allowed.\"\ntides = \"Reading the tide tables is allowed.\"", "weather = \"Reading the wind is allowed.\"")
	w.holds(w.answers("yes\n"), "change     Reading the weather service is allowed.\n      to     Reading the wind is allowed.", "take away  Reading the tide tables is allowed.")
	now := w.read(settingsFile)
	w.holds(now, "$defaults", "Mine is allowed.", "Never delete.", "Reading the wind is allowed.")
	if strings.Contains(now, "weather") || strings.Contains(now, "tide") {
		t.Errorf("what is no longer asked for is still there: %s", now)
	}
}

func TestAutoModeIsInstalledOnlyByAPersonAtATerminal(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[people]", askedFor)
	w.write(filepath.Join(w.stage, settingsFile), personal)
	install := []string{"claude", "install", "automode"}
	env := w.env
	for mark, want := range map[string]string{
		"CLAUDECODE=1":       "only a person says yes to it",
		"SATELLE_SESSION=s":  "this is an agent's session",
		"SATELLE_GATE=g":     "this is the script of a gate",
		"SATELLE_ITEM=sto_1": "this is a script that Satelle runs",
	} {
		w.env = append(slices.Clone(env), mark)
		if out, err := w.inPerson(install...); err == nil || !strings.Contains(out, want) {
			t.Errorf("%s: %v %s", mark, err, out)
		}
	}
	w.env = env
	s := w.terminal()
	for _, half := range []string{"in", "out", "none"} {
		cmd := w.command(install...)
		var fault strings.Builder
		cmd.Stderr = &fault
		if half == "in" {
			cmd.Stdin = s.pts
		}
		if half == "out" {
			cmd.Stdout = s.pts
		}
		if err := cmd.Run(); err == nil || !strings.Contains(fault.String(), "it is for a person at a terminal") {
			t.Errorf("with a terminal for %s: %v %s", half, err, fault.String())
		}
	}
	for _, more := range [][]string{{"--yes"}, {"yes"}} {
		if out, err := w.inPerson(append(slices.Clone(install), more...)...); err == nil || !strings.Contains(out, "satelle COMMAND") {
			t.Errorf("%q: %v %s", more, err, out)
		}
	}
	if now := w.read(settingsFile); now != personal || w.read(recordFile) != "" {
		t.Errorf("something changed: %s %s", now, w.read(recordFile))
	}
}

func TestDoctorSaysWhenAutoModeDiffersFromWhatTheFactoryAsksFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	finds := func() *host.Finding {
		t.Helper()
		settings, record := w.read(settingsFile), w.read(recordFile)
		out, _ := w.run("doctor", "--json")
		out, _, _ = strings.Cut(out, "\nsatelle:")
		var found []host.Finding
		w.must(json.Unmarshal([]byte(out), &found))
		if w.read(settingsFile) != settings || w.read(recordFile) != record {
			t.Error("doctor changed the settings or the record")
		}
		if i := slices.IndexFunc(found, func(f host.Finding) bool { return f.What == "auto mode of claude" }); i >= 0 {
			return &found[i]
		}
		return nil
	}
	faulty := func(fault, fix string) {
		t.Helper()
		if f := finds(); f == nil || f.Works || !strings.Contains(f.Fault, fault) || !strings.HasPrefix(f.Fix, fix) {
			t.Fatalf("doctor finds %+v, and not %q with %q", f, fault, fix)
		}
	}
	works := func() {
		t.Helper()
		if f := finds(); f == nil || !f.Works {
			t.Fatalf("doctor finds %+v", f)
		}
	}
	const install = "satelle claude install automode"
	settings, record := filepath.Join(w.stage, settingsFile), filepath.Join(w.stage, recordFile)

	if f := finds(); f != nil || w.read(settingsFile) != "" {
		t.Fatalf("a factory that asks for nothing has %+v and %s", f, w.read(settingsFile))
	}
	w.asks("[people]", askedFor)
	faulty("entries to add: 3, to change: 0, to take away: 0", install)
	w.talks(strings.Fields(finds().Fix)[1:], "Type yes", "yes\n")
	works()
	w.asks("the weather service", "the wind")
	faulty("entries to add: 0, to change: 1, to take away: 0", install)
	w.answers("yes\n")
	works()
	whole := w.read(settingsFile)
	w.write(settings, strings.Replace(whole, "Reading the wind", "Hearing the wind", 1))
	faulty("entries to add: 1", install)
	w.write(settings, whole[:len(whole)/2])
	faulty(settings, "$EDITOR "+settings)
	w.write(filepath.Join(w.stage, "whole"), whole)
	w.script(filepath.Join(w.stage, "editor"), "cp \"$STAGE/whole\" \"$1\"")
	w.env = append(w.env, "EDITOR="+filepath.Join(w.stage, "editor"))
	w.mends("auto mode of claude", nil)
	works()
	w.write(record, "{half")
	faulty(record, "mv "+record+" "+record+".old")
	w.mends("auto mode of claude", nil)
	works()
	env := slices.Clone(w.env)
	w.env = append(w.env, "XDG_CONFIG_HOME="+filepath.Join(w.factory, "settings"))
	w.mends("auto mode of claude", []string{"FOLDER", "STAGE/.config"})
	w.env = slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, "HOME=") })
	w.mends("auto mode of claude", []string{"FOLDER", "STAGE"})
}
