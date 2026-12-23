package integration

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
)

const endsAtItsStart = "GO_TEST_ENDS_AT_ITS_START"

type hosted struct {
	i       *installed
	name    string
	url     string
	command func(args ...string) *exec.Cmd
	program *program
	ended   chan struct{}
	at      atomic.Pointer[string]
	metrics string
}

func (i *installed) hold(name string) *hosted {
	i.t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		i.t.Fatal(err)
	}
	i.t.Cleanup(func() { l.Close() })
	h := &hosted{i: i, name: name, url: "http://" + l.Addr().String()}
	go func() {
		for {
			from, err := l.Accept()
			if err != nil {
				return
			}
			if at := h.at.Load(); at != nil {
				go pass(from, *at)
			} else {
				from.Close()
			}
		}
	}()
	return h
}

func pass(from net.Conn, to string) {
	defer from.Close()
	on, err := net.Dial("tcp", to)
	if err != nil {
		return
	}
	defer on.Close()
	go func() { io.Copy(on, from); on.(*net.TCPConn).CloseWrite() }()
	io.Copy(from, on)
}

func (h *hosted) start() {
	h.i.t.Helper()
	p, ended := h.i.start(h.command("serve", "--addr", "127.0.0.1:0", "--metrics-addr", "127.0.0.1:0")), make(chan struct{})
	h.program, h.ended = p, ended
	go func() {
		p.wait()
		close(ended)
	}()
	var at []string
	h.i.until(h.name+" says where it listens", func() bool {
		h.i.t.Helper()
		h.alive()
		at = regexp.MustCompile(`requests listening on (\S+)\n(?s:.*)metrics listening on (\S+)\n`).FindStringSubmatch(p.log.String())
		return at != nil
	})
	h.metrics = at[2]
	h.at.Store(&at[1])
}

func (h *hosted) alive() {
	h.i.t.Helper()
	select {
	case <-h.ended:
		h.i.t.Fatalf("%s ended at its start: %v\n%s", h.name, h.program.wait(), h.program.log.String())
	default:
	}
}

func (h *hosted) health() (status int, said cloud.Health, err error) {
	resp, err := http.Get(h.url + cloud.HealthPath)
	if err != nil {
		return 0, said, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, said, json.NewDecoder(resp.Body).Decode(&said)
}

func (h *hosted) healthy() (said cloud.Health) {
	h.i.t.Helper()
	h.i.until(h.name+" answers", func() bool {
		h.i.t.Helper()
		h.alive()
		status, now, err := h.health()
		said = now
		return err == nil && status == http.StatusOK
	})
	if said.Name != h.name || !said.Database {
		h.i.t.Errorf("AC9: %s says it is %+v", h.url, said)
	}
	return said
}

func (h *hosted) stop() {
	h.i.t.Helper()
	h.at.Store(nil)
	h.i.stop(h.program)
}

func (h *hosted) replace() {
	h.i.t.Helper()
	was := h.program
	h.start()
	h.healthy()
	h.i.stop(was)
	if said := was.log.String(); !strings.Contains(said, "stopping: ") || strings.Contains(said, "were cut") {
		h.i.t.Errorf("%s that was replaced did not finish what it held:\n%s", h.name, said)
	}
}

func (h *hosted) report() string {
	h.i.t.Helper()
	resp, err := http.Get("http://" + h.metrics + "/metrics")
	if err != nil {
		h.i.t.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		h.i.t.Fatal(err)
	}
	return string(text)
}

func (h *hosted) kill() {
	h.at.Store(nil)
	h.program.cmd.Process.Kill()
	h.program.wait()
}

func newServices(t *testing.T) (hub, server *hosted) {
	t.Helper()
	i := install(t)
	i.db = cloudtest.Empty(t)
	return i.services(oidctest.New(t, "satelle", "provider-secret-1"))
}

func TestAC1AC2TheAddressOfAServerIsHeldFromBeforeItsStartUntilTheTestEnds(t *testing.T) {
	t.Parallel()
	hub, _ := newServices(t)
	held := func(when string) {
		t.Helper()
		if l, err := net.Listen("tcp4", strings.TrimPrefix(hub.url, "http://")); err == nil {
			l.Close()
			t.Errorf("%s another could take the address of the hub", when)
		}
	}
	unanswered := func(when string) {
		t.Helper()
		if status, _, err := hub.health(); err == nil {
			t.Errorf("%s its address answers %d", when, status)
		}
	}
	answers := func(when string) {
		t.Helper()
		if _, said, err := hub.health(); err != nil || said.Name != cloud.HubName {
			t.Errorf("%s its address says %+v: %v", when, said, err)
		}
	}
	held("AC1: before the hub starts")
	unanswered("AC1: before the hub starts")
	hub.start()
	held("AC1: while the hub runs")
	answers("AC1: while the hub runs")
	hub.stop()
	held("AC2: while the hub is stopped")
	unanswered("AC2: while the hub is stopped")
	hub.start()
	held("AC2: after the hub started again")
	answers("AC2: after the hub started again")
}

func TestAC4AServerStartsAlthoughThePortItWouldHaveGotIsTaken(t *testing.T) {
	t.Parallel()
	hub, server := newServices(t)
	for _, h := range []*hosted{server, hub} {
		h.start()
		h.healthy()
		had := []string{*h.at.Load(), h.metrics}
		h.stop()
		for _, address := range had {
			l, err := net.Listen("tcp4", address)
			if err == nil {
				defer l.Close()
			} else if !errors.Is(err, syscall.EADDRINUSE) {
				t.Fatal(err)
			}
		}
		h.start()
		h.healthy()
	}
}

func TestAServerThatEndsAtItsStart(t *testing.T) {
	if os.Getenv(endsAtItsStart) == "" {
		return
	}
	i := install(t)
	hub := i.hold(cloud.HubName)
	hub.command = i.command(cloud.HubName)
	hub.start()
}

func TestAC3AServerThatEndsAtItsStartFailsTheTestAtOnceWithWhatItSaid(t *testing.T) {
	t.Parallel()
	run := toolchainCommand(os.Args[0], "-test.run=^TestAServerThatEndsAtItsStart$", "-test.count=1")
	run.Env = append(run.Env, endsAtItsStart+"=1")
	out, err := run.CombinedOutput()
	said := string(out)
	if err == nil || !strings.Contains(said, "satelle-hub ended at its start: exit status 1") || !strings.Contains(said, "SATELLE_HUB_BASE_URL is not set") || strings.Contains(said, "it never came to this") {
		t.Errorf("AC3: a test whose server ends at its start: %v\n%s", err, said)
	}
}
