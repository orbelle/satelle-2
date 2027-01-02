package pages

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const atSessions = "sessions"

type sessionsPage struct {
	plant
	cloud.SessionList
	Later bool
}

func (o sessionsPage) Older() string {
	if o.Next == "" {
		return ""
	}
	return o.at + "?" + url.Values{"after": {o.Next}}.Encode()
}

func (o sessionsPage) Newest() string {
	if !o.Later {
		return ""
	}
	return o.at
}

func sessions(k *kept, r *http.Request) (string, any, bool) {
	after := r.URL.Query().Get("after")
	if k.sessions == nil {
		list, err := k.source.Sessions(k.live, after)
		if errors.Is(err, store.ErrNoPlace) {
			return "", nil, false
		}
		k.fails(err)
		k.sessions = &list
	}
	return "Sessions", sessionsPage{plant{k.to(atSessions)}, *k.sessions, after != ""}, true
}
