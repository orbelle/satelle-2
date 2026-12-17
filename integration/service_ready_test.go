package integration

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type notifySocket struct {
	conn *net.UnixConn
	mu   sync.Mutex
	got  []string
}

func listenNotify(t *testing.T) (*notifySocket, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "notify")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	n := &notifySocket{conn: conn}
	t.Cleanup(func() { conn.Close(); os.RemoveAll(dir) })
	go func() {
		buf := make([]byte, 4096)
		for {
			k, err := conn.Read(buf)
			if err != nil {
				return
			}
			n.mu.Lock()
			n.got = append(n.got, string(buf[:k]))
			n.mu.Unlock()
		}
	}()
	return n, path
}

func (n *notifySocket) messages() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.got...)
}

func (n *notifySocket) count(msg string) int {
	c := 0
	for _, m := range n.messages() {
		if m == msg {
			c++
		}
	}
	return c
}

func TestServeSendsReadyBeforeItsFirstSweepAndAfterAReexecution_AC2(t *testing.T) {
	x := driverRepo(t, false)
	sock, path := listenNotify(t)
	x.c.env = append(x.c.env, "NOTIFY_SOCKET="+path)
	serve := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	pid := serve.cmd.Process.Pid
	log := func() string { return serve.out.String() + "\nnotify: " + strings.Join(sock.messages(), " | ") }
	within(t, 60*time.Second, "READY=1 and a sweep's WATCHDOG=1", log, func() bool { return sock.count("WATCHDOG=1") > 0 })
	if got := sock.messages(); got[0] != "READY=1" || sock.count("READY=1") != 1 {
		t.Fatalf("AC2: the first message is not the only READY=1: %q\n%s", got, serve.out.String())
	}
	if _, err := os.Stat(filepath.Join(x.project, "runtime", "serve.pid")); err != nil {
		t.Fatalf("AC2: READY=1 before serve took its runtime files: %v", err)
	}

	b, err := os.ReadFile(x.c.bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(x.c.bin+".new", append(b, []byte("\nanother build\n")...), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(x.c.bin+".new", x.c.bin); err != nil {
		t.Fatal(err)
	}
	within(t, 90*time.Second, "READY=1 again after the re-execution", log, func() bool { return sock.count("READY=1") == 2 })
	if !strings.Contains(serve.out.String(), "reload: re-executing") || serve.cmd.Process.Pid != pid || !serve.running() {
		t.Fatalf("AC2: the second READY=1 is not from the re-executed serve %d\n%s", pid, log())
	}
	msgs := sock.messages()
	second := 0
	for i, m := range msgs {
		if m == "READY=1" && i > 0 {
			second = i
		}
	}
	for _, m := range msgs[second+1:] {
		if m != "WATCHDOG=1" {
			t.Fatalf("AC2: after the second READY=1 serve sent %q", m)
		}
	}

	x.c.expect(0, x.repo, "serve", "--drain")
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, serve.out.String())
	}
}
