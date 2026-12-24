package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	SlackLease = time.Minute

	SlackConnected    = "connected"
	SlackDisconnected = "disconnected"
	SlackListens      = "listens"
	SlackLeaves       = "leaves"

	keptWords = 7 * 24 * time.Hour

	readyWord = "w.done IS NULL AND NOT EXISTS (SELECT FROM cloud.slack_threads t WHERE t.team = w.team AND t.channel = w.channel AND t.thread = w.thread AND t.factory = w.factory AND t.request = '')"
	unhanded  = "t.request = '' AND a.back IS NOT NULL AND NOT a.handed AND a.event IS NULL"
	thanBack  = "cloud.slack_threads t JOIN cloud.acts a ON a.factory = t.factory AND a.id = t.act"
)

var (
	ErrSlackLost = errors.New("another copy of the server carries for this factory now")
	ErrSlackKey  = errors.New("the key of the workspace cannot be read with the client secret that is set")
)

type Slack struct {
	*Server
	secret string
}

func (s *Server) Slack(secret string) *Slack { return &Slack{s, secret} }

func (s *Slack) sealer(factory int64) (cipher.AEAD, []byte, error) {
	key, err := hkdf.Key(sha256.New, []byte(s.secret), nil, "satelle slack workspace", 32)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	sealer, err := cipher.NewGCMWithRandomNonce(block)
	return sealer, strconv.AppendInt(nil, factory, 10), err
}

func (s *Slack) seal(factory int64, key string) ([]byte, error) {
	sealer, of, err := s.sealer(factory)
	if err != nil {
		return nil, err
	}
	return sealer.Seal(nil, nil, []byte(key), of), nil
}

func (s *Slack) unseal(factory int64, sealed []byte) (string, error) {
	sealer, of, err := s.sealer(factory)
	if err != nil {
		return "", err
	}
	key, err := sealer.Open(nil, nil, sealed, of)
	if err != nil {
		return "", ErrSlackKey
	}
	return string(key), nil
}

func (s *Slack) managed(ctx context.Context, account int64, factory string) (Access, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err == nil && !a.May(staff.Manage) {
		err = cloud.ErrNotFound
	}
	return a, err
}

func (s *Slack) Link(ctx context.Context, account int64, factory string) (l cloud.SlackLink, err error) {
	a, err := s.managed(ctx, account, factory)
	if err != nil {
		return l, err
	}
	var since *time.Time
	err = s.pool.QueryRow(ctx, "SELECT name, fault, since, stopped, (SELECT count(*) FROM cloud.slack_posts p WHERE p.factory = s.factory) FROM cloud.slack s WHERE factory = $1", a.id).
		Scan(&l.Workspace, &l.Fault, &since, &l.Stopped, &l.Waits)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if since != nil {
		l.Since = *since
	}
	rows, err := s.pool.Query(ctx, "SELECT channel, name FROM cloud.slack_channels WHERE factory = $1 ORDER BY name, channel", a.id)
	if err != nil {
		return l, err
	}
	l.Channels, err = pgx.CollectRows(rows, pgx.RowToStructByPos[cloud.SlackChannel])
	return l, err
}

func (s *Slack) Key(ctx context.Context, account int64, factory string) (team, key string, err error) {
	a, err := s.managed(ctx, account, factory)
	if err != nil {
		return "", "", err
	}
	var sealed []byte
	if err := s.pool.QueryRow(ctx, "SELECT team, key FROM cloud.slack WHERE factory = $1", a.id).Scan(&team, &sealed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = errNoSlack()
		}
		return "", "", err
	}
	key, err = s.unseal(a.id, sealed)
	return team, key, err
}

func errNoSlack() error { return refused("No Slack workspace is connected to this factory.") }

func (a Access) notes(ctx context.Context, tx pgx.Tx, account int64, did, what string) error {
	var id [16]byte
	rand.Read(id[:])
	act := cloud.Act{ID: "act_" + hex.EncodeToString(id[:]), What: cloud.ActSlack, To: did, At: what}
	text, err := a.told(act, a.Name)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, '', $5)", a.id, act.ID, account, a.Name, string(text))
	return err
}

