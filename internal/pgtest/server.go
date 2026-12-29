package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	prefix     = "satelle_test_"
	connecting = 10 * time.Second
	removing   = 30 * time.Second
	looking    = 100 * time.Millisecond

	connectionsOfATest = 16
	placeLock          = 0x5a7e11e
)

var (
	names    = regexp.MustCompile(`^` + prefix + `([0-9a-f]{16})_[0-9a-f]{8}(_[a-z0-9_]+)?$`)
	errInUse = errors.New("the database that " + Env + " names holds the tables of a Satelle server: nothing was written to it, " +
		"and the tests need a Postgres server that is not in use")
)

type Server struct {
	Address string

	run  string
	mu   sync.Mutex
	conn *pgx.Conn

	places int
	held   map[string]*place
}

type place struct{ number, uses int }

func Open(ctx context.Context, address string) (*Server, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, fmt.Errorf("%s is not a postgres:// URL", Env)
	}
	config, err := pgx.ParseConfig(address)
	if err != nil {
		return nil, fmt.Errorf("%s is a URL that Postgres cannot use", Env)
	}
	run, err := random(8)
	if err != nil {
		return nil, err
	}
	limited, cancel := context.WithTimeout(ctx, connecting)
	defer cancel()
	conn, err := pgx.ConnectConfig(limited, config)
	if err != nil {
		return nil, fmt.Errorf("the Postgres server that %s names cannot be reached: %w", Env, err)
	}
	s := &Server{Address: address, run: run, conn: conn, held: map[string]*place{}}
	if err := s.begin(ctx); err != nil {
		conn.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return s, nil
}

func random(bytes int) (string, error) {
	b := make([]byte, bytes)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

func (s *Server) begin(ctx context.Context) error {
	var used bool
	if err := s.conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'cloud' AND c.relkind IN ('r', 'p'))`).Scan(&used); err != nil {
		return fmt.Errorf("looking for the tables of a Satelle server: %w", err)
	}
	if used {
		return errInUse
	}
	var connections int
	if err := s.conn.QueryRow(ctx, `SELECT current_setting('max_connections')::int - current_setting('superuser_reserved_connections')::int`).Scan(&connections); err != nil {
		return fmt.Errorf("looking for the connections that the server allows: %w", err)
	}
	s.places = max(1, connections/connectionsOfATest)
	key, err := strconv.ParseUint(s.run, 16, 64)
	if err != nil {
		return err
	}
	if err := s.Make(ctx, "SET idle_session_timeout = 0", fmt.Sprintf("SELECT pg_advisory_lock(%d)", int64(key))); err != nil {
		return err
	}
	return s.clear(ctx, func(_, run string, live []string) bool { return !slices.Contains(live, run) })
}

func (s *Server) Name() (string, error) {
	own, err := random(4)
	return prefix + s.run + "_" + own, err
}

func (s *Server) Place(t testing.TB) {
	t.Helper()
	test, _, _ := strings.Cut(t.Name(), "/")
	for waits := false; ; time.Sleep(looking) {
		got, err := s.take(context.Background(), test)
		if err != nil {
			t.Fatalf("taking a place on the Postgres server: %v", err)
		}
		if got {
			break
		}
		if !waits {
			waits = true
			t.Log("waits for room on the Postgres server")
		}
	}
	t.Cleanup(func() {
		if err := s.giveBack(context.Background(), test); err != nil {
			t.Errorf("giving a place on the Postgres server back: %v", err)
		}
	})
}

func (s *Server) take(ctx context.Context, test string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.held[test]; p != nil {
		p.uses++
		return true, nil
	}
	own := []int{}
	for _, p := range s.held {
		own = append(own, p.number)
	}
	var number int
	err := s.conn.QueryRow(ctx, `SELECT n FROM generate_series(1, $1::int) n
		WHERE CASE WHEN n = ANY($2::int[]) THEN false ELSE pg_try_advisory_lock($3::int, n) END LIMIT 1`, s.places, own, placeLock).Scan(&number)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.held[test] = &place{number: number, uses: 1}
	return true, nil
}

func (s *Server) giveBack(ctx context.Context, test string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.held[test]
	if p.uses--; p.uses > 0 {
		return nil
	}
	delete(s.held, test)
	_, err := s.conn.Exec(ctx, "SELECT pg_advisory_unlock($1::int, $2::int)", placeLock, p.number)
	return err
}

func (s *Server) Make(ctx context.Context, statements ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, statement := range statements {
		if _, err := s.conn.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	return nil
}

func (s *Server) Remove(ctx context.Context, name string) error {
	return s.clear(ctx, func(made, _ string, _ []string) bool { return made == name || strings.HasPrefix(made, name+"_") })
}

func (s *Server) Close(ctx context.Context) error {
	err := s.clear(ctx, func(_, run string, live []string) bool { return run == s.run || !slices.Contains(live, run) })
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(err, s.conn.Close(ctx))
}

func (s *Server) clear(ctx context.Context, wanted func(name, run string, live []string) bool) error {
	for end := time.Now().Add(removing); ; time.Sleep(100 * time.Millisecond) {
		err := s.drop(ctx, wanted)
		if err == nil {
			return nil
		}
		if s.lost() || time.Now().After(end) {
			return fmt.Errorf("what tests made on the Postgres server could not be removed: %w", err)
		}
	}
}

func (s *Server) lost() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.IsClosed()
}

func (s *Server) drop(ctx context.Context, wanted func(name, run string, live []string) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	databases, err := s.made(ctx, "SELECT datname FROM pg_database ORDER BY 1", false, wanted)
	if err != nil {
		return err
	}
	for _, name := range databases {
		if _, err := s.conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			return err
		}
	}
	roles, err := s.made(ctx, "SELECT rolname FROM pg_roles ORDER BY 1", true, wanted)
	if err != nil || len(roles) == 0 {
		return err
	}
	_, err = s.conn.Exec(ctx, "DROP ROLE IF EXISTS "+strings.Join(roles, ", "))
	return err
}

func (s *Server) made(ctx context.Context, query string, roles bool, wanted func(name, run string, live []string) bool) ([]string, error) {
	all, err := s.column(ctx, query)
	if err != nil {
		return nil, err
	}
	live, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(name string) bool {
		run := runOf(name, roles)
		return run == "" || !wanted(name, run, live)
	}), nil
}

func runOf(name string, role bool) string {
	parts := names.FindStringSubmatch(name)
	if parts == nil || role != (parts[2] != "") {
		return ""
	}
	return parts[1]
}

func (s *Server) live(ctx context.Context) ([]string, error) {
	return s.column(ctx, `SELECT lpad(to_hex(classid::bigint), 8, '0') || lpad(to_hex(objid::bigint), 8, '0')
		FROM pg_locks WHERE locktype = 'advisory' AND objsubid = 1 AND granted`)
}

func (s *Server) column(ctx context.Context, query string) ([]string, error) {
	rows, err := s.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
