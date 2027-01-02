package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	sentOfFactory  = 50
	sentOfExchange = 5
	referred       = 20

	looked  = time.Minute
	claimed = time.Minute
	keyLife = 23 * time.Hour

	unknownSent = "Resend gave no clear answer for 23 hours, so it is not known whether it was sent"

	letterWritten = "written"
	letterRefused = "refused"
	unfinished    = "state IN ('" + letterWritten + "', '" + staff.Waits + "')"
	postedAt      = "coalesce(posted, unsure)"
)

type Draft struct {
	Factory  string
	Name     string
	Item     string
	Text     string
	ByPerson bool
	To       string
	Subject  string
	Before   []string
	Key      string

	By      string
	Secret  string
	Expires time.Time
}

type Posting struct {
	Key  string
	Mail []byte

	first bool
}

type Outcome struct {
	State  string
	Why    string
	Next   time.Time
	Unsure bool
	Quota  bool
}

type Report struct {
	Key       string
	State     string
	At        time.Time
	Why       string
	MessageID string
	Stops     bool
	Until     time.Time
}

type Stop struct {
	ID      int64
	Address string
	Why     string
	At      time.Time
}

type outgoing struct {
	Message int64
	Item    string
	Person  bool
	State   string
	Act     string
	Key     string
	Mail    string
	Address string
	Reader  string
	Unsure  *time.Time
	Stood   *time.Time
	Why     string
}

const outgoingColumns = "message, item, by_person, state, act, coalesce(key, ''), coalesce(mail, ''), address, reader, unsure, stood, why"

func (f *factory) outgoing(ctx context.Context, fresh []ledger.Event) error {
	for _, e := range fresh {
		var written struct{ Way string }
		if e.Operation != staff.MessageWritten || json.Unmarshal([]byte(e.Evidence), &written) != nil || written.Way != cloud.Mail {
			continue
		}
		if _, err := f.tx.Exec(ctx, `INSERT INTO cloud.outgoing (factory, message, item, by_person)
			SELECT $1, $2, $3, $4 WHERE EXISTS (SELECT FROM cloud.mails WHERE factory = $1 AND item = $3 AND state = 'taken') ON CONFLICT DO NOTHING`,
			f.id, int64(e.Sequence), e.Subject, e.ActorKind == ledger.KindPerson); err != nil {
			return err
		}
	}
	return nil
}

type counter struct {
	tx      pgx.Tx
	factory int64
	now     time.Time
}

func (s *Server) atCounter(ctx context.Context, factory int64, do func(c counter) error) error {
	return s.inTurn(ctx, factory, func(tx pgx.Tx) error {
		c := counter{tx: tx, factory: factory}
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&c.now); err != nil {
			return err
		}
		return do(c)
	})
}

func (c counter) read(ctx context.Context, where string, args ...any) ([]outgoing, error) {
	rows, err := c.tx.Query(ctx, "SELECT "+outgoingColumns+" FROM cloud.outgoing WHERE factory = $1 AND "+where+" ORDER BY message", append([]any{c.factory}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[outgoing])
}

func (c counter) tell(ctx context.Context, o outgoing, a cloud.Act) error {
	a.ID, a.What, a.About, a.For = newAct(), cloud.ActLetter, o.Item, uint64(o.Message)
	text, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if a.To == cloud.LetterGiven {
		if _, err := c.tx.Exec(ctx, "UPDATE cloud.outgoing SET act = $3 WHERE factory = $1 AND message = $2", c.factory, o.Message, a.ID); err != nil {
			return err
		}
	}
	_, err = c.tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, $2, account, $3, $4, $5 FROM cloud.factories WHERE id = $1",
		c.factory, a.ID, ledger.KindSatelle, a.About, string(text))
	return err
}

