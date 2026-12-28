package cloudtest

import (
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func AccountOf(t testing.TB, held *store.Server, who Person) store.Account {
	t.Helper()
	session, err := held.SignIn(t.Context(), who.Subject, who.Email)
	must(t, err)
	account, err := held.Session(t.Context(), session)
	must(t, err)
	return account
}

func Token(t testing.TB, held *store.Server, account store.Account) string {
	t.Helper()
	code := store.Secret()
	must(t, held.Ask(t.Context(), code, code[:8], "nut", cloud.ByPerson))
	_, err := held.Decide(t.Context(), code[:8], account.ID, true)
	must(t, err)
	token, _, err := held.Redeem(t.Context(), code, "")
	must(t, err)
	return token
}
