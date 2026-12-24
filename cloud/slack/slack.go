package slack

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Site = "https://slack.com"

	fresh    = 5 * time.Minute
	patience = 10 * time.Second
	answer   = 8 << 20
	longest  = 39000
	posted   = "satelle_post"
	cutShort = "\n… The rest is on the page."
)

var Scopes = []string{"channels:history", "groups:history", "chat:write", "users:read", "users:read.email", "channels:read", "groups:read"}

type App struct {
	URL           string
	ClientID      string
	ClientSecret  string
	SigningSecret string
}

type Class int

const (
	Waits Class = iota
	Stops
	GivesUp
)

type Refusal struct {
	Class    Class
	Code     string
	After    time.Duration
	NotTaken bool
}

func (r Refusal) Error() string {
	if r.Code == "" {
		return "Slack does not answer"
	}
	return "Slack answers " + r.Code
}

var (
	waiting  = []string{"fatal_error", "internal_error", "service_unavailable", "ratelimited", "rate_limited"}
	stopping = []string{"invalid_auth", "account_inactive", "token_revoked", "token_expired", "not_authed", "missing_scope"}
	unknown  = []string{"user_not_found", "user_not_visible"}
	coded    = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

func refusal(code string, after time.Duration) Refusal {
	r := Refusal{Class: GivesUp, Code: code, After: after}
	if !coded.MatchString(code) {
		r.Code = "an unknown fault"
	}
	switch {
	case slices.Contains(waiting, code):
		r.Class, r.NotTaken = Waits, strings.HasPrefix(code, "rate")
	case slices.Contains(stopping, code):
		r.Class, r.NotTaken = Stops, true
	}
	return r
}

func (a *App) Signed(h http.Header, body []byte, now time.Time) bool {
	stamp := h.Get("X-Slack-Request-Timestamp")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || now.Sub(time.Unix(seconds, 0)).Abs() > fresh {
		return false
	}
	return hmac.Equal([]byte(Sign(a.SigningSecret, stamp, body)), []byte(h.Get("X-Slack-Signature")))
}

func Sign(secret, stamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + stamp + ":"))
	mac.Write(body)
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

func (a *App) SignIn(redirect, state string) string {
	return a.URL + "/oauth/v2/authorize?" + url.Values{"client_id": {a.ClientID}, "scope": {strings.Join(Scopes, ",")}, "redirect_uri": {redirect}, "state": {state}}.Encode()
}

type Workspace struct{ Team, Name, Bot, Key string }

func (a *App) Exchange(ctx context.Context, code, redirect string) (w Workspace, err error) {
	var said struct {
		Key  string `json:"access_token"`
		Bot  string `json:"bot_user_id"`
		Team struct{ ID, Name string }
	}
	err = a.call(ctx, "", "oauth.v2.access", url.Values{"code": {code}, "redirect_uri": {redirect}}, &said)
	if err == nil && (said.Key == "" || said.Bot == "" || said.Team.ID == "") {
		err = errors.New("Slack names no workspace, no app in it or no key")
	}
	return Workspace{said.Team.ID, said.Team.Name, said.Bot, said.Key}, err
}

type Person struct {
	Team      string `json:"team_id"`
	Confirmed bool   `json:"is_email_confirmed"`
	Bot       bool   `json:"is_bot"`
	Deleted   bool
	Profile   struct{ Email string }
}

func (p Person) Address(team string) string {
	if !p.Confirmed || p.Bot || p.Deleted || p.Team != team {
		return ""
	}
	return strings.TrimSpace(p.Profile.Email)
}

func (a *App) Person(ctx context.Context, key, id string) (Person, error) {
	var said struct{ User Person }
	err := a.call(ctx, key, "users.info", url.Values{"user": {id}}, &said)
	var refused Refusal
	if errors.As(err, &refused) && slices.Contains(unknown, refused.Code) {
		return Person{}, nil
	}
	return said.User, err
}

type Channel struct {
	ID       string
	Name     string
	Member   bool `json:"is_member"`
	Archived bool `json:"is_archived"`
}

func (a *App) Channel(ctx context.Context, key, id string) (Channel, error) {
	var said struct{ Channel Channel }
	err := a.call(ctx, key, "conversations.info", url.Values{"channel": {id}}, &said)
	return said.Channel, err
}

func (a *App) Permalink(ctx context.Context, key, channel, ts string) (string, error) {
	var said struct{ Permalink string }
	err := a.call(ctx, key, "chat.getPermalink", url.Values{"channel": {channel}, "message_ts": {ts}}, &said)
	return said.Permalink, err
}

type metadata struct {
	Type    string            `json:"event_type"`
	Payload map[string]string `json:"event_payload"`
}

