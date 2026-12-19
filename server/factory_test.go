package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
)

const policyRev = "1111111111111111111111111111111111111111"

func applyPolicy(t *testing.T, data, name, rev string, members map[string]kernel.Member) {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
	p := kernel.Process{Repository: kernel.Repository{Name: name, Members: members}, Workflows: map[string]kernel.Flow{"delivery": flow}}
	source := func(kernel.Authority, string) (kernel.Process, string, error) { return p, rev, nil }
	if _, err := f.ApplyPolicy("bob", "", source); err != nil {
		t.Fatal(err)
	}
}

func raise(t *testing.T, data string, titles ...string) {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range titles {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func appliedVolume(t *testing.T) string {
	t.Helper()
	data := volume(t)
	applyPolicy(t, data, "Satelle 2 Factory", policyRev, map[string]kernel.Member{
		"self":      {Origin: "https://bob:ghp_secret@github.com/orbelle/satelle-2-factory.git"},
		"satelle-2": {Origin: "https://github.com/orbelle/satelle-2.git"},
	})
	return data
}

func TestFactorySlugAC1(t *testing.T) {
	for name, want := range map[string]string{
		"satelle-2-factory":      "satelle-2-factory",
		"Satelle 2 Factory":      "satelle-2-factory",
		"my_repo.v2":             "my-repo-v2",
		strings.Repeat("ab", 40): strings.Repeat("ab", 31) + "a",
	} {
		if got := server.Slug(name); got != want {
			t.Errorf("AC1: Slug(%q) = %q, want %q", name, got, want)
		}
	}
	e := newEnv(t, appliedVolume(t), nil)
	bobS := e.session(bob)
	if resp, body := e.get("/f", nil, bobS); resp.StatusCode != 200 || !strings.Contains(body, `href="/f/satelle-2-factory"`) {
		t.Errorf("AC1: unset, the slug is not the applied policy's name: %s\n%s", resp.Status, body)
	}

	set := newEnv(t, appliedVolume(t), func(c *server.Config) { c.Factory = "home" })
	bobS = set.session(bob)
	if _, body := set.get("/f", nil, bobS); !strings.Contains(body, `href="/f/home"`) {
		t.Errorf("AC1: set, the slug is not SATELLE_SERVER_FACTORY:\n%s", body)
	}
	if resp, _ := set.get("/f/home", nil, bobS); resp.StatusCode != 200 {
		t.Errorf("AC1: /f/home = %s", resp.Status)
	}
	if resp, _ := set.get("/f/satelle-2-factory", nil, bobS); resp.StatusCode != 404 {
		t.Errorf("AC1: the policy's name still answers when the slug is set: %s", resp.Status)
	}

	for _, bad := range []string{"Home", "my factory", "a_b", strings.Repeat("a", 64), "f/x"} {
		if _, err := set.start(func(c *server.Config) { c.Factory = bad }); err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_FACTORY") {
			t.Errorf("AC1: SATELLE_SERVER_FACTORY=%q starts: %v", bad, err)
		}
	}
	cfg := server.FromEnv(func(k string) string {
		if k == "SATELLE_SERVER_FACTORY" {
			return " home "
		}
		return ""
	})
	if cfg.Factory != "home" {
		t.Errorf("AC1: FromEnv Factory = %q", cfg.Factory)
	}
	hosting, err := os.ReadFile(filepath.Join("..", "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hosting), "| `SATELLE_SERVER_FACTORY` |") || !strings.Contains(string(hosting), "set it") {
		t.Errorf("AC1: HOSTING.md does not tell hosted deployments to set SATELLE_SERVER_FACTORY")
	}
}

func TestNoSlugYetAC2(t *testing.T) {
	t.Run("awaiting its owner", func(t *testing.T) {
		e := newEnv(t, emptyVolume(t), nil)
		resp, body := e.get("/f", nil)
		if resp.StatusCode != 200 || !strings.Contains(body, "awaiting its owner") || !strings.Contains(body, "satelle hub init") || strings.Contains(body, `href="/f/`) {
			t.Errorf("AC2: /f awaiting its owner: %s\n%s", resp.Status, body)
		}
		for _, path := range []string{"/f/x", "/f/test", "/f/x/members", "/f/"} {
			if resp, body := e.get(path, nil); resp.StatusCode != 503 || !strings.Contains(body, "awaiting its owner") {
				t.Errorf("AC2: %s = %s %q", path, resp.Status, body)
			}
		}
	})
	t.Run("no policy applied yet", func(t *testing.T) {
		data := volume(t)
		e := newEnv(t, data, nil)
		bobS := e.session(bob)
		resp, body := e.get("/f", nil, bobS)
		if resp.StatusCode != 200 || !strings.Contains(body, "no policy applied yet") || !strings.Contains(body, "satelle policy apply") || strings.Contains(body, `href="/f/`) {
			t.Errorf("AC2: /f with no policy: %s\n%s", resp.Status, body)
		}
		for _, path := range []string{"/f/test", "/f/anything/members"} {
			if resp, body := e.get(path, nil, bobS); resp.StatusCode != 503 || !strings.Contains(body, "no policy applied yet") {
				t.Errorf("AC2: %s = %s %q", path, resp.Status, body)
			}
		}
		applyPolicy(t, data, "Late Factory", policyRev, map[string]kernel.Member{"self": {}})
		if _, body := e.get("/f", nil, bobS); !strings.Contains(body, `href="/f/late-factory"`) {
			t.Errorf("AC2: the slug did not appear without a restart:\n%s", body)
		}
		if resp, _ := e.get("/f/late-factory", nil, bobS); resp.StatusCode != 200 {
			t.Errorf("AC2: /f/late-factory = %s", resp.Status)
		}
	})
}

func TestFactoriesPageAC3(t *testing.T) {
	data := appliedVolume(t)
	raise(t, data, "one", "two")
	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	resp, body := e.get("/f", nil, bobS)
	for _, want := range []string{`href="/f/satelle-2-factory"`, `<td class="name">bob</td>`, "owner, operator, intake", "0 running", "2 queued", "Signed in as <strong>bob</strong>"} {
		if resp.StatusCode != 200 || !strings.Contains(body, want) {
			t.Errorf("AC3: /f lacks %q: %s\n%s", want, resp.Status, body)
		}
	}
	aliceS := e.session(alice)
	resp, body = e.get("/f", nil, aliceS)
	if resp.StatusCode != 200 || !strings.Contains(body, "bound to no principal") || !strings.Contains(body, "satelle hub invite") || strings.Contains(body, `href="/f/`) {
		t.Errorf("AC3: unbound account: %s\n%s", resp.Status, body)
	}
	if resp, _ := e.get("/f", nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != auth.SignInPath+"?next=%2Ff" {
		t.Errorf("AC3: /f without a session = %s %q", resp.Status, resp.Header.Get("Location"))
	}
	if resp, _ := e.get("/", nil, bobS); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/f" {
		t.Errorf("AC3: a signed-in GET / = %s %q, want /f", resp.Status, resp.Header.Get("Location"))
	}
}

var seqHead = regexp.MustCompile(`Built at ledger sequence (\d+), head <code>(sha256:[0-9a-f]+)</code>`)

func TestFactoryHomeAC4AC5(t *testing.T) {
	data := appliedVolume(t)
	titles := []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7"}
	raise(t, data, titles...)
	e := newEnv(t, data, func(c *server.Config) { c.LongPoll = 2 * time.Second })
	bobS := e.session(bob)
	resp, body := e.get("/f/satelle-2-factory", nil, bobS)
	if resp.StatusCode != 200 {
		t.Fatalf("AC4: %s\n%s", resp.Status, body)
	}
	for _, want := range []string{"In progress (0)", "Held and parked (0)", "Approvals waiting (0)", "Next (5 of 7 queued)", "+2 more queued", "0 running", "7 queued", "s1", "s5"} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: home lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<td>s6") {
		t.Errorf("AC4: more than five queued stories are rows:\n%s", body)
	}
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	last := s.Events[len(s.Events)-1]
	m := seqHead.FindStringSubmatch(body)
	if m == nil || m[1] != fmt.Sprint(last.Sequence) || m[2] != last.Hash {
		t.Errorf("AC4/AC5: the page does not show the head it was built at (%d %s): %v", last.Sequence, last.Hash, m)
	}
	if !strings.Contains(body, `<a href="/f/satelle-2-factory">Reload</a>`) {
		t.Errorf("AC5: no reload link:\n%s", body)
	}
	if !strings.Contains(body, `data-live="/f/satelle-2-factory/head"`) || !strings.Contains(body, fmt.Sprintf(`data-seq="%d"`, last.Sequence)) || !strings.Contains(body, "/static/js/live.") {
		t.Errorf("AC5: the page does not carry its long poll:\n%s", body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("AC5: CSP %q", csp)
	}

	poll := func(after uint64) (time.Duration, server.Head) {
		start := time.Now()
		resp, body := e.get(fmt.Sprintf("/f/satelle-2-factory/head?after=%d", after), nil, bobS)
		var h server.Head
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &h) != nil {
			t.Fatalf("AC5: head poll: %s %q", resp.Status, body)
		}
		return time.Since(start), h
	}
	if took, h := poll(last.Sequence); took < 2*time.Second || h.Seq != last.Sequence || h.Head != last.Hash {
		t.Errorf("AC5: an unmoved head answered after %s with %+v", took, h)
	}
	type answer struct {
		took time.Duration
		head server.Head
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		start := time.Now()
		req, _ := http.NewRequest("GET", fmt.Sprintf("%s/f/satelle-2-factory/head?after=%d", e.ts.URL, last.Sequence), nil)
		req.AddCookie(bobS)
		var a answer
		var resp *http.Response
		if resp, a.err = noRedirect.Do(req); a.err == nil {
			a.err = json.NewDecoder(resp.Body).Decode(&a.head)
			resp.Body.Close()
		}
		a.took = time.Since(start)
		done <- a
	}()
	raise(t, data, "s8")
	a := <-done
	if a.err != nil || a.head.Seq <= last.Sequence || testutil.Overran(a.took, 2*time.Second) {
		t.Errorf("AC5: the poll did not answer when the head moved: %+v", a)
	}
	if took, h := poll(0); h.Seq <= last.Sequence || testutil.Overran(took, time.Second) {
		t.Errorf("AC5: a stale poll did not answer at once: %+v", h)
	}
	live, err := os.ReadFile(filepath.Join("..", "web", "assets", "static", "js", "live.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"data-live", "?after=", "DOMParser"} {
		if !strings.Contains(string(live), want) {
			t.Errorf("AC5: live.js lacks %q", want)
		}
	}
}

func TestMembersPageAC7(t *testing.T) {
	data := appliedVolume(t)
	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	e.bind(carol, "carol")
	carolS := e.session(carol)
	resp, body := e.get("/f/satelle-2-factory/members", nil, bobS)
	if resp.StatusCode != 200 {
		t.Fatalf("AC7: %s\n%s", resp.Status, body)
	}
	for _, want := range []string{
		"<tr><td>self</td><td>https://github.com/orbelle/satelle-2-factory.git</td><td>yes</td></tr>",
		"<tr><td>satelle-2</td><td>https://github.com/orbelle/satelle-2.git</td><td>no</td></tr>",
		"<tr><td>bob</td><td>person</td><td>owner, operator, intake</td><td>bound</td></tr>",
		"<tr><td>carol</td><td>person</td><td>reviewer</td><td>bound</td></tr>",
		`<tr><td>worker</td><td>agent</td><td>worker</td><td><span class="empty">-</span></td></tr>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC7: owner's members page lacks %q:\n%s", want, body)
		}
	}
	for _, leak := range []string{"ghp_secret", "example.com", "Example.com", "sub-bob"} {
		if strings.Contains(body, leak) {
			t.Errorf("AC7: the members page shows %q", leak)
		}
	}
	_, body = e.get("/f/satelle-2-factory/members", nil, carolS)
	if !strings.Contains(body, "<tr><td>carol</td><td>person</td><td>reviewer</td></tr>") || strings.Contains(body, "bound") || strings.Contains(body, "example.com") {
		t.Errorf("AC7: a non-owner sees bindings or emails:\n%s", body)
	}

	old := volume(t)
	applyPolicy(t, old, "Old Factory", policyRev, map[string]kernel.Member{"self": {}})
	oldE := newEnv(t, old, nil)
	bobS = oldE.session(bob)
	_, body = oldE.get("/f/old-factory/members", nil, bobS)
	if !strings.Contains(body, "<tr><td>self</td><td>not recorded (applied before origins were kept)</td><td>yes</td></tr>") {
		t.Errorf("AC7: an origin the applied policy does not record:\n%s", body)
	}
}

func TestFactoryPageAccessAC8(t *testing.T) {
	e := newEnv(t, appliedVolume(t), nil)
	bobS := e.session(bob)
	aliceS := e.session(alice)
	for _, path := range []string{"/f/satelle-2-factory", "/f/satelle-2-factory/members", "/f/satelle-2-factory/head"} {
		if resp, body := e.get(path, nil, aliceS); resp.StatusCode != 403 || !strings.Contains(body, "not a member of this factory") {
			t.Errorf("AC8: unbound %s = %s %q", path, resp.Status, body)
		}
		resp, _ := e.get(path, nil)
		want := auth.SignInFor(path)
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
			t.Errorf("AC8: no session %s = %s %q", path, resp.Status, resp.Header.Get("Location"))
		}
	}
	back := e.signInFrom(bob, auth.SignInFor("/f/satelle-2-factory/members"))
	if back.Header.Get("Location") != "/f/satelle-2-factory/members" {
		t.Errorf("AC8: sign-in returned to %q", back.Header.Get("Location"))
	}
	for _, path := range []string{"/f/other", "/f/other/members", "/f/satelle-2-factory/nothing", "/f/"} {
		if resp, _ := e.get(path, nil, bobS); resp.StatusCode != 404 {
			t.Errorf("AC8: %s = %s, want 404", path, resp.Status)
		}
	}
}

var workspaceWord = regexp.MustCompile(`(?i)workspace`)

func TestNoWorkspaceButOneXAC9(t *testing.T) {
	var files []string
	for _, glob := range []string{"*.go", "web/*.go", "auth/*.go", filepath.Join("..", "web", "assets", "partials", "*.html")} {
		m, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	files = append(files, filepath.Join("..", "docs", "HOSTING.md"))
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if workspaceWord.MatchString(line) && !strings.Contains(line, "1.x") {
				t.Errorf("AC9: %s:%d says workspace outside 1.x: %s", name, i+1, line)
			}
		}
	}
}

func (e *env) boundPrincipal(session *http.Cookie) string {
	req, _ := http.NewRequest("GET", e.ts.URL+"/", nil)
	req.AddCookie(session)
	return e.srv.SignIn.Principal(req)
}

func TestAPrincipalWithoutRolesLeavesTheCellToTheMutedDashAC4(t *testing.T) {
	if got := server.Roles(kernel.Principal{}); got != "" {
		t.Errorf("AC4: no roles render as %q, not as the value template's muted dash", got)
	}
	if got := server.Roles(kernel.Principal{Roles: []string{"owner", "operator"}}); got != "owner, operator" {
		t.Errorf("AC4: roles = %q", got)
	}
}

func TestAC3AC8TheHeadPollUpdatesTheDriverPanel(t *testing.T) {
	data := appliedVolume(t)
	raise(t, data, "s1")
	e := newEnv(t, data, func(c *server.Config) { c.LongPoll = 10 * time.Second })
	bobS := e.session(bob)
	resp, body := e.get("/f/satelle-2-factory", nil, bobS)
	m := regexp.MustCompile(`data-seq="(\d+)"`).FindStringSubmatch(body)
	if resp.StatusCode != 200 || m == nil || !strings.Contains(body, "No driver is reporting") {
		t.Fatalf("AC3: %s\n%s", resp.Status, body)
	}
	moved := make(chan server.Head, 1)
	go func() {
		_, body := e.get("/f/satelle-2-factory/head?after="+m[1], nil, bobS)
		var h server.Head
		_ = json.Unmarshal([]byte(body), &h)
		moved <- h
	}()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "nuc", Version: "2.1.0", Commit: strings.Repeat("ab", 20),
		Report: &factory.DriverStatus{Build: "release", Agents: []factory.ReportedAgent{{Agent: "claude", Availability: "available"}}}}); err != nil {
		t.Fatal(err)
	}
	h := <-moved
	if took := time.Since(start); fmt.Sprint(h.Seq) == m[1] || testutil.Overran(took, 5*time.Second) {
		t.Fatalf("AC3: the head poll answered %+v after %s", h, took)
	}
	_, body = e.get("/f/satelle-2-factory", nil, bobS)
	for _, want := range []string{fmt.Sprintf(`data-seq="%d"`, h.Seq), "version</dt><dd>2.1.0", "build</dt><dd>release", "commit</dt><dd>" + strings.Repeat("ab", 6),
		`<td class="name">claude</td><td class="name tone-running">available</td>`} {
		if !strings.Contains(body, want) {
			t.Errorf("AC8: after the head moved the page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "No driver is reporting") {
		t.Errorf("AC8: the driver panel still warns after the report:\n%s", body)
	}
	live, err := os.ReadFile(filepath.Join("..", "web", "assets", "static", "js", "live.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"querySelector('main[data-live]')", "main.innerHTML = next.innerHTML", "String(head.seq) !== seq", "return redraw()"} {
		if !strings.Contains(string(live), want) {
			t.Errorf("AC3: live.js does not redraw the panels in place: lacks %q", want)
		}
	}
	if strings.Contains(string(live), "location.reload") {
		t.Error("AC3: live.js reloads the whole page")
	}
}
