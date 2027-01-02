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

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	stateFile  = "state.db"
	stateLock  = "state.lock"
	stateAfter = 256
	partOfAll  = 10000
)

const stateTables = `
CREATE TABLE IF NOT EXISTS head (form TEXT NOT NULL, sequence INTEGER NOT NULL, hash TEXT NOT NULL, rest BLOB NOT NULL, past BLOB NOT NULL, aside BLOB NOT NULL) STRICT;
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

var (
	errOnlyReads = errors.New("this command only reads, and records nothing")
	errInPlace   = errors.New("the state is in place already")
)

type noWrites struct{ *Store }

func (noWrites) Append([]ledger.Event) error { return errOnlyReads }

type inParts struct {
	*Store
	most int
}

func (p inParts) Read(after uint64) ([]ledger.Event, error) {
	return p.query("SELECT event FROM events WHERE sequence > ? ORDER BY sequence LIMIT ?", int64(after), p.most)
}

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
	yields bool
	ahead  func()
}

type keptAside struct {
	Last  uint64
	Sides query.Asides
	Told  told
}

type wholeShelf struct{ *stateShelf }

func Read(root string, by *Opener) (*Factory, error) {
	return fromKept(root, by, func(s *Store) engine.Store { return noWrites{s} })
}

func Record(root string, by *Opener) (*Factory, error) {
	return fromKept(root, by, func(s *Store) engine.Store { return untilEnded{s, by.Ends} })
}

func ToServe(root string, by *Opener) (*Factory, error) {
	return open(root, goesOnOrReads(by))
}

func goesOnOrReads(by *Opener) func(f *Factory, host string) error {
	return func(f *Factory, host string) error {
		defer f.goesAhead()()
		f.start.by = by
		if !f.looksAtStart() {
			last, err := f.store.last()
			if err != nil || last == 0 {
				return readsAll(f, host)
			}
			if f.goesOn(host, last) {
				return nil
			}
			f.dropsState()
			if !f.looksAtStart() {
				return readsAll(f, host)
			}
		}
		return f.callsWhile(by, func() error { return readsAll(f, host) })
	}
}

func KeepState(ctx context.Context, root string, by *Opener, tell func(done, all uint64)) error {
	return keepsInParts(ctx, root, by, partOfAll, tell)
}

func keepsInParts(ctx context.Context, root string, by *Opener, most int, tell func(done, all uint64)) error {
	f, err := open(root, func(f *Factory, host string) error {
		if f.start.by = by; !f.looksAtStart() {
			return errInPlace
		}
		return f.readsInParts(ctx, host, most, tell)
	})
	if errors.Is(err, errInPlace) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.keepsStart(ctx); err != nil {
		return err
	}
	if f.makesState() {
		return errors.New("the ledger was replaced while its events were read")
	}
	return nil
}

func (f *Factory) readsInParts(ctx context.Context, host string, most int, tell func(done, all uint64)) (err error) {
	if f.Book, err = engine.Open(inParts{f.store, most}, host, time.Now); err != nil {
		return err
	}
	for {
		done, _ := f.Book.Head()
		all, err := f.store.last()
		if err != nil {
			return err
		}
		if tell(done, max(done, all)); done >= all {
			return nil
		}
		if err := Ended(ctx); err != nil {
			return err
		}
		if err := f.Book.Follow(); err != nil {
			return err
		}
	}
}

func (f *Factory) goesOn(host string, last uint64) bool {
	s, err := openShelf(f.runtime(stateFile))
	if err != nil {
		return false
	}
	defer s.close()
	if err = f.store.fits(s.stateHead, f.start.by.Form, last); err == nil {
		err = f.asidesFrom(s)
	}
	if err == nil {
		f.Book, err = engine.Reopen(f.store, wholeShelf{s}, host, time.Now)
	}
	if err != nil {
		f.pending.forget()
		f.saidAt.Store(nil)
	}
	return err == nil
}

func (f *Factory) dropsState() {
	lock, err := f.locks(stateLock, 0)
	if err != nil {
		return
	}
	defer lock.Close()
	removesState(f.runtime(stateFile), f.start.found)
}

func removesState(path string, found stateHead) (removed bool, err error) {
	if s, err := openShelf(path); err == nil {
		now := s.stateHead
		s.close()
		if now != found {
			return false, nil
		}
	}
	for _, end := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + end); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

func (f *Factory) looksAtStart() (making bool) {
	s := &f.start
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.by == nil || s.yields {
		s.making = false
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

func (s *startState) yield(to bool) (was bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, s.yields = s.yields, to
	return was
}

func (s *startState) yielded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.yields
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
	b, err := engine.Restore(store, s, stateAfter, host, now)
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

func (s *stateShelf) each(text string, sees func(*sql.Rows) error) error {
	rows, err := s.tx.Query(text)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := sees(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *stateShelf) Rows() (all []engine.ShelfRow, err error) {
	err = s.each("SELECT id, small, CASE WHEN small THEN row ELSE (SELECT whole FROM bodies WHERE bodies.id = items.id) END FROM items ORDER BY place", func(rows *sql.Rows) error {
		var row engine.ShelfRow
		err := rows.Scan(&row.ID, &row.Small, &row.Data)
		all = append(all, row)
		return err
	})
	return all, err
}

func (s *stateShelf) Past() ([]byte, error) { return s.one("SELECT past FROM head") }

func (s *stateShelf) Sets() (map[string][]byte, error) {
	sets := map[string][]byte{}
	return sets, s.each("SELECT version, whole FROM sets", func(rows *sql.Rows) error {
		var version string
		var data []byte
		err := rows.Scan(&version, &data)
		sets[version] = data
		return err
	})
}

func (s *stateShelf) Acts() (acts []engine.KeptAct, err error) {
	err = s.each("SELECT act, subject, sequence FROM acts", func(rows *sql.Rows) error {
		var a engine.KeptAct
		err := rows.Scan(&a.Act, &a.Subject, &a.Sequence)
		acts = append(acts, a)
		return err
	})
	return acts, err
}

func (s wholeShelf) Rows() (all []engine.ShelfRow, err error) {
	err = s.each("SELECT items.id, items.row, bodies.whole FROM items LEFT JOIN bodies ON bodies.id = items.id ORDER BY place", func(rows *sql.Rows) error {
		var row engine.ShelfRow
		var small []byte
		if err := rows.Scan(&row.ID, &small, &row.Data); err != nil {
			return err
		}
		if !whole.Sound(small) {
			return whole.ErrDamaged
		}
		all = append(all, row)
		return nil
	})
	return all, err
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
	f.saidAt.Store(&kept.Told)
	p := &f.pending
	p.read, p.last, p.sides = true, kept.Last, kept.Sides
	return p.follow(nil)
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
	if removed, err := removesState(path, r.found); !removed {
		return err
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
	said, err := f.toldNow()
	if err != nil {
		return nil, err
	}
	p := &f.pending
	p.mu.Lock()
	defer p.mu.Unlock()
	return whole.Write(keptAside{p.last, p.sides, said})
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
	put("INSERT INTO head VALUES (?, ?, ?, ?, ?, ?)", r.by.Form, int64(kept.Sequence), kept.Hash, kept.Rest, kept.Past, aside)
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
	f.gathering.end()
	if f.reads != nil {
		f.keepState()
		if s := f.reads.shelf; s != nil {
			s.close()
		}
	}
	return f.store.Close()
}
