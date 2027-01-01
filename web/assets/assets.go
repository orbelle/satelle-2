package assets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed static
var staticFS embed.FS

//go:embed partials/*.html
var partialsFS embed.FS

// Prefix is the URL path every static file is served under.
const Prefix = "/static/"

// CacheControl is sent with every static file: its name carries its
// content hash, so a changed file is a new URL.
const CacheControl = "public, max-age=31536000, immutable"

// Repository is the source repository the footer links.
const Repository = "https://github.com/orbelle/satelle-2"

// types is fixed here rather than read from the host's MIME tables, so
// every build serves the same types.
var types = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".png":   "image/png",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
}

type file struct {
	body []byte
	typ  string
}

var (
	hashed = map[string]string{} // logical name (css/tokens.css) to URL path
	served = map[string]file{}   // URL path to content
)

func init() {
	var names []string
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		names = append(names, strings.TrimPrefix(p, "static/"))
		return nil
	})
	if err != nil {
		panic(err)
	}
	sort.Strings(names)
	// Files other than CSS first: a stylesheet names them (fonts), so its
	// references are rewritten to their hashed paths before it is hashed.
	var css []string
	for _, name := range names {
		if path.Ext(name) == ".css" {
			css = append(css, name)
			continue
		}
		add(name, read(name))
	}
	for _, name := range css {
		body := string(read(name))
		for logical, p := range hashed {
			body = strings.ReplaceAll(body, Prefix+logical, p)
		}
		add(name, []byte(body))
	}
}

func read(name string) []byte {
	b, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

func add(name string, body []byte) {
	sum := sha256.Sum256(body)
	ext := path.Ext(name)
	p := Prefix + strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:5]) + ext
	typ, ok := types[ext]
	if !ok {
		panic(fmt.Sprintf("assets: no content type for %q", name))
	}
	hashed[name] = p
	served[p] = file{body: body, typ: typ}
}

// Path returns the content-hashed URL path of a static file named by its
// path under static/ (css/page.css). It panics on an unknown name, so a
// template that names a missing file fails when it is first rendered.
func Path(name string) string {
	p, ok := hashed[name]
	if !ok {
		panic(fmt.Sprintf("assets: no static file %q", name))
	}
	return p
}

// Paths returns every served URL path, sorted.
func Paths() []string {
	out := make([]string, 0, len(served))
	for p := range served {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Handler serves the static files at their hashed paths (GET and HEAD) with
// CacheControl. Any other path under /static/, an unhashed name included,
// is 404.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		f, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", f.typ)
		h.Set("Cache-Control", CacheControl)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Length", fmt.Sprint(len(f.body)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(f.body)
		}
	})
}

// CSP is the Content-Security-Policy of a page that uses the layout: only
// same-origin scripts, styles, fonts and images, no framing. A page that
// posts a form adds its own form-action.
const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; base-uri 'none'; frame-ancestors 'none'"

// Link is one header navigation link.
type Link struct {
	Href, Label string
	Active      bool
}

type Account struct {
	Name     string
	Email    string
	Settings string
	Clients  string
	SignOut  string
	Form     string
}

func (a Account) Letter() string {
	first, _ := utf8.DecodeRuneInString(a.Name)
	return string(unicode.ToUpper(first))
}

type Switch struct {
	Ask     string
	All     string
	Choices []Choice
}

type Choice struct {
	Name  string
	Href  string
	Here  bool
	Stand *Stand
}

type Stand struct {
	Fault   bool
	Reading bool
	Active  bool
	Waits   int
}

func (s Stand) Says() string {
	if s.Waits == 1 {
		return "1 action waits"
	}
	return fmt.Sprintf("%d actions wait", s.Waits)
}

// Layout is what the partials read: {{template "head" .Layout}},
// {{template "header" .Layout}} and {{template "footer" .Layout}}.
type Layout struct {
	Title   string // the document title
	Home    string // the brand link's href
	Nav     []Link // the header's links, in order
	Version string // the footer's version stamp; "" shows none
	Build   string // the footer's build stamp, shown in place of Version when set
	Styles  []string
	Factory Link
	Switch  *Switch
	Again   string
	Keep    string
	Refused bool
	Account *Account

	Description string
	Canonical   string
	Feed        string
	Picture     string
	GitHub      bool
	Last        Link
}

// Page parses text as a page template that may use the partials and the
// asset function ({{asset "css/page.css"}}).
func Page(name, text string) *template.Template {
	t := template.New(name).Funcs(template.FuncMap{"asset": Path, "repository": func() string { return Repository }})
	t = template.Must(t.ParseFS(partialsFS, "partials/*.html"))
	return template.Must(t.New(name).Parse(text))
}
