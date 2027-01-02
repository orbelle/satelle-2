package hosttest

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
	"github.com/orbelle/satelle/v2/host/factory"
)

func Virtually(t *testing.T, do func(t *testing.T)) {
	t.Helper()
	now := time.Now()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(now))
		do(t)
	})
}

func Awaits(file string) string {
	return "echo " + file + " > $TMPDIR/waits\nwhile [ ! -e " + file + " ]; do sleep 0.1; done\n"
}

func awaitsFile(c *factory.Child) bool {
	c.Mu.Lock()
	killed := c.Killed
	c.Mu.Unlock()
	if killed {
		return false
	}
	file, whole := strings.CutSuffix(readIfThere(filepath.Join(c.Scratch, factory.OwnFiles, "waits")), "\n")
	return whole && !factory.Exists(file)
}

func readIfThere(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func pausesForReal(c *factory.Child) {
	if c != nil && awaitsFile(c) {
		time.Sleep(factory.Between)
		return
	}
	pause := syscall.NsecToTimespec(int64(factory.Between))
	syscall.Nanosleep(&pause, nil)
}

func TryRLock(d *factory.Doors) bool {
	defer d.Hold()()
	if d.Alone || d.Waiting != 0 {
		return false
	}
	d.Inside++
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

func MemorySite(t *testing.T) *Site {
	t.Helper()
	m := cloudtest.NewMemory(cloudtest.Ann.Principal)
	return &Site{Stage: &cloudtest.Stage{}, T: t, Memory: m, hubs: m.Handler(), Line: "satelle test"}
}

func (s *Site) remembers(m *Member, front http.Handler, asDevice bool) {
	s.T.Helper()
	hub := answersInMemory(s.T, front)
	pages := http.NewServeMux()
	pages.HandleFunc("GET "+cloud.AddressPath, func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(cloud.Address{Hub: hub})
	})
	m.Server = answersInMemory(s.T, pages)
	as := map[bool]string{true: cloud.ByDevice, false: cloud.ByPerson}[asDevice]
	machine, err := os.Hostname()
	Must(s.T, err)
	kept, err := json.Marshal(client.SignIn{Server: m.Server, Hub: hub, Principal: cloudtest.Ann.Principal, Token: s.Memory.SignIn(cloudtest.Ann.Principal, machine, as)})
	Must(s.T, err)
	folder, err := client.Folder("sign-ins")
	Must(s.T, err)
	Write(s.T, filepath.Join(folder, url.PathEscape(m.Server)+".json"), string(kept))
}
