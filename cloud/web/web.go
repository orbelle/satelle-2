package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/oidc"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/post"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	signInPath   = "/auth/login"
	callbackPath = "/auth/callback"
	signOutPath  = "/auth/logout"
	readerPath   = "/auth/key"
	checkPath    = "/auth/check"
	devicePath   = "/device"
	eventsPath   = "/events"
	keysPath     = "/keys"
	settingsPath = "/settings"
	clientsPath  = "/clients"
	changePath   = "/clients/change"
	replayPath   = "/replay"

	flowLife = 10 * time.Minute
	every    = 1
	letters  = "BCDFGHJKLMNPQRSTVWXZ"
	small    = 16 << 10
	written  = 1 << 20
)

type Config struct {
	Base      string
	Former    []string
	Leads     []string
	Ended     []string
	Hub       string
	Namespace string
	Email     string
	Principal string
	Version   string
	Mail      *post.Office
	Slack     *slack.Carrier
	GitHub    *github.App
	Contents  *blob.Store
	Fills     time.Duration
	Still     bool
}

var errNoPage = cloud.Refuse(http.StatusNotFound, "There is no such page.")

type web struct {
	Config
	*service.Service
	provider *oidc.RP
	store    *store.Server
	reader   cloud.Reader
	pages    *pages.Pages
	limits   limits
	turns    turns
	sends    turns
	uploads  chan struct{}
	drops    chan struct{}
	holding  waits
	over     context.Context
	stop     context.CancelFunc
	made     map[string]leaf
	starting sync.Mutex
	replays  sync.WaitGroup
}

type Site struct {
	http.Handler
	web *web
}

func (s Site) Round(ctx context.Context) error { return s.web.fills(ctx) }

