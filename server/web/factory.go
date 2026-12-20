package web

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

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

type Term struct {
	Key, Value, Href string
}

func (t Term) Text() string {
	if t.Key == "" {
		return t.Value
	}
	return t.Key + ":" + t.Value
}

type TagChip struct {
	Tag, Href string
}

type ListRow struct {
	ID, Href, Title, State, Tone, Progress, Activity string
	Tags                                             []TagChip
	Visits                                           []frame.Visit
}

type StoriesView struct {
	Slug, Home, Action string
	Filter             string
	Terms              []Term
	Limit              string
	All                Chip
	Chips              []Chip
	Rows               []ListRow
	Total              int
	Next               string
	Seq                uint64
	Stale              string
}

const FilterParam = "f"

var filterKeys = map[string]string{"state": "state", "station": "station", "member": "member", "tag": "tag", "order": "sort",
	"kind": "kind", "category": "category", "raised_by": "raised_by", "id": "id", "mine": "mine", "title": "q"}

var orderAliases = map[string]string{"updated": frame.SortActivity, "created": frame.SortRaised}

func FilterQuery(v url.Values) url.Values {
	text, ok := v[FilterParam]
	if !ok {
		return v
	}
	out := url.Values{}
	for key, values := range v {
		if key != FilterParam {
			out[key] = values
		}
	}
	var words []string
	for _, field := range strings.Fields(strings.Join(text, " ")) {
		key, value, found := strings.Cut(field, ":")
		param, known := filterKeys[key]
		switch {
		case !found || !known:
			words = append(words, field)
		case value == "":
		case param == "tag":
			out.Add(param, value)
		case param == "sort":
			out.Set(param, cmp.Or(orderAliases[value], value))
		case param == "q":
			words = append(words, value)
		default:
			out.Set(param, value)
		}
	}
	if len(words) > 0 {
		out.Set("q", strings.Join(words, " "))
	}
	return out
}

var stories = page("stories", `<h1><a href="{{.Home}}">{{.Slug}}</a>: stories</h1>
{{if .Stale}}<p role="alert">Stale: the ledger on disk did not verify, so this is the last verified snapshot. {{.Stale}}</p>
{{end}}<form method="get" action="{{.Action}}" class="filter-box">
<input type="search" name="f" value="{{.Filter}}" aria-label="Filter" placeholder="state:running station:code member:NAME tag:NAME order:id words">
{{if .Limit}}<input type="hidden" name="limit" value="{{.Limit}}">{{end}}<span class="count">{{len .Rows}} / {{.Total}}</span>
</form>
{{if .Terms}}<p class="terms">{{range .Terms}}<a class="term" href="{{.Href}}" title="remove {{.Text}}">{{.Text}} <span aria-hidden="true">×</span></a> {{end}}<a href="{{.Action}}">clear</a></p>
{{end}}<p class="chips">{{with .All}}<a href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>all {{.Count}}</a>{{end}}{{range .Chips}} <a href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>{{.State}} {{.Count}}</a>{{end}}</p>
{{if .Rows}}<div class="table-scroll"><table class="grid-table stories">
<thead><tr><th>ID</th><th class="wrap">Title</th><th>State</th><th>Progress</th><th class="num">Updated</th></tr></thead>
<tbody>
{{range .Rows}}<tr><td class="id"><a href="{{.Href}}">{{.ID}}</a></td><td class="title wrap">{{.Title}}{{if .Tags}}<br><span class="tags">{{range .Tags}}<a class="tag" href="{{.Href}}">{{.Tag}}</a>{{end}}</span>{{end}}</td><td><span class="badge tone-{{.Tone}}">{{.State}}</span></td><td class="pills">{{range .Visits}}<span class="pill{{if .Current}} current{{end}}" title="{{.Station}}: {{.Visits}} visits, {{.Rejections}} rejections">{{.Station}} <b>{{.Visits}}</b>{{if .Rejections}} <span class="rejected">✗{{.Rejections}}</span>{{end}}</span>{{else}}{{.Progress}}{{end}}</td><td class="num">{{if .Activity}}<time datetime="{{.Activity}}">{{.Activity}}</time>{{else}}{{template "value" ""}}{{end}}</td></tr>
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

func termsOf(q frame.Query) []Term {
	var out []Term
	add := func(key, value string) {
		if value != "" {
			out = append(out, Term{Key: key, Value: value})
		}
	}
	add("state", q.State)
	add("station", q.Station)
	add("member", q.Member)
	for _, t := range q.Tags {
		add("tag", t)
	}
	add("kind", q.Kind)
	add("category", q.Category)
	add("raised_by", q.RaisedBy)
	add("id", q.ID)
	if q.Mine != "" {
		add("mine", "me")
	}
	if q.Sort != "" && q.Sort != frame.SortActivity {
		add("order", q.Sort)
	}
	add("", q.Q)
	return out
}

func without(q frame.Query, t Term) frame.Query {
	switch t.Key {
	case "state":
		q.State = ""
	case "station":
		q.Station = ""
	case "member":
		q.Member = ""
	case "tag":
		q.Tags = slices.DeleteFunc(slices.Clone(q.Tags), func(tag string) bool { return tag == t.Value })
	case "kind":
		q.Kind = ""
	case "category":
		q.Category = ""
	case "raised_by":
		q.RaisedBy = ""
	case "id":
		q.ID = ""
	case "mine":
		q.Mine = ""
	case "order":
		q.Sort = frame.SortActivity
	default:
		q.Q = ""
	}
	return q
}

func StoriesOf(slug string, q frame.Query, p frame.Page, stale string) StoriesView {
	base := StoriesPath(slug)
	link := func(v url.Values) string {
		if len(v) == 0 {
			return base
		}
		return base + "?" + v.Encode()
	}
	q.Cursor = ""
	v := StoriesView{Slug: slug, Home: FactoryPath(slug), Action: base, Total: p.Total, Seq: p.Seq, Stale: stale}
	if q.Limit != frame.DefaultLimit {
		v.Limit = fmt.Sprint(q.Limit)
	}
	var text []string
	for _, t := range termsOf(q) {
		t.Href = link(without(q, t).Values())
		v.Terms = append(v.Terms, t)
		text = append(text, t.Text())
	}
	v.Filter = strings.Join(text, " ")
	all := q
	all.State = ""
	v.All = Chip{State: "all", Href: link(all.Values()), Active: q.State == ""}
	for _, c := range p.Counts {
		chip := q
		chip.State = c.State
		v.All.Count += c.Count
		v.Chips = append(v.Chips, Chip{State: c.State, Count: c.Count, Href: link(chip.Values()), Active: q.State == c.State})
	}
	for _, r := range p.Rows {
		row := ListRow{ID: r.ID, Href: base + "/" + url.PathEscape(r.ID), Title: r.Title, State: r.State, Tone: StateTone(r.State),
			Progress: progress(r.Story), Activity: r.Activity, Visits: r.Visits}
		for _, tag := range r.Tags {
			tagged := q
			if !slices.Contains(q.Tags, tag) {
				tagged.Tags = append(slices.Clone(q.Tags), tag)
			}
			row.Tags = append(row.Tags, TagChip{Tag: tag, Href: link(tagged.Values())})
		}
		v.Rows = append(v.Rows, row)
	}
	if p.Next != "" {
		next := q.Values()
		next.Set("cursor", p.Next)
		v.Next = link(next)
	}
	return v
}
