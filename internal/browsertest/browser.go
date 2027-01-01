package browsertest

import (
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const DefaultReferrerPolicy = "strict-origin-when-cross-origin"

var referrerPolicies = map[string]bool{
	"no-referrer": true, "no-referrer-when-downgrade": true, "same-origin": true, "origin": true,
	"strict-origin": true, "origin-when-cross-origin": true, "strict-origin-when-cross-origin": true, "unsafe-url": true,
}

type Browser struct {
	OmitsFetchMetadata bool

	t      testing.TB
	client *http.Client
}

type Page struct {
	URL    *url.URL
	Status int
	Header http.Header
	Body   string
	Sent   http.Header

	method    string
	initiator string
	chain     []*url.URL
}

func New(t testing.TB, transport http.RoundTripper) *Browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &Browser{t: t, client: &http.Client{
		Transport:     transport,
		Jar:           trustworthyJar{jar},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *Browser) Open(raw string) *Page {
	b.t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		b.t.Fatalf("browser: open %q: %v", raw, err)
	}
	return b.send("GET", "", []*url.URL{u}, nil, "", "")
}

func (b *Browser) Click(p *Page, text string) *Page {
	b.t.Helper()
	href, ok := p.Link(text)
	if !ok {
		b.t.Fatalf("browser: %s has no link %q:\n%s", p.URL, text, p.Body)
	}
	return b.send("GET", Origin(p.URL), []*url.URL{p.URL.ResolveReference(href)}, nil, "", "")
}

func (b *Browser) Submit(p *Page, action string, values url.Values) *Page {
	b.t.Helper()
	ref, err := url.Parse(action)
	if err != nil {
		b.t.Fatalf("browser: form action %q: %v", action, err)
	}
	form, ok := p.Form(action)
	if !ok {
		b.t.Fatalf("browser: %s has no form posting to %s:\n%s", p.URL, p.URL.ResolveReference(ref), p.Body)
	}
	for k, v := range values {
		form[k] = v
	}
	return b.Post(p, action, form)
}

func (b *Browser) Post(p *Page, action string, form url.Values) *Page {
	b.t.Helper()
	return b.post(p, action, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
}

type File struct {
	Name, Type string
	Content    io.Reader
}

func (b *Browser) Upload(p *Page, action, field string, values url.Values, files ...File) *Page {
	b.t.Helper()
	form, ok := p.Form(action)
	if !ok {
		b.t.Fatalf("browser: %s has no form posting to %s:\n%s", p.URL, action, p.Body)
	}
	token := form["form"]
	delete(form, "form")
	for k, v := range values {
		form[k] = v
	}
	in, out := io.Pipe()
	defer in.Close()
	w := multipart.NewWriter(out)
	go func() {
		out.CloseWithError(func() error {
			for _, v := range token {
				if err := w.WriteField("form", v); err != nil {
					return err
				}
			}
			for name, all := range form {
				for _, v := range all {
					if err := w.WriteField(name, v); err != nil {
						return err
					}
				}
			}
			for _, f := range files {
				part, err := w.CreatePart(textproto.MIMEHeader{
					"Content-Disposition": {mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": f.Name})}, "Content-Type": {f.Type}})
				if err != nil {
					return err
				}
				if _, err := io.Copy(part, f.Content); err != nil {
					return err
				}
			}
			return w.Close()
		}())
	}()
	return b.post(p, action, in, w.FormDataContentType())
}

func (b *Browser) post(p *Page, action string, body io.Reader, kind string) *Page {
	b.t.Helper()
	ref, err := url.Parse(action)
	if err != nil {
		b.t.Fatalf("browser: form action %q: %v", action, err)
	}
	target := p.URL.ResolveReference(ref)
	origin := RequestOrigin(ReferrerPolicy(p.Header), p.URL, target)
	return b.send("POST", Origin(p.URL), []*url.URL{target}, body, kind, origin)
}

func (b *Browser) Follow(p *Page) *Page {
	b.t.Helper()
	for range 10 {
		switch p.Status {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
		case http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			if p.method != "GET" {
				b.t.Fatalf("browser: %s answered %d to a %s, which this browser does not repeat", p.URL, p.Status, p.method)
			}
		default:
			return p
		}
		loc, err := url.Parse(p.Header.Get("Location"))
		if err != nil || p.Header.Get("Location") == "" {
			b.t.Fatalf("browser: %s redirected to %q", p.URL, p.Header.Get("Location"))
		}
		chain := append(append([]*url.URL(nil), p.chain...), p.URL.ResolveReference(loc))
		p = b.send("GET", p.initiator, chain, nil, "", "")
	}
	b.t.Fatalf("browser: too many redirects from %s", p.URL)
	return nil
}

func (b *Browser) Cookie(base, name string) *http.Cookie {
	b.t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (b *Browser) SetCookie(base string, c *http.Cookie) {
	b.t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		b.t.Fatal(err)
	}
	b.client.Jar.SetCookies(u, []*http.Cookie{c})
}

func (b *Browser) send(method, initiator string, chain []*url.URL, body io.Reader, kind, origin string) *Page {
	b.t.Helper()
	target := chain[len(chain)-1]
	req, err := http.NewRequest(method, target.String(), body)
	if err != nil {
		b.t.Fatalf("browser: %s %s: %v", method, target, err)
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if method != "GET" && method != "HEAD" {
		req.Header.Set("Origin", origin)
	}
	if !b.OmitsFetchMetadata && Trustworthy(target) {
		req.Header.Set("Sec-Fetch-Site", FetchSite(initiator, chain))
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Dest", "document")
	}
	sent := req.Header.Clone()
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("browser: %s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatalf("browser: read %s: %v", target, err)
	}
	p := &Page{URL: target, Status: resp.StatusCode, Header: resp.Header, Body: string(raw), Sent: sent, method: method, initiator: initiator, chain: chain}
	if at := atOnce.FindStringSubmatch(p.Body); at != nil {
		next, err := url.Parse(html.UnescapeString(at[1]))
		if err != nil {
			b.t.Fatalf("browser: %s leads on to %q: %v", target, at[1], err)
		}
		return b.Follow(b.send("GET", Origin(target), []*url.URL{target.ResolveReference(next)}, nil, "", ""))
	}
	return p
}

var atOnce = regexp.MustCompile(`<noscript><meta http-equiv="refresh" content="0; url=([^"]*)"></noscript>`)

func (p *Page) Response() *http.Response {
	return &http.Response{StatusCode: p.Status, Status: fmt.Sprintf("%d %s", p.Status, http.StatusText(p.Status)), Header: p.Header, Request: &http.Request{Method: p.method, URL: p.URL}}
}

func ReferrerPolicy(h http.Header) string {
	policy := ""
	for _, line := range h.Values("Referrer-Policy") {
		for token := range strings.SplitSeq(line, ",") {
			if t := strings.ToLower(strings.TrimSpace(token)); referrerPolicies[t] {
				policy = t
			}
		}
	}
	if policy == "" {
		return DefaultReferrerPolicy
	}
	return policy
}

func RequestOrigin(policy string, page, target *url.URL) string {
	origin := Origin(page)
	switch policy {
	case "no-referrer":
		return "null"
	case "no-referrer-when-downgrade", "strict-origin", "strict-origin-when-cross-origin":
		if page.Scheme == "https" && target.Scheme != "https" {
			return "null"
		}
	case "same-origin":
		if Origin(target) != origin {
			return "null"
		}
	}
	return origin
}

func FetchSite(initiator string, chain []*url.URL) string {
	if initiator == "" {
		return "none"
	}
	site := "same-origin"
	for _, u := range chain {
		if Origin(u) == initiator {
			continue
		}
		site = "same-site"
		if !sameSite(initiator, u) {
			return "cross-site"
		}
	}
	return site
}

func Origin(u *url.URL) string {
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

func sameSite(origin string, u *url.URL) bool {
	o, err := url.Parse(origin)
	return err == nil && strings.EqualFold(o.Scheme, u.Scheme) && strings.EqualFold(o.Hostname(), u.Hostname())
}

func Trustworthy(u *url.URL) bool {
	if strings.EqualFold(u.Scheme, "https") {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type trustworthyJar struct{ http.CookieJar }

func asSecure(u *url.URL) *url.URL {
	if strings.EqualFold(u.Scheme, "https") || !Trustworthy(u) {
		return u
	}
	s := *u
	s.Scheme = "https"
	return &s
}

func (j trustworthyJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.CookieJar.SetCookies(asSecure(u), cookies)
}

func (j trustworthyJar) Cookies(u *url.URL) []*http.Cookie {
	return j.CookieJar.Cookies(asSecure(u))
}

var (
	anchor    = regexp.MustCompile(`(?is)<a\b([^>]*)>(.*?)</a>`)
	formBlock = regexp.MustCompile(`(?is)<form\b([^>]*)>(.*?)</form>`)
	inputTag  = regexp.MustCompile(`(?is)<input\b([^>]*)>`)
	attribute = regexp.MustCompile(`(?is)([a-z][a-z0-9_-]*)\s*=\s*"([^"]*)"`)
	markup    = regexp.MustCompile(`(?s)<[^>]*>`)
	mainBlock = regexp.MustCompile(`(?is)<main\b[^>]*>(.*?)</main>`)
)

func attributes(raw string) map[string]string {
	out := map[string]string{}
	for _, m := range attribute.FindAllStringSubmatch(raw, -1) {
		out[strings.ToLower(m[1])] = html.UnescapeString(m[2])
	}
	return out
}

func (p *Page) content() string {
	if m := mainBlock.FindStringSubmatch(p.Body); m != nil {
		return m[1]
	}
	return p.Body
}

func (p *Page) Link(text string) (*url.URL, bool) {
	for _, m := range anchor.FindAllStringSubmatch(p.content(), -1) {
		if strings.TrimSpace(html.UnescapeString(markup.ReplaceAllString(m[2], ""))) != text {
			continue
		}
		href, ok := attributes(m[1])["href"]
		if !ok {
			continue
		}
		u, err := url.Parse(href)
		if err != nil {
			return nil, false
		}
		return u, true
	}
	return nil, false
}

func (p *Page) Field(name string) string {
	for _, m := range inputTag.FindAllStringSubmatch(p.Body, -1) {
		if a := attributes(m[1]); a["name"] == name {
			return a["value"]
		}
	}
	return ""
}

func (p *Page) Form(action string) (url.Values, bool) {
	ref, err := url.Parse(action)
	if err != nil {
		return nil, false
	}
	target := p.URL.ResolveReference(ref)
	for _, m := range formBlock.FindAllStringSubmatch(p.Body, -1) {
		a := attributes(m[1])
		if !strings.EqualFold(a["method"], "post") {
			continue
		}
		ref, err := url.Parse(a["action"])
		if err != nil || p.URL.ResolveReference(ref).String() != target.String() {
			continue
		}
		values := url.Values{}
		for _, in := range inputTag.FindAllStringSubmatch(m[2], -1) {
			if f := attributes(in[1]); strings.EqualFold(f["type"], "hidden") && f["name"] != "" {
				values.Add(f["name"], f["value"])
			}
		}
		return values, true
	}
	return nil, false
}
