package store_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (s stage) serves(t *testing.T, account int64, factory string) (token string, who store.Machine) {
	t.Helper()
	token = s.token(t, account, "")
	who, err := s.hub.Who(t.Context(), token)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, factory, cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	_, err = s.hub.Beat(t.Context(), who, factory, cloud.Beat{})
	must(t, err)
	cloudtest.Exec(t, s.Owner, fmt.Sprintf("UPDATE cloud.primes SET until = clock_timestamp() + interval '1 hour' WHERE host = %d", who.Host))
	return token, who
}

func (s stage) known(t *testing.T, token string) bool {
	t.Helper()
	_, hub := s.hub.Who(t.Context(), token)
	_, server := s.server.Holder(t.Context(), token)
	for _, err := range []error{hub, server} {
		if err != nil && !errors.Is(err, cloud.ErrNotFound) {
			t.Fatal(err)
		}
	}
	if (hub == nil) != (server == nil) {
		t.Errorf("the hub says %v of a sign-in, and the server %v", hub, server)
	}
	return hub == nil
}

func TestTheSignInOfAPassEndsWithTheLifeOfItsRemote(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	_, who := s.serves(t, ann, "trial")
	key := s.keyOf(t, ann, "remotes", "trial", true)
	ends, stays := s.withKey(t, key, ""), s.withKey(t, key, "")
	first, err := s.hub.Who(t.Context(), ends)
	must(t, err)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET expires = clock_timestamp() + interval '1 hour' WHERE key IS NOT NULL")
	_, err = s.hub.Beat(t.Context(), who, "trial", cloud.Beat{Leaves: true})
	must(t, err)
	if !s.known(t, ends) {
		t.Error("the sign-in ends before the life is over")
	}
	cloudtest.Exec(t, s.Owner, fmt.Sprintf("UPDATE cloud.credentials SET expires = clock_timestamp() WHERE id = %d", first.Host))
	if s.known(t, ends) {
		t.Error("with no prime the sign-in goes on after the life of its remote")
	}
	if !s.known(t, stays) {
		t.Error("the sign-in of a remote whose life is not over has ended too")
	}
	if next := s.token(t, ann, ends); !s.known(t, next) {
		t.Error("a person who signs the same machine in gets a sign-in that has ended")
	}
}
