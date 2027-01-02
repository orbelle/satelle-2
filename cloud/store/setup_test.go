package store_test

import (
	"bytes"
	"io"
	"log"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const (
	shape = `SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || coalesce(column_default, '')
		FROM information_schema.columns WHERE table_schema = 'cloud' UNION ALL SELECT indexdef FROM pg_indexes WHERE schemaname = 'cloud' ORDER BY 1`
	written = `SELECT 'schema ' || xmin FROM pg_namespace WHERE nspname = 'cloud'
		UNION ALL SELECT relname || ' ' || xmin FROM pg_class WHERE relnamespace = 'cloud'::regnamespace
		UNION ALL SELECT attrelid::regclass || '.' || attname || ' ' || a.xmin FROM pg_attribute a JOIN pg_class c ON c.oid = attrelid WHERE relnamespace = 'cloud'::regnamespace
		UNION ALL SELECT 'version ' || xmin FROM cloud.version UNION ALL SELECT 'account ' || xmin FROM cloud.accounts
		UNION ALL SELECT rolname || ' ' || xmin FROM pg_authid WHERE starts_with(rolname, current_database()) ORDER BY 1`
	owners = `SELECT DISTINCT pg_get_userbyid(o) FROM (SELECT nspowner AS o FROM pg_namespace WHERE nspname = 'cloud'
		UNION ALL SELECT relowner FROM pg_class WHERE relnamespace = 'cloud'::regnamespace) s`
	rights = `SELECT 'cloud ' || a.privilege_type FROM pg_namespace n, aclexplode(n.nspacl) a WHERE n.nspname = 'cloud' AND a.grantee = $1::regrole
		UNION ALL SELECT c.relname || ' ' || a.privilege_type FROM pg_class c, aclexplode(c.relacl) a WHERE c.relnamespace = 'cloud'::regnamespace AND a.grantee = $1::regrole
		UNION ALL SELECT c.relname || '.' || t.attname || ' ' || a.privilege_type FROM pg_class c JOIN pg_attribute t ON t.attrelid = c.oid, aclexplode(t.attacl) a
			WHERE c.relnamespace = 'cloud'::regnamespace AND a.grantee = $1::regrole`
)

func role(t *testing.T, d cloudtest.Database, name, with string) (login, address string) {
	t.Helper()
	login = d.ServerRole + "_" + name
	cloudtest.Exec(t, d.Owner, "CREATE ROLE "+login+" "+with+" PASSWORD '"+cloudtest.Password+"'")
	u, err := url.Parse(d.Server)
	must(t, err)
	u.User = url.UserPassword(login, cloudtest.Password)
	return login, u.String()
}

func started(t *testing.T, s store.Setup) (string, error) {
	t.Helper()
	var said bytes.Buffer
	server, err := store.OpenServer(t.Context(), s, nil, log.New(&said, "", 0))
	if err == nil {
		_, err := server.Known(t.Context())
		must(t, err)
		server.Close()
	}
	for _, secret := range []string{cloudtest.Password, "another-password", "SCRAM", "example.com", "127.0.0.1"} {
		if strings.Contains(said.String(), secret) || err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("AC7: %s is in what the server says: %s %v", secret, said.String(), err)
		}
	}
	return said.String(), err
}

func made(t *testing.T, d cloudtest.Database, version, by string) (oldServer string) {
	t.Helper()
	text, err := os.ReadFile("../cloudtest/" + version + ".sql")
	must(t, err)
	oldServer, address := role(t, d, "old", "LOGIN")
	cloudtest.Exec(t, d.Owner, "CREATE ROLE "+d.HubRole+" LOGIN PASSWORD '"+cloudtest.Password+"'")
	cloudtest.Exec(t, by, strings.NewReplacer("SERVER_ROLE", oldServer, "HUB_ROLE", d.HubRole).Replace(string(text)))
	return address
}

func ready(t *testing.T, address string) error {
	t.Helper()
	hub, err := store.OpenHub(t.Context(), address, nil)
	must(t, err)
	defer hub.Close()
	_, err = hub.Known(t.Context())
	return err
}

