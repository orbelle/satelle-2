package githubtest

import (
	"cmp"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/github"
)

const (
	ID           = "4242"
	Slug         = "satelle-app"
	ClientID     = "Iv1.standin"
	ClientSecret = "github-client-secret-1"

	Away    = "away"
	Silent  = "silent"
	Garbled = "garbled"
	Narrow  = "narrow"
)

type Repository struct {
	ID   int64
	Name string
}

type installation struct {
	owner        string
	people       []string
	suspended    bool
	repositories []Repository
}

type grant struct {
	person       string
	installation int64
	repositories []int64
	permissions  map[string]string
	ends         time.Time
}

type code struct{ person, redirect string }

type GitHub struct {
	*httptest.Server
	PrivateKey string

	t             testing.TB
	key           *rsa.PrivateKey
	mu            sync.Mutex
	person        string
	installations map[int64]*installation
	codes         map[string]code
	grants        map[string]grant
	issued        []string
	fault         string
	shut          chan struct{}
}

func New(t testing.TB) *GitHub {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &GitHub{t: t, key: key, installations: map[int64]*installation{}, codes: map[string]code{}, grants: map[string]grant{}, shut: make(chan struct{}),
		PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login/oauth/authorize", g.authorize)
	mux.HandleFunc("GET /apps/"+Slug+"/installations/new", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "Install the App") })
	mux.HandleFunc("POST /login/oauth/access_token", g.exchange)
	mux.HandleFunc("GET /user/installations", g.reached)
	mux.HandleFunc("GET /app/installations/{id}", g.look)
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", g.give)
	mux.HandleFunc("GET /installation/repositories", g.list)
	g.Server = httptest.NewServer(g.faulty(mux))
	t.Cleanup(func() {
		close(g.shut)
		g.Close()
	})
	return g
}

func (g *GitHub) App() *github.App {
	g.t.Helper()
	a, err := github.New(github.App{URL: g.URL, API: g.URL, ID: ID, Slug: Slug, ClientID: ClientID, ClientSecret: ClientSecret}, g.PrivateKey)
	if err != nil {
		g.t.Fatal(err)
	}
	return a
}

func (g *GitHub) Installs(id int64, owner string, people []string, repositories ...Repository) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.installations[id] = &installation{owner: owner, people: people, repositories: repositories}
}

func (g *GitHub) Uninstalls(id int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.installations, id)
}

func (g *GitHub) Suspends(id int64, suspended bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.installations[id].suspended = suspended
}

func (g *GitHub) SignsIn(person string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.person = person
}

func (g *GitHub) Fails(how string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fault = how
}

func (g *GitHub) Code(redirect string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.newCode(redirect)
}

func (g *GitHub) newCode(redirect string) string {
	word := "code-" + rand.Text()
	g.codes[word] = code{g.person, redirect}
	g.issued = append(g.issued, word)
	return word
}

func (g *GitHub) Secrets() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(g.PrivateKey), "\n")
	return append([]string{ClientSecret, lines[1], lines[len(lines)-2]}, g.issued...)
}

func (g *GitHub) Given(token string) (repositories []int64, permissions map[string]string, ends time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	of := g.grants[token]
	return of.repositories, of.permissions, of.ends
}

func (g *GitHub) EndsTokens() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for token, of := range g.grants {
		of.ends = time.Now()
		g.grants[token] = of
	}
}

func (g *GitHub) faulty(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		fault := g.fault
		g.mu.Unlock()
		switch fault {
		case Away:
			body, _ := io.ReadAll(r.Body)
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintf(w, "%s %s", r.Header.Get("Authorization"), body)
		case Garbled:
			body, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "<p>%s %s", r.Header.Get("Authorization"), body)
		case Silent:
			select {
			case <-r.Context().Done():
			case <-g.shut:
			}
		default:
			g.mu.Lock()
			defer g.mu.Unlock()
			next.ServeHTTP(w, r)
		}
	})
}

func says(w http.ResponseWriter, status int, what any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(what)
}

func refuses(w http.ResponseWriter, status int) {
	says(w, status, map[string]string{"message": http.StatusText(status)})
}

func (g *GitHub) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != ClientID || q.Get("state") == "" || q.Get("redirect_uri") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {g.newCode(q.Get("redirect_uri"))}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
}

func (g *GitHub) token(kind string, of grant) string {
	token := kind + rand.Text()
	g.grants[token] = of
	g.issued = append(g.issued, token)
	return token
}

