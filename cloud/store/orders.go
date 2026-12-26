package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

func (h *Hub) Order(ctx context.Context, who Machine, name string, o cloud.Order) (a cloud.Answer, err error) {
	o.Host = who.Host
	asked, err := json.Marshal(o)
	if err != nil {
		return a, err
	}
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		f, err := heldStill(ctx, tx, who, name)
		if err != nil {
			return err
		}
		if f.does == staff.Watch {
			return cloud.Refuse(http.StatusForbidden, "this machine only watches the factory, and gives no order")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.orders WHERE factory = $1 AND until <= $2", f.id, f.now); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, "DELETE FROM cloud.orders WHERE factory = $1 AND id = $2 AND answer IS NOT NULL RETURNING answer", f.id, o.ID).Scan(&a)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		a = cloud.Answer{ID: o.ID}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.orders (factory, id, until, asked) VALUES ($1, $2, $3, $4) ON CONFLICT (factory, id) DO UPDATE SET until = $3",
			f.id, o.ID, f.now.Add(Lease), string(asked))
		return err
	})
	return a, err
}

func (f *factory) orders(ctx context.Context, answers []cloud.Answer) ([]cloud.Order, error) {
	for _, a := range answers {
		text, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		if _, err := f.tx.Exec(ctx, "UPDATE cloud.orders SET answer = $3 WHERE factory = $1 AND id = $2 AND answer IS NULL", f.id, a.ID, string(text)); err != nil {
			return nil, err
		}
	}
	rows, err := f.tx.Query(ctx, "SELECT asked FROM cloud.orders WHERE factory = $1 AND answer IS NULL AND until > $2 ORDER BY made, id", f.id, f.now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[cloud.Order])
}
