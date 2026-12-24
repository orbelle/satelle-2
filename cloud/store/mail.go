package store

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	Proven = "pass"

	heldFor   = "interval '14 days'"
	ofSender  = 20
	ofFactory = 100
	mostShown = 100
	longestID = 998

	emptied   = "state = 'dropped', held = NULL, message_id = '', sender = '', subject = '', text = '', why = '', first = '', item = ''"
	stillHeld = "state = 'held' AND held > clock_timestamp() - " + heldFor
	dropOld   = "UPDATE cloud.mails SET " + emptied + " WHERE state = 'held' AND held <= clock_timestamp() - " + heldFor
	accepted  = "state IN ('sent', 'taken')"
)

var reserved = []string{"info", "marketing", "sales", "support", "abuse", "noc", "security", "postmaster", "hostmaster", "usenet", "news", "webmaster", "www", "uucp", "ftp",
	"root", "admin", "administrator", "noreply", "no-reply", "mailer-daemon", "daemon", "bounce", "bounces", "dmarc", "help", "billing"}

type Mail struct {
	ID        string
	MessageID string
	Answers   []string
	Sender    string
	Subject   string
	Text      string
	At        time.Time
	DMARC     string
	Fault     string
}

type Letter struct {
	ID      int64
	Sender  string
	Subject string
	At      time.Time
	Why     string
	State   string
	Item    string
}

type Mailbox struct {
	Access
	Name  string
	On    bool
	Held  []Letter
	Waits int
	Taken []Letter

	Stopped []Stop
}

func MessageID(raw string) string {
	id := strings.Trim(strings.TrimSpace(raw), "<>")
	if len(id) > longestID {
		return ""
	}
	return id
}

func addressFor(factory string, n int) string {
	name := strings.Trim(strings.Join(strings.FieldsFunc(strings.ToLower(factory), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-"), "-")
	if name = cmp.Or(name, "factory"); slices.Contains(reserved, name) {
		name += "-factory"
	}
	more := ""
	if n > 1 {
		more = fmt.Sprintf("-%d", n)
	}
	return strings.TrimRight(name[:min(len(name), 64-len(more))], "-") + more
}

func newAct() string {
	var id [16]byte
	rand.Read(id[:])
	return "act_" + hex.EncodeToString(id[:])
}

func (s *Server) SwitchMail(ctx context.Context, account int64, factory string, on bool) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		change, kind := "UPDATE cloud.addresses SET ended = clock_timestamp() WHERE factory = $1 AND ended IS NULL", cloud.MailOff
		if on {
			change, kind = "UPDATE cloud.addresses SET since = clock_timestamp(), ended = NULL WHERE factory = $1 AND ended IS NOT NULL", cloud.MailOn
		}
		done, err := tx.Exec(ctx, change, by.id)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			var there bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.addresses WHERE factory = $1)", by.id).Scan(&there); err != nil || there || !on {
				return err
			}
			for n := 1; done.RowsAffected() == 0; n++ {
				if done, err = tx.Exec(ctx, "INSERT INTO cloud.addresses (factory, name) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING", by.id, addressFor(factory, n)); err != nil {
					return err
				}
			}
		}
		return by.mails(ctx, tx, account, by.Name, cloud.Act{ID: newAct(), To: kind, Maker: by.maker()})
	})
}

func (a Access) mails(ctx context.Context, tx pgx.Tx, account int64, by string, act cloud.Act) error {
	act.What = cloud.ActMail
	text, err := json.Marshal(act)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6)", a.id, act.ID, account, by, act.About, string(text))
	return err
}

