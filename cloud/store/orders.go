package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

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
		if err := f.runOut(ctx); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, "DELETE FROM cloud.orders WHERE factory = $1 AND id = $2 AND command IS NULL AND answer IS NOT NULL RETURNING answer", f.id, o.ID).Scan(&a)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		a = cloud.Answer{ID: o.ID}
		kept, err := tx.Exec(ctx, "INSERT INTO cloud.orders (factory, id, until, asked) VALUES ($1, $2, $3, $4) ON CONFLICT (factory, id) DO UPDATE SET until = $3 WHERE cloud.orders.command IS NULL",
			f.id, o.ID, f.now.Add(Lease), string(asked))
		if err == nil && kept.RowsAffected() == 0 {
			err = errOther
		}
		return err
	})
	return a, err
}

var (
	errOther     = cloud.Refuse(http.StatusConflict, "this ID was used for something else, and nothing was sent")
	errNoCommand = cloud.Refuse(http.StatusNotFound, "this machine has no command with this ID, or it ran out")
)

func (f *factory) runOut(ctx context.Context) error {
	_, err := f.tx.Exec(ctx, "DELETE FROM cloud.orders WHERE factory = $1 AND until <= $2", f.id, f.now)
	return err
}

func (f *factory) commanded(ctx context.Context, id string, withdraws bool) (a cloud.Answer, withdrawn bool, err error) {
	var answer *cloud.Answer
	var handed bool
	err = f.tx.QueryRow(ctx, `UPDATE cloud.orders SET until = CASE WHEN answer IS NULL THEN $4 ELSE until END, withdrawn = withdrawn OR $5
		WHERE factory = $1 AND id = $2 AND host = $3 RETURNING answer, handed, withdrawn`,
		f.id, id, f.who.Host, f.now.Add(Lease), withdraws).Scan(&answer, &handed, &withdrawn)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, false, errNoCommand
	}
	if answer != nil {
		a = *answer
	}
	a.ID, a.Handed = id, handed
	return a, withdrawn, err
}

func (h *Hub) onCommand(ctx context.Context, who Machine, name string, do func(f *factory) error) error {
	return pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		f, err := heldStill(ctx, tx, who, name)
		if err != nil {
			return err
		}
		if err := f.runOut(ctx); err != nil {
			return err
		}
		return do(f)
	})
}

func (h *Hub) Command(ctx context.Context, who Machine, name string, c cloud.Command) (a cloud.Answer, err error) {
	err = h.onCommand(ctx, who, name, func(f *factory) error {
		if who.Works {
			return cloud.Refuse(http.StatusForbidden, "this machine is signed in with a key for work, and gives no command")
		}
		if f.does == staff.Watch {
			return cloud.Refuse(http.StatusForbidden, "this machine only watches the factory, and gives no command")
		}
		var withdrawn bool
		a, withdrawn, err = f.commanded(ctx, c.ID, false)
		if withdrawn {
			return cloud.Refuse(http.StatusConflict, "this command was withdrawn")
		}
		if !errors.Is(err, errNoCommand) {
			return err
		}
		a = cloud.Answer{ID: c.ID}
		return f.command(ctx, c)
	})
	return a, err
}

func (f *factory) command(ctx context.Context, c cloud.Command) error {
	if !f.valid() {
		return cloud.Refuse(http.StatusConflict, "no machine is the orchestrator now, and the command was not carried out")
	}
	var able bool
	c.Host = f.who.Host
	if err := f.tx.QueryRow(ctx, "SELECT coalesce((SELECT commands FROM cloud.hosts WHERE factory = $1 AND host = $2), false), "+signedInBy+" FROM cloud.credentials c, (SELECT $1::bigint AS factory) h WHERE c.id = $3",
		f.id, f.prime, c.Host).Scan(&able, &c.Account); err != nil {
		return err
	}
	if !able {
		return cloud.Refuse(http.StatusConflict, "the orchestrator does not carry out commands of other machines: it needs a newer satelle")
	}
	text, err := json.Marshal(c)
	if err != nil {
		return err
	}
	kept, err := f.tx.Exec(ctx, "INSERT INTO cloud.orders (factory, id, until, asked, host, command) VALUES ($1, $2, $3, '{}', $4, $5) ON CONFLICT DO NOTHING",
		f.id, c.ID, f.now.Add(Lease), c.Host, string(text))
	if err == nil && kept.RowsAffected() == 0 {
		err = errOther
	}
	return err
}

func (h *Hub) Commanded(ctx context.Context, who Machine, name, id string) (a cloud.Answer, err error) {
	return h.again(ctx, who, name, id, false)
}

func (h *Hub) Withdraw(ctx context.Context, who Machine, name, id string) (a cloud.Answer, err error) {
	return h.again(ctx, who, name, id, true)
}

func (h *Hub) again(ctx context.Context, who Machine, name, id string, withdraws bool) (a cloud.Answer, err error) {
	err = h.onCommand(ctx, who, name, func(f *factory) error {
		a, _, err = f.commanded(ctx, id, withdraws)
		return err
	})
	return a, err
}

func (f *factory) commands(ctx context.Context) ([]cloud.Command, error) {
	rows, err := f.tx.Query(ctx, `WITH given AS (UPDATE cloud.orders SET handed = true
		WHERE factory = $1 AND command IS NOT NULL AND answer IS NULL AND NOT withdrawn AND until > $2 RETURNING command, made, id)
		SELECT command FROM given ORDER BY made, id`, f.id, f.now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[cloud.Command])
}

func (f *factory) orders(ctx context.Context, answers []cloud.Answer) ([]cloud.Order, error) {
	for _, a := range answers {
		a.Refused = strings.ReplaceAll(a.Refused, "\x00", "\uFFFD")
		text, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		if _, err := f.tx.Exec(ctx, "UPDATE cloud.orders SET answer = $3 WHERE factory = $1 AND id = $2 AND answer IS NULL", f.id, a.ID, string(text)); err != nil {
			return nil, err
		}
	}
	rows, err := f.tx.Query(ctx, "SELECT asked FROM cloud.orders WHERE factory = $1 AND command IS NULL AND answer IS NULL AND until > $2 ORDER BY made, id", f.id, f.now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[cloud.Order])
}
