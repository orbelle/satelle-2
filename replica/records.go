package replica

import (
	"encoding/json"
	"errors"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) Attach(actor, id string, n uint64, name, sum string) (factory.Record, error) {
	r, err := s.run(actor, hub.AttachCommand(id, n, name, sum))
	if err != nil {
		return factory.Record{}, err
	}
	var rec factory.Record
	if len(r.Data) == 0 {
		return rec, errors.New("missing record")
	}
	return rec, json.Unmarshal(r.Data, &rec)
}

func (s *Store) RecordCheckout(actor, id string, n uint64, revision string) error {
	_, err := s.run(s.asDispatcher(actor), hub.Command{Op: factory.OpCheckout, Item: id, Epoch: n, Revision: revision})
	return err
}
