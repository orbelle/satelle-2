package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const cgroups = "/sys/fs/cgroup"

func managed(args ...string) (string, error) {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

func managerGroup(controller string) string {
	group, err := managed("show", "--property=ControlGroup", "--value")
	may, unread := os.ReadFile(filepath.Join(cgroups, group, "cgroup.controllers"))
	if err != nil || unread != nil || !slices.Contains(strings.Fields(string(may)), controller) {
		return ""
	}
	return group
}

func (w *world) ofManager(name string, options []string, env []string, args ...string) *exec.Cmd {
	w.t.Helper()
	w.t.Cleanup(func() { managed("stop", name) })
	run := append([]string{"--user", "--quiet", "--collect", "--unit=" + name, "--working-directory=" + w.factory}, options...)
	run = append(append(run, "env", "-i"), env...)
	cmd := exec.Command("systemd-run", append(append(run, w.program), args...)...)
	cmd.Dir = w.factory
	return cmd
}

func (w *world) startedBy(cmd *exec.Cmd) {
	w.t.Helper()
	log, err := os.OpenFile(filepath.Join(w.stage, "serve.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	w.must(err)
	cmd.Stderr = log
	w.must(cmd.Start())
	w.serving, w.log = cmd, log
}

func ofTest(what string) string {
	return fmt.Sprintf("satelle-test-%d-%d-%s", os.Getpid(), time.Now().UnixNano(), what)
}

func (w *world) startAsService(name string) {
	w.t.Helper()
	unit, err := os.ReadFile(w.unit())
	w.must(err)
	_, section, _ := strings.Cut(string(unit), "[Service]\n")
	section, _, _ = strings.Cut(section, "\n[")
	env := []string{"HOME=" + w.stage, "STAGE=" + w.stage, "PATH=" + testutil.SystemPath(), "SHELL=" + filepath.Join(w.stage, "shell")}
	env = append(env, slices.DeleteFunc(os.Environ(), func(e string) bool { return !strings.HasPrefix(e, "GO_TEST_REAP=") })...)
	var options []string
	for _, line := range strings.Split(strings.TrimSpace(section), "\n") {
		if key, _, _ := strings.Cut(line, "="); key != "Environment" && key != "ExecStart" && !strings.HasPrefix(key, "Restart") {
			options = append(options, "--property="+line)
		}
	}
	options = append(options, "--property=StandardError=append:"+filepath.Join(w.stage, "serve.log"))
	if out, err := w.ofManager(name, options, env, "service", "run").CombinedOutput(); err != nil {
		w.t.Fatalf("systemd does not start the service: %v\n%s", err, out)
	}
}

func (w *world) startByHand(name string) { w.startWith(name, "busctl") }

func (w *world) startWith(name string, programs ...string) {
	w.t.Helper()
	bin := filepath.Join(w.stage, "bus")
	w.must(os.Mkdir(bin, 0o755))
	for _, program := range programs {
		real, err := exec.LookPath(program)
		w.must(err)
		w.must(os.Symlink(real, filepath.Join(bin, program)))
	}
	env := append(slices.Clone(w.env), "PATH="+bin+":"+w.read("path"))
	for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value, is := os.LookupEnv(name); is {
			env = append(env, name+"="+value)
		}
	}
	w.startedBy(w.ofManager(name, []string{"--scope", "--property=CPUWeight=100"}, env, "serve"))
	own := fmt.Sprintf("satelle-serve-%d.scope", w.serving.Process.Pid)
	w.t.Cleanup(func() { managed("stop", own) })
}

func TestWhatAnAgentStartsHasALowerWeightThanTheOtherProgramsOfTheUser(t *testing.T) {
	t.Parallel()
	manager := managerGroup("cpu")
	if manager == "" {
		t.Skip("no systemd of the user shares the processor by weight here")
	}
	starts := map[string]func(*world, string){"service": (*world).startAsService, "scope": (*world).startByHand}
	for kind, start := range starts {
		for _, way := range []string{"on", "off"} {
			t.Run(kind+" "+way, func(t *testing.T) {
				t.Parallel()
				w := newWorld(t)
				f := w.small("small", oneAgent)
				f.ok("apply")
				bin := filepath.Join(w.stage, "bin")
				f.script(filepath.Join(bin, "claude"), works+`setsid sh -c 'cat /proc/self/cgroup > "$STAGE/part"
mv "$STAGE/part" "$STAGE/group"
while test ! -e "$STAGE/open"; do sleep 0.1; done' &
wait
`+passes)
				path := bin + ":" + w.shellPath()
				f.shell(path)
				f.env = append(slices.Clone(f.env), "PATH="+path)
				if way == "off" || kind == "service" {
					f.ok("service", "install", "--give-way", way)
				}
				name := ofTest(way) + "." + kind
				start(f, name)
				id := f.story("One", "a text", "")
				f.until("the agent has started a process", func() bool { return w.read("group") != "" })
				_, group, _ := strings.Cut(strings.TrimSpace(w.read("group")), "::")
				of := func(name string) string {
					data, err := os.ReadFile(filepath.Join(cgroups, group, name))
					if err != nil && !os.IsNotExist(err) {
						t.Error(err)
					}
					return strings.TrimSpace(string(data))
				}
				other, err := os.ReadFile(filepath.Join(cgroups, manager, "app.slice", "cpu.weight"))
				f.must(err)
				others, err := strconv.Atoi(strings.TrimSpace(string(other)))
				f.must(err)
				weight, err := strconv.Atoi(of("cpu.weight"))
				f.must(err)
				disk, err := managed("show", filepath.Base(group), "--property=IOWeight", "--value")
				f.must(err)
				if way == "on" {
					if weight >= others || filepath.Dir(group) != manager {
						t.Errorf("%s has the weight %d, and the other programs have %d in %s", group, weight, others, manager)
					}
					if disk != "10" || of("io.weight") != "" && of("io.weight") != "default 10" {
						t.Errorf("the weight for the disk is %s, and the kernel has %q", disk, of("io.weight"))
					}
				} else if weight != 100 || filepath.Base(group) != name || disk == "10" {
					t.Errorf("turned off, %s has the weight %d, and %s for the disk", group, weight, disk)
				}
				for _, limit := range []string{"cpu.max", "memory.max", "memory.high", "io.max"} {
					if is := of(limit); is != "" && !strings.HasPrefix(is, "max") {
						t.Errorf("%s has a limit: %s is %s", group, limit, is)
					}
				}
				f.write(filepath.Join(w.stage, "open"), "")
				f.end(id)
			})
		}
	}
}

func TestAServeByHandWorksWhereItCannotGiveWay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f := w.small("small", oneCommand)
	f.ok("apply")
	cmd := f.command("serve")
	if managerGroup("cpu") != "" {
		cmd = f.ofManager(ofTest("alone")+".scope", []string{"--scope"}, f.env, "serve")
	}
	f.startedBy(cmd)
	f.end(f.story("One", "a text", ""))
	f.stop()
	said := w.read("serve.log")
	if strings.Count(said, "does not give way") != 1 || strings.Count(said, "Failed to connect to bus") != 1 {
		t.Errorf("serve says:\n%s", said)
	}
}
