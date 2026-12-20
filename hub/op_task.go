package hub

import "github.com/orbelle/satelle/v2/factory"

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
