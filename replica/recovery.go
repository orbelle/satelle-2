package replica

import (
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) RecordRecovery(actor, id string, r factory.Recovery, blob func(string) ([]byte, error)) (*factory.Item, error) {
	for _, sum := range r.Blobs() {
		data, err := blob(sum)
		if err != nil {
			return nil, err
		}
		got, err := s.PutBlob(data)
		if err != nil {
			return nil, err
		}
		if got != sum {
			return nil, fmt.Errorf("blob %s was stored as %s", sum, got)
		}
	}
	res, err := s.run(actor, hub.Command{Op: factory.OpStoryRecovered, Item: id, Revision: r.Merged, Recovery: &r})
	return res.Item, err
}
