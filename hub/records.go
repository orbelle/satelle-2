package hub

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
)

type AttachArgs struct {
	Name string `json:"name"`
}

var _ = RegisterOp(Op{Name: factory.OpAttach, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var a AttachArgs
	if err := c.DecodeArgs(&a); err != nil {
		return Result{}, err
	}
	r, err := f.Attach(actor, c.Item, c.Epoch, a.Name, c.Evidence)
	if err != nil {
		return Result{}, err
	}
	return ResultData(r)
}})

var _ = RegisterOp(Op{Name: factory.OpCheckout, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	return Result{}, f.RecordCheckout(actor, c.Item, c.Epoch, c.Revision)
}})

func AttachCommand(id string, epoch uint64, name, sum string) Command {
	args, _ := json.Marshal(AttachArgs{Name: name})
	return Command{Op: factory.OpAttach, Item: id, Epoch: epoch, Evidence: sum, Args: args}
}
