package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

// syncLog is a log the driver and the test share.
type syncLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// fakeSatelle writes an executable script at path answering "satelle
// version" with version.
func fakeSatelle(t *testing.T, path, version string) {
	t.Helper()
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte("#!/bin/sh\necho 'satelle "+version+" (schema 3)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil { // replaced as a build replaces it
		t.Fatal(err)
	}
}

// leasedStory is a ledger whose story is claimed by dev (epoch 1), and its
// clock.
func leasedStory(t *testing.T) (*factory.Factory, string, *atomic.Int64) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	clock := &atomic.Int64{}
	clock.Store(time.Now().UnixMilli())
	f.Clock = func() time.Time { return time.UnixMilli(clock.Load()) }
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
			"code": {Role: "developer", Task: "code", Worktree: true, Next: "done"},
			"done": {Terminal: true}}}}}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return p, revA, nil }); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Work", Body: "## Intent\nwork\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("dev", factory.Claim{Item: r.ID}); err != nil {
		t.Fatal(err)
	}
	return f, r.ID, clock
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// AC3: with [driver] reload = ["binary"], a running serve whose executable
// file is replaced by a different valid build re-executes itself only
// between sweeps: it verifies the replacement, waits for the in-flight
// train pass to settle without stopping the live performer session, renews
// that session's lease, writes the handover, logs the reload and execs the
// executable with its original argv and environment. The re-executed
// driver (same process ID) adopts the handed-over session: it supervises
// it and settles its lease when it ends.
func TestServeReexecutesWhenItsExecutableChanges(t *testing.T) {
	f, id, clock := leasedStory(t)
	control := t.TempDir()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-old")
	r, err := NewReloader(bin, []string{bin, "serve", "--interval", "5s"}, []string{"PATH=/usr/bin:/bin", "KEEP=1"})
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = 5 * time.Millisecond
	type call struct {
		path       string
		argv, env  []string
		trainingAt bool
	}
	var calls []call
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, Build: Build{Version: "2.0.0-old", Commit: revB}}
	r.Exec = func(path string, argv, env []string) error {
		d.mu.Lock()
		calls = append(calls, call{path, argv, env, d.training})
		d.mu.Unlock()
		return nil
	}
	// A live performer session this driver supervises.
	proc, out, err := start(t.Context(), Plan{Start: []string{"sleep", "60"}}, t.TempDir(), nil, io.Discard, noRegister)
	if err != nil || out != started {
		t.Fatalf("session start: %v %v", out, err)
	}
	defer stopGroup(context.Background(), proc.group)
	d.own = map[string]*owned{id: {epoch: 1, agent: "a", principal: "dev", session: id + "-1", redispatch: 1, proc: proc}}
	d.setSettings(kernel.Driver{Reload: []string{kernel.ReloadBinary}})
	d.training = true // a train pass is in flight
	before, _ := f.Snapshot()
	until := before.Items[id].Lease.Until

	clock.Add(100_000)
	served := make(chan error, 1)
	go func() { served <- d.Serve(t.Context(), 10*time.Millisecond) }()
	waitFor(t, "the runtime record", func() bool { _, err := ReadRuntime(control); return err == nil })
	if rt, _ := ReadRuntime(control); rt.PID != os.Getpid() || rt.Commit != revB || rt.Digest != r.Running() || rt.Path != bin {
		t.Fatalf("runtime record %+v", rt)
	}
	time.Sleep(50 * time.Millisecond) // sweeps run; nothing has changed yet
	fakeSatelle(t, bin, "2.0.0-new")
	waitFor(t, "the reload to wait for the train pass", func() bool { return strings.Contains(log.String(), "waiting for the train pass") })
	time.Sleep(50 * time.Millisecond)
	d.mu.Lock()
	early := len(calls)
	d.training = false // the train pass settles
	d.mu.Unlock()
	if early != 0 {
		t.Fatal("re-executed while the train pass was in flight")
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not re-execute\n%s", log.String())
	}
	if len(calls) != 1 || calls[0].path != bin || strings.Join(calls[0].argv, " ") != bin+" serve --interval 5s" ||
		strings.Join(calls[0].env, " ") != "PATH=/usr/bin:/bin KEEP=1" || calls[0].trainingAt {
		t.Fatalf("exec calls %+v", calls)
	}
	if groupState(proc.group) != live {
		t.Fatal("the live performer session was stopped by the reload")
	}
	s, _ := f.Snapshot()
	if l := s.Items[id].Lease; l == nil || l.Until != clock.Load()+factory.LeaseSeconds*1000 || l.Until <= until {
		t.Fatalf("the session's lease was not refreshed before the exec: %+v (was until %d)", l, until)
	}
	for _, want := range []string{"reload: its executable " + bin + " changed", "re-executing " + bin, "handing over 1 live session(s): " + id + " (epoch 1)"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
	data, err := os.ReadFile(handoverFile(control))
	if err != nil {
		t.Fatal(err)
	}
	var h handover
	if err := json.Unmarshal(data, &h); err != nil || h.PID != os.Getpid() || len(h.Sessions) != 1 ||
		h.Sessions[0].Item != id || h.Sessions[0].Group != proc.group || h.Sessions[0].Principal != "dev" {
		t.Fatalf("handover %s: %v", data, err)
	}

	// The re-executed image (same process ID) adopts the session.
	var log2 syncLog
	d2 := &Driver{Factory: f, Control: control, Log: &log2, Tick: time.Hour}
	ok, err := d2.adoptHandover(t.Context(), nil)
	if err != nil || !ok || !d2.supervising(id) {
		t.Fatalf("adopted %v %v; supervising %v\n%s", ok, err, d2.supervising(id), log2.String())
	}
	if _, err := os.Stat(handoverFile(control)); !os.IsNotExist(err) {
		t.Fatal("the handover file was kept after adoption")
	}
	stopGroup(context.Background(), proc.group) // the session ends without satelle done
	waitFor(t, "the adopted session's lapse", func() bool {
		s, _ := f.Snapshot()
		return s.Items[id].Lease == nil
	})
	d2.Wait()
	if !strings.Contains(log2.String(), "adopted session") || !strings.Contains(log2.String(), "the session ended without satelle done") {
		t.Fatalf("adoption log:\n%s", log2.String())
	}
}

