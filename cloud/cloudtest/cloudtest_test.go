package cloudtest_test

import (
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestAConnectionOfATestThatIsResetIsMadeAgain(t *testing.T) {
	t.Parallel()
	u, err := url.Parse(pgtest.Shared(t).Address)
	if err != nil {
		t.Fatal(err)
	}
	server := u.Host
	if u.Port() == "" {
		server = net.JoinHostPort(u.Hostname(), "5432")
	}
	front, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var passed sync.WaitGroup
	t.Cleanup(passed.Wait)
	t.Cleanup(func() { front.Close() })
	passed.Go(func() {
		for first := true; ; first = false {
			from, err := front.Accept()
			if err != nil {
				return
			}
			if first {
				from.(*net.TCPConn).SetLinger(0)
				from.Close()
				continue
			}
			passed.Go(func() {
				defer from.Close()
				to, err := net.Dial("tcp", server)
				if err != nil {
					t.Error(err)
					return
				}
				defer to.Close()
				passed.Go(func() {
					io.Copy(to, from)
					to.Close()
				})
				io.Copy(from, to)
			})
		}
	})
	u.Host = front.Addr().String()
	conn := cloudtest.Connect(t, u.String())
	defer conn.Close(t.Context())
	if err := conn.Ping(t.Context()); err != nil {
		t.Errorf("the connection that was made again does not answer: %v", err)
	}
}

type hearing struct {
	testing.TB
	heard func()
}

func (h hearing) Logf(format string, args ...any) {
	h.TB.Logf(format, args...)
	h.heard()
}

func TestATestWaitsWhileTheDatabaseServerHasNoConnectionLeft(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	cloudtest.Exec(t, d.Owner, "ALTER ROLE "+d.ServerRole+" CONNECTION LIMIT 4")
	var held []*pgx.Conn
	for range 4 {
		held = append(held, cloudtest.Connect(t, d.Server))
	}
	waited := false
	leave := func() {
		waited = true
		for _, conn := range held {
			conn.Close(t.Context())
		}
	}
	d.Open(hearing{t, leave}, cloudtest.Ann, log.New(io.Discard, "", 0)).Close()
	if !waited {
		t.Error("the server was opened while no connection was left")
	}
}
