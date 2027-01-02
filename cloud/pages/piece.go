package pages

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
)

type piece struct {
	html   template.HTML
	title  string
	menu   menu
	tags   labels
	behind string
	here   string
	words  string
	again  string
	over   string
	all    bool
	less   bool
	mute   bool
	seen   Seen
	unseen bool
	rows   map[string][]shownRow
	lines  map[string]shownLine
}

var (
	forAll = []string{"now", "stories", "inbox", "machines", "agents", "status", "epics", "performance", "workflows"}
	forOne = []string{"story", "asking", "item", "view", "act", "tasks", "process"}
	heeded = []string{"machines", "status", "item"}
)

func (p *page) alone() {
	p.Layout.Account, p.access.Name, p.access.Cleared = nil, "", nil
}

func (h *Pages) pieceOf(r *http.Request, f Factory, frame page, template string, build build, shared bool) (*piece, error) {
	p, stand, named := frame, frame.access.Stand, actsOf(sentBy(r))
	of := []any{f.ID, template, r.URL.EscapedPath(), r.URL.RawQuery}
	mine := slices.Contains(forOne, template) || template == "stories" && r.URL.Query().Has("mine") || template == "now" && len(named) != 0
	switch {
	case !shared || r.Method != http.MethodGet && r.Method != http.MethodHead:
		stand = store.Stand{}
	case mine:
		of = append(of, h.source.Account(r.Context()), h.who(r.Context(), f.ID), p.access.Name, p.access.Cleared)
		if p.Account != nil {
			of = append(of, p.Account.Name, p.Account.Form)
		}
		if template == "now" {
			of = append(of, named)
		}
	default:
		p.alone()
	}
	if stand != (store.Stand{}) && !slices.Contains(heeded, template) {
		stand.Seen = ""
	}
	v, err := h.shares.get(r.Context(), keyOf(p.access, of...), stand, func(ctx context.Context) (made, error) {
		return h.works(r.Clone(ctx), f, frame, p, template, build)
	})
	one, _ := v.(*piece)
	return one, err
}

func (h *Pages) works(r *http.Request, f Factory, frame, p page, template string, build build) (made, error) {
	one, m := &piece{}, made{}
	tries := func(unread bool) error {
		k, seen, unseen, err := h.starts(r, f, template)
		if one.seen, one.unseen = seen, unseen != nil; err != nil {
			return err
		}
		defer func() { k.closes() }()
		if k.unread = unread; p.Account == nil {
			k.cleared = nil
		}
		if err := h.draws(one, k, f, frame, p, template, build, r); err != nil {
			return err
		}
		m.turn, m.stays = k.turns(nil, time.Now()), !unread && k.steady()
		return k.broke
	}
	err := tries(false)
	if template == "story" && errors.Is(err, errNoHistory) && r.Context().Err() == nil {
		err = tries(true)
	}
	m.value = one
	return m, err
}

func (k *kept) steady() bool { return k.behind() == "" && !k.live.Partly }