func (s Site) Run(ctx context.Context) {
	var clearing sync.WaitGroup
	if s.web.Contents != nil {
		clearing.Go(func() { s.web.clears(ctx) })
	}
	if !s.web.Still {
		clearing.Go(func() {
			unnamed := time.Time{}
			for once := time.NewTicker(cmp.Or(s.web.Fills, fillEach)); ; {
				if time.Since(unnamed) > unnameEach {
					unnamed = time.Now()
					if err := s.web.unnames(ctx); err != nil && ctx.Err() == nil {
						s.web.Log.Printf("the names of files of the release before cannot be taken away: %v", err)
					}
				}
				if err := s.web.fills(ctx); err != nil && ctx.Err() == nil {
					s.web.Log.Printf("the live rows of a factory cannot be filled: %v", err)
				}
				select {
				case <-ctx.Done():
					once.Stop()
					return
				case <-once.C:
				}
			}
		})
		clearing.Go(func() {
			once := time.NewTicker(cmp.Or(s.web.Fills, fillEach))
			defer once.Stop()
			for {
				if err := s.web.forgets(ctx); err != nil && ctx.Err() == nil {
					s.web.Log.Printf("the records of sessions whose time is over cannot be deleted: %v", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-once.C:
				}
			}
		})
	}
	<-ctx.Done()
	s.web.starting.Lock()
	s.web.stop()
	s.web.starting.Unlock()
	clearing.Wait()
	s.web.replays.Wait()
}

func New(c Config, provider *oidc.RP, s *service.Service, held *store.Server) Site {
	w := &web{Config: c, Service: s, provider: provider, store: held, reader: held, limits: limits{of: map[int64]*bucket{}}, turns: newTurns(atWork, atWait), sends: newTurns(sending, toSend), uploads: make(chan struct{}, uploading), drops: make(chan struct{}, dropping), holding: waits{of: map[int64]int{}}}
	w.over, w.stop = context.WithCancel(context.Background())
	w.pages = w.newPages()
	w.made = w.newPublic()
	mux := http.NewServeMux()
	at := func(kind, pattern string, next http.Handler) {
		mux.HandleFunc(pattern, func(out http.ResponseWriter, r *http.Request) {
			service.Mark(r.Context(), kind)
			next.ServeHTTP(out, r)
		})
	}
	shows := func(kind, pattern string, do service.Do) { at(kind, pattern, w.turns.gate(w.Handle(do, w.fault))) }
	page := func(pattern string, do service.Do) { shows(service.KindPage, pattern, do) }
	client := func(pattern string, do service.Do) { at(service.KindMCP, pattern, w.turns.gate(w.Machine(do))) }
	machine := func(pattern string, do service.Do) { at(service.KindMachine, pattern, w.Machine(do)) }
	shows(service.KindService, "/", func(http.ResponseWriter, *http.Request) error {
		return errNoPage
	})
	for path := range w.made {
		pattern := "GET " + path
		if path == homePath {
			pattern += "{$}"
		}
		shows(service.KindPublic, pattern, w.public(path))
	}
	at(service.KindPublic, "GET "+aboutPath, http.RedirectHandler(homePath, http.StatusMovedPermanently))
	at(service.KindPublic, "GET "+robotsPath, plain("text/plain; charset=utf-8", w.robots()))
	at(service.KindPublic, "GET "+sitemapPath, plain("application/xml; charset=utf-8", w.sitemap()))
	at(service.KindPublic, "GET "+feedPath, plain("application/atom+xml; charset=utf-8", w.feed()))
	page("GET "+signInPath, w.signIn)
	page("GET "+callbackPath, w.callback)
	page("GET "+readerPath, w.askReaderKey)
	page("POST "+readerPath, w.readerSignIn())
	page("POST "+checkPath, w.checkSignIn())
	page("POST "+signOutPath, w.signedIn(w.signOut))
	page("GET "+devicePath, w.signedIn(w.device))
	page("POST "+devicePath, w.signedIn(w.decide))
	page("GET "+settingsPath, w.signedIn(w.settings))
	page("GET "+keysPath, w.signedIn(w.settings))
	page("POST "+keysPath, w.signedIn(w.revokeKey))
	page("GET "+cloud.LogzPath, w.signedIn(w.logz))
	page("GET "+replayPath, w.signedIn(w.replayable))
	page("POST "+replayPath, w.signedIn(w.replay))
	page("GET "+clientsPath, w.signedIn(w.clients))
	page("POST "+clientsPath, w.signedIn(w.endClient))
	page("GET "+changePath, w.signedIn(w.askChange))
	page("POST "+changePath, w.signedIn(w.letChange))
	shows(service.KindMCP, "GET "+authorizePath, w.brief(w.signedIn(w.authorize)))
	shows(service.KindMCP, "POST "+authorizePath, w.signedIn(w.allow))
	if w.Mail != nil {
		page("GET "+mailPath, w.signedIn(w.mail))
		page("POST "+mailPath, w.signedIn(w.changeMail))
		at(service.KindService, "POST "+cloud.HookPath, w.Machine(w.hook))
	}
	page("GET "+cloud.InvitationPath+"{secret}", w.signedIn(w.invitation))
	page("POST "+cloud.InvitationPath+"{secret}", w.signedIn(w.accept))
	factory := w.signedIn(w.factory)
	page("GET "+pages.Root, factory)
	page("POST "+pages.Root, factory)
	page("POST "+pages.Root+"{factory}/acts/{act}", w.signedInBy(w.withFiles, w.factory))
	page("GET "+pages.Root+"{factory}/acts/{act}/"+pages.AtFiles+"/{n}", w.attachment)
	page("GET "+eventsPath, w.signedIn(w.events))
	at(service.KindPage, "GET "+assets.Prefix, assets.Handler())
	machine("/v1/", func(http.ResponseWriter, *http.Request) error {
		return cloud.Refuse(http.StatusNotFound, "the server has nothing here")
	})
	for _, path := range cloud.HubPaths {
		machine(path, func(http.ResponseWriter, *http.Request) error {
			return cloud.Refuse(http.StatusMisdirectedRequest, "the work of a machine is done at %s, and not here: update satelle on this machine", w.Hub)
		})
	}
	machine("GET "+cloud.AddressPath, func(out http.ResponseWriter, _ *http.Request) error {
		service.Write(out, http.StatusOK, cloud.Address{Hub: w.Hub})
		return nil
	})
	machine("GET "+cloud.ServicesPath, w.services)
	machine("POST "+cloud.DevicePath, w.ask)
	machine("POST "+cloud.TokenPath, w.redeem)
	machine("POST "+cloud.RevokePath, w.revoke)
	machine("GET "+cloud.KeysPath, w.credential(w.listKeys))
	machine("POST "+cloud.KeysPath, w.credential(w.askKey))
	machine("GET "+cloud.KeyPath, w.credential(w.keyMade))
	machine("POST "+cloud.KeyRevokePath, w.credential(w.dropKey))
	machine("POST "+cloud.ChallengePath, w.challenge)
	machine("POST "+cloud.KeyTokenPath, w.redeemKey)
	machine("POST "+cloud.GitTokenPath, w.gitToken)
	machine("POST "+cloud.GitHubPath, w.gitHub)
	machine("POST "+cloud.InvitationsPath, w.invitations)
	at(service.KindMachine, "POST "+cloud.RequestsPath, w.turns.gate(w.Machine(w.keyed(engine.RightAsk, w.post))))
	at(service.KindMachine, "GET "+cloud.RequestsPath+"/{request}", w.turns.gate(w.Machine(w.keyed(engine.RightFollow, w.became))))
	at(service.KindMachine, "GET "+cloud.ItemsPath+"{item}", w.turns.gate(w.Machine(w.item)))
	if w.Slack != nil {
		at(service.KindSlack, "POST "+cloud.SlackEventsPath, w.turns.gate(w.Machine(w.hears)))
		shows(service.KindSlack, "GET "+cloud.SlackConnectedPath, w.signedIn(w.slackConnected))
	}
	if w.GitHub != nil {
		page("GET "+cloud.GitHubConnectedPath, w.signedIn(w.githubConnected))
		if w.GitHub.WebhookSecret != "" {
			at(service.KindService, "POST "+cloud.GitHubHookPath, w.Machine(w.issues))
		}
	}
	client("GET "+resourcePath, w.resource)
	client("GET "+resourcePath+mcpPath, w.resource)
	client("GET "+issuerPath, w.issuer)
	client("POST "+registerPath, w.register)
	client("POST "+tokenPath, w.token)
	client(mcpPath, w.mcp())
	return Site{w.parked(w.moved(w.past(mux))), w}
}

func among(addresses []string, address string) bool {
	return slices.Contains(addresses, strings.TrimSuffix(address, ":443"))
}

func secured(name string) string { return "https://" + strings.ToLower(name) }

func (w *web) former(address string) bool { return among(w.Former, address) }

func (w *web) own(server string) bool { return server == w.Base || w.former(server) }

func (w *web) moved(next http.Handler) http.Handler {
	if len(w.Former) == 0 {
		return next
	}
	return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		reads := r.Method == http.MethodGet || r.Method == http.MethodHead
		called := strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == mcpPath || strings.HasPrefix(r.URL.Path, "/.well-known/")
		if reads && !called && w.former(secured(r.Host)) {
			http.Redirect(out, r, w.Base+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		next.ServeHTTP(out, r)
	})
}

func (w *web) secure() bool { return strings.HasPrefix(w.Base, "https:") }

func (w *web) cookie(name string) string {
	if w.secure() {
		return "__Host-satelle-" + name
	}
	return "satelle-" + name
}

func (w *web) set(out http.ResponseWriter, name, value string, life time.Duration) {
	c := &http.Cookie{Name: w.cookie(name), Value: value, Path: "/", MaxAge: int(life.Seconds()), HttpOnly: true, Secure: w.secure(), SameSite: http.SameSiteLaxMode}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(out, c)
}

func (w *web) get(r *http.Request, name string) string {
	if c, err := r.Cookie(w.cookie(name)); err == nil {
		return c.Value
	}
	return ""
}

func derived(secret, use string) string {
	sum := sha256.Sum256([]byte(use + " " + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func local(to string) string {
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") ||
		strings.ContainsFunc(to, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return pages.Root
	}
	return to
}

type session struct {
	store.Account
	secret  string
	reader  bool
	check   bool
	client  store.Client
	service store.Service
	files   []received
	since   time.Time
}

func (s session) as(factory string) store.Account {
	a := s.Account
	a.Principal = cmp.Or(s.In(factory).Name, a.Principal)
	return a
}

func (s session) maker(factory string) string {
	return cmp.Or(s.client.Name, "An AI client") + " for " + s.as(factory).Principal
}

func (s session) form() string { return derived(s.secret, "form") }

func (w *web) session(r *http.Request) (session, error) {
	return w.opened(r.Context(), w.get(r, "session"), visits(r))
}

func (w *web) opened(ctx context.Context, secret, factory string) (session, error) {
	if secret == "" {
		return session{}, cloud.ErrNotFound
	}
	if secret, reader := strings.CutPrefix(secret, readerMark); reader {
		account, err := w.store.Reading(ctx, secret)
		return session{Account: account, secret: secret, reader: true}, err
	}
	if secret, check := strings.CutPrefix(secret, cloud.CheckMark); check {
		account, err := w.store.Checking(ctx, secret)
		return session{Account: account, secret: secret, reader: true, check: true}, err
	}
	account, err := w.store.Visits(ctx, secret, factory)
	return session{Account: account, secret: secret}, err
}

func (w *web) form(out http.ResponseWriter, r *http.Request, s *session) (done func(), err error) {
	most := int64(small)
	if strings.HasPrefix(r.URL.Path, pages.Root) {
		most = written
	}
	r.Body = http.MaxBytesReader(out, r.Body, most)
	var large *http.MaxBytesError
	if errors.As(r.ParseForm(), &large) {
		return nil, tooLong(most)
	}
	if !same(r.PostFormValue("form"), s.form()) {
		return nil, errForm
	}
	return func() {}, nil
}

func (w *web) signedIn(do func(http.ResponseWriter, *http.Request, session) error) service.Do {
	return w.signedInBy(w.form, do)
}

func (w *web) signedInBy(read func(http.ResponseWriter, *http.Request, *session) (func(), error), do func(http.ResponseWriter, *http.Request, session) error) service.Do {
	return func(out http.ResponseWriter, r *http.Request) error {
		s, err := w.session(r)
		if errors.Is(err, cloud.ErrNotFound) {
			to := pages.Root
			if r.Method == http.MethodGet {
				to = r.URL.RequestURI()
			}
			http.Redirect(out, r, signInPath+"?"+url.Values{"to": {to}}.Encode(), http.StatusSeeOther)
			return nil
		}
		if err != nil {
			return err
		}
		if s.reader && !reads(r) {
			return errOnlyReads
		}
		if r.Method == http.MethodPost {
			done, err := read(out, r, &s)
			if err != nil {
				return err
			}
			defer done()
		}
		return do(out, r, s)
	}
}

func (w *web) signIn(out http.ResponseWriter, r *http.Request) error {
	p, err := w.provider.Discover(r.Context())
	if err != nil {
		return err
	}
	flow := store.Secret()
	challenge := sha256.Sum256([]byte(derived(flow, "verifier")))
	to := base64.RawURLEncoding.EncodeToString([]byte(local(r.URL.Query().Get("to"))))
	w.set(out, "flow", flow+"."+strconv.FormatInt(time.Now().Unix(), 10)+"."+to, flowLife)
	at, err := url.Parse(p.AuthorizationEndpoint)
	if err != nil {
		return err
	}
	q := at.Query()
	for name, value := range map[string]string{
		"response_type": "code", "client_id": w.provider.ClientID, "redirect_uri": w.Base + callbackPath, "scope": "openid email profile",
		"state": derived(flow, "state"), "nonce": derived(flow, "nonce"), "max_age": "0", "prompt": "login",
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(name, value)
	}
	at.RawQuery = q.Encode()
	http.Redirect(out, r, at.String(), http.StatusSeeOther)
	return nil
}

func (w *web) callback(out http.ResponseWriter, r *http.Request) error {
	held := strings.Split(w.get(r, "flow"), ".")
	w.set(out, "flow", "", 0)
	q := r.URL.Query()
	if len(held) != 3 || !same(q.Get("state"), derived(held[0], "state")) {
		return cloud.Refuse(http.StatusBadRequest, "This sign-in was not started in this browser, or it took too long. Sign in again.")
	}
	flow := held[0]
	seconds, err := strconv.ParseInt(held[1], 10, 64)
	began := time.Unix(seconds, 0)
	if err != nil || time.Since(began) > flowLife {
		return cloud.Refuse(http.StatusBadRequest, "The sign-in took too long. Sign in again.")
	}
	to, _ := base64.RawURLEncoding.DecodeString(held[2])
	failed := func(err error) error {
		w.Log.Printf("a sign-in failed: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusBadGateway, "The sign-in service did not confirm who you are. Sign in again.")
	}
	p, err := w.provider.Discover(r.Context())
	if err != nil {
		return failed(err)
	}
	if iss := q["iss"]; len(iss) > 1 || len(iss) == 1 && iss[0] != p.Issuer || len(iss) == 0 && p.IssParameter {
		return failed(errors.New("the answer names another issuer"))
	}
	if q.Get("code") == "" {
		return failed(errors.New("the answer holds no code"))
	}
	raw, err := w.provider.Exchange(r.Context(), q.Get("code"), derived(flow, "verifier"), w.Base+callbackPath)
	if err != nil {
		return failed(err)
	}
	who, err := w.provider.Verify(r.Context(), raw, derived(flow, "nonce"), began)
	if err != nil {
		return failed(err)
	}
	var secret string
	err = cloud.ErrNotFound
	if who.Verified() {
		secret, err = w.store.SignIn(r.Context(), who.Subject, who.Email)
	}
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusForbidden, "You are signed in as %s, and only the owner of this server and whoever a factory has invited or taken in may use it.", cmp.Or(who.Email, "a person without an email"))
	}
	if err != nil {
		return err
	}
	w.set(out, "session", secret, store.SessionLife)
	http.Redirect(out, r, local(string(to)), http.StatusSeeOther)
	return nil
}

func (w *web) signOut(out http.ResponseWriter, r *http.Request, s session) error {
	if err := w.store.SignOut(r.Context(), s.secret); err != nil {
		return err
	}
	w.set(out, "session", "", 0)
	http.Redirect(out, r, homePath, http.StatusSeeOther)
	return nil
}

func (w *web) events(out http.ResponseWriter, r *http.Request, s session) error {
	q := r.URL.Query()
	after, err := strconv.ParseUint(cmp.Or(q.Get("after"), "0"), 10, 63)
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "What comes after \"after\" is not the number of an event.")
	}
	err = cloud.ErrNotFound
	var events []ledger.Event
	if s.In(q.Get("factory")).May(engine.RightSee) {
		events, err = w.reader.Events(r.Context(), s.ID, q.Get("factory"), after)
	}
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "There is no such factory.")
	}
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, events)
	return nil
}

