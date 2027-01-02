package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func opened(t *testing.T) error {
	t.Helper()
	work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(io.Discard, "", 0)})
	if err == nil {
		work.Close()
	}
	return err
}

func configured(t *testing.T, d cloudtest.Database) map[string]string {
	t.Helper()
	settings := map[string]string{
		"SATELLE_SERVER_BASE_URL": "https://server.example", "SATELLE_SERVER_HUB_URL": "https://hub.example",
		"SATELLE_SERVER_OIDC_ISSUER": "https://issuer.example", "SATELLE_SERVER_OIDC_CLIENT_ID": "id", "SATELLE_SERVER_OIDC_CLIENT_SECRET": "a-secret-value",
		"SATELLE_SERVER_OIDC_NAMESPACE": "ns", "SATELLE_SERVER_OWNER_EMAIL": "ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL": "ann", "SATELLE_SERVER_DATABASE_URL": d.Server,
	}
	for name, value := range settings {
		t.Setenv(name, value)
	}
	return settings
}

func TestAC1TheServerTakesTheseSettingsAndNamesTheOneThatIsMissing(t *testing.T) {
	d := cloudtest.Empty(t)
	if !strings.HasPrefix(usage, "usage: satelle-server serve ") {
		t.Errorf("AC1: the usage begins with %.40q", usage)
	}
	settings := configured(t, d)
	if !strings.Contains(usage, "SATELLE_SERVER_RESEND_URL ") {
		t.Error("the usage does not name SATELLE_SERVER_RESEND_URL")
	}
	for _, name := range []string{"SATELLE_SERVER_HUB_LOGIN", "SATELLE_SERVER_HUB_PASSWORD"} {
		t.Setenv(name, "")
		if !strings.Contains(usage, name+" ") {
			t.Errorf("AC2: the usage does not name %s", name)
		}
	}
	if err := opened(t); err != nil {
		t.Errorf("AC1: the server on an empty database: %v", err)
	}
	os.Setenv("SATELLE_SERVER_HUB_LOGIN", d.HubRole)
	if err := opened(t); err == nil || err.Error() != "SATELLE_SERVER_HUB_PASSWORD is not set" {
		t.Errorf("AC2: a login with no password: %v", err)
	}
	os.Setenv("SATELLE_SERVER_HUB_PASSWORD", "pässword")
	if err := opened(t); err == nil || strings.Contains(err.Error(), "pässword") || !strings.Contains(err.Error(), "printable ASCII") {
		t.Errorf("AC2: a password that cannot be sent: %v", err)
	}
	os.Setenv("SATELLE_SERVER_HUB_PASSWORD", cloudtest.Password)
	if err := opened(t); err != nil {
		t.Errorf("AC2: with the login of the hub: %v", err)
	}
	cloudtest.Exec(t, d.Hub, "SELECT * FROM cloud.version")
	if strings.Contains(usage, "SATELLE_SERVER_KEPT_MB") {
		t.Error("the usage names SATELLE_SERVER_KEPT_MB")
	}
	for _, value := range []string{"64", "0", "much"} {
		t.Setenv("SATELLE_SERVER_KEPT_MB", value)
		if err := opened(t); err != nil {
			t.Errorf("a server on which SATELLE_SERVER_KEPT_MB is still set to %q: %v", value, err)
		}
	}
	for name, value := range settings {
		os.Setenv(name, "")
		if err := opened(t); err == nil || err.Error() != name+" is not set" {
			t.Errorf("AC1: without %s: %v", name, err)
		}
		os.Setenv(name, value)
		if !strings.Contains(usage, name+" ") {
			t.Errorf("AC1: the usage does not name %s", name)
		}
	}
	for _, name := range []string{"SATELLE_SERVER_BASE_URL", "SATELLE_SERVER_HUB_URL"} {
		os.Setenv(name, "http://server.example")
		if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), name+": it must be https") {
			t.Errorf("AC1: %s with no TLS: %v", name, err)
		}
		os.Setenv(name, settings[name])
	}
	for _, same := range []string{"https://server.example", "https://SERVER.example", "https://server.example/"} {
		os.Setenv("SATELLE_SERVER_HUB_URL", same)
		if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_HUB_URL is the same address as SATELLE_SERVER_BASE_URL") {
			t.Errorf("with the hub at %s, which is the address of the server: %v", same, err)
		}
	}
	os.Setenv("SATELLE_SERVER_HUB_URL", settings["SATELLE_SERVER_HUB_URL"])
	for _, address := range []string{"postgres://u:a-password-1@127.0.0.1:1/d", "postgres://u:a-password-1@127.0.0.1:port/d"} {
		os.Setenv("SATELLE_SERVER_DATABASE_URL", address)
		if err := opened(t); err == nil || strings.Contains(err.Error(), "a-password-1") || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_DATABASE_URL: the check that the database can be reached failed") {
			t.Errorf("AC8: a database that is not there: %v", err)
		}
	}
}

