package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	liveName  = "cloud.live"
	lastWords = 5 * time.Second

	beginsReplay = `INSERT INTO cloud.replays AS r (factory, began, told, reached) SELECT id, clock_timestamp(), clock_timestamp(), 0 FROM cloud.factories WHERE id = $1 AND $3 = NOT EXISTS (SELECT FROM cloud.live WHERE factory = $1 AND filled IS NOT NULL) AND EXISTS (SELECT FROM cloud.events WHERE factory = $1)
		ON CONFLICT (factory) DO UPDATE SET (began, told, reached, ended, fault) = (clock_timestamp(), clock_timestamp(), 0, NULL, '') WHERE r.ended IS NOT NULL OR r.told < clock_timestamp() - $2::interval RETURNING began`
	goesOnReplay  = "UPDATE cloud.replays SET told = clock_timestamp() WHERE factory = $1 AND began = $2 AND ended IS NULL"
	reachesReplay = "UPDATE cloud.replays SET reached = coalesce((SELECT sequence FROM cloud.live WHERE factory = $1), 0) WHERE factory = $1"
	endsReplay    = "UPDATE cloud.replays SET told = clock_timestamp(), ended = clock_timestamp(), fault = $3 WHERE factory = $1 AND began = $2 AND ended IS NULL"
	columnsOf     = "SELECT string_agg(quote_ident(attname), ', ' ORDER BY attnum) FROM pg_attribute WHERE attrelid = to_regclass($1) AND attnum > 0 AND NOT attisdropped"
)

var liveTables = []string{liveName + "_values", liveName + "_troubles", liveName + "_strays", liveName + "_events", liveName + "_revisions", liveName + "_schedules", liveName + "_sets", liveName + "_items", liveName}

type remade struct {
	pgx.Tx
	name string
}

func remadeOf(tx pgx.Tx, factory int64) remade {
	return remade{tx, fmt.Sprintf("cloud.remade_%d", factory)}
}

func (r remade) of(text string) string { return strings.ReplaceAll(text, liveName, r.name) }

func (r remade) Exec(ctx context.Context, text string, args ...any) (pgconn.CommandTag, error) {
	return r.Tx.Exec(ctx, r.of(text), args...)
}

func (r remade) Query(ctx context.Context, text string, args ...any) (pgx.Rows, error) {
	return r.Tx.Query(ctx, r.of(text), args...)
}

func (r remade) QueryRow(ctx context.Context, text string, args ...any) pgx.Row {
	return r.Tx.QueryRow(ctx, r.of(text), args...)
}

func (r remade) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	for _, q := range b.QueuedQueries {
		q.SQL = r.of(q.SQL)
	}
	return r.Tx.SendBatch(ctx, b)
}

func (r remade) drops(ctx context.Context) error {
	_, err := r.Exec(ctx, "DROP TABLE IF EXISTS "+strings.Join(liveTables, ", "))
	return err
}

func (r remade) makes(ctx context.Context) error {
	if err := r.drops(ctx); err != nil {
		return err
	}
	for _, table := range liveTables {
		if _, err := r.Tx.Exec(ctx, "CREATE UNLOGGED TABLE "+r.of(table)+" (LIKE "+table+" INCLUDING ALL)"); err != nil {
			return err
		}
	}
	return nil
}

func (r remade) takesOver(ctx context.Context, factory int64) error {
	for _, table := range liveTables {
		if _, err := r.Tx.Exec(ctx, "DELETE FROM "+table+" WHERE factory = $1", factory); err != nil {
			return err
		}
	}
	for _, table := range slices.Backward(liveTables) {
		var columns string
		if err := r.Tx.QueryRow(ctx, columnsOf, r.of(table)).Scan(&columns); err != nil {
			return err
		}
		if _, err := r.Tx.Exec(ctx, "INSERT INTO "+table+" ("+columns+") SELECT "+columns+" FROM "+r.of(table)); err != nil {
			return err
		}
	}
	return r.drops(ctx)
}

type Replay struct {
	Factory int64
	Name    string
	Maker   string
	Last    uint64
	Filled  bool
	Began   *time.Time
	Reached uint64
	Ended   *time.Time
	Fault   string
	CutOff  bool
}

func (r Replay) Runs() bool { return r.Began != nil && r.Ended == nil && !r.CutOff }

func (s *Server) Replays(ctx context.Context) ([]Replay, error) {
	rows, err := s.pool.Query(ctx, "SELECT f.id, f.name, "+calledMaker+`, e.sequence, l.filled IS NOT NULL, r.began, coalesce(r.reached, 0), r.ended, coalesce(r.fault, ''), coalesce(r.ended IS NULL AND r.told < clock_timestamp() - $1::interval, false)
		FROM cloud.factories f CROSS JOIN LATERAL (SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e
		LEFT JOIN cloud.live l ON l.factory = f.id LEFT JOIN cloud.replays r ON r.factory = f.id ORDER BY f.name, f.id`, leftAlone)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Replay])
}

