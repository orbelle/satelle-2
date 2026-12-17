package factory

import "strings"

func StripUserinfo(origin string) string {
	scheme, rest, ok := strings.Cut(origin, "://")
	if !ok {
		if user, host, ok := strings.Cut(origin, "@"); ok && strings.Contains(user, ":") {
			return host
		}
		return origin
	}
	authority, path, slash := strings.Cut(rest, "/")
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = authority[i+1:]
	}
	out := scheme + "://" + authority
	if slash {
		out += "/" + path
	}
	return out
}
