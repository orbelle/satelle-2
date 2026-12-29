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

var asksByTheClock = []string{asksInARound, asksInALook, "SELECT f.id, l.filled IS NOT NULL FROM cloud.factories f", "INSERT INTO cloud.copies", "FROM cloud.version", "SELECT c.id, c.hash, c.account, c.machine"}

type Cost struct{ Statements, Bytes, Rounds, Looks int }

type Asked struct {
	mu   sync.Mutex
	cost Cost
	owed int
}

type asking struct {
	all        *Asked
	mu         sync.Mutex
	texts      map[string]string
	said       string
	statements int
	bytes      int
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
	a.cost = Cost{}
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
		c.said += string(second)
	case 'B':
		c.said += c.texts[string(second)]
	case 'E':
		c.statements++
	case 'Q':
		c.said += string(first)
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
	c.all.counts(c.said, c.statements, c.bytes)
	c.said, c.statements, c.bytes = "", 0, 0
}

func (a *Asked) counts(said string, statements, bytes int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	has := func(text string) bool { return strings.Contains(said, text) }
	ran := min(statements, 1)
	switch {
	case has(asksInARound):
		a.cost.Rounds += ran
	case has(asksInALook):
		a.cost.Looks += ran
		a.owed += ran
	case a.owed > 0 && strings.HasPrefix(said, asksMachines):
		a.owed -= ran
	case said == "" || said == "-- ping" || slices.ContainsFunc(asksByTheClock, has):
	default:
		a.cost.Statements += statements
		a.cost.Bytes += bytes
	}
}
