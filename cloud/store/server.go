package store

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	SessionLife = 7 * 24 * time.Hour
	DeviceLife  = 10 * time.Minute
	page        = 500
	pause       = 10 * time.Millisecond
)

var (
	ErrWaiting = errors.New("nobody has confirmed the code yet")
	ErrRefused = errors.New("the sign-in was refused")
	ErrGone    = errors.New("the code is no longer good")

	errJoined = errors.New("a machine joined another factory meanwhile")
)

func Secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

const livesAtOnce = 6

type Server struct {
	pool  *pgxpool.Pool
	lives *pgxpool.Pool
	owner Owner
	turns turns
	by    liveBy
}

var _ cloud.Reader = (*Server)(nil)

func OpenServer(ctx context.Context, s Setup, tracer pgx.QueryTracer, log cloud.Log) (*Server, error) {
	pool, err := Schema.SetUp(ctx, s, tracer, log)
	if err != nil {
		return nil, err
	}
	if err := s.checks(ctx, pool); err != nil {
		pool.Close()
		return nil, cause(err)
	}
	lives, err := connect(ctx, s.Address, tracer, func(c *pgxpool.Config) {
		c.MaxConns = livesAtOnce
		c.ConnConfig.RuntimeParams["enable_seqscan"] = "off"
	})
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &Server{pool: pool, lives: lives, owner: s.Owner}, nil
}

func (s *Server) As(program string) *Server {
	s.by.program = program
	return s
}

func (s *Server) Close() {
	s.lives.Close()
	s.pool.Close()
}

func (s *Server) inTurn(ctx context.Context, factory int64, do func(tx pgx.Tx) error) error {
	at, err := s.turns.take(ctx, factory)
	if err != nil {
		return err
	}
	defer at.leave()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, factory); err != nil {
			return err
		}
		if err := do(tx); err != nil {
			return err
		}
		return raisesAll(ctx, tx, factory)
	})
}

func (s *Server) Known(ctx context.Context) (int, error) { return known(ctx, s.pool) }

func (s *Server) SignIn(ctx context.Context, subject, email string) (string, error) {
	session := Secret()
	if _, err := s.pool.Exec(ctx, dropIssues, cloud.IssueLife); err != nil {
		return "", err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, claiming); err != nil {
			return err
		}
		account, err := s.owner.signedIn(ctx, tx, subject, email)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.sessions WHERE expires < now()"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE cloud.invitations SET "+emptiedInvite+" WHERE (expires < now() OR used IS NOT NULL OR ended IS NOT NULL) AND (address <> '' OR secret IS NOT NULL OR mail IS NOT NULL)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, dropOld); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO cloud.sessions (hash, account, expires) VALUES ($1, $2, now() + $3::interval)", hash(session), account, SessionLife)
		return err
	})
	return session, err
}

type Account struct {
	ID        int64
	Principal string
	Email     string
	Owner     bool
	Access    []Access
}

func (a Account) In(factory string) Access {
	i := slices.IndexFunc(a.Access, func(o Access) bool { return o.Factory == factory })
	if i < 0 {
		return Access{}
	}
	return a.Access[i]
}

func (a Account) Factories() (list []cloud.Factory) {
	for _, in := range a.Access {
		list = append(list, cloud.Factory{Name: in.Factory, Maker: in.Maker})
	}
	slices.SortFunc(list, func(a, b cloud.Factory) int { return byName(a.Name, b.Name) })
	return list
}

const (
	isOwner  = "lower(btrim(a.email)) = lower(btrim($2))"
	isMember = "EXISTS (SELECT FROM cloud.members m WHERE m.account = a.id AND m.ended IS NULL)"
	isGuest  = "EXISTS (SELECT FROM cloud.invitations i WHERE lower(btrim(i.address)) = lower(btrim(a.email)) AND " + openInvite + ")"
	called   = "coalesce((SELECT m.name FROM cloud.members m WHERE m.account = a.id AND m.ended IS NULL ORDER BY m.joined, m.factory LIMIT 1), a.principal)"
)

func (a *Account) reach(all []reach) {
	a.Access = accesses(all, a.ID)
	if !a.Owner && len(a.Access) == 0 {
		a.Principal = cmp.Or(a.Email, a.Principal)
	}
}

