package web_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/cloud/web"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	boundsFile = "testdata/bounds.txt"

	openLaden, endedLaden = 32, 32
	revisionsEach         = 5
	pathsEach             = 200
	largeEvents           = 3
	largeEvent            = 280 << 10

	asksNotices = "GET " + cloud.NoticesPath
	asksReplay  = "POST /replay"
	asksHealth  = "GET " + cloud.HealthPath
	asksMetrics = "GET /metrics"
)

var listsSessions = map[string]bool{"GET /f/{factory}/sessions": true, "GET " + cloud.SessionsPath: true}

type bound struct{ rows, bytes int }

func boundsIn(t *testing.T) map[string]bound {
	t.Helper()
	text, err := os.ReadFile(boundsFile)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]bound{}
	for line := range strings.Lines(string(text)) {
		said := regexp.MustCompile(`^ *(\d+) +(\d+)  (\S.*)\n$`).FindStringSubmatch(line)
		if said == nil {
			t.Fatalf("%s holds the line %q, which is no bound", boundsFile, line)
		}
		if _, twice := all[said[3]]; twice {
			t.Fatalf("%s holds two bounds for %s", boundsFile, said[3])
		}
		var b bound
		b.rows, _ = strconv.Atoi(said[1])
		b.bytes, _ = strconv.Atoi(said[2])
		all[said[3]] = b
	}
	return all
}

func sizeOf(rows [][][]byte) (b bound) {
	for _, row := range rows {
		b.rows++
		b.bytes += 7
		for _, column := range row {
			b.bytes += 4 + len(column)
		}
	}
	return b
}

type laden struct {
	*club
	t    *testing.T
	pair cloudtest.Check

	cookie, form             string
	token, clientID, refresh string
	client                   int
	key, request, reader     string
	question, sum, limit     string
	told                     string
}

func (h *laden) goes(id string, v engine.Verdict, reason string, by engine.Actor) {
	h.t.Helper()
	r := h.begins(id).Answer(v, reason)
	r.Session, r.Family = "ses-"+r.Gate, "bards"
	h.north.must(h.north.book.Finish(r, by))
}

func (h *laden) begins(id string) engine.Action {
	h.t.Helper()
	due, err := h.north.book.Due()
	h.north.must(err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait })
	if i < 0 {
		h.t.Fatalf("nothing is due for %s: %+v", id, due)
	}
	h.north.must(h.north.book.Do(due[i], machine, "nut"))
	return due[i]
}

func revisionOf(item, number int) engine.Revision {
	r := engine.Revision{ID: fmt.Sprintf("rev-%d-%d", item, number), Base: "base", Change: fmt.Sprintf("change-%d-%d", item, number)}
	for i := range pathsEach {
		r.Paths = append(r.Paths, fmt.Sprintf("nave/side-%02d/pillar-%02d/stone-%03d.txt", item, number, i))
	}
	return r
}

func (h *laden) grows() {
	h.t.Helper()
	f := h.north
	set, err := engine.Load("../pages/testdata/factory")
	f.must(err)
	everyPage(set)
	ranked(set)
	set.Repositories = []string{"desk"}
	set.Applies = &engine.Applies{Workflow: "custom", By: []string{"patron"}, Manage: true, Repository: "desk", Branch: "main"}
	set.Requests = &engine.Requests{Workflow: "essay", Branches: map[string][]string{"desk": {"https://forge.example/*/desk.git"}}, Taken: "printed", Declined: "binned"}
	set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
	set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnFactory, Repository: "desk"}}
	f.applies(set)
	raises := func(id, category string, number int) {
		f.must(f.book.Create(id, engine.Created{Title: "The title of a story, which is as long as titles are", Text: strings.Repeat("The text of a story. ", 70), Category: category,
			Tags: []string{fmt.Sprintf("mood:%d", number%4)}, Repository: "desk", Revision: revisionOf(number, 0)}, patron))
		for i := range revisionsEach - 1 {
			f.must(f.book.Revise(id, revisionOf(number, i+1), patron))
		}
	}
	for i := range endedLaden {
		id := fmt.Sprintf("sto_e%07x", i)
		if i%2 == 0 {
			raises(id, "custom", i)
			h.goes(id, engine.Passed, "it is ruled", machine)
			h.begins(id)
			continue
		}
		raises(id, "", i)
		f.must(f.book.Move(id, "binned", "", "it is over", patron))
	}
	for i := range openLaden {
		id, said := fmt.Sprintf("sto_%08x", i), "it is worthy"
		if i < largeEvents {
			said = strings.Repeat("What a gate said. ", largeEvent/18+1)
		}
		raises(id, "", i)
		if i%4 == 3 {
			continue
		}
		h.goes(id, engine.Passed, said, machine)
		h.begins(id)
		if i%4 == 2 {
			h.begins(id)
			continue
		}
		h.goes(id, engine.Passed, "it is inked", machine)
		if i%4 == 1 {
			h.goes(id, engine.Failed, "the ink is wet", machine)
			h.begins(id)
			continue
		}
		h.goes(id, engine.Passed, "it is fine", machine)
		h.begins(id)
	}
	_, err = f.book.StartSchedule("dust", "", nil, func() (string, error) { return "tsk_1", nil }, engine.Client("ann", "ann"))
	f.must(err)
	h.begins("tsk_1")
	f.asksFor("sto_1")
	h.limit = fmt.Sprint(f.finds(missing("quill", engine.KindLimit))[0])
}

