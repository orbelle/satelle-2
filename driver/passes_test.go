package driver

import (
	"context"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func registerPassForTest(t *testing.T, p sweepPass) {
	t.Helper()
	registerSweepPass(p)
	t.Cleanup(func() {
		sweepPasses = slices.DeleteFunc(sweepPasses, func(o sweepPass) bool { return o.Name == p.Name })
	})
}

func TestAC2ARegisteredSweepPassRunsEachSweepInNameOrderWithItsOwnState(t *testing.T) {
	var order []string
	built := 0
	counting := func(name string) sweepPass {
		return sweepPass{Name: name, New: func(*Driver) func(context.Context, sweepStep) {
			built++
			runs := 0
			return func(_ context.Context, step sweepStep) {
				runs++
				if step.State == nil || !step.Primary {
					t.Errorf("%s: step %+v", name, step)
				}
				order = append(order, name+string(rune('0'+runs)))
			}
		}}
	}
	registerPassForTest(t, counting("test-b"))
	registerPassForTest(t, counting("test-a"))
	d := &Driver{}
	step := sweepStep{State: &factory.State{}, Primary: true}
	d.runSweepPasses(context.Background(), step)
	d.runSweepPasses(context.Background(), step)
	if built != 2 || !slices.Equal(order, []string{"test-a1", "test-b1", "test-a2", "test-b2"}) {
		t.Fatalf("built %d, ran %v", built, order)
	}
	defer func() {
		if recover() == nil {
			t.Error("test-a registered twice")
		}
	}()
	registerSweepPass(counting("test-a"))
}
