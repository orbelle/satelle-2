package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	Lease = cloud.LeaseLife

	forgotten = 10 * time.Minute
)

const (
	signedInBy = "coalesce((SELECT m.name FROM cloud.members m WHERE m.factory = h.factory AND m.account = c.account), (SELECT a.principal FROM cloud.accounts a WHERE a.id = c.account))"
)

var ErrNotPrime = errors.New("this machine is not prime under that number")

func fenced(err error) error {
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == "SP001" {
		return ErrNotPrime
	}
	return err
}

type factory struct {
	tx    pgx.Tx
	id    int64
	in    Access
	does  string
	who   Machine
	now   time.Time
	head  cloud.Head
	term  uint64
	prime int64
	until time.Time
	grace time.Time
}

func held(ctx context.Context, tx pgx.Tx, who Machine, name string) (*factory, error) {
	f := &factory{tx: tx, who: who}
	var err error
	if f.in, err = machineIn(ctx, tx, who.Account, name); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", f.in.id); err != nil {
		return nil, err
	}
	if f.in, err = machineIn(ctx, tx, who.Account, name); err != nil {
		return nil, err
	}
	f.id = f.in.id
	var chose string
	if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT does FROM cloud.hosts WHERE factory = $1 AND host = $2), '')", f.id, who.Host).Scan(&chose); err != nil {
		return nil, err
	}
	f.does = staff.Fits(chose, f.in.Rights)
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&f.now); err != nil {
		return nil, err
	}
	if f.head, err = headOf(ctx, tx, f.id); err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, "SELECT term, coalesce(host, 0), until FROM cloud.primes WHERE factory = $1", f.id).Scan(&f.term, &f.prime, &f.until)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return f, err
}

func joinedStill(ctx context.Context, q querier, factory, host int64) error {
	var removed bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.hosts WHERE factory = $1 AND host = $2 AND removed IS NOT NULL)", factory, host).Scan(&removed)
	if err == nil && removed {
		return cloud.ErrRemoved
	}
	return err
}

func heldStill(ctx context.Context, tx pgx.Tx, who Machine, name string) (*factory, error) {
	f, err := held(ctx, tx, who, name)
	if err != nil {
		return nil, err
	}
	return f, joinedStill(ctx, tx, f.id, who.Host)
}

func (f *factory) valid() bool { return f.prime != 0 && f.until.After(f.now) }

func (f *factory) spare(ctx context.Context, grace *int64) error {
	if f.prime == 0 || f.valid() && grace == nil {
		return nil
	}
	var seen time.Time
	err := f.tx.QueryRow(ctx, "SELECT coalesce(max(seen), 'epoch'), coalesce(max(grace) FILTER (WHERE host = $2), 'epoch') FROM cloud.hosts WHERE factory = $1",
		f.id, f.prime).Scan(&seen, &f.grace)
	if err != nil || grace == nil || *grace <= 0 || f.prime == f.who.Host ||
		f.now.Sub(seen) <= Lease/3 || !seen.Before(f.until) && !seen.Before(f.grace) {
		return err
	}
	f.grace = f.now.Add(time.Duration(*grace) * time.Millisecond)
	_, err = f.tx.Exec(ctx, "UPDATE cloud.hosts SET grace = $3 WHERE factory = $1 AND host = $2", f.id, f.prime, f.grace)
	return err
}

func (f *factory) spared() bool { return f.prime != 0 && !f.valid() && f.grace.After(f.now) }

func (f *factory) name(ctx context.Context, back bool) (uint64, error) {
	rise := 1
	if f.valid() && f.prime == f.who.Host {
		rise = 0
	}
	f.prime, f.until = f.who.Host, f.now.Add(Lease)
	err := f.tx.QueryRow(ctx, `INSERT INTO cloud.primes AS p (factory, term, host, until) VALUES ($1, 1, $2, $3) ON CONFLICT (factory) DO UPDATE
		SET term = p.term + $4, host = $2, until = $3 RETURNING term`, f.id, f.prime, f.until, rise).Scan(&f.term)
	if err == nil && (rise == 1 || back) {
		_, err = f.tx.Exec(ctx, `WITH kept AS (UPDATE cloud.leases SET until = greatest(until, $2) WHERE factory = $1)
			UPDATE cloud.hosts SET grace = NULL WHERE factory = $1 AND grace IS NOT NULL`, f.id, f.until)
	}
	return f.term, fenced(err)
}

