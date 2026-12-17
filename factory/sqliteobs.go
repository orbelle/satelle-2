package factory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const obsColumns = "line, id, hash, prev, at, actor, host, session, op, subject, epoch, evidence"

const ImportedLogSuffix = ".imported"

func (s *SQLiteStore) ObservationTail() (uint64, string, error) {
	var n uint64
	var hash string
	err := s.db.QueryRow("SELECT line, hash FROM observations ORDER BY line DESC LIMIT 1").Scan(&n, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("ledger.db: observations: %w", err)
	}
	return n, hash, nil
}

func (s *SQLiteStore) ScanObservations(m ObsMatch, fn func(ObsLine) bool) error {
	lines, err := sqliteObservations(context.Background(), s.db, m)
	if err != nil {
		return err
	}
	for _, o := range lines {
		if !fn(o) {
			return nil
		}
	}
	return nil
}

func (s *SQLiteStore) AppendObservation(line ObsLine, m ObsMatch, dup func(ObsLine) bool) (bool, error) {
	written := false
	err := s.immediate(func(c *sql.Conn) error {
		ctx := context.Background()
		if dup != nil {
			lines, err := sqliteObservations(ctx, c, m)
			if err != nil {
				return err
			}
			for _, o := range lines {
				if m.Matches(o) && dup(o) {
					return nil
				}
			}
		}
		var n uint64
		var hash string
		err := c.QueryRowContext(ctx, "SELECT line, hash FROM observations ORDER BY line DESC LIMIT 1").Scan(&n, &hash)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("ledger.db: observations: %w", err)
		}
		next, _, err := NextObsLine(line, n, hash)
		if err != nil {
			return err
		}
		if err := insertObservation(c, next); err != nil {
			return err
		}
		written = true
		return nil
	})
	return written, err
}

func insertObservation(c execer, o ObsLine) error {
	_, err := c.ExecContext(context.Background(), "INSERT INTO observations ("+obsColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		o.N, o.ID, o.Hash, o.Prev, o.At, o.Actor, o.Host, o.Session, o.Op, o.Subject, o.Epoch, string(o.Evidence))
	if err != nil {
		return fmt.Errorf("ledger.db: observation line %d: %w", o.N, err)
	}
	return nil
}

func sqliteObservations(ctx context.Context, q querier, m ObsMatch) ([]ObsLine, error) {
	where := []string{"line > ?"}
	args := []any{m.After}
	if m.ID != "" {
		where = append(where, "id = ?")
		args = append(args, m.ID)
	}
	if len(m.Ops) != 0 {
		where = append(where, "op IN (?"+strings.Repeat(", ?", len(m.Ops)-1)+")")
		for _, op := range m.Ops {
			args = append(args, op)
		}
	}
	rows, err := q.QueryContext(ctx, "SELECT "+obsColumns+" FROM observations WHERE "+strings.Join(where, " AND ")+" ORDER BY line", args...)
	if err != nil {
		return nil, fmt.Errorf("ledger.db: observations: %w", err)
	}
	defer rows.Close()
	var out []ObsLine
	for rows.Next() {
		var o ObsLine
		var stored, evidence string
		if err := rows.Scan(&o.N, &o.ID, &stored, &o.Prev, &o.At, &o.Actor, &o.Host, &o.Session, &o.Op, &o.Subject, &o.Epoch, &evidence); err != nil {
			return nil, fmt.Errorf("ledger.db: observations: %w", err)
		}
		o.Evidence = json.RawMessage(evidence)
		b, err := o.Canonical()
		if err != nil {
			return nil, fmt.Errorf("ledger.db: observation line %d: %w", o.N, err)
		}
		o.Hash = lineHash(b)
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger.db: observations: %w", err)
	}
	return out, nil
}

func importFileLog(c execer, dir string) (bool, error) {
	path := ObservationLogPath(dir)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		return false, fmt.Errorf("%s: the last line is incomplete; satelle doctor reports it, and the log moves into ledger.db once it verifies", path)
	}
	for raw := range bytes.Lines(b) {
		raw = bytes.TrimSuffix(raw, []byte("\n"))
		o, err := DecodeObsLine(raw)
		if err != nil {
			return false, fmt.Errorf("%s: a line does not parse (%v); satelle doctor reports it", path, err)
		}
		canonical, err := o.Canonical()
		if err != nil || !bytes.Equal(canonical, raw) {
			return false, fmt.Errorf("%s: line %d is not in its canonical form; satelle doctor reports it", path, o.N)
		}
		if err := insertObservation(c, o); err != nil {
			return false, fmt.Errorf("%s: %w; satelle doctor reports it", path, err)
		}
	}
	return true, nil
}

func setFileLogAside(dir string) error {
	path := ObservationLogPath(dir)
	if err := os.Rename(path, path+ImportedLogSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

type sqliteAt string

func (d sqliteAt) store() (*SQLiteStore, error) { return sharedSQLite(filepath.Clean(string(d))) }

func (d sqliteAt) AppendObservation(line ObsLine, m ObsMatch, dup func(ObsLine) bool) (bool, error) {
	s, err := d.store()
	if err != nil {
		return false, err
	}
	return s.AppendObservation(line, m, dup)
}

func (d sqliteAt) ScanObservations(m ObsMatch, fn func(ObsLine) bool) error {
	s, err := d.store()
	if err != nil {
		return err
	}
	return s.ScanObservations(m, fn)
}

func (d sqliteAt) ObservationTail() (uint64, string, error) {
	s, err := d.store()
	if err != nil {
		return 0, "", err
	}
	return s.ObservationTail()
}