func (s *Server) Wanted(ctx context.Context, names []string, mail string, at time.Time) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT factory FROM cloud.addresses a WHERE name = ANY($1) AND ended IS NULL AND since <= $3
		AND NOT EXISTS (SELECT FROM cloud.mails m WHERE m.factory = a.factory AND m.mail = $2) ORDER BY factory`, names, mail, at)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

type writer struct {
	Access
	account int64
}

func writes(ctx context.Context, q querier, factory int64, address string) (writer, error) {
	all, err := membersAt(ctx, q, factory, address)
	for _, w := range all {
		if w.May(staff.Ask) {
			return w, err
		}
	}
	return writer{Access: Access{id: factory}}, err
}

func membersAt(ctx context.Context, q querier, factory int64, address string) (at []writer, err error) {
	if address == "" {
		return nil, nil
	}
	rows, err := q.Query(ctx, `SELECT id FROM cloud.accounts a WHERE lower(btrim(email)) = lower($1)
		AND NOT EXISTS (SELECT FROM cloud.members m WHERE m.factory = $2 AND m.account = a.id AND m.key IS NOT NULL) ORDER BY id`, address, factory)
	if err != nil {
		return nil, err
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	for _, account := range accounts {
		var all []reach
		if err := q.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), account).Scan(&all); err != nil {
			return nil, err
		}
		for _, r := range all {
			if a, ok := r.access(account); ok && r.ID == factory {
				at = append(at, writer{a, account})
			}
		}
	}
	return at, nil
}

func (s *Server) TakeIn(ctx context.Context, factory int64, m Mail) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, factory); err != nil {
			return err
		}
		var wanted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM cloud.addresses WHERE factory = $1 AND ended IS NULL AND since <= $3)
			AND NOT EXISTS (SELECT FROM cloud.mails WHERE factory = $1 AND mail = $2)`, factory, m.ID, m.At).Scan(&wanted); err != nil || !wanted {
			return err
		}
		who, err := writes(ctx, tx, factory, m.Sender)
		if err != nil {
			return err
		}
		first, item, err := exchange(ctx, tx, factory, m, who)
		if err != nil {
			return err
		}
		why, err := m.stays(ctx, tx, factory, who, first != "" || item != "")
		if err != nil {
			return err
		}
		act := ""
		if why == "" {
			if act, first, err = who.hands(ctx, tx, handed{Mail: m, first: first, item: item, name: who.Name}); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO cloud.mails (factory, mail, message_id, sender, proven, subject, text, at, state, held, why, act, first, item)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, CASE WHEN $9 = '' THEN 'sent' ELSE 'held' END, CASE WHEN $9 <> '' THEN clock_timestamp() END, $9, $10, $11, $12)`,
			factory, m.ID, m.MessageID, m.Sender, m.DMARC == Proven, m.Subject, m.Text, m.At, why, act, first, item)
		return err
	})
}

func exchange(ctx context.Context, tx pgx.Tx, factory int64, m Mail, who writer) (first, item string, err error) {
	err = tx.QueryRow(ctx, `WITH named AS (
			SELECT message_id, first, item FROM cloud.mails WHERE factory = $1 AND message_id = ANY($2) AND `+accepted+`
			UNION ALL SELECT message_id, '', item FROM cloud.letters WHERE factory = $1 AND message_id = ANY($2))
		SELECT first, item FROM named n WHERE EXISTS (SELECT FROM cloud.mails m WHERE m.factory = $1 AND m.`+accepted+` AND lower(m.sender) = lower($3) AND ($5 OR m.by <> '' AND NOT EXISTS (SELECT FROM cloud.members o JOIN cloud.accounts a ON a.id = o.account WHERE o.factory = $1 AND lower(btrim(a.email)) = lower($3)))
				AND (n.first <> '' AND m.first = n.first OR n.item <> '' AND m.item = n.item))
			OR $5 AND EXISTS (SELECT FROM cloud.letters l WHERE l.factory = $1 AND l.item = n.item AND lower(l.reader) IN (lower($3), lower($4)))
		ORDER BY array_position($2, message_id) LIMIT 1`, factory, append([]string{}, m.Answers...), m.Sender, who.Name, who.account != 0).Scan(&first, &item)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return first, item, err
}

func (m Mail) stays(ctx context.Context, tx pgx.Tx, factory int64, who writer, answers bool) (string, error) {
	switch {
	case m.Fault != "":
		return m.Fault, nil
	case m.DMARC != Proven:
		return "its DMARC result is " + cmp.Or(m.DMARC, "missing") + ", so the sender is not proven", nil
	case !answers && who.account == 0:
		return "no member of the factory with the right " + staff.Ask + " has the address of its sender", nil
	}
	var started, all int
	err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE first = act AND lower(sender) = lower($2)), count(*) FROM cloud.mails
		WHERE factory = $1 AND `+accepted+` AND at > $3::timestamptz - interval '1 day' AND at < $3::timestamptz + interval '1 day'`, factory, m.Sender, m.At).Scan(&started, &all)
	switch {
	case err != nil:
		return "", err
	case !answers && started >= ofSender:
		return fmt.Sprintf("its sender started %d requests within a day", ofSender), nil
	case all >= ofFactory:
		return fmt.Sprintf("the factory took %d mails within a day", ofFactory), nil
	}
	return "", nil
}

