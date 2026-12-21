package replica

import (
	"cmp"
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (s *Store) OpenOrchestrator(actor string, a hub.OrchestratorArgs) (hub.OrchestratorGrant, error) {
	args, err := json.Marshal(a)
	if err != nil {
		return hub.OrchestratorGrant{}, err
	}
	res, err := s.run(s.asDispatcher(actor), hub.Command{Op: factory.OpOrchestratorOpen, Args: args})
	if err != nil {
		return hub.OrchestratorGrant{}, err
	}
	return hub.ParseOrchestratorGrant(res)
}

func (s *Store) RenewOrchestrator(actor string) (factory.OrchestratorSession, error) {
	var o factory.OrchestratorSession
	res, err := s.run(actor, hub.Command{Op: factory.OpOrchestratorRenew})
	if err != nil {
		return o, err
	}
	return o, json.Unmarshal(res.Data, &o)
}

func (s *Store) CloseOrchestrator(actor, principal string) error {
	args, err := json.Marshal(hub.OrchestratorArgs{Principal: principal})
	if err != nil {
		return err
	}
	_, err = s.run(s.asDispatcher(actor), hub.Command{Op: factory.OpOrchestratorClose, Args: args})
	return err
}

func (s *Store) SweepOrchestrators(actor string) (*factory.OrchestratorAllocation, error) {
	d := *s
	d.Origin.Host = cmp.Or(d.Origin.Host, hostname())
	res, err := d.run(s.asDispatcher(actor), hub.Command{Op: factory.OpOrchestratorSweep})
	if err != nil || len(res.Data) == 0 {
		return nil, err
	}
	var a *factory.OrchestratorAllocation
	return a, json.Unmarshal(res.Data, &a)
}

func (s *Store) UseCredential(path, principal string) {
	if s.remote != nil && path != "" && principal != "" {
		s.remote.leaseFile = path
		s.remote.acting, s.Principal = principal, principal
	}
}