func TestTheServerStartsWithoutMailUntilItsSettingsAreThere(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	resend := posttest.New(t)
	settings := map[string]string{"SATELLE_SERVER_RESEND_KEY": resend.Key, "SATELLE_SERVER_RESEND_WEBHOOK_SECRET": resend.Secret, "SATELLE_SERVER_MAIL_DOMAIN": resend.Domain}
	t.Setenv("SATELLE_SERVER_RESEND_URL", resend.URL)
	for name := range settings {
		t.Setenv(name, "")
	}
	answers := func() (hook, none *httptest.ResponseRecorder, said string) {
		t.Helper()
		var logged cloudtest.Log
		work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(&logged, "", 0)})
		if err != nil {
			t.Fatal(err)
		}
		defer work.Close()
		ask := func(path string) *httptest.ResponseRecorder {
			body := resend.Webhook(posttest.Mail{ID: "x", To: []string{"a@other.example"}})
			r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			r.Header = resend.Sign(body, time.Now())
			w := httptest.NewRecorder()
			work.Handler.ServeHTTP(w, r)
			return w
		}
		return ask("/hooks/resend"), ask("/hooks/nothing"), logged.String()
	}
	without := func(missing ...string) {
		t.Helper()
		hook, none, said := answers()
		if hook.Code != http.StatusNotFound || hook.Code != none.Code || hook.Body.String() != none.Body.String() {
			t.Errorf("without %v the hook answers %d, and what does not exist %d", missing, hook.Code, none.Code)
		}
		if want := "the server has no mail: not set is " + strings.Join(missing, ", "); strings.Contains(said, "no mail") != (len(missing) < 3) || len(missing) < 3 && !strings.Contains(said, want) {
			t.Errorf("without %v the log says %q", missing, said)
		}
		if strings.Contains(said, resend.Key) || strings.Contains(said, resend.Secret) {
			t.Errorf("the log holds a secret: %s", said)
		}
	}
	names := slices.Sorted(maps.Keys(settings))
	without(names...)
	for name, value := range settings {
		os.Setenv(name, value)
		if !strings.Contains(usage, name+" ") {
			t.Errorf("the usage does not name %s", name)
		}
	}
	for _, name := range names {
		os.Setenv(name, "")
		without(name)
		os.Setenv(name, settings[name])
	}
	if hook, _, said := answers(); hook.Code != http.StatusNoContent {
		t.Errorf("with every setting the hook answers %d: %s", hook.Code, said)
	}
	for name, want := range map[string]string{"SATELLE_SERVER_RESEND_WEBHOOK_SECRET": "whsec_", "SATELLE_SERVER_MAIL_DOMAIN": "mail domain", "SATELLE_SERVER_RESEND_URL": "SATELLE_SERVER_RESEND_URL"} {
		was := os.Getenv(name)
		os.Setenv(name, "not @ good")
		if err := opened(t); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("with a %s that cannot be right: %v", name, err)
		}
		os.Setenv(name, was)
	}
}

