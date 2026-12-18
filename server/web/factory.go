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
	Slug, Href, Principal, Roles, Counts string
}

type FactoriesView struct {
	Waiting   string
	Next      string
	SignedIn  bool
	Principal string
	Factories []FactoryLink
}

var factories = page("factories", `<h1>Your factories</h1>
{{if .Waiting}}<p role="status">This server's factory is {{.Waiting}}.</p>
<p>{{.Next}}</p>
{{else if .Factories}}<p>Signed in as <strong>{{.Principal}}</strong>.</p>
<div class="table-scroll"><table class="factories">
<thead><tr><th>Factory</th><th>Your principal</th><th>Roles</th><th>Counts</th></tr></thead>
<tbody>
{{range .Factories}}<tr><td><a href="{{.Href}}">{{.Slug}}</a></td><td>{{template "value" .Principal}}</td><td>{{template "value" .Roles}}</td><td>{{template "value" .Counts}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>This account is bound to no principal of any factory on this server.</p>
<p>A person is added by a factory's owner with <code>satelle hub invite PRINCIPAL --person --roles R,...</code>, which gives an invitation to redeem here.</p>
{{end}}`)

func Factories(w http.ResponseWriter, status int, v FactoriesView) {
	headers(w, assets.CSP)
	w.WriteHeader(status)
	_ = factories.Execute(w, struct {
		Layout assets.Layout
		FactoriesView
	}{layout("Satelle: your factories", v.SignedIn, FactoriesPath), v})
}

func CountsLine(c frame.Counts) string {
	parts := []string{fmt.Sprintf("%d running", c.Running)}
	if c.Gates > 0 {
		parts = append(parts, fmt.Sprintf("%d gates", c.Gates))
	}
	if c.Waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting", c.Waiting))
	}
	parts = append(parts, fmt.Sprintf("%d held", c.Held), fmt.Sprintf("%d approvals", c.Approvals),
		fmt.Sprintf("%d parked", c.Parked), fmt.Sprintf("%d queued", c.Queued))
	if c.Unplaced > 0 {
		parts = append(parts, fmt.Sprintf("%d unplaced", c.Unplaced))
	}
	parts = append(parts, fmt.Sprintf("%d done", c.Done))
	return strings.Join(parts, "  ")
}

type StoryRow struct {
	ID, Title, Member, Station, State, Progress, Who, Reason string
	Round, Rejections, WouldRefuse                           int
}

type ApprovalRow struct {
	ID, Kind, Item, Question string
}

type Activity struct {
	InProgress []StoryRow
	Held       []StoryRow
	Approvals  []ApprovalRow
	Next       []StoryRow
	More       int
	Queued     int
}

func ActivityOf(f frame.Frame) Activity {
	var a Activity
	var inFlight, backlog []StoryRow
	for _, s := range f.Stories {
		if s.Inbox != "" {
			continue
		}
		switch s.State {
		case "running", "gates", "waiting":
			a.InProgress = append(a.InProgress, row(s))
		case "held":
			if s.Hold == nil || !s.Hold.Parked {
				a.Held = append(a.Held, row(s))
			}
		case "done", "cancelled", "parked":
		default:
			if s.Progress > 0 || s.Rejections > 0 {
				inFlight = append(inFlight, row(s))
			} else {
				backlog = append(backlog, row(s))
			}
		}
	}
	queued := append(inFlight, backlog...)
	if len(queued) > Preview {
		a.More = len(queued) - Preview
		queued = queued[:Preview]
	}
	a.Next, a.Queued = queued, f.Counts.Queued
	for _, ap := range f.Approvals {
		a.Approvals = append(a.Approvals, ApprovalRow{ID: ap.ID, Kind: ap.Kind, Item: ap.Item, Question: ap.Question})
	}
	return a
}

