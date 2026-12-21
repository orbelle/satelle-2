package auth

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// Token exchange (RFC 8693) of the driver's device grant for an agent
// session's lease credential (SPEC 17.3, 22.5 decisions 2 and 3). The
// driver claims item X for agent principal P and gets epoch E; it then
// posts its own grant as the subject token, naming P, X and E, and receives
// a credential that acts as P on X at E only, while that lease is live.
const (
	TokenExchangeGrantType = hub.TokenExchangeGrantType
	AccessTokenType        = hub.AccessTokenType
)

// LeaseLookup returns item's current lease (nil when it has none) and the
// hub's clock, the one kernel leases are measured by.
type LeaseLookup func(item string) (*factory.Lease, time.Time, error)

// leaseToken is POST /oauth/token for the token-exchange grant. The subject
// token must be a live device grant of a principal holding role driver; the
// hub mints the lease credential only for a live lease of item at epoch
// whose owner is principal and whose dispatcher is that driver principal.
// Any other exchange is refused with 403 and mints nothing.
func (s *SignIn) leaseToken(w http.ResponseWriter, form map[string][]string) {
	get := func(k string) string {
		if v := form[k]; len(v) == 1 {
			return v[0]
		}
		return ""
	}
	if get("client_id") == CLIClientID && get("subject_token_type") == hub.TokenFileType {
		at, ok := s.served(cmp.Or(get("resource"), s.Resource()))
		if !ok {
			tokenError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.Resource())
			return
		}
		s.tokenFileExchange(w, at, get("subject_token"))
		return
	}
	switch {
	case get("client_id") != CLIClientID:
		tokenError(w, http.StatusBadRequest, "invalid_client", "unknown client_id")
		return
	case get("subject_token_type") != AccessTokenType:
		tokenError(w, http.StatusBadRequest, "invalid_request", "subject_token_type must be "+AccessTokenType)
		return
	case get("requested_token_type") != "" && get("requested_token_type") != AccessTokenType:
		tokenError(w, http.StatusBadRequest, "invalid_request", "requested_token_type must be "+AccessTokenType)
		return
	}
	at, ok := s.served(cmp.Or(get("resource"), s.Resource()))
	if !ok {
		tokenError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.Resource())
		return
	}
	principal, item := get("principal"), get("item")
	epoch, err := strconv.ParseUint(get("epoch"), 10, 64)
	if principal == "" || item == "" || err != nil || epoch == 0 {
		tokenError(w, http.StatusBadRequest, "invalid_request", "a lease credential names a principal, an item and an epoch")
		return
	}
	// The subject token must be the served factory's: a device grant of
	// another factory is unknown here.
	view := s.Store.at(at.Factory)
	driver, host, _, err := view.DeviceSubject(get("subject_token"))
	refuse := func(why string) {
		s.logf("lease credential refused for %q on %s epoch %d: %s", principal, item, epoch, why)
		tokenError(w, http.StatusForbidden, "access_denied", why)
	}
	if errors.Is(err, errNotDevice) {
		refuse(err.Error())
		return
	}
	if err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "the subject token is unknown or expired")
		return
	}
	lease, now, why, err := at.leaseRefusal(driver, principal, item, epoch)
	if err != nil {
		s.logf("lease credential failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	if why != "" {
		refuse(why)
		return
	}
	// A signed lease credential lives no longer than ten minutes or the
	// lease, by the hub's clock (sto_3491dfaf AC6).
	// The lease's expiry is on the hub's clock: the token gets what remains.
	until := view.now().Add(time.Duration(lease.Until-now.UnixMilli()) * time.Millisecond)
	token, exp, err := view.IssueLeaseTokenUntil(get("subject_token"), principal, item, epoch, until)
	if err != nil {
		s.logf("lease credential failed: %v", err)
		tokenError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	s.logf("lease credential issued for principal %q on %s epoch %d, dispatched by %q on host %q", principal, item, epoch, driver, host)
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken: token, IssuedTokenType: AccessTokenType, TokenType: "Bearer",
		ExpiresIn: max(0, int64(exp.Sub(view.now())/time.Second)), Principal: principal, Kind: KindLease,
		Host: host, Item: item, Epoch: epoch,
	})
}

// leaseRefusal says why driver may not have principal's lease credential
// for item at epoch ("" when it may): driver must hold role driver, and the
// item's lease must be live at epoch, owned by principal and dispatched by
// driver. It returns the lease and the hub's clock when it may.
func (s Served) leaseRefusal(driver, principal, item string, epoch uint64) (*factory.Lease, time.Time, string, error) {
	if s.Lease == nil || s.Ledger == nil {
		return nil, time.Time{}, "this hub mints no lease credentials", nil
	}
	a, err := s.Ledger()
	if err != nil {
		return nil, time.Time{}, "", err
	}
	if p, ok := a[driver]; !ok || p.Person || !slices.Contains(p.Roles, factory.DriverRole) {
		return nil, time.Time{}, fmt.Sprintf("principal %q is not a driver (role %s)", driver, factory.DriverRole), nil
	}
	lease, now, err := s.Lease(item)
	if err != nil {
		return nil, time.Time{}, "", err
	}
	why := ""
	switch {
	case lease == nil || lease.Epoch != epoch || lease.Until <= now.UnixMilli():
		why = fmt.Sprintf("no live lease of %s at epoch %d", item, epoch)
	case lease.Owner != principal:
		why = fmt.Sprintf("the lease of %s epoch %d is not %s's", item, epoch, principal)
	case lease.Dispatcher != driver:
		why = fmt.Sprintf("the lease of %s epoch %d was not dispatched by %s", item, epoch, driver)
	}
	return lease, now, why, nil
}
