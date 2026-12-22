package web_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

type maker struct {
	t       *testing.T
	server  string
	browser *browsertest.Browser
	at      client.SignIn
}

func (m maker) ask(name, factory, decision string, give func(string) error) (asked *browsertest.Page, made cloud.Key, err error) {
	m.t.Helper()
	made, err = m.at.NewKey(m.t.Context(), name, factory, func(format string, args ...any) {
		word := regexp.MustCompile(`\b[A-Z]{4}-[A-Z]{4}\b`).FindString(fmt.Sprintf(format, args...))
		asked, _ = cloudtest.Confirm(m.browser, m.server, word, decision)
	}, give)
	return asked, made, err
}

func (m maker) key(name, factory string) (ed25519.PrivateKey, cloud.Key) {
	m.t.Helper()
	var private ed25519.PrivateKey
	_, made, err := m.ask(name, factory, "approve", func(text string) error {
		seed, err := base64.StdEncoding.DecodeString(text)
		private = ed25519.NewKeyFromSeed(seed)
		return err
	})
	if err != nil {
		m.t.Fatal(err)
	}
	return private, made
}

func (m maker) statement(key ed25519.PrivateKey) cloud.Statement {
	m.t.Helper()
	var given cloud.Challenge
	if status := post(m.t, m.server+cloud.ChallengePath, nil, &given); status != http.StatusOK || given.Value == "" {
		m.t.Fatalf("a value was not given: %d", status)
	}
	return cloud.Statement{Server: m.server, Key: cloud.Fingerprint(key.Public().(ed25519.PublicKey)), Host: "remote", At: time.Now(), Value: given.Value}
}

func signed(key ed25519.PrivateKey, said cloud.Statement) cloud.Signed {
	text, _ := json.Marshal(said)
	s := cloud.Signed{Statement: string(text)}
	s.Signature = ed25519.Sign(key, s.Message())
	return s
}

func (m maker) send(s cloud.Signed) (int, string) {
	m.t.Helper()
	var answer json.RawMessage
	status := post(m.t, m.server+cloud.KeyTokenPath, s, &answer)
	return status, string(answer)
}

func (m maker) signIn(key ed25519.PrivateKey) client.SignIn {
	m.t.Helper()
	status, answer := m.send(signed(key, m.statement(key)))
	var c cloud.Credential
	if err := json.Unmarshal([]byte(answer), &c); err != nil || status != http.StatusOK {
		m.t.Fatalf("the key does not sign in: %d", status)
	}
	return client.SignIn{Server: m.server, Hub: c.Hub, Principal: c.Principal, Token: c.Token, Key: c.Key}
}

func newMaker(t *testing.T, s *cloudtest.Stage) maker {
	t.Helper()
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	return maker{t, server, b, signedIn(t, server, hub, b)}
}