func (s *Slack) Connect(ctx context.Context, account int64, factory, team, name, bot, key string) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		sealed, err := s.seal(by.id, key)
		if err != nil {
			return err
		}
		done, err := tx.Exec(ctx, `INSERT INTO cloud.slack AS s (factory, team, name, bot, key, read) SELECT $1, $2, $3, $4, $5, coalesce(max(sequence), 0) FROM cloud.events WHERE factory = $1
			ON CONFLICT (factory) DO UPDATE SET name = $3, bot = $4, key = $5, next = 'epoch', tries = 0, fault = '', since = NULL, stopped = false WHERE s.team = $2`, by.id, team, name, bot, sealed)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return refused("Another Slack workspace is connected to this factory. Disconnect it first.")
		}
		return by.notes(ctx, tx, account, SlackConnected, name)
	})
}

func (s *Slack) Disconnect(ctx context.Context, account int64, factory string) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var name string
		err := tx.QueryRow(ctx, "DELETE FROM cloud.slack WHERE factory = $1 RETURNING name", by.id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoSlack()
		}
		if err != nil {
			return err
		}
		for _, held := range []string{"slack_channels WHERE", "slack_words WHERE", "slack_posts WHERE", "slack_strangers WHERE", "slack_threads WHERE request = '' AND"} {
			if _, err := tx.Exec(ctx, "DELETE FROM cloud."+held+" factory = $1", by.id); err != nil {
				return err
			}
		}
		return by.notes(ctx, tx, account, SlackDisconnected, name)
	})
}

func (s *Slack) Listen(ctx context.Context, account int64, factory, team string, c cloud.SlackChannel) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var holds int64
		err := tx.QueryRow(ctx, `INSERT INTO cloud.slack_channels AS c (team, channel, factory, name) SELECT team, $3, factory, $4 FROM cloud.slack WHERE factory = $1 AND team = $2
			ON CONFLICT (team, channel) DO UPDATE SET name = CASE WHEN c.factory = $1 THEN $4 ELSE c.name END RETURNING factory`, by.id, team, c.ID, c.Name).Scan(&holds)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return errNoSlack()
		case err != nil:
			return err
		case holds != by.id:
			return refused("Another factory listens in that channel, and a channel belongs to one factory.")
		}
		return by.notes(ctx, tx, account, SlackListens, c.Name)
	})
}

func (s *Slack) Leave(ctx context.Context, account int64, factory, channel string) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var name string
		err := tx.QueryRow(ctx, "DELETE FROM cloud.slack_channels WHERE factory = $1 AND channel = $2 RETURNING name", by.id, channel).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("This factory does not listen in that channel.")
		}
		if err != nil {
			return err
		}
		return by.notes(ctx, tx, account, SlackLeaves, name)
	})
}

type SlackWord struct {
	Channel string
	TS      string
	Thread  string
	Person  string
	Text    string

	Request string
	Raiser  string
}

func (s *Slack) Take(ctx context.Context, team string, w SlackWord) (kept bool, err error) {
	done, err := s.pool.Exec(ctx, `INSERT INTO cloud.slack_words (team, channel, ts, factory, thread, person, text)
		SELECT c.team, c.channel, $3, c.factory, $4, $5, $6 FROM cloud.slack_channels c JOIN cloud.slack s ON s.factory = c.factory AND s.team = c.team
		WHERE c.team = $1 AND c.channel = $2 AND s.bot <> $5 AND (strpos($6, '<@' || s.bot || '>') > 0 OR strpos($6, '<@' || s.bot || '|') > 0
			OR EXISTS (SELECT FROM cloud.slack_threads t WHERE t.team = $1 AND t.channel = $2 AND t.thread = $4 AND t.factory = c.factory)
			OR EXISTS (SELECT FROM cloud.slack_words w WHERE w.team = $1 AND w.channel = $2 AND w.thread = $4 AND w.done IS NULL))
		ON CONFLICT DO NOTHING`, team, w.Channel, w.TS, w.Thread, w.Person, w.Text)
	return err == nil && done.RowsAffected() != 0, err
}

