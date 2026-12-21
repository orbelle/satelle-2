package replica

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) Cannot(actor, id string, epoch uint64, reason string) (factory.Cannot, error) {
	var out factory.Cannot
	r, err := s.run(actor, hub.Command{Op: factory.OpCannot, Item: id, Epoch: epoch, Evidence: reason})
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(r.Data, &out)
	return out, err
}

func (s *Store) Retry(actor, id, why string) (factory.Retried, error) {
	var out factory.Retried
	r, err := s.run(actor, hub.Command{Op: factory.OpRetry, Item: id, Evidence: why})
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(r.Data, &out)
	return out, err
}
