package serverload

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAC2AKilledLoadTestLosesItsContainers(t *testing.T) {
	const child = "LOAD_TEST_TO_KILL"
	if bin := os.Getenv(child); bin != "" {
		s, err := Start(t.Context(), bin, Production)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("stack " + s.network)
		time.Sleep(5 * time.Minute)
		return
	}
	bin := filepath.Join(t.TempDir(), "satelle-server")
	if err := Build(t.Context(), bin, "test"); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	c.Env = append(os.Environ(), child+"="+bin)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	kill := func() { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	defer func() {
		kill()
		_ = c.Wait()
	}()
	name, said := "", ""
	for lines := bufio.NewScanner(out); name == "" && lines.Scan(); {
		said += lines.Text() + "\n"
		name, _ = strings.CutPrefix(lines.Text(), "stack ")
		if name == lines.Text() {
			name = ""
		}
	}
	if name == "" {
		t.Fatalf("the load test did not start: %s", said)
	}
	containers := func() []string {
		ids, err := docker(t.Context(), "ps", "-aq", "--filter", "name="+name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(ids)
	}
	started := containers()
	defer func() {
		_ = exec.Command("docker", append([]string{"rm", "-f", "-v"}, started...)...).Run()
		_ = exec.Command("docker", "network", "rm", name).Run()
	}()
	if len(started) != 3 {
		t.Fatalf("the load test runs %d containers, want 3", len(started))
	}
	kill()
	for deadline := time.Now().Add(time.Minute); len(containers()) > 0; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("AC2: %d containers are there 60 seconds after the load test was killed", len(containers()))
		}
	}
}
