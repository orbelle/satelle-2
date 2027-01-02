package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type Mismatch string

func (m Mismatch) Error() string { return string(m) }

var ErrPerson = errors.New("this machine is signed in for work only, and an act of a person is confirmed by that person in the browser, and one of an AI client is sent by that client")

type Hub struct {
	pool    *pgxpool.Pool
	notices *pgxpool.Pool
	running context.Context
	stop    context.CancelFunc
	turns   turns
	by      liveBy

	mu        sync.Mutex
	listening map[*Notices]bool
	looking   bool
}

func OpenHub(ctx context.Context, address string, tracer pgx.QueryTracer) (*Hub, error) {
	pool, err := connect(ctx, address, tracer)
	if err != nil {
		return nil, err
	}
	notices, err := connect(ctx, address, tracer, func(c *pgxpool.Config) { c.MaxConns = 1 })
	if err != nil {
		pool.Close()
		return nil, err
	}
	h := &Hub{pool: pool, notices: notices, listening: map[*Notices]bool{}}
	h.running, h.stop = context.WithCancel(ctx)
	return h, nil
}

func (h *Hub) As(program string) *Hub {
	h.by.program = program
	return h
}

func (h *Hub) Close() {
	h.stop()
	h.notices.Close()
	h.pool.Close()
}

func (h *Hub) Known(ctx context.Context) (int, error) {
	at, err := known(ctx, h.pool)
	if err != nil {
		return at, err
	}
	if _, err := h.pool.Exec(ctx, "SELECT c.id, c.hash, c.account, c.machine, c.signed, c.factory, c.expires, c.makes, c.key, k.id, k.unconfirmed, k.used, a.id, a.principal, h.does FROM cloud.credentials c, cloud.keys k, cloud.accounts a, cloud.hosts h, cloud.members, cloud.described, cloud.factories, cloud.events, cloud.primes, cloud.leases, cloud.acts, cloud.orders, cloud.mails, cloud.live, cloud.live_items, cloud.live_revisions, cloud.live_schedules, cloud.live_sets, cloud.live_events, cloud.live_troubles, cloud.live_strays, cloud.live_sections, cloud.session_records, (SELECT hash, factory, expires FROM cloud.check_sessions) s LIMIT 0"); err != nil {
		return at, cause(err)
	}
	return at, nil
}

const forWork = "(c.factory <> '' AND c.signed = '" + cloud.ByDevice + "')"

type Machine struct {
	Host    int64
	Account int64
	Only    string
	Works   bool
	Makes   bool

	key int64
}

func (h *Hub) Who(ctx context.Context, token string) (m Machine, err error) {
	err = h.pool.QueryRow(ctx, "SELECT id, account, factory, "+forWork+", makes, coalesce((SELECT k.id FROM cloud.keys k WHERE k.id = c.key AND k.unconfirmed IS NOT NULL), 0) FROM cloud.credentials c WHERE hash = $1 AND "+live, hash(token)).Scan(&m.Host, &m.Account, &m.Only, &m.Works, &m.Makes, &m.key)
	return m, missing(err)
}

func (h *Hub) saw(ctx context.Context, who Machine) error {
	if who.key == 0 {
		return nil
	}
	_, err := h.pool.Exec(ctx, "UPDATE cloud.keys SET used = clock_timestamp() WHERE id = $1", who.key)
	return err
}

func (h *Hub) Join(ctx context.Context, who Machine, name string, first ledger.Event, does string) (head cloud.Head, err error) {
	if does != "" && staff.Needs(does) == "" {
		return head, cloud.Refuse(http.StatusBadRequest, "a machine does %s, and not %q", strings.Join(staff.Duties(), ", "), does)
	}
	if first.Sequence != 1 {
		return head, Mismatch("a factory joins with the first event of its ledger")
	}
	joins := func(f *factory) error {
		if may := staff.Fits(does, f.in.Rights); does != "" && may != does {
			return cloud.Refuse(http.StatusForbidden, "%s needs the right %s, which %s has not got in this factory. This machine may do %s", does, staff.Needs(does), f.in.Name, strings.Join(f.in.duties(), ", "))
		}
		fresh, err := f.fresh(ctx, []ledger.Event{first})
		if err != nil {
			return err
		}
		if _, err := f.tx.Exec(ctx, `INSERT INTO cloud.hosts AS h (factory, host, seen, serves, does) VALUES ($1, $2, $3, $3, $4)
			ON CONFLICT (factory, host) DO UPDATE SET seen = $3, handed = false, removed = NULL, chosen = h.chosen AND NOT h.handed AND h.removed IS NULL, does = CASE WHEN $4 = '' THEN h.does ELSE $4 END`, f.id, who.Host, f.now, does); err != nil {
			return err
		}
		f.moves()
		if len(fresh) != 0 {
			f.name(false)
			if err := f.send(ctx); err != nil {
				return err
			}
			if err := f.add(ctx, f.term, fresh); err != nil {
				return err
			}
			f.release()
			if err := f.send(ctx); err != nil {
				return err
			}
		}
		head = f.head
		return nil
	}
	in, err := machineIn(ctx, h.pool, who.Account, name)
	switch {
	case err == nil:
		err = h.holding(ctx, who, in.id, nil, joins)
	case errors.Is(err, cloud.ErrNotFound) && who.Makes && !who.Works:
		err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO cloud.factories (account, name) VALUES ($1, $2) ON CONFLICT DO NOTHING", who.Account, name); err != nil {
				return err
			}
			in, err := machineIn(ctx, tx, who.Account, name)
			if err != nil {
				return err
			}
			f := &factory{tx: tx, id: in.id, who: who, by: &h.by}
			if err := f.begin(ctx, nil); err != nil {
				return err
			}
			if err := joins(f); err != nil {
				return err
			}
			return raises(ctx, f.tx, f.id, f.event, f.raised...)
		})
	}
	var other Mismatch
	if errors.As(err, &other) {
		err = Mismatch(fmt.Sprintf("another factory has joined as %s, and its ledger is not this one: %s", name, other))
	}
	if err == nil {
		err = h.saw(ctx, who)
	}
	return head, err
}