func (h *Pages) draws(one *piece, k *kept, f Factory, frame, p page, template string, build build, r *http.Request) (err error) {
	if template == "now" && !r.URL.Query().Has("open") {
		return one.active(k, p, actsOf(sentBy(r)))
	}
	var title string
	var content any
	var acts []cloud.Act
	for last := uint64(math.MaxUint64); ; {
		var found bool
		title, content, found = build(k, r)
		if k.broke != nil {
			return k.broke
		}
		if !found {
			return ErrNotFound
		}
		var about []string
		if on, ok := content.(interface{ about() []string }); ok {
			about = on.about()
		}
		var changed bool
		if acts, changed, err = k.hears(r.Context(), about...); err != nil {
			return err
		}
		if on, ok := content.(asked); ok {
			if _, found := actOf(acts, on.id); !found {
				return ErrNotFound
			}
		}
		if changed {
			title, content, _ = build(k, r)
		}
		if k.head == last || !slices.Contains([]string{"story", "act", "asking"}, template) || !later(acts, k.head) {
			break
		}
		last = k.head
		if err := h.renews(r.Context(), k); err != nil {
			return err
		}
	}
	p.kept, p.Status, p.Hosts, p.Content, p.views, p.applied, p.state, p.settled, p.acts = k, k.status, k.hosts, content, k.views, k.applied, k.state, k.acts, acts
	p.now, p.files = time.Now(), h.site.Files
	one.menu, one.tags = k.bar(), p.labelled()
	p.menu, p.tags = one.menu.of(p.access.Cleared), one.tags
	if p.away, err = h.away(r.Context(), f.ID); err != nil {
		return err
	}
	p.comes(r)
	if p.Account != nil {
		p.person = h.who(r.Context(), f.ID)
		p.who, p.named = p.applied.Person(p.Account.Name)
	}
	if err := p.opened(); err != nil {
		return err
	}
	if template == "now" {
		return one.active(k, p, actsOf(sentBy(r)))
	}
	switch c := content.(type) {
	case thing:
		if to := k.flowAt(c.key); to != "" && to != viewAt(c.at, c.key) {
			return elsewhere(p.Base + to)
		}
		p.Item = p.shown(c)
		title, one.all = p.Item.Title, c.kind == kindMachine
	case question:
		p.Inquiry = p.inquires(c)
		title = p.Inquiry.Title
	case cloud.Issue:
		if to := k.turnedInto(c.Key, c.Began); c.Ended.IsZero() && to != "" {
			return elsewhere(sought(p.keeps(to), p.query.Get("q")))
		}
	}
	if template == "act" {
		switch s := p.Asked(); {
		case s.State == stateWaits && s.Takes == nil:
			one.again = again
		case slices.Contains([]string{stateRefused, stateStands}, s.State):
			one.over = s.ID
		}
	}
	one.title, one.less, one.behind, one.words = title, slices.Contains([]string{"view", "status"}, template), p.Behind(), p.Sought()
	if c, ok := content.(interface{ here() string }); ok {
		one.here = c.here()
	}
	one.mute = template == "github" || template == "members" && r.Method == http.MethodPost
	draws := func() error {
		body, err := draw(template, p)
		one.html = htmlOf(body)
		return err
	}
	l, ok := content.(*list)
	if !ok {
		return draws()
	}
	full := func() ([]byte, error) {
		if err := draws(); err != nil {
			return nil, err
		}
		frame := frame
		frame.dresses(one)
		return render("page", frame)
	}
	body, err := full()
	if err == nil && len(body) > limit {
		_, err = l.shortened(full)
	}
	return err
}

func (one *piece) active(k *kept, p page, sending []string) error {
	one.menu, one.tags, one.behind, one.words, one.here = k.bar(), k.tagged()[""], k.behind(), p.Sought(), k.to("")
	one.title, one.less = "Active", true
	one.rows, one.lines = k.lanes(k.sent), map[string]shownLine{}
	sheet := k.sheet()
	for _, id := range sending {
		if a, found := actOf(k.heard, id); found {
			one.lines[id] = shownLine{sheet.sent(a), sheet.Title(a.About)}
		}
	}
	return k.broke
}

func (one *piece) mark(cleared []uint64, late bool, now time.Time) string {
	if one.unseen {
		return ""
	}
	seen := one.seen
	seen.Cleared = cleared
	return mark(seen, one.all, one.less, late, now)
}

func (p *page) dresses(one *piece) {
	p.head, p.now = one, time.Now()
	p.Layout.Title, p.Layout.Again = one.title+" · "+p.Name, one.again
	p.menu, p.tags, p.Section = one.menu.of(p.access.Cleared), one.tags, one.html
	late, asks := one.behind != "", url.Values{}
	if p.Mark = one.mark(p.access.Cleared, late, p.now); one.mute {
		return
	}
	for name, is := range map[string]bool{"all": one.all, "less": one.less, "late": late} {
		if is {
			asks.Set(name, "1")
		}
	}
	if p.Ask = p.Base + "changes"; len(asks) != 0 {
		p.Ask += "?" + asks.Encode()
	}
}

var ageMark = []byte("\ue000" + rand.Text())

const ageEnd = "\ue001"

func ageAt(at time.Time) string {
	return string(ageMark) + strconv.FormatInt(at.UnixNano(), 10) + ageEnd
}

func aged(body []byte, now time.Time) []byte {
	if !bytes.Contains(body, ageMark) {
		return body
	}
	to := make([]byte, 0, len(body))
	for {
		before, rest, found := bytes.Cut(body, ageMark)
		if to = append(to, before...); !found {
			return to
		}
		at, after, _ := bytes.Cut(rest, []byte(ageEnd))
		nanos, _ := strconv.ParseInt(string(at), 10, 64)
		to, body = append(to, age(now.Sub(time.Unix(0, nanos)))...), after
	}
}

func htmlOf(body []byte) template.HTML { return template.HTML(body) }
