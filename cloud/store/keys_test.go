package store_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func column(t *testing.T, conn *pgx.Conn, query string, args ...any) []string {
	t.Helper()
	rows, err := conn.Query(t.Context(), query, args...)
	must(t, err)
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	return all
}

func (s stage) key(t *testing.T, account int64, name, factory string) string {
	t.Helper()
	return s.keyOf(t, account, name, factory, false)
}

func (s stage) keyOf(t *testing.T, account int64, name, factory string, work bool) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	word := store.Secret()[:8]
	must(t, s.server.AskKey(t.Context(), account, cloud.NewKey{Name: name, Public: public, Factory: factory, Machine: "nuc", Work: work}, word))
	_, _, err = s.server.DecideKey(t.Context(), word, account, true)
	must(t, err)
	return cloud.Fingerprint(public)
}

func (s stage) use(t *testing.T, key, value, replaces string) (cloud.Credential, error) {
	t.Helper()
	return s.server.SignInWithKey(t.Context(), cloud.Statement{Key: key, Host: "remote", Value: value}, replaces, func([]byte) bool { return true })
}

func (s stage) withKey(t *testing.T, key, replaces string) string {
	t.Helper()
	value, err := s.server.Challenge(t.Context())
	must(t, err)
	c, err := s.use(t, key, value, replaces)
	must(t, err)
	return c.Token
}

func TestAC4EachSignInIsRecordedWithItsKeyAndItsPersonAndStaysOnRecord(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	first, second := s.key(t, ann, "first", ""), s.key(t, ann, "second", "trial")
	var made []cloud.Credential
	for _, key := range []string{first, second, second} {
		value, err := s.server.Challenge(t.Context())
		must(t, err)
		c, err := s.use(t, key, value, "")
		must(t, err)
		made = append(made, c)
	}
	if who, err := s.hub.Who(t.Context(), made[1].Token); err != nil || who.Only != "trial" || made[1].Key != "second" || made[1].Principal != "ann" {
		t.Errorf("AC4: %+v %v %q %q", who, err, made[1].Key, made[1].Principal)
	}
	must(t, s.server.Revoke(t.Context(), made[2].Token))
	must(t, s.server.RevokeKey(t.Context(), ann, "second"))
	got := column(t, connect(t, s.Owner), `SELECT k.name || ' ' || a.principal || ' ' || s.machine FROM cloud.key_sign_ins s
		JOIN cloud.keys k ON k.id = s.key JOIN cloud.accounts a ON a.id = s.account ORDER BY s.at`)
	if want := []string{"first ann remote", "second ann remote", "second ann remote"}; !slices.Equal(got, want) {
		t.Errorf("AC4: the record is %q", got)
	}
	if _, err := s.hub.Who(t.Context(), made[1].Token); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC5: a sign-in of a revoked key: %v", err)
	}
	if _, err := s.hub.Who(t.Context(), made[0].Token); err != nil {
		t.Errorf("AC5: a sign-in of the other key: %v", err)
	}
}

