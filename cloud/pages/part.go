package pages

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	Sections = "Satelle-Sections"
	Whole    = "whole"

	plainCookie = "satelle-plain"

	ofContent = "content"
	ofMenu    = "menu"

	namesMost  = 8
	tokensMost = 8 << 10
)

var steady = []string{"epics", "flows", "members", "performance", "settings"}

var shownBy = map[string][]string{
	"now":         {"active"},
	"view":        {"needs"},
	"issue":       {"needs"},
	"inbox":       {"inbox"},
	"process":     {"settings", "stories"},
	"stories":     {"stories"},
	"epics":       {"epics"},
	"performance": {"performance"},
	"workflows":   {"flows"},
	"tasks":       {"tasks"},
	"machines":    {"machines"},
	"agents":      {"agents"},
	"status":      {"status"},
	"members":     {"members"},
	"slack":       {"members"},
	"story":       {"values"},
	"act":         {"active", "needs"},
	"asking":      {"active", "needs"},
}

var shownOf = map[string][]string{
	atActions:     {"active", "needs"},
	atQueues:      {"active", "needs", "stories"},
	atAgents:      {"active", "agents", "stories"},
	atEpics:       {"epics", "stories"},
	atPerformance: {"performance"},
	atWorkflows:   {"flows", "stories"},
	atTasks:       {"stories", "tasks"},
	atMachines:    {"active", "load", "machines", "stories"},
	atMembers:     {"members"},
	atSlack:       {"members"},
}

type pieces struct {
	OfContent, OfMenu string
	NoContent, NoMenu bool
}

func inParts(r *http.Request) (p pieces, asked bool) {
	names := strings.Split(r.Header.Get(Sections), ",")
	content, menu := slices.Contains(names, ofContent), slices.Contains(names, ofMenu)
	if !content && !menu {
		return p, false
	}
	return pieces{NoContent: !content, NoMenu: !menu}, true
}

type token struct {
	Versions map[string]int64 `json:"versions"`
	Machines string           `json:"machines,omitempty"`
	Turns    int64            `json:"turns,omitempty"`
	Lag      string           `json:"lag,omitempty"`
}

func (t token) text() string {
	data, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(data)
}

func readToken(text string) (t token, ok bool) {
	if len(text) > tokensMost {
		return t, false
	}
	data, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || json.Unmarshal(data, &t) != nil || len(t.Versions) == 0 || len(t.Versions) > namesMost {
		return token{}, false
	}
	return t, true
}

func moves(names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(steady, name) })
}

func stood(hosts []cloud.Host, names []string, now time.Time) string {
	if !moves(names) {
		return ""
	}
	said, all := []any{}, slices.ContainsFunc(names, store.OfMachines)
	for _, h := range hosts {
		if said = append(said, h.ID, h.Machine); !all {
			continue
		}
		said = append(said, h.Gone, h.Serves, h.Prime)
		for _, a := range h.Agents {
			said = append(said, a.Until.After(now))
		}
	}
	data, _ := json.Marshal(said)
	return digest(data)
}

func lagOf(last, reached, since uint64) string {
	switch {
	case reached < last:
		return fmt.Sprint(last, " ", reached, " ", since)
	case since != 0:
		return fmt.Sprint(since)
	}
	return ""
}

func (t token) due(seen Seen, now time.Time) bool {
	var names []string
	for name, version := range t.Versions {
		if names = append(names, name); seen.Versions[name] > version {
			return true
		}
	}
	return t.Turns != 0 && now.UnixMilli() >= t.Turns || t.Machines != stood(seen.Hosts, names, now) || t.Lag != lagOf(seen.Head, seen.Reached.Sequence, seen.Reached.Since)
}

func (k *kept) tokenOf(now time.Time, names ...string) string {
	t, all := token{Versions: map[string]int64{}, Machines: stood(k.hosts, names, now), Lag: lagOf(k.live.Last, k.live.Sequence, k.live.Since())}, k.live.Versions()
	for _, name := range names {
		t.Versions[name] = all[name]
	}
	if moves(names) {
		if turn := engine.NextTurn(k.applied, k.state, now); !turn.IsZero() {
			t.Turns = turn.UnixMilli()
		}
	}
	return t.text()
}