func (s *Slack) Due(ctx context.Context) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.factory FROM cloud.slack s WHERE s.until < clock_timestamp() AND (
		NOT s.stopped AND s.next <= clock_timestamp() AND (EXISTS (SELECT FROM cloud.slack_posts p WHERE p.factory = s.factory) OR EXISTS (SELECT FROM cloud.slack_words w WHERE w.factory = s.factory AND `+readyWord+`))
		OR EXISTS (SELECT FROM cloud.events e WHERE e.factory = s.factory AND e.sequence > s.read)
		OR EXISTS (SELECT FROM `+thanBack+` WHERE t.factory = s.factory AND `+unhanded+`))`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

type SlackHold struct {
	Factory string
	Team    string
	Bot     string
	Key     string
	KeyLost bool
	Rests   bool
	Waited  int

	id     int64
	holder string
	s      *Slack
}

func (s *Slack) Hold(ctx context.Context, factory int64) (*SlackHold, bool, error) {
	h := &SlackHold{id: factory, holder: Secret(), s: s}
	var sealed []byte
	err := s.pool.QueryRow(ctx, `UPDATE cloud.slack s SET holder = $2, until = clock_timestamp() + $3::interval FROM cloud.factories f WHERE f.id = s.factory AND s.factory = $1 AND s.until < clock_timestamp()
		RETURNING f.name, s.team, s.bot, s.key, s.stopped OR s.next > clock_timestamp(), s.tries`, factory, h.holder, SlackLease).Scan(&h.Factory, &h.Team, &h.Bot, &sealed, &h.Rests, &h.Waited)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	h.Key, err = s.unseal(factory, sealed)
	if h.KeyLost = errors.Is(err, ErrSlackKey); h.KeyLost {
		err = nil
	}
	return h, true, err
}

func (h *SlackHold) Release(ctx context.Context) error {
	_, err := h.s.pool.Exec(ctx, "UPDATE cloud.slack SET until = 'epoch' WHERE factory = $1 AND holder = $2", h.id, h.holder)
	return err
}

func (h *SlackHold) Renew(ctx context.Context) error {
	done, err := h.s.pool.Exec(ctx, "UPDATE cloud.slack SET until = clock_timestamp() + $3::interval WHERE factory = $1 AND holder = $2 AND until > clock_timestamp()", h.id, h.holder, SlackLease)
	if err == nil && done.RowsAffected() == 0 {
		err = ErrSlackLost
	}
	return err
}

func (h *SlackHold) change(ctx context.Context, do func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, h.s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT factory FROM cloud.slack WHERE factory = $1 AND holder = $2 AND until > clock_timestamp() FOR UPDATE", h.id, h.holder).Scan(new(int64))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSlackLost
		}
		if err != nil {
			return err
		}
		return do(tx)
	})
}

func (h *SlackHold) Next(ctx context.Context) (w SlackWord, found bool, err error) {
	err = h.s.pool.QueryRow(ctx, `SELECT w.channel, w.ts, w.thread, w.person, w.text, coalesce(k.request, ''), coalesce(k.raiser, '') FROM cloud.slack_words w
		LEFT JOIN cloud.slack_threads k ON k.team = w.team AND k.channel = w.channel AND k.thread = w.thread AND k.factory = w.factory
		WHERE w.factory = $1 AND `+readyWord+" ORDER BY w.ts LIMIT 1", h.id).Scan(&w.Channel, &w.TS, &w.Thread, &w.Person, &w.Text, &w.Request, &w.Raiser)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, false, nil
	}
	return w, err == nil, err
}

type SlackDeed struct {
	Acts   []cloud.Act
	Raises bool
	Says   string
	Once   bool
}

func (s *Server) memberAt(ctx context.Context, q querier, factory int64, address string) (a Access, account int64, found bool, err error) {
	if address == "" {
		return a, 0, false, nil
	}
	rows, err := q.Query(ctx, "SELECT id FROM cloud.accounts WHERE lower(btrim(email)) = lower($1) ORDER BY id", address)
	if err != nil {
		return a, 0, false, err
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return a, 0, false, err
	}
	for _, account := range accounts {
		var all []reach
		if err := q.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), account).Scan(&all); err != nil {
			return a, 0, false, err
		}
		for _, r := range all {
			if a, ok := r.access(account); ok && r.ID == factory {
				return a, account, true, nil
			}
		}
	}
	return a, 0, false, nil
}

func (h *SlackHold) Settle(ctx context.Context, w SlackWord, address string, decide func(by Access, member bool) SlackDeed) error {
	return h.change(ctx, func(tx pgx.Tx) error {
		by, account, member, err := h.s.memberAt(ctx, tx, h.id, address)
		if err != nil {
			return err
		}
		deed := decide(by, member)
		if member {
			if _, err := tx.Exec(ctx, "DELETE FROM cloud.slack_strangers WHERE factory = $1 AND person = $2", h.id, w.Person); err != nil {
				return err
			}
		}
		if deed.Once {
			first, err := tx.Exec(ctx, "INSERT INTO cloud.slack_strangers (factory, person) VALUES ($1, $2) ON CONFLICT DO NOTHING", h.id, w.Person)
			if err != nil {
				return err
			}
			if first.RowsAffected() == 0 {
				deed.Says = ""
			}
		}
		ids := []string{}
		for _, a := range deed.Acts {
			text, err := by.told(a, by.Name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING",
				h.id, a.ID, account, by.Name, a.About, string(text)); err != nil {
				return err
			}
			ids = append(ids, a.ID)
		}
		if deed.Raises {
			if _, err := tx.Exec(ctx, `INSERT INTO cloud.slack_threads (team, channel, thread, factory, act, raiser) VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (team, channel, thread) DO UPDATE SET factory = $4, act = $5, raiser = $6, request = ''`,
				h.Team, w.Channel, w.Thread, h.id, ids[0], by.Name); err != nil {
				return err
			}
		}
		if deed.Says != "" {
			if err := h.puts(ctx, tx, w.Channel, w.Thread, deed.Says, w.Request, 0); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "UPDATE cloud.slack_words SET done = clock_timestamp(), text = '', acts = $4 WHERE team = $1 AND channel = $2 AND ts = $3", h.Team, w.Channel, w.TS, ids)
		return err
	})
}

func (h *SlackHold) puts(ctx context.Context, tx pgx.Tx, channel, thread, text, request string, message uint64) error {
	_, err := tx.Exec(ctx, "INSERT INTO cloud.slack_posts (factory, channel, thread, text, request, message) VALUES ($1, $2, $3, $4, $5, $6)", h.id, channel, thread, text, request, int64(message))
	return err
}

type SlackKind int

const (
	SlackNothing SlackKind = iota
	SlackRaised
	SlackDeclined
	SlackSaid
	SlackSettled
)

type SlackNews struct {
	Kind    SlackKind
	Text    string
	Message uint64
}

type SlackSays interface {
	Event(e ledger.Event) SlackNews
	TakenBack(act, by string) string
}

func (h *SlackHold) Read(ctx context.Context, says SlackSays) (more bool, err error) {
	err = h.change(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT t.channel, t.thread, t.act, a.back_by FROM "+thanBack+" WHERE t.factory = $1 AND "+unhanded, h.id)
		if err != nil {
			return err
		}
		back, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Channel, Thread, Act, By string }])
		if err != nil {
			return err
		}
		for _, b := range back {
			if err := h.ends(ctx, tx, b.Act); err != nil {
				return err
			}
			if err := h.puts(ctx, tx, b.Channel, b.Thread, says.TakenBack(b.Act, b.By), "", 0); err != nil {
				return err
			}
		}
		var read int64
		if err := tx.QueryRow(ctx, "SELECT read FROM cloud.slack WHERE factory = $1", h.id).Scan(&read); err != nil {
			return err
		}
		fresh, err := events(ctx, tx, h.id, uint64(read))
		if err != nil || len(fresh) == 0 {
			return err
		}
		for _, e := range fresh {
			if err := h.reads(ctx, tx, e, says); err != nil {
				return err
			}
		}
		more = len(fresh) == page
		if _, err := tx.Exec(ctx, "UPDATE cloud.slack SET read = $2 WHERE factory = $1", h.id, int64(fresh[len(fresh)-1].Sequence)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM cloud.slack_words w WHERE factory = $1 AND done < clock_timestamp() - $2::interval
			AND NOT EXISTS (SELECT FROM cloud.acts a WHERE a.factory = w.factory AND a.id = ANY(w.acts) AND a.event IS NULL)`, h.id, keptWords)
		return err
	})
	return more, err
}

