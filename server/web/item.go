package web

import (
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/web/assets"
)

var forgeHosts = map[string]bool{"github.com": true, "gitlab.com": true, "dev.azure.com": true, "bitbucket.org": true}

var (
	forgeSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	forgeCommit  = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	forgeBranch  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

type Forge struct {
	Host  string
	Parts []string
}

func ParseForge(origin string) (Forge, bool) {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" ||
		u.Opaque != "" || !forgeHosts[u.Host] {
		return Forge{}, false
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), "/")
	want := 2
	if u.Host == "dev.azure.com" {
		if len(parts) != 4 || parts[2] != "_git" {
			return Forge{}, false
		}
		parts = []string{parts[0], parts[1], parts[3]}
		want = 3
	}
	if len(parts) != want {
		return Forge{}, false
	}
	for _, p := range parts {
		if !forgeSegment.MatchString(p) || strings.Contains(p, "..") {
			return Forge{}, false
		}
	}
	return Forge{Host: u.Host, Parts: parts}, true
}

func (f Forge) repo() string {
	if f.Host == "dev.azure.com" {
		return "https://dev.azure.com/" + url.PathEscape(f.Parts[0]) + "/" + url.PathEscape(f.Parts[1]) + "/_git/" + url.PathEscape(f.Parts[2])
	}
	return "https://" + f.Host + "/" + url.PathEscape(f.Parts[0]) + "/" + url.PathEscape(f.Parts[1])
}

func (f Forge) Branch(branch string) string {
	if !forgeBranch.MatchString(branch) || strings.Contains(branch, "..") {
		return ""
	}
	escaped := strings.Join(escapeEach(strings.Split(branch, "/")), "/")
	switch f.Host {
	case "github.com":
		return f.repo() + "/tree/" + escaped
	case "gitlab.com":
		return f.repo() + "/-/tree/" + escaped
	case "bitbucket.org":
		return f.repo() + "/src/" + escaped
	default:
		return f.repo() + "?version=" + url.QueryEscape("GB"+branch)
	}
}

func (f Forge) Commit(revision string) string {
	if !forgeCommit.MatchString(revision) {
		return ""
	}
	switch f.Host {
	case "gitlab.com":
		return f.repo() + "/-/commit/" + revision
	case "bitbucket.org":
		return f.repo() + "/commits/" + revision
	default:
		return f.repo() + "/commit/" + revision
	}
}

func escapeEach(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = url.PathEscape(p)
	}
	return out
}

func ForgeLinks(origin, branch, revision string) (string, string) {
	f, ok := ParseForge(origin)
	if !ok {
		return "", ""
	}
	return f.Branch(branch), f.Commit(revision)
}

type RouteStep struct {
	Station string
	Current bool
}

type Rendered struct {
	HTML  template.HTML
	Large bool
	Href  string
	Size  int
}

type EvidenceRow struct {
	frame.ItemEvidence
	Href string
}

type ItemView struct {
	Slug, Home, Stories, Events string
	RequestBase                 string
	frame.Item
	Steps                    []RouteStep
	BranchHref, RevisionHref string
	PushedHref               string
	Seq                      uint64
	Head                     string
	ParentHref               string
	IntentText, BodyText     Rendered
	Blobs                    []EvidenceRow
	Who, Tone                string
	V1                       *V1View
	Inbox                    *InboxView
}

type V1Attachment struct {
	factory.ImportAttachment
	Href string
}

type V1View struct {
	frame.V1History
	HistoryHref string
	Files       []V1Attachment
}

type RevisionRow struct {
	Seq                      uint64
	Number                   int
	Op, At, Actor, Host, Why string
}

type ConfirmForm struct {
	Action, CSRF string
}

func ConfirmPath(slug, id string) string { return ItemPath(slug, id) + "/confirm" }

type InboxView struct {
	State            string
	Revision         int
	RaisedBy         string
	RaisedAt         string
	Confirm          *ConfirmForm
	ConfirmNote      string
	Reason           string
	Findings         []string
	FindingsRevision int
	Revisions        []RevisionRow
	Revise           *StoryForm
	Message          string
}

func ItemPath(slug, id string) string { return StoriesPath(slug) + "/" + url.PathEscape(id) }