func TestAC1AC6TheServerMakesTheSameOfAnEmptyDatabaseAndOfThoseOfV234AndV235(t *testing.T) {
	t.Parallel()
	var shapes [][]string
	for _, c := range []struct{ version, before string }{{"", "0"}, {"v2.3.4", "1"}, {"v2.3.5", "2"}} {
		d := cloudtest.Empty(t)
		var oldServer string
		if c.version != "" {
			former, address := role(t, d, "former", "LOGIN")
			cloudtest.Exec(t, d.Owner, "GRANT CREATE ON DATABASE "+strings.TrimSuffix(d.ServerRole, "_server")+" TO "+former, "GRANT "+former+" TO "+d.ServerRole)
			oldServer = made(t, d, c.version, address)
			cloudtest.Exec(t, d.Owner, "GRANT "+d.HubRole+" TO "+d.ServerRole+" WITH ADMIN OPTION")
		}
		said, err := started(t, d.Setup(cloudtest.Ann))
		must(t, err)
		if want := "was at version " + c.before + " and is at version 50, after "; !strings.Contains(said, want) || strings.Count(said, "\n") != 1 {
			t.Errorf("AC7: on %q the server says %q", c.version, said)
		}
		conn := connect(t, d.Owner)
		shapes = append(shapes, column(t, conn, shape))
		if got := column(t, conn, owners); !slices.Equal(got, []string{d.ServerRole}) {
			t.Errorf("AC1: on %q the schema belongs to %q", c.version, got)
		}
		before := column(t, conn, written)
		if _, err := started(t, d.Setup(cloudtest.Ann)); err != nil || !slices.Equal(column(t, conn, written), before) {
			t.Errorf("AC1: on %q a second start changed what was up to date: %v", c.version, err)
		}
		if err := ready(t, d.Hub); err != nil {
			t.Errorf("AC3: the hub on %q: %v", c.version, err)
		}
		if c.version == "" {
			continue
		}
		hub, err := store.OpenHub(t.Context(), d.Hub, nil)
		must(t, err)
		who, err := hub.Who(t.Context(), "the token of "+c.version)
		if err != nil || who.Account != 1 || who.Only != "" {
			t.Errorf("AC6: a sign-in that %s made is now %+v %v", c.version, who, err)
		}
		if _, err := hub.Head(t.Context(), who, "trial"); err != nil {
			t.Errorf("AC6: a factory that joined %s: %v", c.version, err)
		}
		hub.Close()
		if c.version == "v2.3.5" {
			if n := count(t, connect(t, oldServer), "SELECT count(*) FROM cloud.accounts a LEFT JOIN cloud.keys k ON k.account = a.id"); n != 1 {
				t.Errorf("AC4: the server of v2.3.5 reads %d accounts", n)
			}
		}
	}
	if !slices.Equal(shapes[0], shapes[1]) || !slices.Equal(shapes[0], shapes[2]) || !slices.ContainsFunc(shapes[0], func(c string) bool { return strings.HasPrefix(c, "keys.public ") }) {
		t.Errorf("AC6: an empty database becomes\n%q\nthat of v2.3.4\n%q\nand that of v2.3.5\n%q", shapes[0], shapes[1], shapes[2])
	}
}

func TestAC1SeveralServersStartAtOnce(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	var all sync.WaitGroup
	for range 3 {
		all.Go(func() {
			if _, err := started(t, d.Setup(cloudtest.Ann)); err != nil {
				t.Errorf("AC1: several servers at once: %v", err)
			}
		})
	}
	all.Wait()
	must(t, ready(t, d.Hub))
}

