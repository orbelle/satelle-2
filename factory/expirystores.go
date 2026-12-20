package factory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const ExpiriesFile = "expiries.json"

func (fs *FileStore) expiriesPath() string { return filepath.Join(fs.Dir, ExpiriesFile) }

func (fs *FileStore) LoadExpiries() (Expiries, error) {
	b, err := os.ReadFile(fs.expiriesPath())
	if errors.Is(err, os.ErrNotExist) {
		return Expiries{}, nil
	}
	if err != nil {
		return nil, err
	}
	x := Expiries{}
	if err := json.Unmarshal(b, &x); err != nil {
		return nil, fmt.Errorf("%s: %w", ExpiriesFile, err)
	}
	return x, nil
}

func (fs *FileStore) PutExpiries(expected Head, rows []Expiry) error {
	if err := refuseJoined(fs.Dir); err != nil {
		return err
	}
	return lockDir(fs.Dir, false, func() error {
		return (&heldFile{fs: fs}).PutExpiries(expected, rows)
	})
}

func (h *heldFile) LoadExpiries() (Expiries, error) { return h.fs.LoadExpiries() }

func (h *heldFile) PutExpiries(expected Head, rows []Expiry) error {
	var chain []Event
	if h.loaded != nil {
		chain = h.loaded.Events
	} else {
		current, err := h.fs.read()
		if err != nil {
			return err
		}
		chain = current.Events
	}
	if HeadOf(chain) != expected {
		return ErrStaleHead
	}
	current, err := h.fs.LoadExpiries()
	if err != nil {
		return err
	}
	b, err := json.Marshal(current.Put(rows))
	if err != nil {
		return err
	}
	_, err = installed(h.fs.expiriesPath(), b, false)
	return err
}

func (c *CachedLedger) ExpiryStore() ExpiryStore { return ExpiriesOf(c.Store) }

const sqliteExpiries = `CREATE TABLE IF NOT EXISTS lease_expiries (
	subject TEXT    PRIMARY KEY,
	epoch   INTEGER NOT NULL,
	until   INTEGER NOT NULL,
	row     BLOB    NOT NULL
)`

func (s *SQLiteStore) LoadExpiries() (Expiries, error) {
	x := Expiries{}
	err := s.read(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(context.Background(), "SELECT row FROM lease_expiries")
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				return nil
			}
			return fmt.Errorf("ledger.db: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var b []byte
			if err := rows.Scan(&b); err != nil {
				return fmt.Errorf("ledger.db: %w", err)
			}
			var e Expiry
			if err := json.Unmarshal(b, &e); err != nil {
				return fmt.Errorf("ledger.db: lease_expiries: %w", err)
			}
			x[e.Subject] = e
		}
		return rows.Err()
	})
	return x, err
}

func (s *SQLiteStore) PutExpiries(expected Head, rows []Expiry) error {
	ctx := context.Background()
	return s.immediate(func(c *sql.Conn) error {
		var head Head
		if err := c.QueryRowContext(ctx, "SELECT seq, hash FROM head WHERE id = 1").Scan(&head.Seq, &head.Hash); err != nil {
			return fmt.Errorf("ledger.db: %w", err)
		}
		if head != expected {
			return ErrStaleHead
		}
		return putSQLiteExpiries(c, rows)
	})
}

func putSQLiteExpiries(c *sql.Conn, rows []Expiry) error {
	ctx := context.Background()
	if _, err := c.ExecContext(ctx, sqliteExpiries); err != nil {
		return fmt.Errorf("ledger.db: %w", err)
	}
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO lease_expiries (subject, epoch, until, row) VALUES (?, ?, ?, ?)
			ON CONFLICT (subject) DO UPDATE SET epoch = excluded.epoch, until = excluded.until, row = excluded.row`,
			r.Subject, r.Epoch, r.Until, b); err != nil {
			return fmt.Errorf("ledger.db: lease_expiries: %w", err)
		}
	}
	return nil
}

func importExpiries(c *sql.Conn, dir string) error {
	x, err := NewFileStore(dir).LoadExpiries()
	if err != nil {
		return err
	}
	return putSQLiteExpiries(c, x.Rows())
}
