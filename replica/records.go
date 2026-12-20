package replica

import (
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) RecordCheckout(actor, id string, n uint64, revision string) error {
	_, err := s.run(s.asDispatcher(actor), hub.Command{Op: factory.OpCheckout, Item: id, Epoch: n, Revision: revision})
	return err
}
