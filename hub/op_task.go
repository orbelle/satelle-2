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

func (c Command) unfencedDriverAct() error {
	if (c.Op == factory.OpTaskDue || c.Op == factory.OpStaleBacklog || slices.Contains(ActionsOps, c.Op)) && c.DriverEpoch == 0 {
		return fmt.Errorf("%w (%w): %s is the driver's act and names no driver epoch", factory.ErrFenced, factory.ErrDriverFenced, c.Op)
	}
	return nil
}
