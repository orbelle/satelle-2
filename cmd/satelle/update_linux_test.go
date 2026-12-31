package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

const notes = `#!/bin/sh
if test "$1" = serve; then
	cat /proc/$$/environ > "$STAGE/environ"
	readlink /proc/$$/cwd /proc/$$/fd/2 > "$STAGE/places"
fi
exec NEXT "$@"
`

func TestServeGoesOnAsTheNewProgramInTheSameProcessTerminalAndEnvironment(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, notes)
	w.env = append(w.env, "SATELLE_AGENT_SIGNIN_KEY=a key that serve withholds")
	s := w.terminal()
	s.cmd = w.command("serve")
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = s.pts, s.pts, s.pts
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	w.must(s.cmd.Start())
	t.Cleanup(func() { s.cmd.Process.Kill() })
	go func() {
		part := make([]byte, 4096)
		for {
			if _, err := s.ptm.Read(part); err != nil {
				return
			}
		}
	}()
	w.runsAs(older)
	about := func() string {
		dir := fmt.Sprintf("/proc/%d/", s.cmd.Process.Pid)
		stat, err := os.ReadFile(dir + "stat")
		w.must(err)
		arguments, err := os.ReadFile(dir + "cmdline")
		w.must(err)
		_, state, _ := strings.Cut(string(stat), ") ")
		_, given, _ := strings.Cut(string(arguments), "\x00")
		return strings.Join(append(strings.Fields(state)[2:5], given), "\n")
	}
	before := about()
	w.ok("update")
	w.runsAs(newer)
	if after := about(); after != before {
		t.Errorf("serve went on with\n%q\nand not with\n%q", after, before)
	}
	if got, want := w.read("environ"), strings.Join(s.cmd.Environ(), "\x00")+"\x00"; got != want {
		t.Errorf("serve went on with the environment\n%q\nand not with\n%q", got, want)
	}
	if got, want := w.read("places"), w.factory+"\n"+s.pts.Name()+"\n"; got != want {
		t.Errorf("serve went on in\n%s\nand not in\n%s", got, want)
	}
	s.press("\x03")
	s.ends()
}
