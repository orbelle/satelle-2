package slack_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/slack"
)

func TestOnlyWhatSlackSignedInTheLastFiveMinutesIsAccepted(t *testing.T) {
	t.Parallel()
	const secret, stamp, signature = "8f742231b10e8888abcd99yyyzzz85a5", "1531420618", "v0=a2114d57b48eac39b9ad189dd8316235a7b4a8d21a10bd27519666489c69b503"
	const body = "token=xyzz0WbapA4vBCDEFasx0q6G&team_id=T1DC2JH3J&team_domain=testteamnow&channel_id=G8PSS9T3V&channel_name=foobar&user_id=U2CERLKJA&user_name=roadrunner&command=%2Fwebhook-collect&text=&response_url=https%3A%2F%2Fhooks.slack.com%2Fcommands%2FT1DC2JH3J%2F397700885554%2F96rGlfmibIGlgcZRskXaIFfN&trigger_id=398738663015.47445629121.803a0bc887a14d10d2c447fce8b6703c"
	sent := time.Unix(1531420618, 0)
	for name, one := range map[string]struct {
		secret, stamp, signature, body string
		now                            time.Time
		taken                          bool
	}{
		"as it was sent":        {secret, stamp, signature, body, sent, true},
		"almost too late":       {secret, stamp, signature, body, sent.Add(5 * time.Minute), true},
		"too late":              {secret, stamp, signature, body, sent.Add(5*time.Minute + time.Second), false},
		"from the future":       {secret, stamp, signature, body, sent.Add(-5*time.Minute - time.Second), false},
		"another body":          {secret, stamp, signature, body + "&more=1", sent, false},
		"another secret":        {"another", stamp, signature, body, sent, false},
		"another time":          {secret, "1531420619", signature, body, sent, false},
		"no signature":          {secret, stamp, "", body, sent, false},
		"no time":               {secret, "", signature, body, sent, false},
		"a time that is no one": {secret, "soon", signature, body, sent, false},
	} {
		h := http.Header{}
		h.Set("X-Slack-Request-Timestamp", one.stamp)
		h.Set("X-Slack-Signature", one.signature)
		app := &slack.App{SigningSecret: one.secret}
		if got := app.Signed(h, []byte(one.body), one.now); got != one.taken {
			t.Errorf("%s: that it is accepted is %v", name, got)
		}
	}
}

func TestEachRefusalOfSlackSaysWhetherToWaitToStopOrToGiveUp(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct {
		status int
		body   string
		after  int
		class  slack.Class
		says   string
	}{
		"it is away":              {http.StatusServiceUnavailable, "<html>", 0, slack.Waits, "does not answer"},
		"it limits the calls":     {http.StatusTooManyRequests, "", 30, slack.Waits, "ratelimited"},
		"it says so in words":     {http.StatusOK, `{"ok":false,"error":"rate_limited"}`, 0, slack.Waits, "rate_limited"},
		"it has a fault":          {http.StatusOK, `{"ok":false,"error":"internal_error"}`, 0, slack.Waits, "internal_error"},
		"it answers nonsense":     {http.StatusOK, `<html>`, 0, slack.Waits, "does not answer"},
		"the key is revoked":      {http.StatusOK, `{"ok":false,"error":"token_revoked"}`, 0, slack.Stops, "token_revoked"},
		"a permission is missing": {http.StatusOK, `{"ok":false,"error":"missing_scope"}`, 0, slack.Stops, "missing_scope"},
		"the channel is archived": {http.StatusOK, `{"ok":false,"error":"is_archived"}`, 0, slack.GivesUp, "is_archived"},
		"it says something long":  {http.StatusOK, `{"ok":false,"error":"no <key-1> here"}`, 0, slack.GivesUp, "an unknown fault"},
	} {
		at := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if one.after != 0 {
				w.Header().Set("Retry-After", strconv.Itoa(one.after))
			}
			w.WriteHeader(one.status)
			w.Write([]byte(one.body))
		}))
		_, err := (&slack.App{URL: at.URL}).Post(t.Context(), "key-1", "C1", "1.1", "7", "a word")
		at.Close()
		var refused slack.Refusal
		if !errors.As(err, &refused) || refused.Class != one.class || refused.After != time.Duration(one.after)*time.Second || !strings.Contains(err.Error(), one.says) || strings.Contains(err.Error(), "key-1") {
			t.Errorf("%s: %+v", name, err)
		}
	}
	gone := httptest.NewServer(nil)
	gone.Close()
	var refused slack.Refusal
	if _, err := (&slack.App{URL: gone.URL}).Post(t.Context(), "key-1", "C1", "1.1", "7", "a word"); !errors.As(err, &refused) || refused.Class != slack.Waits || refused.NotTaken {
		t.Errorf("with nobody there: %+v", err)
	}
}

func TestWordsAreReadAsTypedAndCallNobodyWhenPosted(t *testing.T) {
	t.Parallel()
	for sent, typed := range map[string]string{
		"<@U1> the lamp &amp; the bell &lt;b&gt;":                 "the lamp & the bell <b>",
		"<@U1|satelle> look at <https://a.example/x?y=1&amp;z=2>": "look at https://a.example/x?y=1&z=2",
		"<@U1> <https://a.example|this page>":                     "this page (https://a.example)",
		"<@U1> <http://a.example|a.example>":                      "http://a.example",
		"<@U1> ask <mailto:eve@a.example|eve@a.example>":          "ask eve@a.example",
		"<@U1> in <#C1|hall> with <@U2> and <!here>":              "in #hall with @U2 and @here",
		"<@U1> &amp;lt;": "&lt;",
	} {
		if got, named := slack.Typed(sent, "U1"); got != typed || !named {
			t.Errorf("%q is read as %q, and that it names the app is %v", sent, got, named)
		}
	}
	if _, named := slack.Typed("to <@U2>", "U1"); named {
		t.Error("the name of another person names the app")
	}
	const link = "https://server.example/f/a/stories/sto_1"
	if got := slack.Shown("<!channel> & <@U2>\n", link); got != "&lt;!channel&gt; &amp; &lt;@U2&gt;\n"+link {
		t.Errorf("it is posted as %q", got)
	}
	for _, lead := range []string{"", "a", "ab", "abc", "abcd"} {
		long := slack.Shown(lead+strings.Repeat("&", 20000), link)
		text, rest, _ := strings.Cut(long, "\n")
		if len([]rune(long)) >= 40000 || rest != "… The rest is on the page.\n"+link || strings.TrimSuffix(lead+strings.Repeat("&amp;", strings.Count(text, "&")), "") != text {
			t.Errorf("a long text after %q is cut to %d characters, and ends with %q", lead, len([]rune(long)), long[len(long)-90:])
		}
	}
}
