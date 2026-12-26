package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	farLogin   = "FAR_LOGIN"
	otherLogin = "OTHER_LOGIN"
	loginValue = "the-login-of-far-2718"
)

var staying = strings.Replace(passed, `idle = "4s"`, `idle = "1h"`, 1)

func fails(result string) string {
	return "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":true,\"result\":\"'\"" + result + "\"'\"}'\nexit 1\n"
}

func signsInWith(name, variable string) string {
	return "[agents." + name + "]\nprogram = \"claude\"\nmodel = \"far-" + name + "\"\nfamily = \"" + name + "\"\nlimit = \"5m\"\nsign_in = [\"" + variable + "\"]\n"
}

func (s *site) keyed(agents string, flows map[string]string) *fleet {
	s.t.Helper()
	all := map[string]string{"small.toml": twoSteps, "rules.toml": seen, "../" + agentsFile: agents, "../skills/do.md": "Do it.\n"}
	for name, text := range flows {
		all[name] = text
	}
	return s.fleet(1, staying+somebody, all, farScripts())
}

func (m *member) remoteOf(id string) engine.RemoteRun {
	all := m.remotesNow()
	return all[slices.IndexFunc(all, func(r engine.RemoteRun) bool { return r.ID == id })]
}

func (m *member) startsFar() (id string) {
	m.t.Helper()
	id, err := m.StartRemote("far", ann)
	must(m.t, err)
	return id
}

func (m *member) joins(id string) {
	m.t.Helper()
	m.until("the remote has joined", func() bool { return !m.remoteOf(id).Joined.IsZero() })
}

func (m *member) refusedFor(id, secret string, want ...string) {
	m.t.Helper()
	m.until("the remote has ended", func() bool { return !m.remoteOf(id).Ended.IsZero() })
	r := m.remoteOf(id)
	if !r.Failed || !r.Joined.IsZero() || len(r.Took) != 0 {
		m.t.Errorf("it joined, was given work or has not failed: %+v", r)
	}
	now, err := m.Status(m.t.Context())
	must(m.t, err)
	events, err := json.Marshal(m.events0())
	must(m.t, err)
	for where, text := range map[string]string{"the ledger": string(events), "status": now.Remotes.Names[0].String()} {
		for _, part := range want {
			if !strings.Contains(text, quoted(part)) {
				m.t.Errorf("%s does not say %q: %s", where, part, r.Why)
			}
		}
		if strings.Contains(text, secret) {
			m.t.Errorf("%s holds the value of the key", where)
		}
	}
	m.Book.View(func(_ engine.Applied, state engine.State) {
		if n := state.Failures["far"].Row; n != 1 {
			m.t.Errorf("it counts %d times for `tries`", n)
		}
	})
}

func TestAComingRemoteIsEndedForARefusedKeyAndJoinsOnlyWhenNoneWaits(t *testing.T) {
	t.Parallel()
	offers := func(l *later, serves bool, o offer) {
		o.Remote = "rem_1"
		text, err := json.Marshal(o)
		must(t, err)
		l.hosts = []cloud.Host{{ID: 5, Serves: serves, Offer: text}}
	}
	l := newLater(t, nil)
	r := l.runs("rem_1", time.Second, nil)
	offers(l, true, offer{})
	l.decides("its keys are still being tried")
	for _, serves := range []bool{true, false} {
		offers(l, serves, offer{KeyRefused: "K was refused by claude"})
		if d := l.decides("a key was refused", "end rem_1 failed"); len(d) == 1 && d[0].ending.Reason != "K was refused by claude" {
			t.Errorf("it is ended because %s", d[0].ending.Reason)
		}
	}
	offers(l, true, offer{Items: 1, KeyWaits: "K was neither"})
	l.decides("a key was neither accepted nor refused")
	r.Started = l.now.Add(-5 * time.Minute)
	if d := l.decides("that lasts for `silent`", "end rem_1 failed"); len(d) == 1 && d[0].ending.Reason != "it was not ready for work in 5m0s: K was neither" {
		t.Errorf("it is ended because %s", d[0].ending.Reason)
	}
	r.Started = l.now
	offers(l, true, offer{Items: 1})
	l.decides("each key was accepted", "join rem_1")
	r.Host, r.Joined = "host 5", l.now
	offers(l, true, offer{Items: 1, KeyRefused: "K was refused by claude"})
	l.decides("a key is refused after it has joined")
}