func (s *Server) Session(ctx context.Context, session string) (Account, error) {
	return s.Visits(ctx, session, "")
}

type Shell struct {
	Factory  string
	Version  string
	Set      *engine.Set
	Machines bool
	Agents   bool
	Process  bool
	Item     *string
}

type shellIn struct {
	Factory  int64
	Name     string
	Version  string
	Event    uint64
	Said     *string
	Machines bool
	Agents   bool
	Process  bool
	Item     *string
}

var shelled = fmt.Sprintf(`SELECT json_build_object('Factory', l.factory, 'Name', $3::text, 'Version', l.version, 'Event', b.event, 'Said', CASE WHEN NOT EXISTS (SELECT FROM unnest($4::bigint[], $5::bigint[]) k (factory, event) WHERE k.factory = l.factory AND k.event = b.event)
		THEN (SELECT e.event FROM cloud.events e WHERE e.factory = l.factory AND e.sequence = b.event) END, 'Machines', h.any, 'Agents', h.agents, 'Item', (SELECT i.title FROM cloud.live_items i WHERE i.factory = l.factory AND i.id = $6),
		'Process', EXISTS (SELECT FROM cloud.live_items i WHERE i.factory = l.factory AND i.open AND NOT i.task AND i.state->'Process' = 'true'))
	FROM opened o JOIN cloud.live l ON l.factory = o.id AND l.filled IS NOT NULL JOIN cloud.live_sets b ON b.factory = l.factory AND b.version = l.version
	CROSS JOIN LATERAL (SELECT count(*) > 0 AS any, coalesce(bool_or(CASE jsonb_typeof(h.agents) WHEN 'array' THEN jsonb_array_length(h.agents) > 0 END), false) AS agents FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host
		WHERE h.factory = l.factory AND h.removed IS NULL AND NOT (h.seen < clock_timestamp() - interval '%d seconds' AND %s)) h`, int(forgotten.Seconds()), forWork)

func (s *Server) Opens(ctx context.Context, session, factory, item string) (Account, *Shell, error) {
	factories, events := s.by.sets.all()
	var of *shellIn
	a, err := s.enters(ctx, session, factory, ", ("+shelled+")", []any{&of}, factories, events, text(item))
	if err != nil || of == nil {
		return a, nil, err
	}
	set, err := s.by.sets.in(setAt{of.Factory, of.Version, of.Event}, of.Said)
	if err != nil || set == nil {
		return a, nil, err
	}
	return a, &Shell{of.Name, of.Version, set, of.Machines, of.Agents, of.Process, of.Item}, nil
}

func (s *Server) Visits(ctx context.Context, session, factory string) (Account, error) {
	return s.enters(ctx, session, factory, "", nil)
}

func (s *Server) enters(ctx context.Context, session, factory, more string, into []any, with ...any) (Account, error) {
	var a Account
	var all []reach
	var cleared []clearedIn
	args, seen := []any{hash(session), s.owner.Email}, ""
	if factory != "" {
		args, seen = append(args, factory), visiting
	}
	err := s.pool.QueryRow(ctx, seen+"SELECT a.id, "+called+", a.email, "+isOwner+", "+reaching("a.id", calledMaker)+", "+clears+more+` FROM cloud.sessions s JOIN cloud.accounts a ON a.id = s.account
		WHERE s.hash = $1 AND s.expires > now() AND (`+isOwner+" OR "+isMember+" OR "+isGuest+")", append(args, with...)...).Scan(append([]any{&a.ID, &a.Principal, &a.Email, &a.Owner, &all, &cleared}, into...)...)
	a.reach(all)
	a.clears(cleared)
	return a, missing(err)
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return cloud.ErrNotFound
	}
	return err
}

func (s *Server) SignOut(ctx context.Context, session string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM cloud.sessions WHERE hash = $1", hash(session))
	return err
}

func (s *Server) Ask(ctx context.Context, code, word, machine, signed string) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM cloud.devices WHERE expires < now()"); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "INSERT INTO cloud.devices (code, word, machine, signed, expires) VALUES ($1, $2, $3, $4, now() + $5::interval)",
		hash(code), hash(word), machine, signed, DeviceLife)
	return err
}

const undecided = "word = $1 AND account IS NULL AND NOT refused AND expires > now()"

