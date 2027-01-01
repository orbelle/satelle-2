package factory

import (
	"cmp"
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func Assume(p *engine.Parallel) string {
	p.History = cmp.Or(p.History, engine.Duration(7*24*time.Hour))
	p.Least = cmp.Or(p.Least, 5)
	p.Raise = cmp.Or(p.Raise, engine.Duration(6*time.Hour))
	p.Waiting = cmp.Or(p.Waiting, p.Limit)
	switch {
	case p.Least < 3:
		return fmt.Sprintf("parallel.least is %d, and fewer than 3 stories tell nothing", p.Least)
	case p.Waiting < 0:
		return fmt.Sprintf("parallel.waiting is %d, and the least is 1", p.Waiting)
	}
	return ""
}