func (g *GitHub) exchange(w http.ResponseWriter, r *http.Request) {
	word := r.PostFormValue("code")
	held, known := g.codes[word]
	delete(g.codes, word)
	if !known || held.redirect != r.PostFormValue("redirect_uri") || r.PostFormValue("client_id") != ClientID || r.PostFormValue("client_secret") != ClientSecret {
		says(w, http.StatusOK, map[string]string{"error": "bad_verification_code", "error_description": "The code " + word + " is not good."})
		return
	}
	says(w, http.StatusOK, map[string]string{"access_token": g.token("ghu_", grant{person: held.person}), "token_type": "bearer"})
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func part[T any](w http.ResponseWriter, r *http.Request, name string, all []T) {
	size, _ := strconv.Atoi(cmp.Or(r.URL.Query().Get("per_page"), "30"))
	page, _ := strconv.Atoi(cmp.Or(r.URL.Query().Get("page"), "1"))
	size = min(max(size, 1), 100)
	from := min((max(page, 1)-1)*size, len(all))
	to := min(from+size, len(all))
	if to < len(all) {
		w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?per_page=%d&page=%d>; rel="next"`, r.Host, r.URL.Path, size, page+1))
	}
	says(w, http.StatusOK, map[string]any{"total_count": len(all), name: all[from:to]})
}

func (g *GitHub) reached(w http.ResponseWriter, r *http.Request) {
	of := g.grants[bearer(r)]
	if of.person == "" {
		refuses(w, http.StatusUnauthorized)
		return
	}
	var ids []int64
	for id, i := range g.installations {
		if slices.Contains(i.people, of.person) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	all := []map[string]any{}
	for _, id := range ids {
		all = append(all, g.shown(id))
	}
	part(w, r, "installations", all)
}

func (g *GitHub) shown(id int64) map[string]any {
	i := g.installations[id]
	said := map[string]any{"id": id, "account": map[string]string{"login": i.owner}, "suspended_at": nil}
	if i.suspended {
		said["suspended_at"] = "2026-12-22T01:02:03Z"
	}
	return said
}

func (g *GitHub) proven(r *http.Request) bool {
	parts := strings.Split(bearer(r), ".")
	if len(parts) != 3 {
		return false
	}
	g.issued = append(g.issued, bearer(r))
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var said struct {
		Issuer  string `json:"iss"`
		Issued  int64  `json:"iat"`
		Expires int64  `json:"exp"`
	}
	now := time.Now()
	return rsa.VerifyPKCS1v15(&g.key.PublicKey, crypto.SHA256, sum[:], signature) == nil && json.Unmarshal(claims, &said) == nil &&
		said.Issuer == ID && said.Issued <= now.Unix() && said.Expires > now.Unix() && said.Expires <= now.Add(10*time.Minute).Unix()
}

func (g *GitHub) asked(w http.ResponseWriter, r *http.Request) (id int64, i *installation) {
	if !g.proven(r) {
		refuses(w, http.StatusUnauthorized)
		return 0, nil
	}
	id, _ = strconv.ParseInt(r.PathValue("id"), 10, 64)
	if i = g.installations[id]; i == nil {
		refuses(w, http.StatusNotFound)
	}
	return id, i
}

func (g *GitHub) look(w http.ResponseWriter, r *http.Request) {
	if id, i := g.asked(w, r); i != nil {
		says(w, http.StatusOK, g.shown(id))
	}
}

func (g *GitHub) give(w http.ResponseWriter, r *http.Request) {
	id, i := g.asked(w, r)
	if i == nil {
		return
	}
	var said struct {
		Repositories []int64 `json:"repository_ids"`
		Permissions  map[string]string
	}
	err := json.NewDecoder(r.Body).Decode(&said)
	reads := maps.Equal(said.Permissions, map[string]string{"metadata": "read"}) && said.Repositories == nil
	writes := maps.Equal(said.Permissions, map[string]string{"contents": "write"}) && len(said.Repositories) != 0
	if err != nil || !reads && !writes {
		g.t.Errorf("the server asks for a token that may do more than read names, or write to named repositories: %v for %v", said.Permissions, said.Repositories)
	}
	if i.suspended {
		refuses(w, http.StatusForbidden)
		return
	}
	outside := func(id int64) bool {
		return !slices.ContainsFunc(i.repositories, func(r Repository) bool { return r.ID == id })
	}
	if slices.ContainsFunc(said.Repositories, outside) || writes && g.fault == Narrow {
		says(w, http.StatusUnprocessableEntity, map[string]string{"message": "Refused for " + r.Header.Get("Authorization")})
		return
	}
	said.Permissions["metadata"] = "read"
	ends := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	token := g.token("ghs_", grant{installation: id, repositories: said.Repositories, permissions: said.Permissions, ends: ends})
	says(w, http.StatusCreated, map[string]any{"token": token, "expires_at": ends, "permissions": said.Permissions})
}

func (g *GitHub) list(w http.ResponseWriter, r *http.Request) {
	i := g.installations[g.grants[bearer(r)].installation]
	if i == nil || i.suspended {
		refuses(w, http.StatusUnauthorized)
		return
	}
	all := []map[string]any{}
	for _, one := range i.repositories {
		_, name, _ := strings.Cut(one.Name, "/")
		all = append(all, map[string]any{"id": one.ID, "name": name, "full_name": one.Name})
	}
	part(w, r, "repositories", all)
}
