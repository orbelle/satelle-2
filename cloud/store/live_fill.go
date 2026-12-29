package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	leftAlone = time.Minute

	beginsFilling = `INSERT INTO cloud.live AS l (factory, sequence, hash, at, version, places, placed, worked, crowd, state, written_by, filling) VALUES ($1, 0, '', 'epoch', '', 0, 0, 0, 0, '{}', $2, clock_timestamp())
		ON CONFLICT (factory) DO UPDATE SET filling = clock_timestamp() WHERE l.filled IS NULL AND (l.filling IS NULL OR l.filling < clock_timestamp() - $3::interval) RETURNING filling`
	goesOnFilling = "UPDATE cloud.live SET filling = clock_timestamp() WHERE factory = $1 AND filled IS NULL AND filling = $2 RETURNING filling"
	endsFilling   = "UPDATE cloud.live SET filled = clock_timestamp(), filling = NULL WHERE factory = $1"
	leavesFilling = "UPDATE cloud.live SET filling = NULL WHERE factory = $1 AND filling = $2"

	conflicts = "40001"
)

var errNotMine = errors.New("another program fills these rows, or they are filled")

type FillPart struct {
	engine.LiveChange
	Last bool
}

type fillTurn struct {
	server  *Server
	factory int64
	since   time.Time
}

func (t *fillTurn) goesOn(ctx context.Context, tx pgx.Tx) error {
	text, args := goesOnFilling, []any{t.factory, t.since}
	if t.since.IsZero() {
		text, args = beginsFilling, []any{t.factory, len(Schema), leftAlone}
	}
	err := tx.QueryRow(ctx, text, args...).Scan(&t.since)
	var refused *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &refused) && refused.Code == conflicts {
		return errNotMine
	}
	return err
}

func (t *fillTurn) part(ctx context.Context, form string, part func(o *State) (FillPart, error)) (last bool, err error) {
	was := t.since
	err = pgx.BeginTxFunc(ctx, t.server.states, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if err := t.goesOn(ctx, tx); err != nil {
			return err
		}
		o := &State{ctx: ctx, server: t.server, tx: tx, factory: t.factory, form: form}
		if err := o.stated(); err != nil {
			return err
		}
		if !o.Made || o.Remake {
			former, err := o.Former()
			if err != nil {
				return err
			}
			if former == nil {
				return errNotMine
			}
			o = former
		}
		p, err := part(o)
		if err != nil {
			return err
		}
		last = p.Last
		return tx.SendBatch(ctx, putsPart(t.factory, p)).Close()
	})
	if err != nil {
		t.since = was
	}
	return last, err
}

func putsPart(factory int64, p FillPart) *pgx.Batch {
	var ids []string
	for _, it := range p.Items {
		ids = append(ids, it.ID)
	}
	b := &pgx.Batch{}
	b.Queue("DELETE FROM cloud.live_revisions WHERE factory = $1 AND item = ANY($2)", factory, ids)
	b.Queue("DELETE FROM cloud.live_items WHERE factory = $1 AND id = ANY($2)", factory, ids)
	b.Queue("DELETE FROM cloud.live_schedules WHERE factory = $1", factory)
	b.Queue("UPDATE cloud.live SET state = '{}' WHERE factory = $1", factory)
	if !p.Last {
		p.LiveHead = engine.LiveHead{Sequence: p.Sequence, State: json.RawMessage("{}")}
	}
	b.QueuedQueries = append(b.QueuedQueries, putsChange(factory, p.LiveChange, "", func(engine.LiveItem) string { return "" }, false).QueuedQueries...)
	return b
}

func (t *fillTurn) catchesUp(ctx context.Context) (more bool, err error) {
	was := t.since
	err = t.server.underLock(ctx, t.factory, func(w *liveWriter) error {
		if err := t.goesOn(ctx, w.tx); err != nil {
			return err
		}
		if more, err = w.takes(nil, true); err != nil || more {
			return err
		}
		_, err := w.tx.Exec(ctx, endsFilling, t.factory)
		return err
	})
	if err != nil {
		t.since = was
	}
	return more, err
}

func (s *Server) Fill(ctx context.Context, factory int64, form string, part func(o *State) (FillPart, error), rest func()) (err error) {
	t := &fillTurn{server: s, factory: factory}
	defer func() {
		if errors.Is(err, errNotMine) {
			err = nil
		}
		if err != nil && !t.since.IsZero() {
			_, left := s.states.Exec(context.WithoutCancel(ctx), leavesFilling, factory, t.since)
			err = cmp.Or(err, left)
		}
	}()
	for last := false; !last; rest() {
		if last, err = t.part(ctx, form, part); err != nil {
			return err
		}
	}
	for more := true; more; rest() {
		if more, err = t.catchesUp(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (o *State) After(sequence uint64, each func(ledger.Event) error) error {
	return o.each(each, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 AND sequence <= $3 ORDER BY sequence", int64(sequence), int64(o.Sequence))
}

func (o *State) Named(from, to uint64, operations []string, each func(ledger.Event) error) error {
	return o.each(each, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 AND sequence <= $3 AND event::json->>'Operation' = ANY($4) ORDER BY sequence", int64(from), int64(to), operations)
}

func (o *State) Revised(sequences []uint64) ([]ledger.Event, error) {
	rows, err := o.tx.Query(o.ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence = ANY($2) AND strpos(event, 'Paths') <> 0 ORDER BY sequence", o.factory, sequences)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

func (o *State) each(each func(ledger.Event) error, text string, args ...any) error {
	rows, err := o.tx.Query(o.ctx, text, append([]any{o.factory}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := event(rows)
		if err == nil {
			err = each(e)
		}
		if err != nil {
			return err
		}
	}
	return rows.Err()
}
