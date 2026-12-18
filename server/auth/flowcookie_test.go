package auth

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type browser struct {
	t   *testing.T
	r   *rig
	jar *cookiejar.Jar
}

func newBrowser(t *testing.T, r *rig) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, r: r, jar: jar}
}

func (b *browser) do(handle http.HandlerFunc, target string) *httptest.ResponseRecorder {
	b.t.Helper()
	u, err := url.Parse(base + target)
	if err != nil {
		b.t.Fatal(err)
	}
	req := httptest.NewRequest("GET", target, nil)
	for _, c := range b.jar.Cookies(u) {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handle(rec, req)
	b.jar.SetCookies(u, rec.Result().Cookies())
	return rec
}

func (b *browser) start() (url.Values, *httptest.ResponseRecorder) {
	b.t.Helper()
	rec := b.do(b.r.si.Login, LoginPath)
	if rec.Code != http.StatusFound {
		b.t.Fatalf("login status %d: %s", rec.Code, rec.Body)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(rec.Header().Get("Location"))
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || back.Path != CallbackPath {
		b.t.Fatalf("provider redirected to %q: %v", resp.Header.Get("Location"), err)
	}
	return back.Query(), rec
}

func (b *browser) callback(q url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.do(b.r.si.Callback, CallbackPath+"?"+q.Encode())
}

func (b *browser) flowCookies() map[string]string {
	b.t.Helper()
	u, _ := url.Parse(base + CallbackPath)
	out := map[string]string{}
	for _, c := range b.jar.Cookies(u) {
		if IsFlowCookie(c.Name) {
			out[c.Name] = c.Value
		}
	}
	return out
}

func setFlowCookies(rec *httptest.ResponseRecorder) []*http.Cookie {
	var out []*http.Cookie
	for _, c := range rec.Result().Cookies() {
		if IsFlowCookie(c.Name) {
			out = append(out, c)
		}
	}
	return out
}

func TestAC1AC5TwoInterleavedFlowsInOneCookieJarBothComplete(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	qA, _ := b.start()
	qB, _ := b.start()
	if qA.Get("state") == qB.Get("state") {
		t.Fatal("AC1: two flows share a state")
	}
	if n := len(b.flowCookies()); n != 2 {
		t.Fatalf("AC1: %d flow cookies after two sign-ins started, want 2", n)
	}
	for _, step := range []struct {
		name string
		q    url.Values
	}{{"first", qA}, {"second", qB}} {
		rec := b.callback(step.q)
		if rec.Code != http.StatusSeeOther || sessionOf(rec) == nil {
			t.Fatalf("AC1 AC5: the %s flow's callback: %d %s", step.name, rec.Code, rec.Body)
		}
	}
	if n := len(b.flowCookies()); n != 0 {
		t.Errorf("AC1: %d flow cookies left after both completed", n)
	}
}

func TestAC1AC5LaterFlowCompletesFirstThenEarlierFlow(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	qA, _ := b.start()
	qB, _ := b.start()
	for _, q := range []url.Values{qB, qA} {
		if rec := b.callback(q); rec.Code != http.StatusSeeOther || sessionOf(rec) == nil {
			t.Fatalf("AC1 AC5: callback: %d %s", rec.Code, rec.Body)
		}
	}
}

func TestAC2CallbackWithoutItsOwnFlowCookieIsRefused(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	qA, _ := b.start()
	qB, _ := b.start()
	cookies := b.flowCookies()
	nameA, nameB := FlowCookieName(qA.Get("state")), FlowCookieName(qB.Get("state"))
	cases := []struct {
		name   string
		cookie *http.Cookie
	}{
		{"only another flow's cookie", &http.Cookie{Name: nameB, Value: cookies[nameB]}},
		{"another flow's value under its name", &http.Cookie{Name: nameA, Value: cookies[nameB]}},
		{"its state with another flow's verifier", &http.Cookie{Name: nameA, Value: qA.Get("state") + "." + strings.SplitN(cookies[nameB], ".", 2)[1]}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := r.callback(qA, c.cookie)
			if rec.Code != http.StatusBadRequest || sessionOf(rec) != nil {
				t.Fatalf("AC2: %d %s", rec.Code, rec.Body)
			}
		})
	}
	if rec := b.callback(qB); rec.Code != http.StatusSeeOther {
		t.Fatalf("AC2: the other flow no longer completes: %d %s", rec.Code, rec.Body)
	}
}

func TestAC3CallbackSpendsOnlyItsFlowCookie(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	qA, startA := b.start()
	qB, _ := b.start()
	for _, c := range setFlowCookies(startA) {
		if c.Path != CallbackPath || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != int(FlowTTL/time.Second) || c.Domain != "" {
			t.Errorf("AC3: flow cookie set as %+v", c)
		}
	}
	for _, step := range []struct {
		q     url.Values
		other url.Values
	}{{qA, qB}, {qB, nil}} {
		rec := b.callback(step.q)
		spent := setFlowCookies(rec)
		if len(spent) != 1 || spent[0].Name != FlowCookieName(step.q.Get("state")) || spent[0].MaxAge >= 0 {
			t.Fatalf("AC3: callback set flow cookies %+v", spent)
		}
		c := spent[0]
		if c.Path != CallbackPath || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Domain != "" {
			t.Errorf("AC3: spent flow cookie %+v", c)
		}
		if step.other != nil {
			if _, ok := b.flowCookies()[FlowCookieName(step.other.Get("state"))]; !ok {
				t.Error("AC3: a callback spent another flow's cookie")
			}
		}
	}
}

func TestAC3RefusedCallbackSpendsOnlyItsFlowCookie(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	qA, _ := b.start()
	qB, _ := b.start()
	bad := url.Values{"state": {qA.Get("state")}, "code": {"nope"}}
	if rec := b.callback(bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("AC3: a bad code was accepted: %d", rec.Code)
	}
	left := b.flowCookies()
	if _, ok := left[FlowCookieName(qA.Get("state"))]; ok || len(left) != 1 {
		t.Fatalf("AC3: flow cookies after a refused callback: %v", left)
	}
	if rec := b.callback(qB); rec.Code != http.StatusSeeOther {
		t.Fatalf("AC3: the other flow: %d %s", rec.Code, rec.Body)
	}
}

func TestAC4AbandonedFlowsKeepAtMostMaxFlowCookiesDroppingTheOldest(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	var states []url.Values
	for i := 0; i < 3*MaxFlowCookies; i++ {
		q, rec := b.start()
		states = append(states, q)
		if n := len(b.flowCookies()); n > MaxFlowCookies {
			t.Fatalf("AC4: %d flow cookies after %d flows, want at most %d", n, i+1, MaxFlowCookies)
		}
		for _, c := range rec.Result().Cookies() {
			if c.Domain != "" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("AC4: cookie set as %+v", c)
			}
		}
	}
	held := b.flowCookies()
	if len(held) != MaxFlowCookies {
		t.Fatalf("AC4: %d flow cookies held, want %d", len(held), MaxFlowCookies)
	}
	newest := states[len(states)-MaxFlowCookies:]
	for _, q := range newest {
		if _, ok := held[FlowCookieName(q.Get("state"))]; !ok {
			t.Fatalf("AC4: a newest flow's cookie was dropped: %v", held)
		}
	}
	if rec := b.callback(states[0]); rec.Code != http.StatusBadRequest {
		t.Fatalf("AC4: the oldest dropped flow completed: %d", rec.Code)
	}
	for _, q := range newest {
		if rec := b.callback(q); rec.Code != http.StatusSeeOther {
			t.Fatalf("AC4: a kept flow did not complete: %d %s", rec.Code, rec.Body)
		}
	}
	if n := len(b.flowCookies()); n != 0 {
		t.Errorf("AC4: %d flow cookies left", n)
	}
}

