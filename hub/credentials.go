package hub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/pelletier/go-toml/v2"
)

// Credential is one sign-in entry of hubs.toml (SPEC 17.3): the grant of
// one principal at one resource (<hub>/v1). Expires is the access token's;
// the refresh token rotates on every use.
type Credential struct {
	Resource     string    `toml:"resource"`
	Principal    string    `toml:"principal"`
	Kind         string    `toml:"kind"`           // person or device
	Host         string    `toml:"host,omitempty"` // a device grant's host label
	AccessToken  string    `toml:"access_token"`
	RefreshToken string    `toml:"refresh_token,omitempty"`
	Expires      time.Time `toml:"expires"`
}

// Grant kinds: a person's browser sign-in, and a device grant (satelle
// login --device) for an agent principal or a person's own.
const (
	KindPerson = "person"
	KindDevice = "device"
)

type credentialFile struct {
	Hub []Credential `toml:"hub"`
}

// ErrNotSignedIn is a resource hubs.toml holds no entry for.
var ErrNotSignedIn = errors.New("not signed in")

// CredentialsPath is $XDG_CONFIG_HOME/satelle/hubs.toml (~/.config when
// XDG_CONFIG_HOME is unset). It is not 1.x's credentials.toml, which a 1.x
// binary on the same machine also writes.
func CredentialsPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("hubs.toml: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "satelle", "hubs.toml"), nil
}

// HubURL normalises a hub URL: no trailing slash.
func HubURL(raw string) string { return strings.TrimRight(strings.TrimSpace(raw), "/") }

// ResourceOf is the resource a hub URL serves: <hub>/v1.
func ResourceOf(hubURL string) string { return HubURL(hubURL) + "/v1" }

// LoadCredentials reads hubs.toml; a missing file holds no entries.
func LoadCredentials() ([]Credential, error) {
	path, err := CredentialsPath()
	if err != nil {
		return nil, err
	}
	return readCredentials(path)
}

func readCredentials(path string) ([]Credential, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f credentialFile
	if err := toml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Hub, nil
}

// errUnchanged, returned by an edit, leaves hubs.toml as it is.
var errUnchanged = errors.New("hubs.toml unchanged")

// updateCredentials rewrites hubs.toml (mode 0600, by rename) under an
// exclusive lock on the sibling hubs.toml.lock, never on hubs.toml itself,
// which the rename replaces. An edit returning errUnchanged writes nothing.
func updateCredentials(edit func([]Credential) ([]Credential, error)) error {
	path, err := CredentialsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := hostfs.Lock(lock); err != nil {
		return err
	}
	all, err := readCredentials(path)
	if err != nil {
		return err
	}
	all, err = edit(all)
	if errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Resource != all[j].Resource {
			return all[i].Resource < all[j].Resource
		}
		return all[i].Principal < all[j].Principal
	})
	data, err := toml.Marshal(credentialFile{Hub: all})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".hubs-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Chmod(0o600), hostfs.Sync(tmp), tmp.Close()); err != nil {
		return err
	}
	if err := hostfs.Replace(tmp.Name(), path); err != nil {
		return err
	}
	return hostfs.SyncDir(dir)
}

// SaveCredential writes c's entry, replacing only the entry of the same
// (resource, principal); every other entry is left as it was.
func SaveCredential(c Credential) error {
	if c.Resource == "" || c.Principal == "" || c.AccessToken == "" {
		return errors.New("a credential needs a resource, a principal and a token")
	}
	return updateCredentials(func(all []Credential) ([]Credential, error) {
		out := all[:0]
		for _, e := range all {
			if e.Resource != c.Resource || e.Principal != c.Principal {
				out = append(out, e)
			}
		}
		return append(out, c), nil
	})
}

