package github

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	Site = "https://github.com"
	API  = "https://api.github.com"

	patience = 5 * time.Second
	answer   = 8 << 20
	whole    = 100
	skew     = time.Minute
	life     = 8 * time.Minute
)

type App struct {
	URL          string
	API          string
	ID           string
	Slug         string
	ClientID     string
	ClientSecret string

	WebhookSecret string

	key *rsa.PrivateKey
}

type Fault struct {
	Doing  string
	Status int
}

func (f Fault) Error() string {
	if f.Status == 0 {
		return "GitHub does not answer: " + f.Doing
	}
	return fmt.Sprintf("GitHub gives no answer that can be used, with status %d: %s", f.Status, f.Doing)
}

func (f Fault) Shown() string {
	if f.Status == 0 {
		return "GitHub does not answer"
	}
	return fmt.Sprintf("GitHub gives no answer that can be used, with status %d", f.Status)
}

var (
	number = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
	slug   = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	next   = regexp.MustCompile(`;\s*rel="next"`)
)

func New(a App, key string) (*App, error) {
	switch {
	case !number.MatchString(a.ID):
		return nil, errors.New("ID is not the number of an App")
	case !slug.MatchString(a.Slug):
		return nil, errors.New("SLUG is not the name of an App in its address: letters, digits and hyphens")
	}
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return nil, errors.New("PRIVATE_KEY is not a key in PEM, with its line breaks")
	}
	var err error
	if a.key, err = x509.ParsePKCS1PrivateKey(block.Bytes); err != nil {
		held, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		var ok bool
		if a.key, ok = held.(*rsa.PrivateKey); err != nil || !ok {
			return nil, errors.New("PRIVATE_KEY is not an RSA key")
		}
	}
	return &a, nil
}

func (a *App) SignIn(redirect, state string) string {
	return a.URL + "/login/oauth/authorize?" + url.Values{"client_id": {a.ClientID}, "redirect_uri": {redirect}, "state": {state}}.Encode()
}

func (a *App) Install(state string) string {
	return a.URL + "/apps/" + a.Slug + "/installations/new?" + url.Values{"state": {state}}.Encode()
}

type account struct{ Login string }

func (a *App) Reached(ctx context.Context, code, redirect string) (all []cloud.GitHubInstallation, err error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	const exchange = "exchange the code of a sign-in"
	var said struct {
		Token string `json:"access_token"`
	}
	form := url.Values{"client_id": {a.ClientID}, "client_secret": {a.ClientSecret}, "code": {code}, "redirect_uri": {redirect}}
	if _, err := call(ctx, exchange, http.MethodPost, a.URL+"/login/oauth/access_token", "", "application/x-www-form-urlencoded", form.Encode(), &said); err != nil {
		return nil, err
	}
	if said.Token == "" {
		return nil, Fault{exchange, http.StatusOK}
	}
	err = pages(ctx, "list the installations that a person reaches", a.API+"/user/installations", said.Token, func(page struct {
		Installations []struct {
			ID      int64
			Account account
		}
	}) {
		for _, i := range page.Installations {
			all = append(all, cloud.GitHubInstallation{ID: i.ID, Account: i.Account.Login})
		}
	})
	return all, err
}

type Standing struct {
	Account      string
	Gone         bool
	Suspended    bool
	Permissions  map[string]string
	Repositories []cloud.GitHubRepository
}

func (a *App) Look(ctx context.Context, installation int64) (s Standing, err error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	proof, err := a.proof(time.Now())
	if err != nil {
		return s, err
	}
	at := a.installation(installation)
	var said struct {
		Account     account
		Suspended   *time.Time `json:"suspended_at"`
		Permissions map[string]string
	}
	_, err = call(ctx, "read an installation", http.MethodGet, at, proof, "", "", &said)
	var fault Fault
	if errors.As(err, &fault) && fault.Status == http.StatusNotFound {
		return Standing{Gone: true}, nil
	}
	if err != nil {
		return s, err
	}
	s.Account, s.Suspended, s.Permissions = said.Account.Login, said.Suspended != nil, said.Permissions
	if s.Suspended {
		return s, nil
	}
	token, err := a.reader(ctx, installation, proof)
	if err != nil {
		return s, err
	}
	err = pages(ctx, "list the repositories of an installation", a.API+"/installation/repositories", token, func(page struct {
		Repositories []struct {
			ID   int64
			Name string `json:"full_name"`
		}
	}) {
		for _, r := range page.Repositories {
			s.Repositories = append(s.Repositories, cloud.GitHubRepository{ID: r.ID, Name: r.Name})
		}
	})
	return s, err
}

func (a *App) reader(ctx context.Context, installation int64, proof string) (string, error) {
	const give = "give a token that reads the names of the repositories"
	var given struct{ Token string }
	if _, err := call(ctx, give, http.MethodPost, a.installation(installation)+"/access_tokens", proof, "application/json", `{"permissions":{"metadata":"read"}}`, &given); err != nil {
		return "", err
	}
	if given.Token == "" {
		return "", Fault{give, http.StatusCreated}
	}
	return given.Token, nil
}