func TestAC1AKeyCountsOnlyAfterItsPersonHasConfirmedWhatThePageShows(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	bobServer := s.StartServer(bob, m.at.Hub).URL
	bobs := s.SignIn(bobServer, bob)
	bobs.SetCookie(m.server, bobs.Cookie(bobServer, "satelle-session"))

	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(name string, public []byte, token string) (int, cloud.Device) {
		t.Helper()
		body, _ := json.Marshal(cloud.NewKey{Name: name, Public: public, Factory: "trial", Machine: "nuc <b>"})
		r, _ := http.NewRequest(http.MethodPost, m.server+cloud.KeysPath, strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var d cloud.Device
		json.NewDecoder(resp.Body).Decode(&d)
		return resp.StatusCode, d
	}
	for name, got := range map[string]int{
		"no sign-in": first(ask("ci", public, "")), "a wrong sign-in": first(ask("ci", public, "x")),
	} {
		if got != http.StatusUnauthorized {
			t.Errorf("AC1: with %s: %d", name, got)
		}
	}
	if first(ask("a\nb", public, m.at.Token)) != http.StatusBadRequest || first(ask("ci", public[:31], m.at.Token)) != http.StatusBadRequest {
		t.Error("AC1: a key with a name that cannot be shown, or half a key, was taken")
	}
	status, device := ask("ci", public, m.at.Token)
	if status != http.StatusOK {
		t.Fatalf("AC1: %d", status)
	}
	if page, _ := cloudtest.Confirm(bobs, m.server, device.Word, "approve"); page.Status != http.StatusNotFound {
		t.Errorf("AC1: bob confirms a key of ann: %d", page.Status)
	}
	page := m.browser.Submit(m.browser.Open(m.server+"/device"), "/device", url.Values{"user_code": {device.Word}})
	for _, want := range []string{"<h1>Make the key ci?</h1>", "<dd><code>" + strings.ReplaceAll(cloud.Fingerprint(public), "+", "&#43;") + "</code></dd>", "<dd>nuc &lt;b&gt;</dd>", "the factory trial only"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("AC1: the page lacks %s:\n%s", want, page.Body)
		}
	}
	if status, _ := m.send(signed(private, m.statement(private))); status != http.StatusForbidden {
		t.Errorf("AC1: a key that nobody has confirmed: %d", status)
	}
	m.browser.Submit(page, "/device", url.Values{"decision": {"approve"}})
	if got := m.signIn(private); got.Key != "ci" || got.Principal != "ann" {
		t.Errorf("AC4: the sign-in is %q for %q", got.Key, got.Principal)
	}
	if status := first(ask("ci", public, m.at.Token)); status != http.StatusConflict {
		t.Errorf("AC5: a second key of the same name: %d", status)
	}

	never := func(string) error { t.Error("AC1: the private half was given away"); return nil }
	if _, _, err := m.ask("denied", "", "deny", never); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("AC1: a key that was denied: %v", err)
	}
	if _, _, err := m.ask("lost", "", "approve", func(string) error { return errors.New("the store is shut") }); err == nil || !strings.Contains(err.Error(), "the store is shut") {
		t.Errorf("AC1: a store that fails: %v", err)
	}
	if keys, err := m.at.Keys(t.Context()); err != nil || len(keys) != 1 || keys[0].Name != "ci" {
		t.Errorf("AC1: the keys are %+v %v", keys, err)
	}
}

func first(status int, _ cloud.Device) int { return status }

func TestAC3EachRefusalOfASignInWithAKeySaysTheSame(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	key, _ := m.key("ci", "")
	revoked, _ := m.key("old", "")
	if err := m.at.RevokeKey(t.Context(), "old"); err != nil {
		t.Fatal(err)
	}
	_, stranger, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	status, unknown := m.send(signed(stranger, m.statement(stranger)))
	if status != http.StatusForbidden || !strings.Contains(unknown, "refused") {
		t.Fatalf("AC3: a key that does not exist: %d %s", status, unknown)
	}
	changed := func(change func(*cloud.Statement)) cloud.Signed {
		said := m.statement(key)
		change(&said)
		return signed(key, said)
	}
	twice := signed(key, m.statement(key))
	if status, _ := m.send(twice); status != http.StatusOK {
		t.Fatalf("AC2: the key does not sign in: %d", status)
	}
	altered := signed(key, m.statement(key))
	altered.Statement = strings.Replace(altered.Statement, `"remote"`, `"another"`, 1)
	forged := m.statement(key)
	bare := signed(key, m.statement(key))
	bare.Signature = ed25519.Sign(key, []byte(bare.Statement))
	for name, wrong := range map[string]cloud.Signed{
		"used twice":                     twice,
		"older than a minute":            changed(func(s *cloud.Statement) { s.At = s.At.Add(-61 * time.Second) }),
		"of a time to come":              changed(func(s *cloud.Statement) { s.At = s.At.Add(2 * time.Minute) }),
		"with no time":                   changed(func(s *cloud.Statement) { s.At = time.Time{} }),
		"for another server":             changed(func(s *cloud.Statement) { s.Server = "https://another.example" }),
		"with a value that nobody gave":  changed(func(s *cloud.Statement) { s.Value = "made up" }),
		"with no host":                   changed(func(s *cloud.Statement) { s.Host = "" }),
		"altered after it was signed":    altered,
		"signed by another key":          signed(stranger, forged),
		"signed for no purpose":          bare,
		"signed by a key that is gone":   signed(revoked, m.statement(revoked)),
		"with nothing that can be read":  {Statement: "x"},
		"with no signature":              {Statement: signed(key, m.statement(key)).Statement},
		"of an unknown key, for another": signed(stranger, func() cloud.Statement { s := m.statement(stranger); s.Server = "https://another.example"; return s }()),
	} {
		if status, answer := m.send(wrong); status != http.StatusForbidden || answer != unknown {
			t.Errorf("AC3: what is %s is answered %d, and not as an unknown key is", name, status)
		}
	}
	if said := s.Log.String(); !strings.Contains(said, "it was signed for another server") || !strings.Contains(said, "it was signed more than a minute from now") {
		t.Errorf("AC3: the log does not tell the owner why:\n%s", said)
	}
	other := s.StartServer(cloudtest.Ann, m.at.Hub).URL
	if status := post(t, other+cloud.KeyTokenPath, signed(key, m.statement(key)), &struct{}{}); status != http.StatusForbidden {
		t.Errorf("AC3: another server took what was signed for this one: %d", status)
	}
}

