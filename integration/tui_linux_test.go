package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"golang.org/x/sys/unix"
)

// Exercise raw mode, idle refresh and the real escape sequences on an 80x12 pane.
func TestTUIPane(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	root := testutil.TempDir(t)
	c.expect(0, root, "init")
	c.confirm(root, c.run(root, true, "+++\ntitle='First'\n+++\n", "story", "new", "-"))
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer master.Close()
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 12, Col: 80}); err != nil {
		t.Fatal(err)
	}
	state := func() *unix.Termios {
		s, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := state()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, "tui")
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = root, commandEnv(t, c.env...), slave, slave, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()
	expect := func(keys, want string) {
		t.Helper()
		if _, err := master.WriteString(keys); err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for !strings.Contains(output.String(), want) {
			ready, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 4000)
			if err == unix.EINTR {
				continue
			}
			if err != nil || ready == 0 || ctx.Err() != nil {
				t.Fatalf("waiting for %q: %v; got %q", want, err, output.String())
			}
			var buf [4096]byte
			n, err := master.Read(buf[:])
			if err != nil {
				t.Fatal(err)
			}
			output.Write(buf[:n])
		}
	}
	expect("", "First")
	id := c.confirm(root, c.run(root, true, "+++\ntitle='Second'\n+++\n", "story", "new", "-"))
	expect("", "Second")
	expect("\x1b[B", "> "+id)
	expect("\r", "story.new")
	expect("\t", "No pending approvals")
	expect("m", "hub ok  mine")
	expect("q", "\x1b[?1049l")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, state()) {
		t.Fatal("terminal settings not restored")
	}
}
