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
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

type maker struct {
	t       *testing.T
	server  string
	browser *browsertest.Browser
	at      client.SignIn
	works   bool
}

func (m maker) ask(name, factory, decision string, give func(string) error) (asked *browsertest.Page, made cloud.Key, err error) {
	m.t.Helper()
	made, err = m.at.NewKey(m.t.Context(), name, factory, m.works, func(format string, args ...any) {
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

func (m maker) turns(factory, to string) {
	m.t.Helper()
	members := "/f/" + factory + "/members"
	if done := m.browser.Submit(m.browser.Open(m.server+members), members, url.Values{"do": {to}}); done.Status != http.StatusSeeOther {
		m.t.Fatalf("%s is answered %d:\n%s", to, done.Status, done.Body)
	}
}

func (m maker) unasked(name, factory string) (ed25519.PrivateKey, cloud.Key) {
	m.t.Helper()
	var private ed25519.PrivateKey
	made, err := m.at.NewKey(m.t.Context(), name, factory, true, func(format string, args ...any) {
		m.t.Errorf("for the key %s it is said: "+format, append([]any{name}, args...)...)
	}, func(text string) error {
		seed, err := base64.StdEncoding.DecodeString(text)
		private = ed25519.NewKeyFromSeed(seed)
		return err
	})
	if err != nil {
		m.t.Fatal(err)
	}
	return private, made
}

func newMaker(t *testing.T, s *cloudtest.Stage) maker {
	t.Helper()
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	return maker{t: t, server: server, browser: b, at: signedIn(t, server, hub, b)}
}

func TestAC1AKeyCountsOnlyAfterItsPersonHasConfirmedWhatThePageShows(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	bobServer := s.StartServer(bob, "https://hub.example").URL
	m := newMaker(t, s)
	bobs := s.SignIn(bobServer, bob)

	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(name string, public []byte, token string) (int, cloud.Device) {
		t.Helper()
		body, _ := json.Marshal(cloud.NewKey{Name: name, Public: public, Factory: "trial", Machine: "nut <b>"})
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
	if page, _ := cloudtest.Confirm(bobs, bobServer, device.Word, "approve"); page.Status != http.StatusNotFound {
		t.Errorf("AC1: bob confirms a key of ann: %d", page.Status)
	}
	page := m.browser.Submit(m.browser.Open(m.server+"/device"), "/device", url.Values{"user_code": {device.Word}})
	for _, want := range []string{"<h1>Make the key ci?</h1>", "<dd><code>" + strings.ReplaceAll(cloud.Fingerprint(public), "+", "&#43;") + "</code></dd>", "<dd>nut &lt;b&gt;</dd>", "the factory trial only"} {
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
	if _, err := m.at.Join(t.Context(), "other", events[0], ""); err != nil {
		t.Fatal(err)
	}
	only, made := m.key("one", "trial")
	whole, _ := m.key("all", "")
	if made.Factory != "trial" {
		t.Errorf("AC4: the key is for %q", made.Factory)
	}
	at := m.signIn(only)
	if _, err := at.Join(t.Context(), "trial", events[0], ""); err != nil {
		t.Errorf("AC4: the key does not reach its factory: %v", err)
	}
	if head, err := at.Send(t.Context(), "trial", 0, events[1:]); err != nil || head.Sequence != 2 {
		t.Errorf("AC4: %+v %v", head, err)
	}
	for _, name := range []string{"other", "nothing", ""} {
		_, join := at.Join(t.Context(), name+"x", events[0], "")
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
	_, more := at.NewKey(t.Context(), "more", "", false, func(string, ...any) {}, func(string) error { return nil })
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
	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	bobServer := s.StartServer(bob, "https://hub.example").URL
	m := newMaker(t, s)
	if page := m.browser.Open(m.server + "/keys"); !strings.Contains(page.Body, "You have no key") {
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
		return `>` + k.Name + `</a></td><td data-label="Fingerprint"><code>` + strings.ReplaceAll(k.Fingerprint, "+", "&#43;") + `</code></td><td data-label="Good for">` + reach +
			`</td><td data-label="Made">` + k.Made.UTC().Format("2006-01-02 15:04:05 UTC") + `</td><td data-label="Last used">` + used
	}
	if !strings.Contains(page.Body, row(second, "trial", "never<")) || !strings.Contains(page.Body, row(first, "every factory", "20")) {
		t.Errorf("AC5: the keys are shown as\n%s", page.Body)
	}
	page = m.browser.Open(m.server + "/settings?open=key-" + url.QueryEscape(first.Fingerprint))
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
	m.works = true
	worker, _ := m.key("remote", "trial")
	m.signIn(worker)
	m.isPrimeOf("trial")
	m.turns("trial", "keys-on")
	alone, _ := m.unasked("alone", "trial")
	m.signIn(alone)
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
	for _, key := range []ed25519.PrivateKey{key, worker, alone} {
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
}

func TestAC1AKeyForWorkSaysWhatItCanDoAndCountsOnceConfirmed(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	m.works = true
	never := func(string) error { t.Error("AC1: the private half was given away"); return nil }
	if _, _, err := m.ask("remotes", "", "approve", never); client.Status(err) != http.StatusBadRequest {
		t.Errorf("AC1: a key for work that names no factory: %v", err)
	}
	if _, _, err := m.ask("remotes", "trial", "deny", never); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("AC1: a key for work that was denied: %v", err)
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(cloud.NewKey{Name: "early", Public: public, Factory: "trial", Machine: "nut", Work: true})
	r, _ := http.NewRequest(http.MethodPost, m.server+cloud.KeysPath, strings.NewReader(string(body)))
	r.Header.Set("Authorization", "Bearer "+m.at.Token)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if status, _ := m.send(signed(private, m.statement(private))); resp.StatusCode != http.StatusOK || status != http.StatusForbidden {
		t.Errorf("AC1: a key for work that nobody has confirmed: %d %d", resp.StatusCode, status)
	}
	page, made, err := m.ask("remotes", "trial", "approve", func(string) error { return nil })
	if err != nil || !made.Work || made.Factory != "trial" {
		t.Fatalf("AC1: %+v %v", made, err)
	}
	for _, want := range []string{"<h1>Make the key remotes?</h1>", "signs machines in for the factory trial, with nobody present", "Several machines may use it at once.",
		"They may join the factory trial, take its work, record what they did and leave.", "While one of them is prime, it leads the factory.", "reaches no other factory, does no act of a person, and makes or lists no key", "<dd>the factory trial only, for work only</dd>"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("AC1: the page lacks %s:\n%s", want, page.Body)
		}
	}
	if page := m.browser.Open(m.server + "/keys"); !strings.Contains(page.Body, `<td data-label="Good for">trial, for work only</td>`) {
		t.Errorf("AC4: the keys are shown as\n%s", page.Body)
	}
}

func TestAC2AKeyForWorkIsADeviceAndReachesNothingElse(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	events := cloudtest.Ledger(2, "{}")
	if _, err := m.at.Join(t.Context(), "other", events[0], ""); err != nil {
		t.Fatal(err)
	}
	m.works = true
	key, _ := m.key("remotes", "trial")
	at := m.signIn(key)
	if _, err := at.Join(t.Context(), "trial", events[0], ""); client.Status(err) != http.StatusNotFound {
		t.Errorf("AC2: a machine for work registers a factory: %v", err)
	}
	if _, err := m.at.Join(t.Context(), "trial", events[0], ""); err != nil {
		t.Fatal(err)
	}
	m.onlyWorks(s, at, events)
}

func (m maker) onlyWorks(s *cloudtest.Stage, at client.SignIn, events []ledger.Event) {
	t := m.t
	t.Helper()
	_, join := at.Join(t.Context(), "trial", events[0], "")
	_, head := at.Head(t.Context(), "trial")
	_, read := at.Events(t.Context(), "trial", 0)
	n, beat := at.Beat(t.Context(), "trial", cloud.Beat{})
	if err := errors.Join(join, head, read, beat); err != nil || !n.Prime || len(n.Hosts) != 2 || !n.Hosts[1].This || n.Hosts[1].Signed != cloud.ByDevice {
		t.Errorf("AC2: in its own factory: %+v %v", n.Hosts, err)
	}
	if _, err := at.Send(t.Context(), "trial", n.Term, events[1:]); client.Status(err) != http.StatusForbidden || !strings.Contains(err.Error(), "confirmed by that person in the browser") {
		t.Errorf("AC2: an act of a person: %v", err)
	}
	leads := func() {
		t.Helper()
		if now, err := at.Beat(t.Context(), "trial", cloud.Beat{Term: n.Term}); err != nil || !now.Prime || now.Term != n.Term {
			t.Fatalf("the machine did not stay prime with term %d: %+v %v", n.Term, now, err)
		}
	}
	for _, name := range []string{"other", "nothing", ""} {
		_, join := at.Join(t.Context(), name+"x", events[0], "")
		_, head := at.Head(t.Context(), name)
		_, write := at.Send(t.Context(), name, 0, events[1:])
		_, read := at.Events(t.Context(), name, 0)
		_, hosts := at.Hosts(t.Context(), name)
		_, beat := at.Beat(t.Context(), name, cloud.Beat{})
		_, back := at.HandBack(t.Context(), name)
		for act, err := range map[string]error{"join": join, "head": head, "send": write, "events": read, "hosts": hosts, "beat": beat, "hand back": back} {
			if client.Status(err) != http.StatusForbidden || !strings.Contains(err.Error(), "for the factory trial only") {
				t.Errorf("AC2: %s of factory %q: %v", act, name, err)
			}
		}
	}
	leads()
	_, list := at.Keys(t.Context())
	_, more := at.NewKey(t.Context(), "more", "trial", true, func(string, ...any) {}, func(string) error { return nil })
	for act, err := range map[string]error{"key ls": list, "key new": more, "key revoke": at.RevokeKey(t.Context(), "remotes")} {
		if client.Status(err) != http.StatusForbidden || !strings.Contains(err.Error(), "does not reach the keys") {
			t.Errorf("AC2: %s with a key for work: %v", act, err)
		}
	}

	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-bo', 'bo@example.com', 'bo')",
		"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, 'bo', 'user' FROM cloud.factories f, cloud.accounts a WHERE f.name = 'trial' AND a.principal = 'bo'")
	const members = "/f/trial/members"
	var device cloud.Device
	post(t, m.server+cloud.DevicePath, cloud.Asked{Machine: "another"}, &device)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, asked := range []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodGet, "/f/trial/", nil}, {http.MethodGet, "/keys", nil}, {http.MethodGet, "/events?factory=trial", nil},
		{http.MethodPost, "/f/trial/acts/act_00000001", url.Values{"what": {cloud.ActStart}, "about": {"q"}}},
		{http.MethodPost, "/device", url.Values{"user_code": {device.Word}, "decision": {"approve"}}},
		{http.MethodPost, "/keys", url.Values{"key": {"remotes"}}},
		{http.MethodGet, members, nil},
		{http.MethodPost, members, url.Values{"do": {pages.DoInvite}, "address": {"eve@example.com"}, "name": {"eve"}, "role": {"user"}, "sure": {"yes"}}},
		{http.MethodPost, members, url.Values{"do": {pages.DoRegister}, "address": {"eve@example.com"}, "name": {"eve"}, "role": {"user"}, "sure": {"yes"}}},
		{http.MethodPost, members, url.Values{"do": {pages.DoRole}, "name": {"bo"}, "role": {"admin"}, "sure": {"yes"}}},
		{http.MethodPost, members, url.Values{"do": {pages.DoOut}, "name": {"bo"}, "sure": {"yes"}}},
		{http.MethodPost, members, url.Values{"do": {pages.DoKeysOn}}},
	} {
		leads()
		for how, header := range map[string][2]string{"bearer": {"Authorization", "Bearer " + at.Token}, "cookie": {"Cookie", "satelle-session=" + at.Token}} {
			r, _ := http.NewRequest(asked.method, m.server+asked.path, strings.NewReader(asked.form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", m.server)
			r.Header.Set(header[0], header[1])
			resp, err := noRedirect.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusSeeOther && !strings.HasPrefix(resp.Header.Get("Location"), "/auth/login") {
				t.Errorf("AC2: %s %s with its token as %s: %d to %q", asked.method, asked.path, how, resp.StatusCode, resp.Header.Get("Location"))
			}
		}
	}
	if status := post(t, m.server+cloud.TokenPath, cloud.Redeem{Code: device.Code}, &struct{}{}); status != http.StatusTooEarly {
		t.Errorf("AC2: the code of another machine was decided: %d", status)
	}
	if keys, err := m.at.Keys(t.Context()); err != nil || len(keys) != 1 {
		t.Errorf("AC2: the keys are %+v %v", keys, err)
	}
	conn, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	var acts int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM cloud.acts").Scan(&acts); err != nil || acts != 0 {
		t.Errorf("AC2: %d acts were sent, %v", acts, err)
	}
	var crew string
	if err := conn.QueryRow(t.Context(), "SELECT coalesce(string_agg(name || ' ' || role || coalesce(' ended ' || ended, ''), ', '), '') FROM cloud.members").Scan(&crew); err != nil || crew != "bo user" {
		t.Errorf("the members are %q, %v", crew, err)
	}
	var invited int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM cloud.invitations").Scan(&invited); err != nil || invited != 0 {
		t.Errorf("%d are invited, %v", invited, err)
	}
	if page := m.browser.Open(m.server + members); !strings.Contains(page.Body, "Allow without a confirmation") {
		t.Errorf("the switch for keys is not off:\n%s", page.Body)
	}
	leads()
	if _, err := at.Beat(t.Context(), "trial", cloud.Beat{Leaves: true}); err != nil {
		t.Errorf("AC2: it cannot leave: %v", err)
	}
}

func TestSettingsHoldsTheKeysAndSaysWhatTheyAreForAC5(t *testing.T) {
	t.Parallel()
	m := newMaker(t, cloudtest.New(t))
	const what = "<p>A key signs a machine in when nobody is there to confirm it in a browser, such as a machine that is started on demand. Most people need none.</p>"
	check := func(want string) (page *browsertest.Page) {
		t.Helper()
		for _, path := range []string{"/keys", "/settings"} {
			page = m.browser.Open(m.server + path)
			header, _, _ := strings.Cut(page.Body, "</header>")
			if page.Status != http.StatusOK || !strings.Contains(page.Body, "<h1>Settings</h1>") || !strings.Contains(page.Body, what) || !strings.Contains(page.Body, want) {
				t.Errorf("AC5: %s answers %d, without %q:\n%s", path, page.Status, want, page.Body)
			}
			if strings.Contains(header, ">Keys<") || strings.Contains(header, `"/keys"`) || !strings.Contains(header, `<a href="/settings">`) {
				t.Errorf("AC5: the header of %s:\n%s", path, header)
			}
		}
		return page
	}
	check("You have no key.")
	_, made := m.key("ci", "")
	check(">ci</a></td>")
	page := opened(t, m.browser, m.server+"/settings", "key")
	done := m.browser.Follow(m.browser.Submit(page, "/keys", url.Values{"key": {made.Fingerprint}}))
	if done.URL.Path != "/settings" || !strings.Contains(done.Body, "You have no key.") {
		t.Errorf("AC5: revoking leads to %s:\n%s", done.URL, done.Body)
	}
}

func (m maker) isPrimeOf(factory string) {
	m.t.Helper()
	if _, err := m.at.Join(m.t.Context(), factory, cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		m.t.Fatal(err)
	}
	if n, err := m.at.Beat(m.t.Context(), factory, cloud.Beat{}); err != nil || !n.Prime {
		m.t.Fatalf("the machine is not prime: %+v %v", n, err)
	}
}

func TestTheServerGivesNoPassAndSignsNobodyInWithOne(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	m.isPrimeOf("trial")
	cloudtest.Exec(t, s.Owner, `INSERT INTO cloud.passes (hash, factory, remote, host, machine, expires, ends)
		SELECT sha256('an-old-pass'), f.id, 'rem_1', c.id, c.machine, now() + interval '10 minutes', now() + interval '1 hour' FROM cloud.factories f, cloud.credentials c`)
	conn, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	signIns := func() (n int) {
		t.Helper()
		if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM cloud.credentials").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := signIns()
	for _, c := range []struct{ path, body string }{
		{"/v1/passes", `{"factory":"trial","remote":"rem_2","milliseconds":3600000}`},
		{"/v1/passes/refused", `{"factory":"trial","remote":"rem_1"}`},
		{"/v1/passes/token", `{"pass":"an-old-pass","remote":"rem_1","machine":"box"}`},
		{"/v1/passes/end", `{"factory":"trial","remote":"rem_1"}`},
	} {
		r, _ := http.NewRequest(http.MethodPost, m.server+c.path, strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+m.at.Token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		var said map[string]any
		json.NewDecoder(resp.Body).Decode(&said)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || said["token"] != nil || said["pass"] != nil {
			t.Errorf("%s answers %d: %v", c.path, resp.StatusCode, said)
		}
	}
	if after := signIns(); after != before {
		t.Errorf("%d sign-ins became %d", before, after)
	}
}

func TestOnlyWhoeverManagesTurnsTheSwitchForKeysAndOnlyInABrowser(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	const members, allows, asksAgain = "/f/north/members", "Allow without a confirmation", "Ask for a confirmation again"
	manager := c.member("mo", "manager")
	stands := func(want, not string) {
		t.Helper()
		if page := manager.Open(c.server + members); page.Status != http.StatusOK || !strings.Contains(page.Body, want) || strings.Contains(page.Body, not) {
			t.Errorf("the page answers %d and does not offer only %q:\n%s", page.Status, want, page.Body)
		}
	}
	stands(allows, asksAgain)
	turn := func(to string) url.Values { return url.Values{"do": {to}} }
	if done := c.asks(manager, "north", turn("keys-on")); done.Status != http.StatusSeeOther {
		t.Fatalf("whoever manages is answered %d:\n%s", done.Status, done.Body)
	}
	stands(asksAgain, allows)
	if done := c.asks(manager, "north", turn("keys-off")); done.Status != http.StatusSeeOther {
		t.Fatalf("whoever manages is answered %d:\n%s", done.Status, done.Body)
	}
	stands(allows, asksAgain)

	cloudtest.Exec(t, c.Owner, "UPDATE cloud.described SET roles = roles::jsonb || '{\"most\": [\"ask\", \"follow\", \"see\", \"contribute\", \"change\", \"answer\"]}'")
	other := c.member("bo", "most")
	c.sameAsNone(other, "bo", members)
	if got, none := c.asks(other, "north", turn("keys-on")), c.asks(other, "nowhere", turn("keys-on")); got.Status != http.StatusNotFound || got.Body != none.Body {
		t.Errorf("who does not manage is answered %d:\n%s", got.Status, got.Body)
	}
	_, access, _ := granted(t, c.server, c.ann)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	form := url.Values{"do": {"keys-on"}, "form": {c.ann.Open(c.server + members).Field("form")}}
	for who, token := range map[string]string{"a machine": c.at.Token, "an AI client": access} {
		for how, header := range map[string][2]string{"bearer": {"Authorization", "Bearer " + token}, "cookie": {"Cookie", "satelle-session=" + token}} {
			r, _ := http.NewRequest(http.MethodPost, c.server+members, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", c.server)
			r.Header.Set(header[0], header[1])
			resp, err := noRedirect.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusSeeOther && !strings.HasPrefix(resp.Header.Get("Location"), "/auth/login") {
				t.Errorf("%s with its token as %s is answered %d to %q", who, how, resp.StatusCode, resp.Header.Get("Location"))
			}
		}
	}
	stands(allows, asksAgain)
}

func TestAKeyForWorkNeedsNoConfirmationOnlyWhereTheFactoryAllowsItAndThePersonMayChange(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.founded("south")
	of := func(name, role string) maker {
		b := c.member(name, role)
		return maker{t: t, server: c.server, browser: b, at: signedIn(t, c.server, c.hub, b), works: true}
	}
	changer, seer, ann := of("bo", "changer"), of("si", "seer"), c.maker()
	asked := func(m maker, name, factory string) {
		t.Helper()
		if page, _, err := m.ask(name, factory, "approve", func(string) error { return nil }); err != nil || page == nil || !strings.Contains(page.Body, "Make the key "+name+"?") {
			t.Errorf("nobody was asked about the key %s: %v", name, err)
		}
	}
	asked(changer, "before", "north")
	ann.turns("north", "keys-on")
	key, made := changer.unasked("alone", "north")
	if !made.Work || made.Factory != "north" {
		t.Errorf("the key is %+v", made)
	}
	if _, err := changer.signIn(key).Head(t.Context(), "north"); err != nil {
		t.Errorf("the key does not work for its factory: %v", err)
	}
	if _, err := changer.at.NewKey(t.Context(), "lost", "north", true, func(string, ...any) {}, func(string) error { return errors.New("the store is shut") }); err == nil || !strings.Contains(err.Error(), "the store is shut") {
		t.Errorf("a command that fails: %v", err)
	}
	changer.unasked("next", "north")

	asked(seer, "of-a-seer", "north")
	asked(ann, "elsewhere", "south")
	whole := ann
	whole.works = false
	asked(whole, "whole", "north")
	asked(whole, "everywhere", "")
	ann.turns("north", "keys-off")
	asked(changer, "after", "north")
	if _, err := changer.signIn(key).Head(t.Context(), "north"); err != nil {
		t.Errorf("turning the switch off ended a key: %v", err)
	}
}

func TestSettingsSaysWhichKeyNobodyConfirmed(t *testing.T) {
	t.Parallel()
	m := newMaker(t, cloudtest.New(t))
	m.isPrimeOf("trial")
	_, confirmed := m.key("confirmed", "")
	m.turns("trial", "keys-on")
	private, alone := m.unasked("alone", "trial")
	machine, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	page := opened(t, m.browser, m.server+"/settings", "key")
	cell := func(k cloud.Key, more string) string {
		return `<td data-label="Made">` + k.Made.UTC().Format("2006-01-02 15:04:05 UTC") + more + `</td>`
	}
	if !strings.Contains(page.Body, cell(alone, " by "+machine+", and nobody confirmed it")) || !strings.Contains(page.Body, cell(confirmed, "")) {
		t.Errorf("the keys are shown as\n%s", page.Body)
	}
	for _, want := range []string{"A key for work only signs machines in for its factory. Every other key signs them in as ann.", `<td data-label="Good for">trial, for work only</td>`, `<td data-label="Good for">every factory</td>`} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("the page lacks %s:\n%s", want, page.Body)
		}
	}
	if strings.Contains(page.Body, "These keys sign machines in as") {
		t.Errorf("the page says of every key that it signs in as its maker:\n%s", page.Body)
	}
	at := m.signIn(private)
	page = m.browser.Open(m.server + "/settings?open=key-" + url.QueryEscape(alone.Fingerprint))
	if done := m.browser.Follow(m.browser.Submit(page, "/keys", url.Values{"key": {alone.Fingerprint}})); strings.Contains(done.Body, "nobody confirmed it") {
		t.Errorf("after it was revoked the page says\n%s", done.Body)
	}
	if _, err := at.Head(t.Context(), "trial"); client.Status(err) != http.StatusUnauthorized {
		t.Errorf("a sign-in of the key that was revoked: %v", err)
	}
}

func TestAKeySignsInForTheMainAddressOrAFormerOne(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Former = []string{old}
	m := newMaker(t, s)
	key, _ := m.key("ci", "")
	f := front{t, m.server}
	for _, at := range []string{m.server, old} {
		for server, want := range map[string]int{m.server: http.StatusOK, old: http.StatusOK, old + ":443": http.StatusOK, "https://another.example": http.StatusForbidden} {
			said := m.statement(key)
			said.Server = server
			if status, _, body := f.asks(asksWith(http.MethodPost, at+cloud.KeyTokenPath, encoded(t, signed(key, said)), "Content-Type", "application/json")); status != want {
				t.Errorf("what was signed for %s is answered %d at %s: %s", server, status, at, body)
			}
		}
	}
}
