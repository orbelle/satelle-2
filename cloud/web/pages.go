package web

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/web/assets"
)

type view struct {
	Page      string
	Session   *session
	Text      string
	Factories []cloud.Factory
	Factory   string
	Machine   string
	Word      string
	Approved  bool
	AsDevice  bool
	Key       *cloud.Key
	Keys      []cloud.Key
	Clients   []store.Client
	Asking    asking
	Crew      store.Crew
	Link      string
	Invited   store.Invitation
	HasMail   bool
	Address   string
	Post      store.Post
	Writes    string

	Layout assets.Layout
}

func (v view) Form() string { return v.Session.form() }

func (v view) As() string { return v.Session.as(v.Factory).Principal }

func (view) SignIn() string { return signInPath }

func (view) Device() string { return devicePath }

func (view) KeysPage() string { return keysPath }

func (view) ClientsPage() string { return clientsPath }

func (view) Change() string { return changePath }

func (view) ChangeAt(client int64, factory string) string { return changeAt(client, factory) }

func (view) May(c store.Client, factory string) bool { return slices.Contains(c.Changes, factory) }

func (view) Authorize() string { return authorizePath }

func (view) Where(redirect string) string { return where(redirect) }

func (view) Time(at time.Time) string {
	if at.IsZero() {
		return "not known"
	}
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

var templates = assets.Page("page", `{{template "top" .}}
{{if eq .Page "fault"}}<h1>That did not work</h1>
<p>{{.Text}}</p>
<p><a href="{{.Layout.Home}}">Home</a>{{if not .Session}} <a href="{{.SignIn}}">Sign in</a>{{end}}</p>
{{else if eq .Page "device"}}<h1>Confirm what a machine asks</h1>
<form class="filters" method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}">
<label>The code that the machine shows <input name="user_code" autocomplete="off" autofocus required></label>
<button type="submit">Go on</button></form>
{{else if eq .Page "confirm"}}{{with .Key}}<h1>Make the key {{.Name}}?</h1>
<p>The machine <strong>{{$.Machine}}</strong> asks for a key that signs machines in {{if .Work}}for {{$.Session.Principal}} as devices that are only there to work{{else}}as {{$.Session.Principal}}{{end}}, with nobody present. Approve it only if you started this yourself, and the machine shows the same fingerprint.</p>
{{if .Work}}<p>Several machines may use it at once. They may join the factory {{.Factory}}, take its work, record what they did and leave. The key reaches no other factory, does no act of a person, and makes or lists no key.</p>
{{end}}<dl class="fields"><dt>Name</dt><dd>{{.Name}}</dd><dt>Fingerprint</dt><dd><code>{{.Fingerprint}}</code></dd><dt>Machine</dt><dd>{{$.Machine}}</dd><dt>Good for</dt><dd>{{with .Factory}}the factory {{.}} only{{else}}every factory of {{$.Session.Principal}}{{end}}{{if .Work}}, for work only{{end}}</dd></dl>
{{else}}<h1>Sign {{.Machine}} in?</h1>
<p>The machine <strong>{{.Machine}}</strong> asks to act for {{.Session.Principal}}{{if .AsDevice}}, as a device that is only there to work{{end}}. Approve it only if you started this yourself.</p>
{{end}}<form method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}"><input type="hidden" name="user_code" value="{{.Word}}">
<button type="submit" name="decision" value="approve">Approve</button>
<button type="submit" name="decision" value="deny">Deny</button></form>
{{else if eq .Page "settings"}}<h1>Settings</h1>
<h2>Keys</h2>
<p>A key signs a machine in when nobody is there to confirm it in a browser, such as a remote that is started on demand. Most people need none.</p>
{{if .Keys}}<p>These keys sign machines in as {{.Session.Principal}}. Revoking one ends the sign-ins that were made with it.</p>
<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Key</th><th scope="col">Fingerprint</th><th scope="col">Good for</th><th scope="col">Made</th><th scope="col">Last used</th><th scope="col">Revoke</th></tr></thead>
<tbody>{{range .Keys}}<tr><td>{{.Name}}</td><td data-label="Fingerprint"><code>{{.Fingerprint}}</code></td><td data-label="Good for">{{or .Factory "every factory"}}{{if .Work}}, for work only{{end}}</td><td data-label="Made">{{$.Time .Made}}</td><td data-label="Last used">{{if .Used.IsZero}}never{{else}}{{$.Time .Used}}{{end}}</td><td><form method="post" action="{{$.KeysPage}}"><input type="hidden" name="form" value="{{$.Form}}"><button type="submit" name="key" value="{{.Fingerprint}}" aria-label="Revoke {{.Name}}">Revoke</button></form></td></tr>
{{end}}</tbody></table></section>
{{else}}<p>You have no key. On a machine that is signed in, run <code>satelle key new NAME --to COMMAND</code>.</p>
{{end}}{{else if eq .Page "clients"}}<h1>Connected AI clients</h1>
<p>A connected AI client is a program, such as Claude on the web, that you let read by MCP what you may see.</p>
{{if .Clients}}<p>These AI clients read what {{.Session.Principal}} may see. One changes a factory only where you let it. Ending one takes all its access away at once.</p>
<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Client</th><th scope="col">Answers to</th><th scope="col">Allowed</th><th scope="col">Last renewed</th><th scope="col">May change</th><th scope="col">End</th></tr></thead>
<tbody>{{range .Clients}}{{$name := or .Name "A client that gave no name"}}<tr><td>{{$name}}</td><td data-label="Answers to">{{$.Where .Redirect}}</td><td data-label="Allowed">{{$.Time .Made}}</td><td data-label="Last renewed">{{$.Time .Renewed}}</td><td data-label="May change">{{$client := .}}<ul class="plain">{{range $.Factories}}<li>{{if $.May $client .Name}}<form method="post" action="{{$.Change}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="client" value="{{$client.ID}}"><input type="hidden" name="factory" value="{{.Name}}">{{.Name}} <button type="submit" name="decision" value="deny" aria-label="End the changes of {{$name}} to {{.Name}}">End</button></form>{{else}}not {{.Name}}: <a href="{{$.ChangeAt $client.ID .Name}}">let it change {{.Name}}</a>{{end}}</li>{{end}}</ul></td><td><form method="post" action="{{$.ClientsPage}}"><input type="hidden" name="form" value="{{$.Form}}"><button type="submit" name="client" value="{{.ID}}" aria-label="End {{$name}}">End</button></form></td></tr>
{{end}}</tbody></table></section>
{{else}}<p>No AI client has access. To connect one, give it the address <code>{{.Asking.Resource}}</code>.</p>
{{end}}{{else if eq .Page "change"}}{{range .Clients}}<h1>Let {{or .Name "a client that gave no name"}} change {{$.Factory}}?</h1>
<p>{{if .Name}}The client that calls itself <strong>{{.Name}}</strong>{{else}}The client that gave no name{{end}} and answers to <strong>{{$.Where .Redirect}}</strong> asks to change the factory <strong>{{$.Factory}}</strong> for {{$.As}}. Allow it only if you want that.</p>
<ul><li>It may raise a story, change one, move one, start a queue, and take back what it asked.</li>
<li>Each act is recorded as made by the client for {{$.As}}. It can do no more than you may do there.</li>
<li>What the workflow leaves to a person waits for you on a page, and the client cannot do it.</li>
<li>It may change no other factory by this. You can end it at any time under <a href="{{$.ClientsPage}}">Connected AI clients</a>.</li></ul>
<form method="post" action="{{$.Change}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="client" value="{{.ID}}"><input type="hidden" name="factory" value="{{$.Factory}}">
<button type="submit" name="decision" value="allow">Allow</button>
<button type="submit" name="decision" value="deny">Deny</button></form>
{{end}}{{else if eq .Page "allow"}}{{with .Asking}}<h1>Let {{or .Name "a client that gave no name"}} read what you may see?</h1>
<p>{{if .Name}}A client that calls itself <strong>{{.Name}}</strong>{{else}}A client that gave no name{{end}} asks to read what {{$.Session.Principal}} may see. Its access goes to <strong>{{$.Where .To}}</strong>. Allow it only if you started this yourself, and that is where you want it to go.</p>
<ul><li>It may read what {{$.Session.Principal}} may see in each factory: with every right that is stories, gates, ledgers, releases, machines and agents.</li>
<li>This gives it no access to change anything. For that it has to ask you apart, for each factory.</li>
<li>You can end its access at any time under <a href="{{$.ClientsPage}}">Connected AI clients</a>.</li></ul>
<form method="post" action="{{$.Authorize}}"><input type="hidden" name="form" value="{{$.Form}}">{{range .Fields}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">{{end}}
<button type="submit" name="decision" value="allow">Allow</button>
<button type="submit" name="decision" value="deny">Deny</button></form>
{{end}}{{else if eq .Page "decided"}}<h1>{{with .Key}}The key {{.Name}} {{if $.Approved}}is made{{else}}was refused{{end}}{{else}}{{if .Approved}}{{.Machine}} is signed in{{else}}{{.Machine}} was refused{{end}}{{end}}</h1>
<p>You can close this page.</p>
{{else if eq .Page "members"}}<h1>Members of {{.Factory}}</h1>
{{if and .Manages .HasMail}}<p><a href="{{.MailPage}}">Mail to {{.Factory}}</a></p>
{{end}}{{if .Link}}<section class="panel"><h2>The invitation is made</h2>
<p>Give this link to whoever you invited. It is shown only now, works once and for 7 days, and only for a sign-in with that address.</p>
<p><code class="invitation">{{.Link}}</code></p></section>
{{end}}<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Name</th><th scope="col">Role</th>{{if .Manages}}<th scope="col">Address</th><th scope="col">Change</th>{{end}}</tr></thead>
<tbody>{{range .Crew.People}}{{$member := .}}<tr><td>{{.Name}}</td><td data-label="Role">{{or .Role "every right"}}</td>{{if $.Manages}}<td data-label="Address">{{.Address}}</td><td>{{if $.Crew.Roles}}<form method="post" action="{{$.MembersPage}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="name" value="{{.Name}}">
<select name="role" aria-label="Role of {{.Name}}">{{range $.Crew.Roles}}<option{{if eq . $member.Role}} selected{{end}}>{{.}}</option>{{end}}</select>
<button type="submit" name="do" value="role">Give this role</button> <button type="submit" name="do" value="out" aria-label="Take {{.Name}} out">Take out</button></form>{{end}}</td>{{end}}</tr>
{{end}}</tbody></table></section>
{{if .Manages}}{{with .Crew.Invitations}}<section class="panel"><h2>Open invitations</h2><table class="grid-table stack">
<thead><tr><th scope="col">Name</th><th scope="col">Role</th><th scope="col">Address</th><th scope="col">Good until</th><th scope="col">Take back</th></tr></thead>
<tbody>{{range .}}<tr><td>{{.Name}}</td><td data-label="Role">{{.Role}}</td><td data-label="Address">{{.Address}}</td><td data-label="Good until">{{$.Time .Expires}}</td><td><form method="post" action="{{$.MembersPage}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="invitation" value="{{.ID}}"><button type="submit" name="do" value="withdraw" aria-label="Take back the invitation of {{.Name}}">Take back</button></form></td></tr>
{{end}}</tbody></table></section>
{{end}}{{if .Crew.Roles}}<section class="panel"><h2>Invite a person</h2>
<form class="filters" method="post" action="{{.MembersPage}}"><input type="hidden" name="form" value="{{.Form}}">
<label>Address <input name="address" type="email" value="{{.Address}}" autocomplete="off" required></label>
<label>Name that the others see <input name="name" autocomplete="off" required></label>
<label>Role <select name="role">{{range .Crew.Roles}}<option>{{.}}</option>{{end}}</select></label>
<button type="submit" name="do" value="invite">Invite</button></form></section>
<section class="panel"><h2>Register a service</h2>
<p>A service that writes by mail needs no key and no sign-in. It asks from the address that you give here.</p>
<form class="filters" method="post" action="{{.MembersPage}}"><input type="hidden" name="form" value="{{.Form}}">
<label>Address <input name="address" type="email" autocomplete="off" required></label>
<label>Name that the others see <input name="name" autocomplete="off" required></label>
<label>Role <select name="role">{{range .Crew.Roles}}<option>{{.}}</option>{{end}}</select></label>
<button type="submit" name="do" value="register">Register</button></form></section>
{{else}}<p>The settings of this factory describe no role, so nobody can be invited. Describe the roles under <code>roles</code> in <code>satelle.toml</code>, and apply it.</p>
{{end}}{{end}}{{else if eq .Page "mail"}}<h1>Mail to {{.Factory}}</h1>
<p><a href="{{.MembersPage}}">Members of {{.Factory}}</a></p>
<section class="panel"><h2>Address</h2>
{{if .Post.On}}<p>Whoever is a member with the right <code>ask</code> writes to <code>{{.Writes}}</code>, and the mail becomes a request.</p>
{{else if .Post.Name}}<p>The address <code>{{.Writes}}</code> is switched off, and mail to it is declined.</p>
{{else}}<p>{{.Factory}} has no address, and takes no mail.</p>
{{end}}<form method="post" action="{{.MailPage}}"><input type="hidden" name="form" value="{{.Form}}">{{if .Post.On}}<button type="submit" name="do" value="off">Switch off</button>{{else}}<button type="submit" name="do" value="on">Switch on</button>{{end}}</form></section>
<section class="panel"><h2>Held <span class="count">{{.Post.Waits}}</span></h2>
{{if .Post.Held}}<p>No agent sees these mails. What nobody deals with is dropped after 14 days.{{if gt .Post.Waits (len .Post.Held)}} The newest {{len .Post.Held}} are shown.{{end}}</p>
<table class="grid-table stack">
<thead><tr><th scope="col">Sender</th><th scope="col">Subject</th><th scope="col">When</th><th scope="col">Why it is held</th><th scope="col">Decide</th></tr></thead>
<tbody>{{range .Post.Held}}<tr><td>{{.Sender}}</td><td data-label="Subject">{{.Subject}}</td><td data-label="When">{{$.Time .At}}</td><td data-label="Why it is held">{{.Why}}</td><td><form method="post" action="{{$.MailPage}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="mail" value="{{.ID}}"><button type="submit" name="do" value="in">Let in</button> <button type="submit" name="do" value="drop">Drop</button></form> <a href="{{$.InviteFrom .ID}}">Invite</a></td></tr>
{{end}}</tbody></table>{{else}}<p class="empty">No mail is held.</p>{{end}}</section>
<section class="panel"><h2>Taken</h2>
{{if .Post.Taken}}<table class="grid-table stack">
<thead><tr><th scope="col">Sender</th><th scope="col">Subject</th><th scope="col">When</th><th scope="col">Request</th></tr></thead>
<tbody>{{range .Post.Taken}}<tr><td>{{.Sender}}</td><td data-label="Subject">{{.Subject}}</td><td data-label="When">{{$.Time .At}}</td><td data-label="Request">{{if .Item}}<a href="{{$.StoryPage .Item}}">{{.Item}}</a>{{else}}waits for a machine to take it{{end}}</td></tr>
{{end}}</tbody></table>{{else}}<p class="empty">No mail was taken.</p>{{end}}</section>
{{else if eq .Page "invitation"}}{{with .Invited}}<h1>Join {{.Factory}}?</h1>
<p>{{.By}} invites you to the factory <strong>{{.Factory}}</strong> as <strong>{{.Role}}</strong>. The others see you there as <strong>{{.Name}}</strong>. The link is good until {{$.Time .Expires}}.</p>
{{end}}<form method="post" action="{{.InvitationPage .Word}}"><input type="hidden" name="form" value="{{.Form}}"><button type="submit">Join</button></form>
{{end}}{{template "bottom" .}}`)

func (w *web) layout(s *session, path string) assets.Layout {
	l := assets.Layout{Title: "Satelle", Home: homePath, Version: w.Version, Styles: []string{"css/pages.css"}, GitHub: true,
		Nav: []assets.Link{{Href: installPath, Label: "Install"}, {Href: docsPath, Label: "Docs"}, {Href: blogPath, Label: "Blog"}}}
	if s == nil {
		l.Last = assets.Link{Href: signInPath, Label: "Sign in"}
	} else {
		l.Nav = append([]assets.Link{{Href: pages.Root, Label: "Factories"}}, l.Nav...)
		l.Account = &assets.Account{Name: s.Principal, Email: s.Email, Settings: settingsPath, Clients: clientsPath, SignOut: signOutPath, Form: s.form()}
	}
	for i, link := range l.Nav {
		l.Nav[i].Active = path == link.Href || strings.HasPrefix(path, strings.TrimSuffix(link.Href, "/")+"/")
	}
	return l
}

func (w *web) strict(out http.ResponseWriter) {
	if w.secure() {
		out.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
}

func (w *web) show(out http.ResponseWriter, status int, v view) error {
	v.Layout = w.layout(v.Session, "")
	var body bytes.Buffer
	if err := templates.Execute(&body, v); err != nil {
		return err
	}
	w.send(out, status, v.Asking.origin(), "no-store", body.Bytes())
	return nil
}

func (w *web) send(out http.ResponseWriter, status int, target, cache string, body ...[]byte) {
	h := out.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", assets.CSP+"; form-action 'self'"+target)
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", cache)
	w.strict(out)
	out.WriteHeader(status)
	for _, part := range body {
		out.Write(part)
	}
}

func (w *web) fault(out http.ResponseWriter, r *http.Request, f cloud.Fault) {
	who := sessionOf(r.Context())
	if who == nil {
		if s, err := w.session(r); err == nil {
			who = &s
		}
	}
	if err := w.show(out, f.Status, view{Page: "fault", Session: who, Text: f.Text}); err != nil {
		w.Log.Print(err)
	}
}
