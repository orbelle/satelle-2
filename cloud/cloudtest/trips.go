package cloudtest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const factoryLock = "pg_advisory_xact_lock"

type Trips struct {
	mu   sync.Mutex
	held []int
}

func (c *Trips) Take() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := c.held
	c.held = nil
	return held
}

type tripped struct {
	all    *Trips
	mu     sync.Mutex
	locks  map[string]bool
	begins bool
	holds  bool
	trips  int
}

type sight func(kind byte, body []byte)

func Counted(t testing.TB, address string) (string, *Trips) {
	t.Helper()
	all := &Trips{}
	return carried(t, address, func() (asks, answers sight) {
		c := &tripped{all: all, locks: map[string]bool{}}
		return c.asks, c.answers
	}), all
}

func carried(t testing.TB, address string, looks func() (asks, answers sight)) string {
	t.Helper()
	u, err := url.Parse(address)
	must(t, err)
	server := u.Host
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var mu sync.Mutex
	var open []net.Conn
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			held, err := net.Dial("tcp", server)
			if err != nil {
				client.Close()
				continue
			}
			mu.Lock()
			open = append(open, client, held)
			mu.Unlock()
			asks, answers := looks()
			serving.Go(func() {
				defer held.Close()
				from := bufio.NewReader(client)
				if pass(from, held, 0, func(byte, []byte) {}) == nil {
					for pass(from, held, 1, asks) == nil {
					}
				}
			})
			serving.Go(func() {
				defer client.Close()
				from := bufio.NewReader(held)
				for pass(from, client, 1, answers) == nil {
				}
			})
		}
	})
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, conn := range open {
			conn.Close()
		}
		mu.Unlock()
		serving.Wait()
	})
	u.Host = ln.Addr().String()
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func pass(from io.Reader, to io.Writer, kind int, sees sight) error {
	head := make([]byte, kind+4)
	if _, err := io.ReadFull(from, head); err != nil {
		return err
	}
	body := make([]byte, binary.BigEndian.Uint32(head[kind:])-4)
	if _, err := io.ReadFull(from, body); err != nil {
		return err
	}
	sees(head[0], body)
	_, err := to.Write(append(head, body...))
	return err
}

func (c *tripped) asks(kind byte, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	first, rest, _ := bytes.Cut(body, []byte{0})
	second, _, _ := bytes.Cut(rest, []byte{0})
	switch kind {
	case 'P':
		c.locks[string(first)] = strings.Contains(string(second), factoryLock)
	case 'B':
		c.begins = c.begins || c.locks[string(second)]
	case 'Q':
		c.begins = c.begins || strings.Contains(string(first), factoryLock)
	}
	if kind != 'S' && kind != 'Q' {
		return
	}
	c.holds, c.begins = c.holds || c.begins, false
	if c.holds {
		c.trips++
	}
}

func (c *tripped) answers(kind byte, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if kind != 'Z' || body[0] != 'I' || !c.holds {
		return
	}
	c.all.mu.Lock()
	defer c.all.mu.Unlock()
	c.all.held = append(c.all.held, c.trips)
	c.holds, c.trips = false, 0
}
