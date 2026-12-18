package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/orbelle/satelle/v2/factory"
)

// ErrAwaitingOwner is what every /v1 route but seed and init answers (503)
// while a sign-in hub's empty volume awaits its owner (SPEC 17.3).
var ErrAwaitingOwner = errors.New("awaiting owner")

// ErrNotPendingOwner is a valid bearer of any account but the pending owner
// at the seed or init endpoints (403).
var ErrNotPendingOwner = errors.New("only the pending owner may seed or init this hub")

// InitPath is the endpoint that starts a blank ledger on an empty volume.
const InitPath = "/v1/init"

// InitRequest is the body of POST /v1/init.
type InitRequest struct {
	Name string `json:"name,omitempty"` // the factory's name; "factory" when empty
}

// Claim serves the /v1 of a sign-in hub (satelle-server) on an empty volume
// awaiting its owner (SPEC 17.3). Every route but seed and init answers 503
// awaiting owner. Seed (GET /v1/seed, POST /v1/seed/sha256:...) and init
// (POST /v1/init) answer 401 without a valid bearer and 403 to any account
// but the pending owner, the account the owner settings bound. No seed
// token exists. Once a seed or init publishes authority/, Claim serves
// Next, and it never reopens: a later seed or init reaches Next, which
// knows no such endpoint.
type Claim struct {
	dir   string
	auth  Authenticator
	owner func() (string, error)
	files bool
	next  Server
	mu    sync.Mutex
	ready atomic.Bool
	// create initialises the ledger in a store instead of on the volume
	// (InStore).
	create   func(name, owner string) (Position, error)
	unseeded *Server
}

var ErrUnseededOnVolume = errors.New("the volume holds a ledger never seeded: seed with satelle hub seed URL --replace-unseeded, which archives it on the volume")

// ErrSeedIntoStore is a seed sent to a hub whose ledger lives in a
// database: a seed is imported into the database by the ledger import, not
// unpacked onto the volume.
var ErrSeedIntoStore = errors.New("this hub keeps its ledger in Postgres: a seed is not unpacked onto its volume; import the ledger into the database instead")

// InStore makes POST /v1/init create the ledger in f's store (satelle-server
// with SATELLE_SERVER_DATABASE_URL) with create, after which Claim serves f;
// a seed is refused (ErrSeedIntoStore).
func (c *Claim) InStore(f *factory.Factory, create func(name, owner string) (Position, error)) {
	c.next.Factory = f
	c.create = create
}

// NewClaim checks that dir is an empty volume (auth/ ignored) and returns
// its handler. auth maps a bearer to a principal; owner returns the pending
// owner's principal, or "" while none is bound; tokenFiles lets a seed
// carry token files (satelle-server --token-files). next serves the ledger at
// dir/authority once it exists.
func NewClaim(dir string, auth Authenticator, owner func() (string, error), tokenFiles bool, next Server) (*Claim, error) {
	if auth == nil || owner == nil {
		return nil, errors.New("claim needs an authenticator and the pending owner")
	}
	if err := Empty(dir); err != nil {
		return nil, err
	}
	return claimOf(dir, auth, owner, tokenFiles, next), nil
}

func NewUnseededClaim(dir string, auth Authenticator, owner func() (string, error), tokenFiles bool, next, unseeded Server) (*Claim, error) {
	if auth == nil || owner == nil {
		return nil, errors.New("claim needs an authenticator and the pending owner")
	}
	if unseeded.Factory == nil || unseeded.Blank == nil || unseeded.Blank.Publish == nil {
		return nil, errors.New("a claim over unseeded work needs the volume's ledger and its publish")
	}
	if unseeded.Auth == nil {
		unseeded.Auth = auth
	}
	c := claimOf(dir, auth, owner, tokenFiles, next)
	c.unseeded = &unseeded
	return c, nil
}

func claimOf(dir string, auth Authenticator, owner func() (string, error), tokenFiles bool, next Server) *Claim {
	next.Factory = &factory.Factory{Dir: filepath.Join(dir, "authority")}
	if next.Auth == nil {
		next.Auth = auth
	}
	return &Claim{dir: dir, auth: auth, owner: owner, files: tokenFiles, next: next}
}

// Ready reports whether the volume has been seeded or initialised.
func (c *Claim) Ready() bool { return c.ready.Load() }

// Factory is the ledger the volume holds once Ready.
func (c *Claim) Factory() *factory.Factory { return c.next.Factory }