func TestAC2TheServerMakesTheLoginOfTheHubWhenItMay(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	conn := connect(t, d.Owner)
	hashed := func() string {
		return column(t, conn, "SELECT coalesce(rolpassword, '') FROM pg_authid WHERE rolname = $1", d.HubRole)[0]
	}
	s := d.Setup(cloudtest.Ann)
	_, err := started(t, s)
	must(t, err)
	must(t, ready(t, d.Hub))
	first := hashed()
	if !strings.HasPrefix(first, "SCRAM-SHA-256$4096:") {
		t.Error("AC2: the password is not kept as a SCRAM verifier")
	}
	s.HubPassword = "another-password"
	_, err = started(t, s)
	must(t, err)
	if hashed() == first || ready(t, d.Hub) == nil {
		t.Error("AC2: the password of the hub was not changed")
	}
	u, err := url.Parse(d.Hub)
	must(t, err)
	u.User = url.UserPassword(d.HubRole, s.HubPassword)
	must(t, ready(t, u.String()))
	cloudtest.Exec(t, d.Owner, "GRANT ALL ON cloud.accounts, cloud.events TO "+d.HubRole)
	_, err = started(t, s)
	must(t, err)
	got := column(t, conn, rights, d.HubRole)
	slices.Sort(got)
	if want := []string{"accounts.id SELECT", "accounts.principal SELECT", "acts SELECT", "acts.event UPDATE", "acts.handed UPDATE", "check_sessions.expires SELECT", "check_sessions.factory SELECT", "check_sessions.hash SELECT", "cloud USAGE", "copies DELETE", "copies INSERT", "copies SELECT", "copies UPDATE", "copy_lines DELETE", "copy_lines INSERT", "copy_lines SELECT", "credentials.account SELECT", "credentials.expires SELECT", "credentials.factory SELECT", "credentials.hash SELECT",
		"credentials.id SELECT", "credentials.key SELECT", "credentials.machine SELECT", "credentials.makes SELECT", "credentials.signed SELECT", "described INSERT", "described SELECT", "described UPDATE", "detached.act SELECT", "detached.factory SELECT", "detached.n SELECT", "detached.sha256 SELECT", "events INSERT", "events SELECT", "factories INSERT", "factories SELECT",
		"hosts INSERT", "hosts SELECT", "hosts UPDATE", "keys.id SELECT", "keys.unconfirmed SELECT", "keys.used SELECT", "keys.used UPDATE", "leases DELETE", "leases INSERT", "leases SELECT", "leases UPDATE", "letters INSERT", "live INSERT", "live SELECT", "live UPDATE", "live_events INSERT", "live_events SELECT", "live_items INSERT", "live_items SELECT", "live_items UPDATE", "live_revisions INSERT", "live_revisions SELECT", "live_revisions UPDATE",
		"live_schedules INSERT", "live_schedules SELECT", "live_schedules UPDATE", "live_sections INSERT", "live_sections SELECT", "live_sections UPDATE", "live_sets INSERT", "live_sets SELECT", "live_sets UPDATE", "live_strays INSERT", "live_strays SELECT", "live_strays UPDATE", "live_troubles INSERT", "live_troubles SELECT", "live_troubles UPDATE", "live_values DELETE", "live_values INSERT", "live_values SELECT", "live_values UPDATE", "mails SELECT", "mails UPDATE", "members SELECT", "orders DELETE", "orders INSERT", "orders SELECT", "orders UPDATE", "outgoing INSERT", "primes INSERT", "primes SELECT", "primes UPDATE", "session_records INSERT", "session_records SELECT", "session_records UPDATE", "version SELECT"}; !slices.Equal(got, want) {
		t.Errorf("AC2: the hub may %q", got)
	}

	maker, _ := role(t, d, "maker", "NOLOGIN CREATEROLE")
	switcher, address := role(t, d, "switcher", "LOGIN")
	other, _ := role(t, d, "other", "NOLOGIN")
	cloudtest.Exec(t, d.Owner, "GRANT "+maker+" TO "+switcher+" WITH INHERIT FALSE", "GRANT "+d.ServerRole+" TO "+switcher+" WITH SET FALSE",
		"GRANT CREATE ON DATABASE "+strings.TrimSuffix(d.ServerRole, "_server")+" TO "+switcher, "DROP ROLE "+other)
	s.Address, s.HubLogin = address, other
	said, err := started(t, s)
	if err != nil || strings.Contains(said, "right") {
		t.Fatalf("AC2: a login that may switch to one that makes logins: %v %s", err, said)
	}
	u.User = url.UserPassword(other, s.HubPassword)
	must(t, ready(t, u.String()))

	able, _ := role(t, d, "able", "NOLOGIN CREATEROLE")
	cloudtest.Exec(t, d.Owner, "GRANT "+able+" TO "+switcher+" WITH INHERIT FALSE")
	for _, with := range []string{"NOCREATEROLE", "CREATEROLE"} {
		cloudtest.Exec(t, d.Owner, "ALTER ROLE "+switcher+" "+with)
		s.HubPassword = "another-password of " + with
		if said, err := started(t, s); err != nil || strings.Contains(said, "right") {
			t.Errorf("AC2: a %s login that may switch to two that make logins, of which the second made that of the hub: %v %s", with, err, said)
		}
		u.User = url.UserPassword(other, s.HubPassword)
		must(t, ready(t, u.String()))
	}
}