func (f *factory) release(ctx context.Context) error {
	f.prime = 0
	_, err := f.tx.Exec(ctx, "UPDATE cloud.primes SET host = NULL, until = $2 WHERE factory = $1", f.id, f.now)
	return err
}

func (f *factory) lease(ctx context.Context, b cloud.Beat, leads bool, takers []int64) (leases []cloud.Lease, err error) {
	batch := &pgx.Batch{}
	kept := []int64{}
	for _, l := range b.Holds {
		kept = append(kept, l.ID)
		batch.Queue("UPDATE cloud.leases SET until = $1, result = CASE WHEN result = '' THEN $2 ELSE result END WHERE factory = $3 AND id = $4 AND host = $5",
			f.now.Add(Lease), l.Result, f.id, l.ID, f.who.Host)
	}
	if b.Leaves {
		batch.Queue("UPDATE cloud.leases SET until = $1 WHERE factory = $2 AND host = $3 AND NOT id = ANY($4)", f.now, f.id, f.who.Host, kept)
	}
	if leads {
		batch.Queue("DELETE FROM cloud.leases WHERE factory = $1 AND id = ANY($2)", f.id, slices.Concat([]int64{}, b.Ends))
		for _, l := range b.Gives {
			batch.Queue(`INSERT INTO cloud.leases (factory, event, turn, host, until) SELECT factory, $2, $3, host, CASE WHEN serves > $5 THEN $6 ELSE $5 END
				FROM cloud.hosts WHERE factory = $1 AND host = $4 AND host = ANY($7) ON CONFLICT DO NOTHING`, f.id, int64(l.Event), l.Turn, l.Host, f.now, f.now.Add(Lease), takers)
		}
	}
	if err := f.tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, err
	}
	rows, err := f.tx.Query(ctx, "SELECT id, event, turn, host, until, result FROM cloud.leases WHERE factory = $1 AND (host = $2 OR $3) ORDER BY id", f.id, f.who.Host, leads)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (l cloud.Lease, err error) {
		var until time.Time
		err = row.Scan(&l.ID, &l.Event, &l.Turn, &l.Host, &until, &l.Result)
		l.Milliseconds = until.Sub(f.now).Milliseconds()
		return l, err
	})
}

type serving struct {
	cloud.Host
	serves time.Time
	left   bool
	chosen bool
}

func (s serving) before(o serving) bool {
	if s.LastResort() != o.LastResort() {
		return o.LastResort()
	}
	if s.chosen != o.chosen {
		return s.chosen
	}
	if s.HandedBack != o.HandedBack {
		return o.HandedBack
	}
	return s.Signed != cloud.ByDevice && o.Signed == cloud.ByDevice
}

func (f *factory) choice(ctx context.Context, all []serving) error {
	i := slices.IndexFunc(all, func(s serving) bool { return s.chosen })
	if i < 0 {
		return nil
	}
	s := &all[i]
	if s.Leads() && !s.HandedBack && (s.serves.After(f.now) || f.spared() && s.ID == f.prime) {
		return nil
	}
	s.chosen = false
	_, err := f.tx.Exec(ctx, "UPDATE cloud.hosts SET chosen = false WHERE factory = $1 AND chosen", f.id)
	return err
}

