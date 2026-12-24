package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
)

const cleared = `(SELECT coalesce(json_agg(json_build_object('Factory', c.factory, 'Key', c.key, 'Level', c.level, 'Made', c.made) ORDER BY c.key), '[]')
	FROM cloud.cleared c WHERE c.account = a.id)`

type clearedIn struct {
	Factory int64
	cloud.Clear
}

func (a *Account) clears(all []clearedIn) {
	for i := range a.Access {
		for _, c := range all {
			if c.Factory == a.Access[i].id {
				a.Access[i].Cleared = append(a.Access[i].Cleared, c.Clear)
			}
		}
	}
}

func (s *Server) Clear(ctx context.Context, account int64, factory string, c cloud.Clear) error {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO cloud.cleared (factory, account, key, level) VALUES ($1, $2, $3, $4)
		ON CONFLICT (factory, account, key) DO UPDATE SET level = excluded.level, made = excluded.made`, a.id, account, c.Key, c.Level)
	return err
}

func (s *Server) Clearers(ctx context.Context) ([]Account, error) {
	rows, err := s.pool.Query(ctx, "SELECT a.id, "+called+", "+reaching("a.id", calledMaker)+", "+cleared+" FROM cloud.accounts a WHERE EXISTS (SELECT FROM cloud.cleared c WHERE c.account = a.id) ORDER BY a.id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (a Account, err error) {
		var all []reach
		var marks []clearedIn
		if err := row.Scan(&a.ID, &a.Principal, &all, &marks); err != nil {
			return a, err
		}
		a.Access = accesses(all, a.ID)
		a.clears(marks)
		a.Access = slices.DeleteFunc(a.Access, func(o Access) bool { return len(o.Cleared) == 0 })
		return a, nil
	})
}

func (s *Server) Settle(ctx context.Context, account int64, factory string, ended, lowered []cloud.Clear) error {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, c := range ended {
			if _, err := tx.Exec(ctx, "DELETE FROM cloud.cleared WHERE factory = $1 AND account = $2 AND key = $3 AND made = $4", a.id, account, c.Key, c.Made); err != nil {
				return err
			}
		}
		for _, c := range lowered {
			if _, err := tx.Exec(ctx, "UPDATE cloud.cleared SET level = $5 WHERE factory = $1 AND account = $2 AND key = $3 AND made = $4", a.id, account, c.Key, c.Made, c.Level); err != nil {
				return err
			}
		}
		return nil
	})
}