func shown(name string) bool {
	return name != "" && len(name) <= 255 && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}

func word(raw string) string {
	return strings.Map(func(r rune) rune {
		if r = unicode.ToUpper(r); strings.ContainsRune(letters, r) {
			return r
		}
		return -1
	}, raw)
}

func newWord() string {
	b := make([]byte, 0, 8)
	for one := make([]byte, 1); len(b) < cap(b); {
		if rand.Read(one); int(one[0]) < 256/len(letters)*len(letters) {
			b = append(b, letters[int(one[0])%len(letters)])
		}
	}
	return string(b)
}

func (w *web) device(out http.ResponseWriter, _ *http.Request, s session) error {
	return w.show(out, http.StatusOK, view{Page: "device", Session: &s})
}

func (w *web) decide(out http.ResponseWriter, r *http.Request, s session) error {
	v := view{Page: "confirm", Session: &s, Word: word(r.PostFormValue("user_code"))}
	var err error
	switch decision := r.PostFormValue("decision"); decision {
	case "":
		var signed string
		v.Machine, signed, err = w.store.Asking(r.Context(), v.Word)
		v.AsDevice = signed == cloud.ByDevice
		if errors.Is(err, cloud.ErrNotFound) {
			v.Key, v.Machine, err = w.store.AskingKey(r.Context(), v.Word, s.ID)
		}
	case "approve", "deny":
		v.Page, v.Approved = "decided", decision == "approve"
		v.Machine, err = w.store.Decide(r.Context(), v.Word, s.ID, v.Approved)
		if errors.Is(err, cloud.ErrNotFound) {
			v.Key, v.Machine, err = w.store.DecideKey(r.Context(), v.Word, s.ID, v.Approved)
		}
	default:
		return cloud.Refuse(http.StatusBadRequest, "The answer is neither approve nor deny.")
	}
	if errors.Is(err, store.ErrName) {
		return cloud.Refuse(http.StatusConflict, "You have a key with that name already.")
	}
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "No machine waits with that code. Codes are good for %d minutes.", int(store.DeviceLife.Minutes()))
	}
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, v)
}

