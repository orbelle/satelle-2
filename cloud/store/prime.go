package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
)

const Lease = cloud.LeaseLife

const (
	untold     = "''"
	signedInBy = "(SELECT a.principal FROM cloud.factories f JOIN cloud.accounts a ON a.id = f.account WHERE f.id = h.factory)"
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
	if f.id, err = factoryID(ctx, tx, who.Account, name); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", f.id); err != nil {
		return nil, err
	}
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

func (f *factory) lease(ctx context.Context, b cloud.Beat, leads bool) (leases []cloud.Lease, err error) {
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
				FROM cloud.hosts WHERE factory = $1 AND host = $4 ON CONFLICT DO NOTHING`, f.id, int64(l.Event), l.Turn, l.Host, f.now, f.now.Add(Lease))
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
}

func (s serving) before(o serving) bool {
	if s.HandedBack != o.HandedBack {
		return o.HandedBack
	}
	return s.Signed != cloud.ByDevice && o.Signed == cloud.ByDevice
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
	if _, err := f.tx.Exec(ctx, `INSERT INTO cloud.hosts (factory, host, seen, serves, aside, offer, version, agents) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (factory, host) DO UPDATE SET seen = $3, serves = $4, aside = $5, offer = $6, version = $7, agents = $8`,
		f.id, f.who.Host, f.now, serves, string(aside), offer, b.Version, string(agents)); err != nil {
		return n, err
	}
	all, err := list(ctx, f.tx, f.who.Host, untold, "f.id = $2", f.id)
	if err != nil {
		return n, err
	}
	me := all[slices.IndexFunc(all, func(s serving) bool { return s.This })]
	better := slices.ContainsFunc(all, func(s serving) bool { return s.serves.After(f.now) && s.before(me) })
	mine := f.valid() && f.prime == f.who.Host
	switch {
	case b.Leaves:
		if f.prime == f.who.Host {
			err = f.release(ctx)
		}
	case f.spared():
		if f.prime == f.who.Host {
			_, err = f.name(ctx, b.Grace != nil)
		}
	case better:
		n.Yield = mine
	case mine || !f.valid():
		_, err = f.name(ctx, b.Grace != nil)
	}
	if err != nil {
		return n, err
	}
	n.Term, n.Head = f.term, f.head
	n.Milliseconds = Lease.Milliseconds()
	if n.Prime = f.valid() && f.prime == f.who.Host; n.Prime {
		n.Milliseconds = f.until.Sub(f.now).Milliseconds()
	}
	for _, s := range all {
		s.Prime = f.valid() && s.ID == f.prime
		n.Hosts = append(n.Hosts, s.Host)
	}
	leads := n.Prime && !n.Yield && b.Term == f.term
	if n.Leases, err = f.lease(ctx, b, leads); err == nil && leads && b.Acts {
		n.Acts, err = f.acts(ctx, b.Clients)
	}
	if err == nil && leads {
		n.Orders, err = f.orders(ctx, b.Answers)
	}
	return n, err
}

func (h *Hub) Beat(ctx context.Context, who Machine, name string, b cloud.Beat) (n cloud.Naming, err error) {
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		f, err := held(ctx, tx, who, name)
		if err == nil {
			n, err = f.beat(ctx, b)
		}
		return err
	})
	return n, err
}

func (h *Hub) HandBack(ctx context.Context, who Machine, name string) ([]cloud.Host, error) {
	id, err := factoryID(ctx, h.pool, who.Account, name)
	if err != nil {
		return nil, err
	}
	if _, err := h.pool.Exec(ctx, `INSERT INTO cloud.hosts (factory, host, seen, serves, handed) VALUES ($1, $2, clock_timestamp(), clock_timestamp(), true)
		ON CONFLICT (factory, host) DO UPDATE SET seen = clock_timestamp(), handed = true`, id, who.Host); err != nil {
		return nil, err
	}
	return h.Hosts(ctx, who, name)
}

func (h *Hub) Hosts(ctx context.Context, who Machine, name string) ([]cloud.Host, error) {
	return hosts(ctx, h.pool, who.Account, name, who.Host, untold)
}

func hosts(ctx context.Context, q querier, account int64, name string, this int64, principal string) ([]cloud.Host, error) {
	all, err := list(ctx, q, this, principal, "f.account = $2 AND f.name = $3", account, name)
	if err != nil {
		return nil, err
	}
	found := []cloud.Host{}
	for _, s := range all {
		found = append(found, s.Host)
	}
	return found, nil
}

func list(ctx context.Context, q querier, this int64, principal, which string, of ...any) ([]serving, error) {
	rows, err := q.Query(ctx, `SELECT h.host, c.machine, c.signed, h.seen, h.serves, h.handed, h.aside, h.offer, h.serves > clock_timestamp(), coalesce(p.host = h.host AND p.until > clock_timestamp(), false),
		h.version, h.agents, h.seen < clock_timestamp() - $1::interval, `+principal+`
		FROM cloud.factories f LEFT JOIN (cloud.hosts h JOIN cloud.credentials c ON c.id = h.host) ON h.factory = f.id LEFT JOIN cloud.primes p ON p.factory = f.id
		WHERE `+which+` ORDER BY 1`, slices.Concat([]any{Lease}, of)...)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (s serving, err error) {
		if row.RawValues()[0] == nil {
			return s, nil
		}
		err = row.Scan(&s.ID, &s.Machine, &s.Signed, &s.Seen, &s.serves, &s.HandedBack, &s.Aside, &s.Offer, &s.Serves, &s.Prime, &s.Version, &s.Agents, &s.Gone, &s.Principal)
		s.This = s.ID == this
		return s, err
	})
	if err == nil && len(all) == 0 {
		return nil, cloud.ErrNotFound
	}
	return slices.DeleteFunc(all, func(s serving) bool { return s.ID == 0 }), err
}
