// Package pool holds the transport rules every client and server of a hub shares.
package pool

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const defaultLimit = int64(1 << 20)

var (
	ErrActorMismatch  = errors.New("actor does not match verified credentials")
	ErrUnsafeEndpoint = errors.New("plain HTTP is allowed only for local or loopback endpoints")
)

// DecodeCommand decodes one strictly framed request body.
func DecodeCommand(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	if limit <= 0 {
		limit = defaultLimit
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return requireEOF(dec)
}

func requireEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err == io.EOF {
		return nil
	}
	return errors.New("request body contains more than one JSON value")
}

// RemoteError reports an error returned by the remote authority.
type RemoteError struct {
	StatusCode int
	Message    string
}

func (e RemoteError) Error() string {
	return fmt.Sprintf("remote authority returned %d: %s", e.StatusCode, e.Message)
}

// Is matches target when the remote message is target's text, or ends with
// it after ": " as a local fmt.Errorf("...: %w", target) would print, or
// starts with it before ": " as fmt.Errorf("%w: ...", target) would, so a
// sentinel wrapped by the authority survives the wire.
func (e RemoteError) Is(target error) bool {
	if target == nil {
		return false
	}
	want := target.Error()
	return e.Message == want || (want != "" && (strings.HasSuffix(e.Message, ": "+want) || strings.HasPrefix(e.Message, want+": ")))
}

// Endpoint checks the transport boundary every client applies.
func Endpoint(endpoint string) (*url.URL, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported endpoint scheme %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, errors.New("expected a server URL without credentials, query or fragment")
	}
	if parsed.Scheme == "http" && !plainHTTPAllowed(parsed.Hostname()) {
		return nil, ErrUnsafeEndpoint
	}
	return parsed, nil
}

func plainHTTPAllowed(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
