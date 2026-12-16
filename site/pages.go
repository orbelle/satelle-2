package site

import (
	"html/template"

	"github.com/orbelle/satelle/v2/web/assets"
)

// derive parses text as a new page beside base's templates (its defines).
func derive(base *template.Template, name, text string) *template.Template {
	return template.Must(template.Must(base.Clone()).New(name).Parse(text))
}

// The pages. Each is complete HTML with JavaScript off: site.js only applies
// the saved theme and shows the copy buttons and the theme toggle.

var landingPage = assets.Page("landing", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main>
<h1>Run coding agents in Git, under gates and a ledger.</h1>
<p class="lede">Satelle moves each piece of work through the stations your workflow names, and <strong>nothing advances until its gates pass</strong>: a scope check, your tests, a judge of another model family, a person where you ask for one. Every claim, gate result and decision is a hash-chained event on the factory's ledger, so you can see what happened, to which revision, and why.</p>
<ul>
<li><strong>Jidoka</strong>: stop abnormal work at its source. A failed gate or a scope breach holds only the item it concerns, with evidence.</li>
<li><strong>Kaikaku</strong>: change the process as governed work. Workflows, gates and skills change only through a reviewed item, judged by the policy in force.</li>
</ul>

<h2>Install</h2>
<p>Install the <code>satelle</code> CLI with Go 1.25 or later, then start from the root of a repository:</p>
<div class="command"><pre><code id="install">{{.Install}}</code></pre><button class="copy" type="button" data-copy="install" hidden>Copy</button></div>
<div class="command"><pre><code id="start">satelle init
satelle help start</code></pre><button class="copy" type="button" data-copy="start" hidden>Copy</button></div>

<h2>Connect an AI client</h2>
<p>Add this URL to your AI client as an MCP server. The client signs you in at the server, and works only in the factories you belong to.</p>
<div class="command"><pre><code id="mcp">{{.MCP}}</code></pre><button class="copy" type="button" data-copy="mcp" hidden>Copy</button></div>

<div class="actions">
<a class="button primary" href="{{.SignIn}}">Sign in</a>
<a class="button" href="/product">Product</a>
<a class="button" href="/docs">Docs</a>
<a class="button" href="{{.Repository}}">GitHub</a>
</div>
</main>
{{template "footer" .Layout}}
</body>
</html>
`)

var productPage = assets.Page("product", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>How a factory works</h1>
<p class="lede">A factory is one ledger and one process, kept in a control repository, governing the repositories it names. Agents do the work; Satelle decides when work may move.</p>

<h2>Members</h2>
<p>A factory's <strong>members</strong> are the repositories it governs, declared in the control repository's <code>.satelle/satelle.toml</code>. A single repository is a factory of one. Members carry no process of their own: one policy, in one place, applies to all of them, and a member is added or removed only by a process item.</p>

<h2>Workflows</h2>
<p>A <strong>workflow</strong> (<code>.satelle/workflows/&lt;name&gt;.toml</code>) moves items of one kind, such as stories, through stations. It is substrate you write and own: the binary ships no process. Any process can be a workflow: code delivery, a docs review, a deployment promotion.</p>

<h2>Stations and gates</h2>
<p>A <strong>station</strong> is a step: an agent works there in the item's worktree, or the driver runs it alone. When a station presents, its <strong>gates</strong> run against the exact revision:</p>
<ul>
<li><strong>check</strong>: a named command or a builtin (fields, scope), run on a clean checkout;</li>
<li><strong>judge</strong>: a read-only panel of a model family other than every performer's;</li>
<li><strong>approval</strong>: a principal holding a role, distinct from every performer;</li>
<li><strong>word</strong>: a person, never an agent.</li>
</ul>
<p>A pass follows the route onward; a rejection returns the item with findings; too many rejections hold it. An agent's own report of a pass is never evidence, and no agent moves an item between stations: the kernel does.</p>

<h2>The ledger</h2>
<p>One hub writes the factory's <strong>ledger</strong>. Every write is one transaction, and every event records its actor, the actor's kind (person, agent or satelle), session, host and time, chained by hash to the one before. Other machines hold a verified replica; a replica that disagrees is quarantined, never merged. Gate evidence is bound to the revision, the policy and the gate.</p>

<h2>The Andon cord</h2>
<p>An agent that needs a decision only a person can make (spend, security, an outward-facing or irreversible act, a change to agreed acceptance) pulls the <strong>Andon cord</strong>: it raises a request, and only that item waits. A screener of another model family first checks whether the request is already settled, a duplicate or a waiver in disguise, so only real decisions reach a person.</p>

<h2>Where you watch it</h2>
<p><code>satelle tui</code> is the local view of activity: this host's members, stories in flight, agents' progress and what waits on you. The web holds what a terminal does not: long story lists, each item's detail and its ledger history, behind sign-in at the server.</p>

<h2>What changed from 1.x</h2>
<ul>
<li>One hub per factory serialises claims; machines hold a verified replica instead of syncing ledgers.</li>
<li>Judges come from a roster of another model family; quota moves to the next judge and is a wait, never a round.</li>
<li>Policy and hook wiring come from the applied revision, so a branch cannot edit the gate that judges it.</li>
<li>Requests to the operator are screened, capped and round-limited.</li>
<li>The CLI, the server and this site live in one repository, so a protocol change lands and is tested once.</li>
</ul>
<div class="actions">
<a class="button primary" href="/docs">Read the docs</a>
<a class="button" href="/">Install</a>
</div>
</main>
{{template "footer" .Layout}}
</body>
</html>
`)

var docsPage = assets.Page("docs", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main>
<h1>Docs</h1>
<p class="lede">The topics <code>satelle help</code> prints, the same text, for an agent or a person turning a blank install into a governed repository. Start with <a href="/docs/start">start</a>.</p>
<ul class="topics">
{{range .Topics}}<li><a class="name" href="/docs/{{.Name}}">{{.Name}}</a> {{.Summary}}</li>
{{end}}</ul>
{{template "repo-docs" .}}
</main>
{{template "footer" .Layout}}
</body>
</html>
{{define "repo-docs"}}<h2>In the repository</h2>
<ul>
{{range .Docs}}<li><a href="{{$.DocsURL}}{{.File}}">{{.File}}</a>: {{.About}}</li>
{{end}}</ul>{{end}}
`)

var topicPage = derive(docsPage, "topic", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main>
<p class="meta"><a href="/docs">docs</a> / {{.Topic.Name}}</p>
<h1>satelle help {{.Topic.Name}}</h1>
<pre class="help">{{.Topic.Body}}</pre>
<p class="meta">Other topics: {{range $i, $t := .Topics}}{{if $i}} · {{end}}<a href="/docs/{{$t.Name}}">{{$t.Name}}</a>{{end}}</p>
{{template "repo-docs" .}}
</main>
{{template "footer" .Layout}}
</body>
</html>
`)

var notFoundPage = assets.Page("notfound", `{{template "head" .Layout}}
<body>
{{template "header" .Layout}}
<main class="prose">
<h1>Not found</h1>
<p>No page here. Try the <a href="/">home page</a> or the <a href="/docs">docs</a>.</p>
</main>
{{template "footer" .Layout}}
</body>
</html>
`)