func newLaden(t *testing.T) *laden {
	t.Helper()
	s := cloudtest.New(t)
	h := &laden{t: t, pair: cloudtest.NewCheck(t)}
	s.Still, s.Store, s.Mail, s.Slack, s.GitHub = true, blobtest.New(t), posttest.New(t), slacktest.New(t), githubtest.New(t)
	s.Checks, s.CheckFactory = []cloudtest.Check{h.pair}, "north"
	s.Slack.Channel(wishes, true)
	s.GitHub.Installs(7, "acme", []string{"mo-at-github"}, githubtest.Repository{ID: 71, Name: "acme/North"}, githubtest.Repository{ID: 72, Name: "acme/barn"})
	s.GitHub.SignsIn("mo-at-github")
	s.GitHub.Permits("acme/North", "mo-at-github", "write")
	h.club = newClub(t, s)
	h.founded("south")
	h.grows()
	staffs(t, h.Owner)
	h.cookie, h.form = h.ann.Cookie(h.server, "satelle-session").Value, h.ann.Open(h.server+"/settings").Field("form")
	h.ties(h.ann, "north")
	h.confirms("north", "71")
	h.opens()
	h.switchesOn()
	h.member("bo", "seer")
	h.key, h.reader = h.service("monitor", "user"), h.readerKey("looker")
	h.request = h.posted(h.key, full)
	h.carriesOut()
	if status := h.Mail.Delivers(t, h.server, h.toNorth(posttest.Mail{From: "Eve <eve@example.org>", Subject: "The lamp"})); status != http.StatusNoContent {
		t.Fatalf("the hook of the mail answers %d", status)
	}
	h.clientID, h.token, h.refresh = granted(t, h.server, h.ann)
	h.client = h.number("SELECT max(id) FROM cloud.clients")
	if done := h.ann.Submit(h.ann.Open(fmt.Sprintf("%s/clients/change?client=%d&factory=north", h.server, h.client)), "/clients/change", url.Values{"decision": {"allow"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the client may not change the factory: %d\n%s", done.Status, done.Body)
	}
	h.beats(cloud.Beat{AnswerAttachments: true, Commands: true, Acts: true, Offer: offertest.Of(`{"items":3}`),
		Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working}}})
	page, action := messageOf(t, h.ann, h.server)
	if done := h.ann.Upload(page, action, pages.FilesField, url.Values{"reason": {"see it"}}, file("notes.txt", "text/plain", "askew")); done.Status != http.StatusSeeOther {
		t.Fatalf("no file is taken: %d\n%s", done.Status, done.Body)
	}
	sum := sha256.Sum256([]byte("askew"))
	h.told, h.sum = action, hex.EncodeToString(sum[:])
	h.question = regexp.MustCompile(`/f/north/needs/sto_[0-9a-f]+/\d+`).FindString(h.ann.Open(h.server + "/f/north/needs").Body)
	h.Stop()
	h.Carriers[0].Close()
	cloudtest.Exec(t, h.Owner, "UPDATE cloud.primes SET until = clock_timestamp() + interval '1 day'", "UPDATE cloud.hosts SET serves = clock_timestamp() + interval '1 day' WHERE host <> 900",
		"UPDATE cloud.hosts SET serves = clock_timestamp() - interval '1 day', seen = clock_timestamp() - interval '1 day' WHERE host = 900", "VACUUM ANALYZE")
	h.rests()
	return h
}

func (h *laden) rests() {
	h.t.Helper()
	cloudtest.Exec(h.t, h.Owner, "UPDATE cloud.slack SET until = clock_timestamp() + interval '1 day'")
}

func (h *laden) beats(b cloud.Beat) {
	h.t.Helper()
	if n, err := h.at.Beat(h.t.Context(), "north", b); err != nil || !n.Prime {
		h.t.Fatalf("the machine is not prime: %+v %v", n, err)
	}
}

func (h *laden) toldAct() string { return strings.TrimPrefix(h.told, "/f/north/acts/") }

func redirected(t *testing.T, address string) string {
	t.Helper()
	answer, err := http.DefaultTransport.RoundTrip(asksWith(http.MethodGet, address, ""))
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	return answer.Header.Get("Location")
}

func (h *laden) sends(method, address string, by *browsertest.Browser, page *browsertest.Page) *http.Request {
	return asksWith(method, address, url.Values{"form": {page.Field("form")}}.Encode(), "Cookie", "satelle-session="+by.Cookie(h.server, "satelle-session").Value, "Content-Type", "application/x-www-form-urlencoded")
}