func (s *Server) NextPosting(ctx context.Context, compose func(Draft) ([]byte, error)) (p *Posting, err error) {
	rows, err := s.pool.Query(ctx, `SELECT factory FROM cloud.invitations WHERE `+dueInvite+` AND next <= clock_timestamp() UNION SELECT factory FROM cloud.outgoing o WHERE `+unfinished+` AND (state = 'waits' AND next <= clock_timestamp()
		OR state = 'written' AND (act = '' OR EXISTS (SELECT FROM cloud.acts a WHERE a.factory = o.factory AND a.id = o.act AND a.event IS NOT NULL))) ORDER BY factory`)
	if err != nil {
		return nil, err
	}
	factories, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	var faults error
	for _, factory := range factories {
		err := s.atCounter(ctx, factory, func(c counter) (err error) {
			p, err = c.next(ctx, compose)
			return err
		})
		if err == nil && p != nil {
			return p, nil
		}
		p, faults = nil, errors.Join(faults, err)
	}
	return nil, errors.Join(err, faults)
}

func (c counter) next(ctx context.Context, compose func(Draft) ([]byte, error)) (*Posting, error) {
	if p, err := c.nextInvitation(ctx, compose); p != nil || err != nil {
		return p, err
	}
	fresh, err := c.read(ctx, "state = 'written' AND act = ''")
	if err != nil {
		return nil, err
	}
	for _, o := range fresh {
		if err := c.tell(ctx, o, cloud.Act{To: cloud.LetterGiven}); err != nil {
			return nil, err
		}
	}
	if _, err := c.tx.Exec(ctx, `UPDATE cloud.outgoing o SET state = CASE WHEN e.event::json->>'Operation' = $2 THEN $3 ELSE $4 END
		FROM cloud.acts a JOIN cloud.events e ON e.factory = a.factory AND e.sequence = a.event
		WHERE o.factory = $1 AND o.state = 'written' AND a.factory = o.factory AND a.id = o.act`, c.factory, staff.MessageGiven, staff.Waits, letterRefused); err != nil {
		return nil, err
	}
	due, err := c.read(ctx, "state = 'waits' AND next <= $2", c.now)
	if err != nil {
		return nil, err
	}
	for _, o := range due {
		p, err := c.look(ctx, o, compose)
		if p != nil || err != nil {
			return p, err
		}
	}
	return nil, nil
}

