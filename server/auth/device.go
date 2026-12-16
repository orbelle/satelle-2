package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/web"
)

// The device authorization grant (RFC 8628, SPEC 17.3): a machine whose
// browser is elsewhere posts to /oauth/device_authorization, prints the user
// code and <base>/device, and polls /oauth/token; a signed-in person enters
// the code at /device and approves or denies it with a POST carrying the
// session's CSRF token and Origin <base>. Pending requests live in memory
// for DeviceRequestTTL; only an approved grant is stored.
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

type deviceState int

const (
	devicePending deviceState = iota
	deviceApproved
	deviceDenied
)

// deviceRequest is one pending device authorization.
type deviceRequest struct {
	userCode  string
	principal string // asked for; "" asks for the approving person's own
	host      string
	expires   time.Time
	interval  time.Duration
	lastPoll  time.Time
	state     deviceState
	account   string // the approving account
	granted   string // the principal approved
}

// failures counts wrong or unknown codes of one browser session or account.
type failures struct {
	count  int
	first  time.Time
	locked time.Time // locked out until
}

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

// purgeDevices drops expired requests and lapsed failure counts; s.mu held.
func (s *SignIn) purgeDevices(now time.Time) {
	for k, d := range s.devices {
		if !now.Before(d.expires.Add(time.Minute)) {
			delete(s.devices, k)
		}
	}
	for k, f := range s.failed {
		if f.locked.IsZero() && !now.Before(f.first.Add(DeviceLockout)) || !f.locked.IsZero() && !now.Before(f.locked) {
			delete(s.failed, k)
		}
	}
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
	switch {
	case form.Get("client_id") != CLIClientID:
		tokenError(w, http.StatusBadRequest, "invalid_client", "unknown client_id")
		return
	case form.Get("resource") != s.Resource():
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
	s.mu.Lock()
	if s.devices == nil {
		s.devices = map[string]*deviceRequest{}
	}
	s.purgeDevices(now)
	if len(s.devices) >= maxPendingDevices {
		s.mu.Unlock()
		tokenError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "too many pending device requests")
		return
	}
	var code string
	for {
		if code, err = newUserCode(); err != nil {
			s.mu.Unlock()
			tokenError(w, http.StatusInternalServerError, "server_error", "")
			return
		}
		if s.byUserCode(normalUserCode(code)) == nil {
			break
		}
	}
	s.devices[digest(device)] = &deviceRequest{
		userCode: normalUserCode(code), principal: principal, host: host,
		expires: now.Add(DeviceRequestTTL), interval: interval,
	}
	s.mu.Unlock()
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

// byUserCode returns the live pending request of a normalised user code;
// s.mu held.
func (s *SignIn) byUserCode(code string) *deviceRequest {
	if code == "" {
		return nil
	}
	now := s.now()
	for _, d := range s.devices {
		if subtle.ConstantTimeCompare([]byte(d.userCode), []byte(code)) == 1 && d.state == devicePending && now.Before(d.expires) {
			return d
		}
	}
	return nil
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
	key := digest(code)
	now := s.now()
	s.mu.Lock()
	d, ok := s.devices[key]
	if !ok {
		s.mu.Unlock()
		tokenError(w, http.StatusBadRequest, "invalid_grant", "unknown device code")
		return
	}
	if !now.Before(d.expires) {
		delete(s.devices, key)
		s.mu.Unlock()
		tokenError(w, http.StatusBadRequest, "expired_token", "the device code expired with no decision")
		return
	}
	switch d.state {
	case deviceDenied:
		delete(s.devices, key)
		s.mu.Unlock()
		tokenError(w, http.StatusBadRequest, "access_denied", "the device request was denied")
		return
	case devicePending:
		fast := !d.lastPoll.IsZero() && now.Sub(d.lastPoll) < d.interval
		d.lastPoll = now
		if fast {
			d.interval += 5 * time.Second
			s.mu.Unlock()
			tokenError(w, http.StatusBadRequest, "slow_down", "poll no faster than the interval")
			return
		}
		s.mu.Unlock()
		tokenError(w, http.StatusBadRequest, "authorization_pending", "waiting for a decision at "+s.Base+DevicePath)
		return
	}
	delete(s.devices, key)
	account, principal, host := d.account, d.granted, d.host
	s.mu.Unlock()
	token, err := s.Store.IssueDeviceToken(account, principal, host, DeviceGrantTTL)
	if err != nil {
		s.logf("device token failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	s.logf("device grant issued for principal %q on host %q", principal, host)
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
// for a signed-in member the code form. POST, with Origin <base> and the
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
	if err == nil {
		account, err = s.Store.Session(c.Value)
	}
	if err != nil {
		if r.Method == http.MethodPost {
			render(http.StatusUnauthorized, web.DeviceSignIn, "")
			return
		}
		render(http.StatusOK, web.DeviceSignIn, "")
		return
	}
	b, bound, err := s.Store.Binding(account)
	if err != nil {
		s.logf("device page: read binding: %v", err)
		http.Error(w, "device sign-in failed", http.StatusInternalServerError)
		return
	}
	if !bound {
		http.Error(w, "not a member of this factory", http.StatusForbidden)
		return
	}
	view.Principal, view.CSRF = b.Principal, csrfToken(c.Value)
	if r.Method != http.MethodPost {
		render(http.StatusOK, web.DeviceEnter, "")
		return
	}
	if r.Header.Get("Origin") != s.Base {
		s.logf("device page refused: Origin %q is not %s", r.Header.Get("Origin"), s.Base)
		http.Error(w, "forbidden: cross-origin request", http.StatusForbidden)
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
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeDevices(now)
	for _, k := range keys {
		if f := s.failed[k]; f != nil && !f.locked.IsZero() && now.Before(f.locked) {
			s.logf("device page refused: locked out after %d wrong codes", DeviceMaxFailures)
			w.Header().Set("Retry-After", fmt.Sprint(int(f.locked.Sub(now)/time.Second)+1))
			render(http.StatusTooManyRequests, web.DeviceError, "Too many wrong codes. Try again later.")
			return
		}
	}
	d := s.byUserCode(normalUserCode(form.Get("user_code")))
	if len(form["user_code"]) != 1 || d == nil {
		if s.failed == nil {
			s.failed = map[string]*failures{}
		}
		for _, k := range keys {
			f := s.failed[k]
			if f == nil {
				f = &failures{first: now}
				s.failed[k] = f
			}
			if f.count++; f.count >= DeviceMaxFailures {
				f.locked = now.Add(DeviceLockout)
			}
		}
		s.logf("device page: wrong or unknown code")
		render(http.StatusBadRequest, web.DeviceEnter, "That code is wrong or has expired. Check the code the device shows.")
		return
	}
	view.UserCode, view.Host = d.userCode[:4]+"-"+d.userCode[4:], d.host
	target := d.principal
	if target == "" {
		target = b.Principal
	}
	view.Asked = target
	switch form.Get("decision") {
	case "":
		render(http.StatusOK, web.DeviceConfirm, "")
	case "deny":
		d.state = deviceDenied
		s.logf("device request of host %q for %q denied by %q", d.host, target, b.Principal)
		render(http.StatusOK, web.DeviceDone, "Denied. The device "+d.host+" is not signed in.")
	case "approve":
		if err := s.mayApprove(b.Principal, target); err != nil {
			s.logf("device approval refused: %q for %q on host %q: %v", b.Principal, target, d.host, err)
			render(http.StatusForbidden, web.DeviceError, "Refused: "+err.Error())
			return
		}
		d.state, d.account, d.granted = deviceApproved, account, target
		s.logf("device request of host %q for %q approved by %q", d.host, target, b.Principal)
		render(http.StatusOK, web.DeviceDone, "Approved. The device "+d.host+" is signed in as "+target+".")
	default:
		http.Error(w, "unknown decision", http.StatusBadRequest)
	}
}

// mayApprove applies SPEC 17.3: a person may approve a device for their own
// principal; only a person with role owner approves one for an agent
// principal; nobody, an owner included, approves one for another person.
func (s *SignIn) mayApprove(approver, target string) error {
	if target == approver {
		return nil
	}
	if s.Ledger == nil {
		return errors.New("no ledger to check the principal")
	}
	authority, err := s.Ledger()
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
