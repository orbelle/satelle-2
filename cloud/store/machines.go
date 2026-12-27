package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
)

func (s *Server) Remove(ctx context.Context, account int64, factory string, host int64) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		m := cloud.Host{ID: host}
		err := tx.QueryRow(ctx, `SELECT c.machine, EXISTS (SELECT FROM cloud.primes p WHERE p.factory = h.factory AND p.host = h.host AND p.until > clock_timestamp())
			FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host WHERE h.factory = $1 AND h.host = $2 AND h.removed IS NULL`, by.id, host).Scan(&m.Machine, &m.Prime)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("That is no machine of this factory any more.")
		}
		if err != nil {
			return err
		}
		if m.Prime {
			return refused("%s is the orchestrator and answers, so it cannot be removed. Stop its serve, or run satelle hand-back there, and remove it once it is not the orchestrator any more.", m.Machine)
		}
		if _, err := tx.Exec(ctx, `WITH gone AS (UPDATE cloud.hosts SET removed = clock_timestamp(), serves = clock_timestamp(), grace = NULL WHERE factory = $1 AND host = $2),
			led AS (UPDATE cloud.primes SET host = NULL WHERE factory = $1 AND host = $2)
			DELETE FROM cloud.leases WHERE factory = $1 AND host = $2 AND result = ''`, by.id, host); err != nil {
			return err
		}
		return by.notes(ctx, tx, account, cloud.ActMachine, "", m.Name())
	})
}