func (c counter) look(ctx context.Context, o outgoing, compose func(Draft) ([]byte, error)) (*Posting, error) {
	if o.Unsure != nil && c.now.Sub(*o.Unsure) > keyLife {
		return nil, c.becomes(ctx, o, staff.Failed, c.now, unknownSent)
	}
	var before string
	var until time.Time
	err := c.tx.QueryRow(ctx, "SELECT why, next FROM cloud.outgoing WHERE factory = $1 AND item = $2 AND message < $3 AND "+unfinished+" ORDER BY message LIMIT 1", c.factory, o.Item, o.Message).Scan(&before, &until)
	switch {
	case err == nil && before == "":
		return nil, nil
	case err == nil:
		return nil, c.waits(ctx, o, before, until)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	d := Draft{Item: o.Item, ByPerson: o.Person, To: o.Address}
	var on bool
	if err := c.tx.QueryRow(ctx, "SELECT f.name, a.name, a.ended IS NULL FROM cloud.factories f JOIN cloud.addresses a ON a.factory = f.id WHERE f.id = $1", c.factory).Scan(&d.Factory, &d.Name, &on); err != nil {
		return nil, err
	}
	if !on {
		return nil, c.waits(ctx, o, staff.WaitsSwitchedOff, c.now.Add(looked))
	}
	var sender string
	var at time.Time
	if err := c.tx.QueryRow(ctx, "SELECT sender, subject, at FROM cloud.mails WHERE factory = $1 AND item = $2 AND state = 'taken' ORDER BY at DESC, id DESC LIMIT 1", c.factory, o.Item).Scan(&sender, &d.Subject, &at); err != nil {
		return nil, err
	}
	if o.Unsure == nil {
		d.To = sender
	}
	reader, err := c.reader(ctx, o.Item, d.To)
	if err != nil {
		return nil, err
	}
	if reader == "" {
		return nil, c.becomes(ctx, o, staff.Failed, c.now, "whoever wrote the last mail may not write to the factory any more")
	}
	why, next, err := c.holds(ctx, o, d.To, at)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return nil, c.waits(ctx, o, why, next)
	}
	p := &Posting{Key: o.Key, Mail: []byte(o.Mail)}
	if o.Unsure == nil {
		if err := c.tx.QueryRow(ctx, `SELECT coalesce((e.event::json->>'Evidence')::json->>'Text', '') FROM cloud.acts a JOIN cloud.events e ON e.factory = a.factory AND e.sequence = a.event
			WHERE a.factory = $1 AND a.id = $2`, c.factory, o.Act).Scan(&d.Text); err != nil {
			return nil, err
		}
		rows, err := c.tx.Query(ctx, "SELECT message_id FROM cloud.mails WHERE factory = $1 AND item = $2 AND state = 'taken' ORDER BY at DESC, id DESC LIMIT $3", c.factory, o.Item, referred)
		if err != nil {
			return nil, err
		}
		if d.Before, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, err
		}
		slices.Reverse(d.Before)
		d.Key = Secret()
		if p.Mail, err = compose(d); err != nil {
			return nil, err
		}
		p.Key, p.first = d.Key, true
	}
	_, err = c.tx.Exec(ctx, "UPDATE cloud.outgoing SET key = $3, mail = $4, address = $5, reader = $6, next = $7, unsure = coalesce(unsure, $8) WHERE factory = $1 AND message = $2",
		c.factory, o.Message, p.Key, string(p.Mail), d.To, reader, c.now.Add(claimed), c.now)
	return p, err
}