func TestTheServerStartsWithoutAttachmentsUntilItsSettingsAreThere(t *testing.T) {
	d := cloudtest.Empty(t)
	configured(t, d)
	t.Setenv("SATELLE_SERVER_OIDC_NAMESPACE", d.Setup(cloudtest.Ann).Owner.Namespace)
	people := d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	session, err := people.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	people.Close()
	if err != nil {
		t.Fatal(err)
	}
	held := blobtest.New(t)
	settings := map[string]string{"SATELLE_SERVER_ATTACHMENTS_BUCKET": held.Bucket, "SATELLE_SERVER_ATTACHMENTS_ENDPOINT": held.Endpoint,
		"SATELLE_SERVER_ATTACHMENTS_ACCESS_KEY_ID": held.KeyID, "SATELLE_SERVER_ATTACHMENTS_SECRET_ACCESS_KEY": held.Secret}
	for name := range settings {
		t.Setenv(name, "")
	}
	takes := func() (takes bool, said string) {
		t.Helper()
		var logged cloudtest.Log
		work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(&logged, "", 0)})
		if err != nil {
			t.Fatal(err)
		}
		defer work.Close()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/f/north/acts/act_"+strings.Repeat("0a", 16), strings.NewReader("cut off"))
		r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		r.AddCookie(&http.Cookie{Name: "__Host-satelle-session", Value: session})
		work.Handler.ServeHTTP(w, r)
		if said = logged.String(); strings.Contains(said, held.Secret) {
			t.Errorf("the log holds the secret: %s", said)
		}
		if w.Code != http.StatusBadRequest && w.Code != http.StatusForbidden {
			t.Errorf("a form with files that is cut off is answered %d: %s", w.Code, w.Body)
		}
		return w.Code == http.StatusBadRequest, said
	}
	if on, said := takes(); on || strings.Contains(said, "add files") {
		t.Errorf("with none of the settings files are taken: %t, and the log says %q", on, said)
	}
	for name, value := range settings {
		os.Setenv(name, value)
		if !strings.Contains(usage, name+" ") {
			t.Errorf("the usage does not name %s", name)
		}
	}
	for name, value := range settings {
		os.Setenv(name, "")
		if on, said := takes(); on || !strings.Contains(said, "nobody can add files to an answer: not set is "+name) {
			t.Errorf("without %s files are taken: %t, and the log says %q", name, on, said)
		}
		os.Setenv(name, value)
	}
	if on, said := takes(); !on || strings.Contains(said, "add files") {
		t.Errorf("with all of the settings files are taken: %t, and the log says %q", on, said)
	}
	os.Setenv("SATELLE_SERVER_ATTACHMENTS_ENDPOINT", "http://store.example")
	if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_ATTACHMENTS_ENDPOINT: it must be https") {
		t.Errorf("a store without TLS: %v", err)
	}
}

func TestAServerThatStillHasTheSiteSettingStartsAC9(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	for _, value := range []string{"", "https://site.example", "http://site.example", "not an address"} {
		t.Setenv("SATELLE_SERVER_SITE_URL", value)
		if err := opened(t); err != nil {
			t.Errorf("AC9: with the setting %q: %v", value, err)
		}
	}
	if strings.Contains(usage, "SITE_URL") {
		t.Errorf("AC9: the usage names the setting:\n%s", usage)
	}
}

func TestTheServerTakesAllKeysOfSlackOrNone(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	keys := []string{"SATELLE_SERVER_SLACK_CLIENT_ID", "SATELLE_SERVER_SLACK_CLIENT_SECRET", "SATELLE_SERVER_SLACK_SIGNING_SECRET"}
	t.Setenv("SATELLE_SERVER_SLACK_URL", "")
	for _, name := range keys {
		t.Setenv(name, "")
	}
	if err := opened(t); err != nil {
		t.Errorf("with none of them: %v", err)
	}
	for _, name := range keys {
		os.Setenv(name, "a-secret-value")
	}
	if err := opened(t); err != nil {
		t.Errorf("with all of them: %v", err)
	}
	for _, name := range keys {
		os.Setenv(name, "")
		if err := opened(t); err == nil || err.Error() != name+" is not set" {
			t.Errorf("without %s: %v", name, err)
		}
		os.Setenv(name, "a-secret-value")
		if !strings.Contains(usage, name+" ") {
			t.Errorf("the usage does not name %s", name)
		}
	}
	os.Setenv("SATELLE_SERVER_SLACK_URL", "http://slack.example")
	if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_SLACK_URL: it must be https") {
		t.Errorf("an address of Slack with no TLS: %v", err)
	}
}

func TestTheServerTakesAllSettingsOfTheGitHubAppOrNone(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	const prefix = "SATELLE_SERVER_GITHUB_APP_"
	good := map[string]string{prefix + "ID": githubtest.ID, prefix + "SLUG": githubtest.Slug, prefix + "CLIENT_ID": githubtest.ClientID,
		prefix + "CLIENT_SECRET": githubtest.ClientSecret, prefix + "PRIVATE_KEY": githubtest.New(t).PrivateKey}
	origins := []string{"SATELLE_SERVER_GITHUB_URL", "SATELLE_SERVER_GITHUB_API_URL"}
	for _, name := range slices.Concat(origins, slices.Collect(maps.Keys(good))) {
		t.Setenv(name, "")
		if !strings.Contains(usage, name+" ") {
			t.Errorf("the usage does not name %s", name)
		}
	}
	if err := opened(t); err != nil {
		t.Errorf("with none of them: %v", err)
	}
	for name, value := range good {
		os.Setenv(name, value)
	}
	if err := opened(t); err != nil {
		t.Errorf("with all of them: %v", err)
	}
	for name, value := range good {
		os.Setenv(name, "")
		if err := opened(t); err == nil || err.Error() != name+" is not set" {
			t.Errorf("without %s: %v", name, err)
		}
		os.Setenv(name, value)
	}
	for name, bad := range map[string]string{"ID": "forty-two", "SLUG": "apps/other", "PRIVATE_KEY": "no-key-at-all"} {
		os.Setenv(prefix+name, bad)
		if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), prefix+name+" is not ") || strings.Contains(err.Error(), bad) {
			t.Errorf("a wrong %s: %v", name, err)
		}
		os.Setenv(prefix+name, good[prefix+name])
	}
	for _, name := range origins {
		os.Setenv(name, "http://github.example")
		if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), name+": it must be https") {
			t.Errorf("%s with no TLS: %v", name, err)
		}
		os.Setenv(name, "")
	}
}

