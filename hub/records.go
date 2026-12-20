package hub

import "github.com/orbelle/satelle/v2/factory"

var _ = RegisterOp(Op{Name: factory.OpCheckout, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	return Result{}, f.RecordCheckout(actor, c.Item, c.Epoch, c.Revision)
}})