type replaying struct {
	server  *Server
	factory int64
	began   time.Time
	first   bool
	sets    liveSets
}

func (s *Server) Replay(ctx context.Context, factory int64) (run func(ctx context.Context, rest func()) error, err error) {
	return s.replay(ctx, factory, false)
}

func (s *Server) replay(ctx context.Context, factory int64, first bool) (run func(ctx context.Context, rest func()) error, err error) {
	r := &replaying{server: s, factory: factory, first: first}
	err = pgx.BeginFunc(ctx, s.lives, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, beginsReplay, factory, leftAlone, first).Scan(&r.began)
		if errors.Is(err, pgx.ErrNoRows) {
			if first {
				return errNotMine
			}
			return r.refused(ctx, tx)
		}
		if err != nil {
			return err
		}
		return remadeOf(tx, factory).makes(ctx)
	})
	return r.run, err
}

func (r *replaying) refused(ctx context.Context, tx pgx.Tx) error {
	var filled bool
	if err := tx.QueryRow(ctx, "SELECT l.filled IS NOT NULL FROM cloud.factories f LEFT JOIN cloud.live l ON l.factory = f.id WHERE f.id = $1", r.factory).Scan(&filled); err != nil {
		return missing(err)
	}
	if !filled {
		return cloud.Refuse(http.StatusConflict, "The rows of this factory have not been filled for the first time yet.")
	}
	return cloud.Refuse(http.StatusConflict, "The rows of this factory are being written anew already.")
}

func (r *replaying) run(ctx context.Context, rest func()) error {
	err := r.replays(ctx, rest)
	if err == nil || errors.Is(err, errNotMine) {
		return nil
	}
	why := cause(err).Error()
	if ctx.Err() != nil {
		why = "it was cut off, because the program ended"
	}
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastWords)
	defer cancel()
	return errors.Join(err, pgx.BeginFunc(last, r.server.lives, func(tx pgx.Tx) error {
		mine, err := tx.Exec(last, endsReplay, r.factory, r.began, text(why))
		if err != nil || mine.RowsAffected() == 0 {
			return err
		}
		return remadeOf(tx, r.factory).drops(last)
	}))
}

func (r *replaying) replays(ctx context.Context, rest func()) error {
	for ended := false; ; rest() {
		for more := true; more; rest() {
			if err := pgx.BeginFunc(ctx, r.server.lives, func(tx pgx.Tx) (err error) {
				more, err = r.part(&liveWriter{liveRows: &liveRows{ctx: ctx, tx: tx, factory: r.factory}, program: r.server.by.program})
				return err
			}); err != nil {
				return err
			}
		}
		if err := r.server.underLock(ctx, r.factory, func(w *liveWriter) error {
			tx := w.tx
			more, err := r.part(w)
			if ended = !more; err != nil || more {
				return err
			}
			w.raised, w.tx = nil, tx
			return r.ends(ctx, tx)
		}); err != nil || ended {
			return err
		}
	}
}

func (r *replaying) part(w *liveWriter) (more bool, err error) {
	mine, err := w.tx.Exec(w.ctx, goesOnReplay, r.factory, r.began)
	if err != nil {
		return false, err
	}
	if mine.RowsAffected() == 0 {
		return false, errNotMine
	}
	w.tx, w.sets = remadeOf(w.tx, r.factory), &r.sets
	more, err = w.takes(nil, true)
	if w.raised = nil; err != nil {
		return false, unreadable(err)
	}
	_, err = w.tx.Exec(w.ctx, reachesReplay, r.factory)
	return more, err
}

func unreadable(err error) error {
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &kind) {
		return plain("an event of the ledger cannot be read: " + err.Error())
	}
	return err
}

func (r *replaying) ends(ctx context.Context, tx pgx.Tx) error {
	made := remadeOf(tx, r.factory)
	var last, reached int64
	var fault string
	if err := made.QueryRow(ctx, `SELECT e.last, coalesce(l.sequence, 0), coalesce(l.fault, '') FROM (SELECT max(sequence) AS last FROM cloud.events WHERE factory = $1) e
		LEFT JOIN cloud.live l ON l.factory = $1`, r.factory).Scan(&last, &reached, &fault); err != nil {
		return err
	}
	if reached != last && !r.first {
		return plain(fmt.Sprintf("event %d cannot be worked in: %s", reached+1, fault))
	}
	if _, err := made.Exec(ctx, "UPDATE cloud.live SET filled = clock_timestamp() WHERE factory = $1", r.factory); err != nil {
		return err
	}
	if err := made.takesOver(ctx, r.factory); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT cloud.raises($1, $2::text[] || ARRAY(SELECT section FROM cloud.live_sections WHERE factory = $1), $3)", r.factory, sections, last); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, endsReplay, r.factory, r.began, "")
	return err
}
