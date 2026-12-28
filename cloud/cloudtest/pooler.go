package cloudtest

import (
	"context"
	"net"
	"net/url"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

const poolerHolds = 3

type pooler struct {
	address string
	idle    chan *pgconn.HijackedConn
}

func Pooled(t testing.TB, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	must(t, err)
	p := &pooler{address: address, idle: make(chan *pgconn.HijackedConn, poolerHolds)}
	for range poolerHolds {
		held, err := p.connect()
		must(t, err)
		p.idle <- held
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var mu sync.Mutex
	var clients []net.Conn
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			clients = append(clients, conn)
			mu.Unlock()
			serving.Go(func() {
				defer conn.Close()
				p.serve(conn)
			})
		}
	})
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, conn := range clients {
			conn.Close()
		}
		mu.Unlock()
		serving.Wait()
		for range len(p.idle) {
			(<-p.idle).Conn.Close()
		}
	})
	u.Host = ln.Addr().String()
	q := u.Query()
	q.Set("sslmode", "disable")
	q.Set("default_query_exec_mode", "exec")
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *pooler) connect() (*pgconn.HijackedConn, error) {
	conn, err := pgconn.Connect(context.Background(), p.address)
	if err != nil {
		return nil, err
	}
	return conn.Hijack()
}

func (p *pooler) serve(conn net.Conn) {
	client := pgproto3.NewBackend(conn, conn)
	if first, err := client.ReceiveStartupMessage(); err != nil {
		return
	} else if _, ok := first.(*pgproto3.StartupMessage); !ok {
		return
	}
	held := <-p.idle
	client.Send(&pgproto3.AuthenticationOk{})
	for name, value := range held.ParameterStatuses {
		client.Send(&pgproto3.ParameterStatus{Name: name, Value: value})
	}
	p.idle <- held
	client.Send(&pgproto3.BackendKeyData{SecretKey: make([]byte, 4)})
	client.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if client.Flush() != nil {
		return
	}
	for {
		asked, err := client.Receive()
		if err != nil {
			return
		}
		if _, ok := asked.(*pgproto3.Terminate); ok {
			return
		}
		held := <-p.idle
		if p.transaction(client, held.Frontend, asked) {
			p.idle <- held
			continue
		}
		held.Conn.Close()
		if held, err = p.connect(); err == nil {
			p.idle <- held
		}
		return
	}
}

func (p *pooler) transaction(client *pgproto3.Backend, server *pgproto3.Frontend, asked pgproto3.FrontendMessage) bool {
	for {
		server.Send(asked)
		_, synced := asked.(*pgproto3.Sync)
		_, simple := asked.(*pgproto3.Query)
		if synced || simple {
			if server.Flush() != nil {
				return false
			}
			for ready := false; !ready; {
				answer, err := server.Receive()
				if err != nil {
					return false
				}
				client.Send(answer)
				if state, ok := answer.(*pgproto3.ReadyForQuery); ok {
					if client.Flush() != nil {
						return false
					}
					if state.TxStatus == 'I' {
						return true
					}
					ready = true
				}
			}
		}
		var err error
		if asked, err = client.Receive(); err != nil {
			return false
		}
	}
}