func TestAC3AValueIsGoodForOneMinuteAndForOneSignIn(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	key := s.key(t, ann, "first", "")
	value, err := s.server.Challenge(t.Context())
	must(t, err)
	if n := count(t, connect(t, s.Owner), "SELECT count(*) FROM cloud.challenges WHERE expires > now() + interval '61 seconds'"); n != 0 {
		t.Error("AC3: a value is good for more than a minute")
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.challenges SET expires = now()")
	if _, err := s.use(t, key, value, ""); !errors.Is(err, store.ErrSpent) {
		t.Errorf("AC3: an old value: %v", err)
	}
	value, err = s.server.Challenge(t.Context())
	must(t, err)
	results := make(chan error)
	for range 4 {
		go func() {
			_, err := s.use(t, key, value, "")
			results <- err
		}()
	}
	good := 0
	for range 4 {
		if err := <-results; err == nil {
			good++
		} else if !errors.Is(err, store.ErrSpent) {
			t.Error(err)
		}
	}
	if good != 1 {
		t.Errorf("AC3: one value signed in %d times", good)
	}
}

func TestAC1AKeyThatNobodyConfirmsIsGoneAfterAWhile(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	public := make([]byte, ed25519.PublicKeySize)
	must(t, s.server.AskKey(t.Context(), ann, cloud.NewKey{Name: "late", Public: public, Machine: "nuc"}, "WORD"))
	if _, err := s.server.KeyMade(t.Context(), ann, cloud.Fingerprint(public)); !errors.Is(err, store.ErrWaiting) {
		t.Errorf("AC1: before it is confirmed: %v", err)
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.keys SET expires = now()")
	if _, _, err := s.server.DecideKey(t.Context(), "WORD", ann, true); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC1: a key was confirmed too late: %v", err)
	}
	if _, err := s.server.KeyMade(t.Context(), ann, cloud.Fingerprint(public)); !errors.Is(err, store.ErrGone) {
		t.Errorf("AC1: after its time: %v", err)
	}
}

func TestAC3MachinesWithOneKeyForWorkAreHostsOfTheirOwn(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	first := cloudtest.Ledger(1, "{}")[0]
	_, err := s.hub.Join(t.Context(), s.host(t, ann), "trial", first, "")
	must(t, err)
	key := s.keyOf(t, ann, "remotes", "trial", true)
	tokens := []string{s.withKey(t, key, ""), s.withKey(t, key, "")}
	var who []store.Machine
	for _, token := range tokens {
		m, err := s.hub.Who(t.Context(), token)
		must(t, err)
		_, err = s.hub.Join(t.Context(), m, "trial", first, "")
		must(t, err)
		who = append(who, m)
	}
	hosts, err := s.server.Hosts(t.Context(), ann, "trial")
	must(t, err)
	if len(hosts) != 3 || hosts[1].ID == hosts[2].ID || hosts[1].Machine != "remote" || hosts[2].Machine != "remote" || hosts[1].Signed != cloud.ByDevice || hosts[2].Signed != cloud.ByDevice {
		t.Fatalf("AC3: the hosts are %+v", hosts)
	}
	must(t, s.server.Revoke(t.Context(), tokens[0]))
	if _, err := s.hub.Who(t.Context(), tokens[0]); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC3: the sign-in that was ended: %v", err)
	}
	if n := s.beat(t, who[1], false); len(n.Hosts) != 2 || !n.Hosts[1].This {
		t.Errorf("AC3: the other machine: %+v", n.Hosts)
	}
	must(t, s.server.RevokeKey(t.Context(), ann, "remotes"))
	if _, err := s.hub.Who(t.Context(), tokens[1]); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("AC4: a sign-in of a revoked key: %v", err)
	}
}

func TestAC5AKeyOfTheSchemaBeforeGoesOnAsItWas(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	pool, err := store.Schema[:6].SetUp(t.Context(), d.Setup(cloudtest.Ann), nil, silent)
	must(t, err)
	pool.Close()
	public, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	mark, token := cloud.Fingerprint(public), sha256.Sum256([]byte("the token of before"))
	conn := connect(t, d.Owner)
	var ann int64
	must(t, conn.QueryRow(t.Context(), "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', $1, $2, $3) RETURNING id",
		cloudtest.Ann.Subject, cloudtest.Ann.Email, cloudtest.Ann.Principal).Scan(&ann))
	_, err = conn.Exec(t.Context(), `WITH k AS (INSERT INTO cloud.keys (account, name, fingerprint, public, factory, machine, expires, made) VALUES ($1, 'old', $2, $3, 'trial', 'nuc', now(), now()) RETURNING id)
		INSERT INTO cloud.credentials (hash, account, machine, signed, key, factory) SELECT $4, $1, 'nuc', 'key', id, 'trial' FROM k`, ann, mark, []byte(public), token[:])
	must(t, err)

	server := d.Open(t, cloudtest.Ann, silent)
	t.Cleanup(server.Close)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	s := stage{d, server, hub}
	events := cloudtest.Ledger(2, "{}")
	for name, token := range map[string]string{"its sign-in": "the token of before", "a new sign-in": s.withKey(t, mark, "")} {
		who, err := hub.Who(t.Context(), token)
		if err != nil || who.Only != "trial" || who.Works {
			t.Fatalf("AC5: %s: %+v %v", name, who, err)
		}
		_, err = hub.Join(t.Context(), who, "trial", events[0], "")
		must(t, err)
		if _, err := hub.Add(t.Context(), who, "trial", 0, events[1:]); err != nil {
			t.Errorf("AC5: %s records no act of a person: %v", name, err)
		}
		s.beat(t, who, true)
	}
	hosts, err := server.Hosts(t.Context(), ann, "trial")
	if err != nil || len(hosts) != 2 || hosts[0].Signed != cloud.ByKey || hosts[1].Signed != cloud.ByKey {
		t.Errorf("AC5: the hosts are %+v %v", hosts, err)
	}
	if keys, err := server.Keys(t.Context(), ann); err != nil || len(keys) != 1 || keys[0].Name != "old" || keys[0].Factory != "trial" || keys[0].Work || keys[0].Used.IsZero() {
		t.Errorf("AC5: the keys are %+v %v", keys, err)
	}
}