// RemoveCredential deletes the entry SelectCredential chooses for resource
// and principal, and returns it.
func RemoveCredential(resource, principal string) (Credential, error) {
	var removed Credential
	err := updateCredentials(func(all []Credential) ([]Credential, error) {
		c, err := SelectCredential(all, resource, principal)
		if err != nil {
			return nil, err
		}
		removed = c
		out := all[:0]
		for _, e := range all {
			if e.Resource != c.Resource || e.Principal != c.Principal {
				out = append(out, e)
			}
		}
		return out, nil
	})
	return removed, err
}

// SelectCredential chooses an entry of resource: principal's when one is
// given; else the one person entry when there is exactly one; else the
// resource's only entry; otherwise it refuses, naming the entries. It
// returns ErrNotSignedIn when none fits.
func SelectCredential(all []Credential, resource, principal string) (Credential, error) {
	var mine, persons []Credential
	for _, c := range all {
		if c.Resource != resource {
			continue
		}
		mine = append(mine, c)
		if c.Kind == KindPerson {
			persons = append(persons, c)
		}
	}
	if principal != "" {
		for _, c := range mine {
			if c.Principal == principal {
				return c, nil
			}
		}
		return Credential{}, fmt.Errorf("%w to %s as %s", ErrNotSignedIn, resource, principal)
	}
	switch {
	case len(persons) == 1:
		return persons[0], nil
	case len(mine) == 1:
		return mine[0], nil
	case len(mine) == 0:
		return Credential{}, fmt.Errorf("%w to %s", ErrNotSignedIn, resource)
	}
	names := make([]string, len(mine))
	for i, c := range mine {
		names[i] = c.Principal + " (" + c.Kind + ")"
	}
	return Credential{}, fmt.Errorf("hubs.toml holds several entries for %s: %s; name one with --actor", resource, strings.Join(names, ", "))
}

// SignedIn returns the sign-in entry hubs.toml holds for hubURL, or
// ErrNotSignedIn. An entry whose access token expired is returned when it
// holds a refresh token (the first 401 refreshes it); without one it is
// refused, naming satelle login.
func SignedIn(hubURL, principal string) (Credential, error) {
	all, err := LoadCredentials()
	if err != nil {
		return Credential{}, err
	}
	c, err := SelectCredential(all, ResourceOf(hubURL), principal)
	if err != nil {
		return c, err
	}
	if c.RefreshToken == "" && !c.Expires.IsZero() && !time.Now().Before(c.Expires) {
		return c, fmt.Errorf("the sign-in to %s as %s expired; run satelle login %s", HubURL(hubURL), c.Principal, HubURL(hubURL))
	}
	return c, nil
}

// SignInClient is a client of hubURL acting with the hubs.toml entry
// SelectCredential chooses for principal. On HTTP 401 it refreshes that
// entry once (RefreshCredential) and retries the request once.
func SignInClient(hubURL, principal, ca string) (*Client, Credential, error) {
	cred, err := SignedIn(hubURL, principal)
	if err != nil {
		return nil, cred, err
	}
	c, err := NewClientCA(hubURL, cred.AccessToken, ca)
	if err != nil {
		return nil, cred, err
	}
	c.refresh = func(ctx context.Context, failed string) (string, error) {
		fresh, err := RefreshCredential(ctx, c.http, hubURL, cred.Principal, failed)
		return fresh.AccessToken, err
	}
	if deviceCredential(cred) {
		// Never present a device credential on a hub request: exchange it
		// first (sto_3491dfaf AC5).
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		fresh, err := c.refresh(ctx, cred.AccessToken)
		cancel()
		if err == nil {
			c.token, cred.AccessToken = fresh, fresh
		}
		// Else a hub of the previous release (no signed tokens) or one not
		// reached: the credential is sent as before, and a hub that takes
		// only signed tokens refuses it naming satelle update.
	}
	return c, cred, nil
}

// deviceCredential reports whether entry c holds a device grant's opaque
// credential as its access token (written by the previous release): with
// signed tokens it is presented only to the token endpoint.
func deviceCredential(c Credential) bool {
	return c.Kind == KindDevice && c.RefreshToken == "" && strings.HasPrefix(c.AccessToken, "sdat_")
}