func row(s frame.Story) StoryRow {
	r := StoryRow{ID: s.ID, Title: s.Title, Member: s.Member, Station: cmp.Or(s.Station, "unplaced"), State: s.State,
		Progress: progress(s), Who: who(s), Round: s.Round, Rejections: s.Rejections, WouldRefuse: s.WouldRefuse}
	switch {
	case s.Hold != nil:
		r.Reason = cmp.Or(s.Hold.Reason, s.Obligation)
	case s.Waiting != nil:
		r.Reason = *s.Waiting
	}
	return r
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

type FactoryView struct {
	Slug, Name, Policy, Mode string
	Seq                      uint64
	Head                     string
	Counts                   string
	Hosts                    string
	Activity                 Activity
	Members, Reload, Poll    string
	Stories                  string
}

var factoryHome = page("factory", `{{define "main-data"}} data-live="{{.Poll}}" data-seq="{{.Seq}}"{{end}}<h1>{{.Slug}}</h1>
<p>{{.Name}}{{if .Policy}} · policy <code>{{.Policy}}</code>{{end}} · {{.Mode}} · <a href="{{.Stories}}">Stories</a> · <a href="{{.Members}}">Members</a></p>
<p class="counts">{{.Counts}}</p>
{{if .Hosts}}<p class="hosts">{{.Hosts}}</p>
{{end}}{{with .Activity}}<h2>In progress ({{len .InProgress}})</h2>
{{if .InProgress}}{{template "stories" .InProgress}}{{else}}<p>Nothing in progress.</p>
{{end}}<h2>Held ({{len .Held}})</h2>
{{if .Held}}{{template "stories" .Held}}{{else}}<p>Nothing held.</p>
{{end}}<h2>Approvals waiting ({{len .Approvals}})</h2>
{{if .Approvals}}<div class="table-scroll"><table class="approvals">
<thead><tr><th>Request</th><th>Kind</th><th>Item</th><th class="wrap">Question</th></tr></thead>
<tbody>
{{range .Approvals}}<tr><td>{{.ID}}</td><td>{{template "value" .Kind}}</td><td>{{template "value" .Item}}</td><td class="wrap">{{template "value" .Question}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No approvals waiting.</p>
{{end}}<h2>Next ({{len .Next}} of {{.Queued}} queued)</h2>
{{if .Next}}{{template "stories" .Next}}{{else}}<p>Nothing queued.</p>
{{end}}{{if .More}}<p>+{{.More}} more queued</p>
{{end}}{{end}}<p class="head">Built at ledger sequence {{.Seq}}, head <code>{{.Head}}</code>. <a href="{{.Reload}}">Reload</a></p>
{{define "stories"}}<div class="table-scroll"><table class="stories">
<thead><tr><th>Story</th><th>Member</th><th class="num">Progress</th><th>Station</th><th>State</th><th class="num">r:round/rej</th><th class="num">!:would-refuse</th><th>Who</th><th class="wrap">Title</th></tr></thead>
<tbody>
{{range .}}<tr><td>{{.ID}}</td><td>{{template "value" .Member}}</td><td class="num">{{.Progress}}</td><td>{{template "value" .Station}}</td><td>{{template "value" .State}}</td><td class="num">r{{.Round}}/{{.Rejections}}</td><td class="num">!{{.WouldRefuse}}</td><td>{{template "value" .Who}}</td><td class="wrap">{{.Title}}{{if .Reason}}<br><small>why: {{.Reason}}</small>{{end}}</td></tr>
{{end}}</tbody>
</table></div>
{{end}}`)

func Factory(w http.ResponseWriter, status int, v FactoryView) {
	headers(w, assets.CSP+"; connect-src 'self'")
	w.WriteHeader(status)
	_ = factoryHome.Execute(w, struct {
		Layout assets.Layout
		FactoryView
	}{live(layout("Satelle: "+v.Slug, true, "")), v})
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
	}{layout("Satelle: "+v.Slug+" members", true, ""), v})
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
	}{layout("Satelle: "+v.Slug+" stories", true, ""), v})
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