func BlobPath(slug, sum string) string {
	return FactoryPath(slug) + "/blobs/" + strings.TrimPrefix(sum, "sha256:")
}

func render(src, href string) Rendered {
	if len(src) > InlineLimit {
		return Rendered{Large: true, Href: href, Size: len(src)}
	}
	return Rendered{HTML: Markdown(src)}
}

func ItemOf(slug string, it frame.Item, seq uint64, head string) ItemView {
	v := ItemView{Slug: slug, Home: FactoryPath(slug), Stories: StoriesPath(slug), Events: ItemPath(slug, it.ID) + "/events",
		RequestBase: FactoryPath(slug) + "/requests/",
		Item:        it, Seq: seq, Head: head}
	if it.FollowUpOf != nil {
		v.ParentHref = ItemPath(slug, it.FollowUpOf.ID)
	}
	v.IntentText = render(it.Intent, ItemPath(slug, it.ID)+"/intent")
	v.BodyText = render(it.Body, ItemPath(slug, it.ID)+"/body")
	for _, e := range it.Evidence {
		v.Blobs = append(v.Blobs, EvidenceRow{ItemEvidence: e, Href: BlobPath(slug, e.Digest)})
	}
	if h := it.V1; h != nil {
		v.V1 = &V1View{V1History: *h, HistoryHref: BlobPath(slug, h.History)}
		for _, a := range h.Attachments {
			v.V1.Files = append(v.V1.Files, V1Attachment{ImportAttachment: a, Href: BlobPath(slug, a.SHA256)})
		}
	}
	for _, st := range it.Route {
		v.Steps = append(v.Steps, RouteStep{Station: st, Current: st == it.Station})
	}
	v.Tone = StateTone(it.State)
	if l := it.Lease; l != nil && l.Live {
		v.Who = l.Owner
		if l.Session != "" {
			v.Who += " (session " + l.Session + ")"
		}
	}
	v.BranchHref, v.RevisionHref = ForgeLinks(it.Origin, it.Branch, it.Revision)
	_, v.PushedHref = ForgeLinks(it.Origin, it.Branch, it.Pushed)
	return v
}

