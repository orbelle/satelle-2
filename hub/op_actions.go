package hub

import (
	"github.com/orbelle/satelle/v2/factory"
)

var ActionsOps = []string{factory.OpRunDispatched, factory.OpRunConcluded, factory.OpUpdateSettled}

var _ = RegisterOp(Op{Name: factory.OpRunDispatched, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var r factory.ActionsRun
	if err := c.DecodeArgs(&r); err != nil {
		return Result{}, err
	}
	return Result{}, f.RecordDispatch(actor, r)
}})

var _ = RegisterOp(Op{Name: factory.OpRunConcluded, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var r factory.ActionsRun
	if err := c.DecodeArgs(&r); err != nil {
		return Result{}, err
	}
	return Result{}, f.RecordRunConcluded(actor, r)
}})

var _ = RegisterOp(Op{Name: factory.OpUpdateSettled, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var u factory.UpdateSettle
	if err := c.DecodeArgs(&u); err != nil {
		return Result{}, err
	}
	return Result{}, f.RecordUpdateSettled(actor, u)
}})