func (k *kept) sectionsOf(template string, r *http.Request) []string {
	names := slices.Clone(shownBy[template])
	if template == "item" {
		_, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, Root), "/")
		at, _, _ := strings.Cut(rest, "/")
		names = slices.Clone(shownOf[at])
	}
	if k.shown != "" {
		names = append(names, store.SectionOf(k.shown))
	}
	return names
}

func (p *page) versioned(template string, r *http.Request) {
	p.Parts, _ = inParts(r)
	if p.kept.live == nil {
		return
	}
	now := time.Now()
	if names := p.kept.sectionsOf(template, r); !p.Parts.NoContent && len(names) != 0 {
		p.Parts.OfContent = p.kept.tokenOf(now, names...)
	}
	if !p.Parts.NoMenu {
		p.Parts.OfMenu = p.kept.tokenOf(now, "menu")
	}
}

func dueOf(r *http.Request) (tokens map[string]token, named []string, asked bool) {
	tokens = map[string]token{}
	for _, name := range []string{ofContent, ofMenu} {
		if text := r.URL.Query().Get(name); text != "" {
			t, _ := readToken(text)
			tokens[name], asked = t, true
			for section := range t.Versions {
				if store.OfItem(section) {
					named = append(named, section)
				}
			}
		}
	}
	return tokens, named, asked
}

type besides struct{ at string }

func (b besides) here() string { return b.at }

func (h *Pages) menuOf(k *kept, f Factory, factories []Factory, template string, w http.ResponseWriter, r *http.Request) ([]byte, error) {
	p := h.framed(k, f, factories, r)
	title, at := k.entitled(template, p.query)
	p.Content, p.Layout.Keep = besides{at}, keptAs(w, r, template)
	if p.Layout.Title = f.Name; title != "" {
		p.Layout.Title = title + " · " + f.Name
	}
	p.menus()
	p.versioned(template, r)
	body, err := render("menu", p)
	if err == nil {
		err = k.broke
	}
	return body, err
}

func (h *Pages) comesFirst(pattern string) string {
	h.firsts[pattern] = true
	return pattern
}

func (h *Pages) ComesFirst(r *http.Request) bool {
	if _, err := r.Cookie(plainCookie); err == nil || r.Method != http.MethodGet {
		return false
	}
	_, pattern := h.mux.Handler(r)
	return h.firsts[pattern]
}

func (h *Pages) first(template string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("factory")
		if r.Method != http.MethodGet || r.Header.Get(Sections) != "" || r.Header.Get(Refreshes) != "" {
			next(w, r)
			return
		}
		shell := h.source.Shell(r.Context(), name, r.PathValue("item"))
		if shell == nil || template == "story" && shell.Item == nil || !h.source.Access(r.Context(), name).May(engine.RightSee) {
			next(w, r)
			return
		}
		f, all, err := h.locate(r.Context(), name, engine.RightSee)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		body, tag, err := h.reading(w, r, f, all, template, underway{}, "", shell)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		answer(w, r, body, tag)
	}
}

func wholeOf(r *http.Request) string {
	q := r.URL.Query()
	q.Set(Whole, "1")
	return r.URL.EscapedPath() + "?" + q.Encode()
}

func (h *Pages) asWhole(w http.ResponseWriter, r *http.Request) (leads bool) {
	if q := r.URL.Query(); q.Has(Whole) && r.Method == http.MethodGet {
		http.SetCookie(w, &http.Cookie{Name: plainCookie, Value: "1", Path: Root, Secure: strings.HasPrefix(h.site.Base, "https:"), SameSite: http.SameSiteLaxMode})
		_, r.Pattern = h.mux.Handler(r)
		q.Del(Whole)
		to := url.URL{Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: q.Encode()}
		http.Redirect(w, r, to.String(), http.StatusFound)
		return true
	}
	if _, err := r.Cookie(plainCookie); err == nil && r.Header.Get(Sections) == "" {
		r.Header.Set(Sections, Whole)
	}
	return false
}
