package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	actColumns = "a.act, a.id, a.principal, a.subject, a.made, a.handed, a.back IS NOT NULL, coalesce(a.event, 0), a.person, a.back_by, a.back"
	actOpen    = "a.event IS NULL AND (a.handed OR a.back IS NULL)"
	toHand     = "a.event IS NULL AND (a.handed OR a.back IS NULL OR a.act->>'what' = '" + cloud.ActReply + "')"
	unasked    = "act->>'what' NOT IN ('" + cloud.ActMember + "', '" + cloud.ActAlert + "', '" + cloud.ActMail + "', '" + cloud.ActLetter + "', '" + cloud.ActGitHub + "', '" + cloud.ActMachine + "', '" + cloud.ActKey + "', '" + cloud.ActIssue + "', '" + cloud.ActDetach + "', '" + ofSlack + "')"
	ofSlack    = cloud.ActHeard + "', '" + cloud.ActCarried + "', '" + cloud.ActSlack
	ofService  = "(a.act->>'what' = '" + cloud.ActAlert + "' OR coalesce((a.act->>'service')::boolean, false))"
	notTaken   = "NOT EXISTS (SELECT FROM cloud.acts t WHERE t.factory = p.factory AND t.id = p.id)"
)

var (
	ErrNoChange  = errors.New("this client may not change this factory")
	ErrReused    = cloud.Refuse(http.StatusConflict, "This key was used for another act. Send this one with a new key.")
	ErrTakenBack = cloud.Refuse(http.StatusConflict, "This was taken back, and nobody asks for it any more.")
	ErrNotSent   = cloud.Refuse(http.StatusNotFound, "This client sent no such act in this factory.")
)

func collectActs(rows pgx.Rows, err error, more ...func(*cloud.Act) any) ([]cloud.Act, error) {
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a cloud.Act, err error) {
		var back *time.Time
		into := []any{&a, &a.ID, &a.By, &a.About, &a.Made, &a.Handed, &a.Back, &a.Event, &a.Person, &a.BackBy, &back}
		for _, one := range more {
			into = append(into, one(&a))
		}
		if err = row.Scan(into...); back != nil {
			a.BackAt = *back
		}
		return a, err
	})
	slices.SortFunc(found, func(a, b cloud.Act) int { return cmp.Or(a.Made.Compare(b.Made), cmp.Compare(a.ID, b.ID)) })
	return found, err
}

func (s *Server) onAct(ctx context.Context, account Account, factory, act string, do func(tx pgx.Tx, factory int64) error) error {
	return s.inFactory(ctx, account, factory, act, func(tx pgx.Tx, a Access) error { return do(tx, a.id) })
}

func (s *Server) inFactory(ctx context.Context, account Account, factory, act string, do func(tx pgx.Tx, a Access) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		a, err := s.access(ctx, tx, account.ID, factory)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, $2))", act, a.id); err != nil {
			return err
		}
		if err := do(tx, a); err != nil {
			return err
		}
		return raisesActs(ctx, tx, a.id, act)
	})
}

func mayChange(ctx context.Context, tx pgx.Tx, client, factory int64) error {
	err := tx.QueryRow(ctx, "SELECT client FROM cloud.client_factories WHERE client = $1 AND factory = $2 FOR SHARE", client, factory).Scan(&client)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoChange
	}
	return err
}

func (a Access) told(act cloud.Act, person string) ([]byte, error) {
	if _, named := a.crew.People[person]; !named && len(a.crew.Roles) != 0 && a.maker() == person {
		act.Maker = person
	}
	return json.Marshal(act)
}

func (s *Server) Send(ctx context.Context, account Account, factory string, a cloud.Act) error {
	return s.SendKept(ctx, account, factory, a, time.Time{})
}

func (s *Server) SendKept(ctx context.Context, account Account, factory string, a cloud.Act, since time.Time) error {
	var lost bool
	err := s.inFactory(ctx, account, factory, a.ID, func(tx pgx.Tx, in Access) error {
		id := in.id
		text, err := in.told(a, account.Principal)
		if err != nil {
			return err
		}
		if len(a.Attachments) != 0 {
			var takes bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.primes p JOIN cloud.hosts h ON h.factory = p.factory AND h.host = p.host WHERE p.factory = $1 AND p.until > clock_timestamp() AND h.attachments)", id).Scan(&takes); err != nil {
				return err
			}
			if !takes {
				return cloud.ErrNoFiles
			}
			if lost, err = lostSince(ctx, tx, id, a.Attachments, since); err != nil {
				return err
			}
		}
		var back bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.proposals WHERE factory = $1 AND id = $2 AND back IS NOT NULL)", id, a.ID).Scan(&back); err != nil {
			return err
		}
		if back {
			return ErrTakenBack
		}
		if !lost {
			stored, err := tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING",
				id, a.ID, account.ID, account.Principal, a.About, string(text))
			if err != nil || stored.RowsAffected() != 0 {
				return err
			}
		}
		return keptAgain(ctx, tx, id, a.Attachments)
	})
	if err == nil && lost {
		err = errLost
	}
	return err
}

