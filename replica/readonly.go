package replica

import (
	"context"
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// Verify reads the ledger in dir read-only (satelle serve --self-test): a
// local ledger through its store, a joined replica from its files. Either
// way the chain is verified and the sealed snapshot checked against it;
// nothing is written, synced or quarantined.
func Verify(dir string) (*factory.State, bool, error) {
	s, err := Open(dir)
	if err != nil {
		return nil, false, err
	}
	if s.Local != nil {
		st, err := s.Local.Snapshot()
		return st, false, err
	}
	v, err := s.remote.load()
	if err != nil {
		return nil, true, fmt.Errorf("invalid replica (tampering or corruption): %w", err)
	}
	return v.state, true, nil
}

// HubProtocol asks the joined hub for the /v1 protocol version it speaks
// (a read of the events after the replica's head, which changes nothing).
// A local ledger is its own hub: this build's protocol.
func (s *Store) HubProtocol(ctx context.Context) (int, error) {
	if s.remote == nil {
		return hub.Protocol, nil
	}
	c, err := s.remote.client()
	if err != nil {
		return 0, err
	}
	v, err := s.remote.load()
	if err != nil {
		return 0, err
	}
	rep, err := c.Events(ctx, v.Head.Seq, 0)
	if err != nil {
		return rep.Protocol, err
	}
	return rep.Protocol, nil
}