func TestAC2TheServerStartsAndNamesTheRightThatIsMissing(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	cloudtest.Exec(t, d.Owner, "ALTER ROLE "+d.ServerRole+" NOCREATEROLE")
	s := d.Setup(cloudtest.Ann)
	said, err := started(t, s)
	if err != nil || strings.Count(said, "\n") != 2 || !strings.Contains(said, "has the right CREATEROLE") {
		t.Errorf("AC2: a login that may not make others: %v\n%s", err, said)
	}
	must(t, ready(t, d.Server))
	cloudtest.Exec(t, d.Owner, "CREATE ROLE "+d.HubRole+" LOGIN PASSWORD '"+cloudtest.Password+"'")
	if said, err := started(t, s); err != nil || strings.Contains(said, "right") {
		t.Errorf("AC2: a login that is there with its password: %v\n%s", err, said)
	}
	must(t, ready(t, d.Hub))
	cloudtest.Exec(t, d.Owner, "ALTER ROLE "+d.ServerRole+" CREATEROLE")
	s.HubPassword = "another-password"
	if said, err := started(t, s); err != nil || !strings.Contains(said, "has the right ADMIN on the login of the hub") {
		t.Errorf("AC2: the login of another: %v\n%s", err, said)
	}
	s.HubLogin = d.ServerRole
	if said, err := started(t, s); err != nil || strings.Contains(said, "right") {
		t.Errorf("AC3: the hub with the login of the server: %v\n%s", err, said)
	}
	must(t, ready(t, d.Server))
	s.HubLogin, s.HubPassword = "", ""
	_, err = started(t, s)
	must(t, err)
}

func TestAC3AHubThatStartsFirstNeedsNoRestart(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	defer hub.Close()
	if _, err := hub.Known(t.Context()); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("AC3: before the server the hub says %v", err)
	}
	if n := count(t, connect(t, d.Owner), "SELECT count(*) FROM pg_namespace WHERE nspname = 'cloud'"); n != 0 {
		t.Error("AC3: the hub made the schema")
	}
	d.Open(t, cloudtest.Ann, silent).Close()
	if _, err := hub.Known(t.Context()); err != nil {
		t.Errorf("AC3: after the server the hub says %v", err)
	}
}

func TestAC4AServiceWorksOnANewerSchemaWhenTheLowestVersionSaysSo(t *testing.T) {
	t.Parallel()
	d := cloudtest.Migrated(t)
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET version = 51, lowest = 50")
	cloudtest.Exec(t, d.Server, "CREATE TABLE cloud.later (id integer)", "GRANT SELECT ON cloud.later TO "+d.HubRole)
	if said, err := started(t, d.Setup(cloudtest.Ann)); err != nil || !strings.Contains(said, "was at version 51 and is at version 51") {
		t.Errorf("AC4: the release before, on a schema that it may use: %v %s", err, said)
	}
	must(t, ready(t, d.Hub))
	if got := column(t, connect(t, d.Owner), rights, d.HubRole); !slices.Contains(got, "later SELECT") {
		t.Errorf("AC4: an older server took from the newer hub a right: %q", got)
	}
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET lowest = 51")
	refused := func(name, want string) {
		t.Helper()
		if err := ready(t, d.Hub); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AC4: the hub, %s: %v", name, err)
		}
	}
	refused("on a schema that it may not use", "needs a program of version 51 or later")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET lowest = NULL")
	refused("on a later schema that names no lowest version", "needs a program of version 51 or later")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET version = 1, lowest = 1")
	refused("on a schema that is behind", "this program needs 50")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET version = 50", "ALTER TABLE cloud.version DROP COLUMN lowest")
	must(t, ready(t, d.Hub))
}

func TestAC7EachCheckThatFailsIsNamedWithWhatRepairsIt(t *testing.T) {
	t.Parallel()
	d := cloudtest.Migrated(t)
	at := func(change func(*url.URL)) string {
		u, err := url.Parse(d.Server)
		must(t, err)
		change(u)
		return u.String()
	}
	_, stranger := role(t, d, "stranger", "LOGIN")
	const reach, write, know = "the check that the database can be reached failed", "the check that the login may write in the schema cloud failed", "the check that the schema cloud is one that this program knows failed"
	refused := func(name, address, check, repair string) {
		t.Helper()
		s := d.Setup(cloudtest.Ann)
		s.Address = address
		said, err := started(t, s)
		if err == nil || said != "" || !strings.HasPrefix(err.Error(), check) || !strings.Contains(err.Error(), "to repair it, "+repair) || strings.Contains(err.Error(), "\n") {
			t.Errorf("AC7: %s: %v, and it logs %q", name, err, said)
		}
	}
	refused("no address", "nothing", reach, "give it the address")
	refused("nobody there", at(func(u *url.URL) { u.Host = "127.0.0.1:1" }), reach, "give it the address")
	refused("a wrong password", at(func(u *url.URL) { u.User = url.UserPassword(d.ServerRole, "another-password") }), reach, "give it the address")
	refused("a wrong database", at(func(u *url.URL) { u.Path = "/none" }), reach, "give it the address")
	refused("a login with no rights", stranger, write, "give it the login that owns")
	refused("a database that takes no writes", at(func(u *url.URL) {
		q := u.Query()
		q.Set("default_transaction_read_only", "on")
		u.RawQuery = q.Encode()
	}), write, "give it the login that owns")
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.version SET version = 51, lowest = 51")
	refused("a schema of later", d.Server, know, "deploy a satelle-server that knows it")
	empty := cloudtest.Empty(t)
	cloudtest.Exec(t, empty.Server, "CREATE SCHEMA cloud", "CREATE TABLE cloud.accounts (id integer)")
	d = empty
	refused("a schema of something else", empty.Server, know, "deploy a satelle-server that knows it")
}

