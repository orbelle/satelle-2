package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/ledger"
)

const leftAlone = time.Minute

var (
	errNotMine = errors.New("another program fills these rows, or they are filled")

	unfilled = `SELECT f.id, l.filled IS NOT NULL FROM cloud.factories f LEFT JOIN cloud.live l ON l.factory = f.id LEFT JOIN cloud.replays r ON r.factory = f.id
		WHERE l.filled IS NULL AND (r.told IS NULL OR r.told < clock_timestamp() - $2::interval)
		OR l.filled IS NOT NULL AND (l.filling IS NOT NULL OR l.named IS DISTINCT FROM l.sequence OR l.added IS DISTINCT FROM l.sequence OR l.turned_to IS DISTINCT FROM l.sequence OR l.stopped IS NOT NULL AND l.program <> $1
			OR EXISTS (SELECT FROM cloud.live_items i WHERE i.factory = f.id AND i.tale IS NULL) OR EXISTS (SELECT FROM cloud.live_items i WHERE i.factory = f.id AND i.written_by < ` + fmt.Sprint(taleSince) + `)
			OR EXISTS (SELECT FROM cloud.live_items i WHERE i.factory = f.id AND i.stopped IS NOT NULL AND i.program <> $1)) ORDER BY f.id`
)

type Unfilled struct {
	Factory int64
	Filled  bool
}

func (s *Server) Unfilled(ctx context.Context) ([]Unfilled, error) {
	rows, err := s.lives.Query(ctx, unfilled, s.by.program, leftAlone)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Unfilled])
}

func (s *Server) Fill(ctx context.Context, u Unfilled, rest func()) error {
	if !u.Filled {
		run, err := s.replay(ctx, u.Factory, true)
		if errors.Is(err, errNotMine) {
			return nil
		}
		if err != nil {
			return err
		}
		return run(ctx, rest)
	}
	for _, part := range []func(context.Context, int64) (bool, error){s.catchesUp, s.names, s.addsBeside, s.addsTales, s.mends} {
		for more := true; more; rest() {
			var err error
			if more, err = part(ctx, u.Factory); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) mends(ctx context.Context, factory int64) (more bool, err error) {
	return false, s.underLock(ctx, factory, func(w *liveWriter) error {
		if err := w.again(); err != nil {
			return err
		}
		return w.turns()
	})
}

func (w *liveWriter) turns() error {
	head, _, err := w.begins(nil, nil)
	if err != nil || head.Turns != nil && head.Turns.To == head.Sequence {
		return err
	}
	if err := w.turning(&head); err != nil {
		return err
	}
	of, at := turnsOf(head.Turns)
	_, err = w.tx.Exec(w.ctx, "UPDATE cloud.live SET turned = $2, turned_to = $3 WHERE factory = $1", w.factory, of, at)
	return err
}

func between(ctx context.Context, q querier, factory int64, from, to uint64, operations []string) ([]ledger.Event, error) {
	rows, err := q.Query(ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 AND sequence <= $3 AND cloud.told(event)->>'Operation' = ANY($4) ORDER BY sequence", factory, int64(from), int64(to), operations)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

type Unread struct{ Read, All uint64 }

func (Unread) Error() string { return "the rows of this factory are being filled" }

func (s *Server) unread(ctx context.Context, factory int64) error {
	var u Unread
	err := s.lives.QueryRow(ctx, "SELECT coalesce((SELECT reached FROM cloud.replays WHERE factory = $1 AND ended IS NULL), 0), coalesce((SELECT sequence FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1), 0)", factory).Scan(&u.Read, &u.All)
	if err != nil {
		return err
	}
	return u
}