func asksWith(method, address, body string, header ...string) *http.Request {
	r, _ := http.NewRequest(method, address, strings.NewReader(body))
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return r
}

type visit struct {
	name   string
	status int
	reads  bool
	both   bool
	asks   func(at string, s *cloudtest.Stage) *http.Request
}

func (h *laden) visits(tools, parts, acts []string) (all []visit) {
	const ok, moved, seeOther, none = http.StatusOK, http.StatusFound, http.StatusSeeOther, http.StatusNoContent
	add := func(name string, status int, asks func(at string, s *cloudtest.Stage) *http.Request) {
		all = append(all, visit{name: name, status: status, asks: asks})
	}
	reads := func() { all[len(all)-1].reads = true }
	session := "satelle-session=" + h.cookie
	page := func(name string, status int, path string) {
		add("GET "+name, status, func(at string, _ *cloudtest.Stage) *http.Request {
			return asksWith(http.MethodGet, at+path, "", "Cookie", session)
		})
		reads()
	}
	open := func(name string) { page(name, ok, name) }
	in := func(name string, status int, path string) { page("/f/{factory}/"+name, status, "/f/north/"+path) }
	formed := func(name string, status int, path string, fields func() url.Values) {
		add("POST "+name, status, func(at string, _ *cloudtest.Stage) *http.Request {
			form := url.Values{"form": {h.form}}
			maps.Copy(form, fields())
			return asksWith(http.MethodPost, at+path, form.Encode(), "Cookie", session, "Content-Type", "application/x-www-form-urlencoded")
		})
	}
	gives := func(pairs ...string) func() url.Values {
		form := url.Values{}
		for i := 0; i < len(pairs); i += 2 {
			form.Set(pairs[i], pairs[i+1])
		}
		return func() url.Values { return form }
	}
	with := func(bearer string) func(name string, status int, path string, body any) {
		return func(name string, status int, path string, body any) {
			method, _, _ := strings.Cut(name, " ")
			add(name, status, func(at string, _ *cloudtest.Stage) *http.Request {
				text := ""
				if body != nil {
					text = encoded(h.t, body)
				}
				return asksWith(method, at+path, text, "Authorization", "Bearer "+bearer, "Content-Type", "application/json")
			})
		}
	}
	calls, serves := with(h.at.Token), with(h.key)
	rpc := func(name, method string, params any) {
		add(name, ok, func(at string, _ *cloudtest.Stage) *http.Request {
			return asksWith(http.MethodPost, at+"/mcp", encoded(h.t, object{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}),
				"Authorization", "Bearer "+h.token, "Content-Type", "application/json", "Accept", "application/json, text/event-stream")
		})
	}
	offered := func(tool, part string, args object) {
		name := "tool " + tool
		if part != "" {
			name += " " + part
		}
		rpc(name, "tools/call", object{"name": tool, "arguments": args})
	}
	link := func(site, text string) *url.URL {
		to, there := h.ann.Open(h.server + "/f/" + site).Link(text)
		if !there {
			h.t.Fatalf("the page %s offers no %q", site, text)
		}
		return to
	}
	const of, story, heard = "?factory=north", "sto_00000000", "sto_00000002"

	for _, name := range []string{asksHealth, asksMetrics} {
		_, path, _ := strings.Cut(name, " ")
		page(path, ok, path)
		all[len(all)-1].both = true
	}
	page("/", http.StatusNotFound, "/nothing")
	all[len(all)-1].name = "/"
	page("/v1/", http.StatusNotFound, "/v1/nothing")
	all[len(all)-1].name = "/v1/"
	for _, path := range cloud.HubPaths {
		page(path, http.StatusMisdirectedRequest, path+of)
		all[len(all)-1].name = path
	}
	page("/f/", http.StatusNotFound, "/f/north/nothing")
	all[len(all)-1].name = "/f/"
	page("/{$}", ok, "/")
	for _, path := range append(postPaths(), "/install", "/docs", "/blog") {
		open(path)
	}
	page("/about", http.StatusMovedPermanently, "/about")
	for _, path := range []string{"/robots.txt", "/sitemap.xml", "/blog/feed.xml", "/auth/key", "/device", "/settings", "/keys", cloud.LogzPath, "/replay", "/clients", "/f/changes",
		"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		open(path)
	}
	page("/auth/login", seeOther, "/auth/login")
	page("/static/", ok, assets.Path("css/pages.css"))
	page("/clients/change", ok, fmt.Sprintf("/clients/change?client=%d&factory=north", h.client))
	page("/events", ok, "/events"+of)
	add("GET /oauth/authorize", ok, func(at string, _ *cloudtest.Stage) *http.Request {
		return asksWith(http.MethodGet, asks(at, h.clientID, nil), "", "Cookie", session)
	})
	reads()
	page("/f/{$}", ok, "/f/")
	page("/f/switch", ok, "/f/switch?of=north&at=")
	in("{$}", ok, "")
	for _, path := range []string{"now", "needs", "inbox", "process", "changes", "machines", "agents", "sessions", "members", "slack", "github", "mail", "status", "epics", "performance", "workflows", "tasks", "stories"} {
		in(path, ok, path)
	}
	for _, kind := range []string{engine.InRunning, engine.InStopped, engine.InHold, engine.InWaiting, "issues", "schedules"} {
		in(kind, moved, kind)
	}
	in("before/{name}", moved, "before/shelf")
	in("start/{name}", moved, "start/monday")
	in("to/{page}", moved, "to/members")
	in("issues/{issue}", ok, "issues/iss_00000001")
	in("needs/{item}", ok, "needs/"+h.limit)
	in("needs/{item}/{number}", ok, strings.TrimPrefix(h.question, "/f/north/"))
	in("queues/{name}", ok, "queues/monday")
	in("agents/{key}", ok, "agents/agent-scribe")
	in("epics/{key}", ok, "epics/epic-0")
	in("performance/{key}", ok, "performance/repository-desk")
	in("workflows/{key}", ok, "workflows/workflow-essay")
	in("tasks/{key}", ok, "tasks/workflow-press")
	in("machines/{key}", ok, "machines/machine-900")
	in("members/{key}", ok, "members/member-ann")
	in("slack/{key}", ok, "slack/channel-"+wishes)
	in("schedules/{key}", moved, "schedules/schedule-dust")
	in("stories/{item}", ok, "stories/"+story)
	in("acts/{act}", ok, strings.TrimPrefix(h.told, "/f/north/"))
	in("acts/{act}/attachments/{n}", ok, strings.TrimPrefix(h.told, "/f/north/")+"/attachments/1")

	rpc("/mcp", "tools/list", object{})
	reads()
	words := map[string]any{"for": h.number("SELECT worded FROM cloud.live_items WHERE id = $1", story), "title": "Ode", "text": "It pours.", "category": "", "tags": []string{}, "repository": "desk"}
	viewed := map[string]object{"story": {"story": story}, "text": {"story": story, "of": "text"}, "act": {"act": h.toldAct()}, "find": {"words": "story", "ended": true}, "work": {"where": object{"id": story}}}
	seen := map[string]object{"factories": {}, "overview": {}, "form": {}, "releases": {}, "machines": {}, "stories": viewed["find"], "story": viewed["story"], "text": viewed["text"], "act": viewed["act"]}
	changes := maps.Clone(changesOf)
	changes["change"] = lacking(words)
	changes["change"]["story"] = story
	changes["hand_in"] = object{"story": story, "repository": "desk", "branch": "rain", "commit": strings.Repeat("a", 40)}
	act := func(tool, name string, args object) object {
		args = maps.Clone(args)
		if name == "take_back" {
			sum := sha256.Sum256(fmt.Appendf(nil, "%d %s raise", h.client, tool))
			args["act"] = "act_" + hex.EncodeToString(sum[:16])
		}
		return args
	}
	for _, tool := range tools {
		switch args := (object{}); {
		case tool == "read":
			for _, part := range parts {
				args := object{}
				if viewed[part] != nil {
					args = viewed[part]
				}
				offered(tool, part, object{"factories": []string{"north"}, "parts": object{part: args}})
				reads()
			}
		case tool == "do":
			for _, name := range acts {
				offered(tool, name, object{"factory": "north", "act": name, "key": "do " + name, "fields": act("do", name, changes[name])})
			}
		case seen[tool] != nil:
			if maps.Copy(args, seen[tool]); tool != "factories" {
				args["factory"] = "north"
			}
			offered(tool, "", args)
			reads()
		default:
			args = act("old", tool, changes[tool])
			if args["factory"] = "north"; tool != "take_back" {
				args["key"] = "old " + tool
			}
			offered(tool, "", args)
		}
	}

	const sends = "/f/north/acts/act_0000000000000000000000000000000a"
	formed("/f/{factory}/acts/{act}", seeOther, sends, gives("what", cloud.ActTell, "about", heard, "reason", "Hold it"))
	formed("/f/{factory}/acts/{act}/back", seeOther, sends+"/back", gives())
	formed("/f/{factory}/acts/{act}/attachments/{n}/away", seeOther, h.told+"/attachments/1/away", gives())
	formed("/f/{factory}/stories/{item}", seeOther, "/f/north/stories/"+story, gives("do", "send", "for", fmt.Sprint(words["for"]), "title", "Ode", "text", "It pours.", "repository", "desk", "seed", "one"))
	formed("/f/{factory}/needs/{item}/clear", seeOther, "/f/north/needs/"+h.limit+"/clear", gives("event", h.limit))
	formed("/f/{factory}/members", ok, "/f/north/members", gives("do", "invite", "address", "di@example.com", "name", "di", "role", "seer", "sure", "yes"))
	formed("/f/{factory}/machines/{key}/remove", seeOther, "/f/north/machines/machine-900/remove", gives())
	formed("/f/{factory}/mail", seeOther, "/f/north/mail", gives("do", "in", "mail", fmt.Sprint(h.number("SELECT max(id) FROM cloud.mails"))))
	formed("/f/{factory}/slack", seeOther, "/f/north/slack", gives("do", "listen", "channel", slacktest.Permalink(wishes, "1.1")))
	formed("/f/{factory}/github", seeOther, "/f/north/github", gives("do", "save", "repository", "71"))
	formed("/clients/change", seeOther, "/clients/change", gives("client", fmt.Sprint(h.client), "factory", "north", "decision", "allow"))
	formed("/oauth/authorize", seeOther, "/oauth/authorize", func() url.Values {
		to, _ := url.Parse(asks("", h.clientID, url.Values{"decision": {"allow"}}))
		q := to.Query()
		q.Del("resource")
		return q
	})
	formed("/device", ok, "/device", func() url.Values {
		var asked cloud.Device
		post(h.t, h.server+cloud.DevicePath, cloud.Asked{Machine: "shed"}, &asked)
		return url.Values{"user_code": {asked.Word}, "decision": {"approve"}}
	})
	made, key := h.maker().key("spare", "north")
	_, spent := h.maker().key("spent", "north")
	cloudtest.Exec(h.t, h.Owner, "UPDATE cloud.keys SET machine = 'shed'")
	granted(h.t, h.server, h.ann)
	formed("/keys", seeOther, "/keys", gives("key", spent.Fingerprint))
	formed("/clients", seeOther, "/clients", gives("client", fmt.Sprint(h.number("SELECT max(id) FROM cloud.clients"))))

	add("GET /github/connected", seeOther, func(at string, _ *cloudtest.Stage) *http.Request {
		q := url.Values{"state": {link("south/github", choose).Query().Get("state")}, "code": {h.GitHub.Code(at + cloud.GitHubConnectedPath)}}
		return asksWith(http.MethodGet, at+cloud.GitHubConnectedPath+"?"+q.Encode(), "", "Cookie", session)
	})
	add("GET /slack/connected", seeOther, func(at string, _ *cloudtest.Stage) *http.Request {
		to := link("north/slack", "Connect the workspace again")
		q := to.Query()
		q.Set("redirect_uri", at+cloud.SlackConnectedPath)
		to.RawQuery = q.Encode()
		return asksWith(http.MethodGet, redirected(h.t, to.String()), "", "Cookie", session)
	})
	add("POST /slack/events", ok, func(at string, _ *cloudtest.Stage) *http.Request {
		body, stamp := slacktest.Event(wishes, "UZOE", "", "1700000000.000100", named+"An ode, please."), strconv.FormatInt(time.Now().Unix(), 10)
		return asksWith(http.MethodPost, at+cloud.SlackEventsPath, body, "Content-Type", "application/json", "X-Slack-Request-Timestamp", stamp, "X-Slack-Signature", slack.Sign(slacktest.SigningSecret, stamp, []byte(body)))
	})
	add("POST /hooks/github", none, func(at string, _ *cloudtest.Stage) *http.Request {
		body := leak().Event()
		return asksWith(http.MethodPost, at+cloud.GitHubHookPath, string(body), "Content-Type", "application/json", "X-GitHub-Event", "issues", "X-Hub-Signature-256", githubtest.Sign(h.GitHub.WebhookSecret, body))
	})
	add("POST /hooks/resend", none, func(at string, _ *cloudtest.Stage) *http.Request {
		body := h.Mail.Webhook(h.toNorth(posttest.Mail{From: "Eve <eve@example.org>", Subject: "Another lamp"}))
		r := asksWith(http.MethodPost, at+cloud.HookPath, string(body))
		r.Header = h.Mail.Sign(body, time.Now())
		return r
	})

	add("GET /auth/callback", seeOther, func(at string, s *cloudtest.Stage) *http.Request {
		const flow = "a-flow"
		derives := func(use string) string {
			sum := sha256.Sum256([]byte(use + " " + flow))
			return base64.RawURLEncoding.EncodeToString(sum[:])
		}
		s.Issuer.SignIn(annIdentity)
		proof := sha256.Sum256([]byte(derives("verifier")))
		q := url.Values{"response_type": {"code"}, "client_id": {s.Issuer.ClientID}, "redirect_uri": {at + "/auth/callback"}, "state": {derives("state")}, "nonce": {derives("nonce")},
			"code_challenge": {base64.RawURLEncoding.EncodeToString(proof[:])}, "code_challenge_method": {"S256"}}
		return asksWith(http.MethodGet, redirected(h.t, s.Issuer.URL+"/authorize?"+q.Encode()), "", "Cookie", fmt.Sprintf("satelle-flow=%s.%d.", flow, time.Now().Unix()))
	})
	add("POST /auth/key", seeOther, func(at string, _ *cloudtest.Stage) *http.Request {
		return asksWith(http.MethodPost, at+"/auth/key", url.Values{"key": {h.reader}}.Encode(), "Content-Type", "application/x-www-form-urlencoded")
	})
	add("POST /auth/check", seeOther, func(at string, _ *cloudtest.Stage) *http.Request {
		return asksWith(http.MethodPost, at+"/auth/check", h.pair.Proof(h.t, at, cloudtest.Value(h.t, h.server)).Encode(), "Content-Type", "application/x-www-form-urlencoded")
	})
	leaves := h.SignIn(h.server, cloudtest.Ann)
	add("POST /auth/logout", seeOther, func(at string, _ *cloudtest.Stage) *http.Request {
		return h.sends(http.MethodPost, at+"/auth/logout", leaves, leaves.Open(h.server+"/settings"))
	})
	invited := strings.TrimPrefix(h.invites("cy", "seer"), h.server)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		add(method+" /invitation/{secret}", map[string]int{http.MethodGet: ok, http.MethodPost: seeOther}[method], func(at string, _ *cloudtest.Stage) *http.Request {
			cy, letter := h.signsIn("cy", invited)
			return h.sends(method, at+invited, cy, letter)
		})
	}

	add("POST /oauth/register", http.StatusCreated, func(at string, _ *cloudtest.Stage) *http.Request {
		return asksWith(http.MethodPost, at+"/oauth/register", `{"client_name":"Another","redirect_uris":["`+backAt+`"]}`, "Content-Type", "application/json")
	})
	add("POST /oauth/token", ok, func(at string, _ *cloudtest.Stage) *http.Request {
		return asksWith(http.MethodPost, at+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {h.clientID}, "refresh_token": {h.refresh}}.Encode(), "Content-Type", "application/x-www-form-urlencoded")
	})

	calls("GET /v1/address", ok, cloud.AddressPath, nil)
	reads()
	calls("GET /v1/services", ok, cloud.ServicesPath+of, nil)
	reads()
	calls("GET /v1/items/{item}", ok, cloud.ItemsPath+story, nil)
	reads()
	calls("GET /v1/keys", ok, cloud.KeysPath, nil)
	reads()
	calls("GET /v1/key", ok, cloud.KeyPath+"?"+url.Values{"fingerprint": {key.Fingerprint}}.Encode(), nil)
	reads()
	fresh, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	calls("POST /v1/keys", ok, cloud.KeysPath, cloud.NewKey{Name: "another", Public: fresh, Factory: "north", Machine: "shed"})
	calls("POST /v1/challenge", ok, cloud.ChallengePath, nil)
	calls("POST /v1/device", ok, cloud.DevicePath, cloud.Asked{Machine: "shed"})
	calls("POST /v1/git-token", ok, cloud.GitTokenPath, cloud.AskGitToken{Factory: "north"})
	calls("POST /v1/github", ok, cloud.GitHubPath, cloud.AskGitHub{Factory: "north"})
	calls("POST /v1/invitations", ok, cloud.InvitationsPath, cloud.AskInvitations{Factory: "north"})
	reads()
	calls("POST /v1/invitations", ok, cloud.InvitationsPath, cloud.AskInvitations{Factory: "north", Do: cloud.InvitationInvite, Address: "eli@example.com", Name: "eli", Role: "seer"})
	add("POST /v1/keys/token", ok, func(at string, _ *cloudtest.Stage) *http.Request {
		said := h.maker().statement(made)
		said.Server = at
		return asksWith(http.MethodPost, at+cloud.KeyTokenPath, encoded(h.t, signed(made, said)), "Content-Type", "application/json")
	})
	calls("POST /v1/keys/revoke", none, cloud.KeyRevokePath, cloud.RevokeKey{Key: key.Name})
	add("POST /v1/token", ok, func(at string, _ *cloudtest.Stage) *http.Request {
		var asked cloud.Device
		post(h.t, h.server+cloud.DevicePath, cloud.Asked{Machine: "shed"}, &asked)
		cloudtest.Confirm(h.ann, h.server, asked.Word, "approve")
		return asksWith(http.MethodPost, at+cloud.TokenPath, encoded(h.t, cloud.Redeem{Code: asked.Code}), "Content-Type", "application/json")
	})
	with(signedIn(h.t, h.server, h.hub, h.ann).Token)("POST /v1/revoke", none, cloud.RevokePath, nil)
	serves("POST /v1/requests", ok, cloud.RequestsPath, cloud.Post{Title: "The door is open", Text: "wide", Mark: "door"})
	serves("GET /v1/requests/{request}", ok, cloud.RequestsPath+"/"+h.request, nil)
	reads()

	question := object{"version": 1, "parts": object{}}
	for _, part := range parts {
		if part != "actions" && slices.Contains(query.Names(), part) {
			question["parts"].(object)[part] = object{}
		}
	}
	for _, part := range []string{"messages", "work"} {
		question["parts"].(object)[part] = object{"where": object{"item": story}}
	}
	question["parts"].(object)["work"] = viewed["work"]
	term, lead := h.number("SELECT term FROM cloud.primes"), h.number("SELECT host FROM cloud.primes")
	calls("GET /v1/head", ok, cloud.HeadPath+of, nil)
	reads()
	calls("GET /v1/events", ok, cloud.EventsPath+of, nil)
	reads()
	calls("GET /v1/hosts", ok, cloud.HostsPath+of, nil)
	reads()
	calls("GET /v1/sessions", ok, cloud.SessionsPath+of, nil)
	reads()
	calls(asksNotices, ok, cloud.NoticesPath+of, nil)
	reads()
	calls("GET /v1/attachments/{sum}", ok, cloud.AttachmentsPath+h.sum+of, nil)
	reads()
	calls("POST /v1/query", ok, cloud.QueryPath+of, question)
	reads()
	calls("POST /v1/factories", ok, cloud.FactoriesPath, cloud.Join{Name: "north", First: h.north.kept[0]})
	add("POST /v1/events", ok, func(at string, _ *cloudtest.Stage) *http.Request {
		f := h.north
		f.must(f.book.Describe(heard, "verse", []string{fmt.Sprintf("mood:new-%d", len(f.kept))}, patron))
		body := encoded(h.t, f.kept[f.sent:])
		f.sent = len(f.kept)
		return asksWith(http.MethodPost, at+cloud.EventsPath+of, body, "Authorization", "Bearer "+h.at.Token, "Content-Type", "application/json")
	})
	calls("POST /v1/prime", ok, cloud.PrimePath+of, cloud.Beat{Term: uint64(term), Acts: true, Clients: true, Members: true, Mail: true, Letters: true, Services: true, Readers: true, Slack: true, GitHub: true,
		Machines: true, Issues: true, Keys: true, Commands: true, Questions: true, Attachments: true, AnswerAttachments: true, Offer: offertest.Of(`{"items":3}`)})
	calls("POST /v1/orders", ok, cloud.OrdersPath+of, cloud.Order{ID: "ord_1", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}})
	command := "&" + url.Values{"id": {"cmd_1"}}.Encode()
	calls("POST /v1/commands", ok, cloud.CommandsPath+of, cloud.Command{ID: "cmd_1", Act: "hold", By: "ann", Kind: ledger.KindPerson})
	calls("GET /v1/commands", ok, cloud.CommandsPath+of+command, nil)
	calls("DELETE /v1/commands", ok, cloud.CommandsPath+of+command, nil)
	calls("POST /v1/lead", ok, cloud.LeadPath+of, cloud.Lead{Host: int64(lead), Term: uint64(term)})
	calls("POST /v1/hand-back", ok, cloud.HandBackPath+of, nil)
	formed("/replay", seeOther, "/replay", gives("factory", fmt.Sprint(h.number("SELECT id FROM cloud.factories WHERE name = 'north'"))))
	return all
}

