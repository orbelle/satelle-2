package replica

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) RunTask(actor string, d factory.TaskDue) (*factory.Item, error) {
	args, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	r, err := s.run(actor, hub.Command{Op: factory.OpTaskDue, Args: args})
	return r.Item, err
}
