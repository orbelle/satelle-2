package hub

import (
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/factory"
)

var _ = RegisterOp(Op{Name: factory.OpTaskDue, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var d factory.TaskDue
	if err := c.DecodeArgs(&d); err != nil {
		return Result{}, err
	}
	it, err := f.RunTask(actor, d)
	if err != nil {
		return Result{}, err
	}
	return Result{Result: factory.Result{ID: it.ID, Item: it}}, nil
}})

// improvementOp is an improvement review's record. It is not fenced on the
// story's epoch (driverFence), so it must name the driver epoch it is
// recorded at: only the current driver records a review.
func improvementOp(op string) bool {
	return op == OpImprovementFinding || op == OpImprovementWait || op == OpImprovementFailed
}

func (c Command) unfencedDriverAct() error {
	if (c.Op == factory.OpTaskDue || c.Op == factory.OpStaleBacklog || slices.Contains(ActionsOps, c.Op) || improvementOp(c.Op)) && c.DriverEpoch == 0 {
		return fmt.Errorf("%w (%w): %s is the driver's act and names no driver epoch", factory.ErrFenced, factory.ErrDriverFenced, c.Op)
	}
	return nil
}