func (h *SlackHold) ends(ctx context.Context, tx pgx.Tx, act string) error {
	_, err := tx.Exec(ctx, "DELETE FROM cloud.slack_threads WHERE factory = $1 AND act = $2", h.id, act)
	return err
}

func (h *SlackHold) reads(ctx context.Context, tx pgx.Tx, e ledger.Event, says SlackSays) error {
	var channel, thread, request string
	at := func(query string, args ...any) (found bool, err error) {
		err = tx.QueryRow(ctx, query, append([]any{h.id, h.Team}, args...)...).Scan(&channel, &thread, &request)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	}
	var found bool
	var err error
	news := says.Event(e)
	switch news.Kind {
	case SlackRaised:
		if e.Session != "" {
			found, err = at("UPDATE cloud.slack_threads SET request = $4 WHERE factory = $1 AND team = $2 AND act = $3 AND request = '' RETURNING channel, thread, request", e.Session, e.Subject)
		}
	case SlackDeclined:
		if found, err = at("SELECT channel, thread, request FROM cloud.slack_threads WHERE factory = $1 AND team = $2 AND act = $3 AND request = ''", e.Session); found {
			err = h.ends(ctx, tx, e.Session)
		} else if err == nil {
			found, err = at("SELECT channel, thread, '' FROM cloud.slack_words WHERE factory = $1 AND team = $2 AND $3 = ANY(acts)", e.Session)
			request = e.Subject
		}
	case SlackSaid:
		found, err = at("SELECT channel, thread, request FROM cloud.slack_threads WHERE factory = $1 AND team = $2 AND request = $3 LIMIT 1", e.Subject)
	case SlackSettled:
		_, err = tx.Exec(ctx, "DELETE FROM cloud.slack_posts WHERE factory = $1 AND message = $2 AND tried IS NULL", h.id, int64(news.Message))
	}
	if err != nil || !found || news.Text == "" {
		return err
	}
	return h.puts(ctx, tx, channel, thread, news.Text, request, news.Message)
}

