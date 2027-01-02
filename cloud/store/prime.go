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
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	Lease = cloud.LeaseLife

	forgotten = 10 * time.Minute
	quiet     = 5 * time.Minute
	unheard   = time.Minute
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
	tx      pgx.Tx
	at      *place
	out     *pgx.Batch
	id      int64
	of      reach
	in      Access
	does    string
	removed bool
	who     Machine
	now     time.Time
	head    cloud.Head
	term    uint64
	prime   int64
	holder  int64
	last    bool
	until   time.Time
	served  time.Time
	grace   time.Time
	seen    time.Time
	all     []serving
	away    *serving
	rights  map[int64][]string
	running engine.Running
	by      *liveBy
	raised  []string
	event   uint64
	anew    []string
}

const holds = "SELECT pg_advisory_xact_lock($1)"

var stands = `SELECT clock_timestamp(), coalesce(h.does, ''), h.removed IS NOT NULL, coalesce(e.sequence, 0), coalesce(e.hash, ''),
	coalesce(p.term, 0), coalesce(p.host, 0), coalesce(p.until, 'epoch'), coalesce(l.serves, 'epoch'), coalesce(l.grace, 'epoch'), coalesce(c.account, 0), jsonb_build_object('can_run', l.offer->'can_run'), ` + reachOf(calledMaker) + `
	` + `FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id LEFT JOIN cloud.hosts h ON h.factory = f.id AND h.host = $2
	LEFT JOIN cloud.primes p ON p.factory = f.id LEFT JOIN cloud.hosts l ON l.factory = f.id AND l.host = p.host LEFT JOIN cloud.credentials c ON c.id = l.host AND l.removed IS NULL
	LEFT JOIN LATERAL (SELECT sequence, hash FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1) e ON true WHERE f.id = $1`

func (f *factory) begin(ctx context.Context, reads func(f *factory, in *pgx.Batch)) error {
	f.out, f.rights = &pgx.Batch{}, map[int64][]string{}
	in := &pgx.Batch{}
	in.Queue(holds, f.id)
	in.Queue(stands, f.id, f.who.Host).QueryRow(func(row pgx.Row) error {
		var chose string
		var prime cloud.Host
		if err := row.Scan(&f.now, &chose, &f.removed, &f.head.Sequence, &f.head.Hash, &f.term, &f.prime, &f.until, &f.served, &f.grace, &f.holder, &prime.Offer, &f.of); err != nil {
			return missing(err)
		}
		f.last = f.holder != 0 && prime.LastResort()
		a, ok := f.of.access(f.who.Account)
		if !ok || len(a.Rights) == 0 {
			return cloud.ErrNotFound
		}
		var err error
		f.in, err = a.ofMachine(f.who.Account)
		f.does = staff.Fits(chose, f.in.Rights)
		return err
	})
	if reads != nil {
		reads(f, in)
	}
	return f.tx.SendBatch(ctx, in).Close()
}

func (f *factory) send(ctx context.Context) error {
	out := f.out
	f.out = &pgx.Batch{}
	return fenced(f.tx.SendBatch(ctx, out).Close())
}

func ready(ctx context.Context, conn *pgx.Conn) error {
	if conn.Config().DefaultQueryExecMode != pgx.QueryExecModeCacheStatement {
		return nil
	}
	for _, statement := range fixed {
		if _, err := conn.Prepare(ctx, statement, statement); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) holding(ctx context.Context, who Machine, id int64, reads func(f *factory, in *pgx.Batch), do func(f *factory) error) error {
	at, err := h.turns.take(ctx, id)
	if err != nil {
		return err
	}
	defer at.leave()
	return h.pool.AcquireFunc(ctx, func(conn *pgxpool.Conn) error {
		if err := ready(ctx, conn.Conn()); err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			f := &factory{tx: tx, at: at, id: id, who: who, by: &h.by}
			if err := f.begin(ctx, reads); err != nil {
				return err
			}
			if err := do(f); err != nil {
				return err
			}
			return raises(ctx, f.tx, f.id, f.event, f.raised...)
		})
	})
}