func (s *Server) SendFor(ctx context.Context, client int64, account Account, maker, factory string, a cloud.Act, proposed bool) error {
	text, err := json.Marshal(a)
	if err != nil {
		return err
	}
	into := "cloud.acts"
	if proposed {
		into = "cloud.proposals"
	}
	return s.inFactory(ctx, account, factory, a.ID, func(tx pgx.Tx, in Access) error {
		id := in.id
		var same bool
		err := tx.QueryRow(ctx, `SELECT client IS NOT DISTINCT FROM $3 AND act - 'maker' = $4::jsonb FROM (
			SELECT 1 AS place, client, act FROM cloud.proposals WHERE factory = $1 AND id = $2
			UNION ALL SELECT 2, client, act FROM cloud.acts WHERE factory = $1 AND id = $2) held ORDER BY place LIMIT 1`, id, a.ID, client, string(text)).Scan(&same)
		switch {
		case err == nil && same:
			return nil
		case err == nil:
			return ErrReused
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if err := mayChange(ctx, tx, client, id); err != nil {
			return err
		}
		text, err := in.told(a, account.Principal)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO "+into+" (factory, id, account, client, principal, person, subject, act) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)",
			id, a.ID, account.ID, client, maker, account.Principal, a.About, string(text))
		return err
	})
}

func (s *Server) Acts(ctx context.Context, account int64, factory string, about ...string) ([]cloud.Act, error) {
	return actsIn(ctx, s.pool, "SELECT id FROM cloud.factories f WHERE name = $2 AND "+opens+" ORDER BY account <> $1 LIMIT 1", "", account, factory, about)
}

func actsIn(ctx context.Context, q querier, of, more string, args ...any) ([]cloud.Act, error) {
	rows, err := q.Query(ctx, `WITH f AS (`+of+`),
		newest AS (SELECT n.id FROM f, unnest($3::text[]) s, LATERAL (SELECT id FROM (
			(SELECT id, made FROM cloud.acts WHERE factory = f.id AND subject = s AND `+unasked+` ORDER BY made DESC, id DESC LIMIT 1)
			UNION ALL (SELECT id, made FROM cloud.proposals p WHERE factory = f.id AND subject = s AND `+notTaken+` ORDER BY made DESC, id DESC LIMIT 1)) both_of
			ORDER BY made DESC, id DESC LIMIT 1) n)
		SELECT `+actColumns+`, coalesce(p.principal, '') FROM cloud.acts a JOIN f ON a.factory = f.id LEFT JOIN cloud.proposals p ON p.factory = a.factory AND p.id = a.id
		WHERE a.`+unasked+` AND (a.id = ANY($3) OR a.id IN (SELECT id FROM newest) OR a.subject = ANY($3) AND `+actOpen+more+`)
		UNION ALL SELECT p.act, p.id, p.principal, p.subject, p.made, false, p.back IS NOT NULL, 0, p.person, p.back_by, p.back, p.principal FROM cloud.proposals p JOIN f ON p.factory = f.id
		WHERE (p.id = ANY($3) OR p.id IN (SELECT id FROM newest) OR p.subject = ANY($3) AND p.back IS NULL) AND `+notTaken, args...)
	found, err := collectActs(rows, err, func(a *cloud.Act) any { return &a.Proposed })
	for i := range found {
		found[i].Maker = ""
	}
	return found, err
}

func takeBack(ctx context.Context, tx pgx.Tx, factory int64, act, by string) error {
	if _, err := tx.Exec(ctx, "UPDATE cloud.acts SET back = clock_timestamp(), back_by = $3 WHERE factory = $1 AND id = $2 AND back IS NULL AND event IS NULL AND "+unasked+" AND (NOT handed OR act->>'what' <> '"+cloud.ActReply+"')", factory, act, by); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE cloud.proposals p SET back = clock_timestamp(), back_by = $3 WHERE factory = $1 AND id = $2 AND back IS NULL AND "+notTaken, factory, act, by)
	return err
}