var itemPage = page("item", `<h1><a href="{{.Home}}">{{.Slug}}</a>: <a href="{{.Stories}}">stories</a>: {{.ID}}</h1>
<p><strong>{{.Title}}</strong></p>
<div class="table-scroll"><table class="item">
<tbody>
<tr><th>Id</th><td>{{.ID}}</td></tr>
<tr><th>Kind</th><td>{{template "value" .Kind}}</td></tr>
<tr><th>Member</th><td>{{template "value" .Member}}</td></tr>
<tr><th>Who</th><td>{{template "value" .Who}}</td></tr>
<tr><th>Workflow</th><td>{{template "value" .Workflow}}{{if .Version}} version {{.Version}}{{end}}</td></tr>
<tr><th>State</th><td><span class="badge tone-{{.Tone}}">{{.State}}</span></td></tr>
{{with .FollowUpOf}}<tr><th>Follow-up of</th><td class="follow-up-of wrap"><a href="{{$.ParentHref}}">{{.ID}}</a> ({{.State}}){{if .Title}} {{.Title}}{{end}}</td></tr>
{{end}}
<tr><th>Station</th><td>{{template "value" .Station}}</td></tr>
<tr><th>Route</th><td class="route">{{range $i, $s := .Steps}}{{if $i}} → {{end}}{{if $s.Current}}<strong aria-current="step">{{$s.Station}}</strong>{{else}}{{$s.Station}}{{end}}{{else}}{{template "value" ""}}{{end}}</td></tr>
<tr><th>Lease</th><td>{{with .Lease}}{{.Owner}} epoch {{.Epoch}} until {{.Until}} ({{if .Live}}live{{else}}expired{{end}}){{else}}none{{end}}</td></tr>
<tr><th>Branch</th><td>{{if .Branch}}{{if .BranchHref}}<a href="{{.BranchHref}}" rel="noreferrer">{{.Branch}}</a>{{else}}{{.Branch}}{{end}}{{else}}{{template "value" ""}}{{end}}{{if .Pushed}} at {{if .PushedHref}}<a href="{{.PushedHref}}" rel="noreferrer">{{.Pushed}}</a>{{else}}{{.Pushed}}{{end}}{{end}}</td></tr>
<tr><th>Revision</th><td>{{if .Revision}}{{if .RevisionHref}}<a href="{{.RevisionHref}}" rel="noreferrer">{{.Revision}}</a>{{else}}{{.Revision}}{{end}}{{else}}{{template "value" ""}}{{end}}</td></tr>
</tbody>
</table></div>
{{with .Inbox}}<section class="inbox">
<h2>Inbox</h2>
<div class="table-scroll"><table class="item">
<tbody>
<tr><th>Inbox state</th><td>{{.State}}</td></tr>
<tr><th>Current revision</th><td>{{.Revision}}</td></tr>
{{if .RaisedBy}}<tr><th>Raised by</th><td>{{.RaisedBy}} at {{.RaisedAt}}</td></tr>
{{end}}{{if .Reason}}<tr><th>Why</th><td class="wrap">{{.Reason}}</td></tr>
{{end}}</tbody>
</table></div>
{{if .Findings}}<h3>Findings on revision {{.FindingsRevision}}</h3>
<ul class="findings">
{{range .Findings}}<li>{{.}}</li>
{{end}}</ul>
{{end}}<h3>Revision history</h3>
<div class="table-scroll"><table class="revisions">
<thead><tr><th class="num">Revision</th><th>Event</th><th class="num">Time</th><th>By</th><th>Host</th><th class="wrap">Why</th></tr></thead>
<tbody>
{{range .Revisions}}<tr><td class="num">{{.Number}}</td><td>#{{.Seq}} {{.Op}}</td><td class="num">{{template "value" .At}}</td><td>{{template "value" .Actor}}</td><td>{{template "value" .Host}}</td><td class="wrap">{{template "value" .Why}}</td></tr>
{{end}}</tbody>
</table></div>
{{if .ConfirmNote}}<p>{{.ConfirmNote}}</p>
{{end}}{{if .Message}}<p>{{.Message}}</p>
{{end}}{{with .Confirm}}<h3>Confirm</h3>
<p>Raising never queues a story; confirm does. This story waits unconfirmed: no driver claims it until a principal with role orchestrator, operator or owner confirms it.</p>
<form method="post" action="{{.Action}}" class="confirm">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<button type="submit">Confirm</button>
</form>
{{end}}{{with .Revise}}<h3>Revise</h3>
<form method="post" action="{{.Action}}" class="story">
{{template "storyinputs" .}}</form>
{{end}}</section>
{{end}}<h2>Intent</h2>
{{if .Intent}}{{template "rendered" .IntentText}}{{else}}<p>No intent recorded.</p>{{end}}
{{if .Body}}<h2>Story</h2>
{{template "rendered" .BodyText}}
{{end}}<h2>Acceptance criteria</h2>
{{if .Criteria}}<ul class="criteria">
{{range .Criteria}}<li><strong>{{.ID}}</strong> {{.Text}}</li>
{{end}}</ul>
{{else}}<p>No acceptance criteria.</p>
{{end}}<h2>Hold</h2>
{{with .Hold}}<div class="table-scroll"><table class="item">
<tbody>
<tr><th>Station</th><td>{{template "value" .Station}}</td></tr>
<tr><th>Obligation</th><td>{{template "value" .Obligation}}</td></tr>
<tr><th>Reason</th><td class="wrap">{{template "value" .Reason}}</td></tr>
<tr><th>Recovery role</th><td>{{template "value" .Role}}</td></tr>
<tr><th>Recovery</th><td class="wrap">{{template "value" .Recovery}}</td></tr>
</tbody>
</table></div>
{{else}}<p>Not held.</p>
{{end}}<h2>Waits</h2>
{{if .Waits}}<div class="table-scroll"><table class="waits">
<thead><tr><th>Event</th><th>Gate</th><th class="wrap">Cause</th><th class="num">Resets</th><th class="num">Since</th></tr></thead>
<tbody>
{{range .Waits}}<tr><td>{{if .Current}}now{{else}}#{{.Seq}}{{end}}</td><td>{{template "value" .Gate}}</td><td class="wrap">{{template "value" .Cause}}</td><td class="num">{{template "value" .Reset}}</td><td class="num">{{template "value" .Since}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No waits.</p>
{{end}}<h2>Route taken</h2>
{{if .Transitions}}<div class="table-scroll"><table class="transitions">
<thead><tr><th class="num">Seq</th><th class="num">Time</th><th>Transition</th><th>To station</th><th>By</th></tr></thead>
<tbody>
{{range .Transitions}}<tr><td class="num">#{{.Seq}}</td><td class="num">{{template "value" .At}}</td><td>{{.Op}}</td><td>{{.Station}}</td><td>{{template "value" .By}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No transition recorded.</p>
{{end}}<h2>Review rounds</h2>
{{range .Presentations}}<section class="presentation">
<h3>#{{.Seq}} at {{.Station}}, round {{.Round}}</h3>
<p>Revision <code>{{.Revision}}</code> on base <code>{{or .Base "-"}}</code>{{if .By}} by {{.By}}{{end}}{{if .At}} at {{.At}}{{end}}</p>
{{if .Gates}}<div class="table-scroll"><table class="gates">
<thead><tr><th>Result</th><th>Gate</th><th>Kind</th><th>Mode</th><th>Result</th><th class="wrap">Cause</th><th class="num">Queued ms</th><th class="num">Run ms</th><th>Evidence</th></tr></thead>
<tbody>
{{range .Gates}}<tr><td>#{{.Seq}}</td><td>{{.Gate}}</td><td>{{.Kind}}</td><td>{{.Mode}}</td><td>{{.Result}}</td><td class="wrap">{{template "value" .Cause}}{{if .Reset}} until {{.Reset}}{{end}}</td><td class="num">{{.QueuedMS}}</td><td class="num">{{.MS}}</td><td>{{if .Output}}<code>{{.Output}}</code>{{else}}{{template "value" ""}}{{end}}</td></tr>
{{range .Judges}}<tr class="judge"><td></td><td colspan="8">reviewer {{or .Agent "-"}}{{if .Family}} ({{.Family}}){{end}}: <strong>{{or .Result "-"}}</strong>; prompt <code>{{or .Prompt "-"}}</code> context <code>{{or .Context "-"}}</code>{{if .Output}} output <code>{{.Output}}</code>{{end}}{{if .Findings}}<ul class="findings">{{range .Findings}}<li><strong>{{.ID}}</strong> [{{or .Scope "-"}}] {{.Text}}</li>{{end}}</ul>{{end}}</td></tr>
{{end}}{{range .Findings}}<tr class="finding"><td></td><td colspan="8">finding <strong>{{.ID}}</strong> [{{or .Scope "-"}}] {{.Text}}</td></tr>
{{end}}{{end}}</tbody>
</table></div>
{{else}}<p>No gate results yet.</p>
{{end}}</section>
{{else}}<p>Not presented.</p>
{{end}}{{if .Unpresented}}<h3>Gate results outside a presentation</h3>
<div class="table-scroll"><table class="unpresented">
<thead><tr><th>Result</th><th>Station</th><th>Gate</th><th>Kind</th><th>Mode</th><th>Result</th><th>Revision</th><th class="wrap">Cause</th><th class="num">Queued ms</th><th class="num">Run ms</th><th>Evidence</th></tr></thead>
<tbody>
{{range .Unpresented}}<tr><td>#{{.Seq}}</td><td>{{template "value" .Station}}</td><td>{{.Gate}}</td><td>{{.Kind}}</td><td>{{.Mode}}</td><td>{{.Result}}</td><td>{{if .Revision}}<code>{{.Revision}}</code>{{else}}{{template "value" ""}}{{end}}{{if .Base}} on <code>{{.Base}}</code>{{end}}</td><td class="wrap">{{template "value" .Cause}}{{if .Reset}} until {{.Reset}}{{end}}</td><td class="num">{{.QueuedMS}}</td><td class="num">{{.MS}}</td><td>{{if .Output}}<code>{{.Output}}</code>{{else}}{{template "value" ""}}{{end}}</td></tr>
{{range .Judges}}<tr class="judge"><td></td><td colspan="10">judge {{or .Agent "-"}}: prompt <code>{{or .Prompt "-"}}</code> context <code>{{or .Context "-"}}</code>{{if .Output}} output <code>{{.Output}}</code>{{end}}</td></tr>
{{end}}{{range .Findings}}<tr class="finding"><td></td><td colspan="10">finding <strong>{{.ID}}</strong> [{{or .Scope "-"}}] {{.Text}}</td></tr>
{{end}}{{end}}</tbody>
</table></div>
{{end}}<h2>Requests</h2>
{{if .Requests}}<div class="table-scroll"><table class="requests">
<thead><tr><th>Request</th><th>Kind</th><th class="wrap">Question</th><th class="wrap">Options</th><th>Screening</th><th>Status</th><th class="wrap">Answer</th><th>Answered by</th></tr></thead>
<tbody>
{{range .Requests}}<tr><td><a href="{{$.RequestBase}}{{.ID}}">{{.ID}}</a></td><td>{{.Kind}}</td><td class="wrap">{{.Question}}</td><td class="wrap">{{range $i, $o := .Choices}}{{if $i}}; {{end}}{{$o.ID}}{{if $o.Label}} ({{$o.Label}}){{end}}{{else}}{{template "value" ""}}{{end}}</td><td>{{if .Verdict}}{{.Verdict}}{{if .Screener}} by {{.Screener}}{{end}}{{else if .Unscreened}}unscreened{{else}}{{template "value" ""}}{{end}}</td><td>{{.Status}}</td><td class="wrap">{{template "value" .Answer}}</td><td>{{template "value" .AnsweredBy}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No requests raised on this item.</p>
{{end}}{{with .V1}}<section class="v1-history">
<h2>1.x history (read-only)</h2>
<p>Imported from 1.x item <code>{{.ID}}</code> (status {{or .Status "-"}}, recorded {{.State}}) at #{{.Seq}}.{{if .Unverified}} <strong>Unverified:</strong> its 1.x hash chain did not verify.{{else}} Its 1.x hash chain verified.{{end}} <a href="{{.HistoryHref}}">The 1.x events</a>.</p>
{{if .Loaded}}{{if .Events}}<div class="table-scroll"><table class="v1-events">
<thead><tr><th class="num">Seq</th><th class="num">At</th><th>Actor</th><th>Kind</th><th class="wrap">Payload</th></tr></thead>
<tbody>
{{range .Events}}<tr><td class="num">{{.Seq}}</td><td class="num">{{template "value" .At}}</td><td>{{template "value" .Actor}}</td><td>{{.Kind}}</td><td class="wrap">{{if .Payload}}<code>{{.Payload}}</code>{{else}}{{template "value" ""}}{{end}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No 1.x events.</p>
{{end}}{{else}}<p>The 1.x events are not held here.</p>
{{end}}<h3>1.x attachments</h3>
{{if .Files}}<ul class="v1-attachments">
{{range .Files}}<li>{{.Name}}{{if .MediaType}} ({{.MediaType}}){{end}} <a href="{{.Href}}"><code>{{.SHA256}}</code></a></li>
{{end}}</ul>
{{else}}<p>No 1.x attachments.</p>
{{end}}</section>
{{end}}<h2>Evidence</h2>
{{if .Blobs}}<ul class="evidence">
{{range .Blobs}}<li>#{{.Seq}} {{.Op}}{{if .Gate}} gate {{.Gate}}{{end}}{{if .Station}} at {{.Station}}{{end}} {{.Field}} <a href="{{.Href}}"><code>{{.Digest}}</code></a></li>
{{end}}</ul>
{{else}}<p>No evidence blobs cited.</p>
{{end}}<p><a href="{{.Events}}">Events of {{.ID}}</a></p>
<p class="head">Shown at ledger sequence {{.Seq}}, head <code>{{.Head}}</code>.</p>
{{define "rendered"}}{{if .Large}}<p class="large">Over 256 KiB ({{.Size}} bytes), not shown here: <a href="{{.Href}}">download it</a>.</p>{{else}}<div class="markdown">
{{.HTML}}</div>{{end}}{{end}}`+storyInputs)