func (h *Hub) inside(ctx context.Context, who Machine, name string, reads func(f *factory, in *pgx.Batch), do func(f *factory) error) error {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return err
	}
	return h.holding(ctx, who, in.id, reads, func(f *factory) error {
		if f.removed {
			return cloud.ErrRemoved
		}
		return do(f)
	})
}

func joinedStill(ctx context.Context, q querier, factory, host int64) error {
	var removed bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.hosts WHERE factory = $1 AND host = $2 AND removed IS NOT NULL)", factory, host).Scan(&removed)
	if err == nil && removed {
		return cloud.ErrRemoved
	}
	return err
}

func (f *factory) valid() bool { return f.prime != 0 && f.until.After(f.now) }

const (
	giveGrace   = "UPDATE cloud.hosts SET grace = $3 WHERE factory = $1 AND host = $2"
	loseLead    = "UPDATE cloud.hosts SET lost = $3 WHERE factory = $1 AND host = $2"
	endPrime    = "UPDATE cloud.primes SET host = NULL, until = $2 WHERE factory = $1"
	endChoice   = "UPDATE cloud.hosts SET chosen = false WHERE factory = $1 AND chosen"
	namePrime   = `INSERT INTO cloud.primes (factory, term, host, until) VALUES ($1, $2, $3, $4) ON CONFLICT (factory) DO UPDATE SET term = excluded.term, host = excluded.host, until = excluded.until`
	keepLeases  = `WITH kept AS (UPDATE cloud.leases SET until = greatest(until, $2) WHERE factory = $1) UPDATE cloud.hosts SET grace = NULL WHERE factory = $1 AND grace IS NOT NULL`
	renewLease  = "UPDATE cloud.leases SET until = $1, result = CASE WHEN result = '' THEN $2 ELSE result END WHERE factory = $3 AND id = $4 AND host = $5"
	leaveLeases = "UPDATE cloud.leases SET until = $1 WHERE factory = $2 AND host = $3 AND NOT id = ANY($4)"
	endLeases   = "DELETE FROM cloud.leases WHERE factory = $1 AND id = ANY($2)"
	giveLease   = `INSERT INTO cloud.leases (factory, event, turn, host, until) SELECT factory, $2, $3, host, CASE WHEN serves > $5 THEN $6 ELSE $5 END
		FROM cloud.hosts WHERE factory = $1 AND host = $4 AND host = ANY($7) ON CONFLICT DO NOTHING`
	readRunning = "SELECT state->'Running' FROM cloud.live WHERE factory = $1"
	weighHosts  = `UPDATE cloud.hosts h SET gave = w.gave, freed = w.freed, despite = w.despite
		FROM unnest($2::bigint[], $3::boolean[], $4::timestamptz[], $5::boolean[]) w (host, gave, freed, despite) WHERE h.factory = $1 AND h.host = w.host`
	readLeases = "SELECT id, event, turn, host, until, result FROM cloud.leases WHERE factory = $1 AND (host = $2 OR $3) ORDER BY id"
)

var fixed = []string{giveGrace, loseLead, endPrime, endChoice, namePrime, keepLeases, renewLease, leaveLeases, endLeases, giveLease, readRunning, weighHosts, readLeases, handActs, newActs, answerOrder, readOrders, handCommands,
	headWhole, inWhole + liveNamed, inWhole + liveAsking, putsLive, putsNames, putsItem, putsValues, putsRevision, putsSchedule, putsSet, raising}

func (f *factory) spare(grace *int64) {
	if grace == nil || *grace <= 0 || f.prime == 0 || f.prime == f.who.Host ||
		f.now.Sub(f.seen) <= Lease/3 || !f.seen.Before(f.until) && !f.seen.Before(f.grace) {
		return
	}
	f.grace = f.now.Add(time.Duration(*grace) * time.Millisecond)
	f.out.Queue(giveGrace, f.id, f.prime, f.grace)
}

func (f *factory) spared() bool {
	return f.prime != 0 && !f.valid() && (f.grace.After(f.now) || f.missed())
}

