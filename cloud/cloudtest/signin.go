package cloudtest

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/url"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func AccountOf(t testing.TB, held *store.Server, who Person) store.Account {
	t.Helper()
	session, err := held.SignIn(t.Context(), who.Subject, who.Email)
	must(t, err)
	account, err := held.Session(t.Context(), session, "")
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

type Check struct {
	Public  string
	Private ed25519.PrivateKey
}

func NewCheck(t testing.TB) Check {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	must(t, err)
	der, err := x509.MarshalPKIXPublicKey(public)
	must(t, err)
	return Check{Public: base64.StdEncoding.EncodeToString(der), Private: private}
}

func (c Check) public() ed25519.PublicKey { return c.Private.Public().(ed25519.PublicKey) }

func (c Check) Fingerprint() string { return cloud.Fingerprint(c.public()) }

func (c Check) Secret() string { return base64.StdEncoding.EncodeToString(c.Private.Seed()) }

func (c Check) PEM(t testing.TB) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(c.Private)
	must(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func Value(t testing.TB, server string) string {
	t.Helper()
	answer, err := http.Post(server+cloud.ChallengePath, "application/json", nil)
	must(t, err)
	defer answer.Body.Close()
	var given cloud.Challenge
	must(t, json.NewDecoder(answer.Body).Decode(&given))
	return given.Value
}

func (c Check) Proof(t testing.TB, server, value string) url.Values {
	t.Helper()
	text, err := json.Marshal(map[string]string{"server": server, "key": c.Fingerprint(), "value": value})
	must(t, err)
	return url.Values{"statement": {string(text)}, "signature": {base64.StdEncoding.EncodeToString(ed25519.Sign(c.Private, cloud.CheckMessage(string(text))))}}
}

func Prove(b *browsertest.Browser, server string, proof url.Values) *browsertest.Page {
	return b.Post(b.Open(server+"/"), "/auth/check", proof)
}

func (c Check) SignIn(t testing.TB, b *browsertest.Browser, server string) *browsertest.Page {
	t.Helper()
	return Prove(b, server, c.Proof(t, server, Value(t, server)))
}
