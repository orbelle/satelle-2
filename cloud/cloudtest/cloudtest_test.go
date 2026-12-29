package cloudtest_test

import (
	"bytes"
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

func through(t *testing.T, address string, meets func(n int, from *net.TCPConn, server string)) string {
	t.Helper()
	u, err := url.Parse(address)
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
		for n := 0; ; n++ {
			from, err := front.Accept()
			if err != nil {
				return
			}
			passed.Go(func() {
				defer from.Close()
				meets(n, from.(*net.TCPConn), server)
			})
		}
	})
	u.Host = front.Addr().String()
	return u.String()
}

func pass(t *testing.T, from net.Conn, server string) (answered []byte) {
	to, err := net.Dial("tcp", server)
	if err != nil {
		t.Error(err)
		return nil
	}
	defer to.Close()
	var asks sync.WaitGroup
	asks.Go(func() {
		io.Copy(to, from)
		to.Close()
	})
	var said bytes.Buffer
	io.Copy(io.MultiWriter(from, &said), to)
	from.Close()
	asks.Wait()
	return said.Bytes()
}

func TestAConnectionOfATestThatIsResetIsMadeAgain(t *testing.T) {
	t.Parallel()
	conn := cloudtest.Connect(t, through(t, pgtest.Shared(t).Address, func(n int, from *net.TCPConn, server string) {
		if n == 0 {
			from.SetLinger(0)
			return
		}
		pass(t, from, server)
	}))
	defer conn.Close(t.Context())
	if err := conn.Ping(t.Context()); err != nil {
		t.Errorf("the connection that was made again does not answer: %v", err)
	}
}

func TestATestWaitsWhileTheDatabaseServerHasNoConnectionLeft(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	cloudtest.Exec(t, d.Owner, "ALTER ROLE "+d.ServerRole+" CONNECTION LIMIT 4")
	var held []*pgx.Conn
	for range 4 {
		held = append(held, cloudtest.Connect(t, d.Server))
	}
	leave := sync.OnceFunc(func() {
		for _, conn := range held {
			conn.Close(t.Context())
		}
	})
	d.Server = through(t, d.Server, func(_ int, from *net.TCPConn, server string) {
		if bytes.Contains(pass(t, from, server), []byte("C53300")) {
			leave()
		}
	})
	d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0)).Close()
}