func (a *App) Post(ctx context.Context, key, channel, thread, id, text string) (ts string, err error) {
	mark, err := json.Marshal(metadata{posted, map[string]string{"id": id}})
	if err != nil {
		return "", err
	}
	var said struct{ TS string }
	err = a.call(ctx, key, "chat.postMessage", url.Values{"channel": {channel}, "thread_ts": {thread}, "text": {text}, "metadata": {string(mark)}, "unfurl_links": {"false"}, "unfurl_media": {"false"}}, &said)
	if err == nil && said.TS == "" {
		err = Refusal{}
	}
	return said.TS, err
}

func (a *App) Find(ctx context.Context, key, channel, thread, id string, since time.Time) (ts string, err error) {
	asked := url.Values{"channel": {channel}, "ts": {thread}, "oldest": {strconv.FormatInt(since.Add(-fresh).Unix(), 10)}, "include_all_metadata": {"true"}}
	for {
		var said struct {
			Messages []struct {
				TS       string
				Metadata metadata
			}
			Next struct {
				Cursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := a.call(ctx, key, "conversations.replies", asked, &said); err != nil {
			return "", err
		}
		for _, m := range said.Messages {
			if m.Metadata.Type == posted && m.Metadata.Payload["id"] == id {
				return m.TS, nil
			}
		}
		if said.Next.Cursor == "" {
			return "", nil
		}
		asked.Set("cursor", said.Next.Cursor)
	}
}

func (a *App) call(ctx context.Context, key, method string, values url.Values, into any) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, a.URL+"/api/"+method, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if key == "" {
		r.SetBasicAuth(url.QueryEscape(a.ClientID), url.QueryEscape(a.ClientSecret))
	} else {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return Refusal{}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, answer))
	seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	after := time.Duration(max(0, seconds)) * time.Second
	if resp.StatusCode == http.StatusTooManyRequests {
		return refusal("ratelimited", after)
	}
	var said struct {
		OK    bool
		Error string
	}
	if err != nil || resp.StatusCode >= http.StatusInternalServerError || json.Unmarshal(body, &said) != nil {
		return Refusal{After: after}
	}
	if !said.OK {
		return refusal(said.Error, after)
	}
	if json.Unmarshal(body, into) != nil {
		return Refusal{}
	}
	return nil
}

type Heard struct {
	Challenge string
	Team      string
	Channel   string
	TS        string
	Thread    string
	Person    string
	Text      string
}

func Read(body []byte) (h Heard, err error) {
	var said struct {
		Type      string
		Challenge string
		Team      string `json:"team_id"`
		Event     struct {
			Type    string
			Subtype string
			Channel string
			User    string
			Bot     string `json:"bot_id"`
			Text    string
			TS      string
			Thread  string `json:"thread_ts"`
		}
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&said); err != nil {
		return h, err
	}
	e := said.Event
	switch {
	case said.Type == "url_verification":
		return Heard{Challenge: said.Challenge}, nil
	case said.Type != "event_callback" || e.Type != "message" || e.Bot != "" || e.User == "" || e.TS == "" || !slices.Contains([]string{"", "thread_broadcast", "file_share"}, e.Subtype):
		return h, nil
	}
	return Heard{Team: said.Team, Channel: e.Channel, TS: e.TS, Thread: cmp.Or(e.Thread, e.TS), Person: e.User, Text: strings.ReplaceAll(e.Text, "\x00", "")}, nil
}

var (
	marked  = regexp.MustCompile(`<([^<>]*)>`)
	spelled = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	escaped = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

func Typed(text, bot string) (words string, named bool) {
	words = marked.ReplaceAllStringFunc(text, func(m string) string {
		target, label, _ := strings.Cut(m[1:len(m)-1], "|")
		switch {
		case target == "@"+bot:
			named = true
			return ""
		case strings.HasPrefix(target, "#"):
			return "#" + cmp.Or(label, target[1:])
		case strings.HasPrefix(target, "@"):
			return "@" + cmp.Or(strings.TrimPrefix(label, "@"), target[1:])
		case strings.HasPrefix(target, "!"):
			return cmp.Or(label, "@"+target[1:])
		case label == "" || strings.HasSuffix(strings.TrimSuffix(target, "/"), strings.TrimSuffix(label, "/")):
			return strings.TrimPrefix(target, "mailto:")
		}
		return label + " (" + strings.TrimPrefix(target, "mailto:") + ")"
	})
	return strings.TrimSpace(spelled.Replace(words)), named
}

func Shown(text, link string) string {
	text = escaped.Replace(strings.TrimSpace(text))
	if utf8.RuneCountInString(text) > longest {
		runes := []rune(text)[:longest]
		if i := slices.Index(runes[longest-5:], '&'); i >= 0 && !slices.Contains(runes[longest-5+i:], ';') {
			runes = runes[:longest-5+i]
		}
		text = string(runes) + cutShort
	}
	return text + "\n" + escaped.Replace(link)
}
