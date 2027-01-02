package host

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const schema = `
CREATE TABLE IF NOT EXISTS events (sequence INTEGER PRIMARY KEY, event TEXT NOT NULL) STRICT;
CREATE TRIGGER IF NOT EXISTS events_kept BEFORE DELETE ON events BEGIN SELECT RAISE(ABORT, 'the ledger is append only'); END;
CREATE TRIGGER IF NOT EXISTS events_fixed BEFORE UPDATE ON events BEGIN SELECT RAISE(ABORT, 'the ledger is append only'); END;
CREATE INDEX IF NOT EXISTS events_subject ON events(json_extract(event, '$.Subject'));
CREATE INDEX IF NOT EXISTS events_operation ON events(json_extract(event, '$.Operation'));
`

const patience = 30 * time.Second

type Store struct {
	db   *sql.DB
	bell string
}

func OpenStore(path string) (*Store, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err == nil {
		err = file.Close()
	} else if errors.Is(err, os.ErrExist) {
		err = os.Chmod(path, 0o600)
	}
	if err != nil {
		return nil, err
	}
	s, err := openStore(path, "rwc")
	if err != nil {
		return nil, err
	}
	for began := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		_, err := s.db.Exec(schema)
		if err == nil {
			return s, nil
		}
		var busy *sqlite.Error
		if !errors.As(err, &busy) || busy.Code()&0xff != sqlite3.SQLITE_BUSY || time.Since(began) > patience {
			s.Close()
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
}

func openStore(path, mode string) (*Store, error) {
	q := url.Values{"mode": {mode}, "_txlock": {"immediate"}}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", patience.Milliseconds()))
	if mode != "ro" {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(FULL)")
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &Store{db, bellOf(path)}, nil
}

func ReadCopy(path string) ([]ledger.Event, error) {
	if log, err := os.Stat(path + "-wal"); err == nil && log.Size() != 0 {
		return nil, errors.New("beside the copy is a -wal file with events that the copy lacks: make it with sqlite3 \"file:LEDGER?mode=ro\" \".backup COPY\"")
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{"mode": {"ro"}, "immutable": {"1"}}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT sequence, event FROM events ORDER BY sequence")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []ledger.Event
	for rows.Next() {
		var number int64
		var text string
		if err := rows.Scan(&number, &text); err != nil {
			return nil, err
		}
		var e ledger.Event
		if json.Unmarshal([]byte(text), &e) != nil {
			return nil, fmt.Errorf("event %d of the copy cannot be read", number)
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Read(after uint64) ([]ledger.Event, error) {
	return s.query("SELECT event FROM events WHERE sequence > ? ORDER BY sequence", int64(after))
}

func (s *Store) newest(n int) ([]ledger.Event, error) {
	return s.query("SELECT event FROM events ORDER BY sequence DESC LIMIT ?", n)
}

func (s *Store) one(after uint64) (ledger.Event, error) {
	return s.single("SELECT event FROM events WHERE sequence > ? ORDER BY sequence LIMIT 1", int64(after))
}

const ofSubject = "SELECT event FROM events WHERE json_extract(event, '$.Subject') = ? ORDER BY sequence"

func (s *Store) about(id string) ([]ledger.Event, error) { return s.query(ofSubject, id) }

func (s *Store) told(id string, after uint64) ([]ledger.Event, error) {
	return s.query("SELECT event FROM events WHERE json_extract(event, '$.Subject') = ? AND json_extract(event, '$.Operation') = ? AND sequence > ? ORDER BY sequence", id, engine.OpWishTold, int64(after))
}

func (s *Store) did(operation string, after uint64) ([]ledger.Event, error) {
	return s.query("SELECT event FROM events WHERE json_extract(event, '$.Operation') = ? AND sequence > ? ORDER BY sequence", operation, int64(after))
}

func (s *Store) refused(mark string) bool {
	e, err := s.single("SELECT event FROM events WHERE json_extract(event, '$.Operation') = ? AND json_extract(event, '$.Session') = ? LIMIT 1", OpNotTaken, refusedMark+mark)
	return err == nil && e.Sequence != 0
}

func (s *Store) born(id string) (ledger.Event, error) { return s.single(ofSubject+" LIMIT 1", id) }

func (s *Store) applied(to uint64) (engine.Applied, error) {
	last, err := s.query("SELECT event FROM events WHERE json_extract(event, '$.Operation') = ? AND sequence <= ? ORDER BY sequence DESC LIMIT 1", engine.OpApplied, int64(to))
	if err != nil {
		return engine.Applied{}, err
	}
	ruled := func(kind string) ([]ledger.Event, error) {
		return s.query("SELECT event FROM events WHERE json_extract(event, '$.Operation') >= ? AND json_extract(event, '$.Operation') < ? AND sequence <= ? ORDER BY sequence", kind+".", kind+"/", int64(to))
	}
	members, err := ruled("member")
	if err != nil {
		return engine.Applied{}, err
	}
	settings, err := ruled("running")
	if err != nil {
		return engine.Applied{}, err
	}
	return engine.AppliedBy(slices.Concat(last, members, settings)...)
}

func (s *Store) raised(id string) (raised engine.Raised, found bool, err error) {
	if id == "" {
		return raised, false, nil
	}
	e, err := s.single("SELECT event FROM events WHERE json_extract(event, '$.Subject') = ? AND json_extract(event, '$.Operation') IN (?, ?) ORDER BY sequence LIMIT 1", id, engine.OpCreated, engine.OpTried)
	if err != nil || e.Sequence == 0 {
		return raised, false, err
	}
	raised, err = engine.RaisedBy(e)
	return raised, err == nil, err
}

func (s *Store) lastStart() (at time.Time, err error) {
	var unread error
	err = s.each(func(e ledger.Event) bool {
		if !engine.StartsWork(e) {
			return true
		}
		at, unread = time.Parse(time.RFC3339Nano, e.At)
		return false
	}, "SELECT event FROM events WHERE json_extract(event, '$.Operation') = ? ORDER BY sequence DESC", engine.OpStarted)
	return at, errors.Join(err, unread)
}

func (s *Store) Following(event uint64) ([]ledger.Event, error) {
	e, err := s.one(event - 1)
	if err != nil || e.Subject == "" {
		return []ledger.Event{e}, err
	}
	events, err := s.about(e.Subject)
	return slices.DeleteFunc(events, func(o ledger.Event) bool { return o.Sequence < event }), err
}

func (s *Store) single(text string, args ...any) (e ledger.Event, err error) {
	events, err := s.query(text, args...)
	if len(events) != 0 {
		e = events[0]
	}
	return e, err
}

func (s *Store) query(text string, args ...any) (events []ledger.Event, err error) {
	err = s.each(func(e ledger.Event) bool {
		events = append(events, e)
		return true
	}, text, args...)
	if err != nil {
		return nil, err
	}
	return events, nil
}

func (s *Store) through(see func(ledger.Event) error, text string, args ...any) (err error) {
	failed := s.each(func(e ledger.Event) bool {
		err = see(e)
		return err == nil
	}, text, args...)
	return cmp.Or(err, failed)
}

func (s *Store) each(see func(ledger.Event) bool, text string, args ...any) error {
	rows, err := s.db.Query(text, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return err
		}
		var e ledger.Event
		if err := json.Unmarshal([]byte(text), &e); err != nil {
			return err
		}
		if !see(e) {
			return nil
		}
	}
	return rows.Err()
}

func (s *Store) since(operations ...string) (first uint64, err error) {
	for _, operation := range operations {
		var at uint64
		if err := s.db.QueryRow("SELECT coalesce(min(sequence), 0) FROM events WHERE instr(event, ?) > 0", `"`+operation+`"`).Scan(&at); err != nil {
			return 0, err
		}
		if at != 0 && (first == 0 || at < first) {
			first = at
		}
	}
	return first, nil
}

func (s *Store) Append(events []ledger.Event) error {
	return s.write(func(tx *sql.Tx, last uint64) error { return insert(tx, last, events) })
}

func (s *Store) appendsPart(events []ledger.Event) error {
	return s.write(func(tx *sql.Tx, last uint64) error {
		if _, err := tx.Exec("PRAGMA user_version = 1"); err != nil {
			return err
		}
		return insert(tx, last, events)
	})
}

func (s *Store) isWhole() error {
	return s.write(func(tx *sql.Tx, _ uint64) error {
		_, err := tx.Exec("PRAGMA user_version = 0")
		return err
	})
}

func (s *Store) whole() (whole bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM events) AND (SELECT user_version FROM pragma_user_version) = 0").Scan(&whole)
	return whole, err
}

func (s *Store) TakeOver(last, common uint64, events []ledger.Event) error {
	return s.write(func(tx *sql.Tx, now uint64) error {
		if now != last {
			return engine.ErrMoved
		}
		if _, err := tx.Exec("DROP TRIGGER events_kept"); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM events WHERE sequence > ?", int64(common)); err != nil {
			return err
		}
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		return insert(tx, common, events)
	})
}

func (s *Store) write(do func(tx *sql.Tx, last uint64) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last uint64
	if err := tx.QueryRow("SELECT coalesce(max(sequence), 0) FROM events").Scan(&last); err != nil {
		return err
	}
	if err := do(tx, last); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	ring(s.bell)
	return nil
}

func insert(tx *sql.Tx, last uint64, events []ledger.Event) error {
	for _, e := range events {
		last++
		if e.Sequence != last {
			return engine.ErrMoved
		}
		text, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO events (sequence, event) VALUES (?, ?)", int64(e.Sequence), string(text)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) first() (hash string, err error) {
	var text string
	err = s.db.QueryRow("SELECT event FROM events ORDER BY sequence LIMIT 1").Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var e ledger.Event
	err = json.Unmarshal([]byte(text), &e)
	return e.Hash, err
}