func ItemPage(w http.ResponseWriter, status int, v ItemView) {
	csp := assets.CSP
	if v.Inbox != nil && (v.Inbox.Revise != nil || v.Inbox.Confirm != nil) {
		csp += "; form-action 'self'"
	}
	headers(w, csp)
	w.WriteHeader(status)
	_ = itemPage.Execute(w, struct {
		Layout assets.Layout
		ItemView
	}{layout(w, "Satelle: "+v.Slug+" "+v.ID, true, ""), v})
}

const EventsPerPage = 100

type EventRow struct {
	Seq                                     uint64
	At, Actor, ActorKind, Host, Session, Op string
	Item, ItemHref, Station                 string
	Epoch                                   uint64
	Evidence, Prev, Hash                    string
}

type Chain struct {
	Seq       uint64
	Head      string
	Checked   string
	CheckedTo uint64
	Verify    string
	Result    string
	Broken    uint64
	Failed    string
	Stale     string
}

type EventsView struct {
	Slug, Home, Title, Action string
	Op, Actor, Item           string
	ItemFilter                bool
	Rows                      []EventRow
	Next                      string
	Export                    string
	Chain                     *Chain
}

var eventsPage = page("events", `<h1><a href="{{.Home}}">{{.Slug}}</a>: {{.Title}}</h1>
{{with .Chain}}<section class="chain">
{{if .Stale}}<p role="alert">Stale: the ledger on disk did not verify, so this is the last verified snapshot. {{.Stale}}</p>
{{end}}<p>chain verified from 1 to {{.Seq}}, head <code>{{.Head}}</code></p>
{{if .Failed}}<p role="alert" class="failed">The last full check failed at {{.Failed}}</p>
{{end}}<p>Last full check that passed {{or .Checked "not yet run"}}{{if .Checked}} (from 1 to {{.CheckedTo}}){{end}}. <a href="{{.Verify}}">Verify now</a></p>
{{if .Result}}<p role="status" class="verify">{{.Result}}</p>
{{end}}</section>
{{end}}<form method="get" action="{{.Action}}" class="filters">
<label>Op <input name="op" value="{{.Op}}"></label>
<label>Actor <input name="actor" value="{{.Actor}}"></label>
{{if .ItemFilter}}<label>Item <input name="item" value="{{.Item}}"></label>
{{end}}<button type="submit">Filter</button> <a href="{{.Action}}">Clear</a>
</form>
{{if .Rows}}<div class="table-scroll"><table class="events">
<thead><tr><th class="num">Seq</th><th class="num">Time</th><th>Actor</th><th>Actor kind</th><th>Host</th><th>Session</th><th>Op</th><th>Item</th><th>Station</th><th class="num">Epoch</th><th>Evidence digest</th><th>Previous hash</th><th>Hash</th></tr></thead>
<tbody>
{{range .Rows}}<tr><td class="num">{{.Seq}}</td><td class="num">{{template "value" .At}}</td><td>{{template "value" .Actor}}</td><td>{{template "value" .ActorKind}}</td><td>{{template "value" .Host}}</td><td>{{template "value" .Session}}</td><td>{{template "value" .Op}}</td><td>{{if .ItemHref}}<a href="{{.ItemHref}}">{{.Item}}</a>{{else}}{{template "value" .Item}}{{end}}</td><td>{{template "value" .Station}}</td><td class="num">{{.Epoch}}</td><td>{{if .Evidence}}<code>{{.Evidence}}</code>{{else}}{{template "value" ""}}{{end}}</td><td>{{if .Prev}}<code>{{.Prev}}</code>{{else}}{{template "value" ""}}{{end}}</td><td><code>{{.Hash}}</code></td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p>No event matches.</p>
{{end}}{{if .Next}}<p><a href="{{.Next}}" rel="next">Next page</a></p>
{{end}}{{if .Export}}<p><a href="{{.Export}}">Canonical events (JSON lines)</a></p>
{{end}}`)

func Events(w http.ResponseWriter, status int, v EventsView) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = eventsPage.Execute(w, struct {
		Layout assets.Layout
		EventsView
	}{layout(w, "Satelle: "+v.Slug+" "+v.Title, true, ""), v})
}

const BlobCSP = "default-src 'none'; sandbox"

func Body(w http.ResponseWriter, name string, data []byte) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", BlobCSP)
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	if utf8.Valid(data) {
		h.Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
