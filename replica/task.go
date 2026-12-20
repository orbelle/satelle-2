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
	c := hub.Command{Op: factory.OpTaskDue, Args: args}
	var r hub.Result
	if s.Local != nil {
		r, err = s.run(actor, c)
	} else {
		r, err = s.send(c)
	}
	return r.Item, err
}