type handed struct {
	Mail
	first, item string
	name        string
	letIn       bool
}

func (w writer) hands(ctx context.Context, tx pgx.Tx, h handed) (act, first string, err error) {
	a := cloud.Act{ID: newAct(), To: cloud.MailAnswers, About: h.item, At: h.Mail.ID, Answer: h.first, Maker: w.maker(),
		Story: &cloud.Story{Title: h.Subject, Text: h.Text, Source: cloud.Mail, SourceName: h.name}}
	by, first := h.name, h.first
	if h.first == "" && h.item == "" {
		a.To, first = cloud.MailAsks, a.ID
		if h.letIn {
			a.To, by = cloud.MailLetIn, w.Name
		}
	} else if h.letIn {
		a.Story.Text += "\n\n[Satelle: " + w.Name + " let this mail in.]"
	}
	account := w.account
	if account == 0 {
		if err := tx.QueryRow(ctx, "SELECT account FROM cloud.factories WHERE id = $1", w.id).Scan(&account); err != nil {
			return "", "", err
		}
		by = cloud.Outside
	}
	return a.ID, first, w.mails(ctx, tx, account, by, a)
}

func (s *Server) onHeld(ctx context.Context, account int64, factory string, id int64, do func(tx pgx.Tx, by Access) error) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var held bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.mails WHERE factory = $1 AND id = $2 AND "+stillHeld+")", by.id, id).Scan(&held); err != nil {
			return err
		}
		if !held {
			return refused("That mail is not held any more.")
		}
		return do(tx, by)
	})
}

func (s *Server) LetIn(ctx context.Context, account int64, factory string, id int64) error {
	return s.onHeld(ctx, account, factory, id, func(tx pgx.Tx, by Access) error {
		h := handed{letIn: true, name: cloud.Outside}
		var proven bool
		if err := tx.QueryRow(ctx, "SELECT mail, sender, proven, subject, text, first, item FROM cloud.mails WHERE id = $1", id).
			Scan(&h.Mail.ID, &h.Sender, &proven, &h.Subject, &h.Text, &h.first, &h.item); err != nil {
			return err
		}
		if proven {
			who, err := writes(ctx, tx, by.id, h.Sender)
			if err != nil {
				return err
			}
			h.name = cmp.Or(who.Name, h.name)
		}
		act, first, err := writer{by, account}.hands(ctx, tx, h)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE cloud.mails SET state = 'sent', held = NULL, why = '', by = $2, act = $3, first = $4 WHERE id = $1", id, by.Name, act, first)
		return err
	})
}

func (s *Server) Drop(ctx context.Context, account int64, factory string, id int64) error {
	return s.onHeld(ctx, account, factory, id, func(tx pgx.Tx, by Access) error {
		if _, err := tx.Exec(ctx, "UPDATE cloud.mails SET "+emptied+" WHERE id = $1", id); err != nil {
			return err
		}
		return by.mails(ctx, tx, account, by.Name, cloud.Act{ID: newAct(), To: cloud.MailDropped, Maker: by.maker()})
	})
}

func (s *Server) DropOld(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, dropOld)
	return err
}

func (s *Server) Mailbox(ctx context.Context, account int64, factory string) (p Mailbox, err error) {
	if p.Access, err = s.access(ctx, s.pool, account, factory); err != nil {
		return p, err
	}
	if !p.May(staff.Manage) {
		return p, cloud.ErrNotFound
	}
	err = s.pool.QueryRow(ctx, "SELECT name, ended IS NULL, (SELECT count(*) FROM cloud.mails m WHERE m.factory = a.factory AND "+stillHeld+") FROM cloud.addresses a WHERE factory = $1", p.id).Scan(&p.Name, &p.On, &p.Waits)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	for _, list := range []struct {
		of   string
		into *[]Letter
	}{{stillHeld, &p.Held}, {accepted, &p.Taken}} {
		rows, err := s.pool.Query(ctx, "SELECT id, sender, subject, at, why, state, item FROM cloud.mails WHERE factory = $1 AND "+list.of+" ORDER BY at DESC, id DESC LIMIT $2", p.id, mostShown)
		if err != nil {
			return p, err
		}
		if *list.into, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Letter]); err != nil {
			return p, err
		}
	}
	rows, err := s.pool.Query(ctx, "SELECT id, address, why, at FROM cloud.stopped WHERE factory = $1 ORDER BY at DESC, id DESC", p.id)
	if err != nil {
		return p, err
	}
	p.Stopped, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Stop])
	return p, err
}