type SlackPost struct {
	ID      int64
	Channel string
	Thread  string
	Text    string
	Request string
	Message uint64
	Tried   time.Time
	Listens bool
}

func (h *SlackHold) Post(ctx context.Context) (p SlackPost, found bool, err error) {
	var tried *time.Time
	var message int64
	err = h.s.pool.QueryRow(ctx, `SELECT id, channel, thread, text, request, message, tried, EXISTS (SELECT FROM cloud.slack_channels c WHERE c.team = $2 AND c.channel = p.channel AND c.factory = p.factory)
		FROM cloud.slack_posts p WHERE factory = $1 ORDER BY id LIMIT 1`, h.id, h.Team).Scan(&p.ID, &p.Channel, &p.Thread, &p.Text, &p.Request, &message, &tried, &p.Listens)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	if p.Message = uint64(message); tried != nil {
		p.Tried = *tried
	}
	return p, err == nil, err
}

func (h *SlackHold) Tries(ctx context.Context, p SlackPost, tries bool) error {
	return h.change(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE cloud.slack_posts SET tried = CASE WHEN $2 THEN coalesce(tried, clock_timestamp()) END WHERE id = $1", p.ID, tries)
		return err
	})
}

func (h *SlackHold) Posted(ctx context.Context, p SlackPost, wayID, reason string) error {
	return h.change(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.slack_posts WHERE id = $1", p.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE cloud.slack SET tries = 0, fault = $2, since = CASE WHEN $2 <> '' THEN clock_timestamp() END WHERE factory = $1", h.id, reason); err != nil {
			return err
		}
		if p.Message == 0 {
			return nil
		}
		var id [16]byte
		rand.Read(id[:])
		act := cloud.Act{ID: "act_" + hex.EncodeToString(id[:]), What: cloud.ActCarried, About: p.Request, For: p.Message, At: wayID, Reason: reason}
		text, err := json.Marshal(act)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, $2, account, $3, $4, $5 FROM cloud.factories WHERE id = $1", h.id, act.ID, ledger.KindSatelle, act.About, string(text))
		return err
	})
}

func (h *SlackHold) Wait(ctx context.Context, fault string, pause time.Duration) error {
	return h.change(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE cloud.slack SET tries = tries + 1, next = clock_timestamp() + $2::interval, fault = $3, since = CASE WHEN tries = 0 THEN clock_timestamp() ELSE since END WHERE factory = $1", h.id, pause, fault)
		return err
	})
}

func (h *SlackHold) Stop(ctx context.Context, fault string) error {
	return h.change(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE cloud.slack SET stopped = true, fault = $2, since = clock_timestamp() WHERE factory = $1", h.id, fault)
		return err
	})
}

func (h *SlackHold) Well(ctx context.Context) error {
	return h.change(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE cloud.slack SET tries = 0, fault = '', since = NULL WHERE factory = $1 AND tries <> 0", h.id)
		return err
	})
}
