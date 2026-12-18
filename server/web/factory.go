package web

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	AwaitingOwner = "awaiting its owner"
	NoPolicy      = "no policy applied yet"
	NotMember     = "not a member of this factory"
	Preview       = 5
	LongPoll      = 25
)

func FactoryPath(slug string) string { return FactoriesPath + "/" + slug }

func NextStep(cause string) string {
	if cause == AwaitingOwner {
		return "The owner signs in here, then seeds the factory's ledger with satelle hub seed URL, or starts it blank with satelle hub init URL."
	}
	return "The owner applies the factory's policy from its control repository with satelle policy apply; the factory appears here once it is applied."
}

type FactoryLink struct {
	Slug, Href, Principal, Roles string
	Counts                       []Badge
}

type FactoriesView struct {
	Waiting   string
	Next      string
	SignedIn  bool
	Principal string
	Factories []FactoryLink
}

var factories = page("factories", `<div class="dash">
<h1>Your factories</h1>
{{if .Waiting}}<p role="status">This server's factory is {{.Waiting}}.</p>
<p>{{.Next}}</p>
{{else if .Factories}}<p class="meta">Signed in as <strong>{{.Principal}}</strong>.</p>
<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Factory</th><th>Your principal</th><th>Roles</th><th>Counts</th></tr></thead>
<tbody>
{{range .Factories}}<tr><td class="name"><a href="{{.Href}}">{{.Slug}}</a></td><td class="name">{{template "value" .Principal}}</td><td class="name">{{template "value" .Roles}}</td><td class="counts">{{if .Counts}}{{template "badges" .Counts}}{{else}}{{template "value" ""}}{{end}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>This account is bound to no principal of any factory on this server.</p>
<p>A person is added by a factory's owner with <code>satelle hub invite PRINCIPAL --person --roles R,...</code>, which gives an invitation to redeem here.</p>
{{end}}</div>
{{define "badges"}}<span class="badges">{{range .}}<span class="badge tone-{{.Tone}}{{if not .Count}} zero{{end}}">{{.Count}} {{.Label}}</span>{{end}}</span>{{end}}`)

func Factories(w http.ResponseWriter, status int, v FactoriesView) {
	headers(w, assets.CSP)
	w.WriteHeader(status)
	_ = factories.Execute(w, struct {
		Layout assets.Layout
		FactoriesView
	}{layout(w, "Satelle: your factories", v.SignedIn, FactoriesPath), v})
}

func progress(s frame.Story) string {
	i, n := slices.Index(s.Route, s.Station), len(s.Route)
	if i < 0 || s.Station == "" {
		return "-/-"
	}
	return fmt.Sprintf("%d/%d", i+1, n)
}

func who(s frame.Story) string {
	if s.Who == nil {
		return ""
	}
	name := cmp.Or(s.Who.Person, s.Who.Agent)
	if s.Who.Host != "" {
		name += "@" + s.Who.Host
	}
	return name
}

type MemberRow struct {
	Name, Origin string
	Control      bool
}

type PrincipalRow struct {
	Name, Kind, Roles string
	Bound             bool
}

type MembersView struct {
	Slug, Home string
	NoPolicy   bool
	Members    []MemberRow
	Principals []PrincipalRow
	Owner      bool
}

const NotRecorded = "not recorded (applied before origins were kept)"

var members = page("members", `<h1><a href="{{.Home}}">{{.Slug}}</a>: members</h1>
<h2>Repositories</h2>
{{if .NoPolicy}}<p>No policy applied yet: the members are the applied policy's.</p>
{{else}}<div class="table-scroll"><table class="members">
<thead><tr><th>Member</th><th>Origin</th><th>Control repository</th></tr></thead>
<tbody>
{{range .Members}}<tr><td>{{.Name}}</td><td>{{template "value" .Origin}}</td><td>{{if .Control}}yes{{else}}no{{end}}</td></tr>
{{end}}</tbody>
</table></div>
{{end}}<h2>Principals</h2>
<div class="table-scroll"><table class="principals">
<thead><tr><th>Principal</th><th>Kind</th><th>Roles</th>{{if .Owner}}<th>Bound</th>{{end}}</tr></thead>
<tbody>
{{range .Principals}}<tr><td>{{.Name}}</td><td>{{template "value" .Kind}}</td><td>{{template "value" .Roles}}</td>{{if $.Owner}}<td>{{if eq .Kind "person"}}{{if .Bound}}bound{{else}}not bound{{end}}{{else}}{{template "value" ""}}{{end}}</td>{{end}}</tr>
{{end}}</tbody>
</table></div>
`)

func Members(w http.ResponseWriter, status int, v MembersView) {
	headers(w, assets.CSP)
	w.WriteHeader(status)
	_ = members.Execute(w, struct {
		Layout assets.Layout
		MembersView
	}{layout(w, "Satelle: "+v.Slug+" members", true, ""), v})
}

func live(l assets.Layout) assets.Layout {
	l.Scripts = []string{"js/live.js"}
	return l
}

func StoriesPath(slug string) string { return FactoryPath(slug) + "/stories" }

type Chip struct {
	State, Href string
	Count       int
	Active      bool
}

type ListRow struct {
	ID, Href, Title, Member, State, Station, Progress, Who, Activity string
	Round, Rejections                                                int
}

