package replica

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) actionsOp(actor, op string, args any) error {
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	c := hub.Command{Op: op, Args: data}
	if s.Local != nil {
		_, err = s.run(actor, c)
	} else {
		_, err = s.send(c)
	}
	return err
}

func (s *Store) RecordDispatch(actor string, r factory.ActionsRun) error {
	return s.actionsOp(actor, factory.OpRunDispatched, r)
}

func (s *Store) RecordRunConcluded(actor string, r factory.ActionsRun) error {
	return s.actionsOp(actor, factory.OpRunConcluded, r)
}

func (s *Store) RecordUpdateSettled(actor string, u factory.UpdateSettle) error {
	return s.actionsOp(actor, factory.OpUpdateSettled, u)
}
