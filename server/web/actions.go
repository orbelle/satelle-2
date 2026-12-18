package web

import (
	"net/http"
	"net/url"

	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	StepForm     = "form"
	StepConfirm  = "confirm"
	StepDone     = "done"
	ReviewAction = "review"
	ApplyAction  = "apply"
)

func RenderText(src string) Rendered { return render(src, "") }

func NewStoryPath(slug string) string { return StoriesPath(slug) + "/new" }

func RevisePath(slug, id string) string { return ItemPath(slug, id) + "/revise" }

func RequestPath(slug, id string) string {
	return FactoryPath(slug) + "/requests/" + url.PathEscape(id)
}

type SectionInput struct {
	Heading, Name, Template, Text string
	Required                      bool
}

type StoryForm struct {
	Slug, Home, Stories, Action, CSRF       string
	Step                                    string
	Title, Member, Workflow, Tags, Category string
	Members, Categories                     []string
	RequireCategory, Shaped, Park           bool
	Sections                                []SectionInput
	Message                                 string
	Body                                    Rendered
	ID, Href, State, Station, Warning       string
	Inbox                                   string
	Revision                                int
	Findings                                []string
	Revise                                  bool
	Why                                     string
}

const storyInputs = `{{define "storyinputs"}}<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>Title <input name="title" value="{{.Title}}" required></label>
<label>Member {{if .Members}}<select name="member">{{if gt (len .Members) 1}}<option value="">choose a member</option>{{end}}{{range .Members}}<option value="{{.}}"{{if eq . $.Member}} selected{{end}}>{{.}}</option>{{end}}</select>{{else}}<input name="member" value="{{.Member}}" placeholder="self">{{end}}</label>
<label>Workflow (optional) <input name="workflow" value="{{.Workflow}}"></label>
<label>Tags <input name="tags" value="{{.Tags}}" placeholder="comma separated"></label>
<label>Category{{if .RequireCategory}} (required){{end}} {{if .Categories}}<select name="category"><option value="">{{if .RequireCategory}}choose a category{{else}}none{{end}}</option>{{range .Categories}}<option value="{{.}}"{{if eq . $.Category}} selected{{end}}>{{.}}</option>{{end}}</select>{{else}}<input name="category" value="{{.Category}}">{{end}}</label>
{{range .Sections}}<label>{{.Heading}}{{if .Required}} (required){{end}}
<textarea name="{{.Name}}" rows="8" placeholder="{{.Template}}">{{.Text}}</textarea></label>
{{end}}{{if .Revise}}<label>Why this revision (required) <textarea name="why" rows="3" required>{{.Why}}</textarea></label>
{{else}}<label><input type="checkbox" name="park" value="on"{{if .Park}} checked{{end}}> Submit parked: the story waits in the inbox until a person unparks it</label>
{{end}}<button type="submit" name="step" value="review">Review</button>
{{end}}`