// AC3, AC5: [driver] reload = ["policy"] re-executes when the applied
// restart value changes, even with the executable unchanged; reload = []
// never re-executes, whatever changes (sto_10b5dbf6 AC2: unset now reads as
// ["binary", "policy"], TestServeReloadsByDefaultUnlessOptedOut).
func TestReloadFollowsTheAppliedDriverSettings(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var logged []string
	logf := func(format string, a ...any) { logged = append(logged, format) }
	if rl := r.due(kernel.Driver{Reload: []string{"policy"}, Restart: "1"}, logf); rl != nil {
		t.Fatalf("due at the first look: %+v", rl)
	}
	if rl := r.due(kernel.Driver{Reload: []string{"policy"}, Restart: "1"}, logf); rl != nil {
		t.Fatalf("due with restart unchanged: %+v", rl)
	}
	rl := r.due(kernel.Driver{Reload: []string{"policy"}, Restart: "2"}, logf)
	if rl == nil || !strings.Contains(rl.why, `restart changed from "1" to "2"`) || rl.digest != r.Running() {
		t.Fatalf("a changed restart is not due: %+v", rl)
	}
	fakeSatelle(t, bin, "2.0.1")
	if rl := r.due(kernel.Driver{Reload: []string{}, Restart: "3"}, logf); rl != nil {
		t.Fatalf("reload = [] re-executed: %+v", rl)
	}
	if rl := r.due(kernel.Driver{Reload: []string{"binary"}}, logf); rl == nil || !strings.Contains(rl.why, "executable "+bin+" changed") {
		t.Fatalf("a changed binary is not due: %+v", rl)
	}
	if len(logged) != 0 {
		t.Fatalf("logged %v", logged)
	}
}

func truncatedELF(t *testing.T, path string) []byte {
	t.Helper()
	elf, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(elf, []byte("\x7fELF")) {
		t.Fatalf("%s is not an ELF file", path)
	}
	return elf[:16]
}

func TestReloadTruncatedReplacementCannotStartAProcessAC1(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	truncated := truncatedELF(t, self)
	if len(truncated) > 64 {
		t.Fatalf("the truncated replacement is %d bytes, room for an ELF header", len(truncated))
	}
	bin := filepath.Join(t.TempDir(), "satelle")
	if err := os.WriteFile(bin, truncated, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "version")
	err = cmd.Start()
	if err == nil {
		cmd.Wait()
		t.Fatal("the truncated replacement started a process")
	}
	if !errors.Is(err, syscall.ENOEXEC) {
		t.Fatalf("starting the truncated replacement = %v, want %v", err, syscall.ENOEXEC)
	}
}