func (h *Hub) Head(ctx context.Context, who Machine, name string) (cloud.Head, error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return cloud.Head{}, err
	}
	return headOf(ctx, h.pool, in.id)
}

func (h *Hub) Check(ctx context.Context, secret string) (factory string, head cloud.Head, err error) {
	var id int64
	err = h.pool.QueryRow(ctx, "SELECT f.id, f.name FROM cloud.check_sessions s JOIN cloud.factories f ON f.id = s.factory WHERE s.hash = $1 AND s.expires > now()", hash(secret)).Scan(&id, &factory)
	if err != nil {
		return "", head, missing(err)
	}
	head, err = headOf(ctx, h.pool, id)
	return factory, head, err
}

func (h *Hub) Events(ctx context.Context, who Machine, name string, after uint64) ([]ledger.Event, error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return nil, err
	}
	return events(ctx, h.pool, in.id, after)
}

func (h *Hub) Add(ctx context.Context, who Machine, name string, term uint64, events []ledger.Event) (head cloud.Head, err error) {
	var reads func(f *factory, in *pgx.Batch)
	if term == 0 {
		if reads, err = beats(cloud.Beat{}); err != nil {
			return head, err
		}
	}
	err = h.inside(ctx, who, name, reads, func(f *factory) error {
		if !f.in.May(staff.Needs(staff.Lead)) {
			return ErrNotPrime
		}
		if term == 0 {
			n, err := f.beat(ctx, cloud.Beat{}, false)
			if err != nil {
				return err
			}
			term = n.Term
		}
		if !f.valid() || f.prime != who.Host || f.term != term {
			return ErrNotPrime
		}
		fresh, err := f.fresh(ctx, events)
		if err != nil {
			return err
		}
		if err := f.sent(ctx, fresh); err != nil {
			return err
		}
		err = f.add(ctx, term, fresh)
		head = f.head
		return err
	})
	if err == nil {
		err = h.saw(ctx, who)
	}
	return head, err
}

func headOf(ctx context.Context, q querier, id int64) (head cloud.Head, err error) {
	err = q.QueryRow(ctx, "SELECT sequence, hash FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1", id).Scan(&head.Sequence, &head.Hash)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return head, err
}

func (f *factory) fresh(ctx context.Context, events []ledger.Event) ([]ledger.Event, error) {
	if len(events) == 0 || events[0].Sequence == 0 {
		return nil, Mismatch("there is no event with a number")
	}
	first := events[0].Sequence
	if err := ledger.Continue(first-1, events[0].Prev, events); err != nil {
		return nil, Mismatch(err.Error())
	}
	if first > f.head.Sequence+1 {
		return nil, Mismatch(fmt.Sprintf("event %d is next, and not %d", f.head.Sequence+1, first))
	}
	fresh := events[min(f.head.Sequence+1-first, uint64(len(events))):]
	at, prev := first-1, events[0].Prev
	if held := len(events) - len(fresh); held != 0 {
		at, prev = events[held-1].Sequence, events[held-1].Hash
	}
	if at != 0 {
		var kept string
		if err := f.tx.QueryRow(ctx, "SELECT hash FROM cloud.events WHERE factory = $1 AND sequence = $2", f.id, int64(at)).Scan(&kept); err != nil {
			return nil, err
		}
		if kept != prev {
			return nil, Mismatch(fmt.Sprintf("event %d is held with another hash", at))
		}
	} else if prev != "" {
		return nil, Mismatch("event 1 follows another event")
	}
	return fresh, nil
}

func (f *factory) add(ctx context.Context, term uint64, fresh []ledger.Event) error {
	if len(fresh) == 0 {
		return nil
	}
	var sequences []int64
	var hashes, texts []string
	for _, e := range fresh {
		text, err := json.Marshal(e)
		if err != nil {
			return err
		}
		sequences = append(sequences, int64(e.Sequence))
		hashes = append(hashes, e.Hash)
		texts = append(texts, string(text))
	}
	if _, err := f.tx.Exec(ctx, "INSERT INTO cloud.events (factory, term, host, sequence, hash, event) SELECT $1, $2, $3, * FROM unnest($4::bigint[], $5::text[], $6::text[])",
		f.id, int64(term), f.who.Host, sequences, hashes, texts); err != nil {
		return fenced(err)
	}
	f.head.Sequence, f.head.Hash = ledger.Head(fresh)
	if err := f.live(ctx, fresh); err != nil {
		return err
	}
	if err := f.described(ctx, fresh); err != nil {
		return err
	}
	if err := f.letters(ctx, fresh); err != nil {
		return err
	}
	if err := f.settle(ctx, fresh); err != nil {
		return err
	}
	return f.outgoing(ctx, fresh)
}