func (s *Server) Asking(ctx context.Context, word string) (machine, signed string, err error) {
	err = s.pool.QueryRow(ctx, "SELECT machine, signed FROM cloud.devices WHERE "+undecided, hash(word)).Scan(&machine, &signed)
	return machine, signed, missing(err)
}

func (s *Server) Decide(ctx context.Context, word string, account int64, yes bool) (string, error) {
	var machine string
	err := s.pool.QueryRow(ctx, "UPDATE cloud.devices SET refused = NOT $3, account = CASE WHEN $3 THEN $2::bigint END WHERE "+undecided+" RETURNING machine",
		hash(word), account, yes).Scan(&machine)
	return machine, missing(err)
}

func (s *Server) Redeem(ctx context.Context, code, replaces string) (token, principal string, err error) {
	token = Secret()
	joined, err := s.hasJoined(ctx, replaces)
	if err != nil {
		return "", "", err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var account *int64
		var refused bool
		var machine, signed string
		err := tx.QueryRow(ctx, "SELECT account, refused, machine, signed FROM cloud.devices WHERE code = $1 AND expires > now() FOR UPDATE", hash(code)).Scan(&account, &refused, &machine, &signed)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrGone
		case err != nil:
			return err
		case refused:
			return ErrRefused
		case account == nil:
			return ErrWaiting
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.devices WHERE code = $1", hash(code)); err != nil {
			return err
		}
		if err := s.credit(ctx, tx, token, replaces, signing{account: *account, machine: machine, signed: signed, joined: joined}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT "+called+" FROM cloud.accounts a WHERE id = $1", *account).Scan(&principal)
	})
	return token, principal, err
}

type signing struct {
	account int64
	machine string
	signed  string
	factory string
	key     *int64
	joined  bool
}

func (s *Server) hasJoined(ctx context.Context, token string) (joined bool, err error) {
	err = s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host WHERE c.hash = $1)", hash(token)).Scan(&joined)
	return joined, err
}

const makes = "(SELECT lower(btrim(a.email)) = lower(btrim($8)) FROM cloud.accounts a WHERE a.id = $2)"

var live = "(c.expires IS NULL OR c.expires > clock_timestamp()) AND NOT EXISTS (SELECT FROM cloud.keys k WHERE k.id = c.key AND " + unused + ")"

func (s *Server) credit(ctx context.Context, tx pgx.Tx, token, replaces string, g signing) error {
	same, err := tx.Exec(ctx, `UPDATE cloud.credentials SET hash = $1, machine = $3, signed = $4, key = $5, factory = $6, pass = NULL, expires = NULL, made = now(), makes = `+makes+`
		WHERE hash = $7 AND account = $2`, hash(token), g.account, g.machine, g.signed, g.key, g.factory, hash(replaces), s.owner.Email)
	if err != nil {
		return err
	}
	if same.RowsAffected() != 0 {
		if !g.joined {
			return nil
		}
		held, err := joinedBy(ctx, tx, "c.hash = $1", hash(token))
		return cmp.Or(err, raisesMachines(ctx, tx, held))
	}
	if err := endSignIns(ctx, tx, "c.hash = $1", hash(replaces)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO cloud.credentials (hash, account, machine, signed, key, factory, makes) VALUES ($1, $2, $3, $4, $5, $6, "+strings.Replace(makes, "$8", "$7", 1)+")",
		hash(token), g.account, g.machine, g.signed, g.key, g.factory, s.owner.Email)
	return err
}

func raisesMachines(ctx context.Context, tx pgx.Tx, factories []int64) error {
	for _, factory := range factories {
		if err := raises(ctx, tx, factory, 0, ofMachines...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) Revoke(ctx context.Context, token string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return endSignIns(ctx, tx, "c.hash = $1", hash(token)) })
}