// ErrSignInEnded is a sign-in the hub no longer honours: its refresh token
// was refused (revoked, rotated elsewhere, or unused for 30 days).
var ErrSignInEnded = errors.New("sign-in ended")

// RefreshCredential rotates the (hubURL, principal) entry whose access
// token failed (got HTTP 401). Under an exclusive lock on hubs.toml.lock it
// re-reads the entry: when another process has already rotated it (its
// access token differs from failed), it returns that pair; otherwise it
// redeems the refresh token once at the token endpoint, writes the rotated
// pair atomically and returns it. A refused refresh is ErrSignInEnded,
// naming satelle login URL; the entry is left for logout to remove.
func RefreshCredential(ctx context.Context, hc *http.Client, hubURL, principal, failed string) (Credential, error) {
	url := HubURL(hubURL)
	resource := ResourceOf(url)
	var out Credential
	err := updateCredentials(func(all []Credential) ([]Credential, error) {
		i := slices.IndexFunc(all, func(c Credential) bool { return c.Resource == resource && c.Principal == principal })
		if i < 0 {
			return nil, fmt.Errorf("%w to %s as %s; run satelle login %s", ErrNotSignedIn, url, principal, url)
		}
		e := all[i]
		if e.AccessToken != failed {
			out = e
			return nil, errUnchanged
		}
		redeem := e.RefreshToken
		if redeem == "" && deviceCredential(e) {
			// A device grant of the previous release: its 30-day access
			// token is the device credential, exchanged from now on.
			redeem = e.AccessToken
		}
		if redeem == "" {
			return nil, fmt.Errorf("%w: the sign-in to %s as %s expired; run satelle login %s", ErrSignInEnded, url, principal, url)
		}
		d, err := Discover(ctx, hc, url)
		if err != nil {
			return nil, err
		}
		tr, err := tokenRequest(ctx, hc, d.TokenEndpoint, neturl.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {redeem},
			"client_id":     {d.ClientID},
			"resource":      {d.Resource},
		})
		var refused *TokenError
		if errors.As(err, &refused) && refused.Code == "invalid_grant" {
			return nil, fmt.Errorf("%w: the sign-in to %s as %s was refused (%s); run satelle login %s", ErrSignInEnded, url, principal, refused.Description, url)
		}
		if err != nil {
			return nil, err
		}
		if tr.RefreshToken == "" {
			if e.Kind != KindDevice {
				return nil, errors.New("refresh: the hub returned no refresh token")
			}
			// A device credential is kept: the host's processes share it,
			// and it is presented only to the token endpoint.
			tr.RefreshToken = redeem
		}
		e.AccessToken, e.RefreshToken, e.Expires = tr.AccessToken, tr.RefreshToken, tr.expiry()
		all[i], out = e, e
		return all, nil
	})
	return out, err
}

// RevokeCredential asks the hub's revocation endpoint (RFC 7009) to revoke
// c's grant, presenting its refresh token (its access token when it holds
// none). An error means the revocation was not confirmed.
func RevokeCredential(ctx context.Context, c Credential, hubURL, ca string) error {
	u, err := CheckLoginURL(hubURL)
	if err != nil {
		return err
	}
	hc, err := httpClient(u.Scheme, ca)
	if err != nil {
		return err
	}
	hc.Timeout = 15 * time.Second
	d, err := Discover(ctx, hc, hubURL)
	if err != nil {
		return err
	}
	if d.RevocationEndpoint == "" {
		return errors.New("the hub advertises no revocation endpoint")
	}
	token, hint := c.RefreshToken, "refresh_token"
	if token == "" {
		token, hint = c.AccessToken, "access_token"
	}
	form := neturl.Values{"token": {token}, "token_type_hint": {hint}, "client_id": {d.ClientID}}
	req, err := http.NewRequestWithContext(ctx, "POST", d.RevocationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("hub unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("revocation refused: %s", resp.Status)
	}
	return nil
}
