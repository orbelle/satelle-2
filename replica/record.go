package replica

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) AttachRecord(actor, id string, epoch uint64, name string, body []byte) (factory.Record, error) {
	var rec factory.Record
	sum, err := s.PutBlob(body)
	if err != nil {
		return rec, err
	}
	args, err := json.Marshal(hub.RecordArgs{Name: name, SHA256: sum, Size: int64(len(body))})
	if err != nil {
		return rec, err
	}
	r, err := s.run(actor, hub.Command{Op: hub.OpRecordAttach, Item: id, Epoch: epoch, Args: args})
	if err != nil {
		return rec, err
	}
	err = json.Unmarshal(r.Data, &rec)
	return rec, err
}
