package store

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	deleting = 10 * time.Second
	settling = 3 * deleting

	stillHas = `EXISTS (SELECT FROM cloud.acts a, jsonb_array_elements(a.act->'attachments') WITH ORDINALITY f (file, n)
		WHERE a.factory = $1 AND a.act->'attachments' IS NOT NULL AND f.file->>'sha256' = $2
		AND NOT EXISTS (SELECT FROM cloud.detached d WHERE d.factory = a.factory AND d.act = a.id AND d.n = f.n))`
	lockContent = "SELECT pg_advisory_xact_lock(hashtextextended($2, $1))"
	sendDetach  = "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) "
)

var errLost = cloud.Refuse(http.StatusConflict, "One of the files was taken away elsewhere while this was sent, and nothing was sent. Go back and send it again.")

type Content struct {
	factory int64
	sum     string
}

func (s *Server) Now(ctx context.Context) (now time.Time, err error) {
	err = s.pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now)
	return now, err
}

func sums(files []ledger.Attachment) (all []string) {
	for _, f := range files {
		all = append(all, f.SHA256)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func lostSince(ctx context.Context, tx pgx.Tx, factory int64, files []ledger.Attachment, since time.Time) (lost bool, err error) {
	all := sums(files)
	for _, sum := range all {
		if _, err := tx.Exec(ctx, lockContent, factory, sum); err != nil {
			return false, err
		}
	}
	if since.IsZero() {
		return false, nil
	}
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.detached WHERE factory = $1 AND sha256 = ANY($2) AND tried > $3)", factory, all, since).Scan(&lost)
	return lost, err
}

func keptAgain(ctx context.Context, tx pgx.Tx, factory int64, files []ledger.Attachment) error {
	if len(files) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE cloud.detached SET gone = NULL, next = clock_timestamp() WHERE factory = $1 AND sha256 = ANY($2) AND gone IS NOT NULL", factory, sums(files))
	return err
}

func (s *Server) Detach(ctx context.Context, account Account, factory string, a cloud.Act, act string, n int, sum string) (c Content, err error) {
	err = s.inFactory(ctx, account, factory, act, func(tx pgx.Tx, in Access) error {
		c = Content{in.id, sum}
		text, err := in.told(a, account.Principal)
		if err != nil {
			return err
		}
		made, err := tx.Exec(ctx, "INSERT INTO cloud.detached (factory, act, n, sha256, account, principal, detach, sent) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT DO NOTHING",
			in.id, act, n, sum, account.ID, account.Principal, string(text), a.For != 0)
		if err != nil || made.RowsAffected() == 0 || a.For == 0 {
			return err
		}
		_, err = tx.Exec(ctx, sendDetach+"VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING", in.id, a.ID, account.ID, account.Principal, a.About, string(text))
		return err
	})
	return c, err
}

func (s *Server) Detached(ctx context.Context, account int64, factory string) ([]cloud.Detached, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT act, n, principal, at, gone IS NOT NULL FROM cloud.detached WHERE factory = $1", a.id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cloud.Detached])
}

func (s *Server) SendDetached(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `WITH due AS (
			UPDATE cloud.detached d SET sent = true FROM cloud.acts a LEFT JOIN cloud.events e ON e.factory = a.factory AND e.sequence = a.event
			WHERE NOT d.sent AND a.factory = d.factory AND a.id = d.act AND (a.event IS NOT NULL OR a.back IS NOT NULL AND NOT a.handed AND a.act->>'what' <> '`+cloud.ActReply+`')
			RETURNING d.factory, d.account, d.principal, d.detach || jsonb_build_object('for', a.event, 'about', e.event::json->>'Subject') AS detach, strpos(e.event::json->>'Evidence', '"Attachments":[') > 0 AS came)
, put AS (`+sendDetach+`SELECT factory, detach->>'id', account, principal, detach->>'about', detach FROM due WHERE came ON CONFLICT DO NOTHING RETURNING factory, subject)
		SELECT cloud.raises(factory, names, 0) FROM (SELECT factory, array_agg('`+itemSection+`' || subject) || $1::text[] AS names FROM put GROUP BY factory ORDER BY factory) f`, raisedByAct(""))
	return err
}

func (s *Server) DueContent(ctx context.Context) ([]Content, error) {
	rows, err := s.pool.Query(ctx, "SELECT DISTINCT factory, sha256 FROM cloud.detached WHERE gone IS NULL AND next <= clock_timestamp()")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Content, err error) {
		err = row.Scan(&c.factory, &c.sum)
		return c, err
	})
}

func raisesDetached(ctx context.Context, tx pgx.Tx, c Content) error {
	rows, err := tx.Query(ctx, "SELECT DISTINCT a.subject FROM cloud.detached d JOIN cloud.acts a ON a.factory = d.factory AND a.id = d.act WHERE d.factory = $1 AND d.sha256 = $2", c.factory, c.sum)
	if err != nil {
		return err
	}
	about, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var names []string
	for _, item := range about {
		names = append(names, raisedByAct(item)...)
	}
	return raises(ctx, tx, c.factory, 0, names...)
}

func (s *Server) DropContent(ctx context.Context, c Content, drop func(ctx context.Context, key string) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settling)
	defer cancel()
	var kept error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockContent, c.factory, c.sum); err != nil {
			return err
		}
		var open, has bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.detached WHERE factory = $1 AND sha256 = $2 AND gone IS NULL), "+stillHas, c.factory, c.sum).Scan(&open, &has); err != nil || !open {
			return err
		}
		if has {
			_, err := tx.Exec(ctx, "UPDATE cloud.detached SET gone = clock_timestamp() WHERE factory = $1 AND sha256 = $2 AND gone IS NULL", c.factory, c.sum)
			return cmp.Or(err, raisesDetached(ctx, tx, c))
		}
		asking, cancel := context.WithTimeout(ctx, deleting)
		defer cancel()
		how := "gone = clock_timestamp()"
		if kept = drop(asking, Access{id: c.factory}.Content(c.sum)); kept != nil {
			how = "tries = tries + 1, next = clock_timestamp() + least(interval '5 minutes', interval '2 seconds' * 2 ^ least(tries, 8))"
		}
		_, err := tx.Exec(ctx, "UPDATE cloud.detached SET tried = clock_timestamp(), "+how+" WHERE factory = $1 AND sha256 = $2 AND gone IS NULL", c.factory, c.sum)
		return cmp.Or(err, raisesDetached(ctx, tx, c))
	})
	if err != nil {
		return err
	}
	return kept
}
