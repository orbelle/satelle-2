package replica

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) RaiseStaleBacklog(actor string) (string, bool, error) {
	c := hub.Command{Op: factory.OpStaleBacklog}
	var r hub.Result
	var err error
	if s.Local != nil {
		r, err = s.run(actor, c)
	} else {
		r, err = s.send(c)
	}
	return r.ID, r.Wrote, err
}

func (s *Store) SettleStale(actor string, in factory.StaleSettle) (factory.StaleSettled, error) {
	var out factory.StaleSettled
	args, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	r, err := s.run(actor, hub.Command{Op: factory.OpStoryStale, Args: args})
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(r.Data, &out)
	return out, err
}