var storyForm = assets.Page("story-new", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1><a href="{{.Home}}">{{.Slug}}</a>: <a href="{{.Stories}}">stories</a>: {{if .Revise}}revise <a href="{{.Href}}">{{.ID}}</a>{{else}}new story{{end}}</h1>
{{if .Message}}<p role="alert">{{.Message}}</p>
{{end}}{{if eq .Step "done"}}<p role="status">{{if .Revise}}Revised <a href="{{.Href}}">{{.ID}}</a> to revision {{.Revision}}.{{else}}Raised <a href="{{.Href}}">{{.ID}}</a>. Raising never queues a story: it waits unconfirmed in the inbox until a principal with role orchestrator, operator or owner confirms it.{{end}}</p>
<table class="item">
<tbody>
<tr><th>Id</th><td><a href="{{.Href}}">{{.ID}}</a></td></tr>
{{if .Revise}}<tr><th>Revision</th><td>{{.Revision}}</td></tr>
{{end}}<tr><th>State</th><td>{{.State}}</td></tr>
<tr><th>Inbox</th><td>{{or .Inbox "placed"}}</td></tr>
<tr><th>Station</th><td>{{or .Station "-"}}</td></tr>
</tbody>
</table>
{{if .Warning}}<p role="alert">Start gate: {{.Warning}}</p>
{{end}}<h2>Shape findings</h2>
{{if .Findings}}<ul class="findings">
{{range .Findings}}<li>{{.}}</li>
{{end}}</ul>
{{else}}<p>No shape findings.</p>
{{end}}{{else if eq .Step "confirm"}}<p>{{if .Revise}}Revise {{.ID}}?{{else}}Raise this story?{{end}} Nothing is recorded until you confirm.</p>
<table class="item">
<tbody>
<tr><th>Title</th><td>{{.Title}}</td></tr>
<tr><th>Member</th><td>{{or .Member "self"}}</td></tr>
<tr><th>Workflow</th><td>{{or .Workflow "-"}}</td></tr>
<tr><th>Tags</th><td>{{or .Tags "-"}}</td></tr>
<tr><th>Category</th><td>{{or .Category "-"}}</td></tr>
{{if .Revise}}<tr><th>Why</th><td>{{.Why}}</td></tr>
{{else}}<tr><th>Parked</th><td>{{if .Park}}yes: it waits in the inbox until a person unparks it{{else}}no{{end}}</td></tr>
{{end}}</tbody>
</table>
{{template "rendered" .Body}}
<form method="post" action="{{.Action}}">
{{template "fields" .}}<button type="submit" name="step" value="apply">{{if .Revise}}Record the revision{{else}}Raise the story{{end}}</button>
<button type="submit" name="step" value="edit">Edit</button>
</form>
{{else}}<form method="post" action="{{.Action}}" class="story">
{{template "storyinputs" .}}</form>
{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
{{define "fields"}}<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="title" value="{{.Title}}">
<input type="hidden" name="member" value="{{.Member}}">
<input type="hidden" name="workflow" value="{{.Workflow}}">
<input type="hidden" name="tags" value="{{.Tags}}">
<input type="hidden" name="category" value="{{.Category}}">
{{if .Revise}}<input type="hidden" name="why" value="{{.Why}}">
{{else if .Park}}<input type="hidden" name="park" value="on">
{{end}}{{range .Sections}}<input type="hidden" name="{{.Name}}" value="{{.Text}}">
{{end}}{{end}}
{{define "rendered"}}{{if .Large}}<p class="large">Over 256 KiB ({{.Size}} bytes), not shown here.</p>{{else}}<div class="markdown">
{{.HTML}}</div>{{end}}{{end}}`+storyInputs)

func NewStory(w http.ResponseWriter, status int, v StoryForm) {
	title := "new story"
	if v.Revise {
		title = "revise " + v.ID
	}
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = storyForm.Execute(w, struct {
		Layout assets.Layout
		StoryForm
	}{layout("Satelle: "+v.Slug+" "+title, true, ""), v})
}

type Option struct{ ID, Label, Consequence string }

type RequestForm struct {
	Slug, Home, Action, CSRF             string
	Step                                 string
	ID, Item, ItemHref, Kind, Mode, Role string
	Question, Why, Status, Policy        string
	Options                              []Option
	Answerable                           bool
	Answer, Receipt, AnsweredBy, Message string
}

var requestForm = assets.Page("request", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1><a href="{{.Home}}">{{.Slug}}</a>: request {{.ID}}</h1>
{{if .Message}}<p role="alert">{{.Message}}</p>
{{end}}<table class="item">
<tbody>
<tr><th>Request</th><td>{{.ID}}</td></tr>
<tr><th>Item</th><td>{{if .ItemHref}}<a href="{{.ItemHref}}">{{.Item}}</a>{{else}}{{or .Item "-"}}{{end}}</td></tr>
<tr><th>Policy</th><td>{{or .Policy "-"}}</td></tr>
<tr><th>Mode</th><td>{{.Mode}}</td></tr>
<tr><th>Role</th><td>{{.Role}}</td></tr>
<tr><th>Question</th><td>{{.Question}}</td></tr>
<tr><th>Why unsettled</th><td>{{or .Why "-"}}</td></tr>
<tr><th>Status</th><td>{{.Status}}</td></tr>
{{if .AnsweredBy}}<tr><th>Answer</th><td>{{.Answer}} by {{.AnsweredBy}}</td></tr>
{{end}}</tbody>
</table>
{{if .Options}}<h2>Options</h2>
<ul class="options">
{{range .Options}}<li><strong>{{.ID}}</strong>{{if .Label}} {{.Label}}{{end}}{{if .Consequence}}: {{.Consequence}}{{end}}</li>
{{end}}</ul>
{{end}}{{if eq .Step "done"}}<p role="status">Answered {{.ID}}: {{.Answer}}.</p>
{{else if eq .Step "confirm"}}<p>Answer {{.ID}} with <strong>{{.Answer}}</strong>{{if .Receipt}}, receipt <strong>{{.Receipt}}</strong>{{end}}? Nothing is recorded until you confirm.</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="answer" value="{{.Answer}}">
<input type="hidden" name="receipt" value="{{.Receipt}}">
<button type="submit" name="step" value="apply">Confirm the answer</button>
</form>
{{else if .Answerable}}<form method="post" action="{{.Action}}" class="answer">
<input type="hidden" name="csrf" value="{{.CSRF}}">
{{if eq .Mode "decision"}}{{range .Options}}<label><input type="radio" name="answer" value="{{.ID}}" required> {{.ID}}{{if .Label}} ({{.Label}}){{end}}</label>
{{end}}{{else}}<label>Answer <textarea name="answer" rows="4" required>{{.Answer}}</textarea></label>
{{end}}{{if eq .Mode "person"}}<label>Receipt of the action taken <textarea name="receipt" rows="3" required>{{.Receipt}}</textarea></label>
{{end}}<button type="submit" name="step" value="review">Review</button>
</form>
{{end}}</main>
{{template "footer" .Layout}}
</body>
</html>
`)

func Request(w http.ResponseWriter, status int, v RequestForm) {
	headers(w, assets.CSP+"; form-action 'self'")
	w.WriteHeader(status)
	_ = requestForm.Execute(w, struct {
		Layout assets.Layout
		RequestForm
	}{layout("Satelle: "+v.Slug+" request "+v.ID, true, ""), v})
}
