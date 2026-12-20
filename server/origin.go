package server

import (
	"log"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/metrics"
)

// EnforceOriginSetting, set to 1, refuses a command naming a host or
// session other than its token's (403, naming the repair). Unset, such a
// command is recorded as sent, counted in satelle_origin_mismatch_total and
// logged, so the hosts and people a refusal would stop are seen first.
const EnforceOriginSetting = "SATELLE_SERVER_ENFORCE_ORIGIN"

// originPolicy is the hub's origin policy for one factory: every mismatch is
// counted by factory, field and outcome and logged with the principal, the
// grant, the token's host or session and the one sent.
func originPolicy(enforce bool, m *metrics.Metrics, logger *log.Logger, factory func() string) hub.OriginPolicy {
	return hub.OriginPolicy{Enforce: enforce, Mismatch: func(o hub.OriginMismatch) {
		outcome := "recorded"
		switch {
		case o.Refused:
			outcome = "refused"
		case !o.Recorded:
			outcome = "cleared"
		}
		id := factory()
		m.CountOrigin(id, o.Field, outcome)
		logger.Printf("origin %s: factory %s principal %s grant %s: the token names %s %q, the command %q", outcome, id, o.Principal, o.Grant, o.Field, o.Token, o.Sent)
	}}
}
