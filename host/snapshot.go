package host

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	stateFile  = "state.db"
	stateLock  = "state.lock"
	stateAfter = 256
)

const stateTables = `
CREATE TABLE IF NOT EXISTS head (form TEXT NOT NULL, sequence INTEGER NOT NULL, hash TEXT NOT NULL, rest BLOB NOT NULL, aside BLOB NOT NULL) STRICT;
CREATE TABLE IF NOT EXISTS items (place INTEGER PRIMARY KEY, id TEXT NOT NULL UNIQUE, small INTEGER NOT NULL, row BLOB NOT NULL) STRICT;
CREATE TABLE IF NOT EXISTS bodies (id TEXT PRIMARY KEY, whole BLOB NOT NULL) STRICT;
CREATE TABLE IF NOT EXISTS sets (version TEXT PRIMARY KEY, whole BLOB NOT NULL) STRICT;
CREATE TABLE IF NOT EXISTS acts (act TEXT PRIMARY KEY, subject TEXT NOT NULL, sequence INTEGER NOT NULL) STRICT;
`

const noTables = `
DROP TABLE IF EXISTS head;
DROP TABLE IF EXISTS items;
DROP TABLE IF EXISTS bodies;
DROP TABLE IF EXISTS sets;
DROP TABLE IF EXISTS acts;
`

var errOnlyReads = errors.New("this command only reads, and records nothing")

type noWrites struct{ *Store }

func (noWrites) Append([]ledger.Event) error { return errOnlyReads }

type untilEnded struct {
	*Store
	ends context.Context
}

func (u untilEnded) Append(events []ledger.Event) error {
	if err := Ended(u.ends); err != nil {
		return err
	}
	return u.Store.Append(events)
}

type stateHead struct {
	form     string
	sequence uint64
	hash     string
}

type stateShelf struct {
	stateHead
	store *Store
	tx    *sql.Tx
}

type snapshot struct {
	by    *Opener
	found stateHead
	shelf *stateShelf
}

type startState struct {
	mu     sync.Mutex
	by     *Opener
	found  stateHead
	making bool
	failed bool
	ahead  func()
}

type keptAside struct {
	Last   uint64
	List   []*pended
	Missed []missed
	Gone   map[string]bool
	Files  map[string]bool
}

func Read(root string, by *Opener) (*Factory, error) {
	return fromKept(root, by, func(s *Store) engine.Store { return noWrites{s} })
}

func Record(root string, by *Opener) (*Factory, error) {
	return fromKept(root, by, func(s *Store) engine.Store { return untilEnded{s, by.Ends} })
}

func ToServe(root string, by *Opener) (*Factory, error) {
	return open(root, func(f *Factory, host string) error {
		defer f.goesAhead()()
		f.start.by = by
		if !f.looksAtStart() {
			return readsAll(f, host)
		}
		return f.callsWhile(by, func() error { return readsAll(f, host) })
	})
}

func (f *Factory) looksAtStart() (making bool) {
	s := &f.start
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.by == nil {
		return false
	}
	last, err := f.store.last()
	if err != nil {
		return s.making
	}
	shelf, why := openShelf(f.runtime(stateFile))
	s.found = stateHead{}
	if why == nil {
		s.found = shelf.stateHead
		shelf.close()
		why = f.store.fits(s.found, s.by.Form, last)
	}
	if s.making = why != nil && last != 0; s.making && s.ahead == nil && !s.failed {
		s.ahead = f.goesAhead()
	}
	return s.making
}

func (s *startState) now() (making, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.making, s.failed
}

func (s *startState) letGo(failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = failed
	if s.ahead != nil {
		s.ahead()
		s.ahead = nil
	}
}

func (f *Factory) makesState() bool {
	making, _ := f.start.now()
	return making
}

func (f *Factory) keepsStart(ctx context.Context) error {
	if !f.makesState() {
		return nil
	}
	if err := f.writesStart(ctx); err != nil {
		f.start.letGo(true)
		return err
	}
	if !f.looksAtStart() {
		f.start.letGo(false)
		f.share.hurry.Store(true)
	}
	return nil
}

