package factory

import (
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

type Placeless struct {
	Visit int
	Since time.Time
	Full  []string
}

type crowd struct {
	Mu      sync.Mutex
	Waits   map[Piece]Placeless
	Pressed map[int64]time.Time
	Room    *cloud.Room
}

func (c *crowd) now() *cloud.Room {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	return c.Room
}

func (c *crowd) Leaves(p Piece) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	delete(c.Waits, p)
}