func TestAC4AKeyOfAFactoryReachesNothingElse(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	events := cloudtest.Ledger(2, "{}")
	if _, err := m.at.Join(t.Context(), "other", events[0]); err != nil {
		t.Fatal(err)
	}
	only, made := m.key("one", "trial")
	whole, _ := m.key("all", "")
	if made.Factory != "trial" {
		t.Errorf("AC4: the key is for %q", made.Factory)
	}
	at := m.signIn(only)
	if _, err := at.Join(t.Context(), "trial", events[0]); err != nil {
		t.Errorf("AC4: the key does not reach its factory: %v", err)
	}
	if head, err := at.Send(t.Context(), "trial", 0, events[1:]); err != nil || head.Sequence != 2 {
		t.Errorf("AC4: %+v %v", head, err)
	}
	for _, name := range []string{"other", "nothing", ""} {
		_, join := at.Join(t.Context(), name+"x", events[0])
		_, read := at.Head(t.Context(), name)
		_, write := at.Send(t.Context(), name, 0, events[1:])
		_, take := at.Events(t.Context(), name, 0)
		_, hosts := at.Hosts(t.Context(), name)
		_, beat := at.Beat(t.Context(), name, cloud.Beat{})
		_, back := at.HandBack(t.Context(), name)
		for act, err := range map[string]error{"join": join, "head": read, "send": write, "events": take, "hosts": hosts, "beat": beat, "hand back": back} {
			if client.Status(err) != http.StatusForbidden || !strings.Contains(err.Error(), "for the factory trial only") {
				t.Errorf("AC4: %s of factory %q: %v", act, name, err)
			}
		}
	}
	_, list := at.Keys(t.Context())
	_, more := at.NewKey(t.Context(), "more", "", func(string, ...any) {}, func(string) error { return nil })
	for act, err := range map[string]error{"key ls": list, "key new": more, "key revoke": at.RevokeKey(t.Context(), "all")} {
		if client.Status(err) != http.StatusForbidden {
			t.Errorf("AC4: %s with a key of a factory: %v", act, err)
		}
	}
	if _, err := m.signIn(whole).Head(t.Context(), "other"); err != nil {
		t.Errorf("AC4: a key of every factory: %v", err)
	}
}

