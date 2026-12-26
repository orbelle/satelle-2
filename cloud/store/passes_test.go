package store_test

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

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

func (s stage) pass(t *testing.T, token, factory, remote string) string {
	t.Helper()
	pass, err := s.server.GivePass(t.Context(), token, factory, remote, time.Hour)
	must(t, err)
	return pass
}

func (s stage) withPass(t *testing.T, token, factory, remote string) string {
	t.Helper()
	c, err := s.server.SignInWithPass(t.Context(), s.pass(t, token, factory, remote), remote, "box", "")
	must(t, err)
	return c.Token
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

func TestOnlyThePrimeOfAFactoryIsGivenAPassForIt(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	prime, _ := s.serves(t, ann, "trial")
	standby, _ := s.serves(t, ann, "trial")
	other, _ := s.serves(t, ann, "other")
	signedIn := s.withPass(t, prime, "trial", "rem_1")
	refused := func(what, token, factory string) {
		t.Helper()
		if pass, err := s.server.GivePass(t.Context(), token, factory, "rem_1", time.Hour); !errors.Is(err, store.ErrNotPrime) || pass != "" {
			t.Errorf("%s is given a pass: %v", what, err)
		}
		if err := s.server.EndRemote(t.Context(), token, factory, "rem_1"); !errors.Is(err, store.ErrNotPrime) {
			t.Errorf("%s ends a remote: %v", what, err)
		}
	}
	refused("a machine that stands by", standby, "trial")
	refused("the prime of another factory", other, "trial")
	refused("the prime of this factory, at another", prime, "other")
	refused("the prime, of a factory that does not exist", prime, "nothing")
	refused("a machine that is not signed in", store.Secret(), "trial")
	refused("a remote that is not prime", signedIn, "trial")
	s.lapse(t)
	refused("a prime whose time is over", prime, "trial")
	if !s.known(t, signedIn) {
		t.Error("one of them ended the remote")
	}
}

func TestAPassSignsInOneMachineOnceOnlyAsItsRemoteAndForTenMinutes(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	prime, _ := s.serves(t, ann, "trial")
	signs := func(pass, remote string) error {
		_, err := s.server.SignInWithPass(t.Context(), pass, remote, "box", "")
		return err
	}
	refused := func(what, pass, remote string) {
		t.Helper()
		if err := signs(pass, remote); !errors.Is(err, store.ErrPass) {
			t.Errorf("a pass %s: %v", what, err)
		}
	}
	pass := s.pass(t, prime, "trial", "rem_1")
	refused("for another remote", pass, "rem_2")
	refused("that nobody gave", store.Secret(), "rem_1")
	results := make(chan error)
	for range 4 {
		go func() { results <- signs(pass, "rem_1") }()
	}
	good := 0
	for range 4 {
		if err := <-results; err == nil {
			good++
		} else if !errors.Is(err, store.ErrPass) {
			t.Error(err)
		}
	}
	if good != 1 {
		t.Errorf("one pass signed in %d machines", good)
	}
	refused("that was used", pass, "rem_1")

	old := s.pass(t, prime, "trial", "rem_2")
	if n := count(t, connect(t, s.Owner), "SELECT count(*) FROM cloud.passes WHERE expires <> made + interval '10 minutes'"); n != 0 {
		t.Errorf("%d passes are good for another time than ten minutes", n)
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.passes SET expires = clock_timestamp()")
	refused("that is too old", old, "rem_2")

	left := s.pass(t, prime, "trial", "rem_3")
	must(t, s.server.Revoke(t.Context(), prime))
	refused("of a machine that has signed out", left, "rem_3")
}

func TestThePrimeIsToldWhichRemoteHadItsPassRefused(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	prime, _ := s.serves(t, ann, "trial")
	standby, _ := s.serves(t, ann, "trial")
	signs := func(pass, remote string) error {
		_, err := s.server.SignInWithPass(t.Context(), pass, remote, "box", "")
		return err
	}
	passes := map[string]string{}
	for _, remote := range []string{"rem_old", "rem_used", "rem_moved", "rem_damaged", "rem_good", "rem_waits"} {
		passes[remote] = s.pass(t, prime, "trial", remote)
	}
	must(t, signs(passes["rem_used"], "rem_used"))
	must(t, signs(passes["rem_good"], "rem_good"))
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.passes SET expires = clock_timestamp() WHERE remote = 'rem_old'")
	for _, c := range [][2]string{{passes["rem_old"], "rem_old"}, {passes["rem_used"], "rem_used"}, {passes["rem_moved"], "rem_nobody"}, {store.Secret(), "rem_damaged"}, {store.Secret(), "rem_good"}} {
		if err := signs(c[0], c[1]); !errors.Is(err, store.ErrPass) {
			t.Fatalf("a pass of %s: %v", c[1], err)
		}
	}
	for remote, want := range map[string]bool{"rem_old": true, "rem_used": true, "rem_moved": true, "rem_damaged": true, "rem_good": false, "rem_waits": false, "rem_nobody": false} {
		if refused, err := s.server.PassRefused(t.Context(), prime, "trial", remote); err != nil || refused != want {
			t.Errorf("the pass of %s was refused: %t %v", remote, refused, err)
		}
	}
	if refused, err := s.server.PassRefused(t.Context(), standby, "trial", "rem_old"); !errors.Is(err, store.ErrNotPrime) || refused {
		t.Errorf("a machine that is not prime is told %t %v", refused, err)
	}
}

func TestTheSignInOfAPassEndsWithTheLifeOfItsRemote(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	prime, who := s.serves(t, ann, "trial")
	ends, stays := s.withPass(t, prime, "trial", "rem_1"), s.withPass(t, prime, "trial", "rem_2")
	if n := count(t, connect(t, s.Owner), "SELECT count(*) FROM cloud.credentials c JOIN cloud.passes p ON p.id = c.pass WHERE c.expires = p.made + interval '1 hour'"); n != 2 {
		t.Errorf("%d of 2 sign-ins end with the life of one hour that their passes were given for", n)
	}
	_, err := s.hub.Beat(t.Context(), who, "trial", cloud.Beat{Leaves: true})
	must(t, err)
	if !s.known(t, ends) {
		t.Error("the sign-in ends before the life is over")
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials c SET expires = clock_timestamp() FROM cloud.passes p WHERE p.id = c.pass AND p.remote = 'rem_1'")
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

func TestEndingTheSignInOfOneRemoteLeavesTheOthers(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	prime, _ := s.serves(t, ann, "trial")
	other, _ := s.serves(t, ann, "other")
	ended := s.withPass(t, prime, "trial", "rem_1")
	unused := s.pass(t, prime, "trial", "rem_1")
	who, err := s.hub.Who(t.Context(), ended)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	stay := map[string]string{
		"another remote": s.withPass(t, prime, "trial", "rem_2"),
		"a remote with the same ID in another factory":     s.withPass(t, other, "other", "rem_1"),
		"a machine with a key for work":                    s.withKey(t, s.keyOf(t, ann, "remotes", "trial", true), ""),
		"the machine of a person, which is the prime here": prime,
	}
	for range 2 {
		must(t, s.server.EndRemote(t.Context(), prime, "trial", "rem_1"))
	}
	if s.known(t, ended) {
		t.Error("the sign-in that was ended is still good")
	}
	if _, err := s.server.SignInWithPass(t.Context(), unused, "rem_1", "box", ""); !errors.Is(err, store.ErrPass) {
		t.Errorf("a pass of the remote that was ended: %v", err)
	}
	for what, token := range stay {
		if !s.known(t, token) {
			t.Errorf("the sign-in of %s has ended too", what)
		}
	}
	hosts, err := s.server.Hosts(t.Context(), ann, "trial")
	must(t, err)
	if !slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.ID == who.Host }) {
		t.Errorf("the machine is forgotten with its sign-in, and its work with it: %+v", hosts)
	}
}

func TestAPassStaysOnRecordWithWhoAskedForWhichRemoteAndOnlyAsADigest(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	prime, who := s.serves(t, ann, "trial")
	pass := s.pass(t, prime, "trial", "rem_1")
	_, err := s.server.SignInWithPass(t.Context(), pass, "rem_1", "box", "")
	must(t, err)
	must(t, s.server.EndRemote(t.Context(), prime, "trial", "rem_1"))
	must(t, s.server.Revoke(t.Context(), prime))
	conn := connect(t, s.Owner)
	var factory, remote, machine string
	var host int64
	var now bool
	must(t, conn.QueryRow(t.Context(), `SELECT f.name, p.remote, p.host, p.machine, p.made BETWEEN now() - interval '10 minutes' AND now() FROM cloud.passes p JOIN cloud.factories f ON f.id = p.factory
		WHERE p.used IS NOT NULL AND p.ended IS NOT NULL`).Scan(&factory, &remote, &host, &machine, &now))
	if factory != "trial" || remote != "rem_1" || host != who.Host || machine != "nuc" || !now {
		t.Errorf("the record is %s %s %d %s, and of now: %t", factory, remote, host, machine, now)
	}
	for _, table := range column(t, conn, "SELECT table_name::text FROM information_schema.tables WHERE table_schema = 'cloud'") {
		held := strings.Join(column(t, conn, fmt.Sprintf("SELECT row_to_json(t)::text FROM cloud.%s t", table)), "\n")
		if strings.Contains(held, pass) || strings.Contains(held, hex.EncodeToString([]byte(pass))) {
			t.Errorf("cloud.%s holds the pass", table)
		}
	}
}