func (f *factory) beat(ctx context.Context, b cloud.Beat) (n cloud.Naming, err error) {
	serves := f.now.Add(Lease)
	if b.Leaves {
		serves = f.now
	}
	aside, err := json.Marshal(slices.Concat([]cloud.Aside{}, b.Aside))
	if err != nil {
		return n, err
	}
	agents, err := json.Marshal(b.Agents)
	if err != nil {
		return n, err
	}
	if err := f.spare(ctx, b.Grace); err != nil {
		return n, err
	}
	offer := cmp.Or(string(b.Offer), "null")
	if _, err := f.tx.Exec(ctx, `INSERT INTO cloud.hosts (factory, host, seen, serves, aside, offer, version, agents, attachments, commands) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (factory, host) DO UPDATE SET seen = $3, serves = $4, aside = $5, offer = $6, version = $7, agents = $8, attachments = $9, commands = $10`,
		f.id, f.who.Host, f.now, serves, string(aside), offer, b.Version, string(agents), b.AnswerAttachments, b.Commands); err != nil {
		return n, err
	}
	all, err := list(ctx, f.tx, f.id, f.who.Host)
	if err != nil {
		return n, err
	}
	if slices.ContainsFunc(all, func(s serving) bool { return s.ID == f.prime && !s.Manages }) {
		if err := f.release(ctx); err != nil {
			return n, err
		}
	}
	if err := f.choice(ctx, all); err != nil {
		return n, err
	}
	passed := slices.ContainsFunc(all, func(s serving) bool { return s.ID == f.prime && s.LastResort() }) &&
		slices.ContainsFunc(all, func(s serving) bool { return s.Leads() && s.serves.After(f.now) && !s.LastResort() })
	var left []cloud.Host
	for _, s := range all {
		if s.left {
			left = append(left, s.Host)
		}
	}
	all = staying(all)
	if !b.Duties {
		all = slices.DeleteFunc(all, func(s serving) bool { return !s.This && (!s.TakesAny() || !s.Manages) })
	}
	me := all[slices.IndexFunc(all, func(s serving) bool { return s.This })]
	better := slices.ContainsFunc(all, func(s serving) bool { return s.Leads() && s.serves.After(f.now) && s.before(me) })
	mine := f.valid() && f.prime == f.who.Host
	switch {
	case b.Leaves:
		if f.prime == f.who.Host {
			err = f.release(ctx)
		}
	case f.spared() && !passed:
		if f.prime == f.who.Host {
			_, err = f.name(ctx, b.Grace != nil)
		}
	case better || !me.Leads():
		n.Yield = mine
	case mine || !f.valid():
		_, err = f.name(ctx, b.Grace != nil)
	}
	if err != nil {
		return n, err
	}
	takers := []int64{}
	n.Term, n.Head = f.term, f.head
	n.Milliseconds = Lease.Milliseconds()
	if n.Prime = f.valid() && f.prime == f.who.Host; n.Prime {
		n.Milliseconds = f.until.Sub(f.now).Milliseconds()
	}
	for _, s := range all {
		s.Prime = f.valid() && s.ID == f.prime
		n.Hosts = append(n.Hosts, s.Host)
		if !s.TakesNone() {
			takers = append(takers, s.ID)
		}
	}
	leads := n.Prime && !n.Yield && b.Term == f.term
	if n.Leases, err = f.lease(ctx, b, leads, takers); err == nil && leads && b.Acts {
		n.Acts, err = f.acts(ctx, b)
	}
	if err == nil && leads {
		n.Orders, err = f.orders(ctx, b.Answers)
	}
	if err == nil && leads && b.Commands {
		n.Commands, err = f.commands(ctx)
	}
	n.Others = len(left) != 0
	last, heard := time.Time{}, int64(0)
	for _, h := range slices.Concat(n.Hosts, left) {
		if at := h.SessionHeard(); at.After(last) {
			last, heard = at, h.ID
		}
	}
	for _, h := range left {
		if h.ID == heard || slices.ContainsFunc(n.Leases, func(l cloud.Lease) bool { return l.Host == h.ID }) || slices.ContainsFunc(n.Orders, func(o cloud.Order) bool { return o.Host == h.ID }) {
			n.Left = append(n.Left, h)
		}
	}
	return n, err
}

func (h *Hub) Beat(ctx context.Context, who Machine, name string, b cloud.Beat) (n cloud.Naming, err error) {
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		f, err := heldStill(ctx, tx, who, name)
		if err == nil {
			n, err = f.beat(ctx, b)
		}
		return err
	})
	if err == nil {
		err = h.saw(ctx, who)
	}
	return n, err
}

func (h *Hub) HandBack(ctx context.Context, who Machine, name string) ([]cloud.Host, error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return nil, err
	}
	if err := joinedStill(ctx, h.pool, in.id, who.Host); err != nil {
		return nil, err
	}
	if _, err := h.pool.Exec(ctx, `INSERT INTO cloud.hosts (factory, host, seen, serves, handed) VALUES ($1, $2, clock_timestamp(), clock_timestamp(), true)
		ON CONFLICT (factory, host) DO UPDATE SET seen = clock_timestamp(), handed = true`, in.id, who.Host); err != nil {
		return nil, err
	}
	if err := h.saw(ctx, who); err != nil {
		return nil, err
	}
	return h.Hosts(ctx, who, name)
}

