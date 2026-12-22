package store_test

import (
	"crypto/ed25519"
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
	public, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	word := store.Secret()[:8]
	must(t, s.server.AskKey(t.Context(), account, cloud.NewKey{Name: name, Public: public, Factory: factory, Machine: "nuc"}, word))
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
