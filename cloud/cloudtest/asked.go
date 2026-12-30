package cloudtest

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	asksInARound = "coalesce(s.counted = s.sequence, false)"
	asksInALook  = "coalesce(was.sequence, own.sequence"
	asksMachines = "SELECT h.host, c.machine, c.signed"
)

var (
	asksByTheClock = []string{asksInARound, asksInALook, "SELECT f.id, l.filled IS NOT NULL, l.turned_to IS NOT NULL FROM cloud.factories f", "FROM cloud.version", "SELECT c.id, c.hash, c.account, c.machine",
		"INSERT INTO cloud.copies", "INSERT INTO cloud.copy_lines", "DELETE FROM cloud.copy_lines", "DELETE FROM cloud.copies", "-- ping"}
	aroundThem = []string{"begin", "commit"}
)

type Cost struct{ Statements, Bytes, Rounds, Looks, LargestByTheClock int }

type Asked struct {
	mu   sync.Mutex
	cost Cost
}

type asking struct {
	all        *Asked
	mu         sync.Mutex
	texts      map[string]string
	said       []string
	statements int
	bytes      int
	looked     bool
}

func Asks(t testing.TB, address string) (string, *Asked) {
	t.Helper()
	all := &Asked{}
	return carried(t, address, func() (asks, answers sight) {
		c := &asking{all: all, texts: map[string]string{}}
		return c.asks, c.answers
	}), all
}

func (a *Asked) Seen() Cost {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cost
}

func (a *Asked) Take() Cost {
	a.mu.Lock()
	defer a.mu.Unlock()
	cost := a.cost
	a.cost = Cost{LargestByTheClock: cost.LargestByTheClock}
	return cost
}

func (c *asking) asks(kind byte, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	first, rest, _ := bytes.Cut(body, []byte{0})
	second, _, _ := bytes.Cut(rest, []byte{0})
	switch kind {
	case 'P':
		c.texts[string(first)] = string(second)
		c.said = append(c.said, string(second))
	case 'B':
		c.said = append(c.said, c.texts[string(second)])
	case 'E':
		c.statements++
	case 'Q':
		c.said = append(c.said, string(first))
		c.statements++
	}
}

func (c *asking) answers(kind byte, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bytes += 1 + 4 + len(body)
	if kind != 'Z' || body[0] != 'I' {
		return
	}
	c.counts()
	c.said, c.statements, c.bytes = nil, 0, 0
}

func (c *asking) counts() {
	if len(c.said) == 0 {
		return
	}
	a := c.all
	a.mu.Lock()
	defer a.mu.Unlock()
	asks := func(text string) bool {
		return slices.ContainsFunc(c.said, func(said string) bool { return strings.Contains(said, text) })
	}
	ofALook := c.looked && !slices.ContainsFunc(c.said, func(said string) bool { return !strings.HasPrefix(said, asksMachines) })
	ran := min(c.statements, 1)
	c.looked = asks(asksInALook) && ran == 1 || ofALook && ran == 0
	if !ofALook && !byTheClock(c.said) {
		a.cost.Statements += c.statements
		a.cost.Bytes += c.bytes
		return
	}
	a.cost.LargestByTheClock = max(a.cost.LargestByTheClock, c.bytes)
	if asks(asksInARound) {
		a.cost.Rounds += ran
	}
	if asks(asksInALook) {
		a.cost.Looks += ran
	}
}

func byTheClock(said []string) bool {
	said = slices.DeleteFunc(slices.Clone(said), func(text string) bool { return slices.Contains(aroundThem, text) })
	return len(said) != 0 && !slices.ContainsFunc(said, func(text string) bool {
		return !slices.ContainsFunc(asksByTheClock, func(known string) bool { return strings.Contains(text, known) })
	})
}
