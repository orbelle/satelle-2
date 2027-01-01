package store_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type midBeat struct {
	readRows
	batches atomic.Int64
	written chan uint32
	goesOn  chan struct{}
	told    cloud.Naming
	ended   chan error
}

func (m *midBeat) TraceBatchStart(ctx context.Context, conn *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	if m.batches.Add(1) == 2 {
		m.written <- conn.PgConn().PID()
		select {
		case <-m.goesOn:
		case <-ctx.Done():
		}
	}
	return ctx
}

func (s stage) stopsInBeat(t *testing.T, who store.Machine, factory string) (m *midBeat, pid uint32) {
	t.Helper()
	m = &midBeat{written: make(chan uint32, 1), goesOn: make(chan struct{}), ended: make(chan error, 1)}
	hub, err := store.OpenHub(t.Context(), s.Hub, m)
	must(t, err)
	t.Cleanup(hub.Close)
	go func() {
		n, err := hub.Beat(t.Context(), who, factory, cloud.Beat{})
		m.told = n
		m.ended <- err
	}()
	select {
	case pid = <-m.written:
	case err := <-m.ended:
		t.Fatalf("the beat ended before it could be stopped: %v", err)
	}
	return m, pid
}

func (m *midBeat) becomesPrime(t *testing.T) {
	t.Helper()
	close(m.goesOn)
	if err := <-m.ended; err != nil || !m.told.Prime {
		t.Errorf("the beat that met the end of a sign-in: %+v %v", m.told, err)
	}
}

func (s stage) waitsFor(t *testing.T, pid uint32) {
	t.Helper()
	conn := connect(t, s.Owner)
	testutil.Until(t, 5*time.Millisecond, "the end of the sign-in waits for the beat", func() bool {
		var waits bool
		must(t, conn.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND $1 = ANY(pg_blocking_pids(pid)))", int32(pid)).Scan(&waits))
		return waits
	}, nil)
}

func begins(end func() error) <-chan error {
	ended := make(chan error, 1)
	go func() { ended <- end() }()
	return ended
}

func (s stage) endsInBeat(t *testing.T, who store.Machine, end func() error, tokens ...string) {
	t.Helper()
	m, pid := s.stopsInBeat(t, who, "trial")
	ended := begins(end)
	s.waitsFor(t, pid)
	m.becomesPrime(t)
	if err := <-ended; err != nil {
		t.Errorf("the end of the sign-in: %v", err)
	}
	s.signedOut(t, tokens...)
}

func (s stage) signedOut(t *testing.T, tokens ...string) {
	t.Helper()
	for i, token := range tokens {
		if _, err := s.hub.Who(t.Context(), token); !errors.Is(err, cloud.ErrNotFound) {
			t.Errorf("sign-in %d goes on: %v", i, err)
		}
	}
}

func TestAKeyIsRevokedWhileOneOfItsMachinesTakesTheLeadFromTheOther(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	key := s.key(t, ann, "shared", "trial")
	tokens := []string{s.withKey(t, key, ""), s.withKey(t, key, "")}
	first, second := s.enters(t, tokens[0]), s.enters(t, tokens[1])
	if !s.beat(t, first, false).Prime {
		t.Fatal("the first machine is not prime")
	}
	s.lapse(t)
	s.endsInBeat(t, second, func() error { return s.server.RevokeKey(t.Context(), ann, "shared") }, tokens...)
	keys, err := s.server.Keys(t.Context(), ann)
	must(t, err)
	if slices.ContainsFunc(keys, func(k cloud.Key) bool { return k.Name == "shared" }) {
		t.Errorf("the key is still in use: %+v", keys)
	}
}

func TestASignInEndsWhileTheBeatOfItsMachineMakesItPrime(t *testing.T) {
	t.Parallel()
	t.Run("signed out", func(t *testing.T) {
		t.Parallel()
		s := open(t)
		ann, _ := s.ann(t)
		token := s.token(t, ann, "")
		s.endsInBeat(t, s.enters(t, token), func() error { return s.server.Revoke(t.Context(), token) }, token)
	})
	t.Run("its key was not used for too long", func(t *testing.T) {
		t.Parallel()
		d := manned(t).allows()
		key, err := d.unconfirmed(d.ann.ID, "remotes")
		must(t, err)
		token := d.withKey(t, key, "")
		who := d.enters(t, token)
		d.beat(t, d.prime, true)
		d.lapse(t)
		d.endsInBeat(t, who, func() error {
			conn, err := pgx.Connect(t.Context(), d.Owner)
			if err != nil {
				return err
			}
			defer conn.Close(context.Background())
			if _, err := conn.Exec(t.Context(), "UPDATE cloud.keys SET used = used - interval '30 days'"); err != nil {
				return err
			}
			_, err = d.server.Keys(t.Context(), d.ann.ID)
			return err
		}, token)
	})
	t.Run("another person signs in on the machine", func(t *testing.T) {
		t.Parallel()
		d := manned(t)
		bo, _ := d.joins("bo", "admin")
		token := d.token(t, d.ann.ID, "")
		who := d.enters(t, token)
		d.beat(t, d.prime, true)
		d.lapse(t)
		code := store.Secret()
		must(t, d.server.Ask(t.Context(), code, code[:8], "nut", cloud.ByPerson))
		_, err := d.server.Decide(t.Context(), code[:8], bo.ID, true)
		must(t, err)
		d.endsInBeat(t, who, func() error {
			_, _, err := d.server.Redeem(t.Context(), code, token)
			return err
		}, token)
	})
	t.Run("the server starts for another owner", func(t *testing.T) {
		t.Parallel()
		s := open(t)
		ann, _ := s.ann(t)
		token := s.token(t, ann, "")
		s.endsInBeat(t, s.enters(t, token), func() error {
			next, err := store.OpenServer(t.Context(), s.Setup(cloudtest.Person{Subject: "sub-di", Email: "di@example.com", Principal: "di"}), nil, silent)
			if err == nil {
				next.Close()
			}
			return err
		}, token)
	})
}

func TestASignInEndsWhenItsMachineJoinsAnotherFactoryMeanwhile(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	token := s.token(t, ann, "")
	who := s.enters(t, token)
	first, pid := s.stopsInBeat(t, who, "trial")
	ended := begins(func() error { return s.server.Revoke(t.Context(), token) })
	s.waitsFor(t, pid)
	joining, cancel := context.WithTimeout(t.Context(), testutil.Patience)
	defer cancel()
	_, err := s.hub.Join(joining, who, "other", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	second, pid := s.stopsInBeat(t, who, "other")
	first.becomesPrime(t)
	s.waitsFor(t, pid)
	second.becomesPrime(t)
	must(t, <-ended)
	s.signedOut(t, token)
}
