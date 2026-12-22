package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestAC2ServeGoesOnAsTheNewProgramInTheSameProcessTerminalAndEnvironment(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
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
		environ, err := os.ReadFile(dir + "environ")
		w.must(err)
		arguments, err := os.ReadFile(dir + "cmdline")
		w.must(err)
		folder, err := os.Readlink(dir + "cwd")
		w.must(err)
		terminal, err := os.Readlink(dir + "fd/2")
		w.must(err)
		_, state, _ := strings.Cut(string(stat), ") ")
		return strings.Join(append(strings.Fields(state)[2:5], string(environ), string(arguments), folder, terminal), "\n")
	}
	before := about()
	if !strings.Contains(before, "SATELLE_AGENT_SIGNIN_KEY=a key") {
		t.Fatalf("serve began with\n%s", before)
	}
	w.ok("update")
	w.runsAs(newer)
	if after := about(); after != before {
		t.Errorf("serve went on with\n%q\nand not with\n%q", after, before)
	}
	s.press("\x03")
	s.ends()
}
