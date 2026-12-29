package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
)

const ofCopy = " WHERE name = $1 AND copy = $2"

func (h *Hub) Tell(ctx context.Context, c cloud.Copy) error {
	health, err := json.Marshal(c.Health)
	if err != nil {
		return err
	}
	times, numbers, texts := make([]time.Time, len(c.Lines)), make([]int64, len(c.Lines)), make([]string, len(c.Lines))
	for i, l := range c.Lines {
		times[i], numbers[i], texts[i] = l.At, l.N, l.Text
	}
	return pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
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
	rows, err := s.pool.Query(ctx, `SELECT copy, heard, heard <= clock_timestamp() - interval '1 minute', health, figures,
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