func (w *web) ask(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.Asked
	if err := service.Read(out, r, small, &asked); err != nil {
		return err
	}
	if !shown(asked.Machine) {
		return cloud.Refuse(http.StatusBadRequest, "the machine has no name that can be shown")
	}
	signed := cloud.ByPerson
	if asked.Device {
		signed = cloud.ByDevice
	}
	code, word := store.Secret(), newWord()
	if err := w.store.Ask(r.Context(), code, word, asked.Machine, signed); err != nil {
		return err
	}
	service.Write(out, http.StatusOK, w.waits(code, word))
	return nil
}

func (w *web) waits(code, word string) cloud.Device {
	return cloud.Device{Code: code, Word: word[:4] + "-" + word[4:], Address: w.Base + devicePath, Every: every}
}

func (w *web) redeem(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.Redeem
	if err := service.Read(out, r, small, &asked); err != nil {
		return err
	}
	token, principal, err := w.store.Redeem(r.Context(), asked.Code, asked.Replaces)
	switch {
	case errors.Is(err, store.ErrWaiting):
		return cloud.Refuse(http.StatusTooEarly, "%v", err)
	case errors.Is(err, store.ErrRefused):
		return cloud.Refuse(http.StatusForbidden, "%v", err)
	case errors.Is(err, store.ErrGone):
		return cloud.Refuse(http.StatusGone, "%v", err)
	case err != nil:
		return err
	}
	service.Write(out, http.StatusOK, cloud.Credential{Token: token, Principal: principal, Hub: w.Hub})
	return nil
}

func (w *web) revoke(out http.ResponseWriter, r *http.Request) error {
	if err := w.store.Revoke(r.Context(), service.Bearer(r)); err != nil {
		return err
	}
	out.WriteHeader(http.StatusNoContent)
	return nil
}
