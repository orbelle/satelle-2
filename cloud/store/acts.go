package store

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	actColumns = "a.act, a.id, a.principal, a.subject, a.made, a.handed, a.back IS NOT NULL, coalesce(a.event, 0)"
	actOpen    = "a.event IS NULL AND (a.handed OR a.back IS NULL)"
)

func collectActs(rows pgx.Rows, err error) ([]cloud.Act, error) {
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a cloud.Act, err error) {
		err = row.Scan(&a, &a.ID, &a.By, &a.About, &a.Made, &a.Handed, &a.Back, &a.Event)
		return a, err
	})
	slices.SortFunc(found, func(a, b cloud.Act) int { return cmp.Or(a.Made.Compare(b.Made), cmp.Compare(a.ID, b.ID)) })
	return found, err
}

func (s *Server) Send(ctx context.Context, account Account, factory string, a cloud.Act) error {
	id, err := factoryID(ctx, s.pool, account.ID, factory)
	if err != nil {
		return err
	}
	text, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING",
		id, a.ID, account.ID, account.Principal, a.About, string(text))
	return err
}

func (s *Server) Acts(ctx context.Context, account int64, factory string, about ...string) ([]cloud.Act, error) {
	return collectActs(s.pool.Query(ctx, `WITH f AS (SELECT id FROM cloud.factories WHERE account = $1 AND name = $2),
		newest AS (SELECT n.id FROM f, unnest($3::text[]) s, LATERAL (SELECT id FROM cloud.acts WHERE factory = f.id AND subject = s ORDER BY made DESC, id DESC LIMIT 1) n)
		SELECT `+actColumns+` FROM cloud.acts a JOIN f ON a.factory = f.id
		WHERE a.id = ANY($3) OR a.id IN (SELECT id FROM newest) OR a.subject = ANY($3) AND `+actOpen, account, factory, about))
}

func (s *Server) TakeBack(ctx context.Context, account int64, factory, act string) error {
	_, err := s.pool.Exec(ctx, `UPDATE cloud.acts a SET back = clock_timestamp() FROM cloud.factories f
		WHERE f.account = $1 AND f.name = $2 AND a.factory = f.id AND a.id = $3 AND a.back IS NULL AND a.event IS NULL`, account, factory, act)
	return err
}

func (f *factory) acts(ctx context.Context) ([]cloud.Act, error) {
	return collectActs(f.tx.Query(ctx, "UPDATE cloud.acts a SET handed = true WHERE a.factory = $1 AND "+actOpen+" RETURNING "+actColumns, f.id))
}

func (f *factory) sentByPeople(ctx context.Context, fresh []ledger.Event) error {
	if !f.who.Works {
		return nil
	}
	var ids, names []string
	for _, e := range fresh {
		if e.ActorKind == ledger.KindPerson {
			ids = append(ids, e.Session)
			names = append(names, e.Actor)
		}
	}
	var sent int
	err := f.tx.QueryRow(ctx, `SELECT count(*) FROM cloud.acts WHERE factory = $1 AND handed AND event IS NULL
		AND (id, principal) IN (SELECT * FROM unnest($2::text[], $3::text[]))`, f.id, ids, names).Scan(&sent)
	if err == nil && sent != len(ids) {
		err = ErrPerson
	}
	return err
}

func (f *factory) settle(ctx context.Context, fresh []ledger.Event) error {
	var ids []string
	var sequences []int64
	for _, e := range fresh {
		if e.Session != "" {
			ids = append(ids, e.Session)
			sequences = append(sequences, int64(e.Sequence))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := f.tx.Exec(ctx, `UPDATE cloud.acts a SET event = d.sequence FROM unnest($2::text[], $3::bigint[]) d (id, sequence)
		WHERE a.factory = $1 AND a.id = d.id AND a.event IS NULL`, f.id, ids, sequences)
	return err
}