func TestAC5APersonSeesTheirKeysAndRevokesOneInTheBrowser(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	if page := m.browser.Open(m.server + "/keys"); !strings.Contains(page.Body, "You have no key") || !strings.Contains(page.Body, `<a href="/keys">Keys</a>`) {
		t.Errorf("AC5: with no key:\n%s", page.Body)
	}
	old, first := m.key("old", "")
	was := m.signIn(old)
	next, second := m.key("next", "trial")
	if _, err := was.Head(t.Context(), "trial"); client.Status(err) != http.StatusNotFound {
		t.Errorf("AC5: the first key has a gap when the second is made: %v", err)
	}
	page := m.browser.Open(m.server + "/keys")
	row := func(k cloud.Key, reach, used string) string {
		return `<tr><td>` + k.Name + `</td><td data-label="Fingerprint"><code>` + strings.ReplaceAll(k.Fingerprint, "+", "&#43;") + `</code></td><td data-label="Good for">` + reach +
			`</td><td data-label="Made">` + k.Made.UTC().Format("2006-01-02 15:04:05 UTC") + `</td><td data-label="Last used">` + used
	}
	if !strings.Contains(page.Body, row(second, "trial", "never<")) || !strings.Contains(page.Body, row(first, "every factory", "20")) {
		t.Errorf("AC5: the keys are shown as\n%s", page.Body)
	}
	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	bobServer := s.StartServer(bob, m.at.Hub).URL
	bobs := s.SignIn(bobServer, bob)
	if page := bobs.Open(bobServer + "/keys"); strings.Contains(page.Body, "old") {
		t.Errorf("AC5: bob sees the keys of ann:\n%s", page.Body)
	}
	atBob := signedIn(t, bobServer, m.at.Hub, bobs)
	if err := atBob.RevokeKey(t.Context(), first.Fingerprint); client.Status(err) != http.StatusNotFound {
		t.Errorf("AC5: bob revokes a key of ann: %v", err)
	}
	if got := m.browser.Post(page, "/keys", url.Values{"key": {first.Fingerprint}}); got.Status != http.StatusForbidden {
		t.Errorf("AC5: a form of another site revokes a key: %d", got.Status)
	}
	if got := m.browser.Submit(page, "/keys", url.Values{"key": {first.Fingerprint}}); got.Status != http.StatusSeeOther {
		t.Errorf("AC5: revoke answers %d\n%s", got.Status, got.Body)
	}
	if _, err := was.Head(t.Context(), "trial"); client.Status(err) != http.StatusUnauthorized {
		t.Errorf("AC5: a sign-in of a revoked key: %v", err)
	}
	if status, _ := m.send(signed(old, m.statement(old))); status != http.StatusForbidden {
		t.Errorf("AC5: a revoked key signs in: %d", status)
	}
	m.signIn(next)
	keys, err := m.at.Keys(t.Context())
	if err != nil || len(keys) != 1 || keys[0].Name != "next" || keys[0].Fingerprint != second.Fingerprint || keys[0].Used.IsZero() {
		t.Errorf("AC5: the keys that are left: %+v %v", keys, err)
	}
	if again, _ := m.key("old", ""); again.Equal(old) {
		t.Error("AC5: the same key was made again")
	}
}

func TestAC6OnlyThePublicHalfIsInTheDatabase(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	key, _ := m.key("ci", "")
	m.signIn(key)
	conn, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	rows, err := conn.Query(t.Context(), "SELECT table_name::text FROM information_schema.tables WHERE table_schema = 'cloud'")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, table := range tables {
		var text *string
		if err := conn.QueryRow(t.Context(), "SELECT string_agg(row_to_json(t)::text, ' ') FROM cloud."+table+" t").Scan(&text); err != nil {
			t.Fatal(err)
		}
		if text != nil {
			all += *text
		}
	}
	if !strings.Contains(all, hex.EncodeToString(key.Public().(ed25519.PublicKey))) {
		t.Error("AC6: the public half is not in the database")
	}
	for _, held := range []string{all, s.Log.String()} {
		for _, form := range []string{hex.EncodeToString(key.Seed()), base64.StdEncoding.EncodeToString(key.Seed()), base64.RawURLEncoding.EncodeToString(key.Seed())} {
			if strings.Contains(held, form) {
				t.Error("AC6: the private half is in the database or in the log")
			}
		}
	}
}