func (m *member) offered() (o offer, err error) {
	err = json.Unmarshal(m.offer(m.t.Context()), &o)
	return o, err
}

func TestARemoteGetsNoWorkWhileAKeyIsNeitherAcceptedNorRefused(t *testing.T) {
	t.Setenv(farLogin, loginValue)
	fl := newSite(t, cloudtest.Migrated(t)).keyed(signsInWith("coder", farLogin), nil)
	runsAs(t, "far-coder", fails("API Error: 500"))
	a := fl.hosts[0]
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	a.raise("sto_2")
	r := a.firstRemote("is started", func(engine.RemoteRun) bool { return true })
	answer := filepath.Join(fl.stage, "answer")
	runsAs(t, "far-coder", "until test -e "+answer+"; do sleep 0.05; done\n"+fails("API Error: 500"))
	b := fl.comesAs(r.ID)
	b.until("it has room, and its first checks go on", func() bool { return b.able.offer(nil).Items != 0 })
	a.until("the prime hears from it", func() bool {
		return slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { return h.Serves && h.Remote() == r.ID })
	})
	if o, err := b.offered(); err != nil || o.Items != 0 || o.KeyWaits != "" || !a.remoteOf(r.ID).Joined.IsZero() {
		t.Errorf("it offers to work before its key was tried: %+v %v", o, err)
	}
	write(t, answer, "")
	a.until("the prime hears that a key waits", func() bool {
		return slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool {
			o, _ := offered(h)
			return h.Serves && o.Items == 0 && strings.Contains(o.KeyWaits, farLogin) && strings.Contains(o.KeyWaits, "API Error: 500")
		})
	})
	if r = a.remotesNow()[0]; !r.Comes() || a.runs("sto_2") != "" {
		t.Errorf("it is no longer coming, or it works: %+v", r)
	}
	runsAs(t, "far-coder", "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	b.able.forget(agentOf("coder"))
	a.joins(r.ID)
	a.until("it works", func() bool { return a.runs("sto_2") == "host 2" })
	write(t, filepath.Join(fl.stage, "open-sto_2"), "")
	a.until("the story ends", func() bool { return a.ended("sto_2") })
}

func TestARemoteWhoseKeyForTheServerIsRefusedIsNotStarted(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, farAway)
	a := fl.hosts[0]
	b := s.SignIn(a.server, cloudtest.Ann)
	revoked, other, good := a.newKey(b, "revoked", "trial", true), a.newKey(b, "other", "elsewhere", true), a.newKey(b, "good", "trial", true)
	at, err := client.SignedIn(a.server)
	must(t, err)
	must(t, at.RevokeKey(t.Context(), "revoked"))
	from, err := url.Parse(a.server)
	must(t, err)
	for what, c := range map[string]struct{ key, by string }{
		"revoked":             {revoked, "satelle-server at " + from.Host},
		"for another factory": {other, "for the factory elsewhere only"},
	} {
		write(t, filepath.Join(fl.stage, "key"), c.key)
		id := a.startsFar()
		a.refusedFor(id, c.key, "it was not started: the sign-in to the server was refused: ", c.by)
		if n := fl.calls("start", "rem_"); n != 0 {
			t.Fatalf("with a key that is %s the start ran %d times", what, n)
		}
	}
	write(t, filepath.Join(fl.stage, "key"), good)
	id := a.startsFar()
	a.until("with a good key it is started", func() bool { return fl.calls("start", id) == 1 })
	if left := column(t, s.Owner, "SELECT machine FROM cloud.credentials WHERE key IS NOT NULL"); len(left) != 0 {
		t.Errorf("%d sign-ins of the trial are left", len(left))
	}
}