func (c *Claim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if c.ready.Load() {
		c.next.ServeHTTP(w, r)
		return
	}
	reply := Reply{Protocol: Protocol}
	send := func(status int, msg string) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Satelle-Protocol", strconv.Itoa(Protocol))
		w.Header().Set("Content-Type", "application/json")
		reply.Error = msg
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(reply)
	}
	replaceUnseeded := c.unseeded != nil && r.Method == "POST" && strings.HasPrefix(r.URL.Path, ReplaceUnseededPath)
	replaceBlank := c.unseeded != nil && r.Method == "POST" && strings.HasPrefix(r.URL.Path, ReplaceBlankPath)
	sum, seedPost := strings.CutPrefix(r.URL.Path, "/v1/seed/")
	seedPost = seedPost && r.Method == "POST" && !replaceUnseeded && !replaceBlank
	seedGet := r.Method == "GET" && r.URL.Path == "/v1/seed"
	doInit := r.Method == "POST" && r.URL.Path == InitPath
	doInfo := r.Method == "GET" && r.URL.Path == InfoPath
	if !seedPost && !seedGet && !doInit && !doInfo && !replaceUnseeded && !replaceBlank {
		send(http.StatusServiceUnavailable, ErrAwaitingOwner.Error())
		return
	}
	if doInfo && len(r.Header.Values("Authorization")) == 0 {
		reply.Info = c.info("")
		reply.Info.Detail, reply.Info.Unseeded = "", nil
		send(http.StatusOK, "")
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(r.Header.Values("Authorization")) != 1 {
		send(http.StatusUnauthorized, ErrUnauthenticated.Error())
		return
	}
	actor, credential, scope, err := authenticate(c.auth, token)
	if scope != nil || credential == KindLease || errors.Is(err, ErrScoped) {
		send(http.StatusForbidden, ErrScoped.Error())
		return
	}
	if errors.Is(err, ErrNotMember) {
		send(http.StatusForbidden, ErrNotPendingOwner.Error())
		return
	}
	if err != nil || actor == "" {
		send(http.StatusUnauthorized, ErrUnauthenticated.Error())
		return
	}
	owner, err := c.owner()
	if err != nil {
		send(http.StatusServiceUnavailable, "cannot read the pending owner")
		return
	}
	if owner == "" || actor != owner {
		send(http.StatusForbidden, ErrNotPendingOwner.Error())
		return
	}
	if r.Header.Get("Satelle-Protocol") != strconv.Itoa(Protocol) {
		send(http.StatusBadRequest, "seed protocol mismatch")
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ready.Load() {
		c.next.ServeHTTP(w, r)
		return
	}
	reply.Principal = actor
	grant := seedGrant(c.auth, token)
	switch {
	case doInfo:
		reply.Info = c.info(owner)
		reply.Info.Credential, reply.Info.Grant = credential, grant
		send(http.StatusOK, "")
		return
	case replaceUnseeded || replaceBlank:
		replace := c.unseeded.replaceUnseeded
		if replaceBlank {
			replace = c.unseeded.replaceBlank
		}
		if status, message := replace(w, r, actor, credential, grant, &reply); status != http.StatusOK {
			send(status, message)
			return
		}
	case c.unseeded != nil && doInit:
		send(http.StatusConflict, ErrUnseededOnVolume.Error())
		return
	case credential == KindDevice && (seedGet || seedPost) && !grant.SeedsAsOwner(credential):
		send(http.StatusForbidden, SeedCredentialRefusal(ErrNotPendingOwner, credential, grant))
		return
	case c.create != nil && (seedGet || seedPost):
		send(http.StatusConflict, ErrSeedIntoStore.Error())
		return
	case seedGet:
		send(http.StatusOK, "")
		return
	case seedPost:
		if !factory.ValidBlobDigest(sum) {
			send(http.StatusNotFound, "expected a seed archive")
			return
		}
		reply.Position, err = importSeed(c.dir, sum, http.MaxBytesReader(w, r.Body, maxSeed), seedRules{Owner: owner, TokenFiles: c.files})
	default:
		var req InitRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if err := dec.Decode(&req); err != nil {
			send(http.StatusBadRequest, "expected {\"name\": NAME}")
			return
		}
		if c.create != nil {
			var name string
			if name, err = factoryName(req.Name); err == nil {
				reply.Position, err = c.create(name, owner)
			}
		} else {
			reply.Position, err = initVolume(c.dir, req.Name, owner)
		}
	}
	if err != nil {
		send(http.StatusConflict, err.Error())
		return
	}
	c.ready.Store(true)
	send(http.StatusOK, "")
}

// factoryName is the name an init request gives, "factory" when empty.
func factoryName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "factory"
	}
	if len(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New("invalid factory name")
	}
	return name, nil
}

// initVolume starts a blank schema 3 ledger on the empty volume dir whose
// owner is principal, a person with roles owner, operator and intake (as
// satelle init records its owner), publishing it as authority/ at once.
func initVolume(dir, name, principal string) (Position, error) {
	var zero Position
	name, err := factoryName(name)
	if err != nil {
		return zero, err
	}
	if err := Empty(dir); err != nil {
		return zero, err
	}
	tmp, err := os.MkdirTemp(dir, ".incoming-seed-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(tmp)
	f, err := factory.InitOwned(tmp, name, factory.Owner{Name: principal})
	if err != nil {
		return zero, fmt.Errorf("init: %w", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		return zero, err
	}
	if err := publish(dir, tmp); err != nil {
		return zero, err
	}
	return At(s), nil
}

func (c *Claim) info(owner string) *HubInfo {
	if c.unseeded != nil {
		if s, err := c.unseeded.Factory.Snapshot(); err == nil {
			return c.unseeded.info(s, owner)
		}
	}
	in := c.next.info(nil, owner)
	if c.create == nil {
		in.Features = append(in.Features, FeatureSeed)
	}
	return in
}
