package hub

import (
	"github.com/orbelle/satelle/v2/factory"
)

var _ = RegisterOp(Op{Name: factory.OpStaleBacklog, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	id, wrote, err := f.RaiseStaleBacklog(actor)
	return Result{Result: factory.Result{ID: id}, Wrote: wrote}, err
}})

var _ = RegisterOp(Op{Name: factory.OpStoryStale, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var in factory.StaleSettle
	if err := c.DecodeArgs(&in); err != nil {
		return Result{}, err
	}
	out, err := f.SettleStale(actor, in)
	if err != nil {
		return Result{}, err
	}
	return ResultData(out)
}})
