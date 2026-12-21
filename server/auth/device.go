package auth

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/web"
)

// The device authorization grant (RFC 8628, SPEC 17.3): a machine whose
// browser is elsewhere posts to /oauth/device_authorization, prints the user
// code and <base>/device, and polls /oauth/token; a signed-in person enters
// the code at /device and approves or denies it with a POST carrying the
// session's CSRF token from <base> (SameOriginPost). Pending requests live in the
// Store (in memory beside a file store, else in Postgres) for
// DeviceRequestTTL; an approved request becomes a stored grant.
const (
	DeviceAuthorizationPath = "/oauth/device_authorization"
	DevicePath              = "/device"
	DeviceGrantType         = "urn:ietf:params:oauth:grant-type:device_code"

	// DeviceRequestTTL is how long a device request waits for a decision.
	DeviceRequestTTL = 10 * time.Minute
	// DefaultDeviceInterval is the polling interval a request returns.
	DefaultDeviceInterval = 5 * time.Second
	// DeviceGrantTTL is the life of a device grant's access token.
	DeviceGrantTTL = 30 * 24 * time.Hour
	// DeviceMaxFailures wrong or unknown codes from one browser session or
	// account lock it out of /device for DeviceLockout.
	DeviceMaxFailures = 5
	DeviceLockout     = 15 * time.Minute

	maxPendingDevices = 1000
	devicePrefix      = "sddc_"
	maxHostLabel      = 64
)

// userCodeAlphabet has no vowels and no easily confused characters (RFC
// 8628 section 6.1): 20^8 codes, entered as XXXX-XXXX.
const userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

var principalName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (s *SignIn) deviceInterval() time.Duration {
	if s.DeviceInterval > 0 {
		return s.DeviceInterval
	}
	return DefaultDeviceInterval
}

// newUserCode is 8 characters of userCodeAlphabet, formatted XXXX-XXXX.
func newUserCode() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	var out strings.Builder
	for i, c := range b {
		if i == 4 {
			out.WriteByte('-')
		}
		// 256 is not a multiple of 20; the bias is irrelevant at 20^8 codes
		// with a lock-out after 5 wrong guesses.
		out.WriteByte(userCodeAlphabet[int(c)%len(userCodeAlphabet)])
	}
	return out.String(), nil
}

