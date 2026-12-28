package store

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	lookEvery  = 250 * time.Millisecond
	checkEvery = 5 * time.Second
	lookMost   = 2 * time.Second

	ownLease = "lease "

	canTake = `SELECT 'can ' || md5(coalesce(string_agg(jsonb_build_array(h.host, h.does,
			h.offer->'items', coalesce(h.offer->>'full', '') <> '', h.offer->'ends',
			h.offer->'has', jsonb_path_query_array(h.offer, '$.lacks.keyvalue().key', silent => true),
			h.offer->'check'->'state', jsonb_path_query_array(h.offer, '$.check.parts[*] ? (@.passed == true).name', silent => true))::text, ' ' ORDER BY h.host), ''))
		FROM cloud.hosts h WHERE h.factory = f.id AND h.host <> f.prime AND h.serves > clock_timestamp()`

	lookFor = `WITH f AS (SELECT u.id, coalesce(p.term, 0) AS term, p.host AS prime FROM unnest($1::bigint[]) u (id) LEFT JOIN cloud.primes p ON p.factory = u.id)
		SELECT id, 0::bigint, 'prime ' || term || ' ' || coalesce(prime, 0) FROM f
		UNION ALL SELECT f.id, l.host, '` + ownLease + `' || l.id FROM f JOIN cloud.leases l ON l.factory = f.id
			WHERE EXISTS (SELECT FROM cloud.events e WHERE e.factory = l.factory AND e.sequence = l.event)
		UNION ALL SELECT id, prime, (` + canTake + `) FROM f WHERE prime IS NOT NULL
		UNION ALL SELECT f.id, prime, 'result ' || l.id FROM f JOIN cloud.leases l ON l.factory = f.id WHERE prime IS NOT NULL AND l.result <> ''
		UNION ALL SELECT f.id, prime, 'act ' || a.id || ' ' || (a.back IS NOT NULL) FROM f JOIN cloud.acts a ON a.factory = f.id WHERE prime IS NOT NULL AND ` + toHand + `
		UNION ALL SELECT f.id, prime, 'order ' || o.id FROM f JOIN cloud.orders o ON o.factory = f.id
			WHERE prime IS NOT NULL AND o.answer IS NULL AND NOT o.withdrawn AND o.until > clock_timestamp()`
)

var stillGood = `SELECT d.n FROM unnest($1::bytea[], $2::bigint[]) WITH ORDINALITY d (hash, factory, n) JOIN cloud.credentials c ON c.hash = d.hash
	WHERE NOT EXISTS (SELECT FROM cloud.hosts h WHERE h.factory = d.factory AND h.host = c.id AND h.removed IS NOT NULL) AND ` + live

type Notices struct {
	hub     *Hub
	factory int64
	host    int64
	hash    []byte
	told    chan struct{}
	known   map[string]bool
}

func (n *Notices) Told() <-chan struct{} { return n.told }

func (n *Notices) Close() { n.hub.end(n) }

func (h *Hub) Listen(ctx context.Context, token string, who Machine, name string) (*Notices, error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return nil, err
	}
	if err := joinedStill(ctx, h.pool, in.id, who.Host); err != nil {
		return nil, err
	}
	n := &Notices{hub: h, factory: in.id, host: who.Host, hash: hash(token), told: make(chan struct{}, 1)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running.Err() != nil {
		close(n.told)
		return n, nil
	}
	h.listening[n] = true
	if !h.looking {
		h.looking = true
		go h.look()
	}
	return n, nil
}

func (h *Hub) end(all ...*Notices) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, n := range all {
		if h.listening[n] {
			delete(h.listening, n)
			close(n.told)
		}
	}
}

func (h *Hub) tell(n *Notices) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listening[n] {
		select {
		case n.told <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) listeners() []*Notices {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.looking = len(h.listening) != 0
	return slices.Collect(maps.Keys(h.listening))
}

func (h *Hub) look() {
	next := time.NewTicker(lookEvery)
	defer next.Stop()
	checked := time.Now()
	for all := h.listeners(); len(all) != 0; all = h.listeners() {
		h.news(all)
		if time.Since(checked) >= checkEvery {
			checked = time.Now()
			h.check(all)
		}
		select {
		case <-h.running.Done():
			h.end(h.listeners()...)
		case <-next.C:
		}
	}
}

func (h *Hub) news(all []*Notices) {
	type place struct{ factory, host int64 }
	of := map[int64]bool{}
	for _, n := range all {
		of[n.factory] = true
	}
	ctx, cancel := context.WithTimeout(h.running, lookMost)
	defer cancel()
	found := map[place][]string{}
	var at place
	var key string
	rows, err := h.notices.Query(ctx, lookFor, slices.Collect(maps.Keys(of)))
	if err == nil {
		_, err = pgx.ForEachRow(rows, []any{&at.factory, &at.host, &key}, func() error {
			found[at] = append(found[at], key)
			return nil
		})
	}
	if err != nil {
		return
	}
	for _, n := range all {
		now := map[string]bool{}
		for _, key := range slices.Concat(found[place{n.factory, 0}], found[place{n.factory, n.host}]) {
			now[key] = true
		}
		if n.differs(now) {
			h.tell(n)
		}
		n.known = now
	}
}

func (n *Notices) differs(now map[string]bool) bool {
	for key := range now {
		if !n.known[key] {
			return true
		}
	}
	for key := range n.known {
		if !now[key] && strings.HasPrefix(key, ownLease) {
			return true
		}
	}
	return false
}

func (h *Hub) check(all []*Notices) {
	var hashes [][]byte
	var factories []int64
	for _, n := range all {
		hashes = append(hashes, n.hash)
		factories = append(factories, n.factory)
	}
	ctx, cancel := context.WithTimeout(h.running, lookMost)
	defer cancel()
	rows, err := h.notices.Query(ctx, stillGood, hashes, factories)
	if err != nil {
		return
	}
	good, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return
	}
	for i, n := range all {
		if !slices.Contains(good, int64(i+1)) {
			h.end(n)
		}
	}
}
