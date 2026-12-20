package driver

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

type sweepStep struct {
	State   *factory.State
	Policy  *policy.Policy
	Primary bool
}

type sweepPass struct {
	Name string
	New  func(d *Driver) func(ctx context.Context, step sweepStep)
}

var sweepPasses []sweepPass

func registerSweepPass(p sweepPass) bool {
	if p.Name == "" || p.New == nil {
		panic("driver: a sweep pass is registered with a name and a New")
	}
	if slices.ContainsFunc(sweepPasses, func(o sweepPass) bool { return o.Name == p.Name }) {
		panic(fmt.Sprintf("driver: sweep pass %s is registered twice", p.Name))
	}
	sweepPasses = append(sweepPasses, p)
	slices.SortFunc(sweepPasses, func(a, b sweepPass) int { return cmp.Compare(a.Name, b.Name) })
	return true
}

func (d *Driver) runSweepPasses(ctx context.Context, step sweepStep) {
	d.passesOnce.Do(func() {
		for _, p := range sweepPasses {
			d.passes = append(d.passes, p.New(d))
		}
	})
	for _, run := range d.passes {
		if d.busy() {
			return // a busy hub ends the sweep at its first shed
		}
		run(ctx, step)
	}
}
