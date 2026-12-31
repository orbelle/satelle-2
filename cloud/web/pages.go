package web

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/web/assets"
)

type turn struct {
	Key  string
	Open bool
}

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
	Invited   cloud.Invitation
	Mailbox   store.Mailbox
	Writes    string
	Open      string
	Copies    []cloud.Copy
	Replays   []store.Replay

	Layout assets.Layout
}

func (v view) Form() string { return v.Session.form() }

func (v view) As() string { return v.Session.as(v.Factory).Principal }

func (view) SignIn() string { return signInPath }

func (view) Device() string { return devicePath }

func (view) KeysPage() string { return keysPath }

func (view) Logz() string { return cloud.LogzPath }

func (view) ReplayPage() string { return replayPath }

func (view) ClientsPage() string { return clientsPath }

func (view) Change() string { return changePath }

func (view) ChangeAt(client int64, factory string) string { return changeAt(client, factory) }

func (view) May(c store.Client, factory string) bool { return slices.Contains(c.Changes, factory) }

func (view) Authorize() string { return authorizePath }

func (view) Where(redirect string) string { return where(redirect) }

func (v view) Turn(what string, id any) turn {
	key := fmt.Sprintf("%s-%v", what, id)
	return turn{key, v.Open == key}
}

func (view) Time(at time.Time) string {
	if at.IsZero() {
		return "not known"
	}
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

var templates = assets.Page("page", `{{define "turn"}}{{if .Open}}<a href="?#{{.Key}}" aria-expanded="true">{{else}}<a href="?open={{.Key}}#{{.Key}}" aria-expanded="false">{{end}}{{end}}{{template "top" .}}
{{if eq .Page "fault"}}<h1>That did not work</h1>
<p>{{.Text}}</p>
<p><a href="{{.Layout.Home}}">Home</a>{{if not .Session}} <a href="{{.SignIn}}">Sign in</a>{{end}}</p>
{{else if eq .Page "key"}}<h1>Sign in with the key of a reader</h1>
<p>A reader sees the pages of one factory for an hour, and changes nothing.</p>
<form class="filters" method="post" action="{{.ReaderSignIn}}">
<label>Key <input name="key" type="password" autocomplete="off" autofocus required></label>
<button type="submit">Sign in</button></form>
{{else if eq .Page "device"}}<h1>Confirm what a machine asks</h1>
<form class="filters" method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}">
<label>The code that the machine shows <input name="user_code" autocomplete="off" autofocus required></label>
<button type="submit">Go on</button></form>
{{else if eq .Page "confirm"}}{{with .Key}}<h1>Make the key {{.Name}}?</h1>
<p>The machine <strong>{{$.Machine}}</strong> asks for a key that signs machines in {{if .Work}}for the factory {{.Factory}}{{else}}as {{$.Session.Principal}}{{end}}, with nobody present. Approve it only if you started this yourself, and the machine shows the same fingerprint.</p>
{{if .Work}}<p>Several machines may use it at once. They may join the factory {{.Factory}}, take its work, record what they did and leave. While one of them is prime, it leads the factory as its orchestrator. The key reaches no other factory, does no act of a person, and makes or lists no key.</p>
{{end}}<dl class="fields"><dt>Name</dt><dd>{{.Name}}</dd><dt>Fingerprint</dt><dd><code>{{.Fingerprint}}</code></dd><dt>Machine</dt><dd>{{$.Machine}}</dd><dt>Good for</dt><dd>{{with .Factory}}the factory {{.}} only{{else}}every factory of {{$.Session.Principal}}{{end}}{{if .Work}}, for work only{{end}}</dd></dl>
{{else}}<h1>Sign {{.Machine}} in?</h1>
<p>The machine <strong>{{.Machine}}</strong> asks to act for {{.Session.Principal}}{{if .AsDevice}}, as a device that is only there to work{{end}}. Approve it only if you started this yourself.</p>
{{end}}<form method="post" action="{{.Device}}"><input type="hidden" name="form" value="{{.Form}}"><input type="hidden" name="user_code" value="{{.Word}}">
<button type="submit" name="decision" value="approve">Approve</button>
<button type="submit" name="decision" value="deny">Deny</button></form>
{{else if eq .Page "settings"}}<h1>Settings</h1>
<h2>Keys</h2>
<p>A key signs a machine in when nobody is there to confirm it in a browser, such as a machine that is started on demand. Most people need none.</p>
{{if .Keys}}<p>A key for work only signs machines in for its factory. Every other key signs them in as {{.Session.Principal}}. Revoking one ends the sign-ins that were made with it.</p>
<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Key</th><th scope="col">Fingerprint</th><th scope="col">Good for</th><th scope="col">Made</th><th scope="col">Last used</th></tr></thead>
<tbody>{{range .Keys}}{{$turn := $.Turn "key" .Fingerprint}}<tr id="{{$turn.Key}}"><td>{{template "turn" $turn}}{{.Name}}</a></td><td data-label="Fingerprint"><code>{{.Fingerprint}}</code></td><td data-label="Good for">{{or .Factory "every factory"}}{{if .Work}}, for work only{{end}}</td><td data-label="Made">{{$.Time .Made}}{{if .Unconfirmed}} by {{.Machine}}, and nobody confirmed it{{end}}</td><td data-label="Last used">{{if .Used.IsZero}}never{{else}}{{$.Time .Used}}{{end}}</td></tr>
{{if $turn.Open}}<tr class="detail"><td class="opened" colspan="5"><p>The machines that it signed in stop.</p>
<form method="post" action="{{$.KeysPage}}"><input type="hidden" name="form" value="{{$.Form}}"><button type="submit" name="key" value="{{.Fingerprint}}" aria-label="Revoke {{.Name}}">Revoke</button></form></td></tr>
{{end}}{{end}}</tbody></table></section>
{{else}}<p>You have no key. On a machine that is signed in, run <code>satelle key new NAME --to COMMAND</code>.</p>
{{end}}{{if .Session.Owner}}<h2>The server</h2>
<p><a href="{{.Logz}}">How the services do</a></p>
<p><a href="{{.ReplayPage}}">Write live rows anew</a></p>
{{end}}{{else if eq .Page "logz"}}<h1>How the services do</h1>
<p>Each copy of a service says how it does at least every 15 seconds. The log keeps the newest lines of each. The full text of what is (left out) is in the logs of the provider.</p>
{{range $copy := .Copies}}<section class="panel"><h2>{{.Name}} {{.ID}}</h2>
<p>{{if .Silent}}It does not answer, last heard at {{$.Time .Heard}}. What it last said:{{else}}It answers, last heard at {{$.Time .Heard}}.{{end}}</p>
<dl class="fields"><dt>Name</dt><dd>{{.Name}}</dd><dt>Version</dt><dd>{{.Version}}</dd><dt>Commit</dt><dd>{{or .Commit "not known"}}</dd><dt>Machine</dt><dd>{{or .Machine "not named"}}</dd><dt>Database</dt><dd>{{if .Database}}yes{{else}}no{{end}}</dd><dt>Schema</dt><dd>{{.Schema}}</dd></dl>
<h3>Log</h3>
{{if .Lines}}<pre class="text">{{range .Lines}}{{$.Time .At}} {{$copy.Name}} {{$copy.ID}}: {{.Text}}
{{end}}</pre>{{else}}<p class="empty">It has written no line.</p>{{end}}
<details><summary>Figures</summary><pre class="text">{{.Figures}}</pre></details></section>
{{else}}<p class="empty">No copy has said anything yet.</p>
{{end}}{{else if eq .Page "replay"}}<h1>Write live rows anew</h1>
<p>The list of stories is read from live rows. When a fault has made those of a factory wrong, they can be written anew from its ledger. The factory goes on meanwhile, and shows the rows as they were until the end. Load this page again to see how far it is.</p>
{{if .Replays}}<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Factory</th><th scope="col">Made by</th><th scope="col">Last written anew</th><th scope="col"></th></tr></thead>
<tbody>{{range .Replays}}<tr id="factory-{{.Factory}}"><td>{{.Name}}</td><td data-label="Made by">{{.Maker}}</td><td data-label="Last written anew">{{if not .Began}}never{{else if .Runs}}runs since {{$.Time .Began}}, event {{.Reached}} of {{.Last}}{{else if .CutOff}}cut off after event {{.Reached}} of {{.Last}}. The rows are as they were before.{{else if .Fault}}failed at {{$.Time .Ended}} after event {{.Reached}}: {{.Fault}}. The rows are as they were before.{{else}}ended at {{$.Time .Ended}} with event {{.Reached}}{{end}}</td><td>{{if not .Filled}}Its rows have not been filled for the first time yet.{{else if not .Runs}}<form method="post" action="{{$.ReplayPage}}"><input type="hidden" name="form" value="{{$.Form}}"><button type="submit" name="factory" value="{{.Factory}}" aria-label="Write {{.Name}} of {{.Maker}} anew">Write anew</button></form>{{end}}</td></tr>
{{end}}</tbody></table></section>
{{else}}<p class="empty">There is no factory yet.</p>
{{end}}{{else if eq .Page "clients"}}<h1>Connected AI clients</h1>
<p>A connected AI client is a program, such as Claude on the web, that you let read by MCP what you may see.</p>
{{if .Clients}}<p>These AI clients read what {{.Session.Principal}} may see. One changes a factory only where you let it. Ending one takes all its access away at once.</p>
<section class="panel"><table class="grid-table stack">
<thead><tr><th scope="col">Client</th><th scope="col">Answers to</th><th scope="col">Allowed</th><th scope="col">Last renewed</th><th scope="col">May change</th></tr></thead>
<tbody>{{range .Clients}}{{$name := or .Name "A client that gave no name"}}{{$turn := $.Turn "client" .ID}}<tr id="{{$turn.Key}}"><td>{{template "turn" $turn}}{{$name}}</a></td><td data-label="Answers to">{{$.Where .Redirect}}</td><td data-label="Allowed">{{$.Time .Made}}</td><td data-label="Last renewed">{{$.Time .Renewed}}</td><td data-label="May change">{{$client := .}}{{$none := true}}{{range $.Factories}}{{if $.May $client .Name}}{{if not $none}}, {{end}}{{$none = false}}{{.Name}}{{end}}{{end}}{{if $none}}no factory{{end}}</td></tr>
{{if $turn.Open}}<tr class="detail"><td class="opened" colspan="5">{{range $.Factories}}{{if $.May $client .Name}}<p>It still reads, and changes nothing in {{.Name}}.</p>
<form method="post" action="{{$.Change}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="client" value="{{$client.ID}}"><input type="hidden" name="factory" value="{{.Name}}"><button type="submit" name="decision" value="deny" aria-label="End the changes of {{$name}} to {{.Name}}">End its changes to {{.Name}}</button></form>
{{else}}<p>It changes nothing in {{.Name}}: <a href="{{$.ChangeAt $client.ID .Name}}">let it change {{.Name}}</a></p>
{{end}}{{end}}<p>It reads and changes nothing from then on.</p>
<form method="post" action="{{$.ClientsPage}}"><input type="hidden" name="form" value="{{$.Form}}"><button type="submit" name="client" value="{{.ID}}" aria-label="End {{$name}}">End</button></form></td></tr>
{{end}}{{end}}</tbody></table></section>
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
{{else if eq .Page "mail"}}<h1>Mail to {{.Factory}}</h1>
<p><a href="{{.MembersPage}}">Members of {{.Factory}}</a></p>
<section class="panel"><h2>Address</h2>
{{if .Mailbox.On}}<p>Whoever is a member with the right <code>ask</code> writes to <code>{{.Writes}}</code>, and the mail becomes a request.</p>
{{else if .Mailbox.Name}}<p>The address <code>{{.Writes}}</code> is switched off, and mail to it is declined.</p>
{{else}}<p>{{.Factory}} has no address, and takes no mail.</p>
{{end}}<form method="post" action="{{.MailPage}}"><input type="hidden" name="form" value="{{.Form}}">{{if .Mailbox.On}}<button type="submit" name="do" value="off">Switch off</button>{{else}}<button type="submit" name="do" value="on">Switch on</button>{{end}}</form></section>
<section class="panel"><h2>Held <span class="count">{{.Mailbox.Waits}}</span></h2>
{{if .Mailbox.Held}}<p>No agent sees these mails. What nobody deals with is dropped after 14 days.{{if gt .Mailbox.Waits (len .Mailbox.Held)}} The newest {{len .Mailbox.Held}} are shown.{{end}}</p>
<table class="grid-table stack">
<thead><tr><th scope="col">Sender</th><th scope="col">Subject</th><th scope="col">When</th><th scope="col">Why it is held</th></tr></thead>
<tbody>{{range .Mailbox.Held}}{{$turn := $.Turn "held" .ID}}<tr id="{{$turn.Key}}"><td>{{template "turn" $turn}}{{.Sender}}</a></td><td data-label="Subject">{{.Subject}}</td><td data-label="When">{{$.Time .At}}</td><td data-label="Why it is held">{{.Why}}</td></tr>
{{if $turn.Open}}<tr class="detail"><td class="opened" colspan="4"><p>It becomes a request in your name, or joins the request that it answers.</p>
<form method="post" action="{{$.MailPage}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="mail" value="{{.ID}}"><button type="submit" name="do" value="in">Let in</button></form>
<p>Its words are deleted.</p>
<form method="post" action="{{$.MailPage}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="mail" value="{{.ID}}"><button type="submit" name="do" value="drop">Drop</button></form>
<p><a href="{{$.InviteFrom .ID}}">Invite</a></p></td></tr>
{{end}}{{end}}</tbody></table>{{else}}<p class="empty">No mail is held.</p>{{end}}</section>
<section class="panel"><h2>Taken</h2>
{{if .Mailbox.Taken}}<table class="grid-table stack">
<thead><tr><th scope="col">Sender</th><th scope="col">Subject</th><th scope="col">When</th><th scope="col">Request</th></tr></thead>
<tbody>{{range .Mailbox.Taken}}<tr><td>{{.Sender}}</td><td data-label="Subject">{{.Subject}}</td><td data-label="When">{{$.Time .At}}</td><td data-label="Request">{{if .Item}}<a href="{{$.StoryPage .Item}}">{{.Item}}</a>{{else}}waits for a machine to take it{{end}}</td></tr>
{{end}}</tbody></table>{{else}}<p class="empty">No mail was taken.</p>{{end}}</section>
{{with .Mailbox.Stopped}}<section class="panel"><h2>Stopped <span class="count">{{len .}}</span></h2>
<p>A mail to these addresses came back, or was marked as spam. Nothing more is sent there until you say so.</p>
<table class="grid-table stack">
<thead><tr><th scope="col">Address</th><th scope="col">When</th><th scope="col">Why</th></tr></thead>
<tbody>{{range .}}{{$turn := $.Turn "stopped" .ID}}<tr id="{{$turn.Key}}"><td>{{template "turn" $turn}}{{.Address}}</a></td><td data-label="When">{{$.Time .At}}</td><td data-label="Why">{{.Why}}</td></tr>
{{if $turn.Open}}<tr class="detail"><td class="opened" colspan="3"><p>Mail goes to this address again, also what waits.</p>
<form method="post" action="{{$.MailPage}}"><input type="hidden" name="form" value="{{$.Form}}"><input type="hidden" name="mail" value="{{.ID}}"><button type="submit" name="do" value="resume">Send again</button></form></td></tr>
{{end}}{{end}}</tbody></table></section>
{{end}}{{else if eq .Page "invitation"}}{{with .Invited}}<h1>Join {{.Factory}}?</h1>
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
	}
	if s != nil && !s.reader {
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
	named, target := v.Layout, v.Asking.origin()
	v.Layout = w.layout(v.Session, "")
	v.Layout.Refused = v.Page == "fault" && slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusGone}, status)
	if v.Layout.Factory, v.Layout.Switch = named.Factory, named.Switch; named.Switch != nil {
		target += "; connect-src 'self'"
	}
	var body bytes.Buffer
	if err := templates.Execute(&body, v); err != nil {
		return err
	}
	w.send(out, status, target, "no-store", body.Bytes())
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
	if f.Status == http.StatusServiceUnavailable {
		out.Header().Set("Retry-After", "5")
	}
	if err := w.show(out, f.Status, view{Page: "fault", Session: who, Text: f.Text}); err != nil {
		w.Log.Printf("a page cannot be made: %v", err)
		service.Fail(r.Context(), err)
	}
}