const keepsPass = "env > $stage/env-$SATELLE_REMOTE.part\nmv $stage/env-$SATELLE_REMOTE.part $stage/env-$SATELLE_REMOTE\ntouch $stage/there-$SATELLE_REMOTE\n"

func (fl *fleet) passOf(id string) string {
	fl.t.Helper()
	fl.hosts[0].until("its start has a pass", func() bool { return exists(filepath.Join(fl.stage, "there-"+id)) })
	return passIn(fl.t, read(fl.t, fl.stage, "env-"+id))
}

func TestARemoteWhosePassIsRefusedIsEndedAtItsNextCheck(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.far(1, passed, "far-start", keepsPass)
	a := fl.hosts[0]
	for what, hands := range map[string]func(id, pass string) (status int){
		"too old": func(id, pass string) int {
			cloudtest.Exec(t, s.Owner, "UPDATE cloud.passes SET expires = clock_timestamp()")
			_, status := a.trades(pass, id)
			return status
		},
		"used": func(id, pass string) int {
			if _, status := a.trades(pass, id); status != http.StatusOK {
				t.Fatalf("the pass is answered %d", status)
			}
			_, status := a.trades(pass, id)
			return status
		},
		"damaged": func(id, pass string) int {
			_, status := a.trades(pass[1:], id)
			return status
		},
	} {
		id := a.startsFar()
		pass := fl.passOf(id)
		if status := hands(id, pass); status != http.StatusForbidden {
			t.Fatalf("a pass that is %s is answered %d", what, status)
		}
		at, err := client.SignedIn(a.server)
		must(t, err)
		a.refusedFor(id, pass, "the sign-in to the server was refused by "+strings.TrimPrefix(at.Server, "http://"))
	}
}

func askingHost(t *testing.T, dir, token string, asks func(path string) bool) string {
	t.Helper()
	address, _ := gitHost(t, dir)
	to, err := url.Parse(address)
	must(t, err)
	forward := httputil.NewSingleHostReverseProxy(to)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, given, _ := r.BasicAuth(); asks(r.URL.Path) && given != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func givesToken(t *testing.T, token string) {
	t.Helper()
	t.Setenv(gitToken, token)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "credential.helper")
	t.Setenv("GIT_CONFIG_VALUE_0", `!f() { test "$1" != get || printf 'username=x\npassword=%s\n' "$SATELLE_GIT_TOKEN"; }; f`)
}

func TestARemoteWhoseGitTokenIsRefusedIsEndedBeforeItHasTheFactory(t *testing.T) {
	const wrong = "the-wrong-token-1414"
	for what, whole := range map[string]bool{"the factory": true, "only the repository": false} {
		t.Run(what, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			s := newSite(t, cloudtest.Migrated(t))
			fl := s.far(1, passed, "far-start", keepsPass)
			a := fl.hosts[0]
			dir := filepath.Dir(fl.bare)
			git(t, a.Root, "clone", "--quiet", "--bare", a.Root, filepath.Join(dir, "factory.git"))
			address := askingHost(t, dir, "the-right-token", func(path string) bool { return whole || strings.HasPrefix(path, "/child.git/") })
			givesToken(t, wrong)
			t.Setenv("SATELLE_FACTORY_URL", address+"/factory.git")
			id := a.startsFar()
			pass := fl.passOf(id)
			if whole {
				root := filepath.Join(t.TempDir(), "factory")
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() {
					done <- Start{Server: s.member(newSmall(t), false).server, Pass: pass, Remote: id, From: address + "/factory.git", Root: root}.Prepare(ctx, func(string) {})
				}()
				defer func() { cancel(); <-done }()
				a.refusedFor(id, wrong, gitToken+" was refused by "+strings.TrimPrefix(address, "http://"))
				if exists(root) {
					t.Error("it has the factory")
				}
				return
			}
			fl.comesFrom(id, address+"/child.git", true)
			a.refusedFor(id, wrong, gitToken+" was refused by "+strings.TrimPrefix(address, "http://"))
		})
	}
}