func (c counter) reader(ctx context.Context, item, address string) (string, error) {
	who, err := writes(ctx, c.tx, c.factory, address)
	if err != nil || who.account != 0 {
		return who.Name, err
	}
	var letIn bool
	err = c.tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM cloud.mails WHERE factory = $1 AND item = $2 AND state = 'taken' AND by <> '' AND lower(sender) = lower($3))
		AND NOT EXISTS (SELECT FROM cloud.members o JOIN cloud.accounts a ON a.id = o.account WHERE o.factory = $1 AND lower(btrim(a.email)) = lower($3))`, c.factory, item, address).Scan(&letIn)
	if !letIn {
		return "", err
	}
	return cloud.Outside, err
}

func (c counter) stopped(ctx context.Context, address string) (why string, err error) {
	err = c.tx.QueryRow(ctx, "SELECT why FROM cloud.stopped WHERE factory = $1 AND address = lower($2)", c.factory, address).Scan(&why)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return staff.WaitsStopped + ": " + why, err
}

func (c counter) full(ctx context.Context) (why string, err error) {
	var all int
	err = c.tx.QueryRow(ctx, "SELECT (SELECT count(*) FROM cloud.outgoing WHERE factory = $1 AND "+postedAt+" > $2::timestamptz - interval '1 day') + (SELECT count(*) FROM cloud.invitations WHERE factory = $1 AND "+postedAt+" > $2::timestamptz - interval '1 day')",
		c.factory, c.now).Scan(&all)
	if all >= sentOfFactory {
		why = fmt.Sprintf("the factory sent %d mails within a day", sentOfFactory)
	}
	return why, err
}

func (c counter) paused(ctx context.Context) (why string, next time.Time, err error) {
	err = c.tx.QueryRow(ctx, "SELECT pause, paused FROM cloud.post WHERE pause > $1", c.now).Scan(&next, &why)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return why, next, err
}

func (c counter) holds(ctx context.Context, o outgoing, address string, answered time.Time) (why string, next time.Time, err error) {
	next = c.now.Add(looked)
	if why, err = c.stopped(ctx, address); why != "" || err != nil {
		return why, next, err
	}
	if o.Unsure == nil {
		if why, err = c.full(ctx); why != "" || err != nil {
			return why, next, err
		}
		var here int
		if err := c.tx.QueryRow(ctx, "SELECT count(*) FROM cloud.outgoing WHERE factory = $1 AND message <> $2 AND item = $3 AND "+postedAt+" > $4", c.factory, o.Message, o.Item, answered).Scan(&here); err != nil {
			return "", next, err
		}
		if here >= sentOfExchange {
			return fmt.Sprintf("%d mails went out in this exchange without an answer", sentOfExchange), next, nil
		}
	}
	return c.paused(ctx)
}

func (c counter) waits(ctx context.Context, o outgoing, why string, next time.Time) error {
	if _, err := c.tx.Exec(ctx, "UPDATE cloud.outgoing SET next = $3, why = $4 WHERE factory = $1 AND message = $2", c.factory, o.Message, next, why); err != nil || why == o.Why {
		return err
	}
	return c.tell(ctx, o, cloud.Act{To: staff.Waits, At: c.now.UTC().Format(time.RFC3339Nano), Reason: why})
}

func (c counter) becomes(ctx context.Context, o outgoing, state string, at time.Time, why string) error {
	if _, err := c.tx.Exec(ctx, `UPDATE cloud.outgoing SET state = $3, stood = $4, why = '', mail = NULL, posted = CASE WHEN $3 = '`+staff.Sent+`' THEN coalesce(unsure, $5) ELSE posted END
		WHERE factory = $1 AND message = $2`, c.factory, o.Message, state, at, c.now); err != nil {
		return err
	}
	a := cloud.Act{To: state, At: at.UTC().Format(time.RFC3339Nano), Reason: why}
	if state == staff.Sent {
		var mail struct{ Text string }
		if err := json.Unmarshal([]byte(o.Mail), &mail); err != nil {
			return err
		}
		a.Story = &cloud.Story{Text: mail.Text}
	}
	return c.tell(ctx, o, a)
}

func (s *Server) onKey(ctx context.Context, key string, do func(c counter, o outgoing) error, invites func(c counter, i mailed) error) error {
	var factory int64
	var invitation bool
	err := s.pool.QueryRow(ctx, "SELECT factory, false FROM cloud.outgoing WHERE key = $1 UNION ALL SELECT factory, true FROM cloud.invitations WHERE key = $1", key).Scan(&factory, &invitation)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.atCounter(ctx, factory, func(c counter) error {
		if invitation {
			found, err := c.invitations(ctx, "key = $2", key)
			if err != nil || len(found) == 0 {
				return err
			}
			return invites(c, found[0])
		}
		found, err := c.read(ctx, "key = $2", key)
		if err != nil || len(found) == 0 {
			return err
		}
		return do(c, found[0])
	})
}

func (s *Server) Posted(ctx context.Context, p Posting, of Outcome) error {
	return s.onKey(ctx, p.Key, func(c counter, o outgoing) error {
		if o.State != staff.Waits || o.Unsure == nil {
			return nil
		}
		if p.first && !of.Unsure && of.State != staff.Sent {
			if err := c.sure(ctx, o); err != nil {
				return err
			}
		}
		if of.Quota {
			if err := c.pause(ctx, of.Next, of.Why); err != nil {
				return err
			}
		}
		switch {
		case of.State != staff.Waits:
			return c.becomes(ctx, o, of.State, c.now, of.Why)
		case of.Why == "":
			_, err := c.tx.Exec(ctx, "UPDATE cloud.outgoing SET next = $3 WHERE factory = $1 AND message = $2", c.factory, o.Message, of.Next)
			return err
		}
		return c.waits(ctx, o, of.Why, of.Next)
	}, func(c counter, i mailed) error { return c.posted(ctx, i, p, of) })
}

func (c counter) sure(ctx context.Context, o outgoing) error {
	_, err := c.tx.Exec(ctx, "UPDATE cloud.outgoing SET unsure = NULL, posted = NULL, mail = NULL WHERE factory = $1 AND message = $2", c.factory, o.Message)
	return err
}

func (c counter) pause(ctx context.Context, until time.Time, why string) error {
	_, err := c.tx.Exec(ctx, "INSERT INTO cloud.post (mark, pause, paused) VALUES (clock_timestamp(), $1, $2) ON CONFLICT (one) DO UPDATE SET pause = $1, paused = $2", until, why)
	return err
}

func (s *Server) Reported(ctx context.Context, r Report) error {
	return s.onKey(ctx, r.Key, func(c counter, o outgoing) error {
		if o.State == staff.Waits && o.Unsure == nil {
			return nil
		}
		if id := MessageID(r.MessageID); id != "" {
			if _, err := c.tx.Exec(ctx, "INSERT INTO cloud.letters (factory, message_id, item, reader) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING", c.factory, id, o.Item, o.Reader); err != nil {
				return err
			}
		}
		if o.State == staff.Waits {
			if err := c.becomes(ctx, o, staff.Sent, r.At, ""); err != nil {
				return err
			}
			o.State, o.Stood, o.Why = staff.Sent, &r.At, ""
		}
		if r.State == staff.Sent || !staff.Follows(r.State, o.State) || r.State == o.State && !r.At.After(*o.Stood) {
			return nil
		}
		if r.State == staff.Waits {
			if err := errors.Join(c.sure(ctx, o), c.pause(ctx, r.Until, r.Why)); err != nil {
				return err
			}
			if _, err := c.tx.Exec(ctx, "UPDATE cloud.outgoing SET state = $3 WHERE factory = $1 AND message = $2", c.factory, o.Message, staff.Waits); err != nil {
				return err
			}
			return c.waits(ctx, o, r.Why, r.Until)
		}
		if r.Stops {
			if err := c.stops(ctx, o.Address, r); err != nil {
				return err
			}
		}
		return c.becomes(ctx, o, r.State, r.At, r.Why)
	}, func(c counter, i mailed) error { return c.reported(ctx, i, r) })
}

func (c counter) stops(ctx context.Context, address string, r Report) error {
	_, err := c.tx.Exec(ctx, "INSERT INTO cloud.stopped (factory, address, why, at) VALUES ($1, lower($2), $3, $4) ON CONFLICT DO NOTHING", c.factory, address, r.State+", "+r.Why, r.At)
	return err
}

func (s *Server) Stopped(ctx context.Context, account int64, factory string, id int64) (address string, err error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return "", err
	}
	if !a.May(staff.Manage) {
		return "", cloud.ErrNotFound
	}
	err = s.pool.QueryRow(ctx, "SELECT address FROM cloud.stopped WHERE factory = $1 AND id = $2", a.id, id).Scan(&address)
	return address, missing(err)
}

func (a Access) resumes(ctx context.Context, tx pgx.Tx, account int64) error {
	for _, table := range []string{"outgoing", "invitations"} {
		if _, err := tx.Exec(ctx, "UPDATE cloud."+table+" SET next = clock_timestamp() WHERE factory = $1 AND state = 'waits' AND unsure IS NULL", a.id); err != nil {
			return err
		}
	}
	return a.mails(ctx, tx, account, a.Name, cloud.Act{ID: newAct(), To: cloud.MailResumed, Maker: a.maker()})
}

func (s *Server) Resume(ctx context.Context, account int64, factory string, id int64) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		done, err := tx.Exec(ctx, "DELETE FROM cloud.stopped WHERE factory = $1 AND id = $2", by.id, id)
		if err != nil || done.RowsAffected() == 0 {
			return err
		}
		return by.resumes(ctx, tx, account)
	})
}