func forgedFlowIndex(n int) *http.Cookie {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = flowKey(strings.Repeat("x", i+1))
	}
	return &http.Cookie{Name: FlowIndexCookie, Value: strings.Join(keys, ".")}
}

func (b *browser) doWithIndex(handle http.HandlerFunc, target string, index *http.Cookie) *httptest.ResponseRecorder {
	b.t.Helper()
	u, err := url.Parse(base + target)
	if err != nil {
		b.t.Fatal(err)
	}
	req := httptest.NewRequest("GET", target, nil)
	for _, c := range b.jar.Cookies(u) {
		if c.Name != FlowIndexCookie {
			req.AddCookie(c)
		}
	}
	req.AddCookie(index)
	rec := httptest.NewRecorder()
	handle(rec, req)
	b.jar.SetCookies(u, rec.Result().Cookies())
	return rec
}

func checkBoundedSetCookies(t *testing.T, step string, rec *httptest.ResponseRecorder) {
	t.Helper()
	headers := rec.Result().Header.Values("Set-Cookie")
	if len(headers) > MaxFlowCookies+2 {
		t.Fatalf("AC4: %s set %d cookies for an oversized flow index", step, len(headers))
	}
	size := 0
	for _, h := range headers {
		size += len(h)
	}
	if size > 2048 {
		t.Fatalf("AC4: %s wrote %d bytes of Set-Cookie for an oversized flow index", step, size)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == FlowIndexCookie && c.Value != "" && len(strings.Split(c.Value, ".")) > MaxFlowCookies {
			t.Fatalf("AC4: %s wrote a flow index of %d keys", step, len(strings.Split(c.Value, ".")))
		}
	}
}

func TestAC4OversizedForgedFlowIndexIsReadAndWrittenBoundedAndTheFlowCompletes(t *testing.T) {
	r := newRig(t, ownerAuthority)
	b := newBrowser(t, r)
	forged := forgedFlowIndex(40000)
	if len(forged.Value) < 512*1024 {
		t.Fatalf("forged flow index is only %d bytes", len(forged.Value))
	}
	keys, ok := flowIndex(&http.Request{Header: http.Header{"Cookie": {forged.String()}}})
	if !ok || len(keys) > MaxFlowCookies {
		t.Fatalf("AC4: %d keys read from an oversized flow index, want at most %d", len(keys), MaxFlowCookies)
	}
	login := b.doWithIndex(b.r.si.Login, LoginPath, forged)
	if login.Code != http.StatusFound {
		t.Fatalf("AC4: login with an oversized flow index: %d %s", login.Code, login.Body)
	}
	checkBoundedSetCookies(t, "login", login)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(login.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	rec := b.doWithIndex(b.r.si.Callback, CallbackPath+"?"+back.Query().Encode(), forged)
	if rec.Code != http.StatusSeeOther || sessionOf(rec) == nil {
		t.Fatalf("AC4: callback with an oversized flow index: %d %s", rec.Code, rec.Body)
	}
	checkBoundedSetCookies(t, "callback", rec)
}
