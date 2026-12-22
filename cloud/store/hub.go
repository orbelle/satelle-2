package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

type Mismatch string

func (m Mismatch) Error() string { return string(m) }

type Hub struct{ pool *pgxpool.Pool }

func OpenHub(ctx context.Context, address string, tracer pgx.QueryTracer) (*Hub, error) {
	pool, err := connect(ctx, address, tracer)
	return &Hub{pool}, err
}

func (h *Hub) Close() { h.pool.Close() }

func (h *Hub) Known(ctx context.Context) (int, error) {
	at, err := known(ctx, h.pool)
	if err != nil {
		return at, err
	}
	if _, err := h.pool.Exec(ctx, "SELECT c.hash, c.account, c.factory FROM cloud.credentials c, cloud.factories, cloud.events LIMIT 0"); err != nil {
		return at, cause(err)
	}
	return at, nil
}

func (h *Hub) Account(ctx context.Context, token string) (account int64, only string, err error) {
	err = h.pool.QueryRow(ctx, "SELECT account, factory FROM cloud.credentials WHERE hash = $1", hash(token)).Scan(&account, &only)
	return account, only, missing(err)
}

func (h *Hub) Join(ctx context.Context, account int64, name string, first ledger.Event) (head cloud.Head, err error) {
	if first.Sequence != 1 {
		return head, Mismatch("a factory joins with the first event of its ledger")
	}
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO cloud.factories (account, name) VALUES ($1, $2) ON CONFLICT DO NOTHING", account, name); err != nil {
			return err
		}
		head, err = add(ctx, tx, account, name, []ledger.Event{first})
		return err
	})
	var other Mismatch
	if errors.As(err, &other) {
		err = Mismatch(fmt.Sprintf("another factory has joined as %s, and its ledger is not this one: %s", name, other))
	}
	return head, err
}

func (h *Hub) Head(ctx context.Context, account int64, name string) (cloud.Head, error) {
	id, err := factoryID(ctx, h.pool, account, name)
	if err != nil {
		return cloud.Head{}, err
	}
	return headOf(ctx, h.pool, id)
}

func (h *Hub) Add(ctx context.Context, account int64, name string, events []ledger.Event) (head cloud.Head, err error) {
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		head, err = add(ctx, tx, account, name, events)
		return err
	})
	return head, err
}

func headOf(ctx context.Context, q querier, id int64) (head cloud.Head, err error) {
	err = q.QueryRow(ctx, "SELECT sequence, hash FROM cloud.events WHERE factory = $1 ORDER BY sequence DESC LIMIT 1", id).Scan(&head.Sequence, &head.Hash)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return head, err
}

func add(ctx context.Context, tx pgx.Tx, account int64, name string, events []ledger.Event) (cloud.Head, error) {
	id, err := factoryID(ctx, tx, account, name)
	if err != nil {
		return cloud.Head{}, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", id); err != nil {
		return cloud.Head{}, err
	}
	head, err := headOf(ctx, tx, id)
	if err != nil {
		return head, err
	}
	if len(events) == 0 || events[0].Sequence == 0 {
		return head, Mismatch("there is no event with a number")
	}
	first := events[0].Sequence
	if err := ledger.Continue(first-1, events[0].Prev, events); err != nil {
		return head, Mismatch(err.Error())
	}
	if first > head.Sequence+1 {
		return head, Mismatch(fmt.Sprintf("event %d is next, and not %d", head.Sequence+1, first))
	}
	fresh := events[min(head.Sequence+1-first, uint64(len(events))):]
	at, prev := first-1, events[0].Prev
	if held := len(events) - len(fresh); held != 0 {
		at, prev = events[held-1].Sequence, events[held-1].Hash
	}
	if at != 0 {
		var kept string
		if err := tx.QueryRow(ctx, "SELECT hash FROM cloud.events WHERE factory = $1 AND sequence = $2", id, int64(at)).Scan(&kept); err != nil {
			return head, err
		}
		if kept != prev {
			return head, Mismatch(fmt.Sprintf("event %d is held with another hash", at))
		}
	} else if prev != "" {
		return head, Mismatch("event 1 follows another event")
	}
	if len(fresh) == 0 {
		return head, nil
	}
	var sequences []int64
	var hashes, texts []string
	for _, e := range fresh {
		text, err := json.Marshal(e)
		if err != nil {
			return head, err
		}
		sequences = append(sequences, int64(e.Sequence))
		hashes = append(hashes, e.Hash)
		texts = append(texts, string(text))
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cloud.events (factory, sequence, hash, event) SELECT $1, * FROM unnest($2::bigint[], $3::text[], $4::text[])",
		id, sequences, hashes, texts); err != nil {
		return head, err
	}
	head.Sequence, head.Hash = ledger.Head(fresh)
	return head, nil
}