func TestAC5TheOwnerInTheSettingsIsSuperAdminWhateverTheDatabaseHolds(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	bob := cloudtest.Person{Subject: "sub-bob", Email: "Bob@example.com", Principal: "ann"}
	server := d.Open(t, cloudtest.Ann, silent)
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	defer hub.Close()
	s := stage{d, server, hub}
	account, session := s.ann(t)
	token := s.token(t, account, "")
	key := s.key(t, account, "first", "")
	again := func(who cloudtest.Person) {
		t.Helper()
		s.server.Close()
		s.server = d.Open(t, who, log.New(io.Discard, "", 0))
	}
	defer func() { s.server.Close() }()
	mayAs := func(name, subject string) {
		t.Helper()
		email := cloudtest.Ann.Email
		if subject == bob.Subject {
			email = bob.Email
		}
		session, err := s.server.SignIn(t.Context(), subject, email)
		must(t, err)
		if who, err := s.server.Session(t.Context(), session); err != nil || who.ID != account || who.Principal != "ann" {
			t.Errorf("AC5: %s: %+v %v", name, who, err)
		}
	}
	again(cloudtest.Ann)
	if _, err := s.server.Session(t.Context(), session); err != nil {
		t.Errorf("AC5: a restart ended the session of the owner: %v", err)
	}
	mayAs("a new subject", "sub-new")
	mayAs("the first subject again", "sub-ann")
	for name, change := range map[string]string{
		"another principal":              "UPDATE cloud.accounts SET principal = 'x'",
		"another namespace":              "UPDATE cloud.accounts SET namespace = 'x', subject = 'y'",
		"another email":                  "UPDATE cloud.accounts SET email = 'x@example.com'",
		"another email and principal":    "UPDATE cloud.accounts SET email = 'x@example.com', principal = 'x'",
		"the principal at another":       "UPDATE cloud.accounts SET principal = 'x'; INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'z', 'z@example.com', 'ann')",
		"the subject at another account": "UPDATE cloud.accounts SET subject = 'x' WHERE email = 'ann@example.com'; INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-ann', 'y@example.com', 'y')",
	} {
		cloudtest.Exec(t, d.Owner, change)
		mayAs(name, "sub-ann")
		cloudtest.Exec(t, d.Owner, "DELETE FROM cloud.accounts WHERE email <> 'ann@example.com'", change)
		again(cloudtest.Ann)
		mayAs(name+" and a restart", "sub-ann")
		cloudtest.Exec(t, d.Owner, "DELETE FROM cloud.accounts WHERE email <> 'ann@example.com'")
	}

	_, session = s.ann(t)
	token = s.token(t, account, "")
	if _, err := hub.Who(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	earlier := s.server
	s.server = d.Open(t, bob, silent)
	defer earlier.Close()
	if _, err := s.server.Session(t.Context(), session); err == nil {
		t.Error("AC5: the session of the earlier owner goes on")
	}
	if _, err := hub.Who(t.Context(), token); err == nil {
		t.Error("AC5: the machines of the earlier owner go on")
	}
	value, err := s.server.Challenge(t.Context())
	must(t, err)
	if _, err := s.use(t, key, value, ""); err == nil {
		t.Error("AC5: a key of the earlier owner signs in")
	}
	mayAs("the owner that the settings now name", bob.Subject)
	late, err := earlier.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	must(t, err)
	if _, err := s.server.Session(t.Context(), late); err == nil {
		t.Error("AC5: a copy with the earlier settings signed the earlier owner in to the new one")
	}
	mayAs("the owner after that", bob.Subject)

	cloudtest.Exec(t, d.Owner, "TRUNCATE cloud.accounts CASCADE")
	again(cloudtest.Ann)
	session, err = s.server.SignIn(t.Context(), "sub-ann", cloudtest.Ann.Email)
	must(t, err)
	if who, err := s.server.Session(t.Context(), session); err != nil || who.Principal != "ann" {
		t.Errorf("AC5: a row that was removed: %+v %v", who, err)
	}
}