func (f *factory) missed() bool {
	if !f.until.Add(unheard-Lease).After(f.now) || f.served.After(f.until) {
		return false
	}
	waits := false
	for _, s := range f.all {
		switch {
		case s.ID == f.prime:
			waits = s.Leads() && !s.HandedBack
		case s.chosen && !s.held && !s.freed.Add(quiet).After(f.until.Add(-Lease)):
			return false
		}
	}
	return waits
}

func (f *factory) name(back bool) {
	again := f.valid() && f.prime == f.who.Host
	if !again {
		f.moves()
		f.term++
		if f.prime != 0 && f.prime != f.who.Host {
			f.out.Queue(loseLead, f.id, f.prime, f.now)
		}
	}
	f.prime, f.until = f.who.Host, f.now.Add(Lease)
	f.out.Queue(namePrime, f.id, int64(f.term), f.prime, f.until)
	if !again || back {
		f.out.Queue(keepLeases, f.id, f.until)
	}
}

func unmeasured(host string) string {
	return "nullif(" + host + ".offer, 'null') - 'session' #- '{load,at}' #- '{load,measures}' #- '{load,why}', CASE jsonb_typeof(" + host + ".agents) WHEN 'array' THEN ARRAY(SELECT a - 'checked' FROM jsonb_array_elements(" + host + ".agents) a) END"
}

func (f *factory) moves() { f.raised = append(f.raised, ofMachines...) }

func (f *factory) release() {
	f.moves()
	f.prime = 0
	f.out.Queue(endPrime, f.id, f.now)
}

func (f *factory) lease(b cloud.Beat, leads bool, takers []int64, leases *[]cloud.Lease) {
	kept := []int64{}
	for _, l := range b.Holds {
		kept = append(kept, l.ID)
		f.out.Queue(renewLease, f.now.Add(Lease), l.Result, f.id, l.ID, f.who.Host)
	}
	if b.Leaves {
		f.out.Queue(leaveLeases, f.now, f.id, f.who.Host, kept)
	}
	if leads {
		if len(b.Ends) != 0 {
			f.out.Queue(endLeases, f.id, b.Ends)
		}
		for _, l := range b.Gives {
			f.out.Queue(giveLease, f.id, int64(l.Event), l.Turn, l.Host, f.now, f.now.Add(Lease), takers)
		}
	}
	f.out.Queue(readLeases, f.id, f.who.Host, leads).Query(func(rows pgx.Rows) (err error) {
		*leases, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (l cloud.Lease, err error) {
			var until time.Time
			err = row.Scan(&l.ID, &l.Event, &l.Turn, &l.Host, &until, &l.Result)
			l.Milliseconds = until.Sub(f.now).Milliseconds()
			return l, err
		})
		return err
	})
}

type serving struct {
	cloud.Host
	serves  time.Time
	account int64
	chose   string
	left    bool
	chosen  bool
	lost    time.Time
	silent  bool
	last    bool
	short   bool
	gave    bool
	freed   time.Time
	despite bool
	held    bool
	rank    int
	weighed bool
}

func (s *serving) may(rights []string) {
	s.Does, s.Manages = staff.Fits(s.chose, rights), slices.Contains(rights, staff.Manage)
	if chose := cmp.Or(s.chose, staff.Lead); chose != s.Does {
		s.Chose = chose
	}
}

func (f *factory) rightsOf(account int64) []string {
	rights, known := f.rights[account]
	if !known {
		if in, ok := f.of.access(account); ok {
			rights = in.Rights
		}
		f.rights[account] = rights
	}
	return rights
}

func (s *serving) before(o *serving) bool {
	if s.last != o.last {
		return o.last
	}
	if s.rank != o.rank {
		return s.rank < o.rank
	}
	if s.chosen != o.chosen {
		return s.chosen
	}
	if s.silent != o.silent {
		return o.silent
	}
	if s.HandedBack != o.HandedBack {
		return o.HandedBack
	}
	return s.Signed != cloud.ByDevice && o.Signed == cloud.ByDevice
}

