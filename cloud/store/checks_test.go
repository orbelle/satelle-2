package store_test

import (
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func TestACheckOpensNoFactoryWhenTwoHaveTheNameOfItsSetting(t *testing.T) {
	t.Parallel()
	d := cloudtest.Migrated(t)
	public, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	setup := d.Setup(cloudtest.Ann)
	setup.Checks, setup.CheckFactory = []ed25519.PublicKey{public}, "trial"
	server, err := store.OpenServer(t.Context(), setup, nil, silent)
	must(t, err)
	defer server.Close()
	signsIn := func() (string, error) {
		t.Helper()
		value, err := server.Challenge(t.Context())
		must(t, err)
		secret, _, err := server.SignInCheck(t.Context(), cloud.Statement{Key: cloud.Fingerprint(public), Value: value}, func([]byte) bool { return true })
		return secret, err
	}
	makes := func(maker string) {
		t.Helper()
		cloudtest.Exec(t, d.Owner, "WITH a AS (INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('x', '"+maker+"', '"+maker+"', '"+maker+"') RETURNING id) INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM a")
	}
	if _, err := signsIn(); !errors.Is(err, store.ErrNoFactory) {
		t.Errorf("with no factory of the name: %v", err)
	}
	makes("bo")
	secret, err := signsIn()
	must(t, err)
	if who, err := server.Checking(t.Context(), secret); err != nil || len(who.Access) != 1 || who.Access[0].Factory != "trial" {
		t.Errorf("with one factory of the name the check opens %+v: %v", who.Access, err)
	}
	makes("cy")
	if _, err := signsIn(); !errors.Is(err, store.ErrNoFactory) {
		t.Errorf("with two factories of the name: %v", err)
	}
}