func (m *member) givesUp(b *member, id string) {
	m.t.Helper()
	b.stop()
	must(m.t, m.StopRemote(id, "", ann))
	m.until("it has ended", func() bool { return !m.remoteOf(id).Ended.IsZero() })
}

func TestARemoteJoinsWithoutAKeyThatItWasNotGivenAndWithATokenThatOnlyReads(t *testing.T) {
	runsAs(t, "far-coder", fails("Invalid API key"))
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.keyed(signsInWith("coder", farLogin), map[string]string{
		"judged.toml": strings.NewReplacer("\"small\"\nstart", "\"judged\"\nstart", "pass =", "gates = [\"liked\"]\npass =").Replace(oneStep),
		"writes.toml": strings.NewReplacer("\"small\"\nstart", "\"writes\"\nstart", "pass =", "writes = [\"**\"]\npass =").Replace(oneStep),
		"rules.toml":  "[gates.liked]\nagents = [\"coder\"]\nreview = \"do\"\n" + seen,
	})
	a := fl.hosts[0]
	address, refuse := gitHost(t, filepath.Dir(fl.bare))
	push := "git-receive-pack"
	refuse.Store(&push)
	givesToken(t, "a-token-that-reads")
	t.Setenv("SATELLE_FACTORY_URL", address+"/factory.git")
	a.raise("sto_1")
	a.until("the prime works", a.started("sto_1"))
	id := a.startsFar()
	b := fl.comesFrom(id, address+"/child.git", true)
	a.joins(id)
	raises := func(id, flow string) {
		must(t, a.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: flow}, ann))
	}
	raises("sto_judged", "judged")
	a.waits("sto_judged", "it has not got agent coder: ", "Invalid API key")
	if who := a.startedBy("sto_judged"); !slices.Equal(who, []string{"host 2"}) {
		t.Errorf("its command was done by %v, or its gate was given to one of them", who)
	}
	raises("sto_writes", "writes")
	a.lists("sto_writes", func(s Status) []Line { return s.Places }, "it only reads")
	if a.runs("sto_writes") != "" || !a.remoteOf(id).Ending.IsZero() {
		t.Errorf("it was given work that it cannot do, or is ended: %+v", a.remoteOf(id))
	}
	a.givesUp(b, id)

	t.Setenv(farLogin, loginValue)
	id = a.startsFar()
	fl.comesFrom(id, address+"/child.git", true)
	a.refusedFor(id, loginValue, farLogin+" was refused by claude, for agent coder: ", "Invalid API key")
}

func TestARemoteWhoseAgentIsAtItsLimitJoins(t *testing.T) {
	t.Setenv(farLogin, loginValue)
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.keyed(signsInWith("coder", farLogin)+signsInWith("other", otherLogin)+"fallback = \"coder\"\n", nil)
	runsAs(t, "far-coder", fails("You've hit your 5-hour limit, please log in to raise it"))
	runsAs(t, "far-other", fails("Invalid API key $"+otherLogin))
	a := fl.hosts[0]
	id := a.startsFar()
	b := fl.comesAs(id)
	a.joins(id)
	if o := b.able.offer(nil); o.KeyRefused != "" || o.KeyWaits != "" {
		t.Errorf("the limit counts against its key: %+v", o)
	}
	a.givesUp(b, id)

	const second = "the-login-of-the-other-1732"
	t.Setenv(otherLogin, second)
	id = a.startsFar()
	fl.comesAs(id)
	a.refusedFor(id, second, otherLogin+" was refused by claude, for agent other: ", "Invalid API key "+hidden)
	if why := a.remoteOf(id).Why; strings.Contains(why, farLogin) {
		t.Errorf("the agent at its limit is blamed: %s", why)
	}
}
