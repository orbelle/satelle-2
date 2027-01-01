package factory_test

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	takesTheBit = "takes-the-bit"
	goesOn      = "goes-on"
	putsItBack  = "puts-it-back"
	looksAtIt   = "looks-at-it"
)

func init() {
	if len(os.Args) != 2 {
		return
	}
	program, err := os.Executable()
	switch os.Args[1] {
	case takesTheBit:
		if err == nil {
			err = factory.Closes()
		}
		fmt.Println(takesTheBit)
		shows := factory.TakesReading(program)
		fmt.Println("taken")
		os.Stdin.Read(make([]byte, 1))
		if err == nil {
			err = syscall.Exec(program, []string{program, goesOn}, os.Environ())
		}
		shows()
	case goesOn:
		fmt.Println(goesOn)
		io.Copy(io.Discard, os.Stdin)
	case putsItBack:
		factory.Readable()
	case looksAtIt:
		err = factory.Hides(program)
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAProgramThatStartsLeavesTheHandoverOfAnotherClosed(t *testing.T) {
	testutil.Beside(t)
	if os.Getuid() == 0 {
		t.Skip("root can read every process")
	}
	own := filepath.Join(t.TempDir(), "own")
	if out, err := exec.Command("cp", os.Args[0], own).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	hosttest.Must(t, os.Chmod(own, 0o755))
	first := exec.Command(own, takesTheBit)
	in, err := first.StdinPipe()
	hosttest.Must(t, err)
	out, err := first.StdoutPipe()
	hosttest.Must(t, err)
	first.Stderr = os.Stderr
	hosttest.Must(t, first.Start())
	t.Cleanup(func() { first.Process.Kill(); first.Wait() })
	said := bufio.NewScanner(out)
	says := func(want string) {
		t.Helper()
		if !said.Scan() || said.Text() != want {
			t.Fatalf("the first program says %q, %v, and not %q", said.Text(), said.Err(), want)
		}
	}
	says(takesTheBit)
	environ := fmt.Sprintf("/proc/%d/environ", first.Process.Pid)
	over, read := make(chan struct{}), make(chan int)
	go func() {
		times := 0
		for {
			select {
			case <-over:
				read <- times
				return
			default:
			}
			if data, _ := os.ReadFile(environ); len(data) != 0 {
				times++
			}
		}
	}()
	says("taken")
	var others []*testutil.Program
	for _, does := range []string{putsItBack, looksAtIt} {
		other := testutil.Start(t, exec.Command(own, does))
		others = append(others, other)
		waits := regexp.MustCompile(fmt.Sprintf(`-> FLOCK .* %d `, other.Cmd.Process.Pid))
		testutil.Until(t, 10*time.Millisecond, does+" waits", func() bool {
			locks, err := os.ReadFile("/proc/locks")
			hosttest.Must(t, err)
			return waits.Match(locks) || other.Ended()
		}, nil)
		if other.Ended() {
			t.Errorf("%s did not wait for the program that hands over", does)
		}
	}
	if about, err := os.Stat(own); err != nil || about.Mode() != 0o355 {
		t.Errorf("before the exec the mode of the program is %v, %v", about.Mode(), err)
	}
	fmt.Fprintln(in, "go on")
	says(goesOn)
	for _, other := range others {
		if err := other.Wait(); err != nil {
			t.Errorf("%v: %s", err, other.Said())
		}
	}
	if data, err := os.ReadFile(environ); err == nil {
		t.Errorf("the environment of the program that went on can be read: %d bytes", len(data))
	}
	close(over)
	if times := <-read; times != 0 {
		t.Errorf("the environment was read %d times", times)
	}
	if about, err := os.Stat(own); err != nil || about.Mode() != 0o755 {
		t.Errorf("at the end the mode of the program is %v, %v", about.Mode(), err)
	}
	if line, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", first.Process.Pid)); err != nil || !strings.HasSuffix(string(line), "\x00"+goesOn+"\x00") {
		t.Errorf("the first program is %q, %v", line, err)
	}
	hosttest.Must(t, in.Close())
}

func TestAProgramThatItsUserCannotChangeIsNamed(t *testing.T) {
	testutil.Beside(t)
	if os.Getuid() == 0 {
		t.Skip("root can change every program")
	}
	const theirs = "/bin/sh"
	hosttest.Holds(t, factory.Hides(theirs), theirs+": operation not permitted")
	own := filepath.Join(t.TempDir(), "own")
	hosttest.Write(t, own, "a program")
	hosttest.Must(t, os.Chmod(own, 0o750))
	hosttest.Must(t, factory.Hides(own))
	if about, err := os.Stat(own); err != nil || about.Mode() != 0o750 {
		t.Errorf("its mode is %v, %v", about.Mode(), err)
	}
}