// normalUserCode upper-cases a code as entered and drops spaces and dashes.
func normalUserCode(raw string) string {
	var out strings.Builder
	for _, r := range strings.ToUpper(raw) {
		if r == '-' || unicode.IsSpace(r) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

// validHostLabel is a printable label of at most 64 characters.
func validHostLabel(h string) bool {
	if h == "" || !utf8.ValidString(h) || utf8.RuneCountInString(h) > maxHostLabel || strings.TrimSpace(h) != h {
		return false
	}
	for _, r := range h {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// DeviceAuthorization is POST /oauth/device_authorization (RFC 8628 section
// 3.1) for the public client satelle-cli: resource must be the factory's,
// host is the machine's label and principal, when given, the principal the
// device asks to act as (else the approving person's own). It returns the
// device code, the user code, <base>/device, expires_in and interval.
func (s *SignIn) DeviceAuthorization(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		tokenError(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request", "malformed form")
		return
	}
	form := r.PostForm
	for k, v := range form {
		if len(v) != 1 {
			tokenError(w, http.StatusBadRequest, "invalid_request", "parameter "+k+" repeated")
			return
		}
	}
	principal, host := form.Get("principal"), form.Get("host")
	at, served := s.served(form.Get("resource"))
	switch {
	case form.Get("client_id") != CLIClientID:
		tokenError(w, http.StatusBadRequest, "invalid_client", "unknown client_id")
		return
	case !served:
		tokenError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.Resource())
		return
	case principal != "" && !principalName.MatchString(principal):
		tokenError(w, http.StatusBadRequest, "invalid_request", "principal is not a principal name")
		return
	case !validHostLabel(host):
		tokenError(w, http.StatusBadRequest, "invalid_request", "host must be a printable label of at most 64 characters")
		return
	}
	device, err := newSecret(devicePrefix)
	if err != nil {
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	now := s.now()
	interval := s.deviceInterval()
	code, err := s.Store.addDevice(digest(device), deviceRequest{
		Factory: at.Factory, Principal: principal, Host: host, Expires: now.Add(DeviceRequestTTL), Interval: interval,
	}, now)
	if errors.Is(err, errTooManyDevices) {
		tokenError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "too many pending device requests")
		return
	} else if err != nil {
		s.logf("device authorization failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	code = code[:4] + "-" + code[4:]
	asked := principal
	if asked == "" {
		asked = "the approving person"
	}
	s.logf("device authorization requested by host %q for %s", host, asked)
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code":      device,
		"user_code":        code,
		"verification_uri": s.Base + DevicePath,
		"expires_in":       int64(DeviceRequestTTL / time.Second),
		"interval":         int64(interval / time.Second),
	})
}

// deviceToken answers the device_code grant (RFC 8628 section 3.5):
// authorization_pending, slow_down when polled faster than the interval,
// access_denied after a denial, expired_token after DeviceRequestTTL, and
// after an approval the device grant's access token, once.
func (s *SignIn) deviceToken(w http.ResponseWriter, form map[string][]string) {
	get := func(k string) string {
		if v := form[k]; len(v) == 1 {
			return v[0]
		}
		return ""
	}
	if get("client_id") != CLIClientID {
		tokenError(w, http.StatusBadRequest, "invalid_client", "unknown client_id")
		return
	}
	code := get("device_code")
	if !strings.HasPrefix(code, devicePrefix) || len(code) != len(devicePrefix)+64 {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "unknown device code")
		return
	}
	d, out, err := s.Store.pollDevice(digest(code), s.now())
	if err != nil {
		s.logf("device token failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	switch out {
	case pollUnknown:
		tokenError(w, http.StatusBadRequest, "invalid_grant", "unknown device code")
		return
	case pollExpired:
		tokenError(w, http.StatusBadRequest, "expired_token", "the device code expired with no decision")
		return
	case pollDenied:
		tokenError(w, http.StatusBadRequest, "access_denied", "the device request was denied")
		return
	case pollSlowDown:
		tokenError(w, http.StatusBadRequest, "slow_down", "poll no faster than the interval")
		return
	case pollPending:
		tokenError(w, http.StatusBadRequest, "authorization_pending", "waiting for a decision at "+s.Base+DevicePath)
		return
	}
	account, principal, host := d.Account, d.Granted, d.Host
	token, err := s.Store.at(d.Factory).IssueApprovedDevice(account, principal, host, DeviceGrantTTL, d.SignedIn, d.Approved)
	if err != nil {
		s.logf("device token failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	s.logf("device grant issued for principal %q on host %q", principal, host)
	view := s.Store.at(d.Factory)
	asked := slices.Contains(form["requested_token_type"], hub.SignedTokenType)
	if signed, err := view.signs(); err != nil || signed && (asked || !view.opaqueHolds()) {
		// The 30-day secret is the device credential, presented only to
		// this endpoint (as a refresh token); the host acts with ten-minute
		// signed tokens it exchanges it for (sto_3491dfaf).
		access, exp, _, err := view.ExchangeDevice(token)
		if err != nil {
			s.logf("device token failed: %v", err)
			tokenError(w, http.StatusInternalServerError, "server_error", "")
			return
		}
		writeJSON(w, http.StatusOK, TokenResponse{
			AccessToken: access, TokenType: "Bearer", ExpiresIn: max(0, int64(time.Until(exp)/time.Second)),
			RefreshToken: token, Principal: principal, Kind: KindDevice, Host: host,
		})
		return
	}
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken: token, TokenType: "Bearer", ExpiresIn: int64(DeviceGrantTTL / time.Second),
		Principal: principal, Kind: KindDevice, Host: host,
	})
}

// csrfToken is the session's CSRF token: a digest of the HttpOnly session
// secret, which a page of another origin can neither read nor derive.
func csrfToken(session string) string {
	sum := sha256.Sum256([]byte("satelle-csrf\x00" + session))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Device is GET and POST /device. GET only renders: the sign-in link, or
// for a signed-in member the code form. POST, from <base> (SameOriginPost) with the
// session's CSRF token, looks a code up and shows the host label and the
// principal asked for, and with decision approve or deny decides it. A
// code that matches no pending request counts against the browser session
// and the account; after DeviceMaxFailures they get 429 for DeviceLockout.
func (s *SignIn) Device(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	view := web.DeviceView{Action: DevicePath, SignIn: LoginPath + "?next=" + DevicePath}
	render := func(status int, step, msg string) {
		view.Step, view.Message = step, msg
		web.Device(w, status, view)
	}
	c, err := r.Cookie(SessionCookie)
	var account string
	var signedIn time.Time
	if err == nil {
		var session Grant
		session, err = s.Store.grant(bucketSessions, SessionPrefix, c.Value)
		account, signedIn = session.Account, session.Created
	}
	if err != nil {
		if r.Method == http.MethodPost {
			render(http.StatusUnauthorized, web.DeviceSignIn, "")
			return
		}
		render(http.StatusOK, web.DeviceSignIn, "")
		return
	}
	view.SignedIn = true
	// The account must be a member of some factory to see the page; a
	// device request is decided only by a member of the factory it asks
	// for, as that factory binds the account.
	bound, err := s.Store.BindingsOf(account)
	if err != nil {
		s.logf("device page: read binding: %v", err)
		http.Error(w, "device sign-in failed", http.StatusInternalServerError)
		return
	}
	if len(bound) == 0 {
		http.Error(w, "not a member of this factory", http.StatusForbidden)
		return
	}
	view.Principal, view.CSRF = bound[0].Principal, csrfToken(c.Value)
	for _, b := range bound {
		if s.Store.Same(b.Factory, s.Store.Factory()) {
			view.Principal = b.Principal
		}
	}
	if r.Method != http.MethodPost {
		render(http.StatusOK, web.DeviceEnter, "")
		return
	}
	if !s.sameOrigin(w, r, "device page") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "malformed form", http.StatusBadRequest)
		return
	}
	form := r.PostForm
	if len(form["csrf"]) != 1 || subtle.ConstantTimeCompare([]byte(form.Get("csrf")), []byte(view.CSRF)) != 1 {
		s.logf("device page refused: missing or wrong CSRF token")
		http.Error(w, "forbidden: missing or wrong CSRF token", http.StatusForbidden)
		return
	}
	keys := []string{"session:" + digest(c.Value), "account:" + account}
	code := ""
	if len(form["user_code"]) == 1 {
		code = normalUserCode(form.Get("user_code"))
	}
	decision := form.Get("decision")
	var target string
	var refused, readErr error
	var b Binding
	locked, d, found, err := s.Store.tryUserCode(keys, code, s.now(), func(d *deviceRequest) bool {
		var member bool
		if b, member, readErr = s.Store.at(d.Factory).Binding(account); readErr != nil {
			return false
		}
		if !member {
			refused = errNotFactoryMember
			b.Principal = view.Principal
		}
		target = d.Principal
		if target == "" {
			target = b.Principal
		}
		if refused != nil {
			return false
		}
		switch decision {
		case "deny":
			d.State = deviceDenied
			return true
		case "approve":
			if refused = s.mayApprove(d.Factory, b.Principal, target); refused != nil {
				return false
			}
			d.State, d.Account, d.Granted, d.SignedIn, d.Approved = deviceApproved, account, target, signedIn, s.Store.now().UTC()
			return true
		}
		return false
	})
	if err = cmp.Or(err, readErr); err != nil {
		s.logf("device page: %v", err)
		http.Error(w, "device sign-in failed", http.StatusInternalServerError)
		return
	}
	if !locked.IsZero() {
		s.logf("device page refused: locked out after %d wrong codes", DeviceMaxFailures)
		w.Header().Set("Retry-After", fmt.Sprint(int(locked.Sub(s.now())/time.Second)+1))
		render(http.StatusTooManyRequests, web.DeviceError, "Too many wrong codes. Try again later.")
		return
	}
	if !found {
		s.logf("device page: wrong or unknown code")
		render(http.StatusBadRequest, web.DeviceEnter, "That code is wrong or has expired. Check the code the device shows.")
		return
	}
	view.UserCode, view.Host, view.Asked = d.UserCode[:4]+"-"+d.UserCode[4:], d.Host, target
	if errors.Is(refused, errNotFactoryMember) {
		s.logf("device request of host %q for %q refused: the deciding account is not a member of the factory it asks for", d.Host, target)
		render(http.StatusForbidden, web.DeviceError, "Refused: "+refused.Error())
		return
	}
	switch {
	case decision != "" && decision != "deny" && decision != "approve":
		http.Error(w, "unknown decision", http.StatusBadRequest)
	case decision == "":
		render(http.StatusOK, web.DeviceConfirm, "")
	case decision == "deny":
		s.logf("device request of host %q for %q denied by %q", d.Host, target, b.Principal)
		render(http.StatusOK, web.DeviceDone, "Denied. The device "+d.Host+" is not signed in.")
	case refused != nil:
		s.logf("device approval refused: %q for %q on host %q: %v", b.Principal, target, d.Host, refused)
		render(http.StatusForbidden, web.DeviceError, "Refused: "+refused.Error())
	default:
		s.logf("device request of host %q for %q approved by %q", d.Host, target, b.Principal)
		render(http.StatusOK, web.DeviceDone, "Approved. The device "+d.Host+" is signed in as "+target+".")
	}
}

// errNotFactoryMember refuses a device decision by an account bound to no
// principal of the factory the device asks for.
var errNotFactoryMember = errors.New("you are not a member of the factory this device asks to act on")

// mayApprove applies SPEC 17.3 on the factory the device asks for: a person
// may approve a device for their own principal; only a person with role
// owner approves one for an agent principal; nobody, an owner included,
// approves one for another person.
func (s *SignIn) mayApprove(factory, approver, target string) error {
	if target == approver {
		return nil
	}
	at, ok := s.servedFactory(factory)
	if !ok || at.Ledger == nil {
		return errors.New("no ledger to check the principal")
	}
	authority, err := at.Ledger()
	if err != nil {
		return errors.New("the factory's ledger is not available")
	}
	p, ok := authority[target]
	switch {
	case !ok:
		return fmt.Errorf("principal %s is not on the factory's ledger", target)
	case p.Person:
		return fmt.Errorf("%s is another person; a person signs in their own devices", target)
	case kernel.Require(authority, approver, "owner") != nil:
		return fmt.Errorf("only a person with role owner approves a device for the agent principal %s", target)
	}
	return nil
}
