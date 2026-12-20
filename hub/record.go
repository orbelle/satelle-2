package hub

import (
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
)

const OpRecordAttach = "record.attach"

type RecordArgs struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

var _ = RegisterOp(Op{Name: OpRecordAttach, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var args RecordArgs
	if err := c.DecodeArgs(&args); err != nil {
		return Result{}, err
	}
	if c.Item == "" || c.Epoch == 0 {
		return Result{}, fmt.Errorf("%w: %s names the item and the lease epoch", ErrMalformed, OpRecordAttach)
	}
	rec, err := f.AttachRecord(actor, c.Item, c.Epoch, args.Name, args.SHA256, args.Size)
	if err != nil {
		return Result{}, err
	}
	return ResultData(rec)
}})