func (f *factory) choice() {
	all := f.all
	if f.away != nil {
		all = append(slices.Clone(all), *f.away)
	}
	i := slices.IndexFunc(all, func(s serving) bool { return s.chosen })
	if i < 0 {
		return
	}
	if s := all[i]; s.Leads() && !s.HandedBack && (s.serves.After(f.now) || f.spared() && s.ID == f.prime || f.returns(&s)) {
		return
	}
	for i := range f.all {
		f.all[i].chosen = false
	}
	f.moves()
	f.out.Queue(endChoice, f.id)
}

func (f *factory) returns(s *serving) bool {
	recent := f.now.Add(-Lease)
	return (s.gave || f.freshly(s)) && !s.Stopped() && (s.Seen.After(recent) || s.lost.After(recent))
}

func (f *factory) runs(in *pgx.Batch) {
	in.Queue(readRunning, f.id).Query(func(rows pgx.Rows) error {
		text, err := pgx.CollectOneRow(rows, pgx.RowTo[[]byte])
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if running, unread := engine.ReadRunning(text); unread == nil {
			f.running = running
		}
		return err
	})
}

func (f *factory) freshly(s *serving) bool { return s.freed.After(f.now.Add(-quiet)) }

func (f *factory) heldBack(s *serving) bool { return s.short || f.running.TakesNothing(s.Machine) }

func (f *factory) otherAble(than *serving) bool {
	return slices.ContainsFunc(f.all, func(s serving) bool {
		return s.ID != than.ID && s.Leads() && s.serves.After(f.now) && !s.last && !s.HandedBack && !s.held
	})
}

func (f *factory) weigh() {
	for i := range f.all {
		s := &f.all[i]
		back := f.heldBack(s)
		s.held = back && !(s.chosen && s.despite)
		if s.despite && !back {
			s.despite, s.weighed = false, true
		}
	}
	for i := range f.all {
		s := &f.all[i]
		other := f.otherAble(s)
		switch {
		case s.gave && !s.held:
			s.gave, s.freed, s.weighed = false, f.now, true
		case !s.gave && s.held && (f.freshly(s) || other && s.ID == f.prime && (s.This || !f.valid())):
			s.gave, s.weighed = true, true
		}
		switch {
		case !other:
		case s.held:
			s.rank = 2
		case f.freshly(s):
			s.rank = 1
		}
	}
}

func (f *factory) keepWeighed() {
	var hosts []int64
	var gave, despite []bool
	var freed []time.Time
	for _, s := range f.all {
		if s.weighed {
			hosts, gave, freed, despite = append(hosts, s.ID), append(gave, s.gave), append(freed, s.freed), append(despite, s.despite)
		}
	}
	if len(hosts) != 0 {
		f.out.Queue(weighHosts, f.id, hosts, gave, freed, despite)
	}
}

func (f *factory) passed() bool {
	last := f.last
	if i := slices.IndexFunc(f.all, func(s serving) bool { return s.ID == f.prime }); i >= 0 {
		if f.all[i].rank == 2 && !f.missed() {
			return true
		}
		last = f.all[i].last
	}
	return last && slices.ContainsFunc(f.all, func(s serving) bool { return s.Leads() && s.serves.After(f.now) && !s.last })
}

const (
	lastSeen = "SELECT coalesce(max(seen), 'epoch') FROM cloud.hosts WHERE factory = $1"
)

var serves = `WITH t AS MATERIALIZED (SELECT clock_timestamp() AS at), was AS (SELECT * FROM cloud.hosts WHERE factory = $1 AND host = $2)
		INSERT INTO cloud.hosts AS h (factory, host, seen, serves, aside, offer, version, agents, attachments, commands)
		SELECT $1::bigint, $2::bigint, at, at + $3::interval, $4::jsonb, $5::jsonb, $6::text, $7::jsonb, $8::boolean, $9::boolean FROM t
		ON CONFLICT (factory, host) DO UPDATE SET seen = excluded.seen, serves = excluded.serves, aside = excluded.aside, offer = excluded.offer, version = excluded.version,
			agents = excluded.agents, attachments = excluded.attachments, commands = excluded.commands RETURNING seen,
			NOT EXISTS (SELECT FROM was WHERE (was.serves > h.seen, was.seen >= h.seen - $10::interval, was.aside, was.version, was.attachments, ` + unmeasured("was") + `)
				IS NOT DISTINCT FROM (h.serves > h.seen, true, h.aside, h.version, h.attachments, ` + unmeasured("h") + `)),
			NOT EXISTS (SELECT FROM was WHERE nullif(was.offer, 'null') - 'session' IS NOT DISTINCT FROM nullif(h.offer, 'null') - 'session'),
			NOT EXISTS (SELECT FROM was WHERE was.agents IS NOT DISTINCT FROM h.agents)`