func (h *Hub) Lead(ctx context.Context, who Machine, name string, l cloud.Lead) (found []cloud.Host, err error) {
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		f, err := heldStill(ctx, tx, who, name)
		if err != nil {
			return err
		}
		if !f.in.May(staff.Needs(staff.Lead)) || !f.valid() || f.prime != who.Host || f.term != l.Term {
			return ErrNotPrime
		}
		if found, err = hosts(ctx, tx, f.id, who.Host); err != nil {
			return err
		}
		called := cloud.NameOf(found, l.Host)
		i := slices.IndexFunc(found, func(h cloud.Host) bool { return h.ID == l.Host })
		switch {
		case i < 0:
			return cloud.Refuse(http.StatusConflict, "%s is not in this factory", called)
		case found[i].LastResort():
			return cloud.Refuse(http.StatusConflict, "%s cannot lead: it was started with the roles %s, and %s is not among them", called, strings.Join(found[i].CanRun(), ", "), staff.Orchestrator)
		case found[i].HandedBack:
			return cloud.Refuse(http.StatusConflict, "%s handed the role back, and satelle join --as lead, run there, ends that", called)
		case !found[i].Leads():
			return cloud.Refuse(http.StatusConflict, "%s cannot lead: it does %s", called, found[i].DoesNow())
		case !found[i].Serves:
			return cloud.Refuse(http.StatusConflict, "%s does not serve now", called)
		}
		_, err = tx.Exec(ctx, "UPDATE cloud.hosts SET chosen = (host = $2) WHERE factory = $1 AND (chosen OR host = $2)", f.id, l.Host)
		return err
	})
	if err == nil {
		err = h.saw(ctx, who)
	}
	return found, err
}

func (h *Hub) Hosts(ctx context.Context, who Machine, name string) ([]cloud.Host, error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return nil, err
	}
	if err := joinedStill(ctx, h.pool, in.id, who.Host); err != nil {
		return nil, err
	}
	return hosts(ctx, h.pool, in.id, who.Host)
}

func hosts(ctx context.Context, q querier, id, this int64) ([]cloud.Host, error) {
	all, err := list(ctx, q, id, this)
	found := []cloud.Host{}
	for _, s := range staying(all) {
		found = append(found, s.Host)
	}
	return found, err
}

func staying(all []serving) []serving {
	return slices.DeleteFunc(all, func(s serving) bool { return s.left })
}

func list(ctx context.Context, q querier, id, this int64) ([]serving, error) {
	rows, err := q.Query(ctx, `SELECT h.host, c.machine, c.signed, h.seen, h.serves, h.handed, h.aside, h.offer, h.serves > clock_timestamp(), coalesce(p.host = h.host AND p.until > clock_timestamp(), false),
		h.version, h.agents, h.seen < clock_timestamp() - $2::interval,
		h.host <> $4 AND h.seen < clock_timestamp() - $3::interval AND `+forWork+`, `+forWork+`, `+signedInBy+`, c.account, h.does, h.attachments,
		(SELECT `+reachOf(calledMaker)+` FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id WHERE f.id = $1), h.chosen
		FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host LEFT JOIN cloud.primes p ON p.factory = h.factory
		WHERE h.factory = $1 AND h.removed IS NULL ORDER BY h.host`, id, Lease, forgotten, this)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (s serving, err error) {
		var account int64
		var chose string
		var of reach
		err = row.Scan(&s.ID, &s.Machine, &s.Signed, &s.Seen, &s.serves, &s.HandedBack, &s.Aside, &s.Offer, &s.Serves, &s.Prime, &s.Version, &s.Agents, &s.Gone, &s.left, &s.ForWork, &s.Principal, &account, &chose, &s.Attachments, &of, &s.chosen)
		var rights []string
		if in, ok := of.access(account); ok {
			rights = in.Rights
		}
		s.Does, s.Manages = staff.Fits(chose, rights), slices.Contains(rights, staff.Manage)
		if chose = cmp.Or(chose, staff.Lead); chose != s.Does {
			s.Chose = chose
		}
		s.This = s.ID == this
		return s, err
	})
}