func (s *Server) HeldSender(ctx context.Context, account int64, factory string, id int64) (sender string, err error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return "", err
	}
	if !a.May(staff.Manage) {
		return "", cloud.ErrNotFound
	}
	err = s.pool.QueryRow(ctx, "SELECT sender FROM cloud.mails WHERE factory = $1 AND id = $2 AND "+stillHeld, a.id, id).Scan(&sender)
	return sender, missing(err)
}

func (s *Server) Mark(ctx context.Context) (at time.Time, err error) {
	if _, err := s.pool.Exec(ctx, "INSERT INTO cloud.post (mark) VALUES (clock_timestamp()) ON CONFLICT DO NOTHING"); err != nil {
		return at, err
	}
	err = s.pool.QueryRow(ctx, "SELECT mark FROM cloud.post").Scan(&at)
	return at, err
}

func (s *Server) Marks(ctx context.Context, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE cloud.post SET mark = greatest(mark, $1)", at)
	return err
}

func (f *factory) letters(ctx context.Context, fresh []ledger.Event) error {
	for _, e := range fresh {
		if e.Operation != staff.MessageSent {
			continue
		}
		var sent struct {
			Message uint64
			WayID   string
		}
		if json.Unmarshal([]byte(e.Evidence), &sent) != nil || MessageID(sent.WayID) == "" {
			continue
		}
		var text string
		err := f.tx.QueryRow(ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence = $2", f.id, int64(sent.Message)).Scan(&text)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var of ledger.Event
		var written struct{ To, Way string }
		if json.Unmarshal([]byte(text), &of) != nil || of.Operation != staff.MessageWritten || json.Unmarshal([]byte(of.Evidence), &written) != nil || written.Way != cloud.Mail {
			continue
		}
		if _, err := f.tx.Exec(ctx, "INSERT INTO cloud.letters (factory, message_id, item, reader) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING",
			f.id, MessageID(sent.WayID), e.Subject, written.To); err != nil {
			return err
		}
	}
	return nil
}

func (f *factory) settleMail(ctx context.Context, fresh []ledger.Event) error {
	seen := map[string]bool{}
	var taken, items, back, whys []string
	for _, e := range fresh {
		if e.Session == "" || seen[e.Session] {
			continue
		}
		seen[e.Session] = true
		if e.Operation != cloud.OpRefused {
			taken, items = append(taken, e.Session), append(items, e.Subject)
			continue
		}
		var said struct{ Reason string }
		json.Unmarshal([]byte(e.Evidence), &said)
		back, whys = append(back, e.Session), append(whys, cmp.Or(said.Reason, "the factory refused it"))
	}
	if len(taken) != 0 {
		if _, err := f.tx.Exec(ctx, `UPDATE cloud.mails m SET state = 'taken', text = '', item = d.item FROM unnest($2::text[], $3::text[]) d (act, item)
			WHERE m.factory = $1 AND m.act = d.act AND m.state = 'sent'`, f.id, taken, items); err != nil {
			return err
		}
	}
	if len(back) == 0 {
		return nil
	}
	done, err := f.tx.Exec(ctx, `UPDATE cloud.mails m SET state = 'held', held = clock_timestamp(), why = d.why, act = '', by = '' FROM unnest($2::text[], $3::text[]) d (act, why)
		WHERE m.factory = $1 AND m.act = d.act AND m.state = 'sent'`, f.id, back, whys)
	if err != nil || done.RowsAffected() == 0 {
		return err
	}
	_, err = f.tx.Exec(ctx, "UPDATE cloud.mails SET first = '' WHERE factory = $1 AND first = ANY($2)", f.id, back)
	return err
}