// AC4: a replacement that is missing, not executable, truncated or fails
// the sanity probe is not executed: the verification error is logged once,
// serve keeps running its current build, and the same failing file is not
// tried again until the file on disk changes; a valid one then is.
func TestReloadRefusesABadReplacementOnce(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	running := r.Running()
	on := kernel.Driver{Reload: []string{"binary"}}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	truncated := truncatedELF(t, self)
	write := func(data []byte, mode os.FileMode) func() {
		return func() {
			tmp := bin + ".tmp"
			if err := os.WriteFile(tmp, data, mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(tmp, mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, bin); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, want string
		replace    func()
	}{
		{"missing", "missing", func() { os.Remove(bin) }},
		{"not executable", "not executable", write([]byte("#!/bin/sh\necho 'satelle 2.1.0'\n"), 0o644)},
		{"truncated AC1 AC2", `version answered ""`, write(truncated, 0o755)},
		{"empty", "is empty", write(nil, 0o755)},
		{"fails the probe", "satelle 1.9.0", write([]byte("#!/bin/sh\necho 'satelle 1.9.0'\n"), 0o755)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged []string
			logf := func(format string, a ...any) {
				line := format
				if len(a) > 0 {
					line = fmt.Sprintf(format, a...)
				}
				logged = append(logged, line)
			}
			tc.replace()
			for range 3 {
				if rl := r.due(on, logf); rl != nil {
					t.Fatalf("a bad replacement is due: %+v", rl)
				}
			}
			if len(logged) != 1 || !strings.Contains(logged[0], "fails verification") || !strings.Contains(logged[0], tc.want) ||
				!strings.Contains(logged[0], "keeps running its current build") {
				t.Fatalf("logged %q, want one verification error naming %q", logged, tc.want)
			}
			if r.Running() != running {
				t.Fatal("the running build changed")
			}
		})
	}
	fakeSatelle(t, bin, "2.1.0")
	if rl := r.due(on, func(string, ...any) {}); rl == nil {
		t.Fatal("a valid replacement after a bad one is not due")
	}

	// Through Serve: a bad replacement never reaches exec, and serve goes on
	// sweeping with its current build.
	write([]byte("#!/bin/sh\nexit 1\n"), 0o755)()
	r2, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fakeSatelle(t, bin, "2.2.0")
	r2.Probe = func(string) error { return errSentinel }
	var execs atomic.Int32
	r2.Exec = func(string, []string, []string) error { execs.Add(1); return nil }
	var log syncLog
	f, _, _ := leasedStory(t)
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, Reload: r2}
	d.setSettings(on)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if execs.Load() != 0 || strings.Count(log.String(), "fails verification") != 1 || strings.Count(log.String(), "sweep:") < 3 {
		t.Fatalf("execs %d; log:\n%s", execs.Load(), log.String())
	}
}

var errSentinel = errors.New("the probe refused it")

// appliedControl is a control repository whose committed satelle.toml ends
// with driverTable, and a ledger whose applied policy is that commit, so a
// sweep reads [driver] through policy.Load at the applied revision.
func appliedControl(t *testing.T, driverTable string) (*factory.Factory, string) {
	t.Helper()
	control := testutil.TempDir(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = control
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	toml := "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:demo.git\"\n" + driverTable
	if err := os.MkdirAll(filepath.Join(control, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, ".satelle", "satelle.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".satelle/satelle.toml")
	git("commit", "-q", "-m", "policy")
	rev := git("rev-parse", "HEAD")
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return p, rev, nil }); err != nil {
		t.Fatal(err)
	}
	return f, control
}

// AC1: with no [driver] reload key in the applied satelle.toml, serve
// re-executes between sweeps once its executable is replaced with a
// verified build, as TestServeReexecutesWhenItsExecutableChanges shows for
// a declared ["binary"]. AC2: with reload = [] it never re-executes. The
// settings come from the sweep's policy.Load at the applied revision, not
// from the test.
func TestServeReloadsByDefaultUnlessOptedOut(t *testing.T) {
	for _, c := range []struct {
		name, driver string
		reexec       bool
	}{
		{"reload unset (AC1)", "", true},
		{"[driver] without reload (AC1)", "[driver]\nmax_parallel = 1\n", true},
		{"reload = [] (AC2)", "[driver]\nreload = []\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, control := appliedControl(t, c.driver)
			bin := filepath.Join(t.TempDir(), "satelle")
			fakeSatelle(t, bin, "2.0.0-old")
			r, err := NewReloader(bin, []string{bin, "serve"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Poll = 5 * time.Millisecond
			var log syncLog
			var calls atomic.Int32
			r.Exec = func(string, []string, []string) error { calls.Add(1); return nil }
			d := &Driver{Factory: f, Control: control, Log: &log, Reload: r}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			served := make(chan error, 1)
			go func() { served <- d.Serve(ctx, 10*time.Millisecond) }()
			waitFor(t, "the applied [driver] settings", func() bool { _, ok := d.driverSettings(); return ok })
			settings, _ := d.driverSettings()
			if settings.ReloadDeclared() == c.reexec {
				t.Fatalf("settings %#v: declared %v", settings, settings.ReloadDeclared())
			}
			time.Sleep(50 * time.Millisecond) // sweeps run; nothing has changed yet
			if calls.Load() != 0 {
				t.Fatalf("re-executed before the executable changed\n%s", log.String())
			}
			fakeSatelle(t, bin, "2.0.0-new")
			if c.reexec {
				select {
				case err := <-served:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("serve did not re-execute\n%s", log.String())
				}
				if calls.Load() != 1 || !strings.Contains(log.String(), "reload: its executable "+bin+" changed") {
					t.Fatalf("exec calls %d\n%s", calls.Load(), log.String())
				}
				return
			}
			// A fixed window, not a poll: the assertion is that serve does NOT
			// re-execute over many sweeps after the change, which no condition
			// can signal.
			time.Sleep(300 * time.Millisecond)
			cancel()
			if err := <-served; err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 0 || strings.Contains(log.String(), "re-executing") {
				t.Fatalf("reload = [] re-executed (%d)\n%s", calls.Load(), log.String())
			}
		})
	}
}