func beats(b cloud.Beat) (func(f *factory, in *pgx.Batch), error) {
	aside, err := json.Marshal(slices.Concat([]cloud.Aside{}, b.Aside))
	if err != nil {
		return nil, err
	}
	agents, err := json.Marshal(b.Agents)
	if err != nil {
		return nil, err
	}
	offer, err := json.Marshal(b.Offer)
	if err != nil {
		return nil, err
	}
	life := Lease
	if b.Leaves {
		life = 0
	}
	return func(f *factory, in *pgx.Batch) {
		if b.Acts {
			in.Queue(newActs, handedTo(f.id, b)...).Query(func(rows pgx.Rows) (err error) {
				f.anew, err = pgx.CollectRows(rows, pgx.RowTo[string])
				return err
			})
		}
		if b.Grace != nil {
			in.Queue(lastSeen, f.id).QueryRow(func(row pgx.Row) error { return row.Scan(&f.seen) })
		}
		in.Queue(serves, f.id, f.who.Host, life, string(aside), string(offer), b.Version, string(agents), b.AnswerAttachments, b.Commands, Lease).
			QueryRow(func(row pgx.Row) error {
				changed, measured, checked := false, false, false
				err := row.Scan(&f.now, &changed, &measured, &checked)
				if changed {
					f.moves()
				}
				if measured || checked {
					f.raised = append(f.raised, "load")
				}
				if checked {
					f.raised = append(f.raised, "agents", "status")
				}
				return err
			})
		f.runs(in)
		hosts, sums := []int64{}, []string{}
		for host, t := range f.at.told {
			hosts, sums = append(hosts, host), append(sums, t.sum)
		}
		in.Queue(present, f.id, f.who.Host, forgotten, Lease, hosts, sums).Query(func(rows pgx.Rows) error {
			now := make(map[int64]told, len(f.at.told)+1)
			f.all = make([]serving, 0, len(f.at.told)+1)
			err := eachServing(rows, f.who.Host, f.at.told, func(s serving, t told) {
				s.may(f.rightsOf(s.account))
				f.all, now[s.ID] = append(f.all, s), t
			})
			if err == nil {
				f.at.told = now
			}
			return err
		})
		in.Queue(others, f.id, f.who.Host, forgotten).Query(func(rows pgx.Rows) error {
			s, err := pgx.CollectOneRow(rows, func(row pgx.CollectableRow) (s serving, err error) {
				err = row.Scan(&s.ID, &s.account, &s.chose, &s.HandedBack, &s.serves, &s.chosen)
				return s, err
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			s.may(f.rightsOf(s.account))
			f.away = &s
			return err
		})
	}, nil
}

func (f *factory) beat(ctx context.Context, b cloud.Beat, ends bool) (n cloud.Naming, err error) {
	f.spare(b.Grace)
	if f.prime != 0 && f.holder != 0 && !slices.Contains(f.rightsOf(f.holder), staff.Manage) {
		f.release()
	}
	mine := f.valid() && f.prime == f.who.Host
	f.choice()
	f.weigh()
	passed := f.passed()
	all, left := make([]*serving, 0, len(f.all)), []*serving(nil)
	for i := range f.all {
		s := &f.all[i]
		s.silent = s.lost.After(f.now.Add(-quiet)) && !(mine && s.This)
		switch {
		case s.left:
			left = append(left, s)
		case b.Duties || s.This || s.TakesAny() && s.Manages:
			all = append(all, s)
		}
	}
	me := all[slices.IndexFunc(all, func(s *serving) bool { return s.This })]
	better := slices.ContainsFunc(all, func(s *serving) bool { return s.Leads() && s.serves.After(f.now) && s.before(me) })
	if mine && me.held && !me.last && !me.HandedBack && !f.otherAble(me) {
		better = false
	}
	names := func() {
		f.name(b.Grace != nil)
		if me.gave || f.freshly(me) {
			me.gave, me.freed, me.weighed = false, time.Unix(0, 0), true
		}
	}
	switch {
	case b.Leaves:
		if f.prime == f.who.Host {
			f.release()
		}
	case f.spared() && !passed:
		if f.prime == f.who.Host {
			if n.Yield = me.rank == 2; n.Yield {
				f.name(b.Grace != nil)
			} else {
				names()
			}
		}
	case better || !me.Leads():
		n.Yield = mine
	case mine || !f.valid():
		names()
	}
	f.keepWeighed()
	takers := []int64{}
	n.Term, n.Head = f.term, f.head
	n.Milliseconds = Lease.Milliseconds()
	if n.Prime = f.valid() && f.prime == f.who.Host; n.Prime {
		n.Milliseconds = f.until.Sub(f.now).Milliseconds()
	}
	last, heard := time.Time{}, int64(0)
	hears := func(s *serving) {
		if at := f.at.told[s.ID].heard; at.After(last) {
			last, heard = at, s.ID
		}
	}
	n.Told = make(map[int64][]byte, len(all))
	n.Hosts = make([]cloud.Host, 0, len(all))
	for _, s := range all {
		s.Prime = f.valid() && s.ID == f.prime
		n.Hosts, n.Told[s.ID] = append(n.Hosts, s.Host), f.at.told[s.ID].text
		if !s.TakesNone() {
			takers = append(takers, s.ID)
		}
		hears(s)
	}
	leads := n.Prime && !n.Yield && b.Term == f.term
	f.lease(b, leads, takers, &n.Leases)
	if leads && b.Acts {
		f.acts(b, &n.Acts)
	}
	if leads {
		if err := f.orders(b.Answers, &n.Orders); err != nil {
			return n, err
		}
	}
	if leads && b.Commands {
		f.commands(&n.Commands)
	}
	if ends && len(f.raised) != 0 {
		f.out.Queue(raising, f.id, f.raised, int64(f.event))
		f.raised = nil
	}
	if err := f.send(ctx); err != nil {
		return n, err
	}
	n.Others = f.away != nil
	for _, s := range left {
		hears(s)
	}
	for _, s := range left {
		if s.ID == heard || slices.ContainsFunc(n.Leases, func(l cloud.Lease) bool { return l.Host == s.ID }) || slices.ContainsFunc(n.Orders, func(o cloud.Order) bool { return o.Host == s.ID }) {
			n.Left, n.Told[s.ID] = append(n.Left, s.Host), f.at.told[s.ID].text
		}
	}
	return n, nil
}

func (h *Hub) Beat(ctx context.Context, who Machine, name string, b cloud.Beat) (n cloud.Naming, err error) {
	reads, err := beats(b)
	if err != nil {
		return n, err
	}
	err = h.inside(ctx, who, name, reads, func(f *factory) error {
		n, err = f.beat(ctx, b, true)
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
	if err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO cloud.hosts (factory, host, seen, serves, handed) VALUES ($1, $2, clock_timestamp(), clock_timestamp(), true)
			ON CONFLICT (factory, host) DO UPDATE SET seen = clock_timestamp(), handed = true`, in.id, who.Host); err != nil {
			return err
		}
		return raises(ctx, tx, in.id, 0, ofMachines...)
	}); err != nil {
		return nil, err
	}
	if err := h.saw(ctx, who); err != nil {
		return nil, err
	}
	return h.Hosts(ctx, who, name)
}

func (h *Hub) Lead(ctx context.Context, who Machine, name string, l cloud.Lead) (found []cloud.Host, err error) {
	err = h.inside(ctx, who, name, (*factory).runs, func(f *factory) error {
		if !f.in.May(staff.Needs(staff.Lead)) || !f.valid() || f.prime != who.Host || f.term != l.Term {
			return ErrNotPrime
		}
		if found, err = hosts(ctx, f.tx, f.id, who.Host); err != nil {
			return err
		}
		called := cloud.NameOf(found, l.Host)
		i := slices.IndexFunc(found, func(h cloud.Host) bool { return h.ID == l.Host })
		switch {
		case i < 0:
			return cloud.Refuse(http.StatusConflict, "%s is not in this factory", called)
		case found[i].LastResort():
			return cloud.Refuse(http.StatusConflict, "%s cannot lead: it was started with the roles %s, and %s is not among them", called, strings.Join(staff.MachineRoles(found[i].CanRun()), ", "), staff.Lead)
		case found[i].HandedBack:
			return cloud.Refuse(http.StatusConflict, "%s handed the role back, and satelle join --as lead, run there, ends that", called)
		case !found[i].Leads():
			return cloud.Refuse(http.StatusConflict, "%s cannot lead: it does %s", called, found[i].DoesNow())
		case !found[i].Serves:
			return cloud.Refuse(http.StatusConflict, "%s does not serve now", called)
		}
		_, err := f.tx.Exec(ctx, "UPDATE cloud.hosts SET chosen = (host = $2), despite = (host = $2 AND $3), gave = (gave AND host <> $2), freed = CASE WHEN host = $2 THEN 'epoch' ELSE freed END WHERE factory = $1 AND (chosen OR host = $2)", f.id, l.Host,
			f.heldBack(&serving{Host: found[i], short: found[i].ShortOfMemory()}))
		f.moves()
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
	rows, err := q.Query(ctx, staying, id, this, forgotten, Lease, nil, nil)
	if err != nil {
		return nil, err
	}
	found := []cloud.Host{}
	var of reach
	err = eachServing(rows, this, nil, func(s serving, _ told) {
		in, _ := of.access(s.account)
		s.may(in.Rights)
		found = append(found, s.Host)
	}, &of)
	return found, err
}

const (
	hasLeft = "(c.id <> $2 AND h.seen < clock_timestamp() - $3::interval AND " + forWork + ")"

	others = `SELECT h.host, c.account, h.does, h.handed, h.serves, h.chosen FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host
		WHERE h.factory = $1 AND h.removed IS NULL AND ` + hasLeft + ` ORDER BY h.chosen DESC LIMIT 1`
	working   = "SELECT host FROM cloud.leases WHERE factory = $1"
	asking    = "SELECT (asked->>'host')::bigint FROM cloud.orders WHERE factory = $1 AND command IS NULL AND answer IS NULL AND until > clock_timestamp()"
	lastHeard = `SELECT h.host FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host WHERE h.factory = $1 AND h.removed IS NULL
		AND offer->>'session' ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?Z$' AND ` + hasLeft + ` ORDER BY rtrim(offer->>'session', 'Z') COLLATE "C" DESC, c.id LIMIT 1`
)

var (
	present = machinesWhere("", "(NOT "+hasLeft+" OR c.id IN ("+working+") OR c.id IN ("+asking+") OR c.id = ("+lastHeard+"))")
	staying = machinesWhere(", (SELECT "+reachOf(calledMaker)+" FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id WHERE f.id = $1)", "NOT "+hasLeft)
)

var hostsAtOnce = `(SELECT json_build_object('In', (SELECT ` + reachOf(calledMaker) + ` FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id WHERE f.id = $1),
		'Hosts', (SELECT json_agg(h ORDER BY h."ID") FROM (` + strings.NewReplacer("$2", "0", "$3", "$5", "$4", "$6", "$5", "NULL", "$6", "NULL", "h.aside::text", "h.aside", "h.agents::text", "h.agents", "h.offer::text", "h.offer").Replace(machinesWhere("", "NOT "+hasLeft)) + `)
		h ("ID", "Machine", "Signed", "Seen", until, "HandedBack", "Serves", "Prime", "Gone", "left", "ForWork", "Principal", "Account", "Chose", "Attachments", picked, lost, gave, freed, despite, sum, "Version", "Aside", "Agents", "Offer"))))`

type living struct {
	In    reach
	Hosts []struct {
		ID, Account                         int64
		Machine, Signed, Principal, Version string
		Chose                               string
		Seen                                time.Time
		HandedBack, Serves, Prime, Gone     bool
		ForWork, Attachments                bool
		Aside, Agents, Offer                json.RawMessage
	}
}

func (l *living) ScanBytes(text []byte) error { return whole.ReadText(text, l, nil) }

func (l living) hosts() ([]cloud.Host, error) {
	found := []cloud.Host{}
	for _, h := range l.Hosts {
		s := serving{Host: cloud.Host{ID: h.ID, Machine: h.Machine, Signed: h.Signed, ForWork: h.ForWork, Seen: h.Seen, Prime: h.Prime, HandedBack: h.HandedBack, Version: h.Version, Principal: h.Principal,
			Gone: h.Gone, Serves: h.Serves, Attachments: h.Attachments}, chose: h.Chose}
		if err := errors.Join(json.Unmarshal(h.Aside, &s.Aside), json.Unmarshal(h.Agents, &s.Agents), json.Unmarshal(h.Offer, &s.Offer)); err != nil {
			return nil, err
		}
		in, _ := l.In.access(h.Account)
		s.may(in.Rights)
		found = append(found, s.Host)
	}
	return found, nil
}

func machinesWhere(more, which string) string {
	return `SELECT h.host, c.machine, c.signed, h.seen, h.serves, h.handed, h.serves > clock_timestamp(), coalesce(p.host = h.host AND p.until > clock_timestamp(), false),
		h.seen < clock_timestamp() - $4::interval, ` + hasLeft + `, ` + forWork + `, ` + signedInBy + `, c.account, h.does, h.attachments, h.chosen, h.lost, h.gave, h.freed, h.despite, CASE WHEN n.new THEN s.sum END,
		CASE WHEN n.new THEN h.version END, CASE WHEN n.new THEN h.aside::text END, CASE WHEN n.new THEN h.agents::text END, CASE WHEN n.new THEN h.offer::text END` + more + `
		FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host LEFT JOIN cloud.primes p ON p.factory = h.factory
		LEFT JOIN unnest($5::bigint[], $6::text[]) k (host, sum) ON k.host = h.host
		CROSS JOIN LATERAL (SELECT md5(concat_ws(' ', h.aside, h.agents, h.offer, h.version)) AS sum OFFSET 0) s
		CROSS JOIN LATERAL (SELECT k.sum IS DISTINCT FROM s.sum AS new) n
		WHERE h.factory = $1 AND h.removed IS NULL AND ` + which + ` ORDER BY c.id`
}

type told struct {
	sum     string
	version string
	aside   []cloud.Aside
	agents  []cloud.Agent
	offer   offers.Received
	heard   time.Time
	last    bool
	short   bool
	text    []byte
}

func eachServing(rows pgx.Rows, this int64, known map[int64]told, each func(s serving, t told), more ...any) error {
	var row serving
	var sum, version *string
	var aside, agents, offer []byte
	_, err := pgx.ForEachRow(rows, append([]any{&row.ID, &row.Machine, &row.Signed, &row.Seen, &row.serves, &row.HandedBack, &row.Serves, &row.Prime, &row.Gone, &row.left, &row.ForWork, &row.Principal, &row.account, &row.chose, &row.Attachments, &row.chosen, &row.lost, &row.gave, &row.freed, &row.despite,
		&sum, &version, &aside, &agents, &offer}, more...), func() (err error) {
		s, t := row, known[row.ID]
		if sum != nil {
			t = told{sum: *sum, version: *version}
			if err := errors.Join(json.Unmarshal(aside, &t.aside), json.Unmarshal(agents, &t.agents)); err != nil {
				return err
			}
			if offer != nil {
				if err := json.Unmarshal(offer, &t.offer); err != nil {
					return err
				}
			}
		}
		s.This, s.Version, s.Aside, s.Agents, s.Offer = s.ID == this, t.version, t.aside, t.agents, t.offer
		if sum != nil {
			t.heard, t.last, t.short = s.SessionHeard(), s.LastResort(), s.ShortOfMemory()
			if t.text, err = s.Told(); err != nil {
				return err
			}
		}
		s.last, s.short = t.last, t.short
		each(s, t)
		return nil
	})
	return err
}
