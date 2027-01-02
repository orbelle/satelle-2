package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
)

type saysOfItself struct {
	cloud.Health
	cloud.Vitals
}

const (
	ofCopy = " WHERE name = $1 AND copy = $2"
	silent = "heard <= clock_timestamp() - interval '1 minute'"
)

func (h *Hub) Tell(ctx context.Context, c cloud.Copy) error { return tell(ctx, h.pool, c) }

func (s *Server) Tell(ctx context.Context, c cloud.Copy) error { return tell(ctx, s.lives, c) }

func tell(ctx context.Context, pool *pgxpool.Pool, c cloud.Copy) error {
	health, err := json.Marshal(saysOfItself{c.Health, c.Vitals})
	if err != nil {
		return err
	}
	times, numbers, texts := make([]time.Time, len(c.Lines)), make([]int64, len(c.Lines)), make([]string, len(c.Lines))
	for i, l := range c.Lines {
		times[i], numbers[i], texts[i] = l.At, l.N, l.Text
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO cloud.copies (name, copy, heard, health, figures) VALUES ($1, $2, clock_timestamp(), $3::text::jsonb, $4)
			ON CONFLICT (name, copy) DO UPDATE SET heard = excluded.heard, health = excluded.health, figures = excluded.figures`, c.Name, c.ID, string(health), c.Figures); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cloud.copy_lines (name, copy, at, n, text)
			SELECT $1, $2, * FROM unnest($3::timestamptz[], $4::bigint[], $5::text[]) ON CONFLICT DO NOTHING`, c.Name, c.ID, times, numbers, texts); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.copy_lines"+ofCopy+" AND (at, n) <= (SELECT at, n FROM cloud.copy_lines"+ofCopy+" ORDER BY at DESC, n DESC OFFSET $3 LIMIT 1)", c.Name, c.ID, cloud.LinesKept); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM cloud.copies WHERE heard < clock_timestamp() - interval '7 days'")
		return err
	})
}

func (s *Server) Copies(ctx context.Context) ([]cloud.Copy, error) {
	rows, err := s.pool.Query(ctx, `SELECT copy, heard, `+silent+`, health, figures,
		ARRAY(SELECT at FROM cloud.copy_lines l WHERE l.name = c.name AND l.copy = c.copy ORDER BY at, n),
		ARRAY(SELECT n FROM cloud.copy_lines l WHERE l.name = c.name AND l.copy = c.copy ORDER BY at, n),
		ARRAY(SELECT text FROM cloud.copy_lines l WHERE l.name = c.name AND l.copy = c.copy ORDER BY at, n)
		FROM cloud.copies c ORDER BY name, copy`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (c cloud.Copy, err error) {
		var times []time.Time
		var numbers []int64
		var texts []string
		err = row.Scan(&c.ID, &c.Heard, &c.Silent, &c.Health, &c.Figures, &times, &numbers, &texts)
		for i, at := range times {
			c.Lines = append(c.Lines, cloud.Line{At: at, N: numbers[i], Text: texts[i]})
		}
		return c, err
	})
}

func (s *Server) Services(ctx context.Context, in Access) (a cloud.Services, err error) {
	if in.id == 0 {
		return a, cloud.ErrNotFound
	}
	rows, err := s.pool.Query(ctx, "SELECT heard, "+silent+", health FROM cloud.copies ORDER BY name, copy")
	if err != nil {
		return a, err
	}
	if a.Copies, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (c cloud.CopyStands, err error) {
		var said saysOfItself
		err = row.Scan(&c.Heard, &c.Silent, &said)
		c.Name, c.Version, c.Commit, c.Machine, c.Database, c.Vitals = said.Name, said.Version, said.Commit, said.Machine, said.Database, said.Vitals
		return c, err
	}); err != nil {
		return a, err
	}
	var since string
	err = s.pool.QueryRow(ctx, `SELECT e.last - l.at, coalesce((SELECT cloud.told(event)->>'At' FROM cloud.events WHERE factory = $1 AND sequence > l.at ORDER BY sequence LIMIT 1), '')
		FROM (SELECT coalesce((SELECT sequence FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1), 0) AS last) e,
		(SELECT coalesce((SELECT sequence FROM cloud.live WHERE factory = $1 AND filled IS NOT NULL), 0) AS at) l`, in.id).Scan(&a.LiveRows.Behind, &since)
	a.Factory = in.Factory
	a.LiveRows.Since, _ = time.Parse(time.RFC3339Nano, since)
	return a, err
}
