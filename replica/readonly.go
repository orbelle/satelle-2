package replica

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/pelletier/go-toml/v2"
)

// ReadOnly is a ledger opened for reading only (satelle serve --self-test):
// a local ledger read as factory.Open reads it, or a joined replica read
// from its published files. Opening it takes no lock and writes nothing: no
// view.lock, no recovery rename, no quarantine marker, no sync.
type ReadOnly struct {
	State  *factory.State
	remote *remote // nil for a local ledger
	head   uint64
}

// Joined reports whether the ledger is a replica that follows a hub.
func (o *ReadOnly) Joined() bool { return o.remote != nil }

// Verify reads the ledger in dir read-only. Either way the chain is
// verified and the sealed snapshot checked against it; nothing is written,
// synced or quarantined, so a damaged replica is reported, not marked.
func Verify(dir string) (*ReadOnly, error) {
	cfg, err := hubSettings(dir)
	if err != nil {
		return nil, err
	}
	if cfg.Hub == "" {
		if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("replica without pinned hub.local.toml; restore machine settings")
		}
		s, err := (&factory.Factory{Dir: dir}).Snapshot()
		if err != nil {
			return nil, err
		}
		return &ReadOnly{State: s}, nil
	}
	r := &remote{dir: dir, url: cfg.Hub, tokenFile: cfg.TokenFile, ca: cfg.CA, leaseFile: os.Getenv("SATELLE_TOKEN_FILE"), auth: cfg.Auth}
	if _, err := os.Stat(r.path("replica/QUARANTINED")); err == nil {
		return nil, ErrQuarantined
	}
	var v view
	if err := r.read(&v); err != nil {
		return nil, fmt.Errorf("invalid replica (tampering or corruption): %w", err)
	}
	r.principal = v.Principal
	return &ReadOnly{State: v.state, remote: r, head: v.Head.Seq}, nil
}

// HubProtocol asks the joined hub for the /v1 protocol version it speaks
// (a read of the events after the replica's head, which changes nothing on
// either side). A local ledger is its own hub: this build's protocol.
func (o *ReadOnly) HubProtocol(ctx context.Context) (int, error) {
	if o.remote == nil {
		return hub.Protocol, nil
	}
	c, err := o.remote.client()
	if err != nil {
		return 0, err
	}
	rep, err := c.Events(ctx, o.head, 0)
	return rep.Protocol, err
}

// hubSettings reads the machine's pinned hub (hub.local.toml beside the
// runtime directory dir); none is a local ledger.
func hubSettings(dir string) (policy.HubSettings, error) {
	var cfg policy.HubSettings
	b, err := os.ReadFile(filepath.Join(filepath.Dir(dir), "hub.local.toml"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	return cfg, toml.Unmarshal(b, &cfg)
}
