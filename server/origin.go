package server

import (
	"log"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/metrics"
)

// EnforceOriginSetting, set to 1, refuses a command naming a host or
// session other than its token's (403, naming the repair) and records no
// host a token naming none does not vouch for. Unset, such a command is
// recorded as sent, counted in satelle_origin_mismatch_total and logged, so
// the hosts and people a refusal would stop are seen first.
const EnforceOriginSetting = "SATELLE_SERVER_ENFORCE_ORIGIN"

// originLogEvery is how often one (factory, principal, field, outcome)
// logs a mismatch: a host sending a wrong name sends it on every command,
// and the metric counts each.
const originLogEvery = time.Minute

// originPolicy is the hub's origin policy for one factory: every mismatch is
// counted by factory, field and outcome, and logged with the principal, the
// grant, the token's host or session and the one sent, at most once a
// minute for each principal, field and outcome.
func originPolicy(enforce bool, m *metrics.Metrics, logger *log.Logger, factory func() string) hub.OriginPolicy {
	limit := &originLog{every: originLogEvery, now: time.Now}
	return hub.OriginPolicy{Enforce: enforce, Mismatch: func(o hub.OriginMismatch) {
		outcome := "recorded"
		switch {
		case o.Refused:
			outcome = "refused"
		case !o.Recorded:
			outcome = "cleared"
		case o.Token == "":
			outcome = "unvouched"
		}
		id := factory()
		m.CountOrigin(id, o.Field, outcome)
		if skipped, ok := limit.allow(id + "\x00" + o.Principal + "\x00" + o.Field + "\x00" + outcome); ok {
			logger.Printf("origin %s: factory %s principal %s grant %s: the token names %s %q, the command %q (%d more like it not logged since the last)",
				outcome, id, o.Principal, o.Grant, o.Field, o.Token, o.Sent, skipped)
		}
	}}
}

// originLog lets one line a key through every period, counting the rest.
type originLog struct {
	every time.Duration
	now   func() time.Time
	mu    sync.Mutex
	last  map[string]time.Time
	quiet map[string]int
}

// allow reports whether key may log now, and how many were held back since
// it last did.
func (l *originLog) allow(key string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last, l.quiet = map[string]time.Time{}, map[string]int{}
	}
	now := l.now()
	if at, ok := l.last[key]; ok && now.Sub(at) < l.every {
		l.quiet[key]++
		return 0, false
	}
	n := l.quiet[key]
	l.last[key], l.quiet[key] = now, 0
	return n, true
}
