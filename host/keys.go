package host

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

const gitToken = "SATELLE_GIT_TOKEN"

var (
	notSignedIn = regexp.MustCompile(`Authentication failed for '([^']+)'`)
	notAllowed  = regexp.MustCompile(`unable to access '([^']+)': The requested URL returned error: 403`)
)

func tokenRefused(said string, reads bool) string {
	from, err := url.Parse(os.Getenv("SATELLE_FACTORY_URL"))
	if os.Getenv(gitToken) == "" || err != nil {
		return ""
	}
	found := notSignedIn.FindStringSubmatch(said)
	if found == nil && !reads {
		found = notAllowed.FindStringSubmatch(said)
	}
	if found == nil {
		return ""
	}
	if at, err := url.Parse(found[1]); err != nil || at.Host == "" || at.Host != from.Host {
		return ""
	}
	return veil(fmt.Sprintf("%s was refused by %s: %s", gitToken, from.Host, said))
}

func (a Agent) given() (names []string) {
	for _, name := range a.SignIn {
		if os.Getenv(name) != "" {
			names = append(names, name)
		}
	}
	return names
}

func concealKeys(agents map[string]Agent) {
	for _, a := range agents {
		for _, name := range a.given() {
			if value := os.Getenv(name); len(value) >= secretLength {
				conceal(value)
			}
		}
	}
}

func (f *Factory) judgeKeys(c Config, agents map[string]Agent) (refused, waits string) {
	if !f.comes(f.remoteID) {
		return "", ""
	}
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		found := f.able.found[remoteOf(name)]
		if why := tokenRefused(found.fault, found.reads); why != "" {
			return why, ""
		}
	}
	type key struct{ program, name string }
	accepted := map[key]bool{}
	for name, a := range agents {
		if f.able.found[agentOf(name)].fault == "" {
			for _, given := range a.given() {
				accepted[key{a.Program, given}] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		a, said := agents[name], f.able.found[agentOf(name)].fault
		given := a.given()
		if said == "" || len(given) == 0 {
			continue
		}
		called := strings.Join(given, " or ")
		if signedOut.MatchString(said) {
			return fmt.Sprintf("%s was refused by %s, for agent %s: %s", called, a.Program, name, said), ""
		}
		if waits == "" && slices.ContainsFunc(given, func(given string) bool { return !accepted[key{a.Program, given}] }) {
			waits = fmt.Sprintf("%s was neither accepted nor refused by %s, for agent %s: %s", called, a.Program, name, said)
		}
	}
	return "", waits
}

func (s Start) tellsRefused(ctx context.Context, why string) error {
	if s.Remote == "" {
		return nil
	}
	signed, err := client.Which(s.Server)
	if err != nil || signed.Factory == "" {
		return err
	}
	text, err := json.Marshal(offer{Remote: s.Remote, KeyRefused: why})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	_, err = signed.Beat(ctx, signed.Factory, cloud.Beat{Leaves: true, Offer: text})
	return err
}
