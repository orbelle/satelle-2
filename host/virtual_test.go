package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func virtually(t *testing.T, do func(t *testing.T)) {
	t.Helper()
	now := time.Now()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(now))
		do(t)
	})
}

func awaits(file string) string {
	return "echo " + file + " > $TMPDIR/waits\nwhile [ ! -e " + file + " ]; do sleep 0.1; done\n"
}

func (c *child) awaitsFile() bool {
	c.mu.Lock()
	killed := c.killed
	c.mu.Unlock()
	if killed {
		return false
	}
	file, whole := strings.CutSuffix(readIfThere(filepath.Join(c.scratch, ownFiles, "waits")), "\n")
	return whole && !exists(file)
}

func readIfThere(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func pausesForReal(c *child) {
	if c != nil && c.awaitsFile() {
		time.Sleep(between)
		return
	}
	pause := syscall.NsecToTimespec(int64(between))
	syscall.Nanosleep(&pause, nil)
}

func (d *doors) TryRLock() bool {
	defer d.hold()()
	if d.alone || d.waiting != 0 {
		return false
	}
	d.inside++
	return true
}

type network struct {
	calls chan net.Conn
	done  chan struct{}
	close func()
}

func (n *network) Accept() (net.Conn, error) {
	select {
	case c := <-n.calls:
		return c, nil
	case <-n.done:
		return nil, net.ErrClosed
	}
}

func (n *network) Close() error {
	n.close()
	return nil
}

func (n *network) Addr() net.Addr { return &net.TCPAddr{} }

func (n *network) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	near, far := net.Pipe()
	select {
	case n.calls <- far:
		return near, nil
	case <-n.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var origins atomic.Uint32

func answersInMemory(t *testing.T, by http.Handler) (origin string) {
	t.Helper()
	at := origins.Add(1)
	origin = fmt.Sprintf("http://127.1.%d.%d", at>>8, at&0xff)
	n := &network{calls: make(chan net.Conn), done: make(chan struct{})}
	n.close = sync.OnceFunc(func() { close(n.done) })
	server := &http.Server{Handler: by, ErrorLog: log.New(io.Discard, "", 0)}
	var serves sync.WaitGroup
	serves.Go(func() { server.Serve(n) })
	through := &http.Transport{DialContext: n.dial}
	back := client.Through(origin, through)
	t.Cleanup(func() {
		back()
		through.CloseIdleConnections()
		server.Close()
		serves.Wait()
	})
	return origin
}

func memorySite(t *testing.T) *site {
	t.Helper()
	m := cloudtest.NewMemory(cloudtest.Ann.Principal)
	return &site{Stage: &cloudtest.Stage{}, t: t, memory: m, hubs: m.Handler(), line: "satelle test"}
}

func (s *site) remembers(m *member, front http.Handler, asDevice bool) {
	s.t.Helper()
	hub := answersInMemory(s.t, front)
	pages := http.NewServeMux()
	pages.HandleFunc("GET "+cloud.AddressPath, func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(cloud.Address{Hub: hub})
	})
	m.server = answersInMemory(s.t, pages)
	as := map[bool]string{true: cloud.ByDevice, false: cloud.ByPerson}[asDevice]
	machine, err := os.Hostname()
	must(s.t, err)
	kept, err := json.Marshal(client.SignIn{Server: m.server, Hub: hub, Principal: cloudtest.Ann.Principal, Token: s.memory.SignIn(cloudtest.Ann.Principal, machine, as)})
	must(s.t, err)
	folder, err := client.Folder("sign-ins")
	must(s.t, err)
	write(s.t, filepath.Join(folder, url.PathEscape(m.server)+".json"), string(kept))
}