func endSignIns(ctx context.Context, tx pgx.Tx, which string, args ...any) error {
	for {
		err := pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error {
			held, err := joinedBy(ctx, tx, which, args...)
			if err != nil {
				return err
			}
			for _, factory := range held {
				if err := lock(ctx, tx, factory); err != nil {
					return err
				}
			}
			rows, err := tx.Query(ctx, "SELECT c.id FROM cloud.credentials c WHERE "+which+" ORDER BY c.id FOR UPDATE NOWAIT", args...)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
			if err != nil || len(ids) == 0 {
				return err
			}
			now, err := joinedBy(ctx, tx, "c.id = ANY($1)", ids)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(now, func(factory int64) bool { return !slices.Contains(held, factory) }) {
				return errJoined
			}
			if _, err = tx.Exec(ctx, "DELETE FROM cloud.credentials WHERE id = ANY($1)", ids); err != nil {
				return err
			}
			return raisesMachines(ctx, tx, held)
		})
		if !busy(err) && !errors.Is(err, errJoined) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

func joinedBy(ctx context.Context, tx pgx.Tx, which string, args ...any) ([]int64, error) {
	rows, err := tx.Query(ctx, "SELECT DISTINCT h.factory FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host WHERE "+which+" ORDER BY h.factory", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s *Server) Factories(ctx context.Context, account int64) (list []cloud.Factory, err error) {
	var all []reach
	var heads []struct {
		ID, Maker int64
		Name      string
	}
	if err := s.pool.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker)+`, (SELECT coalesce(json_agg(json_build_object('ID', f.id, 'Name', f.name, 'Maker', f.account)), '[]') FROM cloud.factories f WHERE `+opens+")", account).Scan(&all, &heads); err != nil {
		return nil, err
	}
	mine := accesses(all, account)
	for _, h := range heads {
		if slices.ContainsFunc(mine, func(a Access) bool { return a.id == h.ID }) {
			list = append(list, cloud.Factory{Name: h.Name, Maker: h.Maker})
		}
	}
	slices.SortFunc(list, func(a, b cloud.Factory) int { return byName(a.Name, b.Name) })
	return list, nil
}

func byName(a, b string) int {
	return cmp.Or(natural(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

func natural(a, b string) int {
	for a != "" && b != "" {
		restA, restB := strings.TrimLeft(a, "0123456789"), strings.TrimLeft(b, "0123456789")
		if len(restA) == len(a) || len(restB) == len(b) {
			if a[0] != b[0] {
				return cmp.Compare(a[0], b[0])
			}
			a, b = a[1:], b[1:]
			continue
		}
		numberA, numberB := strings.TrimLeft(a[:len(a)-len(restA)], "0"), strings.TrimLeft(b[:len(b)-len(restB)], "0")
		if by := cmp.Or(cmp.Compare(len(numberA), len(numberB)), strings.Compare(numberA, numberB)); by != 0 {
			return by
		}
		a, b = restA, restB
	}
	return cmp.Compare(len(a), len(b))
}

func (s *Server) Events(ctx context.Context, account int64, factory string, after uint64) ([]ledger.Event, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return nil, err
	}
	return events(ctx, s.pool, a.id, after)
}

func (s *Server) Follow(ctx context.Context, account int64, factory string, after uint64, each func(ledger.Event) error) error {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 ORDER BY sequence", a.id, int64(min(after, 1<<62)))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := event(rows)
		if err != nil {
			return err
		}
		if err := each(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Server) Settings(ctx context.Context, account int64, factory string) (e ledger.Event, found bool, err error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return e, false, err
	}
	rows, err := s.pool.Query(ctx, "SELECT e.event FROM cloud.described d JOIN cloud.events e ON e.factory = d.factory AND e.sequence = d.sequence WHERE d.factory = $1", a.id)
	if err != nil {
		return e, false, err
	}
	if e, err = pgx.CollectOneRow(rows, event); errors.Is(err, pgx.ErrNoRows) {
		return e, false, nil
	}
	return e, err == nil, err
}

func (s *Server) Head(ctx context.Context, account int64, factory string) (cloud.Head, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return cloud.Head{}, err
	}
	return headOf(ctx, s.pool, a.id)
}

func (s *Server) Hosts(ctx context.Context, account int64, factory string) ([]cloud.Host, error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return nil, err
	}
	return hosts(ctx, s.pool, a.id, 0)
}

func events(ctx context.Context, q querier, id int64, after uint64) ([]ledger.Event, error) {
	rows, err := q.Query(ctx, "SELECT event FROM cloud.events WHERE factory = $1 AND sequence > $2 ORDER BY sequence LIMIT $3", id, int64(min(after, 1<<62)), page)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, event)
}

func event(row pgx.CollectableRow) (e ledger.Event, err error) {
	var text string
	if err = row.Scan(&text); err == nil {
		err = json.Unmarshal([]byte(text), &e)
	}
	return e, err
}