func (s *Server) TakeBack(ctx context.Context, account Account, factory, act string) error {
	back := cloud.Act{ID: cloud.BackOf(act), What: cloud.ActTakeBack, To: act}
	return s.inFactory(ctx, account, factory, act, func(tx pgx.Tx, in Access) error {
		id := in.id
		text, err := in.told(back, account.Principal)
		if err != nil {
			return err
		}
		if err := takeBack(ctx, tx, id, act, account.Principal); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud.acts (factory, id, account, principal, subject, act)
			SELECT factory, $3, $4, $5, subject, $6 FROM cloud.acts WHERE factory = $1 AND id = $2 AND back IS NULL AND act->>'what' = $7 ON CONFLICT DO NOTHING`,
			id, act, back.ID, account.ID, account.Principal, string(text), cloud.ActReply)
		return err
	})
}

func (s *Server) TakeBackFor(ctx context.Context, client int64, account Account, maker, factory, act string) error {
	return s.onAct(ctx, account, factory, act, func(tx pgx.Tx, id int64) error {
		if err := mayChange(ctx, tx, client, id); err != nil {
			return err
		}
		var sent, confirmed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM cloud.acts WHERE factory = $1 AND id = $2 AND client = $3)
			OR EXISTS (SELECT FROM cloud.proposals WHERE factory = $1 AND id = $2 AND client = $3),
			EXISTS (SELECT FROM cloud.acts WHERE factory = $1 AND id = $2 AND client IS NULL)`, id, act, client).Scan(&sent, &confirmed); err != nil {
			return err
		}
		if !sent {
			return ErrNotSent
		}
		if confirmed {
			return nil
		}
		return takeBack(ctx, tx, id, act, maker)
	})
}

const (
	mayHand = "a.factory = $1 AND (a.person = '' OR $2) AND ($3 OR a.act->>'what' <> '" + cloud.ActMember + "') AND ($4 OR NOT " + ofService + ") AND ($5 OR a.act->>'what' <> '" + cloud.ActMail + "') AND ($6 OR a.act->>'what' <> '" + cloud.ActLetter + "') AND ($7 OR a.act->>'what' NOT IN ('" + ofSlack + "')) AND ($8 OR a.act->>'what' <> '" + cloud.ActGitHub + "') AND ($9 OR a.act->>'what' <> '" + cloud.ActMachine + "') AND ($10 OR a.act->>'what' <> '" + cloud.ActIssue + "') AND ($11 OR a.act->'attachments' IS NULL AND a.act->>'what' <> '" + cloud.ActDetach + "') AND ($12 OR a.act->>'what' <> '" + cloud.ActKey + "') AND ($13 OR coalesce(a.act->'alert'->>'kind', '') <> '" + cloud.KindQuestion + "') AND ($14 OR NOT coalesce((a.act->>'reader')::boolean, false)) AND " + toHand

	handActs = "UPDATE cloud.acts a SET handed = true WHERE " + mayHand + " RETURNING " + actColumns
	newActs  = "SELECT a.subject FROM cloud.acts a WHERE NOT a.handed AND " + mayHand
)

func (f *factory) acts(b cloud.Beat, acts *[]cloud.Act) {
	for _, about := range f.anew {
		f.raised = append(f.raised, raisedByAct(about)...)
	}
	f.out.Queue(handActs, handedTo(f.id, b)...).Query(func(rows pgx.Rows) (err error) {
		*acts, err = collectActs(rows, nil)
		return err
	})
}

func handedTo(factory int64, b cloud.Beat) []any {
	return []any{factory, b.Clients, b.Members, b.Services, b.Mail, b.Letters, b.Slack, b.GitHub, b.Machines, b.Issues, b.AnswerAttachments, b.Keys, b.Questions, b.Readers}
}

func (f *factory) sent(ctx context.Context, fresh []ledger.Event) error {
	if !f.who.Works {
		return nil
	}
	var persons []string
	for _, e := range fresh {
		if e.ActorKind == ledger.KindPerson && e.Session != "" {
			persons = append(persons, e.Session)
		}
	}
	by := map[string]string{}
	if len(persons) != 0 {
		var err error
		if by, err = f.givenOut(ctx, persons); err != nil {
			return err
		}
	}
	var ids, names []string
	var clients []bool
	for _, e := range fresh {
		if name, given := by[e.Session]; given && e.ActorKind == ledger.KindPerson && name == e.Actor {
			continue
		}
		client := e.ActorKind == ledger.KindAgent && (e.Host == cloud.Web || cloud.ActID(e.Session))
		if client || e.ActorKind == ledger.KindPerson {
			ids = append(ids, e.Session)
			names = append(names, e.Actor)
			clients = append(clients, client)
		}
	}
	var sent int
	err := f.tx.QueryRow(ctx, `SELECT count(*) FROM cloud.acts WHERE factory = $1 AND handed AND event IS NULL
		AND (id, principal, person <> '') IN (SELECT * FROM unnest($2::text[], $3::text[], $4::boolean[]))`, f.id, ids, names, clients).Scan(&sent)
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
	if err != nil {
		return err
	}
	return f.settleMail(ctx, fresh)
}
