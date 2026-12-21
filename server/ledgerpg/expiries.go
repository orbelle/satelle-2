package ledgerpg

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
)

const expiriesMigration = `CREATE TABLE hub_lease_expiries (
		factory text NOT NULL REFERENCES hub_factories (factory),
		subject text NOT NULL,
		epoch   bigint NOT NULL,
		until   bigint NOT NULL,
		expiry  bytea NOT NULL,
		PRIMARY KEY (factory, subject)
	);`

var expiryCacheAge = 2 * time.Second

type expiryCache struct {
	mu   sync.Mutex
	rows factory.Expiries
	at   time.Time
}

func (s *Store) LoadExpiries() (factory.Expiries, error) {
	s.expiries.mu.Lock()
	defer s.expiries.mu.Unlock()
	if s.expiries.rows != nil && time.Since(s.expiries.at) < expiryCacheAge {
		return s.expiries.rows, nil
	}
	x, err := s.queryExpiries()
	if err != nil {
		return nil, err
	}
	s.expiries.rows, s.expiries.at = x, time.Now()
	return x, nil
}

// LoadExpiriesNow reads the expiry rows themselves, never the cache
// (factory.FreshExpiries): a command reads them under the factory's writer
// lock, so a renewal through another machine is never hidden from it by a
// copy this machine cached (sto_c1a132a7, Fable M1). It refreshes the cache
// that reads outside a command use.
func (s *Store) LoadExpiriesNow() (factory.Expiries, error) {
	x, err := s.queryExpiries()
	if err != nil {
		return nil, err
	}
	s.expiries.mu.Lock()
	defer s.expiries.mu.Unlock()
	s.expiries.rows, s.expiries.at = x, time.Now()
	return x, nil
}

func (s *Store) remember(rows []factory.Expiry) {
	s.expiries.mu.Lock()
	defer s.expiries.mu.Unlock()
	if s.expiries.rows != nil {
		s.expiries.rows = s.expiries.rows.Put(rows)
	}
}

func (s *Store) queryExpiries() (factory.Expiries, error) {
	x := factory.Expiries{}
	id, err := s.ready()
	if errors.Is(err, ErrNoLedger) {
		return x, nil
	}
	if err != nil {
		return nil, err
	}
	c, cancel := ctx()
	defer cancel()
	rows, err := s.db.pool.Query(c, `SELECT expiry FROM hub_lease_expiries WHERE factory = $1`, id)
	if err != nil {
		return nil, s.db.fail("load the lease expiries of "+id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, s.db.fail("load the lease expiries of "+id, err)
		}
		var e factory.Expiry
		if err := json.Unmarshal(b, &e); err != nil {
			return nil, fmt.Errorf("ledgerpg: lease expiry of factory %s: %w", id, err)
		}
		x[e.Subject] = e
	}
	if err := rows.Err(); err != nil {
		return nil, s.db.fail("load the lease expiries of "+id, err)
	}
	return x, nil
}

func (s *Store) PutExpiries(expected factory.Head, rows []factory.Expiry) error {
	id, err := s.ready()
	if err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	tx, err := s.db.pool.Begin(c)
	if err != nil {
		return s.db.fail("renew a lease of "+id, err)
	}
	defer tx.Rollback(c)
	if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockFactory, id); err != nil {
		return s.db.fail("renew a lease of "+id, err)
	}
	var head factory.Head
	err = tx.QueryRow(c, `SELECT seq, hash FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoLedger
	}
	if err != nil {
		return s.db.fail("renew a lease of "+id, err)
	}
	if head != expected {
		return factory.ErrStaleHead
	}
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(c, `INSERT INTO hub_lease_expiries (factory, subject, epoch, until, expiry) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (factory, subject) DO UPDATE SET epoch = EXCLUDED.epoch, until = EXCLUDED.until, expiry = EXCLUDED.expiry`,
			id, r.Subject, int64(r.Epoch), r.Until, b); err != nil {
			return s.db.fail("renew a lease of "+id, err)
		}
	}
	if err := tx.Commit(c); err != nil {
		return s.db.fail("renew a lease of "+id, err)
	}
	s.remember(rows)
	return nil
}
