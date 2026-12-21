package replica

import (
	"encoding/json"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) OpenBreakGlass(actor, why string, d time.Duration) (factory.BreakGlass, error) {
	args, err := json.Marshal(hub.BreakGlassArgs{Why: why, For: d})
	if err != nil {
		return factory.BreakGlass{}, err
	}
	return s.breakGlass(actor, hub.Command{Op: factory.OpBreakGlassOpen, Args: args})
}

func (s *Store) CloseBreakGlass(actor string) (factory.BreakGlass, error) {
	return s.breakGlass(actor, hub.Command{Op: factory.OpBreakGlassClose})
}

func (s *Store) breakGlass(actor string, c hub.Command) (factory.BreakGlass, error) {
	var out factory.BreakGlass
	r, err := s.run(actor, c)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(r.Data, &out)
	return out, err
}
