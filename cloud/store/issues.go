package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	issueOf = `json_build_object('Factory', i.factory, 'ID', i.id, 'Key', i.key, 'Kind', i.kind, 'Place', i.place, 'Words', i.words, 'Level', i.level, 'Began', i.began, 'Ended', i.ended`

	entriesOf = `, 'Entries', (SELECT json_agg(json_build_object('At', e.at, 'What', e.what, 'Level', e.level, 'Who', e.who) ORDER BY e.n) FROM `

	clearHolds = `(SELECT max(c.n) FROM cloud.issue_entries c WHERE c.factory = i.factory AND c.issue = i.id AND c.what = '` + cloud.IssueCleared + `' AND c.account = a.id)
		> coalesce((SELECT max(w.n) FROM cloud.issue_entries w WHERE w.factory = i.factory AND w.issue = i.id AND w.what = '` + cloud.IssueWorse + `'), 0)`

	troubles = `(SELECT coalesce(json_agg(` + issueOf + `, 'Cleared', ` + clearHolds + entriesOf + `(SELECT * FROM cloud.issue_entries l WHERE l.factory = i.factory AND l.issue = i.id ORDER BY l.n DESC LIMIT 10) e)) ORDER BY i.began, i.id), '[]')
		FROM cloud.issues i JOIN cloud.factories f ON f.id = i.factory
		WHERE i.ended IS NULL AND (f.account = a.id OR EXISTS (SELECT FROM cloud.members m WHERE m.factory = f.id AND m.account = a.id AND m.ended IS NULL)))`
)

type openIn struct {
	Factory int64
	cloud.Issue
}

func (a *Account) troubled(all []openIn) {
	for i := range a.Access {
		for _, o := range all {
			if o.Factory == a.Access[i].id && a.Access[i].May(staff.See) {
				a.Access[i].Issues = append(a.Access[i].Issues, o.Issue)
			}
		}
	}
}

func (s *Server) sees(ctx context.Context, account int64, factory string) (Access, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err == nil && !a.May(staff.See) {
		err = cloud.ErrNotFound
	}
	return a, err
}

func (s *Server) Watched(ctx context.Context) (all []Account, err error) {
	rows, err := s.pool.Query(ctx, "SELECT "+reachOf(calledMaker)+" FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id ORDER BY f.id")
	if err != nil {
		return nil, err
	}
	factories, err := pgx.CollectRows(rows, pgx.RowTo[reach])
	for _, f := range factories {
		accounts := []int64{f.Account}
		for _, m := range f.Members {
			accounts = append(accounts, m.Account)
		}
		for _, account := range accounts {
			if a, ok := f.access(account); ok && a.May(staff.See) {
				all = append(all, Account{ID: account, Principal: a.Name, Access: []Access{a}})
				break
			}
		}
	}
	return all, err
}

func (s *Server) Noting(ctx context.Context, account int64, factory string) (open []cloud.Issue, turn int64, err error) {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return nil, 0, err
	}
	err = s.pool.QueryRow(ctx, "SELECT coalesce((SELECT turn FROM cloud.issue_turns WHERE factory = $1), 0), (SELECT coalesce(json_agg("+issueOf+")), '[]') FROM cloud.issues i WHERE i.factory = $1 AND i.ended IS NULL)", a.id).Scan(&turn, &open)
	return open, turn, err
}

func (s *Server) Note(ctx context.Context, account int64, factory string, turn int64, begun, changed, ended []cloud.Issue) (noted bool, err error) {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return false, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		first, err := tx.Exec(ctx, `INSERT INTO cloud.issue_turns AS t (factory, turn) VALUES ($1, $2 + 1)
			ON CONFLICT (factory) DO UPDATE SET turn = excluded.turn WHERE t.turn = $2`, a.id, turn)
		if err != nil || first.RowsAffected() == 0 {
			return err
		}
		noted = true
		for _, i := range ended {
			if _, err := tx.Exec(ctx, "UPDATE cloud.issues SET ended = clock_timestamp() WHERE factory = $1 AND id = $2", a.id, i.ID); err != nil {
				return err
			}
		}
		for _, i := range changed {
			if _, err := tx.Exec(ctx, "UPDATE cloud.issues SET place = $3, words = $4, level = $5 WHERE factory = $1 AND id = $2", a.id, i.ID, i.Place, i.Words, i.Level); err != nil {
				return err
			}
			for _, e := range i.Entries {
				if _, err := tx.Exec(ctx, "INSERT INTO cloud.issue_entries (factory, issue, what, level) VALUES ($1, $2, $3, $4)", a.id, i.ID, e.What, e.Level); err != nil {
					return err
				}
			}
		}
		for _, i := range begun {
			if err := a.begins(ctx, tx, i); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "DELETE FROM cloud.issues WHERE factory = $1 AND ended <= clock_timestamp() - $2::interval", a.id, cloud.IssueLife)
		return err
	})
	return noted && err == nil, err
}

func (a Access) begins(ctx context.Context, tx pgx.Tx, i cloud.Issue) error {
	for {
		var id [4]byte
		rand.Read(id[:])
		made, err := tx.Exec(ctx, "INSERT INTO cloud.issues (factory, id, key, kind, place, words, level) VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (factory, id) DO NOTHING",
			a.id, "iss_"+hex.EncodeToString(id[:]), i.Key, i.Kind, i.Place, i.Words, i.Level)
		if err != nil || made.RowsAffected() != 0 {
			return err
		}
	}
}

func (s *Server) Clear(ctx context.Context, account int64, factory, id string, level int) error {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		is, err := tx.Exec(ctx, "SELECT FROM cloud.issues WHERE factory = $1 AND id = $2 AND ended IS NULL AND level <= $3 FOR UPDATE", a.id, id, level)
		if err != nil || is.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud.issue_entries (factory, issue, what, level, account, who) SELECT i.factory, i.id, '`+cloud.IssueCleared+`', i.level, a.id, $4
			FROM cloud.issues i, cloud.accounts a WHERE i.factory = $1 AND i.id = $2 AND a.id = $3 AND (`+clearHolds+`) IS NOT TRUE`, a.id, id, account, a.Name)
		return err
	})
}

func (s *Server) Issue(ctx context.Context, account int64, factory, id string) (i cloud.Issue, err error) {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return i, err
	}
	err = s.pool.QueryRow(ctx, "SELECT "+issueOf+entriesOf+`cloud.issue_entries e WHERE e.factory = i.factory AND e.issue = i.id)) FROM cloud.issues i
		WHERE i.factory = $1 AND i.id = $2 AND (i.ended IS NULL OR i.ended > clock_timestamp() - $3::interval)`, a.id, id, cloud.IssueLife).Scan(&i)
	return i, missing(err)
}

func (s *Server) Ended(ctx context.Context, account int64, factory string, skip, most int) ([]cloud.Issue, error) {
	a, err := s.sees(ctx, account, factory)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+issueOf+`) FROM cloud.issues i WHERE i.factory = $1 AND i.ended > clock_timestamp() - $2::interval ORDER BY i.ended DESC, i.id LIMIT $3 OFFSET $4`, a.id, cloud.IssueLife, most, skip)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[cloud.Issue])
}