func (a *App) Writes(ctx context.Context, installation int64, repository, login string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	proof, err := a.proof(time.Now())
	if err != nil {
		return false, err
	}
	token, err := a.reader(ctx, installation, proof)
	if err != nil {
		return false, err
	}
	const tell = "tell what an account may do in a repository"
	owner, name, _ := strings.Cut(repository, "/")
	at := a.API + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/collaborators/" + url.PathEscape(login) + "/permission"
	var said struct{ Permission string }
	_, err = call(ctx, tell, http.MethodGet, at, token, "", "", &said)
	var fault Fault
	if errors.As(err, &fault) && fault.Status == http.StatusNotFound {
		return false, nil
	}
	if err == nil && said.Permission == "" {
		err = Fault{tell, http.StatusOK}
	}
	return said.Permission == "admin" || said.Permission == "write", err
}

func (a *App) Signed(h http.Header, body []byte) bool {
	if a.WebhookSecret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(a.WebhookSecret))
	mac.Write(body)
	return hmac.Equal([]byte(h.Get("X-Hub-Signature-256")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}

type Issue struct {
	Action       string
	Label        string
	Sender       string
	Installation int64
	Repository   cloud.GitHubRepository
	Title        string
	Text         string
	Address      string
	Writer       string
	Open         bool
	PullRequest  bool
}

func ReadIssue(body []byte) (i Issue, err error) {
	var said struct {
		Action       string
		Label        struct{ Name string }
		Sender       account
		Installation struct{ ID int64 }
		Repository   struct {
			ID   int64
			Name string `json:"full_name"`
		}
		Issue struct {
			Title       string
			Body        string
			State       string
			Address     string `json:"html_url"`
			User        account
			PullRequest json.RawMessage `json:"pull_request"`
		}
	}
	if err := json.Unmarshal(body, &said); err != nil {
		return i, err
	}
	of := said.Issue
	whole := func(text string) string { return strings.ReplaceAll(text, "\x00", "") }
	return Issue{Action: said.Action, Label: said.Label.Name, Sender: said.Sender.Login, Installation: said.Installation.ID,
		Repository: cloud.GitHubRepository{ID: said.Repository.ID, Name: said.Repository.Name},
		Title:      whole(of.Title), Text: whole(of.Body), Address: whole(of.Address), Writer: whole(of.User.Login),
		Open: of.State == "open", PullRequest: of.PullRequest != nil}, nil
}

func (a *App) Token(ctx context.Context, installation int64, repositories []int64, accepted map[string]string) (given cloud.GitToken, err error) {
	if len(repositories) == 0 {
		return given, errors.New("a token for git needs the repositories that it is for")
	}
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	at, err := url.Parse(a.URL)
	if err != nil {
		return given, err
	}
	proof, err := a.proof(time.Now())
	if err != nil {
		return given, err
	}
	rights := map[string]string{"contents": "write"}
	for _, right := range []string{"actions", "pull_requests", "statuses"} {
		if accepted[right] == "write" {
			rights[right] = "write"
		}
	}
	asked, err := json.Marshal(map[string]any{"repository_ids": repositories, "permissions": rights})
	if err != nil {
		return given, err
	}
	const give = "give a token that writes to named repositories"
	var said struct {
		Token string
		Ends  time.Time `json:"expires_at"`
	}
	if _, err := call(ctx, give, http.MethodPost, a.installation(installation)+"/access_tokens", proof, "application/json", string(asked), &said); err != nil {
		return given, err
	}
	if said.Token == "" || said.Ends.IsZero() {
		return given, Fault{give, http.StatusCreated}
	}
	return cloud.GitToken{Token: said.Token, Ends: said.Ends, Host: at.Host}, nil
}

func (a *App) installation(id int64) string {
	return a.API + "/app/installations/" + strconv.FormatInt(id, 10)
}

func (a *App) proof(now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"iat": now.Add(-skew).Unix(), "exp": now.Add(life).Unix(), "iss": a.ID})
	if err != nil {
		return "", err
	}
	text := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(text))
	signature, err := rsa.SignPKCS1v15(nil, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("the private key of the App cannot sign")
	}
	return text + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func pages[T any](ctx context.Context, doing, at, token string, each func(T)) error {
	for n := 1; ; n++ {
		var page T
		more, err := call(ctx, doing, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d", at, whole, n), token, "", "", &page)
		if err != nil {
			return err
		}
		if each(page); !more {
			return nil
		}
	}
}

func call(ctx context.Context, doing, method, at, token, kind, body string, into any) (more bool, err error) {
	r, err := http.NewRequestWithContext(ctx, method, at, strings.NewReader(body))
	if err != nil {
		return false, Fault{Doing: doing}
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", cloud.ServerName)
	r.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if kind != "" {
		r.Header.Set("Content-Type", kind)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return false, Fault{Doing: doing}
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(io.LimitReader(resp.Body, answer))
	if err != nil {
		return false, Fault{Doing: doing}
	}
	if resp.StatusCode/100 != 2 || json.Unmarshal(text, into) != nil {
		return false, Fault{doing, resp.StatusCode}
	}
	return next.MatchString(strings.Join(resp.Header.Values("Link"), ",")), nil
}