func (h *laden) program(t *testing.T, name string, s *cloudtest.Stage) (requests, metrics string) {
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	p := service.Program{Name: name, Open: func(ctx context.Context, at *service.Service) (service.Work, error) {
		if name == cloud.HubName {
			held, err := store.OpenHub(ctx, s.Hub, nil)
			if err != nil {
				return service.Work{}, err
			}
			return service.Work{Handler: http.NotFoundHandler(), Known: held.Known, Close: held.Close}, nil
		}
		held, err := store.OpenServer(ctx, s.Setup(cloudtest.Ann), nil, at.Log)
		if err != nil {
			return service.Work{}, err
		}
		return service.Work{Handler: http.NotFoundHandler(), Known: held.Known, Close: held.Close}, nil
	}}
	go func() {
		ended <- p.Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--metrics-addr", "127.0.0.1:0"}, io.Discard, &s.Log)
	}()
	t.Cleanup(func() {
		stop()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	listens := regexp.MustCompile(`(?s)requests listening on (\S+)\n.*metrics listening on (\S+)\n`)
	testutil.Until(t, time.Millisecond, name+" listens", func() bool { return listens.MatchString(s.Log.String()) }, s.Log.String)
	at := listens.FindStringSubmatch(s.Log.String())
	return "http://" + at[1], "http://" + at[2]
}

func (h *laden) asked(t *testing.T, v visit, where string, done func(b bound, said []string)) {
	through := h.Database
	server, atServer := cloudtest.Rows(t, h.Database.Server)
	hub, ofHub := cloudtest.Rows(t, h.Database.Hub)
	through.Server, through.Hub = server, hub
	take := func() [][][]byte { return append(atServer.Take(), ofHub.Take()...) }
	var rows [][][]byte
	var s *cloudtest.Stage
	t.Cleanup(func() {
		if t.Failed() {
			return
		}
		if route := v.route(); where == cloud.ServerName && !v.both && metricIn(t, (&large{Stage: s, t: t}).metrics(), "satelle_request_seconds_count", route) != 1 {
			t.Errorf("the request did not come to the route %q", route)
		}
		b := sizeOf(append(rows, take()...))
		done(b, append(atServer.Said(), ofHub.Said()...))
	})
	if !v.reads {
		h.rests()
	}
	s = cloudtest.On(t, through)
	s.Still, s.Store, s.Checks, s.CheckFactory = true, h.Store, h.Checks, h.CheckFactory
	runs := v.name == asksReplay
	if s.Idle = !runs; s.Idle {
		s.Mail, s.Slack, s.GitHub = h.Mail, h.Slack, h.GitHub
	} else {
		s.Store = nil
	}
	at := ""
	switch {
	case v.name == asksHealth:
		at, _ = h.program(t, where, s)
	case v.name == asksMetrics:
		_, at = h.program(t, where, s)
	case where == cloud.HubName:
		at = s.StartHub().URL
	default:
		if at = s.StartServer(cloudtest.Ann, h.hub).URL; !runs {
			s.Stop()
			s.Carriers[0].Close()
		}
	}
	r := v.asks(at, s)
	take()
	atServer.Said()
	ofHub.Said()
	answer, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	if v.name == asksNotices {
		looks := 0
		testutil.Until(t, time.Millisecond, "the service looks for news twice", func() bool {
			for _, row := range take() {
				if bytes.HasPrefix(row[len(row)-1], []byte("prime ")) {
					looks++
				}
				if looks < 2 {
					rows = append(rows, row)
				}
			}
			return looks == 2
		}, nil)
		take = func() [][][]byte { return nil }
		return
	}
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		t.Fatal(err)
	}
	if answer.StatusCode != v.status || strings.Contains(string(body), isRead) || strings.Contains(string(body), `"isError":true`) || strings.Contains(string(body), `\"fault\"`) {
		t.Errorf("it is answered %d, and not %d:\n%.3000s\n%s", answer.StatusCode, v.status, body, s.Log.String())
	}
	if runs {
		testutil.Until(t, 10*time.Millisecond, "the live rows are written anew", func() bool { return h.number("SELECT count(*) FROM cloud.replays WHERE ended IS NOT NULL") == 1 }, nil)
	}
}

func (v visit) route() string {
	if strings.HasPrefix(v.name, "tool ") {
		return "/mcp"
	}
	return v.name
}

func TestEveryRequestReadsNoMoreThanItsBoundAlsoJustAfterAStart(t *testing.T) {
	bounds := boundsIn(t)
	h := newLaden(t)
	tools, parts, acts := web.Offered()
	visits, calls := h.visits(tools, parts, acts), web.Calls()
	served := slices.Concat([]string{asksHealth, asksMetrics}, web.RoutesOf(h.Site), calls)
	for _, tool := range tools {
		if tool != "read" && tool != "do" {
			served = append(served, "tool "+tool)
		}
	}
	for _, part := range parts {
		served = append(served, "tool read "+part)
	}
	for _, act := range acts {
		served = append(served, "tool do "+act)
	}
	asks := map[string]bool{}
	for _, v := range visits {
		asks[v.name] = true
	}
	for _, name := range served {
		if _, there := bounds[name]; !there {
			t.Errorf("%s has no bound in %s", name, boundsFile)
		}
		if !asks[name] {
			t.Errorf("%s is served, and this test does not ask it", name)
		}
	}
	for name := range bounds {
		if !slices.Contains(served, name) {
			t.Errorf("%s has a bound for %s, which is not served", boundsFile, name)
		}
	}
	within := func(t *testing.T, v visit) {
		at := []string{cloud.ServerName}
		if slices.Contains(calls, v.name) {
			at = []string{cloud.HubName}
		} else if v.both {
			at = append(at, cloud.HubName)
		}
		for _, where := range at {
			t.Run(v.name+" at "+where, func(t *testing.T) {
				if v.reads {
					t.Parallel()
				}
				h.asked(t, v, where, func(b bound, said []string) {
					most, there := bounds[v.name]
					t.Logf("%s reads %d rows and %d bytes", v.name, b.rows, b.bytes)
					if there && (b.rows > most.rows || b.bytes > most.bytes) {
						t.Errorf("%s at %s reads %d rows and %d bytes, and its bound is %d rows and %d bytes", v.name, where, b.rows, b.bytes, most.rows, most.bytes)
					}
					if v.name != asksHealth && slices.ContainsFunc(said, func(text string) bool { return strings.Contains(text, "session_records") }) != listsSessions[v.name] {
						t.Errorf("%s at %s reads the records of sessions: %t", v.name, where, !listsSessions[v.name])
					}
				})
			})
		}
	}
	t.Run("reads", func(t *testing.T) {
		for _, v := range visits {
			if v.reads {
				within(t, v)
			}
		}
	})
	for _, v := range visits {
		if !v.reads {
			within(t, v)
		}
	}
}