func (f *Factory) writesStart(ctx context.Context) error {
	lock, err := os.OpenFile(f.runtime(stateLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for errors.Is(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
		if wait(ctx, between); ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if !f.looksAtStart() {
		return nil
	}
	kept, aside, err := f.toKeep()
	if err != nil || kept == nil {
		return err
	}
	f.start.mu.Lock()
	r := &snapshot{by: f.start.by, found: f.start.found}
	f.start.mu.Unlock()
	return r.replaces(f.runtime(stateFile), true, kept, aside)
}

func fromKept(root string, by *Opener, through func(*Store) engine.Store) (*Factory, error) {
	return open(root, func(f *Factory, host string) error {
		f.reads = &snapshot{by: by}
		var last uint64
		uses := func() (why, err error) {
			if last, err = f.store.last(); err != nil {
				return nil, err
			}
			s, why := openShelf(f.runtime(stateFile))
			if why != nil {
				return why, nil
			}
			f.reads.found = s.stateHead
			if why = f.store.fits(s.stateHead, by.Form, last); why == nil {
				why = f.asidesFrom(s)
			}
			if why != nil {
				s.close()
				return why, nil
			}
			f.reads.shelf = s
			f.Book, err = f.restored(through(f.store), s, by, last, host, time.Now)
			return nil, err
		}
		return f.usesOrMakes(by.Ends, uses, func(why error) (err error) {
			f.madeAgain(by, last, why)
			if f.Book, err = engine.Open(through(f.store), host, time.Now); err != nil || f.keepState() != nil {
				return err
			}
			_, err = uses()
			return err
		})
	})
}

func (f *Factory) restored(store engine.Store, s *stateShelf, by *Opener, to uint64, host string, now func() time.Time) (*engine.Book, error) {
	b, err := engine.Restore(store, s, host, now)
	if err == nil {
		b.Loses(func(why error) (done func(), err error) {
			f.madeAgain(by, to, why)
			return f.takesTurn(by.Ends)
		})
	}
	return b, err
}

func (s *Store) fits(h stateHead, form string, to uint64) error {
	switch {
	case h.form != form:
		return otherForm{h.form, form}
	case h.sequence > to:
		return engine.Unfit{Why: fmt.Errorf("it is of entry %d, and the ledger is read only to entry %d", h.sequence, to)}
	case !s.holds(h.sequence, h.hash):
		return engine.Unfit{Why: fmt.Errorf("it is of entry %d, which the ledger does not hold with that hash", h.sequence)}
	}
	return nil
}

func (s *Store) holds(sequence uint64, hash string) bool {
	if sequence == 0 {
		return false
	}
	e, err := s.one(sequence - 1)
	return err == nil && e.Sequence == sequence && e.Hash == hash
}

func openShelf(path string) (*stateShelf, error) {
	store, err := openStore(path, "rw")
	if err != nil {
		return nil, err
	}
	s := &stateShelf{store: store}
	if s.tx, err = store.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true}); err == nil {
		s.stateHead, err = headOf(s.tx)
	}
	if err != nil {
		s.close()
		if _, missing := os.Stat(path); errors.Is(missing, os.ErrNotExist) {
			err = errNoState
		}
		return nil, err
	}
	return s, nil
}

func headOf(tx *sql.Tx) (h stateHead, err error) {
	err = tx.QueryRow("SELECT form, sequence, hash FROM head").Scan(&h.form, &h.sequence, &h.hash)
	return h, err
}

func (s *stateShelf) close() {
	if s.tx != nil {
		s.tx.Rollback()
	}
	s.store.Close()
}

func (s *stateShelf) one(text string, args ...any) (data []byte, err error) {
	err = s.tx.QueryRow(text, args...).Scan(&data)
	return data, err
}

func (s *stateShelf) Head() (uint64, string) { return s.sequence, s.hash }

func (s *stateShelf) Rest() ([]byte, error) { return s.one("SELECT rest FROM head") }

func (s *stateShelf) Item(id string) ([]byte, error) {
	return s.one("SELECT whole FROM bodies WHERE id = ?", id)
}

func (s *stateShelf) Set(version string) ([]byte, error) {
	return s.one("SELECT whole FROM sets WHERE version = ?", version)
}

func (s *stateShelf) Act(act string) (subject string, sequence uint64, found bool, err error) {
	err = s.tx.QueryRow("SELECT subject, sequence FROM acts WHERE act = ?", act).Scan(&subject, &sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	return subject, sequence, err == nil, err
}

func (s *stateShelf) Row(id string) ([]byte, bool, error) {
	data, err := s.one("SELECT row FROM items WHERE id = ?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

func (s *stateShelf) Rows() ([]engine.ShelfRow, error) {
	rows, err := s.tx.Query("SELECT id, small, CASE WHEN small THEN row ELSE (SELECT whole FROM bodies WHERE bodies.id = items.id) END FROM items ORDER BY place")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []engine.ShelfRow
	for rows.Next() {
		var row engine.ShelfRow
		if err := rows.Scan(&row.ID, &row.Small, &row.Data); err != nil {
			return nil, err
		}
		all = append(all, row)
	}
	return all, rows.Err()
}

func (f *Factory) asidesFrom(s *stateShelf) error {
	data, err := s.one("SELECT aside FROM head")
	if err != nil {
		return err
	}
	var kept keptAside
	if err := whole.Read(data, &kept); err != nil {
		return err
	}
	p := &f.pending
	p.read, p.last, p.list, p.missed, p.gone, p.files = true, kept.Last, kept.List, kept.Missed, kept.Gone, kept.Files
	return nil
}

func (f *Factory) keepState() error {
	r := f.reads
	if r == nil || Ended(r.by.Ends) != nil || r.shelf != nil && !f.Book.Anew() && f.Book.Later() < stateAfter {
		return nil
	}
	kept, aside, err := f.toKeep()
	if err != nil || kept == nil {
		return err
	}
	anew := f.Book.Anew()
	if r.shelf != nil {
		r.shelf.close()
		r.shelf = nil
	}
	lock, err := os.OpenFile(f.runtime(stateLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return r.replaces(f.runtime(stateFile), anew, kept, aside)
}

func (r *snapshot) replaces(path string, anew bool, kept *engine.Kept, aside []byte) error {
	failed := r.write(path, anew, kept, aside)
	if failed == nil {
		return nil
	}
	if s, err := openShelf(path); err == nil {
		now := s.stateHead
		s.close()
		if now != r.found {
			return nil
		}
	}
	for _, end := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + end); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if !anew {
		return failed
	}
	r.found = stateHead{}
	return r.write(path, true, kept, aside)
}

func (f *Factory) toKeep() (kept *engine.Kept, aside []byte, err error) {
	restarts := f.restarts.Load()
	if aside, err = f.asidesNow(); err != nil {
		return nil, nil, err
	}
	if err := f.Book.Follow(); err != nil {
		return nil, nil, err
	}
	if kept, err = f.Book.Keep(); err != nil {
		return nil, nil, err
	}
	if f.restarts.Load() != restarts || !f.store.holds(kept.Sequence, kept.Hash) {
		return nil, nil, nil
	}
	return kept, aside, nil
}

func (f *Factory) asidesNow() ([]byte, error) {
	if _, err := f.pended(); err != nil {
		return nil, err
	}
	p := &f.pending
	p.mu.Lock()
	defer p.mu.Unlock()
	return whole.Write(keptAside{p.last, p.list, p.missed, p.gone, p.files})
}

func (r *snapshot) write(path string, anew bool, kept *engine.Kept, aside []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	file.Close()
	store, err := openStore(path, "rw")
	if err != nil {
		return err
	}
	defer store.Close()
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(stateTables); err != nil {
		return err
	}
	switch now, err := headOf(tx); {
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	case now != r.found:
		return nil
	}
	if anew {
		if _, err := tx.Exec(noTables + stateTables); err != nil {
			return err
		}
	}
	put := func(text string, args ...any) {
		if err == nil {
			_, err = tx.Exec(text, args...)
		}
	}
	put("DELETE FROM head")
	put("INSERT INTO head VALUES (?, ?, ?, ?, ?)", r.by.Form, int64(kept.Sequence), kept.Hash, kept.Rest, aside)
	for _, it := range kept.Items {
		put("INSERT OR REPLACE INTO items VALUES (?, ?, ?, ?)", it.Place, it.ID, it.Small, it.Row)
		put("INSERT OR REPLACE INTO bodies VALUES (?, ?)", it.ID, it.Whole)
	}
	for version, set := range kept.Sets {
		put("INSERT OR REPLACE INTO sets VALUES (?, ?)", version, set)
	}
	for _, a := range kept.Acts {
		put("INSERT OR REPLACE INTO acts VALUES (?, ?, ?)", a.Act, a.Subject, int64(a.Sequence))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (f *Factory) Close() error {
	f.start.letGo(false)
	if f.reads != nil {
		f.keepState()
		if s := f.reads.shelf; s != nil {
			s.close()
		}
	}
	return f.store.Close()
}