type SortLink struct {
	Sort, Href string
	Active     bool
}

type Filter struct {
	Name, Label, Value string
}

type StoriesView struct {
	Slug, Home, Action string
	New                string
	Filters            []Filter
	Tags               []string
	Mine               bool
	Sort, Limit        string
	Sorts              []SortLink
	All                Chip
	Chips              []Chip
	Rows               []ListRow
	Total              int
	Next               string
	Seq                uint64
	Stale              string
}

var stories = page("stories", `<h1><a href="{{.Home}}">{{.Slug}}</a>: stories</h1>
<p><a href="{{.New}}">New story</a></p>
{{if .Stale}}<p role="alert">Stale: the ledger on disk did not verify, so this is the last verified snapshot. {{.Stale}}</p>
{{end}}<form method="get" action="{{.Action}}" class="filters">
{{range .Filters}}<label>{{.Label}} <input name="{{.Name}}" value="{{.Value}}"></label>
{{end}}{{range .Tags}}<label>Tag <input name="tag" value="{{.}}"></label>
{{end}}<label>Tag <input name="tag" value=""></label>
<label><input type="checkbox" name="mine" value="1"{{if .Mine}} checked{{end}}> mine</label>
<input type="hidden" name="sort" value="{{.Sort}}">{{if .Limit}}<input type="hidden" name="limit" value="{{.Limit}}">{{end}}
<button type="submit">Filter</button> <a href="{{.Action}}">Clear</a>
</form>
<p class="chips">{{with .All}}<a href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>all {{.Count}}</a>{{end}}{{range .Chips}} <a href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>{{.State}} {{.Count}}</a>{{end}}</p>
<p>Sort: {{range .Sorts}}<a href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>{{.Sort}}</a> {{end}}· {{.Total}} matching</p>
{{if .Rows}}<div class="table-scroll"><table class="stories">
<thead><tr><th>Story</th><th class="wrap">Title</th><th>Member</th><th>State</th><th>Station</th><th class="num">Progress</th><th class="num">r:round/rej</th><th>Who</th><th class="num">Last activity</th></tr></thead>
<tbody>
{{range .Rows}}<tr><td><a href="{{.Href}}">{{.ID}}</a></td><td class="wrap">{{.Title}}</td><td>{{template "value" .Member}}</td><td>{{template "value" .State}}</td><td>{{template "value" .Station}}</td><td class="num">{{.Progress}}</td><td class="num">r{{.Round}}/{{.Rejections}}</td><td>{{template "value" .Who}}</td><td class="num">{{template "value" .Activity}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No story matches.</p>
{{end}}{{if .Next}}<p><a href="{{.Next}}" rel="next">Next page</a></p>
{{end}}<p class="head">Listed at ledger sequence {{.Seq}}.</p>
`)

func Stories(w http.ResponseWriter, status int, v StoriesView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = stories.Execute(w, struct {
		Layout assets.Layout
		StoriesView
	}{layout(w, "Satelle: "+v.Slug+" stories", true, ""), v})
}

func StoriesOf(slug string, q frame.Query, p frame.Page, stale string) StoriesView {
	base := StoriesPath(slug)
	link := func(v url.Values) string {
		if len(v) == 0 {
			return base
		}
		return base + "?" + v.Encode()
	}
	v := StoriesView{Slug: slug, Home: FactoryPath(slug), Action: base, New: NewStoryPath(slug), Tags: q.Tags, Mine: q.Mine != "",
		Total: p.Total, Seq: p.Seq, Stale: stale}
	if q.Sort != frame.SortActivity {
		v.Sort = q.Sort
	}
	if q.Limit != frame.DefaultLimit {
		v.Limit = fmt.Sprint(q.Limit)
	}
	for _, f := range [][3]string{{"state", "State", q.State}, {"station", "Station", q.Station}, {"member", "Member", q.Member},
		{"kind", "Kind", q.Kind}, {"category", "Category", q.Category}, {"raised_by", "Raised by", q.RaisedBy},
		{"q", "Title", q.Q}, {"id", "Id prefix", q.ID}} {
		v.Filters = append(v.Filters, Filter{Name: f[0], Label: f[1], Value: f[2]})
	}
	all := q
	all.State = ""
	v.All = Chip{State: "all", Href: link(all.Values()), Active: q.State == ""}
	for _, c := range p.Counts {
		chip := q
		chip.State = c.State
		v.All.Count += c.Count
		v.Chips = append(v.Chips, Chip{State: c.State, Count: c.Count, Href: link(chip.Values()), Active: q.State == c.State})
	}
	for _, s := range frame.Sorts {
		sorted := q
		sorted.Sort = s
		v.Sorts = append(v.Sorts, SortLink{Sort: s, Href: link(sorted.Values()), Active: p.Sort == s})
	}
	for _, r := range p.Rows {
		v.Rows = append(v.Rows, ListRow{ID: r.ID, Href: base + "/" + url.PathEscape(r.ID), Title: r.Title, Member: r.Member,
			State: r.State, Station: r.Station, Progress: progress(r.Story), Who: who(r.Story),
			Activity: r.Activity, Round: r.Round, Rejections: r.Rejections})
	}
	if p.Next != "" {
		next := q.Values()
		next.Set("cursor", p.Next)
		v.Next = link(next)
	}
	return v
}