func TestTheHookOfGitHubIsThereOnlyWithItsSecret(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	const app, secret = "SATELLE_SERVER_GITHUB_APP_", "SATELLE_SERVER_GITHUB_WEBHOOK_SECRET"
	for name, value := range map[string]string{"ID": githubtest.ID, "SLUG": githubtest.Slug, "CLIENT_ID": githubtest.ClientID, "CLIENT_SECRET": githubtest.ClientSecret, "PRIVATE_KEY": githubtest.New(t).PrivateKey} {
		t.Setenv(app+name, value)
	}
	if !strings.Contains(usage, secret+" ") {
		t.Errorf("the usage does not name %s", secret)
	}
	for value, there := range map[string]bool{"": false, "  ": false, "a-secret-value": true} {
		t.Setenv(secret, value)
		work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(io.Discard, "", 0)})
		if err != nil {
			t.Fatalf("with the secret %q the server does not start: %v", value, err)
		}
		ask := func(path string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			work.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
			return w
		}
		hook, none := ask("/hooks/github"), ask("/hooks/nothing")
		work.Close()
		if there && hook.Code != http.StatusUnauthorized {
			t.Errorf("with the secret an event that nobody signed is answered %d", hook.Code)
		}
		if !there && (hook.Code != http.StatusNotFound || hook.Code != none.Code || hook.Body.String() != none.Body.String()) {
			t.Errorf("with the secret %q the hook answers %d, and what does not exist %d", value, hook.Code, none.Code)
		}
	}
}

func TestAC3SatelleServerTakesTheDatabaseURLOnlyFromItsEnvironment(t *testing.T) {
	program := filepath.Join(t.TempDir(), "satelle-server")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, flag := range []string{"--database-url", "--database", "--db"} {
		out, err := exec.Command(program, "serve", flag, "postgres://satelle:fixture-secret@127.0.0.1:1/satelle").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "usage") || strings.Contains(string(out), "fixture-secret") {
			t.Errorf("AC3: satelle-server serve %s: %v\n%s", flag, err, out)
		}
	}
}

