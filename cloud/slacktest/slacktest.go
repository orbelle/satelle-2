package slacktest

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/slack"
)

const (
	ClientID      = "1001.2002"
	ClientSecret  = "slack-client-secret-1"
	SigningSecret = "slack-signing-secret-1"
	Team          = "T0ACME"
	Workspace     = "Acme"
	Bot           = "U0SATELLE"

	Away    = "away"
	Limited = "limited"
	Cut     = "cut"
)

type Person struct {
	Email       string
	Unconfirmed bool
	Team        string
	Bot         bool
	Deleted     bool
}

type message struct {
	channel, thread, ts, text string
	metadata                  json.RawMessage
	posted                    bool
}

type Slack struct {
	*httptest.Server

	t        testing.TB
	mu       sync.Mutex
	keys     []string
	codes    map[string]string
	people   map[string]Person
	channels map[string]bool
	said     []message
	last     int64
	fault    string
	calls    map[string]int
}

func New(t testing.TB) *Slack {
	t.Helper()
	s := &Slack{t: t, codes: map[string]string{}, people: map[string]Person{}, channels: map[string]bool{}, calls: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/v2/authorize", s.authorize)
	mux.HandleFunc("POST /api/{method}", s.api)
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *Slack) App() *slack.App {
	return &slack.App{URL: s.URL, ClientID: ClientID, ClientSecret: ClientSecret, SigningSecret: SigningSecret}
}

func (s *Slack) Joins(id string, p Person) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.people[id] = p
}

func (s *Slack) Channel(id string, invited bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.channels[id] = invited
}

func (s *Slack) Fails(how string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fault = how
}

func (s *Slack) Revoke() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = nil
}

func (s *Slack) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{ClientSecret, SigningSecret}, s.keys...)
}

func (s *Slack) Calls(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[method]
}

func (s *Slack) Posts(channel, thread string) (texts []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.said {
		if m.posted && m.channel == channel && (thread == "" || m.thread == thread) {
			texts = append(texts, m.text)
		}
	}
	return texts
}

func (s *Slack) stamp() string {
	s.last = max(s.last+1, time.Now().UnixMicro())
	return fmt.Sprintf("%d.%06d", s.last/1e6, s.last%1e6)
}

func (s *Slack) Says(server, channel, person, thread, text string) (ts string) {
	s.t.Helper()
	s.mu.Lock()
	ts = s.stamp()
	s.said = append(s.said, message{channel: channel, thread: thread, ts: ts, text: text})
	s.mu.Unlock()
	if got := s.Sends(server, Event(channel, person, thread, ts, text)); got != http.StatusOK {
		s.t.Fatalf("the server answers the event of Slack with %d", got)
	}
	return ts
}

func Event(channel, person, thread, ts, text string) string {
	event := map[string]string{"type": "message", "channel": channel, "user": person, "text": text, "ts": ts}
	if thread != "" {
		event["thread_ts"] = thread
	}
	body, _ := json.Marshal(map[string]any{"type": "event_callback", "team_id": Team, "event": event})
	return string(body)
}

func (s *Slack) Sends(server, body string) (status int) {
	s.t.Helper()
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	status, _ = s.Delivers(server, body, stamp, slack.Sign(SigningSecret, stamp, []byte(body)))
	return status
}

func (s *Slack) Delivers(server, body, stamp, signature string) (status int, answer string) {
	s.t.Helper()
	r, err := http.NewRequest(http.MethodPost, server+"/slack/events", strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Slack-Request-Timestamp", stamp)
	r.Header.Set("X-Slack-Signature", signature)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(text)
}

func (s *Slack) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != ClientID || q.Get("scope") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	code := rand.Text()
	s.mu.Lock()
	s.codes[code] = q.Get("redirect_uri")
	s.mu.Unlock()
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
}

func (s *Slack) api(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	method := r.PathValue("method")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[method]++
	refuses := func(code string) { json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": code}) }
	switch s.fault {
	case Away:
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	case Limited:
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	case Cut:
		if method == "chat.postMessage" {
			s.answers(method, r.PostForm)
			s.fault = ""
			panic(http.ErrAbortHandler)
		}
	case "":
	default:
		refuses(s.fault)
		return
	}
	if method == "oauth.v2.access" {
		id, secret, _ := r.BasicAuth()
		redirect, known := s.codes[r.PostForm.Get("code")]
		delete(s.codes, r.PostForm.Get("code"))
		if !known || redirect != r.PostForm.Get("redirect_uri") || id != ClientID || secret != ClientSecret {
			refuses("invalid_code")
			return
		}
		key := "xoxb-" + rand.Text()
		s.keys = append(s.keys, key)
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "access_token": key, "bot_user_id": Bot, "team": map[string]string{"id": Team, "name": Workspace}})
		return
	}
	if len(s.keys) == 0 || r.Header.Get("Authorization") != "Bearer "+s.keys[len(s.keys)-1] {
		refuses("invalid_auth")
		return
	}
	said := s.answers(method, r.PostForm)
	if code, refused := said["error"].(string); refused {
		refuses(code)
		return
	}
	said["ok"] = true
	json.NewEncoder(w).Encode(said)
}

func (s *Slack) answers(method string, form url.Values) map[string]any {
	fails := func(code string) map[string]any { return map[string]any{"error": code} }
	channel := form.Get("channel")
	invited, there := s.channels[channel]
	switch method {
	case "users.info":
		p, known := s.people[form.Get("user")]
		if !known {
			return fails("user_not_found")
		}
		team := Team
		if p.Team != "" {
			team = p.Team
		}
		return map[string]any{"user": map[string]any{"team_id": team, "is_email_confirmed": !p.Unconfirmed, "is_bot": p.Bot, "deleted": p.Deleted, "profile": map[string]string{"email": p.Email}}}
	case "conversations.info":
		if !there {
			return fails("channel_not_found")
		}
		return map[string]any{"channel": map[string]any{"id": channel, "name": strings.ToLower(channel), "is_member": invited}}
	case "chat.getPermalink":
		return map[string]any{"permalink": Permalink(channel, form.Get("message_ts"))}
	case "chat.postMessage":
		if !invited {
			return fails("not_in_channel")
		}
		m := message{channel: channel, thread: form.Get("thread_ts"), ts: s.stamp(), text: form.Get("text"), metadata: json.RawMessage(form.Get("metadata")), posted: true}
		s.said = append(s.said, m)
		return map[string]any{"ts": m.ts}
	case "conversations.replies":
		found := []map[string]any{}
		for _, m := range s.said {
			if m.channel != channel || m.ts != form.Get("ts") && (m.thread != form.Get("ts") || m.ts < form.Get("oldest")) {
				continue
			}
			shown := map[string]any{"ts": m.ts, "text": m.text}
			if m.posted && form.Get("include_all_metadata") == "true" {
				shown["metadata"] = m.metadata
			}
			found = append(found, shown)
		}
		return map[string]any{"messages": found}
	}
	return fails("unknown_method")
}

func Permalink(channel, ts string) string {
	return "https://acme.slack.example/archives/" + channel + "/p" + strings.ReplaceAll(ts, ".", "")
}

var link = regexp.MustCompile(`https?://\S+$`)

func LinkIn(text string) string { return link.FindString(text) }
