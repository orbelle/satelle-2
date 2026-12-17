package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	MetadataTimeout  = 5 * time.Second
	MetadataMaxBytes = 64 << 10
)

var (
	ErrClientURL      = errors.New("client_id URL refused")
	ErrAddressRefused = errors.New("address is not global unicast")
)

var refusedRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("64:ff9b::/96"),
}

func GlobalUnicast(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range refusedRanges {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

func IsClientURL(id string) bool { return strings.HasPrefix(strings.ToLower(id), "https:") }

func CheckClientURL(raw string) (*url.URL, error) {
	fail := func(why string) (*url.URL, error) { return nil, fmt.Errorf("%w: %s", ErrClientURL, why) }
	if len(raw) > 2048 || strings.ContainsAny(raw, "\\ \t\r\n") {
		return fail("malformed")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Opaque != "":
		return fail("malformed")
	case u.Scheme != "https":
		return fail("scheme must be https")
	case u.User != nil:
		return fail("userinfo")
	case u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "?"):
		return fail("query")
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return fail("fragment")
	case u.Hostname() == "":
		return fail("no host")
	case u.Path == "" || u.Path == "/":
		return fail("path must be non-empty and other than /")
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil || strings.HasPrefix(u.Host, "[") {
		return fail("host is an IP literal")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return fail("port")
		}
	}
	for _, seg := range strings.Split(u.EscapedPath(), "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil || dec == "." || dec == ".." {
			return fail("dot segment")
		}
	}
	return u, nil
}

type ClientFetcher struct {
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Permit  func(netip.Addr) bool
	RootCAs *x509.CertPool
	Timeout time.Duration
}

func (f *ClientFetcher) permit(a netip.Addr) bool {
	if f != nil && f.Permit != nil {
		return f.Permit(a.Unmap())
	}
	return GlobalUnicast(a)
}

func (f *ClientFetcher) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrAddressRefused, address)
	}
	if !f.permit(ap.Addr()) {
		return fmt.Errorf("%w: %s", ErrAddressRefused, ap.Addr().Unmap())
	}
	return nil
}

func (f *ClientFetcher) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, err
	}
	resolve := func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	if f.Resolve != nil {
		resolve = f.Resolve
	}
	addrs, err := resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%s resolves to no address", host)
	}
	d := net.Dialer{Control: f.control}
	var errs []error
	for _, a := range addrs {
		conn, err := d.DialContext(ctx, network, netip.AddrPortFrom(a, uint16(port)).String())
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

type ClientDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	ClientSecret            string   `json:"client_secret"`
}

func (f *ClientFetcher) Fetch(ctx context.Context, raw string) (MCPClient, error) {
	u, err := CheckClientURL(raw)
	if err != nil {
		return MCPClient{}, err
	}
	timeout := MetadataTimeout
	if f.Timeout > 0 {
		timeout = f.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr := &http.Transport{
		DialContext:            f.dial,
		TLSClientConfig:        &tls.Config{RootCAs: f.RootCAs, MinVersion: tls.VersionTLS12},
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
		TLSHandshakeTimeout:    timeout,
		ResponseHeaderTimeout:  timeout,
	}
	defer tr.CloseIdleConnections()
	hc := &http.Client{
		Transport:     tr,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return MCPClient{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return MCPClient{}, fmt.Errorf("fetch client metadata: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return MCPClient{}, fmt.Errorf("fetch client metadata: %s", resp.Status)
	}
	if resp.ContentLength > MetadataMaxBytes {
		return MCPClient{}, fmt.Errorf("client metadata exceeds %d bytes", MetadataMaxBytes)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MetadataMaxBytes+1))
	if err != nil {
		return MCPClient{}, fmt.Errorf("fetch client metadata: %w", err)
	}
	if len(body) > MetadataMaxBytes {
		return MCPClient{}, fmt.Errorf("client metadata exceeds %d bytes", MetadataMaxBytes)
	}
	var doc ClientDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return MCPClient{}, fmt.Errorf("client metadata is not a JSON client document: %w", err)
	}
	return CheckClientDocument(raw, doc)
}

func CheckClientDocument(fetched string, doc ClientDocument) (MCPClient, error) {
	switch {
	case doc.ClientID != fetched:
		return MCPClient{}, errors.New("client metadata client_id is not the URL it was fetched from")
	case doc.TokenEndpointAuthMethod != "none" || doc.ClientSecret != "":
		return MCPClient{}, errors.New("client metadata must declare token_endpoint_auth_method none")
	}
	grants, err := grantTypes(doc.GrantTypes)
	if err != nil {
		return MCPClient{}, err
	}
	if err := responseTypes(doc.ResponseTypes); err != nil {
		return MCPClient{}, err
	}
	if err := redirectURIs(doc.RedirectURIs); err != nil {
		return MCPClient{}, err
	}
	return MCPClient{ID: fetched, Name: ClientName(doc.ClientName), RedirectURIs: doc.RedirectURIs, GrantTypes: grants}, nil
}