func TestTheServerTakesTheKeysOfChecksWithTheirFactoryOrNeither(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	const keys, factory = "SATELLE_SERVER_CHECK_KEYS", "SATELLE_SERVER_CHECK_FACTORY"
	for _, name := range []string{keys, factory} {
		if !strings.Contains(usage, name+" ") {
			t.Errorf("the usage does not name %s", name)
		}
	}
	first, second := cloudtest.NewCheck(t), cloudtest.NewCheck(t)
	private, err := x509.MarshalPKCS8PrivateKey(first.Private)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kind, err := x509.MarshalPKIXPublicKey(other.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	text := base64.StdEncoding.EncodeToString
	for _, c := range []struct{ what, keys, factory, says string }{
		{"neither", "", "", ""},
		{"two keys with a comma", first.Public + "," + second.Public, "trial", ""},
		{"two keys with a space", first.Public + " " + second.Public, "trial", ""},
		{"no factory", first.Public, "", factory + " is not set"},
		{"no keys", "", "trial", keys + " is not set"},
		{"a list without a key", " , ", "trial", keys + " holds no key"},
		{"junk", "no-key-at-all", "trial", keys + ": value 1 is not the public half of an Ed25519 key"},
		{"a private key", text(private), "trial", keys + ": value 1 is not the public half of an Ed25519 key"},
		{"a key of another kind", text(kind), "trial", keys + ": value 1 is not the public half of an Ed25519 key"},
		{"32 bare bytes", first.Secret(), "trial", keys + ": value 1 is not the public half of an Ed25519 key"},
		{"a bad second key", first.Public + "," + "no-key-at-all", "trial", keys + ": value 2 is not the public half of an Ed25519 key"},
	} {
		t.Setenv(keys, c.keys)
		t.Setenv(factory, c.factory)
		said := ""
		if err := opened(t); err != nil {
			said = err.Error()
		}
		if said != c.says {
			t.Errorf("with %s the server says %q, and not %q", c.what, said, c.says)
		}
	}
}

func TestTheServerStartsOnlyWithFormerAddressesThatCanBeOnes(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	const former, notHTTPS, main = "SATELLE_SERVER_FORMER_URLS", " is not an https address, such as https://old.satelle.example", " is the address in SATELLE_SERVER_BASE_URL"
	if !strings.Contains(usage, former+" ") {
		t.Errorf("the usage does not name %s", former)
	}
	for value, says := range map[string]string{
		"http://old.example":                       "value 1" + notHTTPS,
		"http://127.0.0.1:1":                       "value 1" + notHTTPS,
		"old.example":                              "value 1" + notHTTPS,
		"https://old.example/path":                 "value 1" + notHTTPS,
		"https://old.example,http://older.example": "value 2" + notHTTPS,
		"https://server.example":                   "value 1" + main,
		"HTTPS://SERVER.EXAMPLE:443/":              "value 1" + main,
		",":                                        "it holds no address",
	} {
		t.Setenv(former, value)
		if err := opened(t); err == nil || err.Error() != former+": "+says {
			t.Errorf("with %q the server says %v, and not %q", value, err, says)
		}
	}
	for value, addresses := range map[string][]string{
		" ":                   nil,
		"https://old.example": {"https://old.example"},
		"https://old.example,https://Older.example/":         {"https://old.example", "https://older.example"},
		"https://old.example:443 https://older.example:8443": {"https://old.example", "https://older.example:8443"},
	} {
		t.Setenv(former, value)
		work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(io.Discard, "", 0)})
		if err != nil {
			t.Errorf("with %q the server does not start: %v", value, err)
			continue
		}
		for _, address := range addresses {
			answer := httptest.NewRecorder()
			work.Handler.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, address+"/", nil))
			if to := answer.Header().Get("Location"); answer.Code != http.StatusTemporaryRedirect || to != "https://server.example/" {
				t.Errorf("with %q a page at %s is answered %d and leads to %q", value, address, answer.Code, to)
			}
		}
		work.Close()
	}
}

func TestTheServerStartsOnlyWithAddressesOfVersionOneThatCanBeOnes(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	t.Setenv("SATELLE_SERVER_FORMER_URLS", "https://old.example")
	const setting, no = "SATELLE_SERVER_VERSION_ONE_URLS", " is not an https address with =main or =ended, such as https://www.satelle.example=main"
	if !strings.Contains(usage, setting+" ") {
		t.Errorf("the usage does not name %s", setting)
	}
	for value, says := range map[string]string{
		"https://www.example":                                    "value 1" + no,
		"https://www.example=":                                   "value 1" + no,
		"https://www.example=parked":                             "value 1" + no,
		"http://www.example=main":                                "value 1" + no,
		"https://www.example/path=main":                          "value 1" + no,
		"https://www.example=main,www.example=ended":             "value 2" + no,
		"HTTPS://SERVER.EXAMPLE:443=main":                        "value 1 is the address in SATELLE_SERVER_BASE_URL",
		"https://old.example:443=ended":                          "value 1 is also in SATELLE_SERVER_FORMER_URLS",
		"https://www.example=main https://WWW.example:443=ended": "value 2 repeats an address",
		"https://api.example=ended https://api.example=ended":    "value 2 repeats an address",
		",": "it holds no address",
	} {
		t.Setenv(setting, value)
		if err := opened(t); err == nil || err.Error() != setting+": "+says {
			t.Errorf("with %q the server says %v, and not %q", value, err, says)
		}
	}
	for value, answers := range map[string]map[string]int{
		" ": {"https://www.example": http.StatusOK, "https://api.example": http.StatusOK},
		"https://www.example=main,https://API.example:443=ended https://api.example:8443=ended": {
			"https://www.example": http.StatusFound, "https://api.example": http.StatusGone, "https://api.example:8443": http.StatusGone, "https://server.example": http.StatusOK,
		},
	} {
		t.Setenv(setting, value)
		work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(io.Discard, "", 0)})
		if err != nil {
			t.Errorf("with %q the server does not start: %v", value, err)
			continue
		}
		for address, status := range answers {
			answer, asks := httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, address+"/", nil)
			work.Handler.ServeHTTP(answer, asks)
			if answer.Code != status || work.Elsewhere(asks.Host) != (status != http.StatusOK) {
				t.Errorf("with %q a page at %s is answered %d, and not %d, and its health is left to the work: %t", value, address, answer.Code, status, work.Elsewhere(asks.Host))
			}
		}
		work.Close()
	}
}
